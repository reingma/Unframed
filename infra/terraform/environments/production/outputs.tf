output "domain" {
  value = module.blog.domain
}

output "backend_function_name" {
  value = module.blog.backend_function_name
}

output "snapshot_bucket" {
  value = module.blog.snapshot_bucket
}

output "content_bucket" {
  value = module.blog.content_bucket
}

output "frontend_function_name" {
  value = module.blog.frontend_function_name
}

output "frontend_function_url" {
  value = module.blog.frontend_function_url
}

output "distribution_id" {
  value = module.blog.distribution_id
}

output "distribution_domain" {
  value = module.blog.distribution_domain
}

output "deploy_role_arn" {
  value = module.blog.deploy_role_arn
}
