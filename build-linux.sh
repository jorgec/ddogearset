#!/usr/bin/env bash
# build-linux.sh — Native, fully self-contained Linux build.
#
# "Self-contained" means the resulting binary needs NOTHING installed on the
# machine that runs it — no system HiGHS, no Python, no game data, and no
# network. Everything required (libhighs.so and catalog.db) is bundled under
# bundled/linux-<arch>/, embedded into the Go binary at compile time (see
# embed_linux_amd64.go), and unpacked at startup — libhighs.so into a
# version-stamped cache directory (app.go's extractSolver()), catalog.db into
# the user data directory (catalog_seed.go's ensureCatalogSeeded()).
#
# The ETL that produces catalog.db runs from step 1 below. It is DEV-ONLY: it
# reads DDOBuilderV2's XML here, on this machine, and nothing in the shipped
# app can invoke it (docs/0.5.0/00_ETL_START_HERE.md constraints 1 and 3).
#
# Every step below prints what it's doing before it does it, and what it
# found/produced after — nothing here should run silently.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"

if [ "$(uname -s)" != "Linux" ]; then
    echo "error: build-linux.sh must run on Linux (uname -s reported '$(uname -s)')." >&2
    exit 1
fi

PYTHON="${PYTHON:-python3}"
if ! command -v "$PYTHON" >/dev/null 2>&1; then
    echo "error: '${PYTHON}' not found. The ETL needs a Python 3 interpreter" \
         "(standard library only — it imports no third-party packages)." >&2
    exit 1
fi

# --update-data (or UPDATE_DATA=1) refreshes the data/ddobuilder submodule from
# upstream BEFORE the ETL runs. Off by default: the ETL always rebuilds
# catalog.db, but from whatever revision is checked out locally, so a plain
# build is reproducible against the pinned submodule. This flag is the
# one-command "pull the latest game data and build" path — the same fetch
# update-catalog.sh does, folded into the build.
UPDATE_DATA="${UPDATE_DATA:-0}"
for arg in "$@"; do
    case "$arg" in
        --update-data) UPDATE_DATA=1 ;;
        -h|--help)
            echo "usage: ./build-linux.sh [--update-data]"
            echo "  --update-data   fetch the latest data/ddobuilder before the ETL"
            echo "  RELEASE=0       env var: skip the ETL's --strict drift check"
            exit 0
            ;;
        *)
            echo "error: unknown argument '$arg' (try --help)." >&2
            exit 1
            ;;
    esac
done

# RELEASE=1 (the default) passes --strict to the ETL: an unexplained rename in
# DDOBuilderV2 fails the build instead of quietly minting a new identity that
# orphans saved gearsets. RELEASE=0 is for day-to-day dev builds mid-week, when
# a data bump should not block work — see START_HERE §6.2.
RELEASE="${RELEASE:-1}"

GOARCH="$(go env GOARCH)"
PLATFORM="linux-${GOARCH}"
BUNDLE_DIR="bundled/${PLATFORM}"
DIST_DIR="dist/${PLATFORM}"

echo "=== DDO Gearset Optimizer — native Linux build (${PLATFORM}) ==="
mkdir -p "$BUNDLE_DIR"

# ── 0. Refresh the game data (only with --update-data) ─────────────────────
# Deliberately before the ETL, and deliberately opt-in: `git checkout
# origin/main` moves the submodule off its pinned revision, which is a change
# to what this build ships, not a build detail. The pin stays until you commit
# the new submodule SHA.
if [ "$UPDATE_DATA" = "1" ]; then
    echo ""
    echo "-> Updating data/ddobuilder from upstream (--update-data)..."
    git submodule update --init --depth 1
    ( cd data/ddobuilder && git fetch origin main && git checkout origin/main )
    echo "   now at $( cd data/ddobuilder && git rev-parse --short HEAD )"
else
    echo ""
    echo "-> Using data/ddobuilder as checked out ($( cd data/ddobuilder 2>/dev/null && git rev-parse --short HEAD || echo 'submodule missing' ))."
    echo "   Pass --update-data to fetch the latest game data first."
fi

# ── 1. Build catalog.db from DDOBuilderV2 (the ETL) ────────────────────────
echo ""
if [ "$RELEASE" = "1" ]; then
    echo "-> Building catalog.db (strict — unresolved identity drift fails the build)..."
    STRICT_FLAG="--strict"
else
    echo "-> Building catalog.db (permissive — RELEASE=0)..."
    STRICT_FLAG=""
