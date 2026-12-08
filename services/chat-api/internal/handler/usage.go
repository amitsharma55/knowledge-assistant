package handler

import (
	"context"
	"log/slog"
	"net/http"
	"sort"
	"time"

	"github.com/example/knowledge-assistant/internal/team"
	"github.com/example/knowledge-assistant/internal/usage"
	"github.com/example/knowledge-assistant/services/chat-api/internal/middleware"
	"github.com/example/knowledge-assistant/services/chat-api/internal/usagestore"
)

// UsageQuerier reads usage records; usagestore.Store implements it.
type UsageQuerier interface {
	Query(ctx context.Context, team string, from, to time.Time) ([]usagestore.Item, error)
}

// UsageHandler serves GET /v1/admin/usage for the Admin panel's Usage tab.
//
// Teams: none given means the caller's selected team (like the review queue);
// "all" means every team the caller belongs to -- being an admin does not open
// teams the caller isn't in.
//
// Days and months of the range and the series are in Loc, the team's local
// time. Limits stay on UTC days: the daily-token alarm's one-day period is
// aligned to UTC midnight by CloudWatch, and a "today" bar on another clock
// would disagree with when the alarm fires.
type UsageHandler struct {
	Store         UsageQuerier // nil -> {"enabled": false}; the UI hides the tab
	Limits        usage.Limits
	AlarmFraction float64
	Loc           *time.Location   // nil -> UTC
	Now           func() time.Time // nil -> time.Now
	Log           *slog.Logger
}

const (
	maxRecentQueries = 100
	// maxRange bounds one request's reads: every month in range is a Query.
	maxRange = 366 * 24 * time.Hour
)

type usageTotals struct {
	Queries      int     `json:"queries"`
	InputTokens  int     `json:"inputTokens"`
	OutputTokens int     `json:"outputTokens"`
	CostUSD      float64 `json:"costUSD"`
}

type usagePoint struct {
	Period       string  `json:"period"`
	Team         string  `json:"team"`
	Model        string  `json:"model"`
	InputTokens  int     `json:"inputTokens"`
	OutputTokens int     `json:"outputTokens"`
	CostUSD      float64 `json:"costUSD"`
	DurationMs   int64   `json:"durationMs"`
}

type teamLimit struct {
	DailyTokens    int     `json:"dailyTokens"`
	TodayTokens    int     `json:"todayTokens"`
	MonthlyCostUSD float64 `json:"monthlyCostUSD"`
	MonthCostUSD   float64 `json:"monthCostUSD"`
	AlarmFraction  float64 `json:"alarmFraction"`
}

type usageResponse struct {
	Enabled bool                 `json:"enabled"`
	From    string               `json:"from"`
	To      string               `json:"to"`
	GroupBy string               `json:"groupBy"`
	Totals  usageTotals          `json:"totals"`
	Limits  map[string]teamLimit `json:"limits"`
	Series  []usagePoint         `json:"series"`
	Queries []usagestore.Item    `json:"queries"`
}

