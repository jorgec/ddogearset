#!/usr/bin/env bash
# build-mac.sh — Native, fully self-contained macOS build.
#
# "Self-contained" means the resulting .app needs NOTHING installed on the
# machine that runs it — no system HiGHS, no Python, no game data, and no
# network. Everything required (libhighs.dylib and catalog.db) is bundled under
# bundled/darwin-<arch>/, embedded into the Go binary at compile time (see
# embed_darwin_arm64.go / embed_darwin_amd64.go), and unpacked at startup —
# libhighs.dylib into a version-stamped cache directory (app.go's
# extractSolver()), catalog.db into the user data directory
# (catalog_seed.go's ensureCatalogSeeded()).
#
# The ETL that produces catalog.db runs from step 1 below. It is DEV-ONLY: it
# reads DDOBuilderV2's XML here, on this machine, and nothing in the shipped
# app can invoke it (docs/0.5.0/00_ETL_START_HERE.md constraints 1 and 3).
#
# Every step below prints what it's doing before it does it, and what it
# found/produced after — nothing here should run silently.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"

if [ "$(uname -s)" != "Darwin" ]; then
    echo "error: build-mac.sh must run on macOS (uname -s reported '$(uname -s)')." >&2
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
            echo "usage: ./build-mac.sh [--update-data]"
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
PLATFORM="darwin-${GOARCH}"
BUNDLE_DIR="bundled/${PLATFORM}"
DIST_DIR="dist/${PLATFORM}"

echo "=== DDO Gearset Optimizer — native macOS build (${PLATFORM}) ==="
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
             "new identities get minted): RELEASE=0 ./build-mac.sh" >&2
    fi
    exit "$status"
fi

# ── 2. Stage native libhighs.dylib ──────────────────────────────────────────
echo ""
echo "-> Staging native libhighs.dylib..."
rm -rf "${BUNDLE_DIR}/_internal" "${BUNDLE_DIR}/solver" "${BUNDLE_DIR}/.symlinks.json" \
       "${BUNDLE_DIR}/glpsol" "${BUNDLE_DIR}"/libglpk*.dylib "${BUNDLE_DIR}"/libgmp*.dylib

OTOOL="/usr/bin/otool"
INSTALL_NAME_TOOL="/usr/bin/install_name_tool"
CODESIGN="/usr/bin/codesign"
for tool in "$OTOOL" "$INSTALL_NAME_TOOL" "$CODESIGN"; do
    if [ ! -x "$tool" ]; then
        echo "error: ${tool} not found — install Xcode Command Line Tools:" >&2
        echo "  xcode-select --install" >&2
        exit 1
    fi
done

HIGHS_SRC="${HIGHS_DYLIB:-}"
if [ -z "$HIGHS_SRC" ]; then
    for cand in \
        "/opt/homebrew/opt/highs/lib/libhighs.dylib" \
        "/usr/local/opt/highs/lib/libhighs.dylib" \
        "${BUNDLE_DIR}/libhighs.dylib"
    do
        if [ -f "$cand" ]; then
            HIGHS_SRC="$cand"
            break
        fi
    done
fi
if [ -z "$HIGHS_SRC" ] || [ ! -f "$HIGHS_SRC" ]; then
    echo "error: libhighs.dylib not found. Install HiGHS (brew install highs) or set HIGHS_DYLIB." >&2
    exit 1
fi
if [ "$HIGHS_SRC" != "${BUNDLE_DIR}/libhighs.dylib" ]; then
    cp -L "$HIGHS_SRC" "${BUNDLE_DIR}/libhighs.dylib"
fi
chmod 755 "${BUNDLE_DIR}/libhighs.dylib"
"$INSTALL_NAME_TOOL" -id "@rpath/libhighs.dylib" "${BUNDLE_DIR}/libhighs.dylib"
"$CODESIGN" --force --sign - "${BUNDLE_DIR}/libhighs.dylib" >/dev/null 2>&1
echo "   staged ${BUNDLE_DIR}/libhighs.dylib"

