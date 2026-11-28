# Infrastructure

Terraform for the AWS deployment. [ADR 0009](../../docs/decisions/0009-terraform-roots-and-environments.md)
records why it is laid out this way. Everything runs in `us-east-1` in one AWS
account; the CloudFront certificate also lives there.

| Directory | Owns | State key |
| --- | --- | --- |
| [bootstrap](bootstrap) | State bucket, `blog.unframedworks.com` hosted zone and its Cloudflare NS delegation, ECR repository `unframed-frontend`, monthly budget, GitHub OIDC provider. Never destroyed. | `bootstrap/terraform.tfstate` |
| [environments/production](environments/production) | Production, served at `blog.unframedworks.com` | `blog/production/terraform.tfstate` |
| [environments/staging](environments/staging) | Staging, served at `staging.blog.unframedworks.com` | `blog/staging/terraform.tfstate` |
| [modules/blog](modules/blog) | Per-environment resources, shared by both environments | — |

Environments find the zone and the ECR repository by name, so bootstrap must
be applied first. The Terraform version is pinned in [.terraform-version](.terraform-version)
and in each root's `versions.tf`; provider versions are pinned exactly and
locked in each root's `.terraform.lock.hcl`.

## Running Terraform

Terraform runs on Gabriel's machine with short-lived IAM Identity Center
credentials; CI only checks formatting and validity (`make check-terraform`).
The repository [.envrc](../../.envrc) selects the SSO profile and region and
loads the Cloudflare token from the system keyring.

```sh
aws sso login --profile unframed-production
terraform -chdir=infra/terraform/environments/staging init
terraform -chdir=infra/terraform/environments/staging plan -out=staging.tfplan
terraform -chdir=infra/terraform/environments/staging apply staging.tfplan
```

Review every plan before applying it. Bootstrap needs `budget_alert_emails`,
set in a gitignored `terraform.tfvars` (see the [example](bootstrap/terraform.tfvars.example))
or as `TF_VAR_budget_alert_emails`. Never commit state, plans or real variable values.

## Creating the state bucket from scratch

Only for a new account: the bootstrap backend points at the bucket it creates.

1. Comment out `bootstrap/backend.tf`, then `init` and `apply` with local state.
2. Restore the backend and run `terraform init -migrate-state`.
3. Delete the local `terraform.tfstate` once the bucket holds the state.

## Moving the zone into bootstrap (one time)

The zone and its NS records were first created by the production root. Bootstrap
adopts them with `import` blocks and production forgets them with `removed`
blocks, so nothing is recreated and the nameservers stay the same.

1. Bootstrap: `init` and `plan`. The plan must show the zone, the four NS
   records and the budget as imports with no replacement, plus the new ECR
   repository and OIDC provider. Apply it.
2. Production: `init` in the new directory and `plan`. It must show only the
   zone and NS records leaving state, with nothing destroyed. Apply it.
3. In a follow-up commit, delete `environments/production/removed.tf`, the
   Cloudflare provider from production, and the `import` blocks from bootstrap.
