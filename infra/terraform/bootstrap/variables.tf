variable "cloudflare_zone_id" {
  description = "Cloudflare DNS zone ID of unframedworks.com"
  type        = string
}

variable "budget_alert_emails" {
  description = "Addresses that receive billing budget alerts"
  type        = list(string)
  sensitive   = true

  validation {
    condition     = length(var.budget_alert_emails) > 0
    error_message = "Set at least one budget alert address."
  }
}
