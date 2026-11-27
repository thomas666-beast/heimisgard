#!/usr/bin/env bash
# usage: scripts/check-headers.sh http://127.0.0.1:8080 [node-id]
set -euo pipefail
base="${1:?relay base url}"
id="${2:-}"
want=(content-security-policy x-content-type-options referrer-policy)

check() {
  local url="$1"
  echo "== $url"
  local hdr
  hdr="$(curl -s -D - -o /dev/null "$url" | tr -d '\r' | tr 'A-Z' 'a-z')"
  echo "$hdr" | head -1
  for h in "${want[@]}"; do
    if echo "$hdr" | grep -q "^$h:"; then echo "  ok      $h"; else echo "  MISSING $h"; fi
  done
}

check "$base/"
check "$base/assets/app.js"
check "$base/api/nodes"
if [ -n "$id" ]; then
  check "$base/$id/api/profile"
  check "$base/$id/api/posts"
fi
