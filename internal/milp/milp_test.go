package milp

import (
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"goGearset/internal/rules"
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

func TestNativeGoMILP_ForceSpellCritChance(t *testing.T) {
	db := openBundledCatalogForTest(t)
	req := SolveRequest{
		MaxLevel:    34,
		BuildType:   "Caster",
		WeaponStyle: "Dual Caster",
		StatPriorities: []rules.PriorityInput{
			{Stat: "Force Spell Crit Chance", Tier: 1},
		},
		EnableSetAugments:    true,
		EnableInlineAugments: true,
		MaxSearchTime:        20,
	}
	ev, rep, err := RunOptimization(db, req)
	if err != nil {
		t.Fatalf("RunOptimization error: %v", err)
	}
	if rep.Failed {
		t.Fatalf("solve failed: %s", rep.Reason)
	}
	got := ev.RealizedStats["Force Spell Crit Chance"]
	// Equipment (22-24%) + Artifact (6%) + Insightful (5%) + Exceptional (5%) >= 35
	if got < 35 {
		t.Fatalf("expected Force Spell Crit Chance >= 35 (Equipment + Artifact + Insightful + Exceptional), got %.1f (effects=%v)",
			got, ev.AllEffects["Force Spell Crit Chance"])
	}
	t.Logf("Force Spell Crit Chance = %.1f, activeSets=%v, equiv=%v", got, ev.ActiveSets, ev.EquivalentSetMembers)
}

func TestNativeGoMILP_AnyWeaponProcAndDebuff(t *testing.T) {
	db := openBundledCatalogForTest(t)
	req := SolveRequest{
		MaxLevel:    34,
		BuildType:   "Melee",
		WeaponStyle: "Two Weapon Fighting",
		StatPriorities: []rules.PriorityInput{
			{Stat: "any weapon proc", Tier: 1},
			{Stat: "any debuff", Tier: 1, SubSelections: []string{"legendary salt", "legendary dust"}},
		},
		EnableSetAugments:    true,
		EnableInlineAugments: true,
		MaxSearchTime:        20,
	}
	ev, rep, err := RunOptimization(db, req)
	if err != nil {
		t.Fatalf("RunOptimization error: %v", err)
	}
	if rep.Failed {
		t.Fatalf("solve failed: %s", rep.Reason)
	}
	if ev.RealizedStats["any weapon proc"] < 1 {
		t.Fatalf("expected any weapon proc >= 1, got %v", ev.RealizedStats)
	}
	if ev.RealizedStats["any debuff"] < 1 {
		t.Fatalf("expected any debuff (salt/dust) >= 1, got %v", ev.RealizedStats)
	}
}

func TestNativeGoMILP_EquivalenceRange(t *testing.T) {
	items := []rules.SolveItem{
		{
			ItemRecord: rules.ItemRecord{
				Name: "Helm7", Slots: []string{"Helmet"}, ML: 30,
				Buffs: []rules.Buff{{Stat: "strength", BonusType: "Insightful", Value: 7}},
			},
		},
		{
			ItemRecord: rules.ItemRecord{
				Name: "Helm5AndCon", Slots: []string{"Helmet"}, ML: 30,
				Buffs: []rules.Buff{
					{Stat: "strength", BonusType: "Insightful", Value: 5},
					{Stat: "constitution", BonusType: "Insightful", Value: 7},
				},
			},
		},
	}
	entries := []rules.PriorityEntry{
		{Stat: "strength", Tier: 1, Order: 0},
		{Stat: "constitution", Tier: 2, Order: 0},
	}
	m, err := BuildModel(CreateModelOptions{
		Items:         items,
		Entries:       entries,
		RequiredSlots: []string{"Helmet"},
		BonusEquivalenceRules: []rules.BonusEquivalenceRule{
			{Stat: "strength", BonusType: "Insightful", MinVal: 5, MaxVal: 7},
		},
	})
	if err != nil {
		t.Fatalf("BuildModel: %v", err)
	}
	out, err := SolveTiered(m, 10)
	if err != nil || out.Report.Failed {
		t.Fatalf("SolveTiered failed: err=%v rep=%+v", err, out.Report)
	}
	ev := BuildEvalResult(m, out.Sol, out.Report)
	if ev.GearSet["Helmet"] != "Helm5AndCon" {
		t.Fatalf("expected Helm5AndCon (trading 7->5 Insightful STR for +7 CON), got %v", ev.GearSet["Helmet"])
	}
	if ev.RealizedStats["strength"] != 5 || ev.RealizedStats["constitution"] != 7 {
		t.Fatalf("expected true realized stats STR=5, CON=7, got %v", ev.RealizedStats)
	}
}

func TestNativeGoMILP_PerPointWeightsAndParity(t *testing.T) {
	// 2 CON (weight 26/pt => 52) > 50 False Life (weight 1/pt => 50)
	// BaseScore=1 on CON => +2 CON moves 1->3 (still 1 even pair? Wait: 1->3 is 1 pair; +3 moves 1->4 = 2 pairs).
	items := []rules.SolveItem{
		{
			ItemRecord: rules.ItemRecord{
				Name: "BeltFalseLife", Slots: []string{"Belt"}, ML: 30,
				Buffs: []rules.Buff{{Stat: "false life", BonusType: "Enhancement", Value: 50}},
			},
		},
		{
			ItemRecord: rules.ItemRecord{
				Name: "BeltCon2", Slots: []string{"Belt"}, ML: 30,
				Buffs: []rules.Buff{{Stat: "constitution", BonusType: "Enhancement", Value: 2}},
			},
		},
	}
	wCon := 26.0
	wFL := 1.0
	entries := []rules.PriorityEntry{
		{Stat: "constitution", Tier: 1, Order: 0, Weight: &wCon, WeightUnit: "per_point"},
		{Stat: "false life", Tier: 1, Order: 1, Weight: &wFL, WeightUnit: "per_point"},
	}
	m, err := BuildModel(CreateModelOptions{
		Items:         items,
		Entries:       entries,
		RequiredSlots: []string{"Belt"},
	})
	if err != nil {
		t.Fatalf("BuildModel: %v", err)
	}
	out, err := SolveTiered(m, 10)
	if err != nil || out.Report.Failed {
		t.Fatalf("SolveTiered failed: err=%v rep=%+v", err, out.Report)
	}
	ev := BuildEvalResult(m, out.Sol, out.Report)
	if ev.GearSet["Belt"] != "BeltCon2" {
		t.Fatalf("expected BeltCon2 (52 > 50), got %v", ev.GearSet["Belt"])
	}

	// Now test Even Parity with BaseScore = 1 (odd):
	// +2 CON -> 3 (1 pair = +2 effective), +1 CON -> 2 (1 pair = +2 effective), so +1 CON + 50 False Life beats +2 CON!
	baseOdd := 1
	itemsParity := []rules.SolveItem{
		{
			ItemRecord: rules.ItemRecord{
				Name: "BeltCon2", Slots: []string{"Belt"}, ML: 30,
				Buffs: []rules.Buff{{Stat: "constitution", BonusType: "Enhancement", Value: 2}},
			},
		},
		{
			ItemRecord: rules.ItemRecord{
				Name: "BeltCon1FL", Slots: []string{"Belt"}, ML: 30,
				Buffs: []rules.Buff{
					{Stat: "constitution", BonusType: "Enhancement", Value: 1},
					{Stat: "false life", BonusType: "Enhancement", Value: 10},
				},
			},
		},
	}
	entriesParity := []rules.PriorityEntry{
		{Stat: "constitution", Tier: 1, Order: 0, Weight: &wCon, WeightUnit: "per_point", Parity: "even", BaseScore: &baseOdd},
		{Stat: "false life", Tier: 1, Order: 1, Weight: &wFL, WeightUnit: "per_point"},
	}
	m2, err := BuildModel(CreateModelOptions{
		Items:         itemsParity,
		Entries:       entriesParity,
		RequiredSlots: []string{"Belt"},
	})
	if err != nil {
		t.Fatalf("BuildModel parity: %v", err)
	}
	out2, err := SolveTiered(m2, 10)
	if err != nil || out2.Report.Failed {
		t.Fatalf("SolveTiered parity failed: err=%v rep=%+v", err, out2.Report)
	}
	ev2 := BuildEvalResult(m2, out2.Sol, out2.Report)
	if ev2.GearSet["Belt"] != "BeltCon1FL" {
		t.Fatalf("expected BeltCon1FL (base 1 + 1 = 2 even, plus 10 FL > wasted odd point), got %v", ev2.GearSet["Belt"])
	}
}

func TestNativeGoMILP_TierSlackAndReservedAugments(t *testing.T) {
	items := []rules.SolveItem{
		{
			ItemRecord: rules.ItemRecord{
				Name: "HelmMaxStr", Slots: []string{"Helmet"}, ML: 30,
				Buffs: []rules.Buff{{Stat: "strength", BonusType: "Enhancement", Value: 15}},
			},
		},
		{
			ItemRecord: rules.ItemRecord{
				Name: "HelmFlexStr", Slots: []string{"Helmet"}, ML: 30,
				Buffs: []rules.Buff{
					{Stat: "strength", BonusType: "Enhancement", Value: 14},
					{Stat: "prr", BonusType: "Enhancement", Value: 35},
				},
			},
			Augments: []string{"Green", "Colorless"},
		},
	}
	entries := []rules.PriorityEntry{
		{Stat: "strength", Tier: 1, Order: 0},
		{Stat: "prr", Tier: 2, Order: 0},
	}
	// 1) TierSlacks: 10% slack on Tier 1 allows 15 -> 14 STR to gain +35 PRR in Tier 2.
	m1, err := BuildModel(CreateModelOptions{
		Items:         items,
		Entries:       entries,
		RequiredSlots: []string{"Helmet"},
		TierSlacks:    map[int]float64{1: 0.10},
	})
	if err != nil {
		t.Fatalf("BuildModel slack: %v", err)
	}
	out1, err := SolveTiered(m1, 10)
	if err != nil || out1.Report.Failed {
		t.Fatalf("SolveTiered slack failed: err=%v rep=%+v", err, out1.Report)
	}
	ev1 := BuildEvalResult(m1, out1.Sol, out1.Report)
	if ev1.GearSet["Helmet"] != "HelmFlexStr" {
		t.Fatalf("expected HelmFlexStr with 10%% Tier 1 slack, got %v", ev1.GearSet["Helmet"])
	}

	// 2) ReservedAugmentSlots: even with 0 slack, requiring Green+Colorless forces HelmFlexStr.
	m2, err := BuildModel(CreateModelOptions{
		Items:                items,
		Entries:              entries,
		RequiredSlots:        []string{"Helmet"},
		ReservedAugmentSlots: map[string]int{"Green": 1, "Colorless": 1},
	})
	if err != nil {
		t.Fatalf("BuildModel reserved: %v", err)
	}
	out2, err := SolveTiered(m2, 10)
	if err != nil || out2.Report.Failed {
		t.Fatalf("SolveTiered reserved failed: err=%v rep=%+v", err, out2.Report)
	}
	ev2 := BuildEvalResult(m2, out2.Sol, out2.Report)
	if ev2.GearSet["Helmet"] != "HelmFlexStr" {
		t.Fatalf("expected HelmFlexStr with reserved sockets, got %v", ev2.GearSet["Helmet"])
	}
	if ev2.FreeAugmentSlots["Green"] != 1 || ev2.FreeAugmentSlots["Colorless"] != 1 {
		t.Fatalf("expected FreeAugmentSlots {Green:1, Colorless:1}, got %+v", ev2.FreeAugmentSlots)
	}
}

func TestNativeGoMILP_RaidMementoCountsAgainstRaidLimit(t *testing.T) {
	limZero := 0
	if !ResolveExcludeRaidAugments(&limZero, "auto") {
		t.Fatal("expected auto policy to exclude raid augments when raid_item_limit == 0")
	}
	if ResolveExcludeRaidAugments(&limZero, "allow") {
		t.Fatal("expected allow policy to override raid augment exclusion at raid_item_limit == 0")
	}
	limTwo := 2
	if !ResolveExcludeRaidAugments(&limTwo, "exclude") {
		t.Fatal("expected exclude policy to exclude raid augments even when raid_item_limit > 0")
	}

	items := []rules.SolveItem{
		{
			ItemRecord: rules.ItemRecord{
				Name:   "BaseHelm",
				ML:     34,
				Slots:  []string{"Helmet"},
				IsRaid: false,
			},
			Augments: []string{"Woeful Slot (Accessory)"},
		},
	}
	augs := []rules.AugmentRecord{
		{
			Name:       "Woeful Resistance (Legendary)",
			Type:       "Woeful Slot (Accessory)",
			Types:      []string{"Woeful Slot (Accessory)"},
			ML:         34,
			IsRaid:     true,
			RareSource: "raid_memento",
			Buffs:      []rules.Buff{{Stat: "strength", BonusType: "Enhancement", Value: 10}},
		},
		{
			Name:       "Normal Woeful",
			Type:       "Woeful Slot (Accessory)",
			Types:      []string{"Woeful Slot (Accessory)"},
			ML:         34,
			IsRaid:     false,
			Buffs:      []rules.Buff{{Stat: "strength", BonusType: "Enhancement", Value: 5}},
		},
	}
	entries := []rules.PriorityEntry{{Stat: "strength", Tier: 1}}

	// With RaidItemLimit = 0 and policy = "auto", raid_memento augment cannot be slotted.
	m1, err := BuildModel(CreateModelOptions{
		Items:             items,
		Augments:          augs,
		Entries:           entries,
		RequiredSlots:     []string{"Helmet"},
		RaidItemLimit:     &limZero,
		RaidAugmentPolicy: "auto",
	})
	if err != nil {
		t.Fatalf("BuildModel auto: %v", err)
	}
	out1, err := SolveTiered(m1, 10)
	if err != nil || out1.Report.Failed {
		t.Fatalf("SolveTiered auto failed: err=%v rep=%+v", err, out1.Report)
	}
	ev1 := BuildEvalResult(m1, out1.Sol, out1.Report)
	if got := ev1.RealizedStats["strength"]; got != 5 {
		t.Fatalf("expected Normal Woeful (5 str) under RaidItemLimit=0, got %v", got)
	}

	// With RaidItemLimit = 1, raid_memento augment IS allowed and grants 10 str.
	limOne := 1
	m2, err := BuildModel(CreateModelOptions{
		Items:             items,
		Augments:          augs,
		Entries:           entries,
		RequiredSlots:     []string{"Helmet"},
		RaidItemLimit:     &limOne,
		RaidAugmentPolicy: "auto",
	})
	if err != nil {
		t.Fatalf("BuildModel limOne: %v", err)
	}
	out2, err := SolveTiered(m2, 10)
	if err != nil || out2.Report.Failed {
		t.Fatalf("SolveTiered limOne failed: err=%v rep=%+v", err, out2.Report)
	}
	ev2 := BuildEvalResult(m2, out2.Sol, out2.Report)
	if got := ev2.RealizedStats["strength"]; got != 10 {
		t.Fatalf("expected Woeful Resistance (10 str) under RaidItemLimit=1, got %v", got)
	}
}

func TestSoulforgeRaidAugmentsCountAgainstRaidItemLimit(t *testing.T) {
	items := []rules.SolveItem{
		{
			ItemRecord: rules.ItemRecord{
				Name:   "Raid Helm",
				Slots:  []string{"Helmet"},
				ML:     34,
				IsRaid: true,
			},
			Augments: []string{"Colorless"},
		},
		{
			ItemRecord: rules.ItemRecord{
				Name:   "Quest Helm",
				Slots:  []string{"Helmet"},
				ML:     34,
				IsRaid: false,
			},
			Augments: []string{"Colorless"},
		},
		{
			ItemRecord: rules.ItemRecord{
				Name:   "Quest Boots",
				Slots:  []string{"Boots"},
				ML:     34,
				IsRaid: false,
			},
			Augments: []string{"Colorless"},
		},
		{
			ItemRecord: rules.ItemRecord{
				Name:   "Quest Cloak",
				Slots:  []string{"Cloak"},
				ML:     34,
				IsRaid: false,
			},
			Augments: []string{"Colorless"},
		},
	}
	sets := map[string]map[int][]rules.Buff{
		"Dusk Raider": {
			3: {{Stat: "melee power", BonusType: "Artifact", Value: 15}},
		},
	}
	augs := []rules.AugmentRecord{
		{
			Name:             "Dusk Raider",
			Type:             "Colorless",
			Types:            []string{"Colorless"},
			ML:               30,
			IsRaid:           true,
			RareSource:       "raid_augment",
			Sets:             []string{"Dusk Raider"},
			SuppressSetBonus: true,
		},
		{
			Name:   "Normal Colorless",
			Type:   "Colorless",
			Types:  []string{"Colorless"},
			ML:     30,
			IsRaid: false,
			Buffs:  []rules.Buff{{Stat: "melee power", BonusType: "Artifact", Value: 2}},
		},
	}
	entries := []rules.PriorityEntry{{Stat: "melee power", Tier: 1}}

	// With EnableSetAugments=true, Dusk Raider goes into qAug (class2SuppressAugs).
	// RaidItemLimit = 2 cannot afford 3 copies of Dusk Raider (3 > 2), so it falls back to Normal Colorless.
	limTwo := 2
	m, err := BuildModel(CreateModelOptions{
		Items:             items,
		Sets:              sets,
		Augments:          augs,
		Entries:           entries,
		RequiredSlots:     []string{"Helmet", "Boots", "Cloak"},
		RaidItemLimit:     &limTwo,
		RaidAugmentPolicy: "auto",
		EnableSetAugments: true,
	})
	if err != nil {
		t.Fatalf("BuildModel: %v", err)
	}
	out, err := SolveTiered(m, 10)
	if err != nil || out.Report.Failed {
		t.Fatalf("SolveTiered failed: err=%v rep=%+v", err, out.Report)
	}
	ev := BuildEvalResult(m, out.Sol, out.Report)
	if got := ev.RealizedStats["melee power"]; got != 2 {
		t.Fatalf("expected Normal Colorless (2 MP) because 3x Dusk Raider exceeds RaidItemLimit=2, got %v", got)
	}

	// With RaidItemLimit = 3, 3x Dusk Raider fits (with Quest Helm, not Raid Helm) and grants 15 MP.
	limThree := 3
	m3, err := BuildModel(CreateModelOptions{
		Items:             items,
		Sets:              sets,
		Augments:          augs,
		Entries:           entries,
		RequiredSlots:     []string{"Helmet", "Boots", "Cloak"},
		RaidItemLimit:     &limThree,
		RaidAugmentPolicy: "auto",
		EnableSetAugments: true,
	})
	if err != nil {
		t.Fatalf("BuildModel limThree: %v", err)
	}
	out3, err := SolveTiered(m3, 10)
	if err != nil || out3.Report.Failed {
		t.Fatalf("SolveTiered limThree failed: err=%v rep=%+v", err, out3.Report)
	}
	ev3 := BuildEvalResult(m3, out3.Sol, out3.Report)
	if ev3.GearSet["Helmet"] != "Quest Helm" {
		t.Fatalf("expected Quest Helm so 3x Dusk Raider fits within RaidItemLimit=3, got %q", ev3.GearSet["Helmet"])
	}
	if got := ev3.RealizedStats["melee power"]; got != 15 {
		t.Fatalf("expected 15 melee power from Dusk Raider under RaidItemLimit=3, got %v", got)
	}
}

func TestResolveWeaponLists_StickAndShield(t *testing.T) {
	w1, w2, reqW2, w1Elig, _ := ResolveWeaponLists(SolveRequest{
		BuildType:   "Caster",
		WeaponStyle: "Stick and Shield",
	})
	if !reqW2 {
		t.Fatal("expected Stick and Shield to require Weapon2")
	}
	if len(w1) == 0 || len(w1Elig) == 0 {
		t.Fatal("expected non-empty 1H caster weapon list")
	}
	wantShields := map[string]bool{
		"buckler": true, "small shield": true, "large shield": true, "tower shield": true,
	}
	if len(w2) != len(wantShields) {
		t.Fatalf("expected %d shield types in w2, got %v", len(wantShields), w2)
	}
	for _, s := range w2 {
		if !wantShields[s] {
			t.Fatalf("unexpected w2 type %q in Stick and Shield", s)
		}
	}
}
