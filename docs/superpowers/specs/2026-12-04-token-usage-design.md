# Token usage ("tokenomics") — design

**Date:** 2026-12-04
**Status:** Draft for review
**Plan:** `docs/superpowers/plans/2026-12-04-token-usage.md`

## Goal

When the app runs in AWS, an admin can see what each query, day and month costs
in tokens and dollars, per team and per model, from the app's own Admin panel;
and someone is emailed before usage crosses a threshold. Locally none of this
runs.

The originating requirement asked for "model-specific tokenizers in a Lambda
function" in front of Bedrock, publishing CloudWatch metrics and alarms and
storing detail in DynamoDB. We meet every outcome of it **in-process in
chat-api** instead of with a Lambda: see [Why not a Lambda](#why-not-a-lambda).

## Decisions

1. **Claude answers move to Bedrock in AWS.** New `KA_LLM_MODE=bedrock`
   (ConverseStream). Local dev keeps `anthropic` (direct API). This puts every
   model call on one AWS bill and in Bedrock's native CloudWatch metrics, drops
   the Anthropic API key from the deployed path, and keeps client data inside
   the AWS account.
2. **Metering is a wrapper, not a service.** The Bedrock clients for rewrite,
   classify, rerank and query embedding take a one-method interface
   (`Converse` / `InvokeModel`). A metered wrapper with the same method records
   the exact `Usage` Bedrock returns. Callers don't change.
3. **One record per user query.** The chat handler starts a tally on the request
   context, every metered call adds to it, and the handler flushes it once at
   the end: one DynamoDB `PutItem` and one CloudWatch `PutMetricData` per query.
   The orchestrator (`internal/rag`) is not changed.
4. **AWS-only by configuration.** Metering is on only when `KA_USAGE_TABLE` is
   set, the same opt-in pattern as `KA_QUERYLOG_BUCKET`. Only
   `deploy/k8s/base/chat-api.yaml` sets it. Unset → no wrapper, no AWS clients,
   and `/v1/admin/usage` answers `{"enabled": false}` so the UI hides the tab.
5. **Metrics via `PutMetricData`, not EMF.** EKS has no log shipping to
   CloudWatch (no Fluent Bit / observability add-on), so EMF log lines would be
   lost. The IAM grant is conditioned on the `KA/Tokens` namespace.
6. **The dashboard lives in the existing Admin panel**, behind the existing
   `RequireAdmin` allowlist. It reads DynamoDB, which has per-query detail that
   CloudWatch metrics lack. CloudWatch keeps the alarms.

## Components

### Usage record (DynamoDB `ka-token-usage`, foundation stack)

On-demand billing, TTL attribute `expiresAt`.

| Key | Value |
|---|---|
| `pk` | `TEAM#<team>#<YYYY-MM>` — one partition per team-month, so a month report is a single `Query` |
| `sk` | `<fixed-width UTC timestamp, ns>#<queryId>` — sorts by time (RFC3339Nano trims zeros and would mis-sort); a date range is a `BETWEEN` on `sk` |

Attributes: `queryId`, `team`, `question` (truncated to 200 chars; same
privacy rules as the query log — see `2026-10-01-querylog-privacy.md`; like the query log, no user id is stored: usage is per team, never per person),
`inputTokens`, `outputTokens`, `costUSD`, `nearLimit` (bool), and `calls`: a list
of `{caller, model, inputTokens, outputTokens, costUSD, estimatedInput}` where
caller ∈ `rewrite | classify | embed | rerank | answer`.

Answer-path only. Ingestion/reseed embedding is not metered (`ponytail:` — add
an indexer-side tally if reseed cost ever matters; it's one Titan pass per seed).

### Metrics (CloudWatch namespace `KA/Tokens`)

Per query, one `PutMetricData` with the single dimension `Team` (the alarms are per team; per-model detail is in DynamoDB and `AWS/Bedrock`):
`InputTokens`, `OutputTokens`, `CostUSD`; plus `NearContextLimit` (0/1) with no
dimension, because one account-wide alarm watches it and an alarm only matches a
metric's exact dimensions.
Bedrock's own `AWS/Bedrock` metrics (`InputTokenCount`, `OutputTokenCount`,
`InvocationThrottles` by `ModelId`) come free once Claude is on Bedrock.

### Per-team limits

Each team has its own limits, set once in foundation `terraform.tfvars`:

```hcl
usage_team_limits = {
  coupa = { daily_tokens = 2000000, monthly_cost_usd = 150 }
  star  = { daily_tokens = 500000,  monthly_cost_usd = 40 }
  hr    = { daily_tokens = 300000,  monthly_cost_usd = 25 }
}
usage_alarm_fraction = 0.8 # "approaching" = 80% of a limit
```

(Numbers are placeholders; the owner sets real ones.) A `validation` block requires
every limit to be positive.

**One source, two readers.** Terraform builds the alarms from this map, and
also outputs it as JSON. The value then flows through the existing deploy
pipeline: foundation output → daily passthrough output → `deploy.sh render` →
`ka-config` ConfigMap → chat-api `KA_TEAM_USAGE_LIMITS`. The usage table name
reaches `KA_USAGE_TABLE` the same way, so neither value is typed into the
manifest.

Limits are **visibility and alerting, not enforcement.** Nobody is blocked
when a team goes over (see Out of scope).

### Alarms (foundation stack, SNS → `alert_emails`)

- **Per team** (`for_each` over `usage_team_limits`): `KA/Tokens` total tokens
  for `Team=<team>` over 1 day ≥ `daily_tokens × usage_alarm_fraction`.
- Any `NearContextLimit` in 5 minutes.
- Any `AWS/Bedrock InvocationThrottles` for the Claude model in 5 minutes.

The monthly cost limit is **not** a CloudWatch alarm, because a metric alarm
can't look back over a calendar month. The Usage tab shows month-to-date cost
against each team's limit and turns amber at `usage_alarm_fraction`. The
existing account-wide AWS Budget still covers total dollars. `ponytail:` add a
daily scheduled check that emails when a team passes its monthly fraction, if
looking at the tab isn't enough.

SNS email subscriptions need a one-time confirm click per address.

### Pre-flight estimate ("model-specific tokenizers")

Before each Bedrock call the wrapper estimates input tokens with a per-model
estimator:

- **gpt-oss-20b, Titan v2:** characters ÷ a per-model chars-per-token ratio.
  `ponytail:` ratio, not a BPE tokenizer. The stored `estimatedInput` vs actual
  `inputTokens` shows its error; swap in an o200k tokenizer for gpt-oss if the
  error is ever large enough to matter. These prompts are small and bounded.
- **Claude:** the same ratio first; only when that estimate passes 70% of the
  context limit, the exact Bedrock `CountTokens` call. That keeps an extra round
  trip off normal queries.

Over the configured fraction of the model's context limit (default 80%) the call
still goes through, `nearLimit` is set and `NearContextLimit` is emitted. We
warn rather than block: `KA_MAX_CONTEXT` already bounds the prompt, so this is
a tripwire for misconfiguration, not routine control.

### Cost

`costUSD = in/1e6 × inputPrice + out/1e6 × outputPrice`, prices per model from
`KA_MODEL_PRICES` (JSON, set in the k8s manifest). Prices come from the AWS
Bedrock pricing page for the deployed region. **No values are filled in yet;
confirm them before the first deploy.** A model with no price records tokens
with `costUSD` 0 and logs a warning once.

### Admin API and UI

`GET /v1/admin/usage?from=YYYY-MM-DD&to=YYYY-MM-DD&team=<slug|all>&groupBy=day|month`
returns `{enabled, totals, limits{team: {dailyTokens, todayTokens, monthlyCostUSD, monthCostUSD}}, series[], queries[]}`; `queries` is the most recent
100 in range. Team `all` queries each registered team's partitions (three teams;
a loop is fine).