func (h *UsageHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		writeJSON(w, map[string]bool{"enabled": false})
		return
	}
	scope, ok := middleware.ScopeFromContext(r.Context())
	if !ok {
		http.Error(w, "no team scope", http.StatusForbidden)
		return
	}
	teams, ok := usageTeams(r, scope.Team())
	if !ok {
		http.Error(w, "not a member of that team", http.StatusForbidden)
		return
	}

	loc := h.loc()
	now := h.now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	local := now.In(loc)
	q := r.URL.Query()
	from, err := parseDay(q.Get("from"), time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, loc), loc)
	if err != nil {
		http.Error(w, "from must be YYYY-MM-DD", http.StatusBadRequest)
		return
	}
	toDay, err := parseDay(q.Get("to"), time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc), loc)
	if err != nil {
		http.Error(w, "to must be YYYY-MM-DD", http.StatusBadRequest)
		return
	}
	// Inclusive: the whole last day. AddDate, not +24h: a DST day is 23 or 25 hours.
	to := toDay.AddDate(0, 0, 1).Add(-time.Nanosecond)
	if from.After(toDay) {
		http.Error(w, "from is after to", http.StatusBadRequest)
		return
	}
	if to.Sub(from) > maxRange {
		http.Error(w, "range is longer than a year; narrow from/to", http.StatusBadRequest)
		return
	}
	groupBy := q.Get("groupBy")
	if groupBy == "" {
		groupBy = "day"
	}
	periodFmt := map[string]string{"day": "2006-01-02", "month": "2006-01"}[groupBy]
	if periodFmt == "" {
		http.Error(w, "groupBy must be day or month", http.StatusBadRequest)
		return
	}

	resp := usageResponse{
		Enabled: true, From: from.Format("2006-01-02"), To: toDay.Format("2006-01-02"), GroupBy: groupBy,
		Limits: map[string]teamLimit{}, Series: []usagePoint{}, Queries: []usagestore.Item{},
	}
	type seriesKey struct{ period, team, model string }
	points := map[seriesKey]*usagePoint{}
	for _, t := range teams {
		items, err := h.Store.Query(r.Context(), t, from, to)
		if err != nil {
			h.Log.Error("usage query failed", "err", err, "team", t)
			http.Error(w, "usage store unavailable", http.StatusBadGateway)
			return
		}
		for _, it := range items {
			resp.Totals.Queries++
			resp.Totals.InputTokens += it.InputTokens
			resp.Totals.OutputTokens += it.OutputTokens
			resp.Totals.CostUSD += it.CostUSD
			for _, c := range it.Calls {
				k := seriesKey{it.Time.In(loc).Format(periodFmt), it.Team, c.Model}
				p := points[k]
				if p == nil {
					p = &usagePoint{Period: k.period, Team: k.team, Model: k.model}
					points[k] = p
				}
				p.InputTokens += c.InputTokens
				p.OutputTokens += c.OutputTokens
				p.CostUSD += c.CostUSD
				p.DurationMs += c.DurationMs
			}
			resp.Queries = append(resp.Queries, it)
		}

		// Limits always describe today and this month -- what the alarms
		// watch -- whatever range was asked for.
		lim, ok := h.Limits[t]
		if !ok {
			continue
		}
		mtd, err := h.Store.Query(r.Context(), t, monthStart, now)
		if err != nil {
			h.Log.Error("usage month-to-date query failed", "err", err, "team", t)
			http.Error(w, "usage store unavailable", http.StatusBadGateway)
			return
		}
		tl := teamLimit{DailyTokens: lim.DailyTokens, MonthlyCostUSD: lim.MonthlyCostUSD, AlarmFraction: h.AlarmFraction}
		for _, it := range mtd {
			tl.MonthCostUSD += it.CostUSD
			if !it.Time.Before(today) {
				tl.TodayTokens += it.InputTokens + it.OutputTokens
			}
		}
		resp.Limits[t] = tl
	}

	for _, p := range points {
		resp.Series = append(resp.Series, *p)
	}
	sort.Slice(resp.Series, func(i, j int) bool {
		a, b := resp.Series[i], resp.Series[j]
		if a.Period != b.Period {
			return a.Period < b.Period
		}
		if a.Team != b.Team {
			return a.Team < b.Team
		}
		return a.Model < b.Model
	})
	sort.Slice(resp.Queries, func(i, j int) bool { return resp.Queries[i].Time.After(resp.Queries[j].Time) })
	if len(resp.Queries) > maxRecentQueries {
		resp.Queries = resp.Queries[:maxRecentQueries]
	}
	writeJSON(w, resp)
}

// usageTeams resolves the team parameter against what the caller may see.
func usageTeams(r *http.Request, selected team.Team) ([]string, bool) {
	allowed, ok := middleware.AllowedFromContext(r.Context())
	if !ok {
		allowed = []team.Team{selected}
	}
	switch want := r.URL.Query().Get("team"); want {
	case "":
		return []string{selected.Slug()}, true
	case "all":
		out := make([]string, 0, len(allowed))
		for _, t := range allowed {
			out = append(out, t.Slug())
		}
		return out, true
	default:
		for _, t := range allowed {
			if t.Slug() == want {
				return []string{want}, true
			}
		}
		return nil, false
	}
}

func parseDay(s string, def time.Time, loc *time.Location) (time.Time, error) {
	if s == "" {
		return def, nil
	}
	return time.ParseInLocation("2006-01-02", s, loc)
}

func (h *UsageHandler) loc() *time.Location {
	if h.Loc != nil {
		return h.Loc
	}
	return time.UTC
}

func (h *UsageHandler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}
