variable "image_tag" {
  description = "Tag of the Next.js image in the spike ECR repository. Leave null for the first, ECR-only apply."
  type        = string
  default     = null
}

variable "go_zip" {
  description = "Path to the Go Lambda zip built by spikes/eng-55/build.sh"
  type        = string
  default     = "../../../../backend/bin/spike-lambda.zip"
}

variable "next_memory" {
  description = "Next.js Lambda memory in MB; run.sh changes it between phases"
  type        = number
  default     = 1024
}

variable "region" {
  description = "Region for the Lambdas, ECR repository and snapshot bucket; CloudFront is global"
  type        = string
  default     = "us-east-1"
}
