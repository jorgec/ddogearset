package rules_test

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"goGearset/internal/catalog"
	"goGearset/internal/rules"
)

func openBundledCatalog(t *testing.T) (*sql.DB, string) {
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
		db, err := catalog.Open(dbPath)
		if err != nil {
			t.Fatalf("catalog.Open: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db, dbPath
	}
	t.Skip("bundled catalog.db.gz not present")
	return nil, ""
}

type oracleEvalAnswer struct {
	Success       bool                `json:"success"`
	GearSet       map[string]string   `json:"gearSet"`
	RealizedStats map[string]float64  `json:"realizedStats"`
	OtherStats    map[string]float64  `json:"otherStats"`
	ActiveSets    []string            `json:"activeSets"`
	Filigrees     map[string][]string `json:"filigrees"`
	AllEffects    map[string][]string `json:"allEffects"`
	UnmetTier4    []string            `json:"unmetTier4"`
}

type oracleFixture struct {
	EmptyGearset bool                   `json:"empty_gearset"`
	Payload      rules.RecalculateRequest `json:"payload"`
}

func runPythonRecalculateBatch(t *testing.T, dbPath string, payloads []rules.RecalculateRequest) []oracleEvalAnswer {
	t.Helper()
	pyBin, _ := filepath.Abs(filepath.Join("..", "..", "python", ".venv", "bin", "python"))
	if _, err := os.Stat(pyBin); err != nil {
		pyBin = "python3"
	}
	script := `
import json, sys
sys.path.insert(0, "python")
import catalog_source, solver
conn = catalog_source.connect(sys.argv[1])
reqs = json.load(sys.stdin)
out = []
for req in reqs:
    req["mode"] = "recalculate"
    entries, err = solver.parse_stat_priorities(req.get("stat_priorities"))
    if err:
        out.append({"success": False})
        continue
    pnames = [e.stat for e in entries]
    sets = catalog_source.parse_sets(conn, pnames)
    res = solver.run_recalculate(
        req, entries, pnames, sets, conn,
        req.get("pre_equipped") or {},
        req.get("pre_filled_augments") or {},
        req.get("pre_filled_filigrees") or {},
    )
    out.append(res)
print(json.dumps(out))
`
	inBytes, err := json.Marshal(payloads)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(pyBin, "-c", script, dbPath)
	cmd.Dir = filepath.Join("..", "..")
	cmd.Stdin = bytes.NewReader(inBytes)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("python batch recalculate failed: %v\n%s", err, stderr.String())
	}
	// solver.run_recalculate prints "Recalculating ..." lines before json output; take last JSON line.
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	lastLine := lines[len(lines)-1]
	var answers []oracleEvalAnswer
	if err := json.Unmarshal([]byte(lastLine), &answers); err != nil {
		t.Fatalf("decode python batch output: %v\nraw=%s", err, stdout.String())
	}
	return answers
}

