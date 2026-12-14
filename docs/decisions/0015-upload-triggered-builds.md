# 0015 — Upload-triggered builds

Status: accepted in [ENG-39](https://linear.app/unframed-blog/issue/ENG-39)
planning (2026-12-14); implemented under ENG-39. Builds on
[ADR 0010](0010-production-snapshot-serving-on-lambda.md)'s snapshot pointer,
[ADR 0014](0014-versioned-s3-content-bucket.md)'s content bucket and
[ADR 0005](0005-document-envelope-rendering-and-fanout.md)'s event fanout.

## Context

Publishing meant running `make publish-snapshot` by hand after uploading
content. The architecture records planned an S3 event → queue → build Lambda
path with reserved concurrency of 1 and a synchronous production reload.
Reserved concurrency needs 100 unreserved executions, which new accounts
often lack, and it would not stop a manual publish from racing the Lambda. A
synchronous reload would need longer Lambda timeouts and would still fail at
CloudFront's 30-second origin timeout for longer builds.

## Decision

- Content bucket uploads and deletes notify an SQS queue per environment. A
  10-second batch window and batches of up to 100 messages coalesce an upload
  burst; any batch runs one full build of the bucket, ignoring the messages'
  contents, so duplicate and out-of-order events are harmless. The queue
  invokes at most 2 builds at once, the lowest limit SQS allows.
- **Conditional pointer flip instead of single-flight.** A build reads
  `current.json`'s ETag before listing the content and flips it with
  `If-Match`, or `If-None-Match: *` when there is none. A refused flip builds
  again from a fresh ETag, up to 3 times per invocation, so the newest listing
  always wins and contention does not use the queue's retries. Manual
  `make publish-snapshot` uses the same flip with one attempt and asks for a
  re-run.
- Order per build: artifact, conditional flip, `/*` invalidation without
  waiting, then fanout. A failed build leaves the pointer unchanged and fails
  the batch; after 3 receives, 12 minutes apart (six times the 120-second
  function timeout), it moves to a failure queue whose alarm emails.
- **SNS fanout.** One topic per environment receives every event of each
  published build, one message per event with its kind as the `kind` message
  attribute. `alarm_email` subscribes with a filter for `validation.failed`.
  Per-reader filtering, such as by section, related articles or updates to one
  article, belongs in the future email Lambda
  ([ENG-40](https://linear.app/unframed-blog/issue/ENG-40)). A fanout failure
  after the flip is logged and does not fail the build, since a retry would
  rebuild content that is already live.
- **Queued reload.** On AWS, `POST /admin/reload` sends one queue message and
  answers 202; the local server still builds and answers 200 with the build.
  Each Go deploy queues a rebuild too, so rendering changes go live without an
  upload.
- Rejected: reserved concurrency of 1 (account limits, unprotected manual
  publishes); EventBridge (USD 1 per million events, and it would still need
  SNS for email); a synchronous reload (timeouts) or none on AWS.

## Consequences

- Upload-to-visible time is the batch window plus one build plus the
  invalidation, estimated at 30–60 seconds against the 2-minute budget; staging
  verification measures it.
- Every build announces every article, and a file that stays invalid emails
  again on every build. Telling new from changed articles needs a per-article
  revision, left to ENG-40.
- Refused flips and failed builds leave unreferenced artifacts in the snapshot
  bucket. They are small, and nothing reads them.
- SNS delivers at least once, so consumers drop duplicate events by ID.
