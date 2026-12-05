package main

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goGearset/internal/models"
)

func resolveOrUnpackTestCatalog(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("GOGEARSET_TEST_CATALOG"); p != "" {
		return p
	}
	candidates := []string{
		filepath.Join("bundled", "darwin-arm64", "catalog.db.gz"),
		filepath.Join("bundled", "windows-amd64", "catalog.db.gz"),
	}
	for _, gzPath := range candidates {
		f, err := os.Open(gzPath)
		if err != nil {
			continue
		}
		gz, err := gzip.NewReader(f)
		if err != nil {
			_ = f.Close()
			continue
		}
		outPath := filepath.Join(t.TempDir(), "catalog.db")
		out, err := os.Create(outPath)
		if err != nil {
			_ = gz.Close()
			_ = f.Close()
			t.Fatalf("create unpacked test catalog: %v", err)
		}
		_, copyErr := io.Copy(out, gz)
		_ = out.Close()
		_ = gz.Close()
		_ = f.Close()
		if copyErr != nil {
			t.Fatalf("unpack test catalog: %v", copyErr)
		}
		return outPath
	}
	t.Skip("no test catalog available (set GOGEARSET_TEST_CATALOG or bundle catalog.db.gz)")
	return ""
}

func newTestAppWithCatalog(t *testing.T) *App {
	t.Helper()
	catPath := resolveOrUnpackTestCatalog(t)
	snap, _, err := loadCatalogSnapshot(catPath, "bundled")
	if err != nil {
		t.Fatalf("loadCatalogSnapshot: %v", err)
	}
	app := NewApp()
	app.swapCatalogSnapshot(snap, false)
	return app
}

func TestInspectDDOBuildFile_YingsMonk(t *testing.T) {
	path := filepath.Join("data", "ddobuilder", "Output", "Example Builds", "YingsMonkU73.DDOBuild")
	if _, err := os.Stat(path); err != nil {
		t.Skipf("example build %s not present: %v", path, err)
	}

	app := newTestAppWithCatalog(t)
	res := app.InspectDDOBuildFile(path)
	if !res.Success {
		t.Fatalf("InspectDDOBuildFile failed: %s", res.ErrorMessage)
	}
	if len(res.Builds) == 0 {
		t.Fatal("expected at least 1 build gearset")
	}

	entry := res.Builds[res.DefaultIndex]
	if entry.Level != 34 || entry.ClampedLevel != 34 {
		t.Fatalf("unexpected level: level=%d clamped=%d", entry.Level, entry.ClampedLevel)
	}
	if !entry.InferredRequireCentered {
		t.Errorf("expected InferredRequireCentered=true for Monk build")
	}
	if got := entry.Equipped["Helmet"]; got != "Legendary Dread Stalker's Skullcap" {
		t.Errorf("Helmet = %q, want Legendary Dread Stalker's Skullcap", got)
	}
	helmAugs, ok := entry.Augments["Helmet"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected Helmet augments map, got %T", entry.Augments["Helmet"])
	}
	if helmAugs["Green"] != "Sapphire of Greater Heroism" {
		t.Errorf("Helmet Green augment = %v, want Sapphire of Greater Heroism", helmAugs["Green"])
	}
	if _, hasMythic := helmAugs["Mythic"]; hasMythic {
		t.Errorf("non-gameplay Mythic augment slot leaked into imported augments")
	}
	if _, hasDeck := helmAugs["Deck Curse"]; hasDeck {
		t.Errorf("non-gameplay Deck Curse augment slot leaked into imported augments")
	}
	if got := len(entry.Filigrees["weapon"]); got != 10 {
		t.Errorf("weapon filigrees count = %d, want 10", got)
	}
	if got := len(entry.Filigrees["artifact"]); got != 5 {
		t.Errorf("artifact filigrees count = %d (empty tags should be filtered), want 5", got)
	}
	if len(res.SuggestedBaselines) == 0 {
		t.Errorf("expected inferred Past Life / Inherent SuggestedBaselines from Character SpecialFeats")
	}
}

func TestInspectDDOBuildFile_MaetrimMultiBuildClampsTo36(t *testing.T) {
	path := filepath.Join("data", "ddobuilder", "Output", "Example Builds", "Maetrim_EndGameHandwrapsMonk.DDOBuild")
	if _, err := os.Stat(path); err != nil {
		t.Skipf("example build %s not present: %v", path, err)
	}

	app := newTestAppWithCatalog(t)
	res := app.InspectDDOBuildFile(path)
	if !res.Success {
		t.Fatalf("InspectDDOBuildFile failed: %s", res.ErrorMessage)
	}
	if len(res.Builds) < 5 {
		t.Fatalf("expected multiple build snapshots, got %d", len(res.Builds))
	}
	top := res.Builds[res.DefaultIndex]
	if top.Level < 34 {
		t.Errorf("expected highest-level build first, got level=%d", top.Level)
	}
	if top.ClampedLevel > 36 {
		t.Errorf("expected ClampedLevel <= 36, got %d", top.ClampedLevel)
	}
	if !top.IsActiveGear {
		t.Errorf("expected active gearset sorted first among level %d snapshots, got %q", top.Level, top.GearsetName)
	}
}

