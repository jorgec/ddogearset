package main

import (
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"goGearset/internal/catalog"
)

const SupportedCatalogSchemaVersion = 1

const (
	maxManifestBytes     = 1 << 20   // 1 MiB
	maxSignatureBytes    = 1024      // 1 KiB
	maxCompressedBytes   = 64 << 20  // 64 MiB
	maxUncompressedBytes = 256 << 20 // 256 MiB
)

var (
	otaManifestURLVar = "https://github.com/jorgecosgayon/goGearset/releases/download/catalog-latest/manifest.json"
	otaPublicKeyHex   = "038f245baedce0ad62542474627b2d304fe0942781c2a11b4a460dde7aa88b2d"
	otaHTTPClient     = &http.Client{Timeout: 30 * time.Second}
)

// CatalogStatus describes the currently loaded catalog snapshot and its provenance.
type CatalogStatus struct {
	Source            string `json:"source"`
	CatalogVersion    int    `json:"catalogVersion"`
	DDOBuilderVersion string `json:"ddobuilderVersion"`
	DDOBuilderCommit  string `json:"ddobuilderCommit"`
	BuiltAt           string `json:"builtAt"`
	RegistryLineageID string `json:"registryLineageId"`
	CustomSourceDir   string `json:"customSourceDir,omitempty"`
	ActivePath        string `json:"activePath"`
	ItemCount         int    `json:"itemCount"`
	AugmentCount      int    `json:"augmentCount"`
	FiligreeCount     int    `json:"filigreeCount"`
	SetCount          int    `json:"setCount"`
	PackCount         int    `json:"packCount"`
	RaidCount         int    `json:"raidCount"`
}

// CatalogManifest is the signed OTA catalog release descriptor published on the catalog channel.
type CatalogManifest struct {
	SchemaVersion      int    `json:"schema_version"`
	CatalogVersion     int    `json:"catalog_version"`
	BuiltAt            string `json:"built_at"`
	DDOBuilderCommit   string `json:"ddobuilder_commit"`
	DDOBuilderVersion  string `json:"ddobuilder_version"`
	MinAppVersion      string `json:"min_app_version"`
	ContentHash        string `json:"content_hash"`
	RegistryLineageID  string `json:"registry_lineage_id"`
	DownloadURL        string `json:"download_url"`
	CompressedSHA256   string `json:"compressed_sha256"`
	CompressedBytes    int64  `json:"compressed_bytes"`
	UncompressedSHA256 string `json:"uncompressed_sha256"`
	UncompressedBytes  int64  `json:"uncompressed_bytes"`
}

// CatalogUpdateCheck summarizes whether an OTA catalog update is available and compatible.
type CatalogUpdateCheck struct {
	Available        bool   `json:"available"`
	Compatible       bool   `json:"compatible"`
	CurrentVersion   int    `json:"currentVersion"`
	LatestVersion    int    `json:"latestVersion"`
	LatestDDOVersion string `json:"latestDdoVersion"`
	LatestCommit     string `json:"latestCommit"`
	Reason           string `json:"reason,omitempty"`
	DownloadURL      string `json:"downloadUrl,omitempty"`
}

// GetCatalogStatus returns metadata and entity counts for the active catalog snapshot.
func (a *App) GetCatalogStatus() CatalogStatus {
	if a.catalog.Load() == nil {
		a.awaitCaches("GetCatalogStatus")
	}
	snap := a.catalog.Load()
	status := CatalogStatus{
		Source:     "bundled",
		ActivePath: a.activeCatalogPath(),
	}
	if snap != nil {
		if snap.Source != "" {
			status.Source = snap.Source
		}
		if snap.DBPath != "" {
			status.ActivePath = snap.DBPath
		}
		status.CatalogVersion = snap.Meta.CatalogVersion
		status.DDOBuilderVersion = snap.Meta.DDOBuilderVersion
		status.DDOBuilderCommit = snap.Meta.DDOBuilderCommit
		status.BuiltAt = snap.Meta.BuiltAt
		status.RegistryLineageID = snap.Meta.RegistryLineageID
		status.ItemCount = len(snap.Items)
		status.AugmentCount = len(snap.Augments)
		status.FiligreeCount = len(snap.Filigrees)
		status.SetCount = len(snap.SetBonuses)
		status.PackCount = len(snap.Packs)
		status.RaidCount = len(snap.Raids)
	}
	if dataDir, err := userDataDirVar(); err == nil {
		if rec, err := readActiveCatalogRecord(dataDir); err == nil {
			if status.CatalogVersion == 0 && rec.CatalogVersion > 0 {
				status.CatalogVersion = rec.CatalogVersion
			}
			if rec.Source == "custom" && status.Source == "custom" {
				status.CustomSourceDir = rec.CustomSourceDir
			}
		}
	}
	return status
}

