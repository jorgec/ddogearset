package main

import (
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

type handlerRoundTripper struct {
	handler http.Handler
}

func (rt handlerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.handler.ServeHTTP(rec, req)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

type mockOTAServer struct {
	URL     string
	Handler http.Handler
}

func buildTestCatalogUpdateServer(t *testing.T, priv ed25519.PrivateKey, mutateManifest func(*CatalogManifest), tamperGZ bool) mockOTAServer {
	t.Helper()
	srcCatalog := testCatalogPath(t)
	tmpDB := filepath.Join(t.TempDir(), "ota.db")
	copyTestFile(t, srcCatalog, tmpDB)

	rw, err := sql.Open("sqlite", "file:"+tmpDB)
	if err != nil {
		t.Fatal(err)
	}
	var currentVer int
	var contentHash, lineageID, commit, ddover, builtAt string
	if err := rw.QueryRow(`SELECT catalog_version, content_hash, registry_lineage_id, ddobuilder_commit, ddobuilder_version, built_at FROM catalog_meta WHERE id = 1`).
		Scan(&currentVer, &contentHash, &lineageID, &commit, &ddover, &builtAt); err != nil {
		rw.Close()
		t.Fatal(err)
	}
	newVer := currentVer + 5
	if _, err := rw.Exec(`UPDATE catalog_meta SET catalog_version = ?, ddobuilder_version = '2.0.0.99' WHERE id = 1`, newVer); err != nil {
		rw.Close()
		t.Fatal(err)
	}
	rw.Close()

	dbBytes, err := os.ReadFile(tmpDB)
	if err != nil {
		t.Fatal(err)
	}
	uncompHash := sha256Hex(dbBytes)

	gzPath := filepath.Join(t.TempDir(), "ota.db.gz")
	gzOut, err := os.Create(gzPath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(gzOut)
	if _, err := gw.Write(dbBytes); err != nil {
		t.Fatal(err)
	}
	gw.Close()
	gzOut.Close()

	gzBytes, err := os.ReadFile(gzPath)
	if err != nil {
		t.Fatal(err)
	}
	if tamperGZ {
		gzBytes[len(gzBytes)-1] ^= 0xff
	}
	compHash := sha256Hex(gzBytes)

	baseURL := "https://catalog.test.local"
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buildM := func() []byte {
			m := CatalogManifest{
				SchemaVersion:      SupportedCatalogSchemaVersion,
				CatalogVersion:     newVer,
				BuiltAt:            builtAt,
				DDOBuilderCommit:   commit,
				DDOBuilderVersion:  "2.0.0.99",
				MinAppVersion:      AppVersion,
				ContentHash:        contentHash,
				RegistryLineageID:  lineageID,
				DownloadURL:        baseURL + "/catalog.db.gz",
				CompressedSHA256:   compHash,
				CompressedBytes:    int64(len(gzBytes)),
				UncompressedSHA256: uncompHash,
				UncompressedBytes:  int64(len(dbBytes)),
			}
			if mutateManifest != nil {
				mutateManifest(&m)
			}
			raw, _ := json.Marshal(m)
			return raw
		}
		switch r.URL.Path {
		case "/catalog.db.gz":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(gzBytes)
		case "/manifest.json":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(buildM())
		case "/manifest.json.sig":
			raw := buildM()
			sig := ed25519.Sign(priv, raw)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(sig)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	return mockOTAServer{URL: baseURL, Handler: handler}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func setupOTAApp(t *testing.T, pub ed25519.PublicKey, srv mockOTAServer) *App {
	t.Helper()
	t.Setenv(catalogEnvVar, "")
	withTempUserDataDir(t)

	origPub := otaPublicKeyHex
	origURL := otaManifestURLVar
	origClient := otaHTTPClient
	otaPublicKeyHex = hex.EncodeToString(pub)
	otaManifestURLVar = srv.URL + "/manifest.json"
	otaHTTPClient = &http.Client{Transport: handlerRoundTripper{handler: srv.Handler}}
	t.Cleanup(func() {
		otaPublicKeyHex = origPub
		otaManifestURLVar = origURL
		otaHTTPClient = origClient
	})

	a := NewApp()
	seeded, err := a.ensureCatalogSeeded()
	if err != nil {
		t.Fatalf("ensureCatalogSeeded: %v", err)
	}
	a.setCatalogDBPath(seeded)
	a.loadCaches("Cached")
	return a
}

func setOTATarget(t *testing.T, pub ed25519.PublicKey, srv mockOTAServer) {
	t.Helper()
	otaPublicKeyHex = hex.EncodeToString(pub)
	otaManifestURLVar = srv.URL + "/manifest.json"
	otaHTTPClient = &http.Client{Transport: handlerRoundTripper{handler: srv.Handler}}
}

func TestCatalogOTA_HappyPathAndEventEmit(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	srv := buildTestCatalogUpdateServer(t, priv, nil, false)
	a := setupOTAApp(t, pub, srv)

	var emitted []string
	a.emitHook = func(ev string, _ ...interface{}) { emitted = append(emitted, ev) }

	chk, err := a.CheckCatalogUpdate()
	if err != nil {
		t.Fatalf("CheckCatalogUpdate: %v", err)
	}
	if !chk.Available || !chk.Compatible || chk.LatestDDOVersion != "2.0.0.99" {
		t.Fatalf("unexpected update check: %+v", chk)
	}

	status, err := a.ApplyCatalogUpdate()
	if err != nil {
		t.Fatalf("ApplyCatalogUpdate: %v", err)
	}
	if status.Source != "ota" || status.DDOBuilderVersion != "2.0.0.99" || status.CatalogVersion != chk.LatestVersion {
		t.Fatalf("unexpected status after OTA update: %+v", status)
	}
	if !slices.Contains(emitted, "catalog:updated") {
		t.Errorf("expected catalog:updated event, got %v", emitted)
	}
}

func TestCatalogOTA_RejectsInvalidSignatureAndTamperingAndIncompatibilities(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	srvBadSig := buildTestCatalogUpdateServer(t, priv, nil, false)
	a := setupOTAApp(t, otherPub, srvBadSig)

	// 1. Bad signature fails closed.
	if _, err := a.CheckCatalogUpdate(); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("expected signature verification failure, got %v", err)
	}

	// 2. Tampered compressed payload hash fails closed.
	srvTamper := buildTestCatalogUpdateServer(t, priv, func(m *CatalogManifest) {
		m.CompressedSHA256 = strings.Repeat("0", 64)
	}, false)
	setOTATarget(t, pub, srvTamper)
	if _, err := a.ApplyCatalogUpdate(); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected SHA-256 failure, got %v", err)
	}

	// 3. Incompatible schema_version rejected cleanly.
	srvSchema := buildTestCatalogUpdateServer(t, priv, func(m *CatalogManifest) {
		m.SchemaVersion = SupportedCatalogSchemaVersion + 1
	}, false)
	setOTATarget(t, pub, srvSchema)
	chkSchema, err := a.CheckCatalogUpdate()
	if err != nil || chkSchema.Compatible {
		t.Fatalf("expected Compatible=false for newer schema, got chk=%+v err=%v", chkSchema, err)
	}

	// 4. Higher min_app_version rejected cleanly.
	srvAppVer := buildTestCatalogUpdateServer(t, priv, func(m *CatalogManifest) {
		m.MinAppVersion = "99.0.0"
	}, false)
	setOTATarget(t, pub, srvAppVer)
	chkAppVer, err := a.CheckCatalogUpdate()
	if err != nil || chkAppVer.Compatible {
		t.Fatalf("expected Compatible=false for min_app_version 99.0.0, got chk=%+v err=%v", chkAppVer, err)
	}

	// 5. Wrong registry_lineage_id rejected cleanly.
	srvLineage := buildTestCatalogUpdateServer(t, priv, func(m *CatalogManifest) {
		m.RegistryLineageID = "00000000-0000-0000-0000-000000000000"
	}, false)
	setOTATarget(t, pub, srvLineage)
	chkLineage, err := a.CheckCatalogUpdate()
	if err != nil || chkLineage.Compatible {
		t.Fatalf("expected Compatible=false for mismatched lineage, got chk=%+v err=%v", chkLineage, err)
	}
}
