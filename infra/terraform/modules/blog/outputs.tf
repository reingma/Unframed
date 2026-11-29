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
