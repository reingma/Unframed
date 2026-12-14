# The role GitHub Actions assumes to ship this environment's code (ADR 0013).
# Only a job in the matching GitHub environment can assume it, and it can
# update code, invalidate the cache and queue a rebuild but change no
# infrastructure.

locals {
  deploy_name = "${local.name_prefix}-deploy"
  # Staging pushes each commit's image; production only adds a production-<sha>
  # tag to an image staging pushed, so it can upload no layers.
  ecr_push_actions = {
    staging = [
      "ecr:BatchCheckLayerAvailability",
      "ecr:InitiateLayerUpload",
      "ecr:UploadLayerPart",
      "ecr:CompleteLayerUpload",
    ]
    production = []
  }
}

data "aws_iam_openid_connect_provider" "github" {
  url = "https://token.actions.githubusercontent.com"
}

data "aws_iam_policy_document" "deploy_assume" {
  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]
    principals {
      type        = "Federated"
      identifiers = [data.aws_iam_openid_connect_provider.github.arn]
    }
    condition {
      test     = "StringEquals"
      variable = "token.actions.githubusercontent.com:aud"
      values   = ["sts.amazonaws.com"]
    }
    condition {
      test     = "StringEquals"
      variable = "token.actions.githubusercontent.com:sub"
      values   = ["repo:${var.github_repository}:environment:${var.environment}"]
    }
  }
}

resource "aws_iam_role" "deploy" {
  name                 = local.deploy_name
  description          = "GitHub Actions code deploys to ${var.environment}"
  assume_role_policy   = data.aws_iam_policy_document.deploy_assume.json
  max_session_duration = 3600
}

data "aws_iam_policy_document" "deploy" {
  statement {
    sid       = "LogInToECR"
    actions   = ["ecr:GetAuthorizationToken"]
    resources = ["*"]
  }
  # Lambda reads the image with the caller's permissions when the code changes.
  statement {
    sid = "ShipFrontendImage"
    actions = concat([
      "ecr:DescribeImages",
      "ecr:BatchGetImage",
      "ecr:GetDownloadUrlForLayer",
      "ecr:PutImage",
    ], local.ecr_push_actions[var.environment])
    resources = [var.frontend_repository_arn]
  }
  statement {
    sid = "UpdateFunctionCode"
    actions = [
      "lambda:UpdateFunctionCode",
      "lambda:GetFunction",
      "lambda:GetFunctionConfiguration",
    ]
    resources = [aws_lambda_function.frontend.arn, aws_lambda_function.backend.arn, aws_lambda_function.build.arn]
  }
  statement {
    sid       = "QueueRebuild"
    actions   = ["sqs:SendMessage"]
    resources = [aws_sqs_queue.builds.arn]
  }
  statement {
    sid       = "InvalidateEdge"
    actions   = ["cloudfront:CreateInvalidation", "cloudfront:GetInvalidation"]
    resources = [aws_cloudfront_distribution.edge.arn]
  }
  # The image build pulls the Lambda Web Adapter from public ECR, whose
  # anonymous pulls are rate limited per IP.
  dynamic "statement" {
    for_each = var.environment == "staging" ? [1] : []
    content {
      sid       = "PullPublicECR"
      actions   = ["ecr-public:GetAuthorizationToken", "sts:GetServiceBearerToken"]
      resources = ["*"]
    }
  }
}

resource "aws_iam_role_policy" "deploy" {
  name   = "deploy"
  role   = aws_iam_role.deploy.id
  policy = data.aws_iam_policy_document.deploy.json
}