# ── 4. Build the app ─────────────────────────────────────────────────────────
# go:embed reads the FILESYSTEM, not git — anything sitting in BUNDLE_DIR right
# now is compiled into the shipped binary, tracked or not. SQLite's WAL
# sidecars appear whenever something opens the bundled catalog read-write, and
# the solver drops a progress log wherever it runs. Both are gitignored, so
# without this they would ride into a release completely unnoticed.
echo ""
echo "-> Clearing runtime debris out of ${BUNDLE_DIR} before embedding..."
rm -f "${BUNDLE_DIR}"/*.db-wal "${BUNDLE_DIR}"/*.db-shm "${BUNDLE_DIR}"/*.log
find "${BUNDLE_DIR}" -name '.DS_Store' -delete
echo "   done."

echo ""
echo "-> Running wails build for ${PLATFORM}..."
APP_VERSION="$("$PYTHON" -c "import json; d=json.load(open('wails.json')); print(d.get('info',{}).get('productVersion') or d.get('version','0.6.1'))")"
wails build -o DDOGearsetOptimizer -ldflags "-X main.AppVersion=${APP_VERSION}"
BUILT_PATH="build/bin/DDO Gearset Optimizer.app"
if [ ! -e "$BUILT_PATH" ]; then
    echo "error: expected output not found at '${BUILT_PATH}' — check build/bin/ manually." >&2
    ls -la build/bin/ 2>/dev/null || true
    exit 1
fi
echo "   wails build produced '${BUILT_PATH}'"

# ── 5. Sign the app ──────────────────────────────────────────────────────────
# Wails does not sign the .app itself. An entirely unsigned app, especially
# once quarantined (downloaded, extracted from a zip, etc.), is exactly what
# produces "You can't open ... it may be damaged or incomplete" — not just
# the milder, bypassable "unidentified developer" prompt. There is no paid
# Apple Developer ID here, so this is an AD-HOC signature (`--sign -`): it
# satisfies Gatekeeper's "is this signed and internally consistent" check,
# but does NOT satisfy notarization — a fresh download/AirDrop from another
# machine will still show the unidentified-developer prompt, which the user
# can bypass (right-click -> Open, or System Settings -> Privacy & Security).
# That prompt is expected and fine; "damaged or incomplete" is not.
echo ""
echo "-> Ad-hoc code-signing '${BUILT_PATH}'..."
"$CODESIGN" --force --deep --sign - "$BUILT_PATH"
if "$CODESIGN" --verify --deep --strict "$BUILT_PATH" 2>&1; then
    echo "   signature verified."
else
    echo "warning: codesign --verify reported an issue — see output above." >&2
fi

# ── 6. Copy into dist/<platform>/ — the "just copy and run" folder ─────────
echo ""
echo "-> Copying the finished build into ${DIST_DIR}/..."
rm -rf "$DIST_DIR"
mkdir -p "$DIST_DIR"
cp -R "$BUILT_PATH" "${DIST_DIR}/DDO Gearset Optimizer.app"
echo "   copied ${DIST_DIR}/DDO Gearset Optimizer.app"

# ── 7. Zip it for handoff ──────────────────────────────────────────────────
# `ditto`, not `zip`: it preserves symlinks, resource forks and the ad-hoc
# code signature applied in step 5. Plain `zip -r` flattens the symlinks
# inside .app frameworks, and the extracted copy can then be reported as
# damaged by Gatekeeper — the exact failure step 5's signing exists to avoid.
#
# Step 6 wipes DIST_DIR wholesale, so any previous zip is already gone; the
# explicit rm keeps the overwrite guaranteed if these steps are ever reordered.
ZIP_PATH="${DIST_DIR}/DDO Gearset Optimizer.zip"
echo ""
echo "-> Zipping for handoff..."
rm -f "$ZIP_PATH"
ditto -c -k --sequesterRsrc --keepParent \
    "${DIST_DIR}/DDO Gearset Optimizer.app" "$ZIP_PATH"
echo "   wrote ${ZIP_PATH} ($(du -h "$ZIP_PATH" | cut -f1))"

echo ""
echo "Build complete (self-contained, ${PLATFORM})."
echo "Ready to hand off from: $(cd "$DIST_DIR" && pwd)"
echo "Bundle staged at: ${BUNDLE_DIR}/ — commit it so this build is reproducible without" \
     "redoing the glpsol staging step."