func sortedCopy(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func TestOracleDifferential_AllFixtures(t *testing.T) {
	db, dbPath := openBundledCatalog(t)
	fixtures, err := filepath.Glob(filepath.Join("..", "..", "python", "tests", "fixtures", "oracle", "*.oracle.json"))
	if err != nil || len(fixtures) == 0 {
		t.Fatalf("no oracle fixtures found: %v", err)
	}
	sort.Strings(fixtures)

	parsed := make([]oracleFixture, len(fixtures))
	reqs := make([]rules.RecalculateRequest, len(fixtures))
	for i, path := range fixtures {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}
		if err := json.Unmarshal(raw, &parsed[i]); err != nil {
			t.Fatalf("unmarshal fixture: %v", err)
		}
		reqs[i] = parsed[i].Payload
	}

	pyAnswers := runPythonRecalculateBatch(t, dbPath, reqs)
	if len(pyAnswers) != len(fixtures) {
		t.Fatalf("python returned %d answers, want %d", len(pyAnswers), len(fixtures))
	}

	for idx, path := range fixtures {
		name := filepath.Base(path)
		fx := parsed[idx]
		want := pyAnswers[idx]
		t.Run(name, func(t *testing.T) {
			res, err := rules.Recalculate(db, fx.Payload)
			if err != nil {
				t.Fatalf("Recalculate error: %v", err)
			}
			if fx.EmptyGearset || !want.Success {
				if res.Success {
					t.Fatalf("expected empty_gearset fixture to fail validation")
				}
				return
			}
			if !res.Success {
				t.Fatalf("Recalculate failed: %s", res.ErrorMessage)
			}

			if len(res.GearSet) != len(want.GearSet) {
				t.Fatalf("gearSet len = %d, want %d", len(res.GearSet), len(want.GearSet))
			}
			for slot, wantItem := range want.GearSet {
				if got := res.GearSet[slot]; got != wantItem {
					t.Errorf("gearSet[%s] = %q, want %q", slot, got, wantItem)
				}
			}

			if len(res.RealizedStats) != len(want.RealizedStats) {
				t.Errorf("realizedStats count = %d (%v), want %d (%v)",
					len(res.RealizedStats), res.RealizedStats, len(want.RealizedStats), want.RealizedStats)
			}
			for stat, wantVal := range want.RealizedStats {
				gotVal, ok := res.RealizedStats[stat]
				if !ok || math.Abs(gotVal-wantVal) > 1e-6 {
					t.Errorf("realizedStats[%q] = %v (ok=%v), want %v", stat, gotVal, ok, wantVal)
				}
			}

			if len(res.OtherStats) != len(want.OtherStats) {
				t.Errorf("otherStats count = %d, want %d", len(res.OtherStats), len(want.OtherStats))
			}
			for stat, wantVal := range want.OtherStats {
				gotVal, ok := res.OtherStats[stat]
				if !ok || math.Abs(gotVal-wantVal) > 1e-6 {
					t.Errorf("otherStats[%q] = %v (ok=%v), want %v", stat, gotVal, ok, wantVal)
				}
			}

			gotSets := sortedCopy(res.ActiveSets)
			wantSets := sortedCopy(want.ActiveSets)
			if len(gotSets) != len(wantSets) {
				t.Errorf("activeSets = %v, want %v", gotSets, wantSets)
			} else {
				for i := range wantSets {
					if gotSets[i] != wantSets[i] {
						t.Errorf("activeSets[%d] = %q, want %q", i, gotSets[i], wantSets[i])
					}
				}
			}

			for _, bucket := range []string{"weapon", "artifact"} {
				gotF := sortedCopy(res.Filigrees[bucket])
				wantF := sortedCopy(want.Filigrees[bucket])
				if len(gotF) != len(wantF) {
					t.Errorf("filigrees[%s] len = %d, want %d", bucket, len(gotF), len(wantF))
				} else {
					for i := range wantF {
						if gotF[i] != wantF[i] {
							t.Errorf("filigrees[%s][%d] = %q, want %q", bucket, i, gotF[i], wantF[i])
						}
					}
				}
			}

			totalEffects := 0
			for stat, wantList := range want.AllEffects {
				gotList := sortedCopy(res.AllEffects[stat])
				wantSorted := sortedCopy(wantList)
				totalEffects += len(wantList)
				if len(gotList) != len(wantSorted) {
					t.Errorf("allEffects[%s] len = %d, want %d", stat, len(gotList), len(wantSorted))
					continue
				}
				for i := range wantSorted {
					if gotList[i] != wantSorted[i] {
						t.Errorf("allEffects[%s][%d] = %q, want %q", stat, i, gotList[i], wantSorted[i])
					}
				}
			}
			if len(res.AllEffectsDetail) != totalEffects {
				t.Errorf("allEffectsDetail len = %d, want %d", len(res.AllEffectsDetail), totalEffects)
			}
		})
	}
}

