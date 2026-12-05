package rules

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

const (
	WarnDuplicateFiligree = "duplicate-filigree"
	WarnEmptyFiligree     = "empty-filigree-entry"
	WarnUnknownName       = "unknown-name"
	WarnUnmetFloor        = "unmet-floor"
)

type Buff struct {
	Stat      string
	BonusType string
	Value     float64
	RawType   string
	RawTarget string
	HasRaw    bool
}

type ItemRecord struct {
	Name       string
	File       string
	ML         int
	Slots      []string
	Buffs      []Buff
	Sets       []string
	Minor      bool
	IsRaid     bool
	IsRare     bool
	RareSource string
	Pack       *string
}

type AugmentRecord struct {
	Name             string
	Type             string
	Types            []string
	Buffs            []Buff
	Sets             []string
	SuppressSetBonus bool
	IsInline         bool
	IsRare           bool
	IsRaid           bool
	RareSource       string
	ML               int
}

type FiligreeRecord struct {
	Name     string
	BaseName string
	Set      string
	Sets     []string
	Buffs    []Buff
}

type BaselineBonus struct {
	Stat      string  `json:"stat"`
	BonusType string  `json:"bonus_type"`
	Value     float64 `json:"value"`
	Source    string  `json:"source,omitempty"`
}

type UnresolvedRef struct {
	Kind string
	Name string
	Slot string
}

type EquippedSlot struct {
	Slot string
	Item ItemRecord
}

type SlotBuff struct {
	Stat      string  `json:"stat"`
	Bonus     string  `json:"bonus"`
	Value     float64 `json:"value"`
	Status    string  `json:"status,omitempty"`
	RawType   string  `json:"rawType,omitempty"`
	RawTarget string  `json:"rawTarget,omitempty"`
}

type SlotItemInfo struct {
	Name       string     `json:"name"`
	File       string     `json:"file,omitempty"`
	ML         int        `json:"ml"`
	IsRaid     bool       `json:"is_raid"`
	IsRare     bool       `json:"is_rare,omitempty"`
	RareSource string     `json:"rare_source,omitempty"`
	Pack       *string    `json:"pack"`
	Minor      bool       `json:"minor"`
	Buffs      []SlotBuff `json:"buffs"`
}

type SlotAugment struct {
	Color            string     `json:"color"`
	Name             string     `json:"name"`
	Buffs            []SlotBuff `json:"buffs"`
	IsInline         bool       `json:"isInline,omitempty"`
	Sets             []string   `json:"sets,omitempty"`
	SuppressSetBonus bool       `json:"suppressSetBonus,omitempty"`
}

type SlotFiligree struct {
	Name  string     `json:"name"`
	Buffs []SlotBuff `json:"buffs"`
}

type SlotSetBonusContribution struct {
	Set    string     `json:"set"`
	Pieces int        `json:"pieces"`
	Buffs  []SlotBuff `json:"buffs"`
}

type SlotDetail struct {
	Location              string                     `json:"location"`
	Item                  SlotItemInfo               `json:"item"`
	Augments              []SlotAugment              `json:"augments"`
	Filigrees             []SlotFiligree             `json:"filigrees"`
	SetBonusContributions []SlotSetBonusContribution `json:"set_bonus_contributions"`
}

type EffectDetail struct {
	Stat       string  `json:"stat"`
	Value      float64 `json:"value"`
	BonusType  string  `json:"bonusType"`
	SourceName string  `json:"sourceName"`
	SourceKind string  `json:"sourceKind,omitempty"`
}

type GearsetWarning struct {
	Kind    string `json:"kind"`
	Slot    string `json:"slot,omitempty"`
	Message string `json:"message"`
}

type UnmetFloor struct {
	Stat      string  `json:"stat"`
	Required  float64 `json:"required"`
	Achieved  float64 `json:"achieved"`
	Shortfall float64 `json:"shortfall"`
}

type EvalTierReport struct {
	Stages         []interface{}          `json:"stages"`
	Consolidation  interface{}            `json:"consolidation"`
	Reconciliation map[string]interface{} `json:"reconciliation"`
	Degraded       bool                   `json:"degraded"`
	Notes          []string               `json:"notes"`
}

