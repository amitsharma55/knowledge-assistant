#!/usr/bin/env bash
# Renders the deploy overlay from fixture outputs (no AWS) and asserts the image
# refs and ka-config values landed. Uses kubectl kustomize (present) only.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../../.." && pwd)

export DEPLOY_OUTPUTS_JSON="$here/fixture-outputs.json"
"$root/deploy/k8s/deploy.sh" render v1.2.3

rendered=$(kubectl kustomize "$root/deploy/k8s/.generated")
fail=0
check() { if grep -q "$1" <<<"$rendered"; then echo "PASS  $2"; else echo "FAIL  $2"; fail=1; fi; }
check "knowledge-assistant/chat-api:v1.2.3"  "chat-api image rewritten with repo + tag"
check "knowledge-assistant/ui:v1.2.3"        "ui image rewritten"
check "knowledge-assistant/ingestion:v1.2.3" "ingestion image rewritten"
check "opensearch_url: https://vpc-ka-abc.us-east-1.es.amazonaws.com" "ka-config opensearch_url set with https scheme"
check "docs_bucket: ka-docs-123456789012"    "ka-config docs_bucket set"
check "name: ka-config"                      "ka-config named stably (no hash suffix)"
check "certificate-arn: arn:aws:acm:us-east-1:123456789012:certificate/ka-app-cert" "ingress carries the ACM cert ARN"
check '"HTTPS":443'                           "ingress opens the 443 listener"
check "ssl-redirect: \"443\""                 "ingress redirects HTTP to HTTPS"
# The generated ConfigMap must land in the app namespace; without the overlay's
# namespace transformer it would default to `default` and chat-api could not
# find it. The metadata `name: ka-config` line is immediately followed by the
# namespace, so a 1-line lookahead pins it (the configMapKeyRef in chat-api is
# not).
if grep -A1 'name: ka-config' <<<"$rendered" | grep -q 'namespace: knowledge-assistant'; then
  echo "PASS  ka-config lands in the knowledge-assistant namespace"
else
  echo "FAIL  ka-config not namespaced to knowledge-assistant"; fail=1
fi
# Token usage config: one source (foundation tfvars) reaches chat-api through
# ka-config. The limits JSON must survive YAML intact for chat-api to parse it.
check "usage_table: ka-token-usage"           "ka-config usage_table set"
check "usage_alarm_fraction: \"0.8\""          "ka-config usage_alarm_fraction set"
# kustomize writes the ConfigMap's data before its kind, so match the data line
# itself (two-space indent; the chat-api env ref reads "key: team_usage_limits").
limits=$(grep '^  team_usage_limits: ' <<<"$rendered" | sed 's/^  team_usage_limits: //; s/^'"'"'//; s/'"'"'$//' || true)
if [ "$(jq -c . <<<"$limits" 2>/dev/null)" = '{"coupa":{"daily_tokens":2000000,"monthly_cost_usd":150},"star":{"daily_tokens":500000,"monthly_cost_usd":40}}' ]; then
  echo "PASS  ka-config team_usage_limits is the JSON chat-api parses"
else
  echo "FAIL  team_usage_limits mangled: $limits"; fail=1
fi
# The KB review queue and approved uploads live in the docs bucket, so chat-api
# must read the same bucket name the reseed Job indexes from.
if grep -A4 'name: KA_REVIEW_BUCKET' <<<"$rendered" | grep -q 'key: docs_bucket'; then
  echo "PASS  chat-api KA_REVIEW_BUCKET reads ka-config docs_bucket"
else
  echo "FAIL  chat-api KA_REVIEW_BUCKET not sourced from docs_bucket"; fail=1
fi
for key in usage_table team_usage_limits usage_alarm_fraction; do
  check "key: $key" "chat-api reads $key from ka-config"
done

# A daily stack applied before token usage existed has none of these outputs:
# the values must render empty (metering off), never the string "null".
old=$(mktemp)
jq 'del(.usage_table_name, .usage_team_limits_json, .usage_alarm_fraction)' "$here/fixture-outputs.json" > "$old"
DEPLOY_OUTPUTS_JSON="$old" "$root/deploy/k8s/deploy.sh" render v1.2.3 >/dev/null
rm -f "$old"
legacy=$(kubectl kustomize "$root/deploy/k8s/.generated")
if grep -qE 'usage_table: (""|null|$)' <<<"$legacy" && ! grep -q 'null' <<<"$(grep -E 'usage_|team_usage' <<<"$legacy")"; then
  echo "PASS  missing usage outputs render empty, not \"null\""
else
  echo "FAIL  missing usage outputs: $(grep -E 'usage_table:|team_usage_limits:|usage_alarm_fraction:' <<<"$legacy")"; fail=1
fi

[ "$fail" -eq 0 ] || { echo "render_test FAILED"; exit 1; }
echo "render_test passed"
