package main

import (
	"os"
	"testing"
)

// TestLoadCaches_AgainstRealCatalog is an integration test, not a unit test:
// it runs loadCaches — the real function app.go's startup() calls — against a
// real, fully-built catalog.db, produced by the actual ETL pipeline
// (etl/walk.py -> transform.py -> load.py) from the real DDOBuilderV2 corpus.
// Skipped by default since that fixture lives outside the repo (built during
// Phase 4/5 development, see docs/0.5.0/00_ETL_START_HERE.md); point
// GOGEARSET_TEST_CATALOG at one to run it.
//
// This is what proves loadCaches' WIRING is correct — the unit tests in
// internal/catalog cover the reader in isolation, but nothing else exercises
// InitEnrichment -> catalog.Open -> the four Load* calls -> EnrichItemsInPlace
// -> the name indexes, end to end, the way the running app actually does.
func TestLoadCaches_AgainstRealCatalog(t *testing.T) {
	path := os.Getenv("GOGEARSET_TEST_CATALOG")
	if path == "" {
		t.Skip("set GOGEARSET_TEST_CATALOG to a built catalog.db to run this integration test")
	}
	t.Setenv(catalogEnvVar, path)

	a := NewApp()
	a.loadCaches("Cached")
	snap := a.catalog.Load()
	if snap == nil {
		t.Fatal("snapshot is nil — loadCaches did not publish it")
	}

	if len(snap.Items) == 0 {
		t.Fatal("snapshot.Items is empty — loadCaches did not populate it")
	}
	if len(snap.Augments) == 0 {
		t.Fatal("snapshot.Augments is empty")
	}
	if len(snap.Filigrees) == 0 {
		t.Fatal("snapshot.Filigrees is empty")
	}
	if len(snap.SetBonuses) == 0 {
		t.Fatal("snapshot.SetBonuses is empty")
	}

	idx, ok := snap.ItemsByName["Docent of Defiance"]
	if !ok {
		t.Fatal("name index missing a known item")
	}
	item := snap.Items[idx]
	if item.Description == "" {
		t.Error("item Description empty — raw_xml unmarshal did not populate display fields")
	}
	if item.Armor != "Docent" {
		t.Errorf("Armor: want %q, got %q", "Docent", item.Armor)
	}
	if item.WikiURL == "" {
		t.Error("WikiURL empty — EnrichItemsInPlace did not run")
	}

	t.Logf("items=%d augments=%d filigrees=%d sets=%d",
		len(snap.Items), len(snap.Augments), len(snap.Filigrees), len(snap.SetBonuses))
}

func TestPackAttributionSurvivesAForeignWorkingDirectory(t *testing.T) {
	catalogFile := testCatalogPath(t)

	// Absolute, taken BEFORE the chdir below — a relative catalog path would
	// break for the same reason PackMappings.json used to, and that is not
	// the bug this test exists to catch.
	t.Chdir(t.TempDir())

	a := NewApp()
	a.setCatalogDBPath(catalogFile)
	a.loadCaches("Cached")
	snap := a.catalog.Load()
	if snap == nil || len(snap.Items) == 0 {
		t.Fatal("items failed to load from a non-repo-root working directory")
	}
	var attributed int
	for _, it := range snap.Items {
		if it.PackID != "" {
			attributed++
		}
	}
	if attributed == 0 {
		t.Fatal("every item has an empty PackID — this reproduces the Windows report")
	}
	t.Logf("%d of %d items carry pack attribution from a foreign working directory",
		attributed, len(snap.Items))
}