// AugmentAssignment is one color slot filled on a candidate item.
type AugmentAssignment struct {
	Color string `json:"color"`
	Name  string `json:"name"`
}

type EvalResult struct {
	Success             bool                   `json:"success"`
	ErrorMessage        string                 `json:"errorMessage,omitempty"`
	GearSet             map[string]string      `json:"gearSet"`
	RealizedStats       map[string]float64     `json:"realizedStats"`
	OtherStats          map[string]float64     `json:"otherStats"`
	ActiveSets           []string               `json:"activeSets"`
	EquivalentSetMembers map[string][]string    `json:"equivalentSetMembers,omitempty"`
	FreeAugmentSlots     map[string]int         `json:"freeAugmentSlots,omitempty"`
	Filigrees           map[string][]string    `json:"filigrees"`
	AllEffects          map[string][]string    `json:"allEffects"`
	AllEffectsDetail    []EffectDetail         `json:"allEffectsDetail"`
	Slots               map[string]SlotDetail  `json:"slots"`
	PriorityTiers       map[string]int         `json:"priorityTiers"`
	UnmetTier4          []string               `json:"unmetTier4"`
	UnmatchedPriorities []string               `json:"unmatchedPriorities,omitempty"`
	Warnings            []GearsetWarning       `json:"warnings"`
	TierReport          *EvalTierReport        `json:"tierReport"`
	TierScores          map[string]float64     `json:"tierScores"`
	UnmetFloors         []UnmetFloor           `json:"unmetFloors,omitempty"`
}

type contribKey struct {
	Stat      string
	BonusType string
}

type contribRow struct {
	Value      float64
	Origin     string
	SourceName string
}

