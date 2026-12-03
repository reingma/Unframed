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
}

variable "log_retention_days" {
  description = "Days CloudWatch keeps the environment's Lambda logs"
  type        = number
  default     = 30
}

variable "initial_image_tag" {
  description = "Next.js image tag the function is created from; ignored once it exists (make push-frontend prints it)"
  type        = string
  default     = null
}

variable "rate_limit_per_ip" {
  description = "Requests one IP may make in 5 minutes before the edge blocks it; a page load is about 8"
  type        = number
  default     = 300
}

variable "frontend_repository_arn" {
  description = "ARN of the Next.js ECR repository, which the deploy role may push to"
  type        = string
}

variable "github_repository" {
  description = "GitHub repository whose environment of the same name may assume the deploy role"
  type        = string
  default     = "reingma@151319449/Unframed@1412500196"
}

variable "alarm_email" {
  description = "Address the environment's alarms email; set it in terraform.tfvars"
  type        = string
}
