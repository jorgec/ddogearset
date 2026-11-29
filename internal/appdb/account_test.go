package appdb

import (
	"testing"
)

func TestAccountContentPrefsRoundTripAndDefaults(t *testing.T) {
	db, _ := openTestDB(t)

	def, err := LoadAccountContentPrefs(db)
	if err != nil {
		t.Fatalf("LoadAccountContentPrefs on empty db: %v", err)
	}
	if def.Mode != "all_except" || len(def.PackOwned) != 0 {
		t.Fatalf("unexpected default prefs: %+v", def)
	}

	want := AccountContentPrefs{
		Mode: "only_owned",
		PackOwned: map[string]bool{
			"Magic of Myth Drannor": true,
			"Mists of Ravenloft":    false,
			"Vecna Unleashed":       true,
		},
	}
	if err := SaveAccountContentPrefs(db, want); err != nil {
		t.Fatalf("SaveAccountContentPrefs: %v", err)
	}

	got, err := LoadAccountContentPrefs(db)
	if err != nil {
		t.Fatalf("LoadAccountContentPrefs after save: %v", err)
	}
	if got.Mode != "only_owned" {
		t.Errorf("mode = %q, want only_owned", got.Mode)
	}
	if !got.PackOwned["Magic of Myth Drannor"] || got.PackOwned["Mists of Ravenloft"] || !got.PackOwned["Vecna Unleashed"] {
		t.Errorf("unexpected PackOwned round-trip: %+v", got.PackOwned)
	}
}

func TestUpdateBuildChecklistPreservesBuildAndMissingErrors(t *testing.T) {
	db, buildUUID := savedBuild(t)

	if err := UpdateBuildChecklist(db, buildUUID, map[string]bool{
		"Legendary Duskbone Ring": true,
		"Ruby of Endless Night":   false,
	}); err != nil {
		t.Fatalf("UpdateBuildChecklist: %v", err)
	}

	loaded, err := LoadBuild(db, buildUUID)
	if err != nil {
		t.Fatalf("LoadBuild: %v", err)
	}
	rawChecklist, ok := loaded.Config["checklist_owned"].(map[string]bool)
	if !ok {
		t.Fatalf("checklist_owned type = %T, want map[string]bool", loaded.Config["checklist_owned"])
	}
	if !rawChecklist["Legendary Duskbone Ring"] || rawChecklist["Ruby of Endless Night"] {
		t.Errorf("checklist mismatch: %+v", rawChecklist)
	}

	if err := UpdateBuildChecklist(db, "does-not-exist", map[string]bool{"x": true}); err == nil {
		t.Errorf("expected error for unknown build UUID")
	}
}

func TestRaidSelectionsPersistAcrossSaveAndLoad(t *testing.T) {
	db, _ := openTestDB(t)
	cfg := sampleConfig()
	cfg["raid_selections"] = map[string]interface{}{
		"The Chronoscope": map[string]interface{}{"mode": "none"},
		"Relentless":      map[string]interface{}{"mode": "choose", "items": []interface{}{"Item B", "Item A"}},
		"Project Nemesis": map[string]interface{}{"mode": "all"},
	}

	saved, err := SaveBuild(db, newFakeCatalog(), cfg, testAppVersion)
	if err != nil {
		t.Fatalf("SaveBuild: %v", err)
	}
	loaded, err := LoadBuild(db, saved.UUID)
	if err != nil {
		t.Fatalf("LoadBuild: %v", err)
	}
	rs, ok := loaded.Config["raid_selections"].(map[string]map[string]interface{})
	if !ok {
		t.Fatalf("raid_selections type = %T, want map[string]map[string]interface{}", loaded.Config["raid_selections"])
	}
	if _, hasAll := rs["Project Nemesis"]; hasAll {
		t.Errorf("expected 'all' raid selection to be elided on save, got %+v", rs["Project Nemesis"])
	}
	if rs["The Chronoscope"]["mode"] != "none" {
		t.Errorf("The Chronoscope mode = %v, want none", rs["The Chronoscope"])
	}
	relItems, _ := rs["Relentless"]["items"].([]string)
	if rs["Relentless"]["mode"] != "choose" || len(relItems) != 2 || relItems[0] != "Item A" {
		t.Errorf("Relentless entry = %+v", rs["Relentless"])
	}
}
