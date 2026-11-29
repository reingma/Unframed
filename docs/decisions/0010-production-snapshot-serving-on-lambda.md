# 0010 — Production snapshot serving on Lambda

Status: accepted in [ENG-55](https://linear.app/unframed-blog/issue/ENG-55)
measurement and [ENG-57](https://linear.app/unframed-blog/issue/ENG-57)
planning (2026-11-29); implemented under ENG-57. Supersedes the region bullet
of [ADR 0009](0009-terraform-roots-and-environments.md) and, for AWS, the
in-process watching and rebuilding of [ADR 0006](0006-snapshot-serving-and-rebuilds.md).

## Context

On AWS the Go API runs as a Lambda function with no filesystem to watch, and
many short-lived instances must agree on what they serve. ADR 0009 put every
resource in `us-east-1` for cost. ENG-55 measured the whole serving path from
Brazil: with the Lambdas in `us-east-1`, warm cache misses took 614–808 ms at
p95 against a 300 ms budget, almost all of it the São Paulo to `us-east-1`
round trip. In `sa-east-1` the same Lambdas took 204–315 ms, and cold misses
passed the 2 s budget with Next.js at 2048 MB.

## Decision

- A build is published as one immutable, versioned, gzip-compressed artifact,
  `snapshots/<build ID>.json.gz`, written once with a no-overwrite condition.
  The mutable `current.json` pointer names it and is written only after the
  artifact upload succeeds.
- The Go Lambda checks the pointer with a conditional GET on every request and
  loads the artifact only when the pointer's ETag changes. It serves from
  memory, swaps whole snapshots atomically, and keeps the last good snapshot
  when the pointer or artifact is missing, malformed or unreachable. Before
  any snapshot loads it answers 503.
- The Go Lambda has no Function URL. Next.js invokes it with Function URL
  events through Lambda `Invoke`, and the same router serves both shapes.
  Preview and admin tokens come from SSM SecureString parameters at cold start.
  Terraform generates them ephemerally and writes them as write-only values,
  so state, plans and variables never hold a token.
- Each environment has its own private, encrypted snapshot bucket without
  lifecycle expiry. The Go role can read only the pointer and the artifacts.
- Lambda functions, their images and the snapshot buckets run in `sa-east-1`.
  CloudFront is global and its certificate stays in `us-east-1`, as does the
  Terraform state; deployment roots use a `us-east-1` provider alias.
- Terraform owns the function but not its code. It creates the function with a
  placeholder and ignores code changes; `make deploy-go` ships code.
- Rejected: staying in `us-east-1` with relaxed budgets (the extra 400 ms is
  paid on every miss), provisioned concurrency (over budget, fixes only cold
  starts), and prerendering pages to S3 (a larger change to the architecture).

## Consequences

- Publishing is visible on the next request to each instance, without
  coordination between instances, and a broken publish never takes the site down.
- Every request pays one pointer round trip, about 13 ms in ENG-55.
- Lambda, S3 and ECR cost more per unit in `sa-east-1`; at blog traffic the
  difference is cents.
- Admin reload has no build to run until the build Lambda exists, so it
  answers 503 when its token is configured.
