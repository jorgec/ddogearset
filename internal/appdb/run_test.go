package appdb

import (
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
)

func sampleOutcome() *RunOutcome {
	return &RunOutcome{
		RealizedStats: map[string]float64{"Charisma": 8.0, "force spellpower": 324.0},
		OtherStats:    map[string]float64{"Dodge": 3.0},
		// A set active at THREE tiers at once, plus the same tier listed twice
		// the way a catalog with duplicate rows would produce it.
		ActiveSets: []string{
			"Zarigan's Arcane Enlightenment (2-piece)",
			"Zarigan's Arcane Enlightenment (3-piece)",
			"Zarigan's Arcane Enlightenment (4-piece)",
			"Legendary Inevitable Balance (2-piece)",
			"Legendary Inevitable Balance (2-piece)",
		},
		EffectDetail: map[string][]map[string]interface{}{
			"Charisma": {
				{"value": 4.0, "bonusType": "Stacking", "sourceName": "Solar Gem", "sourceKind": "augment"},
				{"value": 4.0, "bonusType": "Stacking", "sourceName": "Lunar Gem", "sourceKind": "augment"},
			},
		},
		Warnings: []map[string]interface{}{
			{"kind": "duplicate-filigree", "slot": "weapon", "message": "slotted twice"},
		},
	}
}

func succeededRun(buildUUID string) RunRecord {
	return RunRecord{BuildUUID: buildUUID, Mode: "recalculate", AppVersion: testAppVersion,
		CatalogCommit: "f91af4e6", Seconds: 0.7, Succeeded: true}
}

func openRawSchema1DB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("opening raw db: %v", err)
	}
	if _, err := db.Exec(DDL); err != nil {
		db.Close()
		t.Fatalf("creating schema-1 DDL: %v", err)
	}
	if _, err := db.Exec(
		"INSERT INTO app_meta (id, schema_version, created_at, created_by) VALUES (1, 1, '2026-08-11T00:00:00Z', ?)",
		testAppVersion); err != nil {
		db.Close()
		t.Fatalf("stamping schema 1: %v", err)
	}
	return db, path
}

func TestMigrationBringsASchema1FileForward(t *testing.T) {
	// A real schema-1 database created from DDL must migrate cleanly 1 -> 2 -> 3
	// when opened by the current version.
	db, path := openRawSchema1DB(t)
	db.Close()

	migrated, err := Open(path, testAppVersion)
	if err != nil {
		t.Fatalf("migrating a schema-1 file: %v", err)
	}
	defer migrated.Close()

	if v, _ := SchemaVersionOf(migrated); v != SchemaVersion {
		t.Errorf("after migration: schema %d, want %d", v, SchemaVersion)
	}
	for _, table := range []string{"run", "build_checklist_owned", "build_excluded_item", "trove_owned_name", "trove_meta", "account_content_pref", "account_pack", "build_raid_selection"} {
		if n := count(t, migrated, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", table); n != 1 {
			t.Errorf("the migration did not create %s", table)
		}
	}
}