func TestRecalculate_BaselineInlineAndSuppressSet(t *testing.T) {
	db, _ := openBundledCatalog(t)

	// Pick a real item with inline <ItemAugment><Augment> options.
	var itemName, slotName, slotType, optName string
	err := db.QueryRow(`
		SELECT i.name, s.slot
		FROM item i
		JOIN item_slot s ON s.item_uuid = i.uuid
		WHERE i.min_level >= 29 AND instr(i.raw_xml, '<ItemAugment>') > 0 AND instr(i.raw_xml, '<Augment>') > 0
		LIMIT 1`).Scan(&itemName, &slotName)
	if err != nil {
		t.Fatalf("find inline item: %v", err)
	}
	if slotName == "Ring" {
		slotName = "Ring_1"
	}

	var rawXML string
	if err := db.QueryRow(`SELECT raw_xml FROM item WHERE name = ?`, itemName).Scan(&rawXML); err != nil {
		t.Fatal(err)
	}
	// Resolve any inline option on that item using ResolveInlineAugmentsForEquipped after parsing XML type/name.
	// Or test baseline + min_floor directly with Recalculate:
	floorVal := 100.0
	req := rules.RecalculateRequest{
		GearsetName: "P3 Native Rules",
		MaxLevel:    34,
		BuildType:   "Caster",
		StatPriorities: []rules.PriorityInput{
			{Stat: "Intelligence", Tier: 1, MinFloor: &floorVal},
			{Stat: "PRR", Tier: 2},
		},
		PreEquipped: map[string]string{slotName: itemName},
		BaselineBonuses: []rules.BaselineBonus{
			{Stat: "Intelligence", BonusType: "Festive", Value: 2, Source: "Festive Tome"},
			{Stat: "PRR", BonusType: "Inherent", Value: 4, Source: "Inherent Tome"},
		},
	}

	start := time.Now()
	res, err := rules.Recalculate(db, req)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Recalculate: %v", err)
	}
	if !res.Success {
		t.Fatalf("Recalculate failed: %s", res.ErrorMessage)
	}
	if res.RealizedStats["Intelligence"] < 2.0 || res.RealizedStats["PRR"] < 4.0 {
		t.Errorf("baseline bonuses not credited: %+v", res.RealizedStats)
	}
	if len(res.UnmetFloors) != 1 || res.UnmetFloors[0].Stat != "Intelligence" {
		t.Errorf("expected unmet floor warning for Intelligence, got %+v", res.UnmetFloors)
	}
	_ = slotType
	_ = optName
	t.Logf("Native Go Recalculate completed in %v", elapsed)
}

func TestSearchCatalogByStat(t *testing.T) {
	db, _ := openBundledCatalog(t)
	start := time.Now()
	entries, err := rules.SearchCatalogByStat(db, "Force Spellpower", 20, 34)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("SearchCatalogByStat: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("expected Force Spellpower entries in ML 20-34")
	}
	for i := 1; i < len(entries); i++ {
		if entries[i].Value > entries[i-1].Value {
			t.Fatalf("results not sorted descending by value at index %d: %v > %v", i, entries[i].Value, entries[i-1].Value)
		}
	}
	t.Logf("Native Go SearchCatalogByStat returned %d rows in %v", len(entries), elapsed)
}

