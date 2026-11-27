# P0-5 Retrospective: ETL WAL Bloat, `WITHOUT ROWID`, Seeding, & Release Packaging

**Timestamp:** `2026-11-28T01:57:16+08:00`  
**Baseline:** `61f95ef` (`AppVersion = "0.6.1"`)  
**Scope:** ETL loader/CLI, catalog database bundles, startup seeding, and release zip script (`etl/`, `catalog_seed.go`, `package_release.sh`)

---

## 1. Context & Root Cause

Multiple catalog storage and packaging issues existed on `0.6.1`:

1. `bundled/darwin-arm64/catalog.db` measured `62,164,992 B` (`59.29 MiB`) because `item`, `augment`, `filigree`, and `gear_set` used `WITHOUT ROWID` with wide payloads—spilling `8,025` of `8,594` items onto overflow pages and leaving `26.16 MiB` (`44.1%`) of unused overflow slack—while bundled/distributed SQLite reads needed explicit `DELETE` journal mode plus `immutable=1` to avoid WAL sidecar attempts on read-only paths.
2. `package_release.sh` produced a double-packaged macOS archive (`releases/v0.6.1/darwin-arm64.zip` at `55,799,886 B` / `53.2 MiB`), risked stripping macOS bundle fidelity with plain `zip`, and did not exclude nested `*.zip` files.
3. `catalog_seed.go` left an inspected `*sql.DB` handle unclosed during catalog seeding.

---

## 2. Changes Made

- **`etl/load.py`:** Removed `WITHOUT ROWID` from `item`, `augment`, `filigree`, and `gear_set`, enforced `PRAGMA journal_mode = DELETE`, and ran `VACUUM` after load.
- **`etl/cli.py` & `package_release.sh`:** Added `&immutable=1` to read-only SQLite URIs when inspecting bundled catalogs.
- **`package_release.sh`:** Switched `darwin-*` packaging to `ditto` and excluded nested `*.zip` artifacts (`-x '*.zip'`) to eliminate double-packaging.
- **`catalog_seed.go` & `catalog_seed_test.go`:** Closed the `*sql.DB` handle in `catalog_seed.go` and added `catalog_seed_test.go`.
- **`bundled/{darwin-arm64,windows-amd64}/catalog.db`:** Rebuilt via `python3 -m etl --out bundled/darwin-arm64/catalog.db --strict` (`catalog_version = 8`, `schema_version = 1`, `ddobuilder_version = "2.0.0.87"`, `ddobuilder_commit = dfd96c44a44167655e46c278db1b7d3ed76b281b`).

---

## 3. Verification

- Bundled `catalog.db` size dropped from `62,164,992 B` (`59.29 MiB`) to `39,243,776 B` (`37.43 MiB` / `37M`, `-36.9%`).
- Verified `PRAGMA journal_mode` reports `('delete',)` and read-only `?mode=ro` inspection succeeds cleanly.
- Verified `bash -n package_release.sh` and `go vet ./...` with zero errors.

---

## 4. Lessons & Follow-Ups

- Avoid `WITHOUT ROWID` on tables storing wide blobs or JSON/text columns in SQLite; overflowing inline B-tree pages severely amplifies file size.
- Ship immutable read-only catalog databases in `DELETE` journal mode (`VACUUM`ed), and test release packaging scripts so nested archives cannot sneak back into release zips.
