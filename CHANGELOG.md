# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Upload-triggered builds: uploads and deletes in an environment's content
  bucket queue a build in `unframed-<env>-builds`, which batches them for 10
  seconds. The new build Lambda, `unframed-<env>-build`, builds the whole
  bucket, publishes the snapshot, invalidates the distribution and publishes
  every build event to the `unframed-<env>-content-events` SNS topic.
  `alarm_email` gets each `validation.failed` event. A build that fails 3
  times lands in a failure queue that alarms. Publishes now flip
  `current.json` only if no other build published in the meantime, so the
  newest content wins; `make publish-snapshot` fails with a request to re-run
  instead. On AWS, `POST /admin/reload` queues a build and returns
  `202 {"queued":true}`, and each Go deploy queues one, so rendering changes go
  live without an upload. `make build-lambda` builds both Go zips, `make
  update-go` ships both, and `make queue-rebuild ENV=…` queues a build.

- S3 content source: each environment gets a private, versioned content
  bucket, `unframed-<env>-content-<account>`, that keeps replaced versions for
  90 days. `make upload-content ENV=… CONTENT=…` syncs a content directory to
  it, and `make publish-snapshot ENV=…` without `CONTENT` now builds from it.
  Builds read exactly the object versions they listed, so an upload in progress
  never mixes into a build. Every source now refuses files over 1 MiB, which
  appear as unreadable validation errors.

- Deploy workflow: after CI passes on `main`, GitHub Actions builds the Go zip
  once, ships it and the commit's image to staging, then runs `check-edge` and
  a content-independent Playwright suite (`make test-deployed`). Production
  gets the same zip and image after approval in its GitHub environment. Each
  environment's Terraform creates `unframed-<env>-deploy`, a GitHub OIDC role
  that can update only code and invalidations, so GitHub stores no AWS keys.
  Alarms email `alarm_email` when a function crashes or the edge serves 5% 5xx.
  `make invalidate` now waits for the invalidation and accepts
  `DISTRIBUTION_ID`; `make update-go` ships an already built zip.

- CloudFront edge per environment on the flat-rate Free plan: an ACM
  certificate and DNS records for the environment's domain, origin access
  control to the Next.js Function URL, and WAF blocking an IP after 300
  requests in 5 minutes. Public pages are cached until
  `make invalidate`, which `make publish-snapshot` and `make deploy-frontend`
  now run; `/preview/*`, `/admin/*` and 5xx answers are never kept. Next.js
  forwards CloudFront's `X-Amz-Cf-Id` to Go, and both log it as `cf_id`.
  After a failed pointer check, Go marks its answers `X-Snapshot-Stale` and
  logs `snapshot_stale`; pages built from them are not cached.
  `make check-edge` and `make perf-edge` check and measure an environment.

- Next.js on Lambda: a Lambda Web Adapter container (x86_64, 2048 MB, 15 s,
  buffered) behind an `AWS_IAM` Function URL, created by Terraform from
  `initial_image_tag` and shipped with `make deploy-frontend`; its role may
  invoke only the environment's Go Lambda. With `BACKEND_FUNCTION_NAME` set,
  Next.js calls Go through Lambda Invoke instead of `BACKEND_URL`. Go names the
  serving build in an `X-Build-ID` header, so each Next.js instance caches the
  manifest and a warm page makes one Go call. `POST /admin/reload` forwards to
  Go. The ECR repository moves to `sa-east-1`.

- `make perf-measure TAG=ENG-<n>` runs the whole designated-machine
  measurement in one terminal and commits the new `perf/history` record.

- Go Lambda serving the content API from S3 snapshots: builds publish an
  immutable, versioned artifact and then flip a `current.json` pointer
  (`make publish-snapshot`); the Lambda checks the pointer with a conditional
  GET per request, reloads only when it changes, keeps the last good snapshot
  on any failure and answers 503 before the first one. The same router serves
  Function URL events through Lambda Invoke, with Terraform-generated tokens
  in write-only SSM SecureString parameters, and admin reload answering 503
  until a build Lambda exists. Terraform adds a private snapshot bucket, the
  function, its least-privilege role and a 30-day log group per environment
  in `sa-east-1`; `make deploy-go` ships the code.

- AWS infrastructure foundation in Terraform: a `bootstrap` root owning the
  state bucket, the `blog.unframedworks.com` hosted zone and its Cloudflare
  delegation, the `unframed-frontend` ECR repository and the GitHub OIDC
  provider, plus staging and production roots calling a shared
  module. Terraform and provider versions are pinned exactly, and CI runs
  `terraform fmt -check` and `validate`.

- Stable URLs: articles and directories list former paths under `aliases`, and
  the public site answers them with a permanent 308 redirect to the current
  path, keeping the suffix below a directory alias and following chains of
  aliases in one redirect. Go validates aliases at scan time, reporting
  self-aliases, duplicates and published paths as per-item errors, and
  publishes the declared aliases as an additive `redirects` manifest member.
  Draft aliases publish nothing. A new `frontend-redirect` performance
  workload measures a redirect hit, and alias-heavy `BenchmarkScan` and
  `BenchmarkBuild` cases measure the build cost.

- Reader pages rendered by Next.js from the Go JSON API: articles and
  directory landing pages with their resolved theme, generated listings for
  directories without `index.md`, and navigation from the manifest. Drafts
  render only under `/preview/<token>/articles/<slug…>`, with build validation
  errors at `/preview/<token>/diagnostics`. Responses are validated with Zod,
  including `schemaVersion`; unpublished paths are 404s and a failing or
  invalid backend response is a 500 error page. Each page request sends one
  `X-Request-ID` to Go. New `frontend-article` and `frontend-listing`
  performance workloads measure an article and a listing.

