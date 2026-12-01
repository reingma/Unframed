# The Next.js server: a container Lambda behind an IAM-auth Function URL that
# only CloudFront will call (ENG-59). It may invoke only the Go Lambda.

locals {
  frontend_name = "${local.name_prefix}-frontend"
}

resource "aws_cloudwatch_log_group" "frontend" {
  name              = "/aws/lambda/${local.frontend_name}"
  retention_in_days = var.log_retention_days
}

resource "aws_iam_role" "frontend" {
  name               = local.frontend_name
  assume_role_policy = data.aws_iam_policy_document.lambda_assume.json
}

data "aws_iam_policy_document" "frontend" {
  statement {
    sid       = "WriteLogs"
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${aws_cloudwatch_log_group.frontend.arn}:*"]
  }
  statement {
    sid       = "InvokeBackend"
    actions   = ["lambda:InvokeFunction"]
    resources = [aws_lambda_function.backend.arn]
  }
}

resource "aws_iam_role_policy" "frontend" {
  name   = "frontend"
  role   = aws_iam_role.frontend.id
  policy = data.aws_iam_policy_document.frontend.json
}

resource "aws_lambda_permission" "backend_from_frontend" {
  statement_id  = "AllowFrontendInvoke"
  action        = "lambda:InvokeFunction"
  function_name = aws_lambda_function.backend.function_name
  principal     = aws_iam_role.frontend.arn
}

# Terraform creates the function from initial_image_tag and ignores the image
# afterwards; `make deploy-frontend` ships code.
resource "aws_lambda_function" "frontend" {
  function_name = local.frontend_name
  role          = aws_iam_role.frontend.arn
  package_type  = "Image"
  image_uri     = "${var.frontend_repository_url}:${coalesce(var.initial_image_tag, "unset")}"
  architectures = ["x86_64"]
  memory_size   = 2048
  timeout       = 15

  environment {
    variables = {
      BACKEND_FUNCTION_NAME = aws_lambda_function.backend.function_name
    }
  }

  lifecycle {
    ignore_changes = [image_uri]
  }

  depends_on = [aws_cloudwatch_log_group.frontend, aws_iam_role_policy.frontend]
}

resource "aws_lambda_function_url" "frontend" {
  function_name      = aws_lambda_function.frontend.function_name
  authorization_type = "AWS_IAM"
  invoke_mode        = "BUFFERED"
}
