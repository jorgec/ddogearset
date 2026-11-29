package main

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"goGearset/internal/catalog"
)

// appDataDirName is the per-app subdirectory under the OS's standard user
// data location where versioned catalogs and app.db live.
const appDataDirName = "DDOGearsetOptimizer"

const (
	catalogFileName           = "catalog.db"
	catalogCompressedFileName = "catalog.db.gz"
	catalogZstdFileName       = "catalog.db.zst"
	catalogMetaFileName       = "catalog.meta.json"
	activeCatalogFileName     = "active_catalog.json"
)

func officialCatalogFileName(version int) string {
	return fmt.Sprintf("catalog-v%d.db", version)
}

func customCatalogFileName(unixMillis int64) string {
	return fmt.Sprintf("catalog-custom-%d.db", unixMillis)
}

// ActiveCatalogRecord tracks which versioned catalog DB is currently active and
// which official catalog version is retained for instant revert after local overrides.
type ActiveCatalogRecord struct {
	ActiveFile        string `json:"active_file"`
	OfficialFile      string `json:"official_file"`
	Source            string `json:"source"`
	CatalogVersion    int    `json:"catalog_version"`
	DDOBuilderVersion string `json:"ddobuilder_version"`
	DDOBuilderCommit  string `json:"ddobuilder_commit"`
	ContentHash       string `json:"content_hash"`
	RegistryLineageID string `json:"registry_lineage_id"`
	CustomSourceDir   string `json:"custom_source_dir,omitempty"`
	UpdatedAt         string `json:"updated_at"`
}

func readActiveCatalogRecord(dataDir string) (ActiveCatalogRecord, error) {
	raw, err := os.ReadFile(filepath.Join(dataDir, activeCatalogFileName))
	if err != nil {
		return ActiveCatalogRecord{}, err
	}
	var rec ActiveCatalogRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return ActiveCatalogRecord{}, err
	}
	return rec, nil
}

func writeActiveCatalogRecord(dataDir string, rec ActiveCatalogRecord) error {
	if rec.UpdatedAt == "" {
		rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling active catalog record: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dataDir, activeCatalogFileName+".tmp-*")
	if err != nil {
		return fmt.Errorf("creating temp active catalog record: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return fmt.Errorf("writing temp active catalog record: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("closing temp active catalog record: %w", err)
	}
	if err := os.Rename(tmpPath, filepath.Join(dataDir, activeCatalogFileName)); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("replacing %s: %w", activeCatalogFileName, err)
	}
	return nil
}

// pruneStaleCatalogs removes old versioned or legacy catalog files not in keep.
// Best-effort: files locked by another reader/process are skipped quietly.
func pruneStaleCatalogs(dataDir string, keep ...string) {
	keepSet := make(map[string]bool, len(keep))
	for _, k := range keep {
		if k != "" {
			keepSet[filepath.Base(k)] = true
		}
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if keepSet[name] {
			continue
		}
		isManaged := name == catalogFileName || (strings.HasPrefix(name, "catalog-") && strings.HasSuffix(name, ".db"))
		if isManaged {
			_ = os.Remove(filepath.Join(dataDir, name))
		}
	}
}

func verifySQLiteQuickCheck(dbPath string) error {
	db, err := catalog.Open(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	var res string
	if err := db.QueryRow("PRAGMA quick_check").Scan(&res); err != nil {
		return fmt.Errorf("PRAGMA quick_check failed: %w", err)
	}
	if strings.ToLower(strings.TrimSpace(res)) != "ok" {
		return fmt.Errorf("SQLite integrity check returned %q", res)
	}
	return nil
}

// isBundledCatalogAsset reports whether rel (path relative to bundleRoot) is a
// catalog payload or sidecar file managed by ensureCatalogSeeded rather than
// extractSolver.
func isBundledCatalogAsset(rel string) bool {
	switch filepath.ToSlash(rel) {
	case catalogFileName, catalogCompressedFileName, catalogZstdFileName, catalogMetaFileName:
		return true
	default:
		return false
	}
}

// userDataDirVar allows tests to redirect userDataDir without touching host OS
// config directories.
var userDataDirVar = userDataDir

func userDataDir() (string, error) {
	if runtime.GOOS == "linux" {
		base := os.Getenv("XDG_DATA_HOME")
		if base == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", fmt.Errorf("resolving home directory: %w", err)
			}
			base = filepath.Join(home, ".local", "share")
		}
		return filepath.Join(base, appDataDirName), nil
	}

	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolving user config directory: %w", err)
	}
	return filepath.Join(base, appDataDirName), nil
}

