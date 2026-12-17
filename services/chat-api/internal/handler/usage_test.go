package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/example/knowledge-assistant/internal/team"
	"github.com/example/knowledge-assistant/internal/usage"
	"github.com/example/knowledge-assistant/services/chat-api/internal/middleware"
	"github.com/example/knowledge-assistant/services/chat-api/internal/usagestore"
)

// now is a Friday mid-month, so month-to-date and a custom range differ.
var now = time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)

type queryCall struct {
	team     string
	from, to time.Time
}

type stubQuerier struct {
	items map[string][]usagestore.Item // by team
	calls []queryCall
	err   error
	saved usage.Limits // limits set from the Usage tab
}

func (s *stubQuerier) Limits(context.Context) (usage.Limits, error) { return s.saved, s.err }

func (s *stubQuerier) SetLimit(_ context.Context, team string, l usage.Limit) error {
	if s.err != nil {
		return s.err
	}
	if s.saved == nil {
		s.saved = usage.Limits{}
	}
	s.saved[team] = l
	return nil
}

func (s *stubQuerier) Query(_ context.Context, team string, from, to time.Time) ([]usagestore.Item, error) {
	s.calls = append(s.calls, queryCall{team, from, to})
	if s.err != nil {
		return nil, s.err
	}
	var out []usagestore.Item
	for _, it := range s.items[team] {
		if !it.Time.Before(from) && !it.Time.After(to) {
			out = append(out, it)
		}
	}
	return out, nil
}

func item(team, id string, ts time.Time, calls ...usage.Call) usagestore.Item {
	it := usagestore.Item{QueryID: id, Team: team, Time: ts, Calls: calls}
	for _, c := range calls {
		it.InputTokens += c.InputTokens
		it.OutputTokens += c.OutputTokens
		it.CostUSD += c.CostUSD
	}
	return it
}

func claude(in, out int, cost float64) usage.Call {
	// DurationMs tracks input so a series' summed time is checkable.
	return usage.Call{Caller: "answer", Model: "claude", InputTokens: in, OutputTokens: out, CostUSD: cost, DurationMs: int64(in)}
}

func gpt(in, out int, cost float64) usage.Call {
	return usage.Call{Caller: "rerank", Model: "gpt", InputTokens: in, OutputTokens: out, CostUSD: cost}
}

type usageResp struct {
	Enabled bool `json:"enabled"`
	Totals  struct {
		Queries      int     `json:"queries"`
		InputTokens  int     `json:"inputTokens"`
		OutputTokens int     `json:"outputTokens"`
		CostUSD      float64 `json:"costUSD"`
	} `json:"totals"`
	Prices     usage.Prices `json:"prices"`
	PricesAsOf string       `json:"pricesAsOf"`
	Rate       float64      `json:"rate"`
	Limits     map[string]struct {
		DailyTokens    int     `json:"dailyTokens"`
		TodayTokens    int     `json:"todayTokens"`
		MonthlyCostUSD float64 `json:"monthlyCostUSD"`
		MonthCostUSD   float64 `json:"monthCostUSD"`
		AlarmFraction  float64 `json:"alarmFraction"`
	} `json:"limits"`
	Series []struct {
		Period       string  `json:"period"`
		Team         string  `json:"team"`
		Model        string  `json:"model"`
		InputTokens  int     `json:"inputTokens"`
		OutputTokens int     `json:"outputTokens"`
		CostUSD      float64 `json:"costUSD"`
		DurationMs   int64   `json:"durationMs"`
	} `json:"series"`
	Queries []usagestore.Item `json:"queries"`
}

// usageReq is a star-scoped request whose user may also see coupa.
func usageReq(t *testing.T, query string) *http.Request {
	t.Helper()
	reg := team.NewRegistry(team.DefaultInfos())
	star, _ := reg.Parse("star")
	coupa, _ := reg.Parse("coupa")
	r := httptest.NewRequest(http.MethodGet, "/v1/admin/usage?"+query, nil)
	ctx := middleware.ContextWithScopeForTest(r.Context(), star, "dev@example.com")
	ctx = middleware.ContextWithAllowedForTest(ctx, []team.Team{star, coupa})
	return r.WithContext(ctx)
}

func getUsage(t *testing.T, h *UsageHandler, query string) (int, usageResp, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, usageReq(t, query))
	var body usageResp
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v: %s", err, rec.Body.String())
		}
	}
	return rec.Code, body, rec.Body.String()
}

