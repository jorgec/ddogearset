package appdb

import (
	"testing"
)

func TestSaveLoadClearTroveInventory(t *testing.T) {
	db, path := openTestDB(t)

	if _, found, err := LoadTroveInventory(db, nil); err != nil {
		t.Fatalf("LoadTroveInventory on empty db: %v", err)
	} else if found {
		t.Fatal("expected found=false when no trove inventory is saved")
	}

	inv := TroveInventory{
		FileName:  "TroveExport.Inventory.csv",
		TotalRows: 42,
		Items: []OwnedItemRecord{
			{
				ItemUUID:  "uuid-helm",
				ItemName:  "Old Helm Name",
				Character: "Main",
				Location:  "Inventory",
			},
		},
		Names: []TroveNameRecord{
			{Name: "Old Helm Name", Character: "Main", Location: "Inventory"},
			{Name: "Topaz of Transmuted Power", Character: "Banker", Location: "Bank"},
		},
	}
	if err := SaveTroveInventory(db, inv); err != nil {
		t.Fatalf("SaveTroveInventory: %v", err)
	}
	db.Close()

	reopened, err := Open(path, testAppVersion)
	if err != nil {
		t.Fatalf("reopening db: %v", err)
	}
	defer reopened.Close()

	cat := &stubCatalog{
		itemNames: map[string]string{
			"uuid-helm": "Legendary Renamed Helm",
		},
	}
	loaded, found, err := LoadTroveInventory(reopened, cat)
	if err != nil {
		t.Fatalf("LoadTroveInventory: %v", err)
	}
	if !found {
		t.Fatal("expected found=true after SaveTroveInventory")
	}
	if loaded.FileName != "TroveExport.Inventory.csv" || loaded.TotalRows != 42 {
		t.Errorf("meta = (%q, %d), want (TroveExport.Inventory.csv, 42)", loaded.FileName, loaded.TotalRows)
	}
	if len(loaded.Items) != 1 || loaded.Items[0].ItemName != "Legendary Renamed Helm" ||
		loaded.Items[0].Character != "Main" || loaded.Items[0].Location != "Inventory" {
		t.Errorf("loaded items = %+v, want healed name with metadata", loaded.Items)
	}
	// Both original names + healed canonical item name should be present.
	nameSet := map[string]bool{}
	for _, nr := range loaded.Names {
		nameSet[nr.Name] = true
	}
	for _, want := range []string{"Old Helm Name", "Legendary Renamed Helm", "Topaz of Transmuted Power"} {
		if !nameSet[want] {
			t.Errorf("missing expected trove name %q in %+v", want, loaded.Names)
		}
	}

	if err := ClearTroveInventory(reopened); err != nil {
		t.Fatalf("ClearTroveInventory: %v", err)
	}
	if _, found, err := LoadTroveInventory(reopened, cat); err != nil {
		t.Fatalf("LoadTroveInventory after clear: %v", err)
	} else if found {
		t.Fatal("expected found=false after ClearTroveInventory")
	}
	if n := count(t, reopened, "SELECT count(*) FROM owned_item"); n != 0 {
		t.Errorf("owned_item still has %d rows after clear", n)
	}
	if n := count(t, reopened, "SELECT count(*) FROM trove_owned_name"); n != 0 {
		t.Errorf("trove_owned_name still has %d rows after clear", n)
	}
}
