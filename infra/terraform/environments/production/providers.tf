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

# CloudFront's certificate is in us-east-1 (ENG-59).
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