func resolveManifestURL() string {
	if v := strings.TrimSpace(os.Getenv("DDO_CATALOG_MANIFEST_URL")); v != "" {
		return v
	}
	return otaManifestURLVar
}

func decodeEd25519PublicKey(hexKey string) (ed25519.PublicKey, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(hexKey))
	if err != nil {
		return nil, fmt.Errorf("decoding OTA public key: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid OTA public key length: %d", len(raw))
	}
	return ed25519.PublicKey(raw), nil
}

func decodeEd25519Signature(raw []byte) ([]byte, error) {
	if len(raw) == ed25519.SignatureSize {
		return raw, nil
	}
	trimmed := strings.TrimSpace(string(raw))
	if len(trimmed) == ed25519.SignatureSize*2 {
		if b, err := hex.DecodeString(trimmed); err == nil && len(b) == ed25519.SignatureSize {
			return b, nil
		}
	}
	if b, err := base64.StdEncoding.DecodeString(trimmed); err == nil && len(b) == ed25519.SignatureSize {
		return b, nil
	}
	return nil, fmt.Errorf("invalid Ed25519 signature encoding (%d bytes)", len(raw))
}

func fetchBounded(url string, limit int64) ([]byte, error) {
	resp, err := otaHTTPClient.Get(url)
	if err != nil {
		return nil, fmt.Errorf("fetching %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", url, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response from %s exceeded %d bytes", url, limit)
	}
	return data, nil
}

func parseSemverParts(v string) ([3]int, bool) {
	v = strings.TrimSpace(strings.TrimPrefix(strings.ToLower(v), "v"))
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	if v == "" {
		return [3]int{}, false
	}
	segs := strings.Split(v, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(segs); i++ {
		n, err := strconv.Atoi(segs[i])
		if err != nil {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

func semverGTE(current, minimum string) bool {
	if strings.TrimSpace(minimum) == "" {
		return true
	}
	c, cOK := parseSemverParts(current)
	m, mOK := parseSemverParts(minimum)
	if !cOK || !mOK {
		return true
	}
	for i := 0; i < 3; i++ {
		if c[i] != m[i] {
			return c[i] > m[i]
		}
	}
	return true
}

func (a *App) fetchAndVerifyManifest() (CatalogManifest, CatalogUpdateCheck, error) {
	manifestURL := resolveManifestURL()
	pubKey, err := decodeEd25519PublicKey(otaPublicKeyHex)
	if err != nil {
		return CatalogManifest{}, CatalogUpdateCheck{}, err
	}

	manifestBytes, err := fetchBounded(manifestURL, maxManifestBytes)
	if err != nil {
		return CatalogManifest{}, CatalogUpdateCheck{}, err
	}
	sigRaw, err := fetchBounded(manifestURL+".sig", maxSignatureBytes)
	if err != nil {
		return CatalogManifest{}, CatalogUpdateCheck{}, err
	}
	sigBytes, err := decodeEd25519Signature(sigRaw)
	if err != nil {
		return CatalogManifest{}, CatalogUpdateCheck{}, fmt.Errorf("signature rejected: %w", err)
	}
	if !ed25519.Verify(pubKey, manifestBytes, sigBytes) {
		return CatalogManifest{}, CatalogUpdateCheck{}, fmt.Errorf("catalog manifest Ed25519 signature verification failed")
	}

	var m CatalogManifest
	if err := json.Unmarshal(manifestBytes, &m); err != nil {
		return CatalogManifest{}, CatalogUpdateCheck{}, fmt.Errorf("parsing verified catalog manifest: %w", err)
	}

	status := a.GetCatalogStatus()
	chk := CatalogUpdateCheck{
		CurrentVersion:   status.CatalogVersion,
		LatestVersion:    m.CatalogVersion,
		LatestDDOVersion: m.DDOBuilderVersion,
		LatestCommit:     m.DDOBuilderCommit,
		DownloadURL:      m.DownloadURL,
		Compatible:       true,
	}

	if m.SchemaVersion != SupportedCatalogSchemaVersion {
		chk.Compatible = false
		chk.Available = m.CatalogVersion > status.CatalogVersion
		chk.Reason = fmt.Sprintf("Catalog schema v%d is not supported by this app release (expects v%d).", m.SchemaVersion, SupportedCatalogSchemaVersion)
		return m, chk, nil
	}
	if !semverGTE(AppVersion, m.MinAppVersion) {
		chk.Compatible = false
		chk.Available = m.CatalogVersion > status.CatalogVersion
		chk.Reason = fmt.Sprintf("Requires app version %s or newer (running %s).", m.MinAppVersion, AppVersion)
		return m, chk, nil
	}
	if status.RegistryLineageID != "" && m.RegistryLineageID != status.RegistryLineageID {
		chk.Compatible = false
		chk.Available = m.CatalogVersion > status.CatalogVersion
		chk.Reason = "Catalog registry lineage does not match installed saved gearsets."
		return m, chk, nil
	}

	chk.Available = m.CatalogVersion > status.CatalogVersion
	return m, chk, nil
}

// CheckCatalogUpdate queries the signed OTA manifest endpoint and reports update availability.
func (a *App) CheckCatalogUpdate() (CatalogUpdateCheck, error) {
	_, chk, err := a.fetchAndVerifyManifest()
	if err != nil {
		return CatalogUpdateCheck{}, err
	}
	return chk, nil
}

// ApplyCatalogUpdate downloads, verifies (Ed25519 + SHA-256 + PRAGMA quick_check + lineage),
// installs to a versioned catalog-v<N>.db file, and atomically hot-swaps the live snapshot.
func (a *App) ApplyCatalogUpdate() (CatalogStatus, error) {
	a.catalogSwapMu.Lock()
	defer a.catalogSwapMu.Unlock()

	m, chk, err := a.fetchAndVerifyManifest()
	if err != nil {
		return a.GetCatalogStatus(), err
	}
	if !chk.Compatible {
		return a.GetCatalogStatus(), fmt.Errorf("catalog update v%d is incompatible: %s", m.CatalogVersion, chk.Reason)
	}
	if m.CatalogVersion <= 0 || strings.TrimSpace(m.DownloadURL) == "" {
		return a.GetCatalogStatus(), fmt.Errorf("manifest missing version or download URL")
	}

	dataDir, err := userDataDirVar()
	if err != nil {
		return a.GetCatalogStatus(), err
	}
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		return a.GetCatalogStatus(), err
	}

	resp, err := otaHTTPClient.Get(m.DownloadURL)
	if err != nil {
		return a.GetCatalogStatus(), fmt.Errorf("downloading catalog update: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return a.GetCatalogStatus(), fmt.Errorf("downloading catalog update returned HTTP %d", resp.StatusCode)
	}

	tmpGZ, err := os.CreateTemp(dataDir, "catalog-ota-*.db.gz.tmp")
	if err != nil {
		return a.GetCatalogStatus(), err
	}
	tmpGZPath := tmpGZ.Name()
	defer os.Remove(tmpGZPath)

	gzHash := sha256.New()
	compWritten, err := io.Copy(io.MultiWriter(tmpGZ, gzHash), io.LimitReader(resp.Body, maxCompressedBytes+1))
	tmpGZ.Close()
	if err != nil {
		return a.GetCatalogStatus(), fmt.Errorf("writing downloaded catalog: %w", err)
	}
	if compWritten > maxCompressedBytes {
		return a.GetCatalogStatus(), fmt.Errorf("downloaded catalog exceeded size limit (%d bytes)", maxCompressedBytes)
	}
	gotCompHash := hex.EncodeToString(gzHash.Sum(nil))
	if !strings.EqualFold(gotCompHash, strings.TrimSpace(m.CompressedSHA256)) {
		return a.GetCatalogStatus(), fmt.Errorf("compressed SHA-256 mismatch: got %s, want %s", gotCompHash, m.CompressedSHA256)
	}

	gzIn, err := os.Open(tmpGZPath)
	if err != nil {
		return a.GetCatalogStatus(), err
	}
	defer gzIn.Close()
	gzReader, err := gzip.NewReader(gzIn)
	if err != nil {
		return a.GetCatalogStatus(), fmt.Errorf("opening downloaded gzip stream: %w", err)
	}
	defer gzReader.Close()

	tmpDB, err := os.CreateTemp(dataDir, "catalog-ota-*.db.tmp")
	if err != nil {
		return a.GetCatalogStatus(), err
	}
	tmpDBPath := tmpDB.Name()
	defer os.Remove(tmpDBPath)

	dbHash := sha256.New()
	uncompWritten, err := io.Copy(io.MultiWriter(tmpDB, dbHash), io.LimitReader(gzReader, maxUncompressedBytes+1))
	tmpDB.Close()
	if err != nil {
		return a.GetCatalogStatus(), fmt.Errorf("decompressing downloaded catalog: %w", err)
	}
	if uncompWritten > maxUncompressedBytes {
		return a.GetCatalogStatus(), fmt.Errorf("decompressed catalog exceeded size limit (%d bytes)", maxUncompressedBytes)
	}
	gotUncompHash := hex.EncodeToString(dbHash.Sum(nil))
	if !strings.EqualFold(gotUncompHash, strings.TrimSpace(m.UncompressedSHA256)) {
		return a.GetCatalogStatus(), fmt.Errorf("uncompressed SHA-256 mismatch: got %s, want %s", gotUncompHash, m.UncompressedSHA256)
	}

	if err := verifySQLiteQuickCheck(tmpDBPath); err != nil {
		return a.GetCatalogStatus(), fmt.Errorf("downloaded catalog failed SQLite verification: %w", err)
	}
	db, err := catalog.Open(tmpDBPath)
	if err != nil {
		return a.GetCatalogStatus(), err
	}
	meta, metaErr := catalog.ReadMeta(db)
	db.Close()
	if metaErr != nil {
		return a.GetCatalogStatus(), fmt.Errorf("reading downloaded catalog metadata: %w", metaErr)
	}
	if meta.CatalogVersion != m.CatalogVersion {
		return a.GetCatalogStatus(), fmt.Errorf("catalog version mismatch: DB has v%d, manifest declares v%d", meta.CatalogVersion, m.CatalogVersion)
	}
	if m.ContentHash != "" && meta.ContentHash != m.ContentHash {
		return a.GetCatalogStatus(), fmt.Errorf("catalog content_hash mismatch")
	}
	if m.RegistryLineageID != "" && meta.RegistryLineageID != m.RegistryLineageID {
		return a.GetCatalogStatus(), fmt.Errorf("catalog registry_lineage_id mismatch")
	}

	targetName := officialCatalogFileName(m.CatalogVersion)
	targetPath := filepath.Join(dataDir, targetName)
	if err := os.Rename(tmpDBPath, targetPath); err != nil {
		return a.GetCatalogStatus(), fmt.Errorf("activating catalog %s: %w", targetName, err)
	}

	snap, logs, err := loadCatalogSnapshot(targetPath, "ota")
	if err != nil {
		return a.GetCatalogStatus(), fmt.Errorf("loading updated catalog snapshot: %w", err)
	}
	for _, msg := range logs {
		a.addLog(msg)
	}

	rec := ActiveCatalogRecord{
		ActiveFile:        targetName,
		OfficialFile:      targetName,
		Source:            "ota",
		CatalogVersion:    meta.CatalogVersion,
		DDOBuilderVersion: meta.DDOBuilderVersion,
		DDOBuilderCommit:  meta.DDOBuilderCommit,
		ContentHash:       meta.ContentHash,
		RegistryLineageID: meta.RegistryLineageID,
	}
	if err := writeActiveCatalogRecord(dataDir, rec); err != nil {
		return a.GetCatalogStatus(), err
	}

	a.setCatalogDBPath(targetPath)
	a.swapCatalogSnapshot(snap, true)
	pruneStaleCatalogs(dataDir, targetName)
	a.addLog(fmt.Sprintf("Catalog updated via OTA to v%d (DDOBuilder %s).", meta.CatalogVersion, meta.DDOBuilderVersion))
	return a.GetCatalogStatus(), nil
}