func pyFloatStr(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	if v == math.Trunc(v) {
		return fmt.Sprintf("%.1f", v)
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

func collectContributions(
	equipped []EquippedSlot,
	augmentsBySlot map[string][]AugmentRecord,
	filWeapon []FiligreeRecord,
	filArtifact []FiligreeRecord,
	sets map[string]map[int][]Buff,
	baselines []BaselineBonus,
) (map[contribKey][]contribRow, []contribKey) {
	contrib := make(map[contribKey][]contribRow)
	var keyOrder []contribKey
	addRow := func(stat, bType string, val float64, origin, src string) {
		k := contribKey{Stat: stat, BonusType: NormBonus(bType)}
		if _, exists := contrib[k]; !exists {
			keyOrder = append(keyOrder, k)
		}
		contrib[k] = append(contrib[k], contribRow{Value: val, Origin: origin, SourceName: src})
	}

	for _, eq := range equipped {
		for _, b := range eq.Item.Buffs {
			if b.BonusType == WeaponBaseBonusType && eq.Slot != WeaponBaseSlot {
				continue
			}
			addRow(b.Stat, b.BonusType, b.Value, "item", eq.Item.Name)
		}
	}

	// Preserve deterministic slot iteration order matching Python dict insertion (sorted slots).
	slotKeys := make([]string, 0, len(augmentsBySlot))
	for s := range augmentsBySlot {
		slotKeys = append(slotKeys, s)
	}
	sort.Strings(slotKeys)
	for _, s := range slotKeys {
		for _, aug := range augmentsBySlot[s] {
			for _, b := range aug.Buffs {
				addRow(b.Stat, b.BonusType, b.Value, "augment", aug.Name)
			}
		}
	}

	for _, f := range filWeapon {
		for _, b := range f.Buffs {
			addRow(b.Stat, b.BonusType, b.Value, "filigree", f.Name)
		}
	}
	for _, f := range filArtifact {
		for _, b := range f.Buffs {
			addRow(b.Stat, b.BonusType, b.Value, "filigree", f.Name)
		}
	}

	for _, bb := range baselines {
		stat := strings.TrimSpace(bb.Stat)
		bt := NormBonus(bb.BonusType)
		if stat == "" || bt == "" || bb.Value == 0 {
			continue
		}
		src := strings.TrimSpace(bb.Source)
		label := "Build Baseline"
		if src != "" {
			label = fmt.Sprintf("Baseline (%s)", src)
		}
		addRow(stat, bt, bb.Value, "baseline", label)
	}

	suppressedSlots := make(map[string]bool)
	for s, augs := range augmentsBySlot {
		for _, a := range augs {
			if a.SuppressSetBonus {
				suppressedSlots[s] = true
				break
			}
		}
	}

	pieceCounts := make(map[string]int)
	for _, eq := range equipped {
		if suppressedSlots[eq.Slot] {
			continue
		}
		for _, k := range eq.Item.Sets {
			pieceCounts[k]++
		}
	}
	for _, s := range slotKeys {
		for _, aug := range augmentsBySlot[s] {
			for _, sn := range aug.Sets {
				pieceCounts[sn]++
			}
		}
	}
	for _, f := range filWeapon {
		if len(f.Sets) > 0 {
			for _, sn := range f.Sets {
				pieceCounts[sn]++
			}
		} else if f.Set != "" {
			pieceCounts[f.Set]++
		}
	}
	for _, f := range filArtifact {
		if len(f.Sets) > 0 {
			for _, sn := range f.Sets {
				pieceCounts[sn]++
			}
		} else if f.Set != "" {
			pieceCounts[f.Set]++
		}
	}

	setNames := make([]string, 0, len(sets))
	for k := range sets {
		setNames = append(setNames, k)
	}
	sort.Strings(setNames)
	for _, k := range setNames {
		pieces := pieceCounts[k]
		if pieces <= 0 {
			continue
		}
		tiers := sets[k]
		counts := make([]int, 0, len(tiers))
		for m := range tiers {
			counts = append(counts, m)
		}
		sort.Ints(counts)
		for _, m := range counts {
			if pieces >= m {
				for _, b := range tiers[m] {
					addRow(b.Stat, b.BonusType, b.Value, "set", fmt.Sprintf("%s (%d Piece)", k, m))
				}
			}
		}
	}

	return contrib, keyOrder
}

func resolveTotals(contrib map[contribKey][]contribRow, keyOrder []contribKey) (map[string]float64, []string) {
	totals := make(map[string]float64)
	var statOrder []string
	seenStat := make(map[string]bool)
	for _, k := range keyOrder {
		rows := contrib[k]
		if len(rows) == 0 {
			continue
		}
		var contribVal float64
		if IsStacking(k.BonusType) {
			for _, r := range rows {
				contribVal += r.Value
			}
		} else {
			best := rows[0].Value
			for _, r := range rows[1:] {
				if r.Value > best {
					best = r.Value
				}
			}
			contribVal = best
		}
		if !seenStat[k.Stat] {
			seenStat[k.Stat] = true
			statOrder = append(statOrder, k.Stat)
		}
		totals[k.Stat] += contribVal
	}
	return totals, statOrder
}

type activeSetTier struct {
	Name   string
	Pieces int
}

func activeSetTiers(
	equipped []EquippedSlot,
	augmentsBySlot map[string][]AugmentRecord,
	filWeapon []FiligreeRecord,
	filArtifact []FiligreeRecord,
	sets map[string]map[int][]Buff,
) []activeSetTier {
	suppressedSlots := make(map[string]bool)
	pieceCounts := make(map[string]int)

	for s, augs := range augmentsBySlot {
		for _, a := range augs {
			if a.SuppressSetBonus {
				suppressedSlots[s] = true
			}
			for _, sn := range a.Sets {
				pieceCounts[sn]++
			}
		}
	}
	for _, eq := range equipped {
		if suppressedSlots[eq.Slot] {
			continue
		}
		for _, k := range eq.Item.Sets {
			pieceCounts[k]++
		}
	}
	for _, f := range filWeapon {
		if len(f.Sets) > 0 {
			for _, sn := range f.Sets {
				pieceCounts[sn]++
			}
		} else if f.Set != "" {
			pieceCounts[f.Set]++
		}
	}
	for _, f := range filArtifact {
		if len(f.Sets) > 0 {
			for _, sn := range f.Sets {
				pieceCounts[sn]++
			}
		} else if f.Set != "" {
			pieceCounts[f.Set]++
		}
	}

	setNames := make([]string, 0, len(sets))
	for name := range sets {
		setNames = append(setNames, name)
	}
	sort.Strings(setNames)

	var active []activeSetTier
	for _, name := range setNames {
		pieces := pieceCounts[name]
		tiers := sets[name]
		counts := make([]int, 0, len(tiers))
		for c := range tiers {
			counts = append(counts, c)
		}
		sort.Ints(counts)
		for _, c := range counts {
			if pieces >= c {
				active = append(active, activeSetTier{Name: name, Pieces: c})
			}
		}
	}
	return active
}

func ValidatePhysicalRules(
	filWeapon []FiligreeRecord,
	filArtifact []FiligreeRecord,
	unresolved []UnresolvedRef,
) []GearsetWarning {
	warnings := make([]GearsetWarning, 0)
	checkBucket := func(bucket string, entries []FiligreeRecord) {
		blanks := 0
		counts := make(map[string]int)
		for _, f := range entries {
			if strings.TrimSpace(f.Name) == "" {
				blanks++
			} else {
				counts[f.Name]++
			}
		}
		if blanks > 0 {
			warnings = append(warnings, GearsetWarning{
				Kind:    WarnEmptyFiligree,
				Slot:    bucket,
				Message: fmt.Sprintf("%d empty filigree slot(s) in the %s bucket.", blanks, bucket),
			})
		}
		names := make([]string, 0, len(counts))
		for n := range counts {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			if counts[n] > 1 {
				warnings = append(warnings, GearsetWarning{
					Kind:    WarnDuplicateFiligree,
					Slot:    bucket,
					Message: fmt.Sprintf("'%s' is slotted %d times in the %s bucket; the game allows each filigree once.", n, counts[n], bucket),
				})
			}
		}
	}
	checkBucket("weapon", filWeapon)
	checkBucket("artifact", filArtifact)

	for _, u := range unresolved {
		warnings = append(warnings, GearsetWarning{
			Kind:    WarnUnknownName,
			Slot:    u.Slot,
			Message: fmt.Sprintf("'%s' is not in the catalog and contributed nothing.", u.Name),
		})
	}
	return warnings
}

func toSlotBuffs(buffs []Buff) []SlotBuff {
	out := make([]SlotBuff, 0, len(buffs))
	for _, b := range buffs {
		out = append(out, SlotBuff{
			Stat:  b.Stat,
			Bonus: b.BonusType,
			Value: b.Value,
		})
	}
	return out
}

func EvaluateGearset(
	equipped []EquippedSlot,
	augmentsBySlot map[string][]AugmentRecord,
	filWeapon []FiligreeRecord,
	filArtifact []FiligreeRecord,
	sets map[string]map[int][]Buff,
	entries []PriorityEntry,
	unresolved []UnresolvedRef,
	baselines []BaselineBonus,
) EvalResult {
	contrib, keyOrder := collectContributions(equipped, augmentsBySlot, filWeapon, filArtifact, sets, baselines)
	totals, statOrder := resolveTotals(contrib, keyOrder)

	realized := make(map[string]float64)
	claimedKeys := make(map[string]bool)
	for _, entry := range entries {
		base := entry.Stat
		if _, exists := realized[base]; exists {
			continue
		}
		var total float64
		for _, stat := range statOrder {
			if strings.EqualFold(stat, base) {
				total += totals[stat]
				claimedKeys[stat] = true
			}
		}
		if total > 0 {
			realized[base] = total
		}
	}

	other := make(map[string]float64)
	for _, stat := range statOrder {
		if !claimedKeys[stat] && totals[stat] != 0 {
			other[stat] = totals[stat]
		}
	}

	allEffects := make(map[string][]string)
	allEffectsDetail := make([]EffectDetail, 0)
	for _, k := range keyOrder {
		rows := contrib[k]
		if len(rows) == 0 {
			continue
		}
		var reaching []contribRow
		if IsStacking(k.BonusType) {
			reaching = rows
		} else {
			best := rows[0].Value
			for _, r := range rows[1:] {
				if r.Value > best {
					best = r.Value
				}
			}
			for _, r := range rows {
				if r.Value == best {
					reaching = append(reaching, r)
				}
			}
		}
		for _, r := range reaching {
			allEffects[k.Stat] = append(allEffects[k.Stat], fmt.Sprintf("%s %s (%s)", pyFloatStr(r.Value), k.BonusType, r.SourceName))
			allEffectsDetail = append(allEffectsDetail, EffectDetail{
				Stat:       k.Stat,
				Value:      r.Value,
				BonusType:  k.BonusType,
				SourceName: r.SourceName,
				SourceKind: r.Origin,
			})
		}
	}

	activeTiers := activeSetTiers(equipped, augmentsBySlot, filWeapon, filArtifact, sets)
	activeSets := make([]string, 0, len(activeTiers))
	activeLookup := make(map[string][]int)
	for _, t := range activeTiers {
		activeSets = append(activeSets, fmt.Sprintf("%s (%d-piece)", t.Name, t.Pieces))
		activeLookup[t.Name] = append(activeLookup[t.Name], t.Pieces)
	}

	bestNonStack := make(map[contribKey]float64)
	for _, k := range keyOrder {
		if !IsStacking(k.BonusType) {
			rows := contrib[k]
			if len(rows) == 0 {
				continue
			}
			best := rows[0].Value
			for _, r := range rows[1:] {
				if r.Value > best {
					best = r.Value
				}
			}
			bestNonStack[k] = best
		}
	}

	equippedSimple := make(map[string]string, len(equipped))
	slotsOut := make(map[string]SlotDetail, len(equipped))
	for _, eq := range equipped {
		equippedSimple[eq.Slot] = eq.Item.Name
		slotAugs := augmentsBySlot[eq.Slot]
		slotSuppressed := false
		for _, a := range slotAugs {
			if a.SuppressSetBonus {
				slotSuppressed = true
				break
			}
		}
		var setSources []string
		if !slotSuppressed {
			setSources = append(setSources, eq.Item.Sets...)
		}
		for _, a := range slotAugs {
			setSources = append(setSources, a.Sets...)
		}
		slotSets := make([]SlotSetBonusContribution, 0)
		for _, sName := range dedupStrings(setSources) {
			for _, cnt := range activeLookup[sName] {
				slotSets = append(slotSets, SlotSetBonusContribution{
					Set:    sName,
					Pieces: cnt,
					Buffs:  toSlotBuffs(sets[sName][cnt]),
				})
			}
		}

		slotFils := make([]SlotFiligree, 0)
		if eq.Slot == "Weapon1" || eq.Slot == "Weapon2" {
			for _, f := range filWeapon {
				slotFils = append(slotFils, SlotFiligree{Name: f.Name, Buffs: toSlotBuffs(f.Buffs)})
			}
		} else if eq.Item.Minor {
			for _, f := range filArtifact {
				slotFils = append(slotFils, SlotFiligree{Name: f.Name, Buffs: toSlotBuffs(f.Buffs)})
			}
		}

		itemBuffsOut := make([]SlotBuff, 0, len(eq.Item.Buffs))
		for _, b := range eq.Item.Buffs {
			nb := NormBonus(b.BonusType)
			status := "superseded"
			if b.BonusType == WeaponBaseBonusType && eq.Slot != WeaponBaseSlot {
				status = "superseded"
			} else if IsStacking(nb) {
				status = "counted"
			} else {
				bestVal := bestNonStack[contribKey{Stat: b.Stat, BonusType: nb}]
				if bestVal > 0 && math.Abs(b.Value-bestVal) < 1e-9 {
					status = "counted"
				}
			}
			sb := SlotBuff{
				Stat:   b.Stat,
				Bonus:  b.BonusType,
				Value:  b.Value,
				Status: status,
			}
			if b.HasRaw {
				sb.RawType = b.RawType
				sb.RawTarget = b.RawTarget
			}
			itemBuffsOut = append(itemBuffsOut, sb)
		}

		augDetailsOut := make([]SlotAugment, 0, len(slotAugs))
		for _, a := range slotAugs {
			augDetailsOut = append(augDetailsOut, SlotAugment{
				Color:            a.Type,
				Name:             a.Name,
				Buffs:            toSlotBuffs(a.Buffs),
				IsInline:         a.IsInline,
				Sets:             append([]string(nil), a.Sets...),
				SuppressSetBonus: a.SuppressSetBonus,
			})
		}

		slotsOut[eq.Slot] = SlotDetail{
			Location: eq.Slot,
			Item: SlotItemInfo{
				Name:   eq.Item.Name,
				File:   eq.Item.File,
				ML:     eq.Item.ML,
				IsRaid:     eq.Item.IsRaid,
				IsRare:     eq.Item.IsRare,
				RareSource: eq.Item.RareSource,
				Pack:       eq.Item.Pack,
				Minor:  eq.Item.Minor,
				Buffs:  itemBuffsOut,
			},
			Augments:              augDetailsOut,
			Filigrees:             slotFils,
			SetBonusContributions: slotSets,
		}
	}

	unmetTier4Map := make(map[string]bool)
	priorityTiers := make(map[string]int, len(entries))
	for _, entry := range entries {
		priorityTiers[entry.Stat] = entry.Tier
		if entry.Tier == 4 {
			if _, ok := realized[entry.Stat]; !ok {
				unmetTier4Map[entry.Stat] = true
			}
		}
	}
	unmetTier4 := make([]string, 0, len(unmetTier4Map))
	for st := range unmetTier4Map {
		unmetTier4 = append(unmetTier4, st)
	}
	sort.Strings(unmetTier4)

	warningsOut := ValidatePhysicalRules(filWeapon, filArtifact, unresolved)
	var unmetFloors []UnmetFloor
	for _, entry := range entries {
		if entry.MinFloor == nil || *entry.MinFloor <= 0 {
			continue
		}
		req := float64(*entry.MinFloor)
		achieved := realized[entry.Stat]
		if achieved+1e-6 < req {
			shortfall := math.Round((req-achieved)*10000) / 10000
			unmetFloors = append(unmetFloors, UnmetFloor{
				Stat:      entry.Stat,
				Required:  req,
				Achieved:  achieved,
				Shortfall: shortfall,
			})
			warningsOut = append(warningsOut, GearsetWarning{
				Kind:    WarnUnmetFloor,
				Slot:    "",
				Message: fmt.Sprintf("Priority '%s' achieved %g, below requested min floor %g (short by %g).", entry.Stat, achieved, req, shortfall),
			})
		}
	}

	wFilNames := make([]string, 0, len(filWeapon))
	for _, f := range filWeapon {
		wFilNames = append(wFilNames, f.Name)
	}
	aFilNames := make([]string, 0, len(filArtifact))
	for _, f := range filArtifact {
		aFilNames = append(aFilNames, f.Name)
	}

	return EvalResult{
		Success:          true,
		GearSet:          equippedSimple,
		RealizedStats:    realized,
		OtherStats:       other,
		ActiveSets:       activeSets,
		Filigrees:        map[string][]string{"weapon": wFilNames, "artifact": aFilNames},
		AllEffects:       allEffects,
		AllEffectsDetail: allEffectsDetail,
		Slots:            slotsOut,
		PriorityTiers:    priorityTiers,
		UnmetTier4:       unmetTier4,
		Warnings:         warningsOut,
		TierReport: &EvalTierReport{
			Stages:         []interface{}{},
			Consolidation:  nil,
			Reconciliation: map[string]interface{}{"status": "optimal"},
			Degraded:       false,
			Notes:          []string{},
		},
		TierScores:  map[string]float64{},
		UnmetFloors: unmetFloors,
	}
}
