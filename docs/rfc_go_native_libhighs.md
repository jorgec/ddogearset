# RFC: Migrating from Bundled PyInstaller Solver to Go-Native `libhighs`

**Status:** Proposed Architecture Spike
**Date:** 2026-11-29
**Scope:** Desktop packaging, IPC latency, macOS notarization, and Go vs. Python runtime boundaries

---

## 1. Executive Summary

`goGearset` currently pairs a Go + Wails desktop shell with a PyInstaller-frozen Python subprocess (`bundled/*/solver`) running PuLP + `highspy` (HiGHS) and reading `catalog.db`. While the HiGHS backend migration dramatically improved MILP solve quality and speed over GLPK, shipping an entire Python + NumPy + PuLP distribution inside the Go binary via `go:embed` creates disproportionate bundle bloat, cold-start IPC latency on lightweight operations, and severe macOS notarization friction.

This RFC documents concrete measurements taken against the current `bundled/darwin-arm64/` and Go build pipelines and proposes a staged **3-phase migration** toward native Go evaluation and direct `libhighs` integration.

---

## 2. Measured Baseline & Architecture Audit

Measurements collected on the active `darwin/arm64` build tree and codebase:

| Dimension | Measured Value | Notes |
| --- | --- | --- |
| **Bundle Size (`bundled/darwin-arm64/`)** | **47.20 MiB total** | Excludes `catalog.db.gz`; dominated by Python runtime & libraries |
| **Solver + Python Runtime Size** | **37.88 MiB** | PyInstaller binary + `_internal/` stdlib, `pulp`, `numpy`, site-packages |
| **Core HiGHS Binary Component** | **5.29 MiB** | Raw HiGHS native library is ~11% of the bundled runtime payload |
| **PyInstaller Process Startup (Warm)** | **202.6 ms** | Median process spawn + Python VM init before any query executes |
| **PyInstaller Process Startup (Cold)** | **583.0 ms** | First-launch dyld / cache / filesystem traversal overhead |
| **Pure-Arithmetic `recalculate` Core** | **< 3 ms** | Actual rule evaluation time once catalog rows are loaded |
| **`recalculate` End-to-End (Subprocess)** | **285–665 ms** | UI perceives ~100–200x overhead solely from spawning the Python binary |
| **Embedded macOS Mach-O Count** | **126 files** | Extracted at runtime to `~/Library/Caches` by `extractSolver()` |
| **Python Codebase Footprint** | **7,116 LOC solver / 2,464 LOC ETL** | Solver + rules (`python/`) vs. DDOBuilder XML ETL (`etl/`) |
| **Windows Cross-Build Config** | **`CGO_ENABLED=0` (standard Wails)** | Pure Go + `modernc.org/sqlite` compiles cleanly without CGo toolchains |

### Key Bottlenecks Identified

1. **Latency Mismatch on Synchronous/Interactive Operations:**
   `RecalculateGearset`, `GetSlotAlternatives`, and `SearchItems` execute pure arithmetic or SQLite reads in **< 3 ms** internally, yet pay **285–665 ms** per call because each invocation spawns a fresh OS subprocess, deserializes JSON payload files, opens SQLite, and shuts down.
2. **macOS Hardened Runtime & Notarization Hazard:**
   Embedding **126 Mach-O shared objects** inside `go:embed` and extracting them into `~/Library/Caches` violates Apple Hardened Runtime expectations unless every `.so`/`.dylib` is individually signed with the Developer ID certificate inside the `.app/Contents/` bundle (not extracted lazily to `Caches/`).
3. **Maintenance Split Across Languages:**
   Any rule update (bonus stacking semantics, `<SuppressSetBonus/>`, inline `<ItemAugment>` crafting, or baseline headroom) requires maintaining parity across **Go (`internal/catalog`, `internal/appdb`)**, **Python (`python/rules/`, `python/catalog_source.py`, `python/optimizer.py`)**, and **TypeScript (`frontend/src/lib/`)**.

---

## 3. Architecture Options Evaluated

