# P0-3 Retrospective: `LoadBuild` UUID Resolution & Orphan Reporting

**Timestamp:** `2026-11-28T01:57:16+08:00`  
**Baseline:** `61f95ef` (`AppVersion = "0.6.1"`)  
**Scope:** Application catalog lookup, build/suggestion loading, and orphan handling (`app.go`, `app_db.go`, `internal/appdb`)

---

## 1. Context & Root Cause

Across DDOBuilderV2 catalog updates, entity UUIDs remain anchored via the identity registry even when item, augment, or filigree display names change or entries are retired. However, `LoadBuild` and `GetSuggestion` were not resolving saved UUIDs back through the active `catalog.db` before returning gearsets to the frontend, nor consistently reporting missing catalog entries as orphans.

---

## 2. Changes Made

- **`internal/appdb/import.go`:** Added the `CatalogNames` interface and `SQLCatalog` lookup maps (`itemsByUUID`, `augmentsByUUID`, `filigreesByUUID`) to resolve current names from the active catalog database by UUID.
- **`internal/appdb/build.go` & `suggestion.go`:** Added `LoadBuildWithCatalog` and `LoadGearsetWithCatalog`, using `loadGearsetOrigin` and `mergeOrphans` to rehydrate current catalog names when a UUID exists and flag removed entities as orphans when absent.
- **`app.go` & `app_db.go`:** Updated `App.nameResolver()` to return `*appdb.SQLCatalog` and wired `App.LoadBuild` and `App.GetSuggestion` to load builds and suggestions through the catalog-aware loaders.
- **`internal/appdb/build_test.go`:** Added `TestLoadBuildResolvesRenamedEntitiesByUUID` and `TestLoadBuildReportsRemovedEntitiesAsOrphans`.

---

## 3. Verification

- Ran `go test -count=1 -race ./internal/...`: passed across all four `internal/*` packages, verifying both UUID-based name updates and orphan reporting.
- Ran `go test -count=1 -skip TestSolverRunsOutsideTheWorkingDirectory .`: root package tests passed (`TestSolverRunsOutsideTheWorkingDirectory` requires write access to `~/Library/Application Support`, outside the terminal sandbox).

---

## 4. Lessons & Follow-Ups

- Saved builds should treat UUIDs as the canonical reference and names as display caches refreshed against the active `catalog.db` on load.
- Paired with ETL identity-registry tracking (`etl/identity_registry.json`), catalog-aware build loading prevents silent gearset breakage across DDOBuilderV2 data updates.
