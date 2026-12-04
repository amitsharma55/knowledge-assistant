# Token Usage Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** In AWS, meter every model call on the answer path (exact Bedrock token usage plus a pre-flight estimate), store one usage record per query in DynamoDB, publish per-team metrics with alarms, and show per-query/day/month usage in a Usage tab of the Admin panel. Locally, none of it runs.

**Architecture:** Claude answers move to Bedrock (`KA_LLM_MODE=bedrock`, ConverseStream). A metered wrapper implements the same one-method `Converse` / `InvokeModel` interfaces the Bedrock clients already take and adds each call's usage to a tally carried on the request context. `ChatHandler` starts the tally before `Orchestrator.Answer` and flushes it after: one DynamoDB `PutItem` and one CloudWatch `PutMetricData`. Everything is gated by `KA_USAGE_TABLE`.

**Tech Stack:** Go, aws-sdk-go-v2 (`bedrockruntime`, plus new `dynamodb` and `cloudwatch` service modules from the same SDK), React (existing `AdminPanel`), Terraform (foundation stack).

**Spec:** `docs/superpowers/specs/2026-12-04-token-usage-design.md`

## Global Constraints

- gofmt-clean Go; errors wrapped `fmt.Errorf("usage: context: %w", err)`; operator errors say how to fix.
- Tests: `httptest` for HTTP, hand-written `stubX` types in `*_test.go`; no AWS calls in tests.
- `internal/rag` is not modified. Metering attaches through context and wrappers only.
- With `KA_USAGE_TABLE` unset, startup creates no DynamoDB/CloudWatch client and wraps nothing.
- Recording never fails or delays a user's answer: flush errors are logged, not returned (same rule as `querylog.S3.Record`).
- Terraform values live in `terraform.tfvars`; never run `terraform apply`/`init` against the real backend. Use `make tf-check`.
- `services/chat-api/internal/config/config.go` has uncommitted edits and an open vim swap file (`.config.go.swp`). Commit or stash those before Task 6 touches the file.

## Review Focus

- Client disconnect mid-answer: `r.Context()` is cancelled, so the flush must use `context.WithoutCancel` or the record is lost. Pinned by a Task 5 test that cancels the request context and asserts the sink still received the record.
- Usage from a stream: the Claude client must read token counts from the ConverseStream `metadata` event, which arrives *after* the last text delta. Pinned by Task 2.
- Feature off: no tally on context → wrappers pass straight through and add nothing. Pinned by Task 3 (nil tally) and Task 6 (startup with no `KA_USAGE_TABLE` builds no AWS clients).
- Concurrency: retrieval runs embeds for several queries in parallel (`searchAll`), so `Tally.Add` must be safe for concurrent use. Pinned by a Task 1 `-race` test.
- Admin-only: `/v1/admin/usage` must sit behind `RequireAdmin`. Pinned by a Task 7 test (non-admin → 403).
- Per-team limits have one source (`usage_team_limits` in foundation tfvars). A team missing from the map shows "no limit" rather than 0% or a divide-by-zero. Pinned by Task 7 (team absent → `limits` omits it) and Task 8 (renders "no limit").
- Malformed `KA_TEAM_USAGE_LIMITS` JSON exits at startup instead of silently dropping limits. Pinned by Task 6.

---

### Task 1: `internal/usage` — tally, prices, estimator

**Files:** create `internal/usage/usage.go`, `internal/usage/usage_test.go`

- [ ] `Call{Caller, Model string; EstimatedInput, InputTokens, OutputTokens int; CostUSD float64}`.
- [ ] `Tally` (mutex-guarded): `Start(ctx, team, user, queryID, question) (context.Context, *Tally)`, `Add(ctx, Call)` (no-op when ctx has no tally), `From(ctx) *Tally`, `Totals()`, `NearLimit` flag.
- [ ] `Prices` parsed from JSON `{"<modelId>": {"in": <usd per 1M>, "out": <usd per 1M>}}`; `Cost(model, in, out)`; unknown model → 0 and a one-time warning.
- [ ] `Estimate(model, text) int` with a per-model chars-per-token table (`ponytail:` ratio, not BPE; upgrade path in the spec).
- [ ] Tests: concurrent `Add` under `-race`, missing tally is a no-op, cost math, bad price JSON returns an error.

### Task 2: Bedrock Claude LLM (`KA_LLM_MODE=bedrock`)

**Files:** create `services/chat-api/internal/bedrock/claude.go` and `claude_test.go`

- [ ] `Claude{Model string; MaxTokens int; api streamer; Prices usage.Prices}` implements `rag.LLM`. It maps `rag.Prompt` (system + history + user) to `ConverseStreamInput` and forwards text deltas as `token` events, the same as `anthropic.Client`.
- [ ] `streamer` is a narrow interface over ConverseStream that yields events, so a test can feed canned deltas plus a metadata event. Wrap the SDK event stream behind it in one small adapter.
- [ ] Reads `Usage` from the metadata event and calls `usage.Add(ctx, Call{Caller: "answer", ...})`.
- [ ] Pre-flight: ratio estimate; above 70% of `KA_CLAUDE_CONTEXT_LIMIT`, call `CountTokens` for the exact count; above `KA_NEAR_LIMIT_FRACTION` (default 0.8), set `NearLimit`. Never block.
- [ ] Tests: deltas stream in order, usage recorded after the last delta, a stream error is returned wrapped, the CountTokens path runs only above the 70% mark.

