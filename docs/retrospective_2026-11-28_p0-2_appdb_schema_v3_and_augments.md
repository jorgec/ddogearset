# P0-2 Retrospective: `app.db` Schema v3 & Multi-Same-Colour Augments

**Timestamp:** `2026-11-28T01:57:16+08:00`  
**Baseline:** `61f95ef` (`AppVersion = "0.6.1"`)  
**Scope:** SQLite application schema, migrations, and build/suggestion persistence (`internal/appdb`)

---

## 1. Context & Root Cause

Two persistence gaps affected saved builds and gearsets in `app.db`:

1. Newly introduced build configuration options (`maximize_colorless_first`, `gear_preference`) and owned checklist state (`build_checklist_owned`) required schema v3 migration support without modifying the baseline v1 `DDL` used to bring older `app.db` files forward sequentially.
2. `gearset_augment` keyed rows without `position`, causing primary-key collisions whenever a single item slot held more than one augment of the same colour.

---

## 2. Changes Made

- **`internal/appdb/appdb.go`:** Bumped `SchemaVersion` from `2` to `3` while keeping the baseline `DDL` unchanged so schema v1/v2 databases upgrade predictably step by step.
- **`internal/appdb/migrations.go`:** Added `schemaV3DDL` to introduce `maximize_colorless_first`, `gear_preference`, the `build_checklist_owned` table, and a `gearset_augment` primary key incorporating `position`.
- **`internal/appdb/import.go`, `build.go`, `suggestion.go`:** Updated build import/export, gearset persistence (`insertChecklistOwned`, `insertAugments`), and suggestion loading to round-trip `maximize_colorless_first`, `gear_preference`, owned checklist entries, and positioned same-colour augments.
- **`internal/appdb/build_test.go`, `suggestion_test.go`, `run_test.go`:** Added `openRawSchema1DB`, `TestMigrationBringsASchema2FileForward`, and `TestSaveLoadRoundTripsNewConfigFieldsAndMultiSameColorAugments`.

---

## 3. Verification

- Ran `go test -count=1 -race ./internal/...`: all four `internal/*` packages passed, verifying both schema upgrades (v1/v2 -> v3) and round-trip persistence with multiple same-colour augments per slot.

---

## 4. Lessons & Follow-Ups

- Never mutate historical baseline DDL blocks in `appdb.go`; keep structural additions strictly inside versioned migrations so existing user databases upgrade cleanly without data loss.
- Composite keys on slot attachments (augments, filigrees) should always include explicit `position` ordering to match multi-slot item sockets in DDO.