func newUsageHandler(q *stubQuerier, limits usage.Limits) *UsageHandler {
	return &UsageHandler{Store: q, Limits: limits, AlarmFraction: 0.8, Now: func() time.Time { return now }, Log: slog.Default()}
}

func TestUsageDisabledWithoutStore(t *testing.T) {
	h := &UsageHandler{Log: slog.Default()}
	code, body, raw := getUsage(t, h, "")
	if code != http.StatusOK || body.Enabled || strings.TrimSpace(raw) != `{"enabled":false}` {
		t.Fatalf("code=%d body=%s, want 200 {\"enabled\":false} so the UI hides the tab", code, raw)
	}
}

func TestUsageDefaultsToSelectedTeamMonthToDate(t *testing.T) {
	q := &stubQuerier{items: map[string][]usagestore.Item{
		"star":  {item("star", "s1", now.Add(-time.Hour), claude(100, 10, 0.01))},
		"coupa": {item("coupa", "c1", now.Add(-time.Hour), claude(999, 9, 9))},
	}}
	code, body, raw := getUsage(t, newUsageHandler(q, nil), "")
	if code != http.StatusOK {
		t.Fatalf("code = %d: %s", code, raw)
	}
	if body.Totals.Queries != 1 || body.Totals.InputTokens != 100 {
		t.Fatalf("totals = %+v, want only star's query", body.Totals)
	}
	c := q.calls[0]
	if c.team != "star" || !c.from.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || c.to.Before(now) {
		t.Fatalf("query = %+v, want star from 2026-12-01 through today", c)
	}
}

func TestUsageAllMeansTheCallersAllowedTeams(t *testing.T) {
	q := &stubQuerier{items: map[string][]usagestore.Item{
		"star":  {item("star", "s1", now, claude(100, 10, 0.01))},
		"coupa": {item("coupa", "c1", now, claude(200, 20, 0.02))},
		"hr":    {item("hr", "h1", now, claude(300, 30, 0.03))},
	}}
	_, body, _ := getUsage(t, newUsageHandler(q, nil), "team=all")
	if body.Totals.Queries != 2 || body.Totals.InputTokens != 300 {
		t.Fatalf("totals = %+v, want star + coupa only (hr is not the caller's team)", body.Totals)
	}
}

func TestUsageRejectsATeamTheCallerCannotSee(t *testing.T) {
	code, _, _ := getUsage(t, newUsageHandler(&stubQuerier{}, nil), "team=hr")
	if code != http.StatusForbidden {
		t.Fatalf("code = %d, want 403", code)
	}
}

func TestUsageSeriesByDayAndMonth(t *testing.T) {
	d1 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	d2 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	q := &stubQuerier{items: map[string][]usagestore.Item{"star": {
		item("star", "a", d1, claude(100, 10, 0.1), gpt(50, 5, 0.01)),
		item("star", "b", d2, claude(200, 20, 0.2)),
		item("star", "c", d2.Add(time.Hour), claude(300, 30, 0.3)),
	}}}
	h := newUsageHandler(q, nil)

	_, byDay, _ := getUsage(t, h, "from=2026-11-30&to=2026-12-03&groupBy=day")
	var got []string
	for _, s := range byDay.Series {
		got = append(got, s.Period+"/"+s.Model+"/"+itoaTest(s.InputTokens))
	}
	if strings.Join(got, ",") != "2026-11-30/claude/100,2026-11-30/gpt/50,2026-12-02/claude/500" {
		t.Fatalf("by day = %v", got)
	}
	if d := byDay.Series[2].DurationMs; d != 500 {
		t.Fatalf("2026-12-02 claude time = %d ms, want 500 (summed over its calls)", d)
	}

	_, byMonth, _ := getUsage(t, h, "from=2026-11-30&to=2026-12-03&groupBy=month")
	got = nil
	for _, s := range byMonth.Series {
		got = append(got, s.Period+"/"+s.Model+"/"+itoaTest(s.InputTokens))
	}
	if strings.Join(got, ",") != "2026-11/claude/100,2026-11/gpt/50,2026-12/claude/500" {
		t.Fatalf("by month = %v", got)
	}
}

func TestUsageQueriesNewestFirstCappedAt100(t *testing.T) {
	var items []usagestore.Item
	for i := 0; i < 130; i++ {
		items = append(items, item("star", "q"+itoaTest(i), now.Add(-time.Duration(130-i)*time.Minute), claude(1, 1, 0)))
	}
	_, body, _ := getUsage(t, newUsageHandler(&stubQuerier{items: map[string][]usagestore.Item{"star": items}}, nil), "")
	if len(body.Queries) != 100 || body.Queries[0].QueryID != "q129" {
		t.Fatalf("queries = %d, first %q; want 100 newest first (q129)", len(body.Queries), body.Queries[0].QueryID)
	}
	if body.Totals.Queries != 130 {
		t.Fatalf("totals.queries = %d, want 130: the cap is on the list, not the totals", body.Totals.Queries)
	}
}