### Task 3: Metered wrappers for Converse / InvokeModel

**Files:** create `internal/usage/bedrock.go`, `internal/usage/bedrock_test.go`

- [ ] `Converser{Next converser; Caller string; Prices}`: estimate, call `Next.Converse`, `Add` from `out.Usage`.
- [ ] `Invoker{Next invoker; Prices}` for Titan embed: reads `inputTextTokenCount` from the response body; caller `embed`.
- [ ] Tests: usage recorded with the right caller and model, errors pass through unchanged, no tally → pure passthrough.

### Task 4: `usagestore` — DynamoDB + CloudWatch sink

**Files:** create `services/chat-api/internal/usagestore/store.go` and `store_test.go`

- [ ] `Store{DB dynamoAPI; CW cloudwatchAPI; Table string; RetentionDays int; Log}`. Narrow interfaces, same as `querylog`'s `putter`.
- [ ] `Record(ctx, *usage.Tally)`: one `PutItem` with the item shape from the spec (pk `TEAM#<team>#<YYYY-MM>`, sk `<ts>#<queryId>`, question truncated to 200 chars, `expiresAt`), then one `PutMetricData` in namespace `KA/Tokens`. Errors are logged and never returned.
- [ ] `Query(ctx, team, from, to) ([]Item, error)`: `Query` on pk per month in range with `sk BETWEEN`, paginated.
- [ ] Tests with `stubDynamo` / `stubCloudWatch`: item keys and attributes, metric dimensions, a month-spanning range queries two partitions.

### Task 5: Hook into `ChatHandler`

**Files:** modify `services/chat-api/internal/handler/chat.go` and `chat_test.go`

- [ ] `ChatHandler` gets `Usage *usagestore.Store` (nil = off).
- [ ] Around the `Answer` call at `chat.go:107`: when `Usage != nil`, `usage.Start(...)` with team/user from the existing context helpers and a new `queryId`; after the answer completes, `Usage.Record(context.WithoutCancel(ctx), tally)`.
- [ ] Tests: nil store leaves behavior unchanged; a cancelled request still records.

### Task 6: Config + startup wiring

**Files:** modify `services/chat-api/internal/config/config.go`, `services/chat-api/cmd/server/main.go`, `internal/awsx/awsx.go`, `.env.example`

- [ ] Config: `UsageTable` (`KA_USAGE_TABLE`), `TeamUsageLimits` (`KA_TEAM_USAGE_LIMITS`, JSON `{"<team>": {"daily_tokens": n, "monthly_cost_usd": x}}`, the same shape Terraform outputs), `UsageAlarmFraction` (`KA_USAGE_ALARM_FRACTION`), `UsageRetentionDays`, `ModelPrices` (`KA_MODEL_PRICES`), `BedrockClaudeModel` (`KA_BEDROCK_CLAUDE_MODEL`), `ClaudeContextLimit`, `NearLimitFraction`.
- [ ] `awsx`: `DynamoDB(ctx)` and `CloudWatch(ctx)` constructors, same shape as `awsx.S3`.
- [ ] `main.go`:
  - add a `case "bedrock"` to the LLM switch;
  - when `UsageTable != ""`, wrap the Bedrock clients passed to `rerank.NewBedrock`, `rewrite.NewBedrock`, `classify.NewBedrock` and the embedder with the Task 3 wrappers, and build the store;
  - otherwise build none of it;
  - bad `KA_MODEL_PRICES` or `KA_TEAM_USAGE_LIMITS` JSON exits non-zero at startup.
- [ ] `go test ./... && go vet ./... && make lint`.

### Task 7: `GET /v1/admin/usage`

**Files:** create `services/chat-api/internal/handler/usage.go` and `usage_test.go`; modify `main.go` (route on `adminAuthed`)

- [ ] Store nil → `200 {"enabled": false}`.
- [ ] Otherwise parse `from`, `to` (default: month to date), `team` (`all` loops over registry teams), and `groupBy` (`day|month`). Return `{enabled, totals, limits, series[{period, team, model, inputTokens, outputTokens, costUSD}], queries[≤100 newest]}`, aggregated in Go.
- [ ] `limits`: for each team in scope that has a configured limit, `{dailyTokens, todayTokens, monthlyCostUSD, monthCostUSD, alarmFraction}`. Today and month-to-date are always computed (one extra month query per team), whatever `from`/`to` is.
- [ ] Tests: disabled response, non-admin gets 403, grouping by day vs month, bad dates give 400, limits for a configured team, a team with no limit is omitted.

### Task 8: Usage tab in the Admin panel

