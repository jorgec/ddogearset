package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"goGearset/internal/catalog"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// resolveDDOBuilderDataFiles locates DDOBuilderV2's DataFiles directory from either
// the repository root, Output/, or DataFiles/ directly.
func resolveDDOBuilderDataFiles(folderPath string) (string, error) {
	cleaned := strings.TrimSpace(folderPath)
	if cleaned == "" {
		return "", fmt.Errorf("select a DDOBuilderV2 folder first")
	}
	candidates := []string{
		cleaned,
		filepath.Join(cleaned, "Output", "DataFiles"),
		filepath.Join(cleaned, "DataFiles"),
	}
	for _, cand := range candidates {
		itemsDir := filepath.Join(cand, "Items")
		if info, err := os.Stat(itemsDir); err == nil && info.IsDir() {
			return cand, nil
		}
	}
	return "", fmt.Errorf("folder %q does not contain a DDOBuilderV2 DataFiles/Items directory", folderPath)
}

// PickDDOBuilderFolder opens a native folder picker dialog for selecting a local DDOBuilderV2 directory.
func (a *App) PickDDOBuilderFolder() (string, error) {
	if a.ctx == nil || a.ctx.Value("events") == nil {
		return "", fmt.Errorf("folder dialog requires an interactive UI window")
	}
	selected, err := wailsRuntime.OpenDirectoryDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: "Select DDOBuilderV2 Folder (or DataFiles directory)",
	})
	if err != nil {
		return "", err
	}
	return selected, nil
}

// BuildLocalCatalog compiles a user's local DDOBuilderV2 DataFiles directory into
// an isolated custom catalog DB, preserving official item UUIDs where possible via
// --seed-from-catalog, validates it, and hot-swaps the active catalog snapshot.
func (a *App) BuildLocalCatalog(folderPath string) (CatalogStatus, error) {
	dataFilesDir, err := resolveDDOBuilderDataFiles(folderPath)
	if err != nil {
		return a.GetCatalogStatus(), err
	}

	a.catalogSwapMu.Lock()
	defer a.catalogSwapMu.Unlock()

	if a.configuredSolverPath() == "" {
		if err := a.extractSolver(); err != nil {
			return a.GetCatalogStatus(), fmt.Errorf("solver bundle unavailable to build catalog: %w", err)
		}
	}

	dataDir, err := userDataDirVar()
	if err != nil {
		return a.GetCatalogStatus(), err
	}
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		return a.GetCatalogStatus(), err
	}

	rec, recErr := readActiveCatalogRecord(dataDir)
	officialFile := ""
	if recErr == nil && rec.OfficialFile != "" {
		officialFile = rec.OfficialFile
	} else if recErr == nil && rec.Source != "custom" && rec.ActiveFile != "" {
		officialFile = rec.ActiveFile
	} else if seeded, seedErr := a.ensureCatalogSeeded(); seedErr == nil {
		if r2, e2 := readActiveCatalogRecord(dataDir); e2 == nil && r2.OfficialFile != "" {
			officialFile = r2.OfficialFile
		} else {
			officialFile = filepath.Base(seeded)
		}
	}

	scratchDir, err := os.MkdirTemp("", "ddo-catbuild-*")
	if err != nil {
		return a.GetCatalogStatus(), fmt.Errorf("creating scratch directory: %w", err)
	}
	defer os.RemoveAll(scratchDir)

	tmpDBPath := filepath.Join(scratchDir, "custom.db")
	customRegistryPath := filepath.Join(dataDir, "custom_identity_registry.json")

	args := []string{
		"--build-catalog",
		"--source", dataFilesDir,
		"--out", tmpDBPath,
		"--registry", customRegistryPath,
		"--init-registry",
		"--drift-dir", "",
	}
	if officialFile != "" {
		offPath := filepath.Join(dataDir, officialFile)
		if info, statErr := os.Stat(offPath); statErr == nil && info.Size() > 0 {
			args = append(args, "--seed-from-catalog", offPath)
		}
	}

	ctx, cancel := context.WithTimeout(a.baseContext(), 3*time.Minute)
	defer cancel()

	solverPath, _, solverDir := a.solverPathsSnapshot()
	cmd := exec.CommandContext(ctx, solverPath, args...)
	cmd.Dir = scratchDir
	cmd.Env = append(os.Environ(),
		"LD_LIBRARY_PATH="+solverDir,
		"DYLD_LIBRARY_PATH="+solverDir,
		"TMPDIR="+scratchDir,
		"TEMP="+scratchDir,
		"TMP="+scratchDir,
	)
	configureSolverProcessGroup(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return a.GetCatalogStatus(), err
	}
	cmd.Stderr = cmd.Stdout

	a.addLog("Building local catalog from " + dataFilesDir + "...")
	if err := cmd.Start(); err != nil {
		return a.GetCatalogStatus(), fmt.Errorf("starting local catalog build: %w", err)
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 16*1024), 1024*1024)
	for scanner.Scan() {
		a.addLog("[ETL] " + scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		a.addLog("Warning: reading local catalog build output: " + err.Error())
	}
	if err := cmd.Wait(); err != nil {
		return a.GetCatalogStatus(), fmt.Errorf("local catalog build failed: %w", err)
	}

	if err := verifySQLiteQuickCheck(tmpDBPath); err != nil {
		return a.GetCatalogStatus(), fmt.Errorf("built local catalog failed verification: %w", err)
	}
	db, err := catalog.Open(tmpDBPath)
	if err != nil {
		return a.GetCatalogStatus(), err
	}
	meta, err := catalog.ReadMeta(db)
	db.Close()
	if err != nil {
		return a.GetCatalogStatus(), fmt.Errorf("reading local catalog metadata: %w", err)
	}

	customName := customCatalogFileName(time.Now().UnixMilli())
	customPath := filepath.Join(dataDir, customName)
	if err := copyFileAtomic(tmpDBPath, customPath); err != nil {
		return a.GetCatalogStatus(), fmt.Errorf("installing local catalog: %w", err)
	}

	snap, logs, err := loadCatalogSnapshot(customPath, "custom")
	if err != nil {
		os.Remove(customPath)
		return a.GetCatalogStatus(), fmt.Errorf("loading local catalog snapshot: %w", err)
	}
	for _, msg := range logs {
		a.addLog(msg)
	}

	newRec := ActiveCatalogRecord{
		ActiveFile:        customName,
		OfficialFile:      officialFile,
		Source:            "custom",
		CatalogVersion:    meta.CatalogVersion,
		DDOBuilderVersion: meta.DDOBuilderVersion,
		DDOBuilderCommit:  meta.DDOBuilderCommit,
		ContentHash:       meta.ContentHash,
		RegistryLineageID: meta.RegistryLineageID,
		CustomSourceDir:   folderPath,
	}
	if err := writeActiveCatalogRecord(dataDir, newRec); err != nil {
		return a.GetCatalogStatus(), err
	}

	a.setCatalogDBPath(customPath)
	a.swapCatalogSnapshot(snap, true)
	pruneStaleCatalogs(dataDir, customName, officialFile)
	a.addLog(fmt.Sprintf("Activated local catalog override (%d items, DDOBuilder %s).", len(snap.Items), meta.DDOBuilderVersion))
	return a.GetCatalogStatus(), nil
}

