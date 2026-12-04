package usage

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

func TestAddWithoutTallyIsNoop(t *testing.T) {
	// Metering off (local dev) means no tally on the context; wrappers still
	// call Add, which must not panic or record anywhere.
	ctx := context.Background()
	Add(ctx, Call{Caller: "rerank", InputTokens: 10})
	MarkNearLimit(ctx)
	if From(ctx) != nil {
		t.Fatal("From on a bare context should be nil")
	}
}

func TestTallyTotalsAcrossCalls(t *testing.T) {
	ctx, tally := Start(context.Background(), "star", "q-1", "what is the LA deadline?")
	Add(ctx, Call{Caller: "rewrite", Model: "m1", InputTokens: 100, OutputTokens: 10, CostUSD: 0.001})
	Add(ctx, Call{Caller: "answer", Model: "m2", InputTokens: 3000, OutputTokens: 400, CostUSD: 0.02})

	if From(ctx) != tally {
		t.Fatal("From should return the started tally")
	}
	in, out, cost := tally.Totals()
	if in != 3100 || out != 410 {
		t.Fatalf("totals = %d in / %d out, want 3100 / 410", in, out)
	}
	if cost < 0.0209 || cost > 0.0211 {
		t.Fatalf("cost = %v, want 0.021", cost)
	}
	if got := len(tally.Calls()); got != 2 {
		t.Fatalf("calls = %d, want 2", got)
	}
	if tally.Team != "star" || tally.QueryID != "q-1" {
		t.Fatalf("tally identity = %q/%q", tally.Team, tally.QueryID)
	}
}

func TestMarkNearLimit(t *testing.T) {
	ctx, tally := Start(context.Background(), "hr", "q", "x")
	if tally.NearLimit() {
		t.Fatal("new tally should not be near limit")
	}
	MarkNearLimit(ctx)
	if !tally.NearLimit() {
		t.Fatal("MarkNearLimit should set the flag")
	}
}

func TestConcurrentAdd(t *testing.T) {
	// searchAll embeds several rewritten queries in parallel, so Add races
	// unless the tally locks. Run with -race.
	ctx, tally := Start(context.Background(), "coupa", "q", "x")
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			Add(ctx, Call{Caller: "embed", InputTokens: 2})
		}()
	}
	wg.Wait()
	if in, _, _ := tally.Totals(); in != 100 {
		t.Fatalf("input total = %d, want 100", in)
	}
}

func TestQuestionTruncated(t *testing.T) {
	_, tally := Start(context.Background(), "star", "q", strings.Repeat("é", 300))
	if n := len([]rune(tally.Question)); n != 200 {
		t.Fatalf("question runes = %d, want 200", n)
	}
}

func TestParsePricesAndCost(t *testing.T) {
	p, err := ParsePrices(`{"m1": {"in": 3, "out": 15}}`)
	if err != nil {
		t.Fatal(err)
	}
	cost, ok := p.Cost("m1", 1_000_000, 100_000)
	if !ok || cost != 4.5 {
		t.Fatalf("cost = %v ok=%v, want 4.5 true", cost, ok)
	}
	if cost, ok := p.Cost("unknown", 1000, 1000); ok || cost != 0 {
		t.Fatalf("unknown model cost = %v ok=%v, want 0 false", cost, ok)
	}
}

func TestParsePricesEmptyIsNone(t *testing.T) {
	p, err := ParsePrices("")
	if err != nil || len(p) != 0 {
		t.Fatalf("ParsePrices(\"\") = %v, %v; want empty, nil", p, err)
	}
}

func TestParsePricesRejectsBadInput(t *testing.T) {
	for _, s := range []string{`{not json`, `{"m1": {"in": -1, "out": 1}}`} {
		if _, err := ParsePrices(s); err == nil {
			t.Errorf("ParsePrices(%q) should fail", s)
		}
	}
}

func TestEstimateIsModelSpecific(t *testing.T) {
	text := strings.Repeat("a", 700)
	claude := Estimate("us.anthropic.claude-sonnet-5-5", text)
	gptoss := Estimate("openai.gpt-oss-20b-1:0", text)
	if claude <= gptoss {
		t.Fatalf("claude estimate %d should exceed gpt-oss %d (fewer chars per token)", claude, gptoss)
	}
	if Estimate("anything", "") != 0 {
		t.Fatal("empty text should estimate 0")
	}
	if Estimate("anything", "a") != 1 {
		t.Fatal("a single char should round up to 1 token")
	}
}

func TestCostOrWarnWarnsOncePerModel(t *testing.T) {
	// An unpriced model would otherwise either spam the log on every call or
	// show $0 on the dashboard with no hint that the price is missing.
	var buf strings.Builder
	log := slog.New(slog.NewTextHandler(&buf, nil))
	p := Prices{"m1": {In: 1, Out: 1}}

	if got := p.CostOrWarn(log, "m1", 1_000_000, 0); got != 1 {
		t.Fatalf("priced cost = %v, want 1", got)
	}
	for i := 0; i < 3; i++ {
		if got := p.CostOrWarn(log, "unpriced-model-x", 10, 10); got != 0 {
			t.Fatalf("unpriced cost = %v, want 0", got)
		}
	}
	if n := strings.Count(buf.String(), "unpriced-model-x"); n != 1 {
		t.Fatalf("warnings for unpriced model = %d, want 1:\n%s", n, buf.String())
	}
}

func TestParseLimits(t *testing.T) {
	// The exact shape Terraform's jsonencode(var.usage_team_limits) emits.
	l, err := ParseLimits(`{"coupa":{"daily_tokens":2000000,"monthly_cost_usd":150},"hr":{"daily_tokens":300000,"monthly_cost_usd":25.5}}`)
	if err != nil {
		t.Fatal(err)
	}
	if l["coupa"].DailyTokens != 2000000 || l["hr"].MonthlyCostUSD != 25.5 {
		t.Fatalf("limits = %+v", l)
	}
	if _, ok := l["star"]; ok {
		t.Fatal("a team absent from the JSON must be absent from the map (shown as \"no limit\")")
	}
}

func TestParseLimitsEmptyIsNone(t *testing.T) {
	l, err := ParseLimits("  ")
	if err != nil || len(l) != 0 {
		t.Fatalf("ParseLimits(blank) = %v, %v; want empty, nil", l, err)
	}
}

func TestParseLimitsRejectsBadInput(t *testing.T) {
	for _, s := range []string{
		`{not json`,
		`{"star":{"daily_tokens":0,"monthly_cost_usd":10}}`,
		`{"star":{"daily_tokens":10,"monthly_cost_usd":-1}}`,
	} {
		if _, err := ParseLimits(s); err == nil {
			t.Errorf("ParseLimits(%q) should fail", s)
		}
	}
}
