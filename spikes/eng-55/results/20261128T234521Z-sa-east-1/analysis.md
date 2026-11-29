# ENG-55 results: sa-east-1 re-run, 2026-11-29, client in Brazil (POP GRU1-P2)

Revision `19c021e`, Lambdas, ECR and snapshot bucket in sa-east-1, CloudFront
unchanged. Go 512 MB arm64, Next.js 1024/2048 MB x86_64. Same method and
scripts as `../20261128T225010Z/analysis.md`.

## Budgets (p95)

| Budget | us-east-1 | sa-east-1, Next 1024 | sa-east-1, Next 2048 |
|---|---|---|---|
| Cache hit ≤ 100 ms | 19–28 ms pass | 18–27 ms pass | 19–21 ms pass |
| Warm miss ≤ 300 ms | 614–808 ms FAIL | small 209 pass, large 409 FAIL | small 204 pass, large 315 FAIL |
| Cold miss ≤ 2 s | 2.30–3.10 s FAIL | 2.44–2.52 s FAIL | 1.77–1.91 s pass |
| Publish-to-visible ≤ 2 min | ~25.5 s pass | ~24.6 s pass | |

## Where a miss spends its time (p50)

| Part | us-east-1 | sa-east-1 |
|---|---|---|
| Outside Lambda, warm | 428–456 ms | small 36 ms, large 91–101 ms |
| Outside Lambda, cold | 626–652 ms | 215–267 ms |
| Next.js init | 546–588 ms | 479–488 ms |
| Next.js cold duration 1024 / 2048 | 1525 / 1060 ms | 1476 / 973 ms |
| Next.js warm duration 1024 / 2048 | 108 / 85 ms | 104 / 85 ms |
| Go warm duration / pointer GET | 13 / 11.5 ms | 14 / 12.8 ms |

- Moving the Lambdas next to the POP removed ~400 ms from every miss; Lambda
  work itself is unchanged.
- The 1,000-article workload now matters: its page is 21 KB against 2.4 KB
  (navigation for every article), and its warm miss is ~100 ms slower, roughly
  60 ms outside Lambda and the rest in Next.js rendering.
- Warm TTFB is spread in ~50–100 ms steps (small/2048: 62 samples at 50–100 ms,
  113 at 100–150 ms); the cause is not identified.
- Cold misses at 2048 MB pass with 90–230 ms of margin; 1024 MB fails.
- Direct requests to the Function URL return 403.
