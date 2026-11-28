terraform {
  backend "s3" {
    bucket       = "unframedworks-terraform-state"
    key          = "blog/production/terraform.tfstate"
    region       = "us-east-1"
    encrypt      = true
    use_lockfile = true
  }
}
