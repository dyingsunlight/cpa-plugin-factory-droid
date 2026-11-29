#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")" && pwd)"
OUT_DIR="${1:-${ROOT_DIR}/dist}"
VERSION="${VERSION:-0.4.2}"
mkdir -p "${OUT_DIR}"

case "$(uname -s)" in
  Darwin) EXT="dylib" ;;
  Linux)  EXT="so" ;;
  MINGW*|MSYS*|CYGWIN*) EXT="dll" ;;
  *) echo "Unsupported OS: $(uname -s)" >&2; exit 1 ;;
esac

cd "${ROOT_DIR}"
out="${OUT_DIR}/factory-droid.${EXT}"
echo "Building ${out} (v${VERSION})..."
CGO_ENABLED=1 go build -trimpath -buildvcs=false -buildmode=c-shared \
  -ldflags="-s -w -X main.pluginVersion=${VERSION}" \
  -o "${out}" .
rm -f "${OUT_DIR}/factory-droid.h"

echo "Done! Built plugin:"
ls -lh "${out}"
