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

Terraform creates `unframed-<env>-backend`, the serving Lambda, and
`unframed-<env>-build`, the build Lambda, with placeholder code and ignores
code changes. After the first apply of an environment:

```sh
make deploy-go ENV=staging                         # build both arm64 zips, update both functions, queue a rebuild
make upload-content ENV=staging CONTENT=content    # sync the tree; the upload triggers a build
```

The serving function answers 503 until a snapshot is published.
Uploads and deletes in the content bucket send events to the
`unframed-<env>-builds` queue, which batches them for 10 seconds; each batch
runs one build of the whole bucket that publishes the snapshot, flips
`current.json`, invalidates the distribution and publishes its events
([ADR 0015](../../docs/decisions/0015-upload-triggered-builds.md)). Watch it
with `aws logs tail --region sa-east-1 --follow /aws/lambda/unframed-staging-build`.
`make queue-rebuild ENV=staging` asks for a build without an upload.
`make publish-snapshot ENV=staging` still builds the bucket from your machine,
and fails without flipping if another build published meanwhile; re-run it.
`make publish-snapshot ENV=staging CONTENT=dir` builds a local directory
instead, such as the `make perf-content` fixture, without touching the bucket.

The content bucket, `unframed-<env>-content-<account>`, is versioned
([ADR 0014](../../docs/decisions/0014-versioned-s3-content-bucket.md)).
`upload-content` runs `aws s3 sync --delete`, so files removed locally get
delete markers; a replaced or deleted file stays restorable for 90 days with
`aws s3api list-object-versions` and `copy-object` from its version. Terraform generates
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
requests. `make invalidate ENV=<env>` clears every cached page and waits until
CloudFront finishes; `make publish-snapshot` and `make deploy-frontend` run it
at the end.
`make perf-edge ENV=staging` measures misses and hits through CloudFront
(see [perf/README.md](../../perf/README.md)).

Reload queues a build and answers `202 {"queued":true}`; the build goes
live like an upload's. It takes the admin token in `X-Admin-Token`. CloudFront signs the POST
for the Function URL, which needs the body's SHA-256, so send the empty body's:

```sh
curl -X POST "https://staging.blog.unframedworks.com/admin/reload" \
  -H "X-Admin-Token: $(aws ssm get-parameter --region sa-east-1 --with-decryption \
    --name /unframed/staging/admin-token --query Parameter.Value --output text)" \
  -H "x-amz-content-sha256: e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
```

## Deploying from GitHub Actions

The [Deploy workflow](../../.github/workflows/deploy.yml) ships code after CI
passes on `main`: staging first, then production once approved
([ADR 0013](../../docs/decisions/0013-code-deploys-from-github-actions.md)).
It assumes `unframed-<env>-deploy`, which each environment's apply creates and
which only a job in the GitHub environment of the same name can assume. The
roles can update the three functions' code, push (staging) or retag
(production) the image, invalidate the distribution and send a rebuild
message to the build queue, nothing else. After shipping the Go zips, each
deploy queues a rebuild, so rendering changes go live without an upload. The
token names the environment but not the branch, so each environment's
deployment branch policy, `main` only, is what keeps other branches from
assuming its role. To redeploy or roll back, run the workflow by hand with a
commit on `main` that has the workflow; earlier releases roll back with the
`make deploy-*` targets.

The workflow does not read Terraform state. Set these variables on each
GitHub environment from that environment's outputs:

| Variable | Output |
| --- | --- |
| `DISTRIBUTION_ID` | `distribution_id` |
| `FUNCTION_URL` | `frontend_function_url` |

Production waits for a required reviewer, set under Settings → Environments
→ production. To confirm a role cannot change infrastructure, simulate it with
your own credentials; every result should be `implicitDeny`:

```sh
aws iam simulate-principal-policy \
  --policy-source-arn "$(terraform -chdir=infra/terraform/environments/staging output -raw deploy_role_arn)" \
  --action-names iam:PassRole lambda:UpdateFunctionConfiguration s3:PutObject cloudfront:UpdateDistribution \
  --query 'EvaluationResults[].[EvalActionName,EvalDecision]' --output text
```

`make test-deployed ENV=staging` runs the workflow's browser checks from
your machine.

## Alarms

Each environment emails `alarm_email`, set in its `terraform.tfvars` (copy
`terraform.tfvars.example`), when a function crashes or times out or when at
least 5% of the edge's answers are 5xx for 10 minutes, or when a build
request fails all 3 attempts and lands in `unframed-<env>-builds-failed`. The Lambda alarms use
a topic in `sa-east-1` and the CloudFront alarm one in `us-east-1`, so each
apply sends two confirmation emails, plus a third for the content-events
topic, which emails each `validation.failed` event of a build: the file and
why it failed. A file that stays invalid emails again on every build.
Notifications arrive only after you follow the links. To test the path without breaking anything:

```sh
aws cloudwatch set-alarm-state --region sa-east-1 --alarm-name unframed-staging-backend-errors \
  --state-value ALARM --state-reason "testing notifications"
```

The alarm returns to OK at its next evaluation. The failure queue's alarm is
`unframed-staging-builds-failed`. After fixing what failed a build, look at the
message with `aws sqs receive-message`, then purge the failure queue or
redrive it with `aws sqs start-message-move-task`. The monthly budget stays
managed by hand.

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