func TestUsageLimitsUseTodayAndMonthToDate(t *testing.T) {
	// The range asked for is last month, but limits always describe today and
	// this month: that is what the alarms watch.
	yesterday := now.Add(-24 * time.Hour)
	q := &stubQuerier{items: map[string][]usagestore.Item{"star": {
		item("star", "y", yesterday, claude(1000, 100, 1.5)),
		item("star", "t", now.Add(-time.Hour), claude(400, 40, 0.5)),
		item("star", "old", time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC), claude(9, 9, 9)),
	}}}
	limits := usage.Limits{"star": {DailyTokens: 1000, MonthlyCostUSD: 10}}

	_, body, _ := getUsage(t, newUsageHandler(q, limits), "from=2026-11-01&to=2026-11-30")
	l, ok := body.Limits["star"]
	if !ok {
		t.Fatalf("limits = %+v, want star", body.Limits)
	}
	if l.DailyTokens != 1000 || l.TodayTokens != 440 || l.MonthlyCostUSD != 10 || l.MonthCostUSD != 2.0 || l.AlarmFraction != 0.8 {
		t.Fatalf("star limit = %+v, want today 440 tokens, month $2.0", l)
	}
}

func TestUsageOmitsTeamsWithoutLimits(t *testing.T) {
	q := &stubQuerier{items: map[string][]usagestore.Item{}}
	limits := usage.Limits{"hr": {DailyTokens: 1, MonthlyCostUSD: 1}} // hr is not in scope
	_, body, _ := getUsage(t, newUsageHandler(q, limits), "team=all")
	if len(body.Limits) != 0 {
		t.Fatalf("limits = %+v, want none: star and coupa have no limit, hr is out of scope", body.Limits)
	}
}

func TestUsageRejectsBadParams(t *testing.T) {
	for _, qs := range []string{
		"from=2026-13-01",
		"to=yesterday",
		"from=2026-12-03&to=2026-12-01",
		"groupBy=week",
		"from=2024-01-01&to=2026-12-01", // over a year: unbounded reads
	} {
		if code, _, raw := getUsage(t, newUsageHandler(&stubQuerier{}, nil), qs); code != http.StatusBadRequest {
			t.Errorf("%s: code = %d (%s), want 400", qs, code, raw)
		}
	}
}

func TestUsageStoreErrorIs502(t *testing.T) {
	code, _, _ := getUsage(t, newUsageHandler(&stubQuerier{err: errors.New("ddb down")}, nil), "")
	if code != http.StatusBadGateway {
		t.Fatalf("code = %d, want 502", code)
	}
}

func itoaTest(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// At 21:00 Central on Dec 6 it is already Dec 7 in UTC. Days and the default
// range follow Central, but the limit's "today" stays the UTC day the
// CloudWatch alarm counts.
func TestUsageDaysInLocalTimeLimitsInUTC(t *testing.T) {
	central, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatal(err)
	}
	evening := time.Date(2026, 12, 7, 3, 0, 0, 0, time.UTC) // Dec 6, 21:00 CST
	q := &stubQuerier{items: map[string][]usagestore.Item{"star": {
		item("star", "late", time.Date(2026, 12, 7, 2, 0, 0, 0, time.UTC), claude(100, 0, 0)), // Dec 6 20:00 CST
		item("star", "noon", time.Date(2026, 12, 6, 18, 0, 0, 0, time.UTC), claude(10, 0, 0)), // Dec 6 12:00 CST
	}}}
	h := newUsageHandler(q, usage.Limits{"star": {DailyTokens: 1000, MonthlyCostUSD: 10}})
	h.Loc = central
	h.Now = func() time.Time { return evening }

	_, body, raw := getUsage(t, h, "")
	if len(body.Series) != 1 || body.Series[0].Period != "2026-12-06" || body.Series[0].InputTokens != 110 {
		t.Fatalf("series = %+v, want both queries on Central day 2026-12-06: %s", body.Series, raw)
	}
	if got := body.Limits["star"].TodayTokens; got != 100 {
		t.Fatalf("todayTokens = %d, want 100: only the query after UTC midnight", got)
	}
	if c := q.calls[0]; !c.from.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, central)) ||
		!c.to.Equal(time.Date(2026, 12, 7, 0, 0, 0, 0, central).Add(-time.Nanosecond)) {
		t.Fatalf("range = %v..%v, want Central Dec 1 through the end of Central Dec 6", c.from, c.to)
	}
}