| Option | Bundle Impact | `recalculate` Latency | Notarization / Signing | Windows Build (`CGO_ENABLED=0`) | Porting Effort |
| --- | --- | --- | --- | --- | --- |
| **A. Status Quo (PyInstaller Subprocess)** | 47.20 MiB | 285–665 ms | Blocked / High Friction (126 cached Mach-O files) | Works (Python frozen `.exe` sidecar) | None |
| **B. Hybrid Split (Go `rules` + Python MILP Sidecar)** | ~47 MiB (short-term) | **< 5 ms** (in-process) | Unchanged until Phase 3 | Works seamlessly (`CGO_ENABLED=0`) | Low (~1,200 LOC rules) |
| **C. Go Native + `libhighs` C API (`purego` or CGo)** | **~6–8 MiB** (-39 MiB) | **< 5 ms** | **Clean** (1 signed dylib inside `.app/Contents/Frameworks`) | Requires MinGW/MSVC or runtime `highs.dll` loading via `syscall.NewLazyDLL` | Medium-High (~7,116 LOC MILP builder) |

### Critical Technical Constraint: Windows `CGO_ENABLED=0`

Using standard `#cgo` (`CGO_ENABLED=1`) breaks pure-Go cross-compilation and forces MinGW cross-compiler synchronization on Windows and CI containers.
By contrast, **dynamic runtime loading** of prebuilt official HiGHS C libraries:
- **macOS (`arm64`):** `libhighs.dylib` loaded via `ebitengine/purego` (zero CGo required, works inside `Contents/Frameworks/`).
- **Windows (`amd64`):** `highs.dll` loaded via stdlib `syscall.NewLazyDLL` / `x/sys/windows` (works with **`CGO_ENABLED=0`**!).
- **Linux (`amd64`):** `libhighs.so` loaded via `ebitengine/purego`.

This keeps Go compilation fast and hermetic (`CGO_ENABLED=0` everywhere) while calling HiGHS directly via C ABI (`Highs_create`, `Highs_passMip`, `Highs_run`, `Highs_getSolution`, `Highs_destroy`).

---

## 4. Recommended 3-Phase Migration Roadmap

### Phase 1 — Native Go Evaluation Engine (`internal/rules`) [Low Risk, High UX Impact]
- Port `python/rules/{naming,stacking,evaluate}.py` (~1,100 LOC) to a pure-Go package `internal/rules`.
- Route `RecalculateGearset`, `SearchItems`, and greedy `GetSlotAlternatives` directly through in-memory `catalog.db` snapshots in Go instead of spawning `solver`.
- **Gate:** Differential test suite comparing Go `internal/rules` output field-by-field against all **12 oracle fixtures** (`python/tests/fixtures/oracle/*.oracle.json`) plus Phase P3-1 fixtures (`baseline_bonuses`, `<SuppressSetBonus/>`, inline craftables).
- **Outcome:** Eliminates the **285–665 ms** UI lag on every item/augment edit in `GearsetEditor` and `SlotAlternatives` without touching the MILP model yet.

### Phase 2 — Go MILP Builder & Dynamic `libhighs` Binding (`internal/milp` + `internal/highs`)
- Implement a sparse CSC matrix builder in Go mirroring `python/optimizer.py` (variables, slot exclusivity, non-stacking bucketed `d_vars`, 3-class set/suppress augments, inline craftable choices, Stage-0 floor slacks, lexicographic tier locking, and Consolidation + Reconciliation passes).
- Bind only the HiGHS C API subset (~15 C functions) via `purego` (macOS/Linux) and `LazyDLL` (Windows) so **`CGO_ENABLED=0`** continues to compile all targets.
- **Gate:** Run `internal/milp` in shadow/differential mode alongside Python `optimizer.py` in CI against all oracle, P2, and P3-1 test scenarios; require objective value & tier score parity within `1e-5`.

### Phase 3 — PyInstaller Deprecation & Clean App Signing
- Switch `RunOptimization` and `OptimizeSwapSet` to `internal/milp` + `libhighs`.
- Remove the `bundled/*/solver` PyInstaller directory (**37.88 MiB saved**, removing **126** runtime-extracted Mach-O libraries) and place only the single signed `libhighs` shared library per platform into app bundle frameworks.
- Retain `python/` + `etl/` strictly as developer/CI tooling for `catalog.db.gz` generation and regression verification.

---

## 5. Risks & Mitigations

| Risk | Mitigation |
| --- | --- |
| Silent numerical divergence between PuLP CSC layout and Go CSC builder | Keep Python oracle differential suite running in CI comparing solved tier vectors and reconciled stats against recorded snapshots |
| Dual-maintenance drift during Phase 1/2 transition | Enforce single-source-of-truth parity tests on every PR (`go test` driving golden JSON test vectors generated from `python/tests/`) |
| HiGHS C API ABI changes across minor releases | Pin exact HiGHS release version (`1.16.x`) in `catalog_seed` / CI checksums and wrap FFI calls in an automated smoke test (`Highs_version`) |
