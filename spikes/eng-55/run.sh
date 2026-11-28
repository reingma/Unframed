#!/usr/bin/env bash
# Runs the ENG-55 measurements from the operator's machine. Needs AWS
# credentials (the SSO profile), the applied spike root and ./build.sh.
# Writes raw samples, publish timings and CloudWatch logs to $OUT.
set -euo pipefail
cd "$(dirname "$0")/../.."
tf() {
  terraform -chdir=infra/terraform/spikes/eng-55 output -raw "$1" 2>/dev/null || {
    echo "run.sh: output $1 is missing; apply with -var image_tag=<pushed tag> first (README step 3)" >&2
    exit 1
  }
}
AWS_REGION=$(tf region)
export AWS_REGION AWS_DEFAULT_REGION=$AWS_REGION
DOMAIN=$(tf distribution_domain)
DIST=$(tf distribution_id)
BUCKET=$(tf bucket)
NEXT=$(tf next_function)
GO=$(tf go_function)
OUT=${OUT:-spikes/eng-55/results/$(date -u +%Y%m%dT%H%M%S)}
COLD=${COLD:-20} WARM=${WARM:-200} HIT=${HIT:-200}
mkdir -p "$OUT"
SAMPLES=$OUT/samples.jsonl
measure() { backend/bin/spike-measure sample -out "$SAMPLES" "$@"; }
started=$(($(date +%s) * 1000))

{
  echo "revision=$(git rev-parse HEAD)"
  echo "region=$AWS_REGION go_memory=512 next_memories=1024,2048"
  echo "cold=$COLD warm=$WARM hit=$HIT started=$(date -u +%FT%TZ)"
} > "$OUT/run.txt"

log() { echo "$(date +%T) $*" >&2; }

# retry reruns a command that fails transiently (e.g. DNS lookups).
retry() {
  local n
  for n in 1 2 3 4 5; do
    "$@" && return 0
    log "retry $n/5: $1 ${2:-} failed"
    sleep $((n * 3))
  done
  return 1
}
aws() { retry command aws "$@"; }

wait_updated() { aws lambda wait function-updated-v2 --function-name "$1"; }

# set_env forces new execution environments by changing an environment variable.
set_env() {
  local fn=$1 vars=$2
  aws lambda update-function-configuration --function-name "$fn" --environment "Variables={$vars}" >/dev/null
  wait_updated "$fn"
}

invalidate() {
  local id
  log "invalidating CloudFront (usually 1-5 min)"
  id=$(aws cloudfront create-invalidation --distribution-id "$DIST" --paths '/*' --query Invalidation.Id --output text)
  aws cloudfront wait invalidation-completed --distribution-id "$DIST" --id "$id"
}

publish() { log "publishing $1"; retry backend/bin/spike-publish -content "$1" -bucket "$BUCKET" | tee -a "$OUT/publish.jsonl"; }

run_workload() {
  local workload=$1 content=$2 path=$3
  publish "$content"
  invalidate
  for mem in 1024 2048; do
    log "$workload: Next.js memory $mem MB"
    aws lambda update-function-configuration --function-name "$NEXT" --memory-size "$mem" >/dev/null
    wait_updated "$NEXT"
    local label="$workload/next-$mem" url="https://$DOMAIN$path"
    # Cache the page without a query string; cold samples open their
    # connection with this hit, so it never reaches the Lambdas.
    measure -label "warmup" -url "$url" -warm-url "$url" -n 0
    for i in $(seq "$COLD"); do
      log "$label: cold sample $i/$COLD"
      set_env "$GO" "SNAPSHOT_BUCKET=$BUCKET,SPIKE_EPOCH=$label-$i"
      set_env "$NEXT" "BACKEND_LAMBDA_FUNCTION=$GO,SPIKE_EPOCH=$label-$i"
      measure -label "$label/cold" -url "$url" -warm-url "$url" -miss
    done
    measure -label "warmup" -url "$url" -n 5 -miss
    log "$label: $WARM warm misses"
    measure -label "$label/warm" -url "$url" -n "$WARM" -miss
    log "$label: $HIT cache hits"
    measure -label "$label/hit" -url "$url" -n "$HIT"
  done
}

# Publish-to-visible: change one article, publish, invalidate, poll until visible.
publish_visible() {
  local tmp marker start
  tmp=$(mktemp -d)
  for i in 1 2 3 4 5; do
    log "publish-to-visible $i/5"
    rm -rf "$tmp/site" && cp -r examples/site "$tmp/site"
    marker="spike-marker-$(date +%s%N)"
    printf '\n%s\n' "$marker" >> "$tmp/site/Essays/Hello-World.md"
    start=$(date +%s%N)
    publish "$tmp/site" >/dev/null
    invalidate
    until curl -fsS --retry 3 "https://$DOMAIN/essays/hello-world" | grep -q "$marker"; do sleep 1; done
    echo "{\"label\":\"publish-visible\",\"ms\":$((($(date +%s%N) - start) / 1000000))}" | tee -a "$OUT/publish-visible.jsonl"
  done
  rm -rf "$tmp"
}

[[ -d perf/content ]] || make perf-content
run_workload small examples/site /essays/hello-world
run_workload large perf/content /section-10/article-25
publish_visible

# Direct access to the Function URL must fail (IAM auth).
echo "direct function URL status: $(curl -s -o /dev/null -w '%{http_code}' "$(tf function_url)")" | tee -a "$OUT/run.txt"

for fn in "$NEXT" "$GO"; do
  aws logs filter-log-events --log-group-name "/aws/lambda/$fn" --start-time "$started" --output json > "$OUT/logs-${fn##*-}.json"
done
backend/bin/spike-measure summarize "$SAMPLES" | tee "$OUT/summary.md"
