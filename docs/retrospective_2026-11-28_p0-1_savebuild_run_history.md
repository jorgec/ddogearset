# P0-1 Retrospective: Preserve Run History Across `SaveBuild`

**Timestamp:** `2026-11-28T01:57:16+08:00`  
**Baseline:** `61f95ef` (`AppVersion = "0.6.1"`)  
**Scope:** Go persistence layer (`internal/appdb`)

---

## 1. Context & Root Cause

Re-saving an existing build in `app.db` routed through `saveBuildAs()` in `internal/appdb/build.go`, which issued `DELETE FROM build WHERE uuid = ?` before re-inserting the build record and its children. Because `app.db` enables foreign-key cascading deletes, deleting the parent `build` row wiped historical `run` records associated with that build UUID instead of updating the build in place.

---

## 2. Changes Made

- **`internal/appdb/build.go` (`saveBuildAs`):** Replaced `DELETE FROM build WHERE uuid = ?` with targeted child-table cleanup across the eight build configuration, gearset, checklist, and orphan tables (`build_priority`, `build_excluded_pack`, `build_caster_option`, `build_checklist_owned`, `gearset_slot`, `gearset_augment`, `gearset_filigree`, `orphan_reference`), leaving historical run records untouched.
- **`internal/appdb/import.go` (`writeBuild`):** Switched build insertion to `INSERT INTO build ... ON CONFLICT(uuid) DO UPDATE SET ...` so existing build metadata updates atomically without dropping the parent row.
- **`internal/appdb/build_test.go`:** Added `TestSaveBuildPreservesRunHistory` to assert that saving an updated build preserves prior run history rows linked to the build UUID.

---

## 3. Verification

- Ran `go test -count=1 -race ./internal/...`: all four `internal/*` packages passed, including `TestSaveBuildPreservesRunHistory`.

---

## 4. Lessons & Follow-Ups

- Any future build-owned table added to `app.db` with `ON DELETE CASCADE` must be added to the explicit child-table reset list in `saveBuildAs()` if its rows are rewritten on save, while append-only history tables (`run`) must stay decoupled from destructive save paths.
- Keep cascade-preservation regression tests aligned whenever schema migrations add build-scoped child tables.
