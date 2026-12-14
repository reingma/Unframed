# Alarms that email var.alarm_email (ENG-60). Each watches one standard
# metric, so the eight across both environments, with build.tf's, stay inside
# CloudWatch's free 10 alarms. A failed deploy or invalidation fails its GitHub Actions run.

# CloudFront metrics live in us-east-1, and an alarm notifies a topic in its
# own region, so each region has a topic.
resource "aws_sns_topic" "alarms" {
  name = "${local.name_prefix}-alarms"
}

resource "aws_sns_topic" "edge_alarms" {
  provider = aws.us_east_1
  name     = "${local.name_prefix}-edge-alarms"
}

# AWS emails a confirmation link per subscription; alarms arrive once it is
# followed.
resource "aws_sns_topic_subscription" "alarms" {
  topic_arn = aws_sns_topic.alarms.arn
  protocol  = "email"
  endpoint  = var.alarm_email
}

resource "aws_sns_topic_subscription" "edge_alarms" {
  provider  = aws.us_east_1
  topic_arn = aws_sns_topic.edge_alarms.arn
  protocol  = "email"
  endpoint  = var.alarm_email
}

# Errors counts crashes and timeouts, not HTTP 5xx answers.
resource "aws_cloudwatch_metric_alarm" "function_errors" {
  for_each = {
    frontend = aws_lambda_function.frontend.function_name
    backend  = aws_lambda_function.backend.function_name
  }
  # The build Lambda's failures are retried; build.tf alarms on the ones that
  # exhaust their retries.

  alarm_name          = "${each.value}-errors"
  alarm_description   = "${each.value} crashed or timed out"
  namespace           = "AWS/Lambda"
  metric_name         = "Errors"
  dimensions          = { FunctionName = each.value }
  statistic           = "Sum"
  period              = 300
  evaluation_periods  = 1
  comparison_operator = "GreaterThanOrEqualToThreshold"
  threshold           = 1
  treat_missing_data  = "notBreaching"
  alarm_actions       = [aws_sns_topic.alarms.arn]
  ok_actions          = [aws_sns_topic.alarms.arn]
}

# Readers' 5xx pages, including Go's 503s, which are not Lambda errors.
resource "aws_cloudwatch_metric_alarm" "edge_5xx" {
  provider = aws.us_east_1

  alarm_name          = "${local.edge_name}-5xx"
  alarm_description   = "At least 5% of ${var.domain} answers were 5xx for 10 minutes"
  namespace           = "AWS/CloudFront"
  metric_name         = "5xxErrorRate"
  dimensions          = { DistributionId = aws_cloudfront_distribution.edge.id, Region = "Global" }
  statistic           = "Average"
  period              = 300
  evaluation_periods  = 2
  comparison_operator = "GreaterThanOrEqualToThreshold"
  threshold           = 5
  treat_missing_data  = "notBreaching"
  alarm_actions       = [aws_sns_topic.edge_alarms.arn]
  ok_actions          = [aws_sns_topic.edge_alarms.arn]
}
