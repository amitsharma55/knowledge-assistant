package config

import "testing"

func TestLoadReadsServiceNow(t *testing.T) {
	t.Setenv("KA_SERVICENOW_MODE", "on")
	t.Setenv("KA_SERVICENOW_URL", "https://dev12345.service-now.com")
	t.Setenv("KA_SERVICENOW_USER", "svc")
	t.Setenv("KA_SERVICENOW_PASSWORD", "pw")
	t.Setenv("KA_TEAM_METADATA", `{"star":{"serviceNowGroup":"Star Reporting"}}`)
	c := Load()
	if c.ServiceNowMode != "on" || c.ServiceNowURL == "" || c.ServiceNowUser != "svc" {
		t.Errorf("ServiceNow config not loaded: %+v", c)
	}
	if c.ServiceNowLimit != 5 {
		t.Errorf("ServiceNowLimit default = %d, want 5", c.ServiceNowLimit)
	}
	if c.TeamMetadata == "" {
		t.Error("TeamMetadata not loaded from KA_TEAM_METADATA")
	}
}

func TestLoadUsageDefaultsAreOff(t *testing.T) {
	// Local dev sets none of these, and metering must stay off.
	c := Load()
	if c.UsageTable != "" || c.ModelPrices != "" || c.TeamUsageLimits != "" || c.BedrockClaudeModel != "" {
		t.Fatalf("usage config should default empty: %+v", c)
	}
	if c.UsageRetentionDays != 400 || c.UsageAlarmFraction != 0.8 || c.NearLimitFraction != 0.8 || c.ClaudeContextLimit != 0 {
		t.Fatalf("defaults: retention=%d alarm=%v near=%v limit=%d",
			c.UsageRetentionDays, c.UsageAlarmFraction, c.NearLimitFraction, c.ClaudeContextLimit)
	}
}

func TestLoadReadsUsage(t *testing.T) {
	t.Setenv("KA_USAGE_TABLE", "ka-token-usage")
	t.Setenv("KA_USAGE_RETENTION_DAYS", "90")
	t.Setenv("KA_MODEL_PRICES", `{"m":{"in":1,"out":2}}`)
	t.Setenv("KA_TEAM_USAGE_LIMITS", `{"star":{"daily_tokens":1,"monthly_cost_usd":1}}`)
	t.Setenv("KA_USAGE_ALARM_FRACTION", "0.9")
	t.Setenv("KA_BEDROCK_CLAUDE_MODEL", "us.anthropic.claude-x")
	t.Setenv("KA_CLAUDE_CONTEXT_LIMIT", "200000")
	t.Setenv("KA_NEAR_LIMIT_FRACTION", "0.75")
	c := Load()
	if c.UsageTable != "ka-token-usage" || c.UsageRetentionDays != 90 || c.ModelPrices == "" || c.TeamUsageLimits == "" ||
		c.UsageAlarmFraction != 0.9 || c.BedrockClaudeModel != "us.anthropic.claude-x" ||
		c.ClaudeContextLimit != 200000 || c.NearLimitFraction != 0.75 {
		t.Fatalf("usage config not loaded: %+v", c)
	}
}

func TestLoadReadsReviewBucket(t *testing.T) {
	if c := Load(); c.ReviewBucket != "" {
		t.Fatalf("ReviewBucket should default empty (in-memory queue), got %q", c.ReviewBucket)
	}
	t.Setenv("KA_REVIEW_BUCKET", "ka-docs-local")
	if c := Load(); c.ReviewBucket != "ka-docs-local" {
		t.Fatalf("ReviewBucket = %q", c.ReviewBucket)
	}
}
