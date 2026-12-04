package main

import (
	"context"
	"testing"

	"github.com/example/knowledge-assistant/services/chat-api/internal/config"
)

func TestUsageFromConfigOffBuildsNoStore(t *testing.T) {
	// Metering off must need no AWS: no region set, and still no error.
	t.Setenv("AWS_REGION", "")
	t.Setenv("AWS_DEFAULT_REGION", "")
	t.Setenv("AWS_CONFIG_FILE", "/nonexistent")
	u, err := usageFromConfig(context.Background(), config.Config{ModelPrices: `{"m":{"in":1,"out":1}}`})
	if err != nil {
		t.Fatal(err)
	}
	if u.Store != nil {
		t.Fatal("a store was built with KA_USAGE_TABLE unset")
	}
	if _, ok := u.Prices["m"]; !ok {
		t.Fatal("prices should still parse; the wrappers carry them regardless")
	}
}

func TestUsageFromConfigOnBuildsStore(t *testing.T) {
	t.Setenv("AWS_REGION", "us-east-1")
	u, err := usageFromConfig(context.Background(), config.Config{
		UsageTable: "ka-token-usage", UsageRetentionDays: 90,
		TeamUsageLimits: `{"star":{"daily_tokens":10,"monthly_cost_usd":1}}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if u.Store == nil || u.Store.Table != "ka-token-usage" || u.Store.RetentionDays != 90 {
		t.Fatalf("store = %+v", u.Store)
	}
	if u.Limits["star"].DailyTokens != 10 {
		t.Fatalf("limits = %+v", u.Limits)
	}
}

func TestUsageFromConfigRejectsBadJSON(t *testing.T) {
	// Startup exits on these rather than silently dropping prices or limits.
	for name, c := range map[string]config.Config{
		"prices": {ModelPrices: `{bad`},
		"limits": {TeamUsageLimits: `{bad`},
	} {
		if _, err := usageFromConfig(context.Background(), c); err == nil {
			t.Errorf("bad %s JSON should be an error", name)
		}
	}
}
