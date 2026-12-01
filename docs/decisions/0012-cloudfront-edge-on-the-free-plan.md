# 0012: CloudFront edge on the Free plan

- Status: accepted
- Date: 2026-12-01
- Work: [ENG-59](https://linear.app/unframed-blog/issue/ENG-59), with rate
  limiting moved from [ENG-42](https://linear.app/unframed-blog/issue/ENG-42)

## Context

[ADR 0011](0011-nextjs-on-lambda.md) leaves the Next.js Function URL behind
`AWS_IAM` for CloudFront to sign. Going public needs caching, TLS on the blog
domains and a per-IP rate limit, and the edge must cost nothing. Pay-as-you-go
WAF costs about USD 7 a month per web ACL. The CloudFront flat-rate Free plan
includes WAF and DDoS protection at USD 0, but allows only AWS-managed cache,
origin-request and response-headers policies. Next.js marks every
request-rendered page `no-store` and cannot be told otherwise, and the managed
CachingOptimized policy would then keep pages for 1 second.

## Decision

- Each environment has its own distribution, web ACL and Free-plan
  subscription, plus an ACM certificate in `us-east-1` and alias records.
- A module preloaded into the Next.js server, `frontend/src/edge-cache.mjs`,
  sets `public, max-age=0, s-maxage=31536000` on public GET and HEAD answers
  with status 200, 301, 308 or 404. CachingOptimized follows it, so pages stay
  at the edge until an invalidation and browsers revalidate on every visit.
  `make publish-snapshot` and `make deploy-frontend` invalidate `/*`, since a
  deploy also removes the old build's assets.
- An invalidation runs once, but a Go instance whose pointer check fails keeps
  answering from its older snapshot. Go marks those answers
  `X-Snapshot-Stale`, and the preload leaves any page built from one
  `no-store`, so the edge never keeps an old page past the publish. It finds
  the page's response through an `AsyncLocalStorage` entered on each request.
- Public pages forward only the path. Next.js answers `RSC: 1` with a Flight
  payload and CloudFront ignores `Vary`, so a forwarded header could poison
  the HTML cache.
- `/preview/*` and `/admin/*` use CachingDisabled. Only `/admin/*` forwards
  viewer headers, for `X-Admin-Token` and the `x-amz-content-sha256` that
  origin access control needs on a POST. 5xx answers are never kept.
- WAF blocks an IP after 300 requests in 5 minutes, counting assets (a page
  load is about 8). The Free plan rejected a web ACL with a second rule
  scoped to `/admin/`, so reload shares that limit.

## Consequences

- The cache header depends on how Next.js writes responses; e2e tests assert
  it per answer class, so an upgrade that changes it fails CI.
- Plan limits apply: 1 million requests a month without overage charges, 5
  cache behaviors, 5 WAF rules and no custom policies. A move to custom cache
  policies needs the Business plan or pay-as-you-go pricing.
- A covered distribution can't be deleted and its web ACL can't be removed
  while the subscription exists.
- The account must not be on the AWS Free Tier account plan.
- Readers sharing an IP share its rate limit.