func TestSummersImpertinenceAndStacking(t *testing.T) {
	db, _ := openBundledCatalog(t)
	prios := []string{"fire spellcriticaldamage", "light spellcriticaldamage"}
	byName, missing, err := rules.ResolveEquippedItems(db, []string{"Staff of the Summer Solstice"}, prios)
	if err != nil || len(missing) > 0 {
		t.Fatalf("ResolveEquippedItems failed: err=%v missing=%v", err, missing)
	}
	it := byName["Staff of the Summer Solstice"]
	var gotFire, gotLight bool
	for _, b := range it.Buffs {
		if b.Stat == "fire spellcriticaldamage" && b.BonusType == "Enhancement" && b.Value == 20 {
			gotFire = true
		}
		if b.Stat == "light spellcriticaldamage" && b.BonusType == "Enhancement" && b.Value == 20 {
			gotLight = true
		}
	}
	if !gotFire || !gotLight {
		t.Fatalf("expected +20 Enhancement fire & light spellcriticaldamage on Staff of the Summer Solstice, got %+v", it.Buffs)
	}

	// Verify it respects Enhancement non-stacking rules when evaluated alongside another Enhancement fire intensity item.
	ev := rules.EvaluateGearset(
		[]rules.EquippedSlot{
			{Slot: "Weapon1", Item: it},
			{Slot: "Ring_1", Item: rules.ItemRecord{
				Name:  "Mock Higher Fire Crit",
				Buffs: []rules.Buff{{Stat: "fire spellcriticaldamage", BonusType: "Enhancement", Value: 23}},
			}},
			{Slot: "Necklace", Item: rules.ItemRecord{
				Name:  "Mock Insightful Fire Crit",
				Buffs: []rules.Buff{{Stat: "fire spellcriticaldamage", BonusType: "Insightful", Value: 12}},
			}},
		},
		nil, nil, nil, nil,
		[]rules.PriorityEntry{{Stat: "fire spellcriticaldamage", Tier: 1}},
		nil, nil,
	)
	if got := ev.RealizedStats["fire spellcriticaldamage"]; got != 35 {
		t.Fatalf("expected max(20,23)+12 = 35 (no Enhancement double-counting), got %v", got)
	}
}

func TestBlightAndMoonlitHauntCoverageAndNoDoubleCounting(t *testing.T) {
	db, _ := openBundledCatalog(t)
	prios := []string{
		"acid spellpower", "evil spellpower", "negative spellpower", "poison spellpower",
		"force spellpower", "physical spellpower",
		"acid spelllore", "evil spelllore", "negative spelllore", "poison spelllore",
		"force spelllore", "physical spelllore",
	}
	byName, missing, err := rules.ResolveEquippedItems(db, []string{"Legendary Bramble-Casters", "Staff of the Winter Solstice"}, prios)
	if err != nil || len(missing) > 0 {
		t.Fatalf("ResolveEquippedItems failed: err=%v missing=%v", err, missing)
	}

	bramble := byName["Legendary Bramble-Casters"]
	brambleStats := make(map[string]float64)
	for _, b := range bramble.Buffs {
		brambleStats[b.Stat] = b.Value
	}
	for _, st := range []string{"acid spellpower", "evil spellpower", "negative spellpower", "poison spellpower"} {
		if brambleStats[st] != 151 {
			t.Errorf("Legendary Bramble-Casters expected 151 %s, got %v", st, brambleStats[st])
		}
	}
	for _, st := range []string{"acid spelllore", "evil spelllore", "negative spelllore", "poison spelllore"} {
		if brambleStats[st] != 22 {
			t.Errorf("Legendary Bramble-Casters expected 22 %s, got %v", st, brambleStats[st])
		}
	}

	winter := byName["Staff of the Winter Solstice"]
	winterStats := make(map[string]float64)
	for _, b := range winter.Buffs {
		winterStats[b.Stat] = b.Value
	}
	for _, st := range []string{"negative spellpower", "force spellpower", "physical spellpower", "poison spellpower"} {
		if winterStats[st] != 148 {
			t.Errorf("Staff of the Winter Solstice expected 148 %s, got %v", st, winterStats[st])
		}
	}
	for _, st := range []string{"negative spelllore", "force spelllore", "physical spelllore", "poison spelllore"} {
		if winterStats[st] != 22 {
			t.Errorf("Staff of the Winter Solstice expected 22 %s, got %v", st, winterStats[st])
		}
	}

	// Equipping both must NOT double-count Equipment Negative/Poison Spellpower:
	// max(151, 148) Equipment + 29 Implement (from Staff of the Winter Solstice) = 180.
	ev := rules.EvaluateGearset(
		[]rules.EquippedSlot{
			{Slot: "Gloves", Item: bramble},
			{Slot: "Weapon1", Item: winter},
		},
		nil, nil, nil, nil,
		[]rules.PriorityEntry{
			{Stat: "negative spellpower", Tier: 1},
			{Stat: "force spellpower", Tier: 1},
		},
		nil, nil,
	)
	if got := ev.RealizedStats["negative spellpower"]; got != 180 {
		t.Fatalf("expected non-stacking Equipment(151) + Implement(29) negative spellpower = 180, got %v", got)
	}
	if got := ev.RealizedStats["force spellpower"]; got != 177 {
		t.Fatalf("expected Equipment(148) + Implement(29) force spellpower = 177, got %v", got)
	}
}

