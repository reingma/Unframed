# 0009 — Terraform roots and environments

Status: accepted in [ENG-33](https://linear.app/unframed-blog/issue/ENG-33)
planning (2026-11-03), amended on [ENG-56](https://linear.app/unframed-blog/issue/ENG-56)
(2026-11-28); implemented under ENG-56. The region bullet is superseded by
[ADR 0010](0010-production-snapshot-serving-on-lambda.md).

## Context

The AWS deployment runs staging and production in one account, with Terraform
applied locally by Gabriel. Some resources outlive any environment: the state
bucket, the hosted zone (recreating it changes its nameservers and breaks the
Cloudflare delegation), the image repository and the GitHub OIDC provider.
The first apply ([ENG-61](https://linear.app/unframed-blog/issue/ENG-61)) put
the zone in the production root, where adding staging would have created a
second zone with conflicting NS records.

## Decision

- Two kinds of root. `bootstrap` holds the account foundation and is never
  destroyed; its zone and NS records carry `prevent_destroy`. Each environment
  has its own directory under `environments/`, with its own S3 state key,
  calling the shared `modules/blog` module.
- Environments look up the zone and the ECR repository by name instead of
  reading bootstrap's state, so they depend on names, not on another state file.
- The domain `blog.unframedworks.com` stays registered at Cloudflare and is
  delegated to a Route 53 zone with NS records managed by the Cloudflare provider.
- Everything runs in `us-east-1`, which is cheaper than `sa-east-1`; cache
  misses from Brazil pay the longer round trip ([ENG-55](https://linear.app/unframed-blog/issue/ENG-55) measures it).
- The billing budget stays a hand-managed console resource: it depends on
  nothing else, and managing it would put alert addresses in state.
- Terraform and provider versions are pinned exactly; CI runs `fmt -check`
  and `validate` but never `plan` or `apply`.
- Rejected: one root with per-environment backend and variable files (the
  environment is chosen by flags on every command) and Terraform workspaces
  (the active environment is hidden local state, and production's state key
  would move).

## Consequences

- An environment can be destroyed and recreated without touching DNS.
- Environment-specific differences live in each environment's module call,
  visible in review, rather than in conditionals keyed on a workspace.
- Bootstrap must be applied before any environment, and bootstrap changes
  affect both environments at once.
