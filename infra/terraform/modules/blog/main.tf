// Per-environment resources (functions, buckets, CDN) arrive in later issues.
locals {
  name_prefix = "unframed-${var.environment}"
}