**Files:** modify `ui/src/api.js`, `ui/src/components/AdminPanel.jsx`; create `ui/src/components/UsagePanel.jsx` and `UsagePanel.test.jsx`

- [ ] `getUsage(team, params)` in `api.js`.
- [ ] `AdminPanel` gains Review | Usage tabs. It fetches usage once and hides the Usage tab when `enabled` is false.
- [ ] `UsagePanel`:
  - cards: today and month to date;
  - per-team limits strip: today's tokens vs daily limit and month-to-date cost vs monthly limit, as bars. Amber at `alarmFraction`, red at ≥100%, "no limit" when the team isn't configured;
  - day/month toggle with a team × model table and CSS width bars;
  - recent queries that expand to per-caller rows;
  - date range and team filter (default: the selected team; see spec open question 1).
- [ ] Tests: tab hidden when disabled, totals render, a query row expands, limit bar colour at 50% / 85% / 110%, "no limit" text. `npm --prefix ui test && npm --prefix ui run build`.

### Task 9: Terraform (foundation)

**Files:** create `terraform/foundation/usage.tf`; modify `iam.tf`, `variables.tf`, `terraform.tfvars`, `outputs.tf`, `tests/`

- [ ] `aws_dynamodb_table` (PAY_PER_REQUEST, `pk`/`sk` strings, TTL on `expiresAt`, point-in-time recovery on).
- [ ] chat-api role policy:
  - `dynamodb:PutItem` and `dynamodb:Query` on the table;
  - `cloudwatch:PutMetricData` with the condition `cloudwatch:namespace = KA/Tokens`;
  - `bedrock:CountTokens`;
  - the Claude inference-profile ARN plus its foundation-model ARNs in the profile's regions (new variable `chat_api_bedrock_inference_profile_ids`).
- [ ] Variables:
  - `usage_team_limits`: `map(object({ daily_tokens = number, monthly_cost_usd = number }))`, validated so every value is > 0;
  - `usage_alarm_fraction`: validated to 0 < f ≤ 1.
  - (No retention variable: chat-api sets each item's `expiresAt` from `KA_USAGE_RETENTION_DAYS`; Terraform only switches TTL on.)
- [ ] `aws_sns_topic` + email subscriptions from `alert_emails`.
- [ ] Alarms:
  - one per team via `for_each = var.usage_team_limits`: `KA/Tokens` `InputTokens` + `OutputTokens` (metric math sum) for `Team=<key>`, period 86400, threshold `daily_tokens × usage_alarm_fraction`, `treat_missing_data = notBreaching`;
  - near-context-limit;
  - Bedrock throttles.
- [ ] Outputs: `usage_table_name`, `usage_team_limits_json` (`jsonencode(var.usage_team_limits)`) and `usage_alarm_fraction`.
- [ ] `terraform test`: one alarm per team in the map, alarm threshold math, validation rejects a zero limit. `make tf-check` passes (fmt, validate, mocked tests, literal check).

### Task 9b: Pass the limits through to chat-api

**Files:** modify `terraform/daily/outputs.tf`, `deploy/k8s/deploy.sh`, `deploy/k8s/base/chat-api.yaml`, and the deploy script tests

- [ ] Daily stack: passthrough outputs `usage_table_name`, `usage_team_limits_json` and `usage_alarm_fraction` from `local.foundation`, the same pattern as `docs_bucket`.
- [ ] `deploy.sh render`: add `usage_table=`, `team_usage_limits=` and `usage_alarm_fraction=` literals to the `ka-config` ConfigMap generator.
- [ ] `chat-api.yaml`: `KA_USAGE_TABLE`, `KA_TEAM_USAGE_LIMITS` and `KA_USAGE_ALARM_FRACTION` from `configMapKeyRef` on `ka-config`, like `KA_OPENSEARCH_URL`.
- [ ] Extend the render test fixture (`DEPLOY_OUTPUTS_JSON`) with the three outputs; `make k8s-check` passes.

### Task 10: Deploy manifest + verification

**Files:** modify `deploy/k8s/base/chat-api.yaml`, `README.md`

- [ ] Env: `KA_LLM_MODE=bedrock`, `KA_BEDROCK_CLAUDE_MODEL`, `KA_MODEL_PRICES` (`KA_USAGE_TABLE` and `KA_TEAM_USAGE_LIMITS` come from Task 9b) (prices confirmed from the AWS pricing page; spec open question 2). Keep `KA_ANTHROPIC_SECRET_ID` for a quick rollback to `anthropic`.
- [ ] `make k8s-check`.
- [ ] Locally: `/check-answers` with `KA_LLM_MODE=bedrock` against the 2026-12-03 Sonnet 5.5 baseline. Needs AWS creds; metering stays off.
- [ ] On a live daily stack (owner runs it):
  - `smoke.sh`;
  - ask 3 questions and confirm 3 DynamoDB items and `KA/Tokens` datapoints;
  - Usage tab totals match the items, and each team's limit bars show the tfvars values;
  - confirm the SNS subscription emails.
