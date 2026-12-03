#!/usr/bin/env bash
# Checks an environment's CloudFront edge after an apply or deploy (make
# check-edge ENV=staging). It sends about 12 requests, well inside the per-IP
# rate limit. EDGE_DOMAIN and FUNCTION_URL replace the Terraform outputs, which
# the Deploy workflow cannot read.
set -euo pipefail

env=${1:?usage: check-edge.sh staging|production}
root="$(dirname "$0")/environments/$env"
domain=${EDGE_DOMAIN:-$(terraform -chdir="$root" output -raw domain)}
function_url=${FUNCTION_URL:-$(terraform -chdir="$root" output -raw frontend_function_url)}
failed=0

check() { # check <description> <actual> <expected pattern>
  if [[ $2 =~ $3 ]]; then echo "ok   $1"; else echo "FAIL $1: got '$2'"; failed=1; fi
}
headers() { curl -sS -o /dev/null -D - "$@" | tr -d '\r' | tr 'A-Z' 'a-z'; }
field() { sed -n "s/^$1: //p" | head -1; }

missing="https://$domain/edge-check-$(date +%s)-$RANDOM"
first=$(headers "$missing")
# A hit within a second of caching carries no Age header, so wait before the
# repeat.
sleep 2
second=$(headers "$missing")
check "a public 404 is cached with s-maxage" "$(field cache-control <<<"$first")" "s-maxage=31536000"
# CloudFront labels a 404 "Error from cloudfront" whether or not it was cached;
# an Age header shows the repeat came from the cache.
check "its first request goes to the origin" "$(field x-cache <<<"$first")" "^(miss|error) from cloudfront"
check "its repeat comes from the cache" "$(field x-cache <<<"$second") age=$(field age <<<"$second")" "^hit from cloudfront|age=[1-9][0-9]*$"

preview="https://$domain/preview/not-a-valid-token/articles/"
headers "$preview" >/dev/null
check "preview is never cached" "$(headers "$preview" | field x-cache)" "^(miss|refreshhit) from cloudfront"

check "RSC: 1 still gets HTML" "$(headers -H 'RSC: 1' "https://$domain/" | field content-type)" "^text/html"
check "HTTP redirects to HTTPS" "$(curl -sS -o /dev/null -w '%{http_code}' "http://$domain/")" "^301$"
check "the Function URL rejects unsigned requests" "$(curl -sS -o /dev/null -w '%{http_code}' "$function_url")" "^403$"

# No token: Go answers 401, or 503 while reload is disabled. A 403 would mean
# origin access control rejected the POST.
empty_sha256=e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
reload=$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H "x-amz-content-sha256: $empty_sha256" "https://$domain/admin/reload")
check "reload reaches Go through origin access control" "$reload" "^(401|503)$"

exit $failed
