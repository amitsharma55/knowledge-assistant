#!/usr/bin/env bash
# deploy.sh brings the app up on (or takes it down from) the daily EKS cluster.
# Every environment value comes from the daily stack's `terraform output`, so
# nothing here repeats what tfvars already set. Usage:
#   deploy.sh up   [image-tag]   # helm-install the ALB controller, apply workloads, reseed, print URL
#   deploy.sh down               # release the ALB and delete workloads (run before terraform destroy)
#   deploy.sh render [image-tag] # write the kustomize overlay only (offline; used by tests)
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
gen="$here/.generated"
daily="$here/../../terraform/daily"
# Pin to a chart version that supports the cluster's Kubernetes version; check
# with `helm search repo eks/aws-load-balancer-controller`. Chart 3.5.0 runs
# controller v3.5.0, matching foundation's lb_controller_policy_file
# (aws-lb-controller-v3.5.0.json): a newer chart can need a newer IAM policy
# (v3.7.1 adds ec2:ValidateSecurityGroupQuotasForInterface), so bump both together.
LBC_CHART_VERSION="${LBC_CHART_VERSION:-3.5.0}"

outputs_json() {
  if [ -n "${DEPLOY_OUTPUTS_JSON:-}" ]; then
    cat "$DEPLOY_OUTPUTS_JSON"
  else
    terraform -chdir="$daily" output -json
  fi
}

render() {
  local tag="${1:-latest}"
  local outputs
  outputs=$(outputs_json)
  out() { jq -r "$1" <<<"$outputs"; }
  local chat ui ingest os bucket
  chat=$(out '.ecr_repository_urls.value["knowledge-assistant/chat-api"]')
  ui=$(out '.ecr_repository_urls.value["knowledge-assistant/ui"]')
  ingest=$(out '.ecr_repository_urls.value["knowledge-assistant/ingestion"]')
  os=$(out '.opensearch_endpoint.value')
  bucket=$(out '.docs_bucket.value')
  local cert_arn
  cert_arn=$(out '.acm_certificate_arn.value')
  # Token usage config. `// empty` turns an output an older stack lacks into
  # "", not the string "null": an empty table leaves chat-api's metering off.
  local usage_table usage_limits usage_fraction
  usage_table=$(out '.usage_table_name.value // empty')
  usage_limits=$(out '.usage_team_limits_json.value // empty')
  usage_fraction=$(out '.usage_alarm_fraction.value // empty')
  mkdir -p "$gen"
  cat > "$gen/kustomization.yaml" <<YAML
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
# Stamp the namespace here so it applies to the generated ka-config ConfigMap
# too; the base manifests carry it in their own metadata, but a generator in
# this overlay would otherwise land in the default namespace.
namespace: knowledge-assistant
resources:
  - ../base
images:
  - name: ka/chat-api
    newName: $chat
    newTag: $tag
  - name: ka/ui
    newName: $ui
    newTag: $tag
  - name: ka/ingestion
    newName: $ingest
    newTag: $tag
configMapGenerator:
  - name: ka-config
    literals:
      - opensearch_url=https://$os
      - docs_bucket=$bucket
      - usage_table=$usage_table
      # Single-quoted: the limits are JSON, which must reach chat-api intact.
      - 'team_usage_limits=$usage_limits'
      - usage_alarm_fraction=$usage_fraction
    options:
      disableNameSuffixHash: true
YAML
  # Add the HTTPS listener and cert only when foundation exposes a cert ARN, so
  # `render` still works against a stack without TLS wired. The base Ingress
  # stays HTTP-only (keeping `kubectl kustomize base` valid offline); this
  # JSON6902 patch adds the 443 listener, attaches the cert, and redirects 80.
  # No host rule / second backend: the ALB matches the cert by SNI and still
  # routes everything to the UI Service (see the ingress gotcha in CLAUDE.md).
  if [ -n "$cert_arn" ] && [ "$cert_arn" != null ]; then
    cat >> "$gen/kustomization.yaml" <<YAML
patches:
  - target:
      kind: Ingress
      name: ka
    patch: |-
      - op: replace
        path: /metadata/annotations/alb.ingress.kubernetes.io~1listen-ports
        value: '[{"HTTP":80},{"HTTPS":443}]'
      - op: add
        path: /metadata/annotations/alb.ingress.kubernetes.io~1certificate-arn
        value: $cert_arn
      - op: add
        path: /metadata/annotations/alb.ingress.kubernetes.io~1ssl-redirect
        value: "443"
YAML
  fi
  echo "rendered overlay to $gen (tag $tag)"
}