func TestMigrationPreservesExistingData(t *testing.T) {
	// The one thing a migration on a precious file must never do.
	db, path := openRawSchema1DB(t)
	if _, err := db.Exec(`INSERT INTO build (uuid, name, created_at, updated_at, app_version, build_type)
		VALUES ('b1', 'My Caster', '2026-08-11T00:00:00Z', '2026-08-11T00:00:00Z', '0.5.0', 'Caster')`); err != nil {
		t.Fatalf("inserting schema-1 build: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO gearset_slot (build_uuid, origin, slot, item_uuid, item_name)
		VALUES ('b1', 'equipped', 'Helmet', 'item-helm', 'Legendary Lamordian Bowler'),
		       ('b1', 'equipped', 'Armor', 'item-armor', 'Legendary Downcast Vest')`); err != nil {
		t.Fatalf("inserting schema-1 slots: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO gearset_augment (build_uuid, origin, slot, colour, augment_uuid, augment_name)
		VALUES ('b1', 'equipped', 'Armor', 'Yellow', 'aug-topaz', 'Topaz of Transmuted Power')`); err != nil {
		t.Fatalf("inserting schema-1 augment: %v", err)
	}
	db.Close()

	migrated, err := Open(path, testAppVersion)
	if err != nil {
		t.Fatalf("migrating: %v", err)
	}
	defer migrated.Close()

	loaded, err := LoadBuild(migrated, "b1")
	if err != nil {
		t.Fatalf("the build did not survive the migration: %v", err)
	}
	if len(loaded.Config["pre_equipped"].(map[string]string)) != 2 {
		t.Errorf("the gearset did not survive: %v", loaded.Config["pre_equipped"])
	}
	augs := loaded.Config["pre_filled_augments"].(map[string]map[string]interface{})
	if augs["Armor"]["Yellow"] != "Topaz of Transmuted Power" {
		t.Errorf("augment did not survive migration: %v", augs)
	}
}

func TestMigrationBringsASchema2FileForward(t *testing.T) {
	db, path := openRawSchema1DB(t)
	if _, err := db.Exec(migrations[0].sql); err != nil {
		db.Close()
		t.Fatalf("applying schema-2 DDL: %v", err)
	}
	if _, err := db.Exec("UPDATE app_meta SET schema_version = 2 WHERE id = 1"); err != nil {
		db.Close()
		t.Fatalf("stamping schema 2: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO build (uuid, name, created_at, updated_at, app_version, build_type)
		VALUES ('b2', 'Legacy v2 Build', '2026-08-12T00:00:00Z', '2026-08-12T00:00:00Z', '0.5.1', 'Caster')`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO gearset_augment (build_uuid, origin, slot, colour, augment_uuid, augment_name)
		VALUES ('b2', 'equipped', 'Armor', 'Yellow', 'aug-topaz', 'Topaz of Transmuted Power')`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO run (uuid, build_uuid, mode, ran_at, app_version, catalog_commit, seconds, succeeded)
		VALUES ('r1', 'b2', 'recalculate', '2026-08-12T00:00:00Z', '0.5.1', 'abc123', 0.5, 1)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	migrated, err := Open(path, testAppVersion)
	if err != nil {
		t.Fatalf("migrating schema 2 -> 3: %v", err)
	}
	defer migrated.Close()

	if v, _ := SchemaVersionOf(migrated); v != SchemaVersion {
		t.Errorf("schema after migration = %d, want %d", v, SchemaVersion)
	}
	loaded, err := LoadBuild(migrated, "b2")
	if err != nil {
		t.Fatalf("LoadBuild after migration: %v", err)
	}
	if loaded.Config["gear_preference"] != "balanced" {
		t.Errorf("default gear_preference = %v, want balanced", loaded.Config["gear_preference"])
	}
	augs := loaded.Config["pre_filled_augments"].(map[string]map[string]interface{})
	if augs["Armor"]["Yellow"] != "Topaz of Transmuted Power" {
		t.Errorf("augment did not survive schema 2 -> 3 migration: %v", augs)
	}
	runs, err := ListRuns(migrated, "b2", 0)
	if err != nil || len(runs) != 1 || runs[0].UUID != "r1" {
		t.Errorf("runs after migration = %+v (%v)", runs, err)
	}
}

func TestMigrationBringsASchema3FileForward(t *testing.T) {
	db, path := openRawSchema1DB(t)
	for _, m := range migrations[:2] {
		if _, err := db.Exec(m.sql); err != nil {
			db.Close()
			t.Fatalf("applying schema-%d DDL: %v", m.to, err)
		}
		if _, err := db.Exec("UPDATE app_meta SET schema_version = ? WHERE id = 1", m.to); err != nil {
			db.Close()
			t.Fatalf("stamping schema %d: %v", m.to, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO build (uuid, name, created_at, updated_at, app_version, build_type)
		VALUES ('b3', 'v3 Build', '2026-08-12T00:00:00Z', '2026-08-12T00:00:00Z', '0.6.1', 'Melee')`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO owned_item (item_uuid, item_name, imported_at)
		VALUES ('item-helm', 'Legendary Lamordian Bowler', '2026-08-12T00:00:00Z')`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	migrated, err := Open(path, testAppVersion)
	if err != nil {
		t.Fatalf("migrating schema 3 -> 4: %v", err)
	}
	defer migrated.Close()

	if v, _ := SchemaVersionOf(migrated); v != SchemaVersion {
		t.Errorf("schema after migration = %d, want %d", v, SchemaVersion)
	}
	var itemName, char, loc string
	if err := migrated.QueryRow("SELECT item_name, character, location FROM owned_item WHERE item_uuid = 'item-helm'").
		Scan(&itemName, &char, &loc); err != nil {
		t.Fatalf("reading migrated owned_item: %v", err)
	}
	if itemName != "Legendary Lamordian Bowler" || char != "" || loc != "" {
		t.Errorf("migrated owned_item = (%q, %q, %q)", itemName, char, loc)
	}
	if _, err := LoadBuild(migrated, "b3"); err != nil {
		t.Fatalf("LoadBuild after schema 3 -> 4 migration: %v", err)
	}
}

func TestSaveBuildPreservesRunHistory(t *testing.T) {
	db, buildUUID := savedBuild(t)
	runUUID, err := RecordRun(db, succeededRun(buildUUID), sampleOutcome())
	if err != nil {
		t.Fatalf("RecordRun: %v", err)
	}
	if _, err := SaveSuggestion(db, newFakeCatalog(), buildUUID, sampleResult()); err != nil {
		t.Fatalf("SaveSuggestion: %v", err)
	}

	edited := sampleConfig()
	edited["max_level"] = 32
	if _, err := SaveBuild(db, newFakeCatalog(), edited, testAppVersion); err != nil {
		t.Fatalf("re-saving build: %v", err)
	}

	// Re-saving must clear the stale suggestion...
	has, err := HasSuggestion(db, buildUUID)
	if err != nil || has {
		t.Fatalf("HasSuggestion after SaveBuild = %v (%v), want false", has, err)
	}
	// ...without cascading away the build's run history.
	runs, err := ListRuns(db, buildUUID, 0)
	if err != nil || len(runs) != 1 || runs[0].UUID != runUUID {
		t.Fatalf("run history lost after SaveBuild: runs=%+v err=%v", runs, err)
	}
	realized, other, err := RunStats(db, runUUID)
	if err != nil {
		t.Fatalf("RunStats after SaveBuild: %v", err)
	}
	if realized["Charisma"] != 8.0 || other["Dodge"] != 3.0 {
		t.Errorf("run stats altered after SaveBuild: realized=%v other=%v", realized, other)
	}
}

func TestRecordRunWritesEverything(t *testing.T) {
	db, buildUUID := savedBuild(t)

	runUUID, err := RecordRun(db, succeededRun(buildUUID), sampleOutcome())
	if err != nil {
		t.Fatalf("RecordRun: %v", err)
	}

	realized, other, err := RunStats(db, runUUID)
	if err != nil {
		t.Fatal(err)
	}
	if realized["Charisma"] != 8.0 || realized["force spellpower"] != 324.0 {
		t.Errorf("realized = %v", realized)
	}
	if other["Dodge"] != 3.0 {
		t.Errorf("other = %v", other)
	}
	if n := count(t, db, "SELECT count(*) FROM run_effect WHERE run_uuid = ?", runUUID); n != 2 {
		t.Errorf("%d effect rows, want 2", n)
	}
	if n := count(t, db, "SELECT count(*) FROM run_warning WHERE run_uuid = ?", runUUID); n != 1 {
		t.Errorf("%d warning rows, want 1", n)
	}
}

func TestActiveSetsDeduplicateWithoutLosingTiers(t *testing.T) {
	// The gate, and where the specified schema was wrong. Its documented key,
	// (run_uuid, set_uuid), would have accepted Zarigan's 2-piece and REJECTED
	// its 3- and 4-piece tiers, which are simultaneously active on a real
	// gearset. Including piece_count keeps all three while still collapsing the
	// duplicate 2-piece row the catalog genuinely contains.
	db, buildUUID := savedBuild(t)
	runUUID, err := RecordRun(db, succeededRun(buildUUID), sampleOutcome())
	if err != nil {
		t.Fatal(err)
	}

	rows, err := db.Query(`SELECT set_name, piece_count FROM run_active_set
		WHERE run_uuid = ? ORDER BY set_name, piece_count`, runUUID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var name string
		var pieces int
		if err := rows.Scan(&name, &pieces); err != nil {
			t.Fatal(err)
		}
		got = append(got, name)
		_ = pieces
	}
	if len(got) != 4 {
		t.Errorf("%d active-set rows, want 4 (3 Zarigan tiers + 1 deduplicated Inevitable Balance): %v",
			len(got), got)
	}
	if n := count(t, db, `SELECT count(*) FROM run_active_set
		WHERE run_uuid = ? AND set_name = "Zarigan's Arcane Enlightenment"`, runUUID); n != 3 {
		t.Errorf("%d Zarigan tiers survived, want 3", n)
	}
}

func TestAFailedRunIsRecordedWithNoStats(t *testing.T) {
	// The gate. A failure is the part people omit because it feels like nothing
	// to store — and it is exactly what you want six weeks later.
	db, buildUUID := savedBuild(t)

	failed := succeededRun(buildUUID)
	failed.Succeeded = false
	failed.ErrorMessage = "no feasible solution"
	runUUID, err := RecordRun(db, failed, nil)
	if err != nil {
		t.Fatalf("RecordRun: %v", err)
	}

	var succeeded int
	var message string
	if err := db.QueryRow("SELECT succeeded, error_message FROM run WHERE uuid = ?",
		runUUID).Scan(&succeeded, &message); err != nil {
		t.Fatal(err)
	}
	if succeeded != 0 || message != "no feasible solution" {
		t.Errorf("run row = succeeded %d, %q", succeeded, message)
	}
	for _, table := range []string{"run_stat", "run_effect", "run_active_set", "run_warning"} {
		if n := count(t, db, "SELECT count(*) FROM "+table+" WHERE run_uuid = ?", runUUID); n != 0 {
			t.Errorf("a failed run wrote %d row(s) to %s", n, table)
		}
	}
}

func TestARunThatCannotBeWrittenLeavesNothingBehind(t *testing.T) {
	// All or nothing. A header committed without its stats is a run claiming to
	// have succeeded while reporting nothing.
	db, buildUUID := savedBuild(t)
	if _, err := db.Exec(`CREATE TRIGGER fail_stat BEFORE INSERT ON run_stat
		BEGIN SELECT RAISE(ABORT, 'simulated failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := RecordRun(db, succeededRun(buildUUID), sampleOutcome()); err == nil {
		t.Fatal("RecordRun reported success while its stats could not be written")
	}
	if n := count(t, db, "SELECT count(*) FROM run"); n != 0 {
		t.Errorf("%d run row(s) survived a failed write", n)
	}
}

func TestHistorySurvivesARestartAndCascadesWithItsBuild(t *testing.T) {
	db, path := openTestDB(t)
	saved, err := SaveBuild(db, newFakeCatalog(), sampleConfig(), testAppVersion)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RecordRun(db, succeededRun(saved.UUID), sampleOutcome()); err != nil {
		t.Fatal(err)
	}
	db.Close()

	reopened, err := Open(path, testAppVersion)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	runs, err := ListRuns(reopened, saved.UUID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || !runs[0].Succeeded || runs[0].CatalogCommit != "f91af4e6" {
		t.Fatalf("history after restart: %+v", runs)
	}

	if err := DeleteBuild(reopened, saved.UUID); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"run", "run_stat", "run_effect", "run_active_set", "run_warning"} {
		if n := count(t, reopened, "SELECT count(*) FROM "+table); n != 0 {
			t.Errorf("%s kept %d row(s) after its build was deleted", table, n)
		}
	}
}

func TestParseActiveSetHandlesNamesContainingParentheses(t *testing.T) {
	for _, tc := range []struct {
		label  string
		name   string
		pieces int
	}{
		{"Lunar Magic (3-piece)", "Lunar Magic", 3},
		{"Legendary Soul of the Red Dragon (2 Piece) (2-piece)", "Legendary Soul of the Red Dragon (2 Piece)", 2},
		{"No Tier", "No Tier", 0},
	} {
		name, pieces := parseActiveSet(tc.label)
		if name != tc.name || pieces != tc.pieces {
			t.Errorf("parseActiveSet(%q) = %q/%d, want %q/%d", tc.label, name, pieces, tc.name, tc.pieces)
		}
	}
}

func TestMigrationBringsASchema4FileForward(t *testing.T) {
	db, path := openRawSchema1DB(t)
	for _, m := range migrations[:3] {
		if _, err := db.Exec(m.sql); err != nil {
			db.Close()
			t.Fatalf("applying schema-%d DDL: %v", m.to, err)
		}
		if _, err := db.Exec("UPDATE app_meta SET schema_version = ? WHERE id = 1", m.to); err != nil {
			db.Close()
			t.Fatalf("stamping schema %d: %v", m.to, err)
		}
	}
	db.Close()

	migrated, err := Open(path, testAppVersion)
	if err != nil {
		t.Fatalf("migrating schema 4 -> 5: %v", err)
	}
	defer migrated.Close()

	if v, _ := SchemaVersionOf(migrated); v != SchemaVersion {
		t.Errorf("schema after migration = %d, want %d", v, SchemaVersion)
	}
	if _, err := LoadAccountContentPrefs(migrated); err != nil {
		t.Fatalf("LoadAccountContentPrefs after 4->5 migration: %v", err)
	}
}

func TestLoadRunDetailReturnsStatsSetsAndWarnings(t *testing.T) {
	db, buildUUID := savedBuild(t)
	runUUID, err := RecordRun(db, succeededRun(buildUUID), sampleOutcome())
	if err != nil {
		t.Fatal(err)
	}
	detail, err := LoadRunDetail(db, runUUID)
	if err != nil {
		t.Fatalf("LoadRunDetail: %v", err)
	}
	if detail.RunUUID != runUUID || detail.RealizedStats["Charisma"] != 8.0 || detail.OtherStats["Dodge"] != 3.0 {
		t.Errorf("unexpected stats in LoadRunDetail: %+v", detail)
	}
	if len(detail.ActiveSets) != 4 || len(detail.Warnings) != 1 {
		t.Errorf("unexpected sets/warnings in LoadRunDetail: %+v", detail)
	}
}

func TestConcurrentWritesAndReadsNoSQLiteBusy(t *testing.T) {
	db, buildUUID := savedBuild(t)
	cat := newFakeCatalog()

	const workers = 8
	const iters = 10
	errs := make(chan error, workers*iters)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				if _, err := RecordRun(db, succeededRun(buildUUID), sampleOutcome()); err != nil {
					errs <- err
					return
				}
				if id%2 == 0 {
					if _, err := SaveBuild(db, cat, sampleConfig(), testAppVersion); err != nil {
						errs <- err
						return
					}
				} else {
					if _, err := SaveSuggestion(db, cat, buildUUID, map[string]interface{}{
						"gearSet": map[string]interface{}{},
					}); err != nil {
						errs <- err
						return
					}
					if _, err := ListBuilds(db); err != nil {
						errs <- err
						return
					}
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent appdb operation failed: %v", err)
	}
}

func TestMigrationBringsASchema5FileForwardAndRoundTripsP3Fields(t *testing.T) {
	db, path := openRawSchema1DB(t)
	for _, m := range migrations[:4] {
		if _, err := db.Exec(m.sql); err != nil {
			db.Close()
			t.Fatalf("applying schema-%d DDL: %v", m.to, err)
		}
		if _, err := db.Exec("UPDATE app_meta SET schema_version = ? WHERE id = 1", m.to); err != nil {
			db.Close()
			t.Fatalf("stamping schema %d: %v", m.to, err)
		}
	}
	db.Close()

	migrated, err := Open(path, testAppVersion)
	if err != nil {
		t.Fatalf("migrating schema 5 -> 6: %v", err)
	}
	defer migrated.Close()

	if v, _ := SchemaVersionOf(migrated); v != SchemaVersion {
		t.Errorf("schema after migration = %d, want %d", v, SchemaVersion)
	}

	cat := newFakeCatalog()
	cfg := sampleConfig()
	cfg["armor_restrictions"] = []string{"Cloth", "Light Armor"}
	cfg["max_asf"] = float64(0)
	cfg["min_max_dex"] = float64(15)
	cfg["require_centered"] = true
	cfg["owned_preference_mode"] = "prefer"
	cfg["unowned_item_penalty"] = float64(0.6)
	cfg["raid_item_penalty"] = float64(0.4)
	cfg["enable_set_augments"] = true
	cfg["enable_inline_augments"] = true
	cfg["prevent_augment_ml_bump"] = true
	cfg["stat_priorities"] = []interface{}{
		map[string]interface{}{"stat": "Charisma", "tier": float64(1), "min_floor": float64(25)},
	}
	cfg["baseline_bonuses"] = []interface{}{
		map[string]interface{}{"stat": "Charisma", "bonus_type": "Equipment", "value": float64(14), "source": "Filigree Set"},
	}
	resSave, err := SaveBuild(migrated, cat, cfg, testAppVersion)
	if err != nil {
		t.Fatalf("SaveBuild with P3-1 fields: %v", err)
	}
	// Verify suggestion with inline craftable augment copies cleanly on AcceptSuggestion without orphans.
	orphans, err := SaveSuggestion(migrated, cat, resSave.UUID, map[string]interface{}{
		"gearSet": map[string]interface{}{"Helmet": "Legendary Lamordian Bowler"},
		"slots": map[string]interface{}{
			"Helmet": map[string]interface{}{
				"augments": []interface{}{
					map[string]interface{}{"color": "DinoScale", "name": "Scale: Charisma", "isInline": true},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveSuggestion inline augment: %v", err)
	}
	if len(orphans) != 0 {
		t.Fatalf("inline augment recorded unexpected orphans: %+v", orphans)
	}
	if _, err := AcceptSuggestion(migrated, resSave.UUID); err != nil {
		t.Fatalf("AcceptSuggestion inline augment: %v", err)
	}
	loaded, err := LoadBuild(migrated, resSave.UUID)
	if err != nil {
		t.Fatalf("LoadBuild: %v", err)
	}
	var isInlineFlag int
	if err := migrated.QueryRow(
		"SELECT is_inline FROM gearset_augment WHERE build_uuid = ? AND origin = 'equipped' AND augment_name = 'Scale: Charisma'",
		resSave.UUID,
	).Scan(&isInlineFlag); err != nil || isInlineFlag != 1 {
		t.Errorf("equipped inline augment is_inline = %d (err=%v), want 1", isInlineFlag, err)
	}
	if got, ok := loaded.Config["max_asf"].(int); !ok || got != 0 {
		t.Errorf("loaded max_asf = %v (%T), want int(0)", loaded.Config["max_asf"], loaded.Config["max_asf"])
	}
	if loaded.Config["owned_preference_mode"] != "prefer" || loaded.Config["require_centered"] != true {
		t.Errorf("loaded P3 config mismatch: %+v", loaded.Config)
	}
	if baselines, ok := loaded.Config["baseline_bonuses"].([]map[string]interface{}); !ok || len(baselines) != 1 {
		t.Errorf("loaded baseline_bonuses = %+v", loaded.Config["baseline_bonuses"])
	}
	if len(loaded.Orphans) != 0 {
		t.Errorf("inline augment caused orphan on LoadBuildWithCatalog: %+v", loaded.Orphans)
	}
}
