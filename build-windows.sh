#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$ROOT_DIR"

WIN_BUNDLE="bundled/windows-amd64"
OUT_EXE="build/bin/goGearset.exe"

if [[ -n "${HIGHS_DLL:-}" ]]; then
  if [[ ! -f "$HIGHS_DLL" ]]; then
    echo "error: HIGHS_DLL='$HIGHS_DLL' not found" >&2
    exit 1
  fi
  mkdir -p "$WIN_BUNDLE"
  cp "$HIGHS_DLL" "$WIN_BUNDLE/highs.dll"
fi

if [[ ! -f "$WIN_BUNDLE/catalog.db.gz" ]]; then
  echo "error: $WIN_BUNDLE/catalog.db.gz not found" >&2
  exit 1
fi

if [[ ! -f "$WIN_BUNDLE/highs.dll" ]]; then
  echo "warning: $WIN_BUNDLE/highs.dll is missing." >&2
  echo "         The .exe will compile, but native HiGHS solving on Windows requires highs.dll in $WIN_BUNDLE/." >&2
  echo "         Download a Windows x64 libhighs/highs.dll (v1.16.0+) or pass HIGHS_DLL=/path/to/highs.dll." >&2
fi

echo "==> Building frontend..."
(cd frontend && npm run build)

echo "==> Cross-compiling Windows amd64 binary (CGO_ENABLED=0)..."
mkdir -p "$(dirname "$OUT_EXE")"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build \
  -tags desktop,production \
  -ldflags "-w -s -H windowsgui" \
  -o "$OUT_EXE" \
  .

ls -lh "$OUT_EXE"
echo "==> Done: $OUT_EXE"
