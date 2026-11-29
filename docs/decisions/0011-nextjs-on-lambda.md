# 0011: Next.js on Lambda

- Status: accepted
- Date: 2026-11-29
- Work: [ENG-58](https://linear.app/unframed-blog/issue/ENG-58), measured by
  [ENG-55](https://linear.app/unframed-blog/issue/ENG-55)

## Context

[ADR 0010](0010-production-snapshot-serving-on-lambda.md) puts Go on Lambda in
`sa-east-1` with no public URL. Next.js must run beside it and reach it
through IAM. ENG-55 measured a Lambda Web Adapter container at 2048 MB,
x86_64 and buffered: cold misses passed, but a 1,000-article warm miss took
315 ms p95 against a 300 ms budget, largely because each page fetched the
manifest before the article.

## Decision

- Next.js runs its standalone server in a container on Lambda Web Adapter
  1.1.0, with exactly the measured settings: x86_64, 2048 MB, 15 s timeout and
  a buffered Function URL. arm64 and streaming each need their own measurement.
- The Function URL uses `AWS_IAM` auth. CloudFront (ENG-59) signs requests
  with origin access control; it is never public.
- Next.js invokes Go with the Lambda SDK. Its role may invoke only that
  environment's Go function and reads no SSM parameters; Go stays the token
  authority.
- Go names the serving build in `X-Build-ID`. Each Next.js instance caches the
  manifest per build and reuses it while article answers name the same build,
  so a warm page makes one Go call and Go's per-request pointer check still
  decides freshness. A timer would let CloudFront cache old navigation.
- Terraform creates the function from `initial_image_tag` and ignores later
  images. `make deploy-frontend` pushes a commit-tagged image to an immutable
  ECR repository in `sa-east-1`, shared by both environments, so production
  runs the image staging tested. Production deploys add a `production-<sha>`
  tag that a higher-priority lifecycle rule keeps (newest 5), so the newest-20
  rule for other images never expires the image production runs.

## Consequences

- A new instance or a publish costs one extra parallel manifest call per
  instance; two publishes inside one page request fail it rather than mix builds.
- The ECR repository moved from `us-east-1` by replacement, since Lambda pulls
  only from its own region.
- Frontend releases need Docker and ECR push rights but no Terraform apply.
- The warm-miss budget is re-measured once CloudFront exists (ENG-59).