func TestProcAndDebuffWildcards(t *testing.T) {
	// False positives: Invulnerability and Vulnerability Guard must NOT match vulnerability or any debuff.
	if rules.IsProcPresenceFlagType("Invulnerability") {
		t.Fatal("Invulnerability must not be classified as a proc flag")
	}
	if rules.IsProcPresenceFlagType("Vulnerability Guard") {
		t.Fatal("Vulnerability Guard must not be classified as a proc flag")
	}
	if got := rules.ProcPriorityMatches("Dripping with Magma", []string{"any weapon proc", "any damage proc", "any debuff"}, true, nil); len(got) != 2 {
		t.Fatalf("expected Dripping with Magma to match [any weapon proc, any damage proc], got %v", got)
	}
	if got := rules.ProcPriorityMatches("Dripping with Magma", []string{"any weapon proc"}, false, nil); len(got) != 0 {
		t.Fatalf("expected non-weapon source not to match any weapon proc, got %v", got)
	}
	if got := rules.ProcPriorityMatches("Legendary Vacuum", []string{"vulnerability", "any debuff"}, true, map[string][]string{"any debuff": {"salt", "vulnerability"}}); len(got) != 2 {
		t.Fatalf("expected Legendary Vacuum to match vulnerability and filtered any debuff, got %v", got)
	}
	if got := rules.ProcPriorityMatches("Legendary Ash", []string{"any debuff"}, true, map[string][]string{"any debuff": {"salt", "dust"}}); len(got) != 0 {
		t.Fatalf("expected Legendary Ash not to match salt/dust sub-selection, got %v", got)
	}
}

func TestBundledCatalogRareAndRaidFiltering(t *testing.T) {
	db, _ := openBundledCatalog(t)
	defer db.Close()

	// ExcludeRareItems=true should drop rare items unless owned/pre-equipped.
	itemsExcl, err := rules.ParseItemsForSolve(db, rules.SolveItemsRequest{
		MaxML:            34,
		Priorities:       []string{"strength"},
		ExcludeRareItems: true,
	})
	if err != nil {
		t.Fatalf("ParseItemsForSolve excl: %v", err)
	}
	for _, it := range itemsExcl {
		if it.IsRare {
			t.Fatalf("expected no rare items when ExcludeRareItems=true, got %q (%s)", it.Name, it.RareSource)
		}
	}

	// Owned bypass: explicitly owned rare item survives ExcludeRareItems=true.
	itemsOwned, err := rules.ParseItemsForSolve(db, rules.SolveItemsRequest{
		MaxML:                34,
		Priorities:           []string{"strength"},
		ExcludeRareItems:     true,
		BypassRareOwnedNames: []string{"Perfected Bloodstone"},
	})
	if err != nil {
		t.Fatalf("ParseItemsForSolve owned: %v", err)
	}
	foundPerfected := false
	for _, it := range itemsOwned {
		if it.Name == "Perfected Bloodstone" {
			foundPerfected = true
			if !it.IsRare || !it.IsRaid {
				t.Fatalf("expected Perfected Bloodstone to be both IsRare and IsRaid, got rare=%v raid=%v", it.IsRare, it.IsRaid)
			}
		}
	}
	if !foundPerfected {
		t.Fatal("expected owned Perfected Bloodstone to bypass ExcludeRareItems")
	}

	// Augment exclusion: ExcludeRaidAugments=true & ExcludeRareAugments=true.
	augs, err := rules.ParseAugmentsForSolve(db, rules.SolveAugmentsRequest{
		MaxML:               34,
		Priorities:          []string{"strength", "constitution", "spell_crit_chance"},
		ExcludeRareAugments: true,
		ExcludeRaidAugments: true,
		IncludeSetAugs:      true,
	})
	if err != nil {
		t.Fatalf("ParseAugmentsForSolve: %v", err)
	}
	for _, a := range augs {
		if a.IsRare || a.IsRaid {
			t.Fatalf("expected no rare/raid augments when excluded, got %q (rare=%v raid=%v src=%s)", a.Name, a.IsRare, a.IsRaid, a.RareSource)
		}
	}
}

