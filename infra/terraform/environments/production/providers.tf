provider "aws" {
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

// Needed only until removed.tf has been applied and deleted.
provider "cloudflare" {}
