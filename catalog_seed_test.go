package main

import (
	"os"
	"path/filepath"
	"testing"

	"goGearset/internal/catalog"
)

func TestEnsureCatalogSeededHonorsEnvOverride(t *testing.T) {
	catPath := testCatalogPath(t)
	t.Setenv(catalogEnvVar, catPath)

	app := NewApp()
	got, err := app.ensureCatalogSeeded()
	if err != nil {
		t.Fatalf("ensureCatalogSeeded: %v", err)
	}
	if got != catPath {
		t.Fatalf("ensureCatalogSeeded = %q, want %q", got, catPath)
	}

	db, err := catalog.Open(got)
	if err != nil {
		t.Fatalf("catalog.Open: %v", err)
	}
	defer db.Close()

	meta, err := catalog.ReadMeta(db)
	if err != nil {
		t.Fatalf("catalog.ReadMeta: %v", err)
	}
	if meta.SchemaVersion != 1 || meta.CatalogVersion < 1 || meta.DDOBuilderVersion == "" {
		t.Fatalf("unexpected catalog_meta: %+v", meta)
	}
}

func TestCompareCatalogVersionsAndCleanOpen(t *testing.T) {
	catPath := testCatalogPath(t)
	bundledBytes, err := os.ReadFile(catPath)
	if err != nil {
		t.Fatalf("reading test catalog: %v", err)
	}

	installedPath := filepath.Join(t.TempDir(), catalogFileName)
	if err := os.WriteFile(installedPath, bundledBytes, 0o644); err != nil {
		t.Fatalf("writing installed catalog copy: %v", err)
	}

	bundledV, installedV, err := compareCatalogVersions(bundledBytes, installedPath)
	if err != nil {
		t.Fatalf("compareCatalogVersions: %v", err)
	}
	if bundledV != installedV || bundledV < 1 {
		t.Fatalf("compareCatalogVersions = (%d, %d), want equal >= 1", bundledV, installedV)
	}

	db, err := catalog.Open(installedPath)
	if err != nil {
		t.Fatalf("catalog.Open: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close: %v", err)
	}
}
