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

output "build_queue_url" {
  value = module.blog.build_queue_url
}

output "content_events_topic_arn" {
  value = module.blog.content_events_topic_arn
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
