#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

targets=(linux/amd64 linux/arm64 linux/arm darwin/amd64 darwin/arm64 windows/amd64 windows/arm64 freebsd/amd64)
for t in "${targets[@]}"; do
  echo "building ${t}"
  CGO_ENABLED=0 GOOS="${t%/*}" GOARCH="${t#*/}" GOARM=7 go build ./...
done
echo "all targets compile"
