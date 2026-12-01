#!/usr/bin/env bash
# Measures CloudFront misses and hits for an environment (make perf-edge
# ENV=staging). Run it from Brazil right after `make invalidate`, against the
# 1,000-article site, at least 5 minutes after other requests: it sends about
# 2 * ARTICLES + 1 requests, which must stay under the per-IP rate limit.
set -euo pipefail

env=${1:?usage: edge-latency.sh staging|production}
articles=${ARTICLES:-100}
domain=$(terraform -chdir="$(dirname "$0")/../infra/terraform/environments/$env" output -raw domain)
base="https://$domain"

# Articles are the nav links no other link sits under; "/" and section
# listings are dropped, so only article pages enter the p95.
mapfile -t paths < <(curl -sS "$base/" | grep -o 'href="/[^"#?]*"' | sed 's/^href="//; s/"$//' |
  grep -v '^/_next/' | awk '!seen[$0]++ {links[++n] = $0}
    END {for (i = 1; i <= n; i++) {leaf = links[i] != "/"
      for (j = 1; j <= n && leaf; j++) if (index(links[j], links[i] "/") == 1) leaf = 0
      if (leaf) print links[i]}}' | head -n "$articles")
((${#paths[@]})) || { echo "no article links on $base/"; exit 1; }

misses=() hits=() unexpected=0
measure() { curl -sS -o /dev/null -D - -w 'ttfb %{time_starttransfer}\n' "$base$1" | tr -d '\r'; }
ms() { awk '/^ttfb /{printf "%.0f", $2 * 1000}'; }
cache() { sed -n 's/^[Xx]-[Cc]ache: //p'; }
for path in "${paths[@]}"; do
  first=$(measure "$path")
  second=$(measure "$path")
  if [[ $(cache <<<"$first") == Miss* && $(cache <<<"$second") == Hit* ]]; then
    misses+=("$(ms <<<"$first")")
    hits+=("$(ms <<<"$second")")
  else
    unexpected=$((unexpected + 1))
  fi
done

p95() { printf '%s\n' "$@" | sort -n | awk '{v[NR] = $1} END {i = int(NR * 0.95 + 0.999); print v[i]}'; }
echo "articles: ${#paths[@]}, measured: ${#misses[@]}, skipped (not miss then hit): $unexpected"
echo "miss p95: $(p95 "${misses[@]}") ms (budget 300)"
echo "hit  p95: $(p95 "${hits[@]}") ms (budget 100)"
