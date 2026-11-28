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
