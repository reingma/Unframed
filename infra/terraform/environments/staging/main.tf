data "aws_route53_zone" "blog" {
  name         = "blog.unframedworks.com"
  private_zone = false
}

data "aws_ecr_repository" "frontend" {
  name = "unframed-frontend"
}

variable "alarm_email" {
  description = "Address the alarms email (terraform.tfvars, see terraform.tfvars.example)"
  type        = string
}

variable "initial_image_tag" {
  description = "Next.js image tag for the function's first create (make push-frontend)"
  type        = string
  default     = null
}

module "blog" {
  source = "../../modules/blog"
  providers = {
    aws           = aws
    aws.us_east_1 = aws.us_east_1
  }

  environment             = "staging"
  domain                  = "staging.blog.unframedworks.com"
  zone_id                 = data.aws_route53_zone.blog.zone_id
  frontend_repository_url = data.aws_ecr_repository.frontend.repository_url
  frontend_repository_arn = data.aws_ecr_repository.frontend.arn
  token_version           = 1
  initial_image_tag       = var.initial_image_tag
  alarm_email             = var.alarm_email
}
