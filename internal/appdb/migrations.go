package appdb

import (
	"database/sql"
	"fmt"
)

// migrations are applied in order to bring an app.db up to SchemaVersion.
//
// Forward-only and additive. app.db is the file the user cannot regenerate, so
// a migration that drops or rewrites data needs a far better reason than tidiness
// — and none of these do either.
//
// The index of a migration is the version it produces: migrations[0] takes a
// schema-1 file to schema 2.
var migrations = []struct {
	to  int
	sql string
}{
	{to: 2, sql: runHistoryDDL},
	{to: 3, sql: schemaV3DDL},
	{to: 4, sql: schemaV4DDL},
	{to: 5, sql: schemaV5DDL},
	{to: 6, sql: schemaV6DDL},
	{to: 7, sql: schemaV7DDL},
	{to: 8, sql: schemaV8DDL},
}

// runHistoryDDL adds run history — 0.5.1 Phase 6, schema doc §5.2.
//
// Two deliberate departures from the schema document, both found by checking it
// against real data rather than by reading it:
//
//  1. `run_active_set` is keyed on (run_uuid, set_uuid, **piece_count**), not
//     (run_uuid, set_uuid). A set genuinely activates SEVERAL tiers at once —
//     measured on a real gearset, "Zarigan's Arcane Enlightenment" is active at
//     2, 3 AND 4 pieces simultaneously — so the documented key would have
//     accepted the first tier and rejected the other two. The dedup the
//     document was reaching for (a set with three separate 2-piece rows in the
//     catalog is ONE active tier) is exactly what including piece_count gives.
//
//  2. `run_effect` is keyed on (run_uuid, position) and stores the source NAME
//     alongside an optional uuid. The documented key included `source_uuid`,
//     which in a WITHOUT ROWID table is implicitly NOT NULL — so an effect whose
//     source does not resolve to a catalog row could not be stored at all, and
//     those are precisely the ones worth keeping a record of.
const runHistoryDDL = `
CREATE TABLE run (
    uuid           TEXT PRIMARY KEY,
    build_uuid     TEXT NOT NULL REFERENCES build(uuid) ON DELETE CASCADE,
    mode           TEXT NOT NULL CHECK (mode IN ('optimize','recalculate','alternatives')),
    ran_at         TEXT NOT NULL,
    app_version    TEXT NOT NULL,
    -- Which catalog produced these numbers. The reason a stale result is
    -- explainable after a catalog update instead of merely puzzling.
    catalog_commit TEXT,
    seconds        REAL,
    succeeded      INTEGER NOT NULL,
    error_message  TEXT
) WITHOUT ROWID;
CREATE INDEX run_build_idx ON run(build_uuid, ran_at DESC);

CREATE TABLE run_stat (
    run_uuid     TEXT NOT NULL REFERENCES run(uuid) ON DELETE CASCADE,
    display_name TEXT NOT NULL,
    value        REAL NOT NULL,
    -- 1 for a stat the user asked for (realizedStats), 0 for one the gear
    -- happens to grant (otherStats). Conflating them is what made a priority
    -- that matched nothing indistinguishable from one the gear did not provide.
    is_priority  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (run_uuid, display_name)
) WITHOUT ROWID;

CREATE TABLE run_effect (
    run_uuid    TEXT    NOT NULL REFERENCES run(uuid) ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    stat_name   TEXT    NOT NULL,
    bonus_type  TEXT    NOT NULL,
    value       REAL    NOT NULL,
    source_name TEXT    NOT NULL,
    source_kind TEXT,
    PRIMARY KEY (run_uuid, position)
) WITHOUT ROWID;

CREATE TABLE run_active_set (
    run_uuid    TEXT    NOT NULL REFERENCES run(uuid) ON DELETE CASCADE,
    set_name    TEXT    NOT NULL,
    piece_count INTEGER NOT NULL,
    PRIMARY KEY (run_uuid, set_name, piece_count)
) WITHOUT ROWID;

CREATE TABLE run_warning (
    run_uuid TEXT    NOT NULL REFERENCES run(uuid) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    kind     TEXT,
    slot     TEXT,
    message  TEXT    NOT NULL,
    PRIMARY KEY (run_uuid, position)
) WITHOUT ROWID;
`

