# Current architecture

This document describes Unframed as implemented. Its
[maintenance and ownership policy](../../AGENTS.md#changelog-and-documentation)
and [decision records](../decisions/README.md) are separate.

## Structure and responsibilities

The repository is a shallow monorepo with independently runnable and buildable
Go and Next.js applications. There is one Go module and one npm project.
[ADR 0001](../decisions/0001-monorepo-and-rendering-boundary.md) records the choices
and future rendering boundary.

- [backend/cmd/server](../../backend/cmd/server/main.go) owns server setup,
  configuration, timeouts, graceful shutdown and lifecycle, not route
  definitions. It runs the startup build before listening and then starts the
  build manager and the content watcher.
- [backend/internal/router](../../backend/internal/router/router.go) registers
  explicit paths and methods through httprouter. Handlers use standard
  `http.HandlerFunc` signatures.
- [backend/internal/health](../../backend/internal/health/handler.go) implements
  the liveness endpoint.
- [backend/internal/content](../../backend/internal/content/manifest.go) owns the
  content domain types: the `Source` interface, names, configuration and the
  manifest. `FSSource` reads a local directory confined with `os.Root`;
  [content/s3source](../../backend/internal/content/s3source/s3source.go)
  reads an environment's versioned content bucket, pinning each read to the
  version it listed ([ADR 0014](../decisions/0014-versioned-s3-content-bucket.md)).
  Every source refuses files over 1 MiB.
  [content/scan](../../backend/internal/content/scan/scan.go) exports only `Scan`,
  which reads a `Source` into a validated manifest: the public navigation tree,
  an article index including drafts, each node's typed configuration and
  resolved theme, the separate list of assets, the redirect map of published
  aliases and per-item validation errors. The
  [authoring schema](content-authoring.md) owns the format and
  [ADR 0004](../decisions/0004-content-source-and-authoring-format.md) its rationale.
  Article nodes keep their Markdown body from the scan's single read.
  [content/render](../../backend/internal/content/render/render.go) exports only
  `Render`, which converts Markdown to safe HTML with goldmark.
- [backend/internal/document](../../backend/internal/document/document.go) owns the
  versioned JSON documents, the article envelope and the public manifest, and
  their decoders; the [document contract](document-contract.md) owns the format.
- [backend/internal/build](../../backend/internal/build/build.go) exports `Build`,
  which scans a `Source`, renders every valid article, drafts included, into
  envelopes, and publishes the build's events. Each build has a random build
  ID on its log records and events.
- [backend/internal/event](../../backend/internal/event/event.go) owns the
  event contract: self-contained, versioned `article.published` and
  `validation.failed` events that consumers in other processes can decode.
- [backend/internal/publish](../../backend/internal/publish/publish.go) owns the
  build's single outbound boundary, `Publisher`, which puts a build's events on
  a bus. `Local` is the in-process bus; it delivers to every `Subscriber` and
  joins their errors. On AWS,
  [snspub](../../backend/internal/publish/snspub/snspub.go) publishes each
  event as one message to the environment's SNS topic, 10 per `PublishBatch`,
  with the event kind in the `kind` message attribute for subscription
  filters. Reader email Lambdas are planned consumers; none exists yet.
- [backend/internal/subscriber](../../backend/internal/subscriber) holds the
  local subscribers: structured logs, and JSON report files that refuse
  directories inside the content root and build IDs that are not safe file
  names.
  [ADR 0005](../decisions/0005-document-envelope-rendering-and-fanout.md)
  records the document, rendering and event rationale.
- [backend/internal/snapshot](../../backend/internal/snapshot/snapshot.go) turns
  one successful build into an immutable snapshot: the manifest and every
  envelope encoded once, each with a SHA-256 content hash, and the per-item
  diagnostics. Each encoded document is decoded back through the `document`
  decoders; one that fails, such as an unknown `schemaVersion`, is excluded and
  reported as a diagnostic, and the manifest drops its links to excluded
  published envelopes so every nav link resolves. `Store` swaps snapshots
  atomically.
- [backend/internal/rebuild](../../backend/internal/rebuild/rebuild.go) owns the
  single build manager, `Manager`. Startup, watch and reload triggers only signal it: at most
  one build runs and one is pending, and further signals join the pending
  build. The startup build must succeed; afterwards a failed build keeps the
  last good snapshot serving. Each build logs its trigger, coalesced signal
  count, duration and outcome. A build cut short by shutdown is logged as
  canceled, not failed, and is not recorded as the last outcome.
- [backend/internal/watch](../../backend/internal/watch/watch.go) is the local
  change notifier, behind the build manager's consumer-owned `Notifier` interface and
  outside the read-only `content.Source`. It watches every non-hidden directory
  with fsnotify, adds directories created later and reports a burst once after
  a 200 ms quiet window. Watcher errors and event overflow force a rebuild.
  Network filesystems may not deliver notifications; there is no polling.
- [backend/internal/api](../../backend/internal/api/api.go) serves the current
  snapshot through the server-owned `Snapshots` read interface, never the
  content source, and assigns request correlation IDs.
  [ADR 0006](../decisions/0006-snapshot-serving-and-rebuilds.md) records the
  serving and rebuild rationale.
- [backend/internal/s3snapshot](../../backend/internal/s3snapshot/store.go)
  serves snapshots on AWS. `Publish` uploads a build as an immutable,
  versioned artifact (`snapshots/<build ID>.json.gz`, encoded by
  [snapshot](../../backend/internal/snapshot/artifact.go)) and then flips the
  `current.json` pointer, only if it still has the ETag `ReadRevision` read
  before the build; otherwise it returns `ErrPointerChanged` and leaves the
  newer pointer. `Store` implements `Snapshots`: every request makes a
  conditional GET of the pointer, the artifact loads only when the pointer's
  ETag changes, and any failure keeps the last good snapshot. On Lambda the
  check and any reload get at most 2 seconds per request.
- [backend/internal/release](../../backend/internal/release/release.go) runs
  one publish on AWS: read the pointer revision, build from the content
  source, publish with the conditional flip, invalidate the edge, then fan the
  events out. A refused flip builds again from a fresh revision, up to a set
  number of attempts, so the newest listing wins however runs overlap. Only
  the published build's events go out. A failed build or flip leaves the
  pointer unchanged; a fanout failure after the flip is logged and does not
  fail the run.
- [backend/internal/lambdaurl](../../backend/internal/lambdaurl/lambdaurl.go)
  serves Lambda Function URL events with any `http.Handler`.
  [backend/cmd/lambda](../../backend/cmd/lambda/main.go) runs the same router
  as the Go Lambda: it reads the preview and admin tokens (generated by
  Terraform as write-only SecureString parameters) from SSM at cold start,
  refuses equal tokens, answers 503 until a snapshot has loaded, and logs each
  invoke with the Lambda and correlation request IDs. Admin reload there sends
  one message to the build queue and answers 202.
  [backend/cmd/build](../../backend/cmd/build/main.go) is the build Lambda:
  each batch from the build queue runs one `release` run from the content
  bucket with 3 attempts, whatever the messages say, so duplicate and
  out-of-order events are harmless, and a failed run fails the batch for the
  queue to retry. [backend/cmd/publish](../../backend/cmd/publish/main.go)
  builds a content directory or content bucket and publishes it with one
  attempt, failing with a request to re-run if the pointer changed.
  [ADR 0015](../decisions/0015-upload-triggered-builds.md) records the build
  trigger, fanout and queued reload rationale.
  [ADR 0010](../decisions/0010-production-snapshot-serving-on-lambda.md)
  records the production serving rationale and the region split.
- [backend/internal/perf](../../backend/internal/perf) and
  [backend/cmd/perf](../../backend/cmd/perf) own the performance measurement
  machinery: registry parsing, the vegeta-based HTTP runner, compression of
  raw artifacts into committed history records, and comparison/report analysis.
- [frontend/perf](../../frontend/perf/frontend.perf.ts) owns the browser and
  build runners. They write raw artifacts in the shared schema, which the Go
  tool compresses: Playwright measures route TTFB, FCP and LCP against
  production servers, and the build runner measures client bundle bytes.
- [perf](../../perf/README.md) owns the workload registry, the versioned JSON
  schemas, committed history records under `perf/history/`, and gitignored raw
  runs and reports. [ADR 0003](../decisions/0003-performance-history-records-and-measurement.md)
  records the design.
- [frontend/src/app](../../frontend/src/app) owns Next.js App Router pages,
  layout and presentation, using React and strict TypeScript. Shared page
  components live in its private `_components` folder.
- [frontend/src/lib](../../frontend/src/lib/backend.ts) owns server-side
  communication and the [Zod schemas](../../frontend/src/lib/documents.ts) of
  external responses. Internal components do not need Zod wrappers; Go retains
  backend validation responsibility.
- [frontend/e2e](../../frontend/e2e) contains production integration tests;
  [frontend/deployed](../../frontend/deployed) checks a deployed environment.
- [infra/terraform](../../infra/terraform/README.md) owns the AWS Terraform: a
  `bootstrap` root for account-wide resources and one root per environment
  calling a shared module ([ADR 0009](../decisions/0009-terraform-roots-and-environments.md)).
  The module creates each environment's content and snapshot buckets, Go
  serving and build Lambdas, build queue with its failure queue, and
  content-events SNS topic in `sa-east-1`; Terraform creates the functions
  with placeholder code and `make deploy-go` ships the real code. It also creates the environment's
  GitHub deploy role and its alarms, which email through SNS.
- [.agents/skills](../../.agents/skills) contains repository-local methods and
  isolated examples, not another application module.

There is no workspace manager, shared package, generic service/repository layer,
custom routing framework, Docker or task-orchestration framework.
[.gitignore](../../.gitignore) owns generated-output, environment and state exclusions.

## Tooling sources

Exact runtime and direct dependency pins live in
[backend/go.mod](../../backend/go.mod), [frontend/package.json](../../frontend/package.json)
and [frontend/.nvmrc](../../frontend/.nvmrc). Resolved dependencies are recorded in
[go.sum](../../backend/go.sum) and [package-lock.json](../../frontend/package-lock.json).
The repository's [JSON API preference](../../AGENTS.md#repository-preferences-and-boundaries)
also applies to isolated Go examples.

Styling uses minimal CSS without a component library. The
[ESLint configuration](../../frontend/eslint.config.mjs) uses the core,
TypeScript and React Hooks recommended rules. [ADR 0002](../decisions/0002-eslint-preset-selection.md)
records the preset decision and its revisit conditions.

## HTTP and rendering contract

Go exposes `GET /healthcheck` with HTTP 200, `Content-Type: application/json` and
`{"status":"ok"}`. It checks liveness, not readiness of future dependencies.

The request path is **browser → Next.js → Go**. The browser does not call Go
directly, so Go needs no browser CORS configuration. Next.js renders every page
on the server and its production build succeeds without a running backend.
Each page fetches its article from Go without caching. Each Next.js instance
keeps the latest manifest that named its build and reuses it while article
answers carry the same `X-Build-ID`; a different or missing ID fetches the
manifest again, in parallel with the article on a cold instance. If a publish
lands between the two, both are fetched once more, and a second mismatch is a
backend failure, so a page never mixes builds.

`BACKEND_URL` is a configurable, server-only absolute backend origin. On AWS,
`BACKEND_FUNCTION_NAME` replaces it: Next.js invokes that Go Lambda with a
Function URL event, under the same 2-second timeout, and a function error or
malformed answer is an unavailable backend.
Never prefix it with `NEXT_PUBLIC_`. Go's `BACKEND_ADDR` controls its listen address;
changing either address requires no source edit. `BACKEND_URL` defaults to
`http://127.0.0.1:8080` and `BACKEND_ADDR` to `127.0.0.1:8080`. Only the Next.js
server calls Go, so `BACKEND_ADDR` must name `localhost` or a loopback or
private IP; an unspecified (`:8080`, `0.0.0.0`) or public address stops startup.

Go serves the build output as JSON. `Content-Type` is `application/json`, and
the bodies are the snapshot's pre-encoded [documents](document-contract.md):

| Route                                | Response                                                                                                                                         |
| ------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------ |
| `GET /manifest`                      | The public manifest. Each nav node's `urlPath` addresses its article.                                                                            |
| `GET /articles/*path`                | The published envelope at the slug path; `/articles/` is the root landing page.                                                                  |
| `GET /preview/:token/articles/*path` | The draft at the path, otherwise the published envelope. A miss is a 404 listing the validation errors of the item and its ancestor directories. |
| `GET /preview/:token/diagnostics`    | The serving build's ID, time and counts, every validation error and the latest build outcome, which may be a failure.                            |
| `POST /admin/reload`                 | Runs a build that starts after the request and returns its `buildId`, `envelopes` and `validationErrors`. On AWS it queues one and returns 202. |

- Article paths are lowercase slug segments. Drafts, invalid items, unknown
  paths, dot or empty segments, trailing slashes, encoded `/` or `\` and other
  non-slug segments all return the same `404 {"error":"not found"}`. Go never
  cleans or redirects paths; it publishes alias redirects in the manifest.
- `PREVIEW_TOKEN` gates both preview routes; a wrong token or an unset one
  returns the same public 404. Preview links are shareable, so the token is a
  shareable credential.
- Both tokens must be 32 to 256 characters of the URL-safe base64url alphabet
  `[A-Za-z0-9_-]`, and the two must differ; otherwise startup fails.
- `ADMIN_TOKEN` gates reload only, and only as `Authorization: Bearer <token>`.
  Reload returns 404 when the token is unset, 401 for a missing or wrong token,
  including the preview token, 500 when its build fails, 503 when the server
  shuts down first and 504 when it waits longer than 8 seconds. On AWS it
  returns `202 {"queued":true}` once the build queue accepts the request, and
  503 when it does not; the queued build's result appears in the logs and
  validation-failure emails, not in the response. A client that
  disconnects first is logged with status 499. Tokens are compared in constant time and never logged.
- Next.js sends `X-Request-ID`. Go keeps an ID of at most 128 characters from
  `[A-Za-z0-9._-]` and otherwise generates one, and echoes it in the response.
  Each request log carries it, the URL path with everything after a `preview`
  segment in any letter case redacted (a well-formed preview path keeps a
  tail that has no `preview` segment of its own),
  the status, the duration and the serving build ID.
- Every response that reads a snapshot, including its 404s and preview
  misses, names the build in `X-Build-ID`. Denied previews and reload do not.
- Every response comes from one snapshot. Requests never read the content
  source; the watcher keeps snapshots fresh. Content hashes are computed but no
  caching headers are served.

Next.js serves these pages; [ADR 0007](../decisions/0007-nextjs-page-resolution-and-preview-routes.md)
records why:

| Page                                | Rendering                                                                                                                                                                                                    |
| ----------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `/<slug…>`                          | Looks the path up in the manifest. An article or a directory with `hasIndex` renders its envelope; another directory renders a generated listing of its children; a manifest redirect answers 308; else 404. |
| `/preview/<token>/articles/<slug…>` | Renders Go's preview envelope, draft included, or a directory listing. Another miss shows Go's validation errors for the path.                                                                               |
| `/preview/<token>/diagnostics`      | Renders Go's diagnostics report.                                                                                                                                                                             |

- Every page shows the site title and the manifest navigation in Go's order.
  The page theme is set as CSS custom properties from the envelope's
  `resolvedConfig`, or the site theme on listings, so the stylesheet is static.
  The envelope body is inserted as Go rendered it.
- Responses are validated with Zod before rendering. A manifest or envelope
  with a missing or unknown `schemaVersion`, schema-invalid data, malformed
  JSON, a status other than 200 or 404, a connection failure or a two-second
  timeout renders the error page with HTTP 500, never partial data. Each failure
  is logged as JSON with the request ID and the Go path, with the preview token
  redacted.
- A public path that is not in the manifest's navigation but matches one of its
  `redirects` answers a permanent 308 redirect to the target, keeping the
  suffix below a directory alias; the deepest matching alias wins. The target
  is followed through further aliases until none matches, so a chain of
  renames costs the reader one hop; the manifest lists only declared aliases,
  and no target is at or below a source, so every chain ends. Each hit is
  logged as JSON with the request ID and the from and final to paths. Next.js
  pages can only send 307 or 308, so 308 stands in for the 301 that was
  planned; both are permanent and cached by clients.
- Any other public path that is not in the manifest, including drafts, draft
  aliases, invalid items and non-slug segments, is a 404 and is never cleaned. A preview token that is not 32 to 256
  characters of `[A-Za-z0-9_-]` is a 404 without a request to Go, and Go's
  public 404 for a wrong token is a 404 too.
- Next.js serves `POST /admin/reload` by sending the viewer's `X-Admin-Token`
  header to Go as `Authorization: Bearer <token>`, with a 10-second timeout,
  and returning Go's status and body; an unreachable Go is a 503. The viewer
  cannot use `Authorization` itself, because CloudFront's origin signature
  occupies it. Next.js never checks or logs the tokens.
- Each page request makes one correlation ID and sends it as `X-Request-ID` on
  all its Go requests. A well-formed `X-Amz-Cf-Id` from CloudFront goes to Go
  as well; Next.js failure and redirect logs and Go's request log carry it as
  `cf_id`.
- In AWS, CloudFront on the flat-rate Free plan is the only public entry
  ([ADR 0012](../decisions/0012-cloudfront-edge-on-the-free-plan.md)). It
  reaches the `AWS_IAM` Function URL through origin access control and
  forwards only the path for public pages, never query strings, cookies or
  viewer headers. Public GET and HEAD answers with status 200, 301, 308 or 404
  get `public, max-age=0, s-maxage=31536000` from `src/edge-cache.mjs`, so
  CloudFront keeps them until an invalidation of `/*`, which every build
  Lambda publish, `make publish-snapshot` and frontend deploy starts. `/preview/*` and `/admin/*` are never cached, and 5xx
  answers are not kept. When its pointer check fails, the Go Lambda answers
  from the snapshot in memory with `X-Snapshot-Stale: 1`, and a page built
  from any such answer keeps Next.js's `no-store`, so CloudFront holds it for
  at most a second. WAF blocks an IP after 300 requests in 5 minutes.
- Preview pages send `noindex, nofollow` and `no-referrer`, and their links
  stay under the preview prefix. A top-level content item with the slug
  `preview` is unreachable on the public site, and neither is a published
  path or alias `/admin/reload`, which the reload route answers; Go does not
  reject either yet.

Remote event consumers such as reader email,
appearance configuration beyond the theme, content providers other than the
filesystem and S3, math, authentication and database storage are not implemented. The API has
no generic response envelope, GraphQL/gRPC or code generation. Binary-response
contracts remain undecided; see ADR 0001 rather than treating them as implemented features.

## Verification and environment entry points

[README](../../README.md#commands-and-verification) owns runnable setup and check
instructions. [Makefile](../../Makefile) delegates to native commands, and
[CI](../../.github/workflows/ci.yml) verifies the applications and isolated Go
examples. The [Deploy workflow](../../.github/workflows/deploy.yml) ships code
to staging after CI passes on `main` and to production after approval, with a
GitHub OIDC role per environment and no stored AWS keys
([ADR 0013](../decisions/0013-code-deploys-from-github-actions.md)). After each
deploy it runs `make check-edge` and, on staging, the content-independent
[deployed suite](../../frontend/deployed). There are no coverage-percentage gates.

Behavior is exercised by the [health](../../backend/internal/health/handler_test.go),
[content](../../backend/internal/content),
[document](../../backend/internal/document),
[build](../../backend/internal/build),
[event](../../backend/internal/event),
[publish](../../backend/internal/publish),
[release](../../backend/internal/release/release_test.go),
[subscriber](../../backend/internal/subscriber),
[router](../../backend/internal/router/router_test.go),
[communication](../../frontend/src/lib/backend.test.ts),
[schema](../../frontend/src/lib/documents.test.ts),
[presentation](../../frontend/src/app/_components/components.test.tsx) and
[integration](../../frontend/e2e) tests. The [agent verification policy](../../AGENTS.md#setup-and-verification)
governs test selection.

The [Go skill](../../.agents/skills/go-engineering/SKILL.md) provides one shared
implementation/review method and standalone examples compiled by file list.
The [Go review skill](../../.agents/skills/go-engineering-review/SKILL.md) applies
that method to requested reviews, with optional synthetic review cases.
The [performance review skill](../../.agents/skills/performance-review/SKILL.md)
analyzes supplied performance artifacts against the diff for requested reviews
and runs nothing. Committed performance history lives under
[perf/history/](../../perf/README.md): one compressed record per merge to
`main`, produced by the local backend and frontend runners on the designated
machine and validated for shape by `make check`. A `pull_request` CI job runs
the `perf gate` presence-and-binding check: the diff must append a record,
committed records are immutable, and the newest record's `content_hash` (the
tree ID of the measured content outside `perf/history/`, captured when the run
starts on a clean worktree) must match the merge head's, so squash and rebase
merges stay verifiable ([ADR 0008](../decisions/0008-content-bound-history-records.md)). The gate measures
nothing — CI never produces records; there is no performance-threshold gate
and no per-component frontend measurement; raw run artifacts are local-only.
The [security review skill](../../.agents/skills/security-review/SKILL.md) reviews
changed code against specific security practices in its exposure and execution
context for requested reviews, using only CI/CD artifacts. CI produces no
dependency audit or secret-scan output, and there is no security gate.
The three reviews also run as read-only Devin CLI subagent profiles in
[.agents/agents/](../../.agents/agents/), started manually as
[review handoffs](../review-handoffs.md) describes; nothing triggers them.
The [planning skill](../../.agents/skills/implementation-planning/SKILL.md)
provides its interactive method and optional issue formats and examples.
[Workflow guidance](../workflow.md#repository-skills) owns discovery, loading and
report conventions. No reviewer profiles, automatic review wiring, global
installation or automatic issue execution are configured.

The [Linux development blueprint](../../.devin/blueprint.yaml) owns environment
initialization and maintenance. [Workflow guidance](../workflow.md#manual-activation-after-merge)
owns activation and fresh-session verification; this document does not assert
that a reviewed definition has been activated. The AWS foundation (state
bucket, hosted zone, image repository, GitHub OIDC provider) is defined
in [infra/terraform](../../infra/terraform/README.md) and applied by hand; no
application runs on AWS yet.
