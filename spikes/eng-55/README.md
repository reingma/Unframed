# ENG-55 Lambda latency spike (throwaway, never merged)

Measures the planned serving chain on temporary AWS resources: CloudFront →
Next.js container on Lambda Web Adapter (`AWS_IAM` Function URL behind OAC) →
Go Lambda through `Invoke` → S3 pointer and snapshot. Design and budgets:
[ENG-55](https://linear.app/unframed-blog/issue/ENG-55).

| Path | Purpose |
|---|---|
| `backend/cmd/spike-lambda` | Go Lambda: Function URL event adapter, S3 pointer store (conditional GET per request) |
| `backend/internal/snapshot/artifact.go` | Gzip JSON snapshot artifact |
| `backend/cmd/spike-publish` | Builds a content tree, uploads the artifact, flips `current.json` |
| `backend/cmd/spike-measure` | Client timings (TTFB, `X-Cache`, `x-amz-cf-id`) and the budget summary |
| `frontend/src/lib/backend.ts` | `BACKEND_LAMBDA_FUNCTION` selects an `Invoke` transport |
| `spikes/eng-55/Dockerfile` | `node:26.11.1-bookworm-slim` + Lambda Web Adapter 1.1.0, x86_64 |
| `infra/terraform/spikes/eng-55` | Own root, state key `spikes/eng-55/terraform.tfstate` |

## Run (Gabriel, SSO profile)

Needs Go, Node, Docker, `zip`, the AWS CLI and Terraform 1.17.2.

```sh
aws sso login
cd infra/terraform/spikes/eng-55 && terraform init

# 1. Bucket, ECR repository and roles only (no image yet)
terraform apply

# 2. Build the Go zip and tools, push the image
cd ../../../.. && IMAGE_TAG=$(git rev-parse --short HEAD) \
  ECR_URL=$(terraform -chdir=infra/terraform/spikes/eng-55 output -raw ecr_repository_url) \
  spikes/eng-55/build.sh

# 3. Functions, Function URL and CloudFront (the distribution takes a few minutes)
terraform -chdir=infra/terraform/spikes/eng-55 apply -var image_tag=$(git rev-parse --short HEAD)

# 4. Measure (~30-40 min). Results land in spikes/eng-55/results/<time>/
spikes/eng-55/run.sh

# 5. Tear down, then confirm nothing is left
terraform -chdir=infra/terraform/spikes/eng-55 destroy -var image_tag=$(git rev-parse --short HEAD)
```

`run.sh` changes memory and environment variables outside Terraform, so the
destroy plan may show them as drift; that is expected.

Send back the results directory (`summary.md`, `samples.jsonl`,
`publish*.jsonl`, `logs-*.json`, `run.txt`). It holds no secrets: preview
and admin tokens are unset in the spike.

## Another region

`region` (default `us-east-1`) moves the Lambdas, ECR repository and bucket;
CloudFront stays global. Destroy the current stack first, then set the region in
an untracked `terraform.tfvars` (for example `region = "sa-east-1"`) and repeat
steps 1–4. Changing the region on a live stack would orphan the old resources.

## What each measurement comes from

| ENG-55 item | Source |
|---|---|
| 1 Next.js cold/warm render | `*/cold`, `*/warm` client TTFB; `REPORT` duration in `logs-next.json` |
| 2 Go `Invoke` cold (snapshot load) and warm | `init` and `invoke` lines plus `REPORT` in `logs-go.json`; `backend call` lines in `logs-next.json` |
| 3 Pointer conditional GET | `pointer_ms` on Go `invoke` lines |
| 4 CloudFront hit vs miss from Brazil | `*/hit` vs `*/warm` client TTFB, `X-Amz-Cf-Pop` |
| 5 Publish-to-visible | `publish-visible.jsonl` (local build stands in for the build Lambda) |
| 6 Container cold start | `Init Duration` on Next.js `REPORT` lines |

TTFB is measured on a reused connection, so it excludes DNS, TCP and TLS
setup. The Function URL is `BUFFERED`, so TTFB includes the whole render; a
streaming URL could only be faster.