- A JSON API serving the content build: `GET /manifest`, `GET /articles/*path`
  for published envelopes, token-gated draft previews with validation errors
  and a diagnostics report, and a token-gated synchronous `POST /admin/reload`.
  The server builds `CONTENT_ROOT` before listening and watches it, rebuilding
  200 ms after changes stop; a failed rebuild keeps the last good build
  serving. Requests carry an `X-Request-ID` correlation ID. Preview and admin
  tokens must be at least 32 URL-safe characters, and `BACKEND_ADDR` defaults
  to `127.0.0.1:8080` and refuses unspecified or public addresses.
  Performance workloads cover the manifest, an article and a miss, plus
  the manifest and an article of a generated 1,000-article tree
  (`make perf-content`); http workloads also record `response_bytes`.
- Content builds: each valid article, drafts included, is rendered from
  Markdown to safe HTML (CommonMark with GFM tables, strikethrough, autolinks
  and task lists; raw HTML dropped) into a versioned JSON envelope with its
  metadata, resolved configuration and body, alongside a public manifest of
  the site settings and published navigation. A build publishes
  versioned `article.published` and `validation.failed` events, correlated by
  build ID, through a replaceable publisher; locally, an in-process bus
  delivers them to structured logs and to JSON report files kept outside the
  content tree.
  The [document contract](docs/specs/document-contract.md) documents the format.
- A `perf gate` merge check for performance history, run by a `pull_request`
  CI job and locally via `make perf-gate`: every PR must append a
  `perf/history/` record, committed records are immutable, and the newest
  record's measured revision must match the merged content outside
  `perf/history/`. Records from non-canonical machines pass with a warning.
  The gate is presence-and-binding only; it sets no performance thresholds.
- Content tree scanning: a `content.Source` interface with a confined
  filesystem implementation, slug-form names with derived titles and URLs,
  typed TOML `.configuration` files and `+++` frontmatter with per-field
  errors and a theme cascading root → directory → article, and a validated
  manifest with the navigation tree, an article index including drafts, a
  separate asset list, and per-item validation errors. The
  [authoring schema](docs/specs/content-authoring.md) documents the format.
- Versioned performance history machinery: a declarative workload registry
  (`perf/workloads.json`), a vegeta-based backend runner producing gitignored
  raw run artifacts, compression into committed per-merge records under
  `perf/history/`, and a comparison/report tool computing deltas with 95%
  confidence intervals from stored statistics. JSON schemas under
  `perf/schema/` define the formats for non-Go producers; `make check`
  parse-validates the registry and committed records. First canonical
  baseline recorded for `GET /healthcheck`.
- Frontend performance measurements in the shared history: a Playwright
  runner records route-level TTFB, FCP and LCP against production servers,
  and a build runner records client JavaScript and CSS bundle sizes. Both
  are registry workloads (`frontend-root`, `frontend-bundle`) run by
  `make perf-run`. Schema version 2 moves the toolchain to each workload,
  and comparisons flag toolchain changes per workload; version 1 records
  remain readable.
- Read-only Go, performance and security reviewer subagent profiles and a
  manual handoff procedure for planner, implementer and reviewer roles.
- Security review skill that reviews backend, frontend, dependency and CI changes
  against specific security practices in their exposure and execution context,
  using only CI/CD artifacts and proposing targeted tests only for specific suspicions.
- Performance review skill for backend and frontend changes that analyzes supplied
  performance artifacts against the changelog and diff, separates avoidable
  overhead from accepted cost and flags missing performance tests, without running anything.
- Go engineering review skill that applies the shared Go principles and separates
  defects, uncertainties, trade-offs and preferences, with synthetic review cases.
- Interactive implementation-planning skill with required discussion coverage,
  linked follow-up issue formats and scoped examples, without implementation authority.
- Portable Go engineering implementation skill with shared review principles,
  invariant-focused boundary/null-handling examples, fuzzing/benchmarks, and
  request-correlation checks, following the repository-wide JSON v2 preference.
- Agent-neutral development instructions, a verification-focused PR template, and
  a reviewable Git-backed development environment blueprint with manual activation.

### Changed

- `POST /admin/reload` takes the admin token in `X-Admin-Token` instead of
  `Authorization`, which CloudFront's origin signature occupies; Next.js still
  sends it to Go as a bearer token. The unused Lambda permission letting the
  Next.js role invoke Go is removed; the role's own policy grants it.

- Performance history records (schema version 3) are bound to the measured
  content by a `content_hash`, the git tree ID of everything outside
  `perf/history/`, so the merge gate passes after squash and rebase merges.
  `make perf-run` refuses a dirty worktree and stamps the hash into every
  artifact, `compress` refuses mixed hashes, and `perf locate` finds the
  commit on `main` a record measured; `compare` and `report` show it.
- Consolidated documentation around canonical sources and readable prose, moved
  existing ESLint rationale into an ADR, and replaced repeated skill/host policy
  with links while preserving the methods, safeguards and executable environment.
- Streamlined Go skill guidance with explicit on-demand examples and a colocated
  token-performance report convention, preserving shared principles and safeguards.

### Security

- Request logs redact a preview token after a `preview` segment in any letter
  case, such as `/Preview/<token>/articles/a`, and after a `preview` segment
  inside a preview path's tail.

## [1.1.2] - 2024-09-27

### Added

### Changed

### Deprecated

### Removed

### Fixed
