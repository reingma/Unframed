provider "aws" {
  region              = "us-east-1"
  allowed_account_ids = ["171161589135"] // only production account
  default_tags {
    tags = {
      Project     = "Unframed"
      Environment = "Shared"
      ManagedBy   = "Terraform"
    }
  }
}

provider "cloudflare" {}
