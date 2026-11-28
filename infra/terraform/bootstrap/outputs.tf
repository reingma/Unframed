output "state_bucket_name" {
  description = "The name of the terraform state bucket"
  value       = aws_s3_bucket.terraform_state.bucket
}

output "state_bucket_arn" {
  description = "The arn of the terraform state bucket"
  value       = aws_s3_bucket.terraform_state.arn
}

output "state_bucket_region" {
  description = "The region of the terraform state bucket"
  value       = aws_s3_bucket.terraform_state.region
}

output "blog_zone_id" {
  value = aws_route53_zone.blog.zone_id
}

output "blog_nameservers" {
  value = aws_route53_zone.blog.name_servers
}

output "blog_domain" {
  value = aws_route53_zone.blog.name
}

output "frontend_repository_url" {
  value = aws_ecr_repository.frontend.repository_url
}

output "github_oidc_provider_arn" {
  value = aws_iam_openid_connect_provider.github.arn
}