# Point the app hostname at the freshly created ALB. The ALB's DNS name changes
# every daily cycle, so this UPSERTs a short-TTL CNAME each bring-up; a CNAME
# (not an alias A-record) means no canonical-hosted-zone lookup is needed.
dns_upsert() { # <zone_id> <hostname> <alb-dns-name>
  aws route53 change-resource-record-sets --hosted-zone-id "$1" --change-batch "$(
    cat <<JSON
{"Changes":[{"Action":"UPSERT","ResourceRecordSet":{"Name":"$2","Type":"CNAME","TTL":60,"ResourceRecords":[{"Value":"$3"}]}}]}
JSON
  )" >/dev/null
}

# Remove the app CNAME on teardown so a stale name never points at a dead ALB.
# Route 53 DELETE must echo the record's current value, so read it back first;
# if the record is already gone, do nothing.
dns_delete() { # <zone_id> <hostname>
  local cur
  cur=$(aws route53 list-resource-record-sets --hosted-zone-id "$1" \
    --query "ResourceRecordSets[?Name=='$2.' && Type=='CNAME'].ResourceRecords[0].Value | [0]" \
    --output text 2>/dev/null || true)
  if [ -z "$cur" ] || [ "$cur" = None ]; then
    return 0
  fi
  aws route53 change-resource-record-sets --hosted-zone-id "$1" --change-batch "$(
    cat <<JSON
{"Changes":[{"Action":"DELETE","ResourceRecordSet":{"Name":"$2","Type":"CNAME","TTL":60,"ResourceRecords":[{"Value":"$cur"}]}}]}
JSON
  )" >/dev/null
  echo "released DNS record $2"
}

up() {
  local tag="${1:-latest}"
  local outputs
  outputs=$(outputs_json)
  out() { jq -r "$1" <<<"$outputs"; }
  local cluster region vpc app_host zone_id
  cluster=$(out '.cluster_name.value')
  region=$(out '.region.value')
  vpc=$(out '.vpc_id.value')
  app_host=$(out '.app_hostname.value')
  zone_id=$(out '.route53_zone_id.value')

  aws eks update-kubeconfig --name "$cluster" --region "$region"

  # ALB controller into the kube-system SA 4a pre-bound via Pod Identity (no
  # IRSA annotation needed). Helm here, not Terraform, keeps the daily stack
  # AWS-provider-only and offline-testable.
  helm repo add eks https://aws.github.io/eks-charts >/dev/null 2>&1 || true
  helm repo update eks >/dev/null
  helm upgrade --install aws-load-balancer-controller eks/aws-load-balancer-controller \
    --version "$LBC_CHART_VERSION" \
    --namespace kube-system \
    --set clusterName="$cluster" \
    --set region="$region" \
    --set vpcId="$vpc" \
    --set serviceAccount.create=true \
    --set serviceAccount.name=aws-load-balancer-controller
  kubectl -n kube-system rollout status deploy/aws-load-balancer-controller --timeout=180s

  render "$tag"
  # A Job is immutable once created; on a re-run delete the previous one first.
  kubectl -n knowledge-assistant delete job reseed --ignore-not-found
  kubectl apply -k "$gen"
  # A re-deploy usually reuses the `latest` tag and the ConfigMap has a stable
  # name (disableNameSuffixHash), so `apply` leaves the Deployment spec
  # unchanged and no pods roll -- they keep the old image/config. Restart both
  # so every deploy actually picks up the freshly pushed images and any
  # ka-config change; rollout status then waits on the new ReplicaSet.
  kubectl -n knowledge-assistant rollout restart deploy/chat-api deploy/ui
  kubectl -n knowledge-assistant rollout status deploy/chat-api --timeout=180s
  kubectl -n knowledge-assistant rollout status deploy/ui --timeout=180s

  # Point DNS at the ALB and print the URL BEFORE waiting on reseed. The ALB is
  # provisioned by the controller as soon as the Ingress applies, independent of
  # reseed; a reseed failure must not suppress the URL/CNAME (it used to abort
  # `up` under `set -e` here, leaving a healthy ALB with no DNS record and no
  # printed URL -- the "DNS not showing" symptom).
  local host=""
  local i
  for i in $(seq 1 60); do
    host=$(kubectl -n knowledge-assistant get ingress ka \
      -o jsonpath='{.status.loadBalancer.ingress[0].hostname}' 2>/dev/null || true)
    [ -n "$host" ] && break
    sleep 5
  done
  if [ -n "$host" ]; then
    if [ -n "$app_host" ] && [ "$app_host" != null ] && [ -n "$zone_id" ] && [ "$zone_id" != null ]; then
      dns_upsert "$zone_id" "$app_host" "$host"
      echo "app: https://$app_host/  (ALB: $host)"
    else
      echo "app: http://$host/"
    fi
  else
    echo "ingress has no ALB hostname yet; check: kubectl -n knowledge-assistant get ingress ka"
  fi

  # Reseed last, and non-fatally: the index backs the corpus, but the Job's own
  # backoffLimit already retries through the OpenSearch warmup. If it still
  # fails, say so loudly (and how to re-run) rather than killing `up` after the
  # app is already reachable.
  if ! kubectl -n knowledge-assistant wait --for=condition=complete job/reseed --timeout=600s; then
    echo "WARNING: reseed did not complete; the corpus may be empty or stale." >&2
    echo "  logs:  kubectl -n knowledge-assistant logs job/reseed --all-containers" >&2
    echo "  retry: kubectl -n knowledge-assistant delete job reseed && kubectl apply -k '$gen'" >&2
  fi
}

