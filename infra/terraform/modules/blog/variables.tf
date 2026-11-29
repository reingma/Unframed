variable "environment" {
  description = "Deployment environment name"
  type        = string

  validation {
    condition     = contains(["staging", "production"], var.environment)
    error_message = "environment must be staging or production."
  }
}

variable "domain" {
  description = "Public hostname this environment serves"
  type        = string
}

variable "zone_id" {
  description = "Route 53 hosted zone ID owned by the bootstrap root"
  type        = string
}

variable "frontend_repository_url" {
  description = "ECR repository URL for the Next.js image, owned by the bootstrap root"
  type        = string
}

variable "token_version" {
  description = "Version of the generated preview and admin tokens; increment to rotate both"
  type        = number
  default     = 1
}

variable "log_retention_days" {
  description = "Days CloudWatch keeps the environment's Lambda logs"
  type        = number
  default     = 30
}