// ensureCatalogSeeded ensures a usable versioned catalog DB exists in the user data
// directory, migrates any legacy catalog.db, updates official files when bundled
// is newer while preserving active OTA >= bundled or custom local overrides, and
// returns the resolved active DB path.
func (a *App) ensureCatalogSeeded() (string, error) {
	if p := os.Getenv(catalogEnvVar); p != "" {
		a.addLog(fmt.Sprintf("%s set — using %s directly, no seeding.", catalogEnvVar, p))
		return p, nil
	}

	dataDir, err := userDataDirVar()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		return "", fmt.Errorf("creating data directory %s: %w", dataDir, err)
	}

	rec, recErr := readActiveCatalogRecord(dataDir)

	// Migrate legacy flat catalog.db into catalog-v<N>.db + active_catalog.json once.
	legacyPath := filepath.Join(dataDir, catalogFileName)
	if recErr != nil {
		if info, statErr := os.Stat(legacyPath); statErr == nil && info.Size() > 0 {
			if db, openErr := catalog.Open(legacyPath); openErr == nil {
				meta, metaErr := catalog.ReadMeta(db)
				db.Close()
				if metaErr == nil && meta.CatalogVersion > 0 {
					destName := officialCatalogFileName(meta.CatalogVersion)
					destPath := filepath.Join(dataDir, destName)
					if _, err := os.Stat(destPath); os.IsNotExist(err) {
						_ = os.Rename(legacyPath, destPath)
					}
					if _, err := os.Stat(destPath); err == nil {
						rec = ActiveCatalogRecord{
							ActiveFile:        destName,
							OfficialFile:      destName,
							Source:            "bundled",
							CatalogVersion:    meta.CatalogVersion,
							DDOBuilderVersion: meta.DDOBuilderVersion,
							DDOBuilderCommit:  meta.DDOBuilderCommit,
							ContentHash:       meta.ContentHash,
							RegistryLineageID: meta.RegistryLineageID,
						}
						_ = writeActiveCatalogRecord(dataDir, rec)
						recErr = nil
					}
				}
			}
		}
	}

	bundledMeta, bundledErr := bundledCatalogMeta()
	bundledVersion := bundledMeta.CatalogVersion

	// Preserve active custom DDOBuilderV2 override across app launches/updates.
	if recErr == nil && rec.Source == "custom" && rec.ActiveFile != "" {
		customPath := filepath.Join(dataDir, rec.ActiveFile)
		if info, err := os.Stat(customPath); err == nil && info.Size() > 0 {
			if db, openErr := catalog.Open(customPath); openErr == nil {
				db.Close()
				// Keep fallback official catalog current when bundled moved forward.
				if bundledErr == nil && bundledVersion > 0 {
					officialNeedsUpdate := rec.OfficialFile == ""
					if !officialNeedsUpdate {
						offPath := filepath.Join(dataDir, rec.OfficialFile)
						if odb, oerr := catalog.Open(offPath); oerr == nil {
							ometa, merr := catalog.ReadMeta(odb)
							odb.Close()
							if merr != nil || bundledVersion > ometa.CatalogVersion {
								officialNeedsUpdate = true
							}
						} else {
							officialNeedsUpdate = true
						}
					}
					if officialNeedsUpdate {
						offName := officialCatalogFileName(bundledVersion)
						offPath := filepath.Join(dataDir, offName)
						if _, err := installBundledCatalog(offPath); err == nil {
							rec.OfficialFile = offName
							_ = writeActiveCatalogRecord(dataDir, rec)
						}
					}
				}
				pruneStaleCatalogs(dataDir, rec.ActiveFile, rec.OfficialFile)
				return customPath, nil
			}
		}
		a.addLog("Custom local catalog is missing or unreadable; falling back to official catalog.")
		if rec.OfficialFile != "" {
			offPath := filepath.Join(dataDir, rec.OfficialFile)
			if db, oerr := catalog.Open(offPath); oerr == nil {
				ometa, merr := catalog.ReadMeta(db)
				db.Close()
				if merr == nil && (bundledErr != nil || ometa.CatalogVersion >= bundledVersion) {
					rec.ActiveFile = rec.OfficialFile
					rec.Source = "bundled"
					rec.CatalogVersion = ometa.CatalogVersion
					rec.DDOBuilderVersion = ometa.DDOBuilderVersion
					rec.DDOBuilderCommit = ometa.DDOBuilderCommit
					rec.ContentHash = ometa.ContentHash
					rec.RegistryLineageID = ometa.RegistryLineageID
					rec.CustomSourceDir = ""
					_ = writeActiveCatalogRecord(dataDir, rec)
					pruneStaleCatalogs(dataDir, rec.ActiveFile)
					return offPath, nil
				}
			}
		}
	}

	// Official (bundled or OTA) path: keep if openable AND version >= bundledVersion.
	if recErr == nil && rec.ActiveFile != "" {
		activePath := filepath.Join(dataDir, rec.ActiveFile)
		if existing, statErr := os.Stat(activePath); statErr == nil && existing.Size() > 0 {
			if db, openErr := catalog.Open(activePath); openErr == nil {
				installedMeta, metaErr := catalog.ReadMeta(db)
				db.Close()
				keepInstalled := metaErr == nil && (bundledErr != nil || installedMeta.CatalogVersion >= bundledVersion)
				if metaErr != nil {
					// Openable file whose ReadMeta failed — keep instead of clobbering.
					keepInstalled = true
				}
				if keepInstalled {
					pruneStaleCatalogs(dataDir, rec.ActiveFile)
					return activePath, nil
				}
			} else {
				a.addLog("Installed catalog is unreadable; reseeding from the bundle.")
			}
		}
	}

	// Fallback check: maybe bundled version already lives at catalog-v<N>.db without active_catalog.json.
	if bundledVersion <= 0 {
		bundledVersion = 1
	}
	targetName := officialCatalogFileName(bundledVersion)
	targetPath := filepath.Join(dataDir, targetName)
	written, err := installBundledCatalog(targetPath)
	if err != nil {
		return "", err
	}

	var installedMeta catalog.Meta
	if db, openErr := catalog.Open(targetPath); openErr == nil {
		installedMeta, _ = catalog.ReadMeta(db)
		db.Close()
	}
	newRec := ActiveCatalogRecord{
		ActiveFile:        targetName,
		OfficialFile:      targetName,
		Source:            "bundled",
		CatalogVersion:    installedMeta.CatalogVersion,
		DDOBuilderVersion: installedMeta.DDOBuilderVersion,
		DDOBuilderCommit:  installedMeta.DDOBuilderCommit,
		ContentHash:       installedMeta.ContentHash,
		RegistryLineageID: installedMeta.RegistryLineageID,
	}
	if newRec.CatalogVersion <= 0 {
		newRec.CatalogVersion = bundledVersion
	}
	if err := writeActiveCatalogRecord(dataDir, newRec); err != nil {
		return "", err
	}
	pruneStaleCatalogs(dataDir, targetName)
	a.addLog(fmt.Sprintf("Catalog seeded to %s (%.1f MB).", targetPath, float64(written)/1024/1024))
	return targetPath, nil
}

