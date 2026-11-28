output "name_prefix" {
  description = "Prefix for this environment's resource names"
  value       = local.name_prefix
}

output "domain" {
  value = var.domain
}
