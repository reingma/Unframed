# Infrastructure

Terraform for the AWS deployment. [ADR 0009](../../docs/decisions/0009-terraform-roots-and-environments.md)
records why it is laid out this way. Everything runs in one AWS account.
Application resources run in `sa-east-1`; the state bucket, the CloudFront
certificate are in `us-east-1`
([ADR 0010](../../docs/decisions/0010-production-snapshot-serving-on-lambda.md),
[ADR 0011](../../docs/decisions/0011-nextjs-on-lambda.md)).

| Directory | Owns | State key |
| --- | --- | --- |
| [bootstrap](bootstrap) | State bucket, `blog.unframedworks.com` hosted zone and its Cloudflare NS delegation, ECR repository `unframed-frontend`, GitHub OIDC provider. Never destroyed. | `bootstrap/terraform.tfstate` |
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

Review every plan before applying it. Never commit state, plans or real
variable values. The monthly budget and its alerts stay managed by hand in the
AWS console.

## Shipping the Go Lambda

Terraform creates `unframed-<env>-backend` with placeholder code and ignores
code changes. After the first apply of an environment:

```sh
make deploy-go ENV=staging                         # build arm64 bootstrap, update-function-code
make publish-snapshot ENV=staging CONTENT=content  # artifact first, then current.json
```

The function answers 503 until a snapshot is published. Terraform generates
the preview and admin tokens and writes them as write-only SecureString
parameters, `/unframed/<env>/preview-token` and `/unframed/<env>/admin-token`,
so neither state nor plans contain them. The Lambda reads them at cold start.
Read one with `aws ssm get-parameter --region sa-east-1 --with-decryption
--name /unframed/staging/preview-token --query Parameter.Value --output text`.
To rotate both, increment `token_version` in that environment's `main.tf`;
the apply replaces running instances. Terraform does not detect a value
changed outside it.

## Shipping the Next.js Lambda

`unframed-<env>-frontend` is created from an image, so push one before the
environment's first apply, from a clean worktree:

```sh
make push-frontend                                   # builds x86_64, tags it with the commit, prints nothing new if pushed
terraform -chdir=infra/terraform/environments/staging apply -var initial_image_tag=$(git rev-parse --short=12 HEAD)
make deploy-frontend ENV=staging                     # later releases: push, then update-function-code
```

Terraform ignores the image after creation. Production reuses the tag staging
tested: `make deploy-frontend ENV=production` at the same commit pushes
nothing and adds a `production-<sha>` tag. ECR keeps the newest 5 of those
and the newest 20 other images, so staging pushes never expire production's
image. Create production's function from a staging-tested tag, then run
`make deploy-frontend ENV=production` once so its image gets that tag. The Function URL takes only SigV4-signed requests. To call it directly, export
the CLI's current credentials (profile or SSO) and sign with them:

```sh
eval "$(aws configure export-credentials --format env)"
curl --aws-sigv4 "aws:amz:sa-east-1:lambda" \
  --user "$AWS_ACCESS_KEY_ID:$AWS_SECRET_ACCESS_KEY" \
  -H "x-amz-security-token: $AWS_SESSION_TOKEN" \
  "$(terraform -chdir=infra/terraform/environments/staging output -raw frontend_function_url)"
```

Leave out the `-H` line for long-term keys, where `AWS_SESSION_TOKEN` is empty.

## The CloudFront edge

Each environment's apply creates a CloudFront distribution on the flat-rate
Free plan, its WAF rate limits, an ACM certificate in `us-east-1` and the
`A`/`AAAA` records for its domain ([ADR 0012](../../docs/decisions/0012-cloudfront-edge-on-the-free-plan.md)).
The account must not be on the AWS Free Tier account plan, which cannot use
flat-rate plans; the subscription then fails with a `ValidationException`.
While the plan covers a distribution, CloudFront refuses to delete it or to
remove its web ACL.

After an apply, `make check-edge ENV=staging` checks caching, the HTTPS
redirect, origin access control and that the Function URL rejects unsigned
requests. `make invalidate ENV=<env>` clears every cached page;
`make publish-snapshot` and `make deploy-frontend` run it at the end.
`make perf-edge ENV=staging` measures misses and hits through CloudFront
(see [perf/README.md](../../perf/README.md)).

Reload takes the admin token in `X-Admin-Token`. CloudFront signs the POST
for the Function URL, which needs the body's SHA-256, so send the empty body's:

```sh
curl -X POST "https://staging.blog.unframedworks.com/admin/reload" \
  -H "X-Admin-Token: $(aws ssm get-parameter --region sa-east-1 --with-decryption \
    --name /unframed/staging/admin-token --query Parameter.Value --output text)" \
  -H "x-amz-content-sha256: e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
```

## Creating the state bucket from scratch

Only for a new account: the bootstrap backend points at the bucket it creates.

1. Comment out `bootstrap/backend.tf`, then `init` and `apply` with local state.
2. Restore the backend and run `terraform init -migrate-state`.
3. Delete the local `terraform.tfstate` once the bucket holds the state.

## History

The production root first created the zone and its NS records. Bootstrap
adopted them with `import` blocks and production dropped them with `removed`
blocks (`destroy = false`), so the nameservers never changed. Both blocks were
deleted once applied; use the same pattern for any later move between roots.
