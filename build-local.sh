#!/usr/bin/env bash
# Build the local full app with the exact git describe string embedded, so the
# version shown in OpenBar's 关于 page matches the commit that built the binary.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT"

if [ -n "$(git status --porcelain)" ]; then
  echo "build-local.sh: worktree is dirty; commit changes before building" >&2
  exit 1
fi

DESCRIBE="$(git describe --tags --always)"
OUT="${1:-/tmp/openbar-$(git rev-parse --short HEAD)}"
case "$OUT" in
  /*) ;;
  *) OUT="$ROOT/$OUT" ;;
esac

go build -C work -trimpath -tags mygo_noinspector \
  -ldflags "-s -w -X main.buildVersionFull=$DESCRIBE" \
  -o "$OUT" .

echo "built:   $OUT"
echo "version: $DESCRIBE"
go version -m "$OUT" | grep -E 'vcs.revision|vcs.modified' || true