// schemaV3DDL persists ChecklistOwned, MaximizeColorlessFirst, GearPreference,
// and allows multiple augments of the same colour per slot via `position`.
const schemaV3DDL = `
ALTER TABLE build ADD COLUMN maximize_colorless_first INTEGER NOT NULL DEFAULT 0;
ALTER TABLE build ADD COLUMN gear_preference TEXT NOT NULL DEFAULT 'balanced';

CREATE TABLE build_checklist_owned (
    build_uuid TEXT    NOT NULL REFERENCES build(uuid) ON DELETE CASCADE,
    item_name  TEXT    NOT NULL,
    owned      INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (build_uuid, item_name)
) WITHOUT ROWID;

CREATE TABLE gearset_augment_v3 (
    build_uuid   TEXT    NOT NULL REFERENCES build(uuid) ON DELETE CASCADE,
    origin       TEXT    NOT NULL CHECK (origin IN ('equipped','suggested')),
    slot         TEXT    NOT NULL,
    colour       TEXT    NOT NULL,
    position     INTEGER NOT NULL DEFAULT 0,
    augment_uuid TEXT    NOT NULL,
    augment_name TEXT    NOT NULL,
    PRIMARY KEY (build_uuid, origin, slot, colour, position)
) WITHOUT ROWID;

INSERT INTO gearset_augment_v3 (build_uuid, origin, slot, colour, position, augment_uuid, augment_name)
SELECT build_uuid, origin, slot, colour, 0, augment_uuid, augment_name
  FROM gearset_augment;

DROP TABLE gearset_augment;
ALTER TABLE gearset_augment_v3 RENAME TO gearset_augment;
`

// schemaV4DDL persists per-build item exclusions and player-level Trove
// inventory (matched items, raw item/augment names, and import metadata).
const schemaV4DDL = `
CREATE TABLE build_excluded_item (
    build_uuid TEXT NOT NULL REFERENCES build(uuid) ON DELETE CASCADE,
    item_name  TEXT NOT NULL,
    PRIMARY KEY (build_uuid, item_name)
) WITHOUT ROWID;

ALTER TABLE owned_item ADD COLUMN character TEXT NOT NULL DEFAULT '';
ALTER TABLE owned_item ADD COLUMN location  TEXT NOT NULL DEFAULT '';

CREATE TABLE trove_owned_name (
    name      TEXT PRIMARY KEY,
    character TEXT NOT NULL DEFAULT '',
    location  TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;

CREATE TABLE trove_meta (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    file_name   TEXT    NOT NULL,
    total_rows  INTEGER NOT NULL,
    imported_at TEXT    NOT NULL
);
`

// schemaV5DDL persists player account-level owned expansion/adventure pack state
// and per-build per-raid item allow/exclude selections.
const schemaV5DDL = `
CREATE TABLE account_content_pref (
    id         INTEGER PRIMARY KEY CHECK (id = 1),
    mode       TEXT NOT NULL DEFAULT 'all_except',
    updated_at TEXT NOT NULL
);

CREATE TABLE account_pack (
    pack  TEXT PRIMARY KEY,
    owned INTEGER NOT NULL
) WITHOUT ROWID;

CREATE TABLE build_raid_selection (
    build_uuid TEXT NOT NULL REFERENCES build(uuid) ON DELETE CASCADE,
    raid_name  TEXT NOT NULL,
    mode       TEXT NOT NULL CHECK (mode IN ('all', 'none', 'choose')),
    items_json TEXT NOT NULL DEFAULT '[]',
    PRIMARY KEY (build_uuid, raid_name)
) WITHOUT ROWID;
`