func bundledCatalogMeta() (catalog.Meta, error) {
	if rawMeta, err := bundleFS.ReadFile(bundleRoot + "/" + catalogMetaFileName); err == nil {
		var sidecar struct {
			SchemaVersion     int    `json:"schema_version"`
			CatalogVersion    int    `json:"catalog_version"`
			BuiltAt           string `json:"built_at"`
			DDOBuilderCommit  string `json:"ddobuilder_commit"`
			ETLVersion        string `json:"etl_version"`
			SourceFileCount   int    `json:"source_file_count"`
			MinAppVersion     string `json:"min_app_version"`
			ContentHash       string `json:"content_hash"`
			RegistryHash      string `json:"identity_registry_hash"`
			DDOBuilderVersion string `json:"ddobuilder_version"`
			RegistryLineageID string `json:"registry_lineage_id"`
		}
		if err := json.Unmarshal(rawMeta, &sidecar); err != nil {
			return catalog.Meta{}, fmt.Errorf("parsing %s: %w", catalogMetaFileName, err)
		}
		if sidecar.CatalogVersion <= 0 {
			return catalog.Meta{}, fmt.Errorf("invalid catalog_version %d in %s", sidecar.CatalogVersion, catalogMetaFileName)
		}
		return catalog.Meta{
			SchemaVersion:        sidecar.SchemaVersion,
			CatalogVersion:       sidecar.CatalogVersion,
			BuiltAt:              sidecar.BuiltAt,
			DDOBuilderCommit:     sidecar.DDOBuilderCommit,
			ETLVersion:           sidecar.ETLVersion,
			SourceFileCount:      sidecar.SourceFileCount,
			MinAppVersion:        sidecar.MinAppVersion,
			ContentHash:          sidecar.ContentHash,
			IdentityRegistryHash: sidecar.RegistryHash,
			DDOBuilderVersion:    sidecar.DDOBuilderVersion,
			RegistryLineageID:    sidecar.RegistryLineageID,
		}, nil
	}

	rawDB, err := bundleFS.ReadFile(bundleRoot + "/" + catalogFileName)
	if err != nil {
		return catalog.Meta{}, fmt.Errorf("reading bundled catalog metadata: %w", err)
	}
	tmp, err := os.CreateTemp("", "ddo-catalog-cmp-*")
	if err != nil {
		return catalog.Meta{}, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(rawDB); err != nil {
		tmp.Close()
		return catalog.Meta{}, err
	}
	if err := tmp.Close(); err != nil {
		return catalog.Meta{}, err
	}
	db, err := catalog.Open(tmpPath)
	if err != nil {
		return catalog.Meta{}, err
	}
	defer db.Close()
	return catalog.ReadMeta(db)
}

// bundledCatalogVersion reads catalog_version from embedded catalog.meta.json.
func bundledCatalogVersion() (int, error) {
	meta, err := bundledCatalogMeta()
	if err != nil {
		return 0, err
	}
	return meta.CatalogVersion, nil
}

// installBundledCatalog streams the embedded catalog into installedPath via a
// temp file + atomic os.Rename.
func installBundledCatalog(installedPath string) (int64, error) {
	dataDir := filepath.Dir(installedPath)
	fd, err := os.CreateTemp(dataDir, filepath.Base(installedPath)+".tmp-*")
	if err != nil {
		return 0, fmt.Errorf("creating temp file for catalog seed: %w", err)
	}
	tmpPath := fd.Name()
	cleanupTmp := func() {
		_ = fd.Close()
		_ = os.Remove(tmpPath)
	}

	var src io.Reader
	if gzFile, err := bundleFS.Open(bundleRoot + "/" + catalogCompressedFileName); err == nil {
		defer gzFile.Close()
		gzReader, gzErr := gzip.NewReader(gzFile)
		if gzErr != nil {
			cleanupTmp()
			return 0, fmt.Errorf("opening compressed catalog stream: %w", gzErr)
		}
		defer gzReader.Close()
		src = gzReader
	} else if errors.Is(err, fs.ErrNotExist) {
		rawFile, rawErr := bundleFS.Open(bundleRoot + "/" + catalogFileName)
		if rawErr != nil {
			cleanupTmp()
			return 0, fmt.Errorf("opening embedded catalog: %w", rawErr)
		}
		defer rawFile.Close()
		src = rawFile
	} else {
		cleanupTmp()
		return 0, fmt.Errorf("opening embedded compressed catalog: %w", err)
	}

	n, err := io.Copy(fd, src)
	if err != nil {
		cleanupTmp()
		return 0, fmt.Errorf("writing catalog seed: %w", err)
	}
	if err := fd.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("closing catalog seed: %w", err)
	}
	if err := os.Rename(tmpPath, installedPath); err != nil {
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("installing catalog seed: %w", err)
	}
	return n, nil
}
