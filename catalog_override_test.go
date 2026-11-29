package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestResolveDDOBuilderDataFiles(t *testing.T) {
	root := t.TempDir()
	df := filepath.Join(root, "Output", "DataFiles")
	if err := os.MkdirAll(filepath.Join(df, "Items"), 0755); err != nil {
		t.Fatal(err)
	}

	for _, cand := range []string{root, filepath.Join(root, "Output"), df} {
		got, err := resolveDDOBuilderDataFiles(cand)
		if err != nil || got != df {
			t.Errorf("resolveDDOBuilderDataFiles(%q) = (%q, %v), want %q", cand, got, err, df)
		}
	}
	if _, err := resolveDDOBuilderDataFiles(t.TempDir()); err == nil {
		t.Error("expected error for folder missing Items/")
	}
}

func TestUseOfficialCatalogRevertsCustomOverrideAndPrunesCustomFile(t *testing.T) {
	t.Setenv(catalogEnvVar, "")
	dataDir := withTempUserDataDir(t)

	app := NewApp()
	officialPath, err := app.ensureCatalogSeeded()
	if err != nil {
		t.Fatalf("ensureCatalogSeeded: %v", err)
	}
	officialName := filepath.Base(officialPath)

	// Stage a simulated active custom override file while preserving officialFile.
	customName := customCatalogFileName(1700000000001)
	customPath := filepath.Join(dataDir, customName)
	copyTestFile(t, officialPath, customPath)
	if err := writeActiveCatalogRecord(dataDir, ActiveCatalogRecord{
		ActiveFile:      customName,
		OfficialFile:    officialName,
		Source:          "custom",
		CustomSourceDir: "/tmp/local-ddobuilder",
	}); err != nil {
		t.Fatal(err)
	}
	app.setCatalogDBPath(customPath)
	app.loadCaches("Cached")
	if st := app.GetCatalogStatus(); st.Source != "custom" {
		t.Fatalf("precondition status.Source = %q, want custom", st.Source)
	}

	var emitted []string
	app.emitHook = func(ev string, _ ...interface{}) { emitted = append(emitted, ev) }

	reverted, err := app.UseOfficialCatalog()
	if err != nil {
		t.Fatalf("UseOfficialCatalog: %v", err)
	}
	if reverted.Source != "bundled" || reverted.ActivePath != officialPath {
		t.Fatalf("unexpected status after revert: %+v", reverted)
	}
	if _, err := os.Stat(customPath); !os.IsNotExist(err) {
		t.Errorf("expected stale custom DB %s to be pruned", customPath)
	}
	rec, err := readActiveCatalogRecord(dataDir)
	if err != nil || rec.Source != "bundled" || rec.ActiveFile != officialName || rec.CustomSourceDir != "" {
		t.Errorf("unexpected active_catalog.json after revert: %+v (%v)", rec, err)
	}
	if !slices.Contains(emitted, "catalog:updated") {
		t.Errorf("expected catalog:updated event on revert, got %v", emitted)
	}
}
