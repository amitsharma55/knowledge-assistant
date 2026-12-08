// Package usage tallies model token usage for one user query. The chat handler
// starts a Tally on the request context; metered model clients add each call's
// exact Bedrock usage to it; the handler flushes it once when the answer ends.
// With no tally on the context (metering off, i.e. local dev) every function
// here is a no-op, so callers never branch on whether metering is enabled.
package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"
)

// Call is one model invocation. Caller is the pipeline step: rewrite,
// classify, embed, rerank or answer.
type Call struct {
	Caller         string  `json:"caller"`
	Model          string  `json:"model"`
	EstimatedInput int     `json:"estimatedInput"`
	InputTokens    int     `json:"inputTokens"`
	OutputTokens   int     `json:"outputTokens"`
	CostUSD        float64 `json:"costUSD"`
	// DurationMs is the call's wall time, request to last byte (for a
	// streamed answer, the whole stream).
	DurationMs int64 `json:"durationMs"`
}

// Tally is every call made while answering one query. It holds no user id,
// matching the query log: usage is reported per team, never per person. It is safe for
// concurrent use: retrieval embeds several rewritten queries in parallel.
type Tally struct {
	Team, QueryID, Question string
	Time                    time.Time

	mu        sync.Mutex
	calls     []Call
	nearLimit bool
}

// maxQuestion caps the stored question, matching the query log's privacy
// stance: enough to recognise a query on the dashboard, not a full transcript.
const maxQuestion = 200

type ctxKey struct{}

// Start attaches a new tally to ctx.
func Start(ctx context.Context, team, queryID, question string) (context.Context, *Tally) {
	if r := []rune(question); len(r) > maxQuestion {
		question = string(r[:maxQuestion])
	}
	t := &Tally{Team: team, QueryID: queryID, Question: question, Time: time.Now().UTC()}
	return context.WithValue(ctx, ctxKey{}, t), t
}

// From returns the tally on ctx, or nil when metering is off.
func From(ctx context.Context) *Tally {
	t, _ := ctx.Value(ctxKey{}).(*Tally)
	return t
}

// Add records c on ctx's tally, if any.
func Add(ctx context.Context, c Call) {
	if t := From(ctx); t != nil {
		t.mu.Lock()
		t.calls = append(t.calls, c)
		t.mu.Unlock()
	}
}

// MarkNearLimit flags that a prompt in this query neared its model's context
// limit, if metering is on.
func MarkNearLimit(ctx context.Context) {
	if t := From(ctx); t != nil {
		t.mu.Lock()
		t.nearLimit = true
		t.mu.Unlock()
	}
}

// Calls returns a copy of the recorded calls.
func (t *Tally) Calls() []Call {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]Call(nil), t.calls...)
}

// Totals sums input tokens, output tokens and cost over all calls.
func (t *Tally) Totals() (in, out int, cost float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, c := range t.calls {
		in += c.InputTokens
		out += c.OutputTokens
		cost += c.CostUSD
	}
	return in, out, cost
}

// NearLimit reports whether any prompt in this query neared its context limit.
func (t *Tally) NearLimit() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.nearLimit
}

// Price is USD per million tokens.
type Price struct {
	In  float64 `json:"in"`
	Out float64 `json:"out"`
}

// Prices maps a model id to its price.
type Prices map[string]Price

// ParsePrices reads KA_MODEL_PRICES: {"<modelId>": {"in": usdPer1M, "out": usdPer1M}}.
// Empty means no prices (tokens are still recorded, cost is 0).
func ParsePrices(s string) (Prices, error) {
	p := Prices{}
	if strings.TrimSpace(s) == "" {
		return p, nil
	}
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		return nil, fmt.Errorf("usage: KA_MODEL_PRICES is not valid JSON (want {\"<modelId>\": {\"in\": usdPer1M, \"out\": usdPer1M}}): %w", err)
	}
	for m, pr := range p {
		if pr.In < 0 || pr.Out < 0 {
			return nil, fmt.Errorf("usage: KA_MODEL_PRICES: negative price for %q", m)
		}
	}
	return p, nil
}

// Cost prices a call. ok is false when the model has no configured price, so
// the caller can warn instead of silently reporting $0 as real.
func (p Prices) Cost(model string, in, out int) (cost float64, ok bool) {
	pr, ok := p[model]
	if !ok {
		return 0, false
	}
	return float64(in)/1e6*pr.In + float64(out)/1e6*pr.Out, true
}

// warned remembers models already reported as unpriced, process-wide: one
// warning per model per process, not one per call.
var warned sync.Map

// CostOrWarn is Cost for callers that just record: an unpriced model costs 0
// and logs one warning naming the model, so a missing KA_MODEL_PRICES entry is
// visible without flooding the log.
func (p Prices) CostOrWarn(log *slog.Logger, model string, in, out int) float64 {
	cost, ok := p.Cost(model, in, out)
	if !ok {
		if _, seen := warned.LoadOrStore(model, true); !seen {
			if log == nil {
				log = slog.Default()
			}
			log.Warn("usage: no price for model; recording cost as 0 (add it to KA_MODEL_PRICES)", "model", model)
		}
	}
	return cost
}

// charsPerToken is matched by substring of the model id; the first hit wins.
//
// ponytail: chars-per-token ratios, not BPE tokenizers, and the starting values
// are uncalibrated guesses (Claude's tokenizer packs fewer chars per token than
// o200k). Every usage record stores estimatedInput next to the real count:
// recalibrate from those, and swap in an o200k tokenizer for gpt-oss if the
// error ever matters. Claude gets an exact CountTokens call near its limit.
var charsPerToken = []struct {
	match string
	ratio float64
}{
	{"claude", 3.5},
	{"gpt-oss", 4.0},
	{"titan-embed", 4.0},
}

const defaultCharsPerToken = 4.0

// Estimate guesses text's input token count for model before the call is sent.
func Estimate(model, text string) int {
	ratio := defaultCharsPerToken
	for _, r := range charsPerToken {
		if strings.Contains(model, r.match) {
			ratio = r.ratio
			break
		}
	}
	return int(math.Ceil(float64(len([]rune(text))) / ratio))
}

// Limit is one team's usage limits. They drive alerts and the Usage tab's
// limit bars; nothing is blocked when a team goes over.
type Limit struct {
	DailyTokens    int     `json:"daily_tokens"`
	MonthlyCostUSD float64 `json:"monthly_cost_usd"`
}

// Limits maps a team slug to its limits. A team that is absent has no limit.
type Limits map[string]Limit

// ParseLimits reads KA_TEAM_USAGE_LIMITS, which is Terraform's
// jsonencode(var.usage_team_limits): the single source for both the CloudWatch
// alarms and the Usage tab. Empty means no limits.
func ParseLimits(s string) (Limits, error) {
	l := Limits{}
	if strings.TrimSpace(s) == "" {
		return l, nil
	}
	if err := json.Unmarshal([]byte(s), &l); err != nil {
		return nil, fmt.Errorf("usage: KA_TEAM_USAGE_LIMITS is not valid JSON (want {\"<team>\": {\"daily_tokens\": n, \"monthly_cost_usd\": x}}): %w", err)
	}
	for team, lim := range l {
		if lim.DailyTokens <= 0 || lim.MonthlyCostUSD <= 0 {
			return nil, fmt.Errorf("usage: KA_TEAM_USAGE_LIMITS: limits for %q must be positive; set them in usage_team_limits in terraform/foundation/terraform.tfvars", team)
		}
	}
	return l, nil
}
