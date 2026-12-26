#!/usr/bin/env bash
# Builds the archives of a release, and their checksums, in cli/dist.
# Usage: cli/scripts/build-release.sh <version>
set -euo pipefail

VERSION="${1:?usage: build-release.sh <version>}"
cd "$(dirname "${BASH_SOURCE[0]}")/.."
COMMIT="$(git rev-parse --short=12 HEAD)"
PKG="github.com/cactus-platform/saguaro/cli/internal/command"
rm -rf dist && mkdir -p dist

for TARGET in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64; do
  OS="${TARGET%/*}" ARCH="${TARGET#*/}"
  NAME="cactus_${VERSION}_${OS}_${ARCH}" BIN=cactus
  [ "$OS" = windows ] && BIN=cactus.exe
  mkdir "dist/$NAME"
  CGO_ENABLED=0 GOOS="$OS" GOARCH="$ARCH" go build -trimpath \
    -ldflags "-s -w -X $PKG.Version=$VERSION -X $PKG.Commit=$COMMIT" -o "dist/$NAME/$BIN" ./cmd/cactus
  cp ../LICENSE "dist/$NAME/"
  if [ "$OS" = windows ]; then
    (cd "dist/$NAME" && zip -q "../$NAME.zip" "$BIN" LICENSE)
  else
    tar -czf "dist/$NAME.tar.gz" -C "dist/$NAME" "$BIN" LICENSE
  fi
  rm -r "dist/$NAME"
done
cd dist
if command -v sha256sum >/dev/null; then sha256sum cactus_*; else shasum -a 256 cactus_*; fi >checksums.txt
