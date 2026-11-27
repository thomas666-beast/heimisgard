#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
MODULE="github.com/thomas666-beast/heimisgard"
targets=(linux/amd64 linux/arm64 linux/arm darwin/amd64 darwin/arm64 windows/amd64 windows/arm64 freebsd/amd64)

if command -v sha256sum >/dev/null; then SUM="sha256sum"; else SUM="shasum -a 256"; fi

rm -rf dist
mkdir -p dist

for t in "${targets[@]}"; do
  os="${t%/*}"
  arch="${t#*/}"
  name="heimisgard-${VERSION}-${os}-${arch}"
  dir="dist/${name}"
  ext=""
  [ "$os" = "windows" ] && ext=".exe"
  mkdir -p "$dir"

  for cmd in relay node; do
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" GOARM=7 \
      go build -trimpath \
        -ldflags "-s -w -X ${MODULE}/internal/version.Version=${VERSION}" \
        -o "${dir}/heimisgard-${cmd}${ext}" "./cmd/${cmd}"
  done

  cp README.md "$dir/"
  cp -r deploy "$dir/"

  if [ "$os" = "windows" ]; then
    (cd dist && zip -qr "${name}.zip" "${name}")
  else
    tar -C dist -czf "dist/${name}.tar.gz" "${name}"
  fi
  rm -rf "$dir"
  echo "built ${name}"
done

(cd dist && $SUM * > SHA256SUMS)

if command -v minisign >/dev/null && [ -n "${MINISIGN_KEY:-}" ]; then
  minisign -S -s "$MINISIGN_KEY" -m dist/SHA256SUMS
  echo "signed dist/SHA256SUMS"
else
  echo "not signed (set MINISIGN_KEY and install minisign to sign)"
fi

echo "done: dist/"
