package main

import (
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"testing"

	"goGearset/internal/catalog"

	_ "modernc.org/sqlite"
)

func withTempUserDataDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	orig := userDataDirVar
	userDataDirVar = func() (string, error) { return dir, nil }
	t.Cleanup(func() { userDataDirVar = orig })
	return dir
}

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
	if meta.SchemaVersion != 1 || meta.CatalogVersion < 1 || meta.DDOBuilderVersion == "" || meta.RegistryLineageID == "" {
		t.Fatalf("unexpected catalog_meta: %+v", meta)
	}
}

func TestEnsureCatalogSeededFromCompressedBundleAndWarmNoOp(t *testing.T) {
	t.Setenv(catalogEnvVar, "")
	dataDir := withTempUserDataDir(t)

	app := NewApp()
	seededPath, err := app.ensureCatalogSeeded()
	if err != nil {
		t.Fatalf("first ensureCatalogSeeded: %v", err)
	}
	bundledV, err := bundledCatalogVersion()
	if err != nil {
		t.Fatalf("bundledCatalogVersion: %v", err)
	}
	wantPath := filepath.Join(dataDir, officialCatalogFileName(bundledV))
	if seededPath != wantPath {
		t.Fatalf("seeded path = %q, want %q", seededPath, wantPath)
	}

	rec, err := readActiveCatalogRecord(dataDir)
	if err != nil {
		t.Fatalf("readActiveCatalogRecord: %v", err)
	}
	if rec.ActiveFile != filepath.Base(wantPath) || rec.OfficialFile != filepath.Base(wantPath) || rec.Source != "bundled" {
		t.Fatalf("unexpected active_catalog.json: %+v", rec)
	}

	infoBefore, err := os.Stat(seededPath)
	if err != nil {
		t.Fatal(err)
	}
	secondPath, err := app.ensureCatalogSeeded()
	if err != nil {
		t.Fatalf("second ensureCatalogSeeded: %v", err)
	}
	if secondPath != seededPath {
		t.Fatalf("second path = %q, want %q", secondPath, seededPath)
	}
	infoAfter, err := os.Stat(seededPath)
	if err != nil {
		t.Fatal(err)
	}
	if !infoAfter.ModTime().Equal(infoBefore.ModTime()) || infoAfter.Size() != infoBefore.Size() {
		t.Errorf("warm ensureCatalogSeeded modified installed catalog: before=(%d,%v) after=(%d,%v)",
			infoBefore.Size(), infoBefore.ModTime(), infoAfter.Size(), infoAfter.ModTime())
	}
}

func TestEnsureCatalogSeededPreservesNewerInstalledAndUpgradesOlder(t *testing.T) {
	t.Setenv(catalogEnvVar, "")
	dataDir := withTempUserDataDir(t)

	app := NewApp()
	seededPath, err := app.ensureCatalogSeeded()
	if err != nil {
		t.Fatalf("initial seed: %v", err)
	}
	bundledV, err := bundledCatalogVersion()
	if err != nil {
		t.Fatalf("bundledCatalogVersion: %v", err)
	}

	// Simulate an OTA catalog strictly newer than bundled: must NOT be overwritten.
	otaName := officialCatalogFileName(bundledV + 100)
	otaPath := filepath.Join(dataDir, otaName)
	copyTestFile(t, seededPath, otaPath)
	rw, err := sql.Open("sqlite", "file:"+otaPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rw.Exec("UPDATE catalog_meta SET catalog_version = ? WHERE id = 1", bundledV+100); err != nil {
		rw.Close()
		t.Fatal(err)
	}
	rw.Close()
	if err := writeActiveCatalogRecord(dataDir, ActiveCatalogRecord{
		ActiveFile:     otaName,
		OfficialFile:   otaName,
		Source:         "ota",
		CatalogVersion: bundledV + 100,
	}); err != nil {
		t.Fatal(err)
	}

	gotNewer, err := app.ensureCatalogSeeded()
	if err != nil {
		t.Fatalf("ensureCatalogSeeded with newer installed: %v", err)
	}
	if gotNewer != otaPath {
		t.Errorf("got %q, want %q", gotNewer, otaPath)
	}

	// Simulate an older active catalog: MUST upgrade to bundledV and prune the old file.
	oldName := officialCatalogFileName(1)
	oldPath := filepath.Join(dataDir, oldName)
	copyTestFile(t, otaPath, oldPath)
	rw2, err := sql.Open("sqlite", "file:"+oldPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rw2.Exec("UPDATE catalog_meta SET catalog_version = 1 WHERE id = 1"); err != nil {
		rw2.Close()
		t.Fatal(err)
	}
	rw2.Close()
	if err := writeActiveCatalogRecord(dataDir, ActiveCatalogRecord{
		ActiveFile:     oldName,
		OfficialFile:   oldName,
		Source:         "bundled",
		CatalogVersion: 1,
	}); err != nil {
		t.Fatal(err)
	}

	upgradedPath, err := app.ensureCatalogSeeded()
	if err != nil {
		t.Fatalf("ensureCatalogSeeded upgrading older installed: %v", err)
	}
	db2, err := catalog.Open(upgradedPath)
	if err != nil {
		t.Fatal(err)
	}
	meta2, err := catalog.ReadMeta(db2)
	db2.Close()
	if err != nil {
		t.Fatal(err)
	}
	if meta2.CatalogVersion != bundledV {
		t.Errorf("older installed catalog was not upgraded: got version %d, want %d", meta2.CatalogVersion, bundledV)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Errorf("expected stale %s to be pruned", oldPath)
	}
}

func TestEnsureCatalogSeededPreservesCustomOverrideAndMigratesLegacyCatalog(t *testing.T) {
	t.Setenv(catalogEnvVar, "")
	dataDir := withTempUserDataDir(t)
	bundledV, err := bundledCatalogVersion()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Legacy catalog.db migration.
	catFixture := testCatalogPath(t)
	legacyPath := filepath.Join(dataDir, catalogFileName)
	copyTestFile(t, catFixture, legacyPath)

	app := NewApp()
	migratedPath, err := app.ensureCatalogSeeded()
	if err != nil {
		t.Fatalf("legacy ensureCatalogSeeded: %v", err)
	}
	if filepath.Base(migratedPath) != officialCatalogFileName(bundledV) {
		t.Errorf("migrated filename = %q, want %q", filepath.Base(migratedPath), officialCatalogFileName(bundledV))
	}

	// 2. Active custom local override survives ensureCatalogSeeded even if official_file was missing.
	customName := customCatalogFileName(1700000000000)
	customPath := filepath.Join(dataDir, customName)
	copyTestFile(t, catFixture, customPath)
	if err := writeActiveCatalogRecord(dataDir, ActiveCatalogRecord{
		ActiveFile:      customName,
		OfficialFile:    "",
		Source:          "custom",
		CustomSourceDir: "/tmp/DDOBuilderV2",
	}); err != nil {
		t.Fatal(err)
	}

	activeAfterCustom, err := app.ensureCatalogSeeded()
	if err != nil {
		t.Fatalf("ensureCatalogSeeded with custom active: %v", err)
	}
	if activeAfterCustom != customPath {
		t.Errorf("custom override was replaced: got %q, want %q", activeAfterCustom, customPath)
	}
	rec, err := readActiveCatalogRecord(dataDir)
	if err != nil || rec.OfficialFile != officialCatalogFileName(bundledV) {
		t.Errorf("expected OfficialFile backfilled on custom startup, rec=%+v err=%v", rec, err)
	}
}

func copyTestFile(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
}