down() {
  local outputs app_host zone_id
  outputs=$(outputs_json)
  out() { jq -r "$1" <<<"$outputs"; }
  app_host=$(out '.app_hostname.value')
  zone_id=$(out '.route53_zone_id.value')
  # Release the app CNAME before tearing the ALB down, so nothing resolves to a
  # dead load balancer between now and the next bring-up.
  if [ -n "$app_host" ] && [ "$app_host" != null ] && [ -n "$zone_id" ] && [ "$zone_id" != null ]; then
    dns_delete "$zone_id" "$app_host"
  fi

  # Delete the Ingress FIRST and wait: the controller runs its finalizer, which
  # deletes the real ALB and its ENIs. Skipping this makes 4a's later
  # `terraform destroy` hang on subnet/ENI dependencies. This is the primitive
  # 4c's evening-down sequences before destroying the daily stack.
  #
  # Bounded wait + finalizer fallback: the controller clears the
  # ingress.k8s.aws/resources finalizer in well under a minute once the ALB is
  # gone, but it can wedge forever retrying to delete a now-orphaned target
  # group that AWS briefly reports ResourceInUse -- an unbounded --wait then
  # hangs the whole teardown. By that point the ALB and its ENIs are already
  # gone (the finalizer is all that's left), so on timeout we strip the
  # finalizer: a bare empty target group holds no ENIs and never blocks
  # `terraform destroy`.
  if ! kubectl -n knowledge-assistant delete ingress ka --ignore-not-found --wait=true --timeout=120s; then
    echo "ingress delete timed out; stripping finalizer (ALB/ENIs are already gone)"
    kubectl -n knowledge-assistant patch ingress ka --type=merge \
      -p '{"metadata":{"finalizers":[]}}' 2>/dev/null || true
  fi
  kubectl delete namespace knowledge-assistant --ignore-not-found
  helm -n kube-system uninstall aws-load-balancer-controller >/dev/null 2>&1 || true
  echo "Ingress/ALB released and workloads deleted. Safe to 'terraform destroy' the daily stack."
}

cmd="${1:-up}"
shift || true
case "$cmd" in
  render) render "${1:-latest}" ;;
  up) up "${1:-latest}" ;;
  down) down ;;
  *) echo "usage: deploy.sh [up|down|render] [image-tag]" >&2; exit 2 ;;
esac
