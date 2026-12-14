output "name_prefix" {
  description = "Prefix for this environment's resource names"
  value       = local.name_prefix
}

output "domain" {
  value = var.domain
}

output "backend_function_name" {
  description = "Go Lambda name, the target of make deploy-go"
  value       = aws_lambda_function.backend.function_name
}

output "backend_function_arn" {
  description = "Go Lambda ARN, which only the Next.js role may invoke"
  value       = aws_lambda_function.backend.arn
}

output "snapshot_bucket" {
  description = "Bucket holding current.json and the immutable snapshots"
  value       = aws_s3_bucket.snapshots.id
}

output "content_bucket" {
  description = "Versioned bucket holding the content tree, the target of make upload-content"
  value       = aws_s3_bucket.content.id
}

output "build_function_name" {
  description = "Build Lambda name, which the build queue invokes"
  value       = aws_lambda_function.build.function_name
}

output "build_queue_url" {
  description = "Queue of content events and rebuild requests, the target of make queue-rebuild"
  value       = aws_sqs_queue.builds.url
}

output "content_events_topic_arn" {
  description = "SNS topic receiving each build's article.published and validation.failed events"
  value       = aws_sns_topic.content_events.arn
}

output "frontend_function_name" {
  description = "Next.js Lambda name, the target of make deploy-frontend"
  value       = aws_lambda_function.frontend.function_name
}

output "frontend_function_url" {
  description = "IAM-auth Function URL of the Next.js Lambda, CloudFront's origin"
  value       = aws_lambda_function_url.frontend.function_url
}

output "distribution_id" {
  description = "CloudFront distribution ID, the target of make invalidate"
  value       = aws_cloudfront_distribution.edge.id
}

output "distribution_domain" {
  description = "CloudFront domain the environment's DNS records alias"
  value       = aws_cloudfront_distribution.edge.domain_name
}

output "deploy_role_arn" {
  description = "Role the Deploy workflow assumes for this environment"
  value       = aws_iam_role.deploy.arn
}
