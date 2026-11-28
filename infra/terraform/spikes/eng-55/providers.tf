provider "aws" {
  region              = var.region
  allowed_account_ids = ["171161589135"]
  default_tags {
    tags = {
      Project     = "Unframed"
      Environment = "Spike-ENG-55"
      ManagedBy   = "Terraform"
    }
  }
}
