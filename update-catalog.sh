#!/usr/bin/env bash
# Update the DDOBuilderV2 dataset and rebuild catalog.db for all platforms.
#
# Usage:
#   ./update-catalog.sh           # pull latest + rebuild
#   ./update-catalog.sh --strict  # same, but fail on unresolved identity drift
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")" && pwd)"
cd "$REPO_ROOT"

STRICT=""
if [[ "${1:-}" == "--strict" ]]; then
    STRICT="--strict"
fi

# ── 1. Update the DDOBuilderV2 submodule ─────────────────────────────────────

echo "==> Updating data/ddobuilder submodule..."
git submodule update --init --depth 1

# Pull the latest commit from upstream (the submodule pin in .gitmodules
# points at Maetrim/DDOBuilderV2 main).
(cd data/ddobuilder && git fetch origin main && git checkout origin/main)

COMMIT="$(cd data/ddobuilder && git rev-parse --short HEAD)"
echo "    now at $COMMIT"

# ── 2. Rebuild catalog.db ────────────────────────────────────────────────────

# Every platform that has a bundled/ directory gets the same compressed catalog
# and sidecar metadata.
TARGET_DIRS=()
for dir in bundled/*/; do
    if [[ -d "$dir" ]]; then
        TARGET_DIRS+=("${dir%/}")
    fi
done

if [[ ${#TARGET_DIRS[@]} -eq 0 ]]; then
    echo "error: no bundled/ platform directories found" >&2
    exit 1
fi

# Build once into the first target, then copy to the rest (the catalog is
# platform-independent — it's pure SQLite).
PRIMARY_DIR="${TARGET_DIRS[0]}"
PRIMARY_OUT="${PRIMARY_DIR}/catalog.db"
rm -f "$PRIMARY_OUT"
echo "==> Building compressed catalog (${STRICT:-permissive})..."
python3 -m etl --out "$PRIMARY_OUT" $STRICT --compress gzip --remove-uncompressed

for dir in "${TARGET_DIRS[@]:1}"; do
    rm -f "${dir}/catalog.db"
    cp "${PRIMARY_DIR}/catalog.db.gz" "${dir}/catalog.db.gz"
    cp "${PRIMARY_DIR}/catalog.meta.json" "${dir}/catalog.meta.json"
    echo "    copied catalog.db.gz + catalog.meta.json to ${dir}/"
done

echo ""
echo "Done. Catalogs updated to DDOBuilderV2 $COMMIT."
echo ""
echo "If the ETL reported identity drift, resolve it in etl/aliases.yaml"
echo "and re-run with --strict before committing."