// schemaV6DDL persists Phase P3-1 itemization controls, soft acquisition
// preferences, armor legality filters, baseline bonuses, priority min_floor,
// and inline craftable augment provenance.
const schemaV6DDL = `
ALTER TABLE build ADD COLUMN armor_restrictions_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE build ADD COLUMN max_asf INTEGER;
ALTER TABLE build ADD COLUMN min_max_dex INTEGER;
ALTER TABLE build ADD COLUMN require_centered INTEGER NOT NULL DEFAULT 0;
ALTER TABLE build ADD COLUMN owned_preference_mode TEXT NOT NULL DEFAULT 'all';
ALTER TABLE build ADD COLUMN unowned_item_penalty REAL NOT NULL DEFAULT 0.0;
ALTER TABLE build ADD COLUMN raid_item_penalty REAL NOT NULL DEFAULT 0.0;
ALTER TABLE build ADD COLUMN enable_set_augments INTEGER NOT NULL DEFAULT 0;
ALTER TABLE build ADD COLUMN enable_inline_augments INTEGER NOT NULL DEFAULT 0;
ALTER TABLE build ADD COLUMN prevent_augment_ml_bump INTEGER NOT NULL DEFAULT 0;

ALTER TABLE build_priority ADD COLUMN min_floor REAL;
ALTER TABLE gearset_augment ADD COLUMN is_inline INTEGER NOT NULL DEFAULT 0;

CREATE TABLE build_baseline_bonus (
    build_uuid TEXT    NOT NULL REFERENCES build(uuid) ON DELETE CASCADE,
    position   INTEGER NOT NULL,
    stat       TEXT    NOT NULL,
    bonus_type TEXT    NOT NULL,
    value      REAL    NOT NULL,
    source     TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (build_uuid, position)
) WITHOUT ROWID;
`

// schemaV7DDL persists Advanced Tuning rules (equivalence ranges, tier slacks,
// reserved augment slots, cross-slot repack toggle, and per-priority weights,
// tolerances, even/odd parity, and proc/debuff sub-selections).
const schemaV7DDL = `
ALTER TABLE build ADD COLUMN bonus_equivalence_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE build ADD COLUMN tier_slacks_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE build ADD COLUMN reserved_augment_slots_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE build ADD COLUMN enable_cross_slot_aug_repack INTEGER NOT NULL DEFAULT 1;

ALTER TABLE build_priority ADD COLUMN weight REAL;
ALTER TABLE build_priority ADD COLUMN weight_unit TEXT;
ALTER TABLE build_priority ADD COLUMN tolerance REAL;
ALTER TABLE build_priority ADD COLUMN parity TEXT;
ALTER TABLE build_priority ADD COLUMN base_score INTEGER;
ALTER TABLE build_priority ADD COLUMN sub_selections_json TEXT;
`

// schemaV8DDL persists rare-drop & raid-augment exclusion preferences.
const schemaV8DDL = `
ALTER TABLE build ADD COLUMN exclude_rare_items INTEGER NOT NULL DEFAULT 0;
ALTER TABLE build ADD COLUMN rare_item_limit INTEGER;
ALTER TABLE build ADD COLUMN raid_augment_policy TEXT NOT NULL DEFAULT 'auto';
ALTER TABLE build ADD COLUMN rare_augment_policy TEXT NOT NULL DEFAULT 'auto';
`

// applyMigrations moves an existing app.db forward to SchemaVersion.
//
// Each step runs in its own transaction with its version stamp, so an
// interrupted upgrade leaves the file at a version that is actually true rather
// than half-way between two.
func applyMigrations(db *sql.DB, from int) error {
	for _, m := range migrations {
		if m.to <= from {
			continue
		}
		tx, err := db.Begin()
		if err != nil {
			return fmt.Errorf("starting migration to schema %d: %w", m.to, err)
		}
		if _, err := tx.Exec(m.sql); err != nil {
			tx.Rollback() //nolint:errcheck
			return fmt.Errorf("migrating app.db to schema %d: %w", m.to, err)
		}
		if _, err := tx.Exec("UPDATE app_meta SET schema_version = ? WHERE id = 1", m.to); err != nil {
			tx.Rollback() //nolint:errcheck
			return fmt.Errorf("stamping schema %d: %w", m.to, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("committing migration to schema %d: %w", m.to, err)
		}
	}
	return nil
}
