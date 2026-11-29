data "aws_route53_zone" "blog" {
  name         = "blog.unframedworks.com"
  private_zone = false
}

data "aws_ecr_repository" "frontend" {
  provider = aws.us_east_1
  name     = "unframed-frontend"
}

module "blog" {
  source = "../../modules/blog"

  environment             = "staging"
  domain                  = "staging.blog.unframedworks.com"
  zone_id                 = data.aws_route53_zone.blog.zone_id
  frontend_repository_url = data.aws_ecr_repository.frontend.repository_url
  token_version           = 1
}
