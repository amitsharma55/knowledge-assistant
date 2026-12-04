# ---- common ----
aws_region  = "us-east-1"
name_prefix = "ka"

tags = {
  Project   = "knowledge-assistant"
  ManagedBy = "terraform"
  Stack     = "foundation"
}

# ---- network ----
vpc_cidr       = "10.40.0.0/16"
subnet_count   = 2
subnet_newbits = 4
# use1-az3 cannot host an EKS control plane.
excluded_az_ids          = ["use1-az3"]
opensearch_ingress_cidrs = ["10.40.0.0/16"]

# ---- storage and secrets ----
docs_noncurrent_version_days = 30

# The image names deploy/k8s/*.yaml already use.
ecr_repositories = [
  "knowledge-assistant/chat-api",
  "knowledge-assistant/ingestion",
  "knowledge-assistant/ui",
]
ecr_image_tag_mutability = "MUTABLE"
ecr_scan_on_push         = true
ecr_keep_tagged_images   = 10
ecr_untagged_expiry_days = 1

anthropic_secret_name       = "ka/anthropic-api-key"
servicenow_secret_name      = "ka/servicenow-password"
secret_recovery_window_days = 7

# ---- iam ----
# Titan v2 for embeddings; gpt-oss-20b for rerank and query rewrite.
chat_api_bedrock_model_ids = [
  "amazon.titan-embed-text-v2:0",
  "openai.gpt-oss-20b-1:0",
]
ingestion_bedrock_model_ids = ["amazon.titan-embed-text-v2:0"]
lb_controller_policy_file   = "policies/aws-lb-controller-v3.5.0.json"

# The Claude answer model's cross-region inference profile (KA_LLM_MODE=bedrock).
# Must match KA_BEDROCK_CLAUDE_MODEL in deploy/k8s/base/chat-api.yaml. Confirmed
# ACTIVE in this account (2026-12-04); it routes to us-east-1/us-east-2/us-west-2.
chat_api_bedrock_inference_profile_ids = ["us.anthropic.claude-sonnet-4-6"]

# ---- budget ----
# Account-wide; the expected daily-environment spend is about $60/month, so
# the 100% alert is a deliberate monthly prompt.
budget_limit_usd               = 50
budget_time_unit               = "MONTHLY"
budget_actual_thresholds_pct   = [50, 80, 100]
budget_forecast_thresholds_pct = [100]

# ---- token usage ----
# Per-team limits: the alarms and the Admin Usage tab both read these. A team
# left out has no limit. Placeholder values -- set real ones per team.
usage_team_limits = {
  coupa = { daily_tokens = 2000000, monthly_cost_usd = 150 }
  star  = { daily_tokens = 500000, monthly_cost_usd = 40 }
  hr    = { daily_tokens = 300000, monthly_cost_usd = 25 }
}
# "Approaching" = 80% of a limit: the alarm fires and the Usage tab turns amber.
usage_alarm_fraction = 0.8

# ---- dns / tls ----
# Domain registered in Route 53 (its public hosted zone already exists). The
# app is served over HTTPS at app_hostname; ACM validates against this zone.
domain_name  = "knowledge-assistant.click"
app_hostname = "app.knowledge-assistant.click"