fi
# `|| status=$?`, not `if ! ...; then status=$?` — inside an `if !` body $? is
# the status of the negation (always 0), not of the command that failed, and
# the ETL's exit code is load-bearing here (2 == unresolved drift).
status=0
rm -f "${BUNDLE_DIR}/catalog.db"
"$PYTHON" -m etl --out "${BUNDLE_DIR}/catalog.db" $STRICT_FLAG --compress gzip --remove-uncompressed || status=$?
if [ "$status" -ne 0 ]; then
    if [ "$status" -eq 2 ]; then
        echo "" >&2
        echo "error: DDOBuilderV2 renamed something the ETL will not guess at." >&2
        echo "       Read the drift report it just wrote under etl/drift/, record the" >&2
        echo "       answers in etl/aliases.yaml, and re-run. To build anyway (dev only," \
             "new identities get minted): RELEASE=0 ./build-linux.sh" >&2
    fi
    exit "$status"
fi

# ── 2. Rebuild the embedded Python solver ───────────────────────────────────
# ── 2. Stage native libhighs.so ─────────────────────────────────────────────
echo ""
echo "-> Staging native libhighs.so..."
rm -rf "${BUNDLE_DIR}/_internal" "${BUNDLE_DIR}/solver" "${BUNDLE_DIR}/.symlinks.json" \
       "${BUNDLE_DIR}/glpsol" "${BUNDLE_DIR}"/libglpk*.so* "${BUNDLE_DIR}"/libgmp*.so*

HIGHS_SRC="${HIGHS_SO:-}"
if [ -z "$HIGHS_SRC" ]; then
    for cand in \
        "/usr/local/lib/libhighs.so" \
        "/usr/lib/x86_64-linux-gnu/libhighs.so" \
        "/usr/lib/libhighs.so" \
        "${BUNDLE_DIR}/libhighs.so"
    do
        if [ -f "$cand" ]; then
            HIGHS_SRC="$cand"
            break
        fi
    done
fi
if [ -z "$HIGHS_SRC" ] || [ ! -f "$HIGHS_SRC" ]; then
    echo "error: libhighs.so not found. Install HiGHS or pass HIGHS_SO=/path/to/libhighs.so." >&2
    exit 1
fi
if [ "$HIGHS_SRC" != "${BUNDLE_DIR}/libhighs.so" ]; then
    cp -L "$HIGHS_SRC" "${BUNDLE_DIR}/libhighs.so"
fi
chmod 755 "${BUNDLE_DIR}/libhighs.so"
echo "   staged ${BUNDLE_DIR}/libhighs.so"

# ── 4. Build the app ─────────────────────────────────────────────────────────
# go:embed reads the FILESYSTEM, not git — anything sitting in BUNDLE_DIR right
# now is compiled into the shipped binary, tracked or not. SQLite's WAL
# sidecars appear whenever something opens the bundled catalog read-write, and
# the solver drops a progress log wherever it runs. Both are gitignored, so
# without this they would ride into a release completely unnoticed.
echo ""
echo "-> Clearing runtime debris out of ${BUNDLE_DIR} before embedding..."
rm -f "${BUNDLE_DIR}"/*.db-wal "${BUNDLE_DIR}"/*.db-shm "${BUNDLE_DIR}"/*.log
echo "   done."

echo ""
echo "-> Running wails build for ${PLATFORM}..."
APP_VERSION="$("$PYTHON" -c "import json; d=json.load(open('wails.json')); print(d.get('info',{}).get('productVersion') or d.get('version','0.6.1'))")"
wails build -o DDOGearsetOptimizer -ldflags "-X main.AppVersion=${APP_VERSION}"
BUILT_PATH="build/bin/DDOGearsetOptimizer"
if [ ! -e "$BUILT_PATH" ]; then
    echo "error: expected output not found at '${BUILT_PATH}' — check build/bin/ manually." >&2
    ls -la build/bin/ 2>/dev/null || true
    exit 1
fi
echo "   wails build produced '${BUILT_PATH}'"

# ── 5. Copy into dist/<platform>/ — the "just copy and run" folder ─────────
echo ""
echo "-> Copying the finished build into ${DIST_DIR}/..."
rm -rf "$DIST_DIR"
mkdir -p "$DIST_DIR"
cp "$BUILT_PATH" "${DIST_DIR}/DDOGearsetOptimizer"
chmod +x "${DIST_DIR}/DDOGearsetOptimizer"
echo "   copied ${DIST_DIR}/DDOGearsetOptimizer"

echo ""
echo "Build complete (self-contained, ${PLATFORM})."
echo "Ready to hand off from: $(cd "$DIST_DIR" && pwd)"
echo "Bundle staged at: ${BUNDLE_DIR}/ — commit it so this build is reproducible without" \
     "redoing the glpsol staging step."