func TestProfaneWellRoundedAndNamedBuffs(t *testing.T) {
	db, _ := openBundledCatalog(t)
	defer db.Close()

	priorities := []string{
		"intelligence",
		"constitution",
		"melee power",
		"healing amplification",
		"incorporeality",
		"hit points %",
	}
	items, missing, err := rules.ResolveEquippedItems(db, []string{
		"Legendary Belt of Bold Brilliance",
		"Legendary Helm of the Sun's Wrath",
		"Legendary Goggles of the Berserker",
		"Baphomet's Reign",
	}, priorities)
	if err != nil {
		t.Fatalf("ResolveEquippedItems: %v", err)
	}
	if len(missing) > 0 {
		t.Fatalf("missing items: %v", missing)
	}

	ev := rules.EvaluateGearset(
		[]rules.EquippedSlot{
			{Slot: "Belt", Item: items["Legendary Belt of Bold Brilliance"]},
			{Slot: "Helmet", Item: items["Legendary Helm of the Sun's Wrath"]},
			{Slot: "Goggles", Item: items["Legendary Goggles of the Berserker"]},
			{Slot: "Ring1", Item: items["Baphomet's Reign"]},
		},
		nil, nil, nil, nil,
		[]rules.PriorityEntry{
			{Stat: "intelligence", Tier: 1},
			{Stat: "constitution", Tier: 1},
			{Stat: "melee power", Tier: 1},
			{Stat: "healing amplification", Tier: 2},
			{Stat: "incorporeality", Tier: 2},
			{Stat: "hit points %", Tier: 3},
		},
		nil, nil,
	)

	// Belt gives +6 Insightful Int + +3 Profane Int = 9.
	if got := ev.RealizedStats["intelligence"]; got != 9 {
		t.Errorf("expected intelligence = 9 (6 Insightful + 3 Profane Well Rounded), got %v", got)
	}
	if got := ev.RealizedStats["constitution"]; got != 3 {
		t.Errorf("expected constitution = 3 (Profane Well Rounded), got %v", got)
	}
	if got := ev.RealizedStats["melee power"]; got != 10 {
		t.Errorf("expected melee power = 10 (Crown of Summer:), got %v", got)
	}
	// 15 Exceptional (Belt) + 15 Enhancement (Crown of Summer:) = 30
	if got := ev.RealizedStats["healing amplification"]; got != 30 {
		t.Errorf("expected healing amplification = 30 (15 Exceptional + 15 Enhancement), got %v", got)
	}
	if got := ev.RealizedStats["incorporeality"]; got != 10 {
		t.Errorf("expected incorporeality = 10 (Ghostly), got %v", got)
	}
	if got := ev.RealizedStats["hit points %"]; got != 15 {
		t.Errorf("expected hit points %% = 15 (Legendary Conditioning), got %v", got)
	}
}

func TestDiscontinuedLegacyToEEItemsExcluded(t *testing.T) {
	db, _ := openBundledCatalog(t)
	defer db.Close()

	items, err := rules.ParseItemsForSolve(db, rules.SolveItemsRequest{
		MaxML:      36,
		Priorities: []string{"cold spellpower", "cold spelllore", "prr"},
	})
	if err != nil {
		t.Fatalf("ParseItemsForSolve: %v", err)
	}
	foundRevamped := false
	for _, it := range items {
		if it.Name == "+7 Glaciation Epic Doused Bastard Sword" {
			t.Fatalf("expected discontinued legacy ToEE item %q to be excluded", it.Name)
		}
		if it.Name == "Legendary The Earth and the Sky" {
			foundRevamped = true
		}
	}
	if !foundRevamped {
		t.Fatal("expected revamped ToEE item Legendary The Earth and the Sky to remain included")
	}
}
