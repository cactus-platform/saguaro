#!/usr/bin/env bash
# Prepares the files of a release.
# Usage: release/prepare.sh sdk <version>   writes the version into the source
#        release/prepare.sh cli <version>   builds the archives, and their checksums, in cli/dist
set -euo pipefail

usage() { echo "usage: prepare.sh sdk|cli <version>" >&2; exit 2; }
[ $# = 2 ] || usage
PART="$1" VERSION="$2"
cd "$(dirname "${BASH_SOURCE[0]}")/.."

case "$PART" in
sdk)
  # Go wants another module path from 2.0.0 on: such a tag could not be used.
  case "$VERSION" in 0.* | 1.*) ;; *) echo "sdk $VERSION needs the module path sdk/go/v${VERSION%%.*}" >&2; exit 1 ;; esac
  FILE=sdk/go/version.go
  sed "s/^const Version = .*/const Version = \"$VERSION\"/" "$FILE" >"$FILE.new"
  mv "$FILE.new" "$FILE"
  grep -q "\"$VERSION\"" "$FILE"
  exit
  ;;
cli) cd cli ;;
*) usage ;;
esac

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
