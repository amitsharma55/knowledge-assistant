#!/usr/bin/env bash
# Runs smoke.sh against fake kubectl/curl/terraform returning healthy values;
# asserts it reports success for a TLS stack (the live shape: 2 controller
# replicas, HTTP redirected to HTTPS on the app hostname) and an HTTP-only one.
# Proves the check logic, not a live cluster.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../../.." && pwd)
export PATH="$here/fake-cli:$PATH"
out=$(mktemp)
check() {
  if "$root/deploy/k8s/smoke.sh" >"$out" 2>&1 && grep -q "all smoke checks passed" "$out"; then
    echo "PASS  smoke: $1"
  else
    echo "smoke_test FAILED ($1):"; cat "$out"; exit 1
  fi
}
check "TLS stack checks https://<app_hostname> on this ALB"
KA_FAKE_CERT="" check "HTTP-only stack checks http://<ALB>"
echo "smoke_test passed"
