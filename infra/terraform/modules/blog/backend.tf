# The Go content API: a private Lambda the Next.js server invokes, reading the
# snapshot the bucket's current.json names (ADR 0010).

data "aws_caller_identity" "current" {}
data "aws_region" "current" {}

locals {
  backend_name = "${local.name_prefix}-backend"
  token_parameters = {
    preview = "/unframed/${var.environment}/preview-token"
    admin   = "/unframed/${var.environment}/admin-token"
  }
  parameter_arn_prefix = "arn:aws:ssm:${data.aws_region.current.region}:${data.aws_caller_identity.current.account_id}:parameter"
}

# Terraform generates the tokens and writes them to SSM as write-only values,
# so neither state nor plans hold them. Bumping token_version rotates both.
ephemeral "random_password" "token" {
  for_each = local.token_parameters

  length  = 43
  special = false
}

resource "aws_ssm_parameter" "token" {
  for_each = local.token_parameters

  name             = each.value
  type             = "SecureString"
  value_wo         = ephemeral.random_password.token[each.key].result
  value_wo_version = var.token_version
}

resource "aws_s3_bucket" "snapshots" {
  bucket = "${local.name_prefix}-snapshots-${data.aws_caller_identity.current.account_id}"
}

resource "aws_s3_bucket_public_access_block" "snapshots" {
  bucket                  = aws_s3_bucket.snapshots.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_ownership_controls" "snapshots" {
  bucket = aws_s3_bucket.snapshots.id
  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

resource "aws_s3_bucket_server_side_encryption_configuration" "snapshots" {
  bucket = aws_s3_bucket.snapshots.id
  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

data "aws_iam_policy_document" "snapshots" {
  statement {
    sid       = "DenyInsecureTransport"
    effect    = "Deny"
    actions   = ["s3:*"]
    resources = [aws_s3_bucket.snapshots.arn, "${aws_s3_bucket.snapshots.arn}/*"]
    principals {
      type        = "*"
      identifiers = ["*"]
    }
    condition {
      test     = "Bool"
      variable = "aws:SecureTransport"
      values   = ["false"]
    }
  }
}

resource "aws_s3_bucket_policy" "snapshots" {
  bucket = aws_s3_bucket.snapshots.id
  policy = data.aws_iam_policy_document.snapshots.json

  depends_on = [aws_s3_bucket_public_access_block.snapshots]
}

resource "aws_cloudwatch_log_group" "backend" {
  name              = "/aws/lambda/${local.backend_name}"
  retention_in_days = var.log_retention_days
}

data "aws_iam_policy_document" "lambda_assume" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "backend" {
  name               = local.backend_name
  assume_role_policy = data.aws_iam_policy_document.lambda_assume.json
}

data "aws_iam_policy_document" "backend" {
  statement {
    sid       = "WriteLogs"
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${aws_cloudwatch_log_group.backend.arn}:*"]
  }
  statement {
    sid     = "ReadSnapshots"
    actions = ["s3:GetObject"]
    resources = [
      "${aws_s3_bucket.snapshots.arn}/current.json",
      "${aws_s3_bucket.snapshots.arn}/snapshots/*",
    ]
  }
  statement {
    sid       = "QueueReloads"
    actions   = ["sqs:SendMessage"]
    resources = [aws_sqs_queue.builds.arn]
  }
  statement {
    sid       = "ReadTokens"
    actions   = ["ssm:GetParameter"]
    resources = [for name in values(local.token_parameters) : "${local.parameter_arn_prefix}${name}"]
  }
  # SecureString values are encrypted with the AWS managed aws/ssm key; allow
  # decryption only through SSM, for these parameters.
  statement {
    sid       = "DecryptTokens"
    actions   = ["kms:Decrypt"]
    resources = ["*"]
    condition {
      test     = "StringEquals"
      variable = "kms:ViaService"
      values   = ["ssm.${data.aws_region.current.region}.amazonaws.com"]
    }
    condition {
      test     = "StringEquals"
      variable = "kms:EncryptionContext:PARAMETER_ARN"
      values   = [for name in values(local.token_parameters) : "${local.parameter_arn_prefix}${name}"]
    }
  }
}

resource "aws_iam_role_policy" "backend" {
  name   = "backend"
  role   = aws_iam_role.backend.id
  policy = data.aws_iam_policy_document.backend.json
}

# Terraform creates the function with a placeholder; code ships separately
# with `make deploy-go`, so code changes never appear in a plan.
data "archive_file" "backend_placeholder" {
  type        = "zip"
  output_path = "${path.root}/.terraform/backend-placeholder.zip"
  source {
    filename = "bootstrap"
    content  = "#!/bin/sh\necho 'placeholder: deploy the code with make deploy-go' >&2\nexit 1\n"
  }
}

resource "aws_lambda_function" "backend" {
  function_name = local.backend_name
  role          = aws_iam_role.backend.arn
  runtime       = "provided.al2023"
  handler       = "bootstrap"
  architectures = ["arm64"]
  memory_size   = 512
  timeout       = 10
  filename      = data.archive_file.backend_placeholder.output_path

  environment {
    variables = {
      SNAPSHOT_BUCKET         = aws_s3_bucket.snapshots.id
      BUILD_QUEUE_URL         = aws_sqs_queue.builds.url
      PREVIEW_TOKEN_PARAMETER = local.token_parameters.preview
      ADMIN_TOKEN_PARAMETER   = local.token_parameters.admin
      # Changing it replaces running instances, which read tokens at cold start.
      TOKEN_VERSION = tostring(var.token_version)
    }
  }

  lifecycle {
    ignore_changes = [filename, source_code_hash]
  }

  depends_on = [aws_cloudwatch_log_group.backend, aws_iam_role_policy.backend]
}
