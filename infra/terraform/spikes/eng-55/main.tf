locals {
  name   = "unframed-spike-eng55"
  deploy = var.image_tag != null
}

data "aws_caller_identity" "current" {}

# Snapshot store: the Go Lambda reads the pointer and the snapshot it names.
resource "aws_s3_bucket" "snapshots" {
  bucket        = "${local.name}-snapshots-${var.region}-${data.aws_caller_identity.current.account_id}"
  force_destroy = true
}

resource "aws_s3_bucket_public_access_block" "snapshots" {
  bucket                  = aws_s3_bucket.snapshots.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_ecr_repository" "next" {
  name                 = local.name
  image_tag_mutability = "IMMUTABLE"
  force_delete         = true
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

# Go Lambda: no URL; only the Next.js role invokes it.
resource "aws_cloudwatch_log_group" "go" {
  name              = "/aws/lambda/${local.name}-go"
  retention_in_days = 3
}

resource "aws_iam_role" "go" {
  name               = "${local.name}-go"
  assume_role_policy = data.aws_iam_policy_document.lambda_assume.json
}

data "aws_iam_policy_document" "go" {
  statement {
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${aws_cloudwatch_log_group.go.arn}:*"]
  }
  statement {
    actions   = ["s3:GetObject"]
    resources = ["${aws_s3_bucket.snapshots.arn}/current.json", "${aws_s3_bucket.snapshots.arn}/snapshots/*"]
  }
}

resource "aws_iam_role_policy" "go" {
  role   = aws_iam_role.go.id
  policy = data.aws_iam_policy_document.go.json
}

resource "aws_lambda_function" "go" {
  count            = local.deploy ? 1 : 0
  function_name    = "${local.name}-go"
  role             = aws_iam_role.go.arn
  runtime          = "provided.al2023"
  architectures    = ["arm64"]
  handler          = "bootstrap"
  filename         = var.go_zip
  source_code_hash = filebase64sha256(var.go_zip)
  memory_size      = 512
  timeout          = 10

  environment {
    variables = { SNAPSHOT_BUCKET = aws_s3_bucket.snapshots.bucket }
  }

  logging_config {
    log_format = "Text"
    log_group  = aws_cloudwatch_log_group.go.name
  }

  depends_on = [aws_iam_role_policy.go]
}

resource "aws_lambda_permission" "go_from_next" {
  count         = local.deploy ? 1 : 0
  statement_id  = "AllowNextInvoke"
  action        = "lambda:InvokeFunction"
  function_name = aws_lambda_function.go[0].function_name
  principal     = aws_iam_role.next.arn
}

# Next.js Lambda: container image on Lambda Web Adapter behind CloudFront OAC.
resource "aws_cloudwatch_log_group" "next" {
  name              = "/aws/lambda/${local.name}-next"
  retention_in_days = 3
}

resource "aws_iam_role" "next" {
  name               = "${local.name}-next"
  assume_role_policy = data.aws_iam_policy_document.lambda_assume.json
}

data "aws_iam_policy_document" "next" {
  statement {
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${aws_cloudwatch_log_group.next.arn}:*"]
  }
  statement {
    actions   = ["lambda:InvokeFunction"]
    resources = ["arn:aws:lambda:${var.region}:${data.aws_caller_identity.current.account_id}:function:${local.name}-go"]
  }
}

resource "aws_iam_role_policy" "next" {
  role   = aws_iam_role.next.id
  policy = data.aws_iam_policy_document.next.json
}

resource "aws_lambda_function" "next" {
  count         = local.deploy ? 1 : 0
  function_name = "${local.name}-next"
  role          = aws_iam_role.next.arn
  package_type  = "Image"
  image_uri     = "${aws_ecr_repository.next.repository_url}:${var.image_tag}"
  architectures = ["x86_64"]
  memory_size   = var.next_memory
  timeout       = 15

  environment {
    variables = { BACKEND_LAMBDA_FUNCTION = aws_lambda_function.go[0].function_name }
  }

  logging_config {
    log_format = "Text"
    log_group  = aws_cloudwatch_log_group.next.name
  }

  depends_on = [aws_iam_role_policy.next]
}

resource "aws_lambda_function_url" "next" {
  count              = local.deploy ? 1 : 0
  function_name      = aws_lambda_function.next[0].function_name
  authorization_type = "AWS_IAM"
}

resource "aws_lambda_permission" "next_url_from_cloudfront" {
  count                  = local.deploy ? 1 : 0
  statement_id           = "AllowCloudFrontInvokeFunctionUrl"
  action                 = "lambda:InvokeFunctionUrl"
  function_name          = aws_lambda_function.next[0].function_name
  principal              = "cloudfront.amazonaws.com"
  source_arn             = aws_cloudfront_distribution.spike[0].arn
  function_url_auth_type = "AWS_IAM"
}

resource "aws_lambda_permission" "next_from_cloudfront" {
  count                    = local.deploy ? 1 : 0
  statement_id             = "AllowCloudFrontInvokeFunction"
  action                   = "lambda:InvokeFunction"
  function_name            = aws_lambda_function.next[0].function_name
  principal                = "cloudfront.amazonaws.com"
  source_arn               = aws_cloudfront_distribution.spike[0].arn
  invoked_via_function_url = true
}

# CloudFront: every page is cached for an hour; a unique query string misses.
resource "aws_cloudfront_origin_access_control" "next" {
  name                              = local.name
  origin_access_control_origin_type = "lambda"
  signing_behavior                  = "always"
  signing_protocol                  = "sigv4"
}

resource "aws_cloudfront_cache_policy" "spike" {
  name        = local.name
  min_ttl     = 3600
  default_ttl = 3600
  max_ttl     = 3600

  parameters_in_cache_key_and_forwarded_to_origin {
    enable_accept_encoding_brotli = true
    enable_accept_encoding_gzip   = true
    cookies_config {
      cookie_behavior = "none"
    }
    headers_config {
      header_behavior = "none"
    }
    query_strings_config {
      query_string_behavior = "all"
    }
  }
}

data "aws_cloudfront_origin_request_policy" "all_viewer_except_host" {
  name = "Managed-AllViewerExceptHostHeader"
}

resource "aws_cloudfront_distribution" "spike" {
  count       = local.deploy ? 1 : 0
  enabled     = true
  comment     = "ENG-55 latency spike"
  price_class = "PriceClass_All"

  origin {
    origin_id                = "next"
    domain_name              = trimsuffix(trimprefix(aws_lambda_function_url.next[0].function_url, "https://"), "/")
    origin_access_control_id = aws_cloudfront_origin_access_control.next.id

    custom_origin_config {
      http_port              = 80
      https_port             = 443
      origin_protocol_policy = "https-only"
      origin_ssl_protocols   = ["TLSv1.2"]
    }
  }

  default_cache_behavior {
    target_origin_id         = "next"
    viewer_protocol_policy   = "redirect-to-https"
    allowed_methods          = ["GET", "HEAD"]
    cached_methods           = ["GET", "HEAD"]
    compress                 = true
    cache_policy_id          = aws_cloudfront_cache_policy.spike.id
    origin_request_policy_id = data.aws_cloudfront_origin_request_policy.all_viewer_except_host.id
  }

  restrictions {
    geo_restriction {
      restriction_type = "none"
    }
  }

  viewer_certificate {
    cloudfront_default_certificate = true
  }
}