func TestUsageSavedLimitOverridesTerraform(t *testing.T) {
	q := &stubQuerier{saved: usage.Limits{"star": {DailyTokens: 50, MonthlyCostUSD: 3}}}
	limits := usage.Limits{"star": {DailyTokens: 1000, MonthlyCostUSD: 10}, "coupa": {DailyTokens: 7, MonthlyCostUSD: 7}}
	_, body, _ := getUsage(t, newUsageHandler(q, limits), "team=all")
	if s := body.Limits["star"]; s.DailyTokens != 50 || s.MonthlyCostUSD != 3 {
		t.Fatalf("star = %+v, want the saved 50 / $3 over Terraform's", s)
	}
	if c := body.Limits["coupa"]; c.DailyTokens != 7 {
		t.Fatalf("coupa = %+v, want Terraform's 7 when nothing is saved", c)
	}
}

func putLimit(t *testing.T, h *UsageHandler, slug, body string) int {
	t.Helper()
	rr := chi.NewRouter()
	rr.Put("/v1/admin/usage/limits/{team}", h.SetLimit)
	r := httptest.NewRequest(http.MethodPut, "/v1/admin/usage/limits/"+slug, strings.NewReader(body))
	rec := httptest.NewRecorder()
	rr.ServeHTTP(rec, r.WithContext(usageReq(t, "").Context()))
	return rec.Code
}

func TestSetLimit(t *testing.T) {
	q := &stubQuerier{}
	h := newUsageHandler(q, nil)
	if code := putLimit(t, h, "coupa", `{"dailyTokens": 2000, "monthlyCostUSD": 4.5}`); code != http.StatusNoContent {
		t.Fatalf("code = %d, want 204", code)
	}
	if got := q.saved["coupa"]; got != (usage.Limit{DailyTokens: 2000, MonthlyCostUSD: 4.5}) {
		t.Fatalf("saved = %+v", q.saved)
	}
	for _, c := range []struct {
		team, body string
		want       int
	}{
		{"hr", `{"dailyTokens": 1, "monthlyCostUSD": 1}`, http.StatusForbidden},
		{"star", `{"dailyTokens": 0, "monthlyCostUSD": 1}`, http.StatusBadRequest},
		{"star", `{"dailyTokens": 1}`, http.StatusBadRequest},
		{"star", `nope`, http.StatusBadRequest},
	} {
		if code := putLimit(t, h, c.team, c.body); code != c.want {
			t.Errorf("%s %s: code = %d, want %d", c.team, c.body, code, c.want)
		}
	}
}

func TestUsageReturnsThePriceBasis(t *testing.T) {
	h := newUsageHandler(&stubQuerier{}, nil)
	h.Prices, h.PricesAsOf = usage.Prices{"claude": {In: 3.3, Out: 16.5}}, "2026-12-04"
	_, body, _ := getUsage(t, h, "")
	if body.Prices["claude"] != (usage.Price{In: 3.3, Out: 16.5}) || body.PricesAsOf != "2026-12-04" {
		t.Fatalf("prices = %+v as of %q, want the configured ones", body.Prices, body.PricesAsOf)
	}
}

func TestUsageRateIsOneCostPerMillionTokensPooledOverTeams(t *testing.T) {
	q := &stubQuerier{items: map[string][]usagestore.Item{
		"star": {
			item("star", "a", now.Add(-time.Hour), claude(900_000, 100_000, 4)),     // 1M tokens, $4
			item("star", "old", now.AddDate(0, 0, -45), claude(1_000_000, 0, 1000)), // outside 30 days
		},
		"coupa": {item("coupa", "b", now.AddDate(0, 0, -20), claude(500_000, 500_000, 6))}, // last month, in window
	}}
	// Scoped to star alone, the rate still pools coupa's usage: the same
	// dollar limit must mean the same tokens for every team.
	_, body, _ := getUsage(t, newUsageHandler(q, nil), "team=star")
	if body.Rate != 5 {
		t.Fatalf("rate = %v, want 5 ($10 over 2M tokens across teams)", body.Rate)
	}
	_, body, _ = getUsage(t, newUsageHandler(&stubQuerier{}, nil), "team=all")
	if body.Rate != 0 {
		t.Fatalf("rate = %v, want 0: no usage, so no rate to link limits by", body.Rate)
	}
}