func TestExportDDOBuildClipboardAndXMLRoundTrip(t *testing.T) {
	srcPath := filepath.Join("data", "ddobuilder", "Output", "Example Builds", "YingsMonkU73.DDOBuild")
	if _, err := os.Stat(srcPath); err != nil {
		t.Skipf("example build %s not present: %v", srcPath, err)
	}

	app := newTestAppWithCatalog(t)
	insp := app.InspectDDOBuildFile(srcPath)
	if !insp.Success {
		t.Fatalf("inspect failed: %s", insp.ErrorMessage)
	}
	first := insp.Builds[insp.DefaultIndex]

	payload := OptimizationPayload{
		GearsetName:        "goGearset Test Export",
		MaxLevel:           34,
		PreEquipped:        first.Equipped,
		PreFilledAugments:  first.Augments,
		PreFilledFiligrees: first.Filigrees,
	}
	clip := app.ExportDDOBuildClipboard(payload, ResultPayload{})
	if !strings.Contains(clip, "Helm: Legendary Dread Stalker's Skullcap") {
		t.Errorf("clipboard missing Helm line:\n%s", clip)
	}
	if !strings.Contains(clip, " - Green: +4 Morale Bonus to Attack Rolls, Saving Throws, and Skill Checks. (ML 28)") {
		t.Errorf("clipboard missing Green augment description line:\n%s", clip)
	}
	if !strings.Contains(clip, "Ring1: ") || !strings.Contains(clip, "Weapon: ") {
		t.Errorf("clipboard missing Ring1/Weapon labels:\n%s", clip)
	}

	// Refuse in-place overwrite of source .DDOBuild.
	refused := app.WriteDDOBuildXMLToPath(srcPath, payload, ResultPayload{}, "Should Refuse", srcPath)
	if refused.Success {
		t.Fatalf("expected in-place overwrite of source .DDOBuild to be refused")
	}

	tmpDir := t.TempDir()
	// 1. Standalone <EquippedGear> export
	standalonePath := filepath.Join(tmpDir, "standalone.xml")
	stRes := app.WriteDDOBuildXMLToPath(standalonePath, payload, ResultPayload{}, "Standalone Export", "")
	if !stRes.Success {
		t.Fatalf("standalone XML export failed: %s", stRes.ErrorMessage)
	}
	stBytes, err := os.ReadFile(standalonePath)
	if err != nil {
		t.Fatalf("read standalone export: %v", err)
	}
	if !strings.Contains(string(stBytes), "<EquippedGear>") || !strings.Contains(string(stBytes), "<SelectedAugment>Sapphire of Greater Heroism</SelectedAugment>") {
		t.Errorf("standalone XML missing expected tags")
	}

	// 2. Patch copy of real .DDOBuild and verify round-trip re-import
	patchedPath := filepath.Join(tmpDir, "YingsMonkU73_geared.DDOBuild")
	pRes := app.WriteDDOBuildXMLToPath(patchedPath, payload, ResultPayload{}, "goGearset Patched", srcPath)
	if !pRes.Success {
		t.Fatalf("patched .DDOBuild export failed: %s", pRes.ErrorMessage)
	}

	reimported := app.InspectDDOBuildFile(patchedPath)
	if !reimported.Success {
		t.Fatalf("re-import of patched .DDOBuild failed: %s", reimported.ErrorMessage)
	}
	var foundPatched *DDOBuildGearEntry
	for i := range reimported.Builds {
		if reimported.Builds[i].GearsetName == "goGearset Patched" {
			foundPatched = &reimported.Builds[i]
			break
		}
	}
	if foundPatched == nil {
		t.Fatalf("patched gearset 'goGearset Patched' not found in re-imported builds")
	}
	if foundPatched.Equipped["Helmet"] != first.Equipped["Helmet"] {
		t.Errorf("round-trip Helmet = %q, want %q", foundPatched.Equipped["Helmet"], first.Equipped["Helmet"])
	}
	if len(foundPatched.Filigrees["weapon"]) != len(first.Filigrees["weapon"]) {
		t.Errorf("round-trip weapon filigrees = %d, want %d", len(foundPatched.Filigrees["weapon"]), len(first.Filigrees["weapon"]))
	}
}

func TestResolveAugmentLevelAndIndex(t *testing.T) {
	snap := &CatalogSnapshot{
		Augments: []models.XMLAugment{
			{
				Name:     "Diamond of Intelligence",
				MinLevel: 0,
				RawXML:   "<ChooseLevel /><Levels size=\"10\">1 4 8 12 16 20 24 28 32 36</Levels>",
			},
			{
				Name:     "Sapphire of Defense +36",
				MinLevel: 32,
				RawXML:   "<MinLevel>32</MinLevel>",
			},
		},
		AugmentsByName: map[string]int{
			"Diamond of Intelligence": 0,
			"Sapphire of Defense +36": 1,
		},
	}

	if lvl, idx := resolveAugmentLevelAndIndex(snap, "Diamond of Intelligence", 34); lvl != 32 || idx != 8 {
		t.Errorf("ML 34 Diamond of Intelligence: got lvl=%d idx=%d, want 32, 8", lvl, idx)
	}
	if lvl, idx := resolveAugmentLevelAndIndex(snap, "Diamond of Intelligence", 36); lvl != 36 || idx != 9 {
		t.Errorf("ML 36 Diamond of Intelligence: got lvl=%d idx=%d, want 36, 9", lvl, idx)
	}
	if lvl, idx := resolveAugmentLevelAndIndex(snap, "Diamond of Intelligence", 0); lvl != 36 || idx != 9 {
		t.Errorf("unset MaxLevel Diamond of Intelligence: got lvl=%d idx=%d, want 36, 9", lvl, idx)
	}
	if lvl, idx := resolveAugmentLevelAndIndex(snap, "Sapphire of Defense +36", 34); lvl != 32 || idx != 0 {
		t.Errorf("fixed-ML augment: got lvl=%d idx=%d, want 32, 0", lvl, idx)
	}
}