// UseOfficialCatalog reverts from a local custom DDOBuilderV2 override back to
// the preserved official catalog DB and atomically swaps the live snapshot.
func (a *App) UseOfficialCatalog() (CatalogStatus, error) {
	a.catalogSwapMu.Lock()
	defer a.catalogSwapMu.Unlock()

	dataDir, err := userDataDirVar()
	if err != nil {
		return a.GetCatalogStatus(), err
	}
	rec, err := readActiveCatalogRecord(dataDir)
	officialName := ""
	if err == nil {
		officialName = rec.OfficialFile
	}

	var officialPath string
	if officialName != "" {
		cand := filepath.Join(dataDir, officialName)
		if info, statErr := os.Stat(cand); statErr == nil && info.Size() > 0 {
			if verifySQLiteQuickCheck(cand) == nil {
				officialPath = cand
			}
		}
	}
	if officialPath == "" {
		// Temporarily reset active_catalog source so ensureCatalogSeeded restores bundled official DB.
		_ = os.Remove(filepath.Join(dataDir, activeCatalogFileName))
		seededPath, seedErr := a.ensureCatalogSeeded()
		if seedErr != nil {
			return a.GetCatalogStatus(), fmt.Errorf("restoring official catalog: %w", seedErr)
		}
		officialPath = seededPath
		officialName = filepath.Base(seededPath)
	}

	db, err := catalog.Open(officialPath)
	if err != nil {
		return a.GetCatalogStatus(), err
	}
	meta, _ := catalog.ReadMeta(db)
	db.Close()

	officialSource := "bundled"
	if bundledMeta, bErr := bundledCatalogMeta(); bErr == nil && meta.CatalogVersion > bundledMeta.CatalogVersion {
		officialSource = "ota"
	}

	snap, logs, err := loadCatalogSnapshot(officialPath, officialSource)
	if err != nil {
		return a.GetCatalogStatus(), err
	}
	for _, msg := range logs {
		a.addLog(msg)
	}

	newRec := ActiveCatalogRecord{
		ActiveFile:        officialName,
		OfficialFile:      officialName,
		Source:            officialSource,
		CatalogVersion:    meta.CatalogVersion,
		DDOBuilderVersion: meta.DDOBuilderVersion,
		DDOBuilderCommit:  meta.DDOBuilderCommit,
		ContentHash:       meta.ContentHash,
		RegistryLineageID: meta.RegistryLineageID,
	}
	if err := writeActiveCatalogRecord(dataDir, newRec); err != nil {
		return a.GetCatalogStatus(), err
	}

	a.setCatalogDBPath(officialPath)
	a.swapCatalogSnapshot(snap, true)
	pruneStaleCatalogs(dataDir, officialName)
	a.addLog(fmt.Sprintf("Reverted to official catalog v%d.", meta.CatalogVersion))
	return a.GetCatalogStatus(), nil
}

func copyFileAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.CreateTemp(filepath.Dir(dst), filepath.Base(dst)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := out.Name()
	if _, err := out.ReadFrom(in); err != nil {
		out.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}