The Admin panel gets a **Usage** tab, shown only when `enabled`:
summary cards (today, month to date), a **per-team limits strip** (today's
tokens vs `daily_tokens`, month-to-date cost vs `monthly_cost_usd`, amber at the
alarm fraction, red at 100%), a day/month table by team × model with CSS bars,
and a recent-queries list that expands to its per-caller breakdown.
No chart library.

## Open questions

1. **Admin scope across teams.** The review queue is scoped to the selected
   team. Should usage default to the selected team (recommended) with an
   "All teams" option, or always show all?
2. **Claude Sonnet 5.5 on Bedrock:** confirm the model / inference-profile ID,
   region availability, `CountTokens` support and default tokens-per-minute
   quota for this account before Task 2 ships.
3. **Retention:** default 400 days (`KA_USAGE_RETENTION_DAYS`, set by chat-api on each item's `expiresAt`) so a year-over-year
   month is visible. Shorter?

## Why not a Lambda

A Lambda between chat-api and Bedrock adds a network hop to rerank (already the
slowest retrieval step), cannot carry the answer stream well (Go on Lambda has no
native response streaming), and adds a function, an execution role, a build
artifact and an IAM swap. In-process meets the same outcomes. A shared gateway
starts to pay off only when several apps call Bedrock; this is one app.

## Out of scope

Enforcing per-team limits (blocking or throttling a team over budget); ingestion-side metering; Cost Explorer
reconciliation tooling; any CloudWatch dashboard (the Admin tab replaces it).
