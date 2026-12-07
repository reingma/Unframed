# 0014 — Versioned S3 content bucket

Status: accepted in [ENG-38](https://linear.app/unframed-blog/issue/ENG-38)
planning (2026-12-07); implemented under ENG-38. Completes the S3 side of
[ADR 0004](0004-content-source-and-authoring-format.md)'s `content.Source`.

## Context

On AWS the content tree needs a canonical home that builds can read without
a local directory, and the planned upload-triggered build
([ENG-39](https://linear.app/unframed-blog/issue/ENG-39)) needs an event
source. Uploading a tree is not atomic, and
[ENG-51](https://linear.app/unframed-blog/issue/ENG-51) needs each build to
name the exact source state it read.

## Decision

- Each environment has its own content bucket,
  `unframed-<env>-content-<account>`, separate from the snapshot bucket:
  private, encrypted, TLS only, bucket-owner enforced, with versioning on.
  Every object key is a content path; keys that are not are skipped.
- `s3source.Source` lists the latest version of every object with
  `ListObjectVersions`, skipping deleted ones, and records each version ID on
  `content.File.Version`. `ReadFile` reads exactly the listed version, so a
  build matches one listing even while an upload is in progress. Reads stay
  sequential.
- Every source refuses to read files over 1 MiB (`content.MaxFileBytes`); such
  a file is one unreadable item and the rest of the site builds.
- Old versions expire 90 days after they are replaced, expired delete markers
  are removed, and incomplete multipart uploads abort after 7 days.
- Rejected: a `content/` prefix in the snapshot bucket (versioning would keep
  every pointer flip, and an upload trigger would need a prefix filter to keep
  a build from triggering itself); reading the latest object without pinning
  (a build can mix two uploads); downloading the whole tree in parallel up
  front (scanner rules in the source, and assets the scanner never reads).

## Consequences

- An upload is visible to the next build that lists the bucket; until the
  build Lambda exists, that is `make publish-snapshot` run by hand.
- A build makes one `GetObject` per file it reads. If a measured 1,000-article
  build misses the 2-minute publish budget, bounded parallel reads in the
  scanner are the next step.
- A wrong upload or `sync --delete` is recoverable from S3 for 90 days; longer
  history lives in the git-tracked authoring copy.
