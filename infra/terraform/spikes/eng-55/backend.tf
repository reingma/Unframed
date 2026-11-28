terraform {
  backend "s3" {
    bucket       = "unframedworks-terraform-state"
    key          = "spikes/eng-55/terraform.tfstate"
    region       = "us-east-1"
    encrypt      = true
    use_lockfile = true
  }
}
