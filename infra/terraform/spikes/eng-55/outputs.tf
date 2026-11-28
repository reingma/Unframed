output "ecr_repository_url" { value = aws_ecr_repository.next.repository_url }
output "bucket" { value = aws_s3_bucket.snapshots.bucket }
output "go_function" { value = try(aws_lambda_function.go[0].function_name, null) }
output "next_function" { value = try(aws_lambda_function.next[0].function_name, null) }
output "function_url" { value = try(aws_lambda_function_url.next[0].function_url, null) }
output "distribution_id" { value = try(aws_cloudfront_distribution.spike[0].id, null) }
output "distribution_domain" { value = try(aws_cloudfront_distribution.spike[0].domain_name, null) }
output "region" { value = var.region }
