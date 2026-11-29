package milp

import (
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func openBundledCatalogForTest(t *testing.T) *sql.DB {
	t.Helper()
	candidates := []string{
		filepath.Join("..", "..", "bundled", "darwin-arm64", "catalog.db.gz"),
		filepath.Join("..", "..", "bundled", "windows-amd64", "catalog.db.gz"),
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
		dbPath := filepath.Join(t.TempDir(), "catalog.db")
		out, err := os.Create(dbPath)
		if err != nil {
			_ = gz.Close()
			_ = f.Close()
			t.Fatalf("create unpacked catalog: %v", err)
		}
		_, copyErr := io.Copy(out, gz)
		_ = out.Close()
		_ = gz.Close()
		_ = f.Close()
		if copyErr != nil {
			t.Fatalf("unpack catalog: %v", copyErr)
		}
		db, err := sql.Open("sqlite", dbPath+"?mode=ro")
		if err != nil {
			t.Fatalf("open %s: %v", dbPath, err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	t.Skip("bundled catalog.db.gz not found")
	return nil
}

type oracleFile struct {
	Payload SolveRequest `json:"payload"`
	Result  struct {
		Status        string             `json:"status"`
		RealizedStats map[string]float64 `json:"realizedStats"`
		Slots         map[string]struct {
			Item *struct {
				Name string `json:"name"`
			} `json:"item"`
		} `json:"slots"`
	} `json:"result"`
}

func TestNativeGoMILP_OracleDifferential(t *testing.T) {
	db := openBundledCatalogForTest(t)
	pattern := filepath.Join("..", "..", "python", "tests", "fixtures", "oracle", "*.oracle.json")
	files, err := filepath.Glob(pattern)
	if err != nil || len(files) == 0 {
		t.Skipf("no oracle fixtures found at %s", pattern)
	}

	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		var of oracleFile
		if err := json.Unmarshal(raw, &of); err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		req := of.Payload
		if len(req.StatPriorities) == 0 {
			continue
		}
		req.MaxSearchTime = 20

		ev, rep, err := RunOptimization(db, req)
		if err != nil {
			t.Fatalf("%s: RunOptimization error: %v", filepath.Base(f), err)
		}
		if rep.Failed {
			t.Fatalf("%s: solve failed: %s", filepath.Base(f), rep.Reason)
		}
		t.Logf("%s: solved in %.2fs, equipped=%d, stages=%d",
			filepath.Base(f), rep.TotalElapsedSeconds, len(ev.Slots), len(rep.Stages))

		for _, p := range req.StatPriorities {
			if p.Tier == 1 {
				got := ev.RealizedStats[p.Stat]
				want := of.Result.RealizedStats[p.Stat]
				if got+1e-4 < want {
					t.Errorf("%s: tier-1 stat %q regressed: got %.4f < oracle %.4f", filepath.Base(f), p.Stat, got, want)
				}
			}
		}
	}
}

func TestNativeGoMILP_OptimizeFromScratchAndP3Features(t *testing.T) {
	db := openBundledCatalogForTest(t)
	pattern := filepath.Join("..", "..", "python", "tests", "fixtures", "oracle", "Atr_CasterDualCaster_20260810052012.oracle.json")
	raw, err := os.ReadFile(pattern)
	if err != nil {
		t.Skipf("fixture not found: %v", err)
	}
	var of oracleFile
	if err := json.Unmarshal(raw, &of); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}

	req := of.Payload
	req.PreEquipped = nil
	req.PreFilledAugments = nil
	req.PreFilledFiligrees = nil
	req.EnableSetAugments = true
	req.EnableInlineAugments = true
	req.MaxSearchTime = 20

	ev, rep, err := RunOptimization(db, req)
	if err != nil {
		t.Fatalf("RunOptimization from scratch error: %v", err)
	}
	if rep.Failed {
		t.Fatalf("RunOptimization from scratch failed: %s", rep.Reason)
	}
	if len(ev.Slots) == 0 {
		t.Fatal("expected equipped slots from scratch optimization")
	}
	t.Logf("Unconstrained CasterDualCaster (P3-1 enabled) solved in %.2fs, equipped=%d, stages=%d, force spellpower=%.0f",
		rep.TotalElapsedSeconds, len(ev.Slots), len(rep.Stages), ev.RealizedStats["force spellpower"])
}
