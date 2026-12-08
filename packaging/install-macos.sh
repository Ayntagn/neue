#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

ARCH="$(uname -m)"
case "$ARCH" in
  arm64) PLATFORM="darwin/arm64"; DIST_SUB="darwin-arm64" ;;
  x86_64) PLATFORM="darwin/amd64"; DIST_SUB="darwin-amd64" ;;
  *) echo "Unsupported macOS arch: $ARCH" >&2; exit 1 ;;
esac

echo "Building object-N-A.app for ${PLATFORM}..."
go tool mygo build -platform "${PLATFORM}" -skip-dmg -o dist

SRC_APP="${ROOT_DIR}/dist/${DIST_SUB}/object-N-A.app"
DEST_DIR="${HOME}/Applications"
DEST_APP="${DEST_DIR}/object-N-A.app"

mkdir -p "${DEST_DIR}"
rm -rf "${DEST_APP}"
ditto "${SRC_APP}" "${DEST_APP}"
codesign --verify --deep --strict "${DEST_APP}"

echo "Installed ${DEST_APP}"
