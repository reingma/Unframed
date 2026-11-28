# ENG-55 results: 2026-11-28, client in Brazil (CloudFront POP GRU1-P5)

Revision `bec78cc`, us-east-1, Go 512 MB arm64, Next.js 1024/2048 MB x86_64.
Raw data: `samples.jsonl.gz` (client), `logs-*.json.gz` (CloudWatch),
`publish*.jsonl`. Reproduce the breakdown with `python3 breakdown.py` and
`python3 outside_lambda.py` in this directory.

## Budgets

| Budget | Result (p95) | Verdict |
|---|---|---|
| Cache hit ≤ 100 ms | 19–28 ms | pass |
| Warm miss ≤ 300 ms | 614–808 ms | FAIL |
| Cold miss ≤ 2 s | 2.30–3.10 s | FAIL |
| Publish-to-visible ≤ 2 min | ~25.5 s (5/5 runs) | pass |

The 3-article and 1,000-article workloads behave the same; snapshot size is not a factor.

## Where a miss spends its time (p50)

| Part | Warm 1024 | Warm 2048 | Cold 1024 | Cold 2048 |
|---|---|---|---|---|
| Outside Lambda (client TTFB minus Next.js init and duration) | 440–456 ms | 428–445 ms | 628–651 ms | 626–652 ms |
| Next.js init | – | – | 588 ms | 546 ms |
| Next.js duration | 108 ms | 85 ms | 1525 ms | 1060 ms |
| of which Go `Invoke` (manifest + article, sequential) | ~64 ms | ~64 ms | up to ~700 ms (p95) | same |
| Go duration (warm / cold first invoke) | 13 ms | | 30 ms + 219 ms init | |
| Go pointer conditional GET | 11.5 ms | | 110 ms at init | |

- Warm misses: Lambda work is ~100 ms. About 440 ms is outside Lambda, in the
  CloudFront GRU → us-east-1 origin leg. Its size (~3–4 Brazil–Virginia round
  trips) and the 197 ms minimum suggest CloudFront rarely reused its origin
  connection, so most misses paid TCP and TLS setup. The data doesn't prove this.
- Cold misses: the Next.js first request (1.06–1.53 s) dominates, followed by
  the ~550 ms container init. Forcing Go cold at the same time adds its init
  and first S3 GET to the first manifest call (the worst case).
- Direct requests to the Function URL return 403 (IAM auth works).
