# Application resources run in sa-east-1, next to the readers (ADR 0010).
provider "aws" {
  region              = "sa-east-1"
  allowed_account_ids = ["171161589135"] // only production account
  default_tags {
    tags = {
      Project     = "Unframed"
      Environment = "Production"
      ManagedBy   = "Terraform"
    }
  }
}

# CloudFront's certificate, and the ECR repository until it moves, are in us-east-1.
provider "aws" {
  alias               = "us_east_1"
  region              = "us-east-1"
  allowed_account_ids = ["171161589135"] // only production account
  default_tags {
    tags = {
      Project     = "Unframed"
      Environment = "Production"
      ManagedBy   = "Terraform"
    }
  }
}
