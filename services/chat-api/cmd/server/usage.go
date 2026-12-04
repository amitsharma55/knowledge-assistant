package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/example/knowledge-assistant/internal/awsx"
	"github.com/example/knowledge-assistant/internal/usage"
	"github.com/example/knowledge-assistant/services/chat-api/internal/config"
	"github.com/example/knowledge-assistant/services/chat-api/internal/usagestore"
)

// usageSetup is the token-metering configuration resolved at startup.
type usageSetup struct {
	Prices usage.Prices
	Limits usage.Limits
	// Store is nil unless KA_USAGE_TABLE is set (AWS deploys). Nil means no
	// tally is ever started, so the metered clients stay passthroughs and
	// nothing needs AWS.
	Store *usagestore.Store
}

// usageFromConfig parses prices and limits and, only when a usage table is
// configured, builds the DynamoDB/CloudWatch store. Bad JSON is an error so
// startup fails loudly instead of silently recording $0 or dropping limits.
func usageFromConfig(ctx context.Context, cfg config.Config) (usageSetup, error) {
	var u usageSetup
	var err error
	if u.Prices, err = usage.ParsePrices(cfg.ModelPrices); err != nil {
		return u, err
	}
	if u.Limits, err = usage.ParseLimits(cfg.TeamUsageLimits); err != nil {
		return u, err
	}
	if cfg.UsageTable == "" {
		return u, nil
	}
	db, err := awsx.DynamoDB(ctx)
	if err != nil {
		return u, fmt.Errorf("usage store: %w", err)
	}
	cw, err := awsx.CloudWatch(ctx)
	if err != nil {
		return u, fmt.Errorf("usage store: %w", err)
	}
	u.Store = &usagestore.Store{DB: db, CW: cw, Table: cfg.UsageTable, RetentionDays: cfg.UsageRetentionDays}
	return u, nil
}

// metered wraps a Bedrock Converse client so the call's usage reaches the
// query's tally. Wrapping is unconditional: with metering off no tally exists
// and the wrapper is a passthrough.
func metered(caller string, client usage.ConverseAPI, u usageSetup, log *slog.Logger) usage.Converser {
	return usage.Converser{Next: client, Caller: caller, Prices: u.Prices, Log: log}
}
