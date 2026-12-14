# Upload-triggered builds (ADR 0015). Content bucket events go to the build
# queue, whose batches invoke the build Lambda; reloads and deploys queue
# messages there too. The build publishes a snapshot with a conditional
# pointer flip, invalidates the distribution and publishes its events to the
# content-events topic. Batches that keep failing move to the failure queue,
# which alarms.

locals {
  build_name = "${local.name_prefix}-build"
  # AWS recommends a visibility timeout of six times the function timeout for
  # queue-triggered functions; a failed batch is retried after it.
  build_timeout = 120
}

resource "aws_sqs_queue" "builds_failed" {
  name                      = "${local.build_name}s-failed"
  sqs_managed_sse_enabled   = true
  message_retention_seconds = 1209600
}

resource "aws_sqs_queue" "builds" {
  name                       = "${local.build_name}s"
  sqs_managed_sse_enabled    = true
  visibility_timeout_seconds = 6 * local.build_timeout
  redrive_policy = jsonencode({
    deadLetterTargetArn = aws_sqs_queue.builds_failed.arn
    maxReceiveCount     = 3
  })
}

resource "aws_sqs_queue_redrive_allow_policy" "builds_failed" {
  queue_url = aws_sqs_queue.builds_failed.id
  redrive_allow_policy = jsonencode({
    redrivePermission = "byQueue"
    sourceQueueArns   = [aws_sqs_queue.builds.arn]
  })
}

data "aws_iam_policy_document" "builds_queue" {
  statement {
    sid       = "ContentBucketEvents"
    actions   = ["sqs:SendMessage"]
    resources = [aws_sqs_queue.builds.arn]
    principals {
      type        = "Service"
      identifiers = ["s3.amazonaws.com"]
    }
    condition {
      test     = "ArnEquals"
      variable = "aws:SourceArn"
      values   = [aws_s3_bucket.content.arn]
    }
    condition {
      test     = "StringEquals"
      variable = "aws:SourceAccount"
      values   = [data.aws_caller_identity.current.account_id]
    }
  }
}

resource "aws_sqs_queue_policy" "builds" {
  queue_url = aws_sqs_queue.builds.id
  policy    = data.aws_iam_policy_document.builds_queue.json
}

# Snapshots go to the separate snapshot bucket, so a build never triggers
# another one.
resource "aws_s3_bucket_notification" "content" {
  bucket = aws_s3_bucket.content.id
  queue {
    queue_arn = aws_sqs_queue.builds.arn
    events    = ["s3:ObjectCreated:*", "s3:ObjectRemoved:*"]
  }

  depends_on = [aws_sqs_queue_policy.builds]
}

resource "aws_sns_topic" "content_events" {
  name = "${local.name_prefix}-content-events"
}

# Only validation failures email; reader emails will subscribe to
# article.published separately.
resource "aws_sns_topic_subscription" "validation_failures" {
  topic_arn     = aws_sns_topic.content_events.arn
  protocol      = "email"
  endpoint      = var.alarm_email
  filter_policy = jsonencode({ kind = ["validation.failed"] })
}

resource "aws_cloudwatch_log_group" "build" {
  name              = "/aws/lambda/${local.build_name}"
  retention_in_days = var.log_retention_days
}

resource "aws_iam_role" "build" {
  name               = local.build_name
  assume_role_policy = data.aws_iam_policy_document.lambda_assume.json
}

data "aws_iam_policy_document" "build" {
  statement {
    sid       = "WriteLogs"
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${aws_cloudwatch_log_group.build.arn}:*"]
  }
  statement {
    sid       = "ConsumeBuildQueue"
    actions   = ["sqs:ReceiveMessage", "sqs:DeleteMessage", "sqs:GetQueueAttributes"]
    resources = [aws_sqs_queue.builds.arn]
  }
  # Builds read exactly the object versions they listed (ADR 0014).
  statement {
    sid       = "ListContent"
    actions   = ["s3:ListBucketVersions"]
    resources = [aws_s3_bucket.content.arn]
  }
  statement {
    sid       = "ReadContent"
    actions   = ["s3:GetObjectVersion"]
    resources = ["${aws_s3_bucket.content.arn}/*"]
  }
  # Listing lets a missing current.json read as 404 rather than 403, so the
  # first build of an empty bucket can publish.
  statement {
    sid       = "ListSnapshots"
    actions   = ["s3:ListBucket"]
    resources = [aws_s3_bucket.snapshots.arn]
  }
  statement {
    sid       = "ReadPointer"
    actions   = ["s3:GetObject"]
    resources = ["${aws_s3_bucket.snapshots.arn}/current.json"]
  }
  statement {
    sid     = "PublishSnapshots"
    actions = ["s3:PutObject"]
    resources = [
      "${aws_s3_bucket.snapshots.arn}/current.json",
      "${aws_s3_bucket.snapshots.arn}/snapshots/*",
    ]
  }
  statement {
    sid       = "InvalidateEdge"
    actions   = ["cloudfront:CreateInvalidation"]
    resources = [aws_cloudfront_distribution.edge.arn]
  }
  statement {
    sid       = "PublishEvents"
    actions   = ["sns:Publish"]
    resources = [aws_sns_topic.content_events.arn]
  }
}

resource "aws_iam_role_policy" "build" {
  name   = "build"
  role   = aws_iam_role.build.id
  policy = data.aws_iam_policy_document.build.json
}

resource "aws_lambda_function" "build" {
  function_name = local.build_name
  role          = aws_iam_role.build.arn
  runtime       = "provided.al2023"
  handler       = "bootstrap"
  architectures = ["arm64"]
  memory_size   = 1024
  timeout       = local.build_timeout
  filename      = data.archive_file.backend_placeholder.output_path

  environment {
    variables = {
      CONTENT_BUCKET   = aws_s3_bucket.content.id
      SNAPSHOT_BUCKET  = aws_s3_bucket.snapshots.id
      DISTRIBUTION_ID  = aws_cloudfront_distribution.edge.id
      EVENTS_TOPIC_ARN = aws_sns_topic.content_events.arn
    }
  }

  lifecycle {
    ignore_changes = [filename, source_code_hash]
  }

  depends_on = [aws_cloudwatch_log_group.build, aws_iam_role_policy.build]
}

# A 10-second window coalesces an upload burst into one batch, and one batch
# is one build. Two concurrent invocations is the lowest limit SQS allows;
# the conditional pointer flip keeps them from publishing out of order.
resource "aws_lambda_event_source_mapping" "builds" {
  event_source_arn                   = aws_sqs_queue.builds.arn
  function_name                      = aws_lambda_function.build.arn
  batch_size                         = 100
  maximum_batching_window_in_seconds = 10
  scaling_config {
    maximum_concurrency = 2
  }
}

resource "aws_cloudwatch_metric_alarm" "builds_failed" {
  alarm_name          = "${local.build_name}s-failed"
  alarm_description   = "A build request failed every retry; see the ${local.build_name} logs"
  namespace           = "AWS/SQS"
  metric_name         = "ApproximateNumberOfMessagesVisible"
  dimensions          = { QueueName = aws_sqs_queue.builds_failed.name }
  statistic           = "Maximum"
  period              = 300
  evaluation_periods  = 1
  comparison_operator = "GreaterThanOrEqualToThreshold"
  threshold           = 1
  treat_missing_data  = "notBreaching"
  alarm_actions       = [aws_sns_topic.alarms.arn]
  ok_actions          = [aws_sns_topic.alarms.arn]
}
