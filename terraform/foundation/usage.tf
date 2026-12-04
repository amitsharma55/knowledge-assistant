# Token usage: the per-query cost record chat-api writes, and the alarms that
# email when a team approaches its limits. Foundation, not daily: the record
# must outlive the nightly destroy, and chat-api's role (IAM lives here) writes
# to it.

locals {
  # chat-api's own metrics. Must match usagestore.Namespace in
  # services/chat-api/internal/usagestore; the IAM grant is scoped to it.
  usage_metric_namespace = "KA/Tokens"
}

# pk = TEAM#<team>#<YYYY-MM>, sk = <fixed-width UTC time>#<queryId>: a team's
# month is one Query and a date range is a BETWEEN on sk. chat-api sets
# expiresAt from KA_USAGE_RETENTION_DAYS; this only switches TTL on.
resource "aws_dynamodb_table" "usage" {
  name         = "${var.name_prefix}-token-usage"
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "pk"
  range_key    = "sk"

  # It is the cost record: losing it loses the reports.
  deletion_protection_enabled = true

  attribute {
    name = "pk"
    type = "S"
  }

  attribute {
    name = "sk"
    type = "S"
  }

  ttl {
    attribute_name = "expiresAt"
    enabled        = true
  }

  point_in_time_recovery {
    enabled = true
  }
}

resource "aws_sns_topic" "usage_alerts" {
  name = "${var.name_prefix}-usage-alerts"
}

# Email subscriptions stay pending until each address clicks the confirmation
# AWS sends; until then that address gets nothing.
resource "aws_sns_topic_subscription" "usage_alerts" {
  for_each = toset(var.alert_emails)

  topic_arn = aws_sns_topic.usage_alerts.arn
  protocol  = "email"
  endpoint  = each.value
}

# One alarm per limited team: today's input + output tokens against
# daily_tokens x usage_alarm_fraction. A one-day period is aligned to UTC
# midnight, matching the Usage tab's "today". A quiet day has no datapoints,
# which is not a breach.
resource "aws_cloudwatch_metric_alarm" "team_daily_tokens" {
  for_each = var.usage_team_limits

  alarm_name          = "${var.name_prefix}-usage-${each.key}-daily-tokens"
  alarm_description   = "Team ${each.key} has used ${var.usage_alarm_fraction * 100}% of its ${each.value.daily_tokens} daily-token limit (usage_team_limits)."
  comparison_operator = "GreaterThanOrEqualToThreshold"
  evaluation_periods  = 1
  threshold           = each.value.daily_tokens * var.usage_alarm_fraction
  treat_missing_data  = "notBreaching"
  alarm_actions       = [aws_sns_topic.usage_alerts.arn]

  metric_query {
    id          = "total"
    expression  = "input + output"
    label       = "Tokens"
    return_data = true
  }

  dynamic "metric_query" {
    for_each = { input = "InputTokens", output = "OutputTokens" }

    content {
      id = metric_query.key

      metric {
        namespace   = local.usage_metric_namespace
        metric_name = metric_query.value
        dimensions  = { Team = each.key }
        period      = 86400
        stat        = "Sum"
      }
    }
  }
}

# A prompt neared its model's context limit. KA_MAX_CONTEXT should prevent
# this, so any occurrence means misconfiguration. Account-wide: the metric has
# no Team dimension (the DynamoDB record says which team).
resource "aws_cloudwatch_metric_alarm" "near_context_limit" {
  alarm_name          = "${var.name_prefix}-usage-near-context-limit"
  alarm_description   = "A prompt neared its model's context limit; check KA_MAX_CONTEXT and the Usage tab's near-limit queries."
  namespace           = local.usage_metric_namespace
  metric_name         = "NearContextLimit"
  statistic           = "Sum"
  period              = 300
  evaluation_periods  = 1
  comparison_operator = "GreaterThanThreshold"
  threshold           = 0
  treat_missing_data  = "notBreaching"
  alarm_actions       = [aws_sns_topic.usage_alerts.arn]
}

# Bedrock throttling on any model chat-api calls: answers slow down or fail
# before any token limit is reached.
#
# ponytail: assumes AWS/Bedrock reports inference-profile calls under the
# profile id as ModelId. Check the first deploy's metrics; if it reports the
# foundation model id instead, key these alarms on that.
resource "aws_cloudwatch_metric_alarm" "bedrock_throttles" {
  for_each = toset(concat(var.chat_api_bedrock_model_ids, var.chat_api_bedrock_inference_profile_ids))

  alarm_name          = "${var.name_prefix}-bedrock-throttles-${replace(each.value, ":", "-")}"
  alarm_description   = "Bedrock is throttling ${each.value}; request a quota increase or reduce load."
  namespace           = "AWS/Bedrock"
  metric_name         = "InvocationThrottles"
  dimensions          = { ModelId = each.value }
  statistic           = "Sum"
  period              = 300
  evaluation_periods  = 1
  comparison_operator = "GreaterThanThreshold"
  threshold           = 0
  treat_missing_data  = "notBreaching"
  alarm_actions       = [aws_sns_topic.usage_alerts.arn]
}
