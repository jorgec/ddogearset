package main

import (
	"slices"
	"testing"
)

func TestExpandRaidSelectionExclusions_UnionAndModes(t *testing.T) {
	raids := []CatalogRaidGroup{
		{
			Name: "The Chronoscope",
			Items: []CatalogRaidItem{
				{Name: "Shared Chronoscope Sword", MinLevel: 6},
				{Name: "Heroic Cloak", MinLevel: 6},
			},
		},
		{
			Name: "The Chronoscope (Legendary)",
			Items: []CatalogRaidItem{
				{Name: "Shared Chronoscope Sword", MinLevel: 32},
				{Name: "Legendary Boots", MinLevel: 32},
			},
		},
		{
			Name: "Relentless",
			Items: []CatalogRaidItem{
				{Name: "Relentless Helm", MinLevel: 34},
				{Name: "Relentless Armor", MinLevel: 34},
			},
		},
	}

	// Shared item excluded from Chronoscope ("none"), allowed in Chronoscope (Legendary) ("all") => kept!
	// Relentless uses "choose" keeping only Relentless Helm => Relentless Armor excluded.
	got := expandRaidSelectionExclusions(raids, map[string]RaidSelectionRule{
		"The Chronoscope": {Mode: "none"},
		"Relentless":      {Mode: "choose", Items: []string{"Relentless Helm"}},
	})
	want := []string{"Heroic Cloak", "Relentless Armor"}
	if !slices.Equal(got, want) {
		t.Fatalf("expandRaidSelectionExclusions = %v, want %v", got, want)
	}

	// Excluding BOTH Chronoscopes excludes the shared sword as well.
	gotBoth := expandRaidSelectionExclusions(raids, map[string]RaidSelectionRule{
		"The Chronoscope":             {Mode: "none"},
		"The Chronoscope (Legendary)": {Mode: "choose", Items: []string{"Legendary Boots"}},
	})
	wantBoth := []string{"Heroic Cloak", "Shared Chronoscope Sword"}
	if !slices.Equal(gotBoth, wantBoth) {
		t.Fatalf("both raids disallow shared sword = %v, want %v", gotBoth, wantBoth)
	}
}

func TestLoadCatalogSnapshot_IndexesRealRaidsAndPacks(t *testing.T) {
	catPath := testCatalogOrSkip(t)
	snap, _, err := loadCatalogSnapshot(catPath, "bundled")
	if err != nil {
		t.Fatalf("loadCatalogSnapshot: %v", err)
	}
	if len(snap.Packs) == 0 {
		t.Fatal("expected non-empty Packs")
	}
	if len(snap.Raids) < 35 {
		t.Fatalf("expected >= 35 raid groups, got %d", len(snap.Raids))
	}
	raidNames := map[string]CatalogRaidGroup{}
	for _, g := range snap.Raids {
		if len(g.Items) == 0 {
			t.Errorf("empty raid group %q should not be emitted", g.Name)
		}
		raidNames[g.Name] = g
	}
	if chrono, ok := raidNames["The Chronoscope"]; !ok || len(chrono.Items) == 0 {
		t.Errorf("expected The Chronoscope raid group with items, got ok=%v", ok)
	}
	if legChrono, ok := raidNames["The Chronoscope (Legendary)"]; !ok || len(legChrono.Items) == 0 {
		t.Errorf("expected The Chronoscope (Legendary) raid group with items, got ok=%v", ok)
	}
}
