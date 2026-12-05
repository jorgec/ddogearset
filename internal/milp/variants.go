package milp

import (
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"time"

	"goGearset/internal/rules"
)

// SwapRequest mirrors main.SwapSetPayload.
type SwapRequest struct {
	SolveRequest
	BaseEquipped     map[string]string `json:"base_equipped"`
	SwapSlots        []string          `json:"swap_slots,omitempty"`
	MaxSwappedSlots  int               `json:"max_swapped_slots,omitempty"`
	PreserveCoreSets bool              `json:"preserve_core_sets"`
}

// LadderRequest mirrors main.LevelingLadderPayload.
type LadderRequest struct {
	SolveRequest
	LadderBreakpoints  []int `json:"ladder_breakpoints"`
	PreferCarryForward bool  `json:"prefer_carry_forward"`
}

// LadderMilestoneOut mirrors main.LadderMilestone.
type LadderMilestoneOut struct {
	Level             int               `json:"level"`
	Success           bool              `json:"success"`
	ErrorMessage      string            `json:"errorMessage,omitempty"`
	Result            *rules.EvalResult `json:"result,omitempty"`
	CarryForwardSlots []string          `json:"carryForwardSlots"`
	NewSlots          []string          `json:"newSlots"`
	CarriedCount      int               `json:"carriedCount"`
	TotalSlots        int               `json:"totalSlots"`
}

// LadderStatRowOut mirrors main.LadderStatRow.
type LadderStatRowOut struct {
	Stat   string             `json:"stat"`
	Tier   int                `json:"tier"`
	Values map[string]float64 `json:"values"`
}

// LadderFarmingItemOut mirrors main.LadderFarmingItem.
type LadderFarmingItemOut struct {
	Name       string  `json:"name"`
	Slot       string  `json:"slot"`
	ML         int     `json:"ml"`
	Pack       *string `json:"pack,omitempty"`
	IsRaid     bool    `json:"isRaid"`
	IsRare     bool    `json:"isRare,omitempty"`
	RareSource string  `json:"rareSource,omitempty"`
	FirstLevel int     `json:"firstLevel"`
	LastLevel  int     `json:"lastLevel"`
	Levels     []int   `json:"levels"`
}

// LadderPackSummaryOut mirrors main.LadderPackSummary.
type LadderPackSummaryOut struct {
	Pack      string `json:"pack"`
	ItemCount int    `json:"itemCount"`
	RaidCount int    `json:"raidCount"`
}

// LadderFarmingSummaryOut mirrors main.LadderFarmingSummary.
type LadderFarmingSummaryOut struct {
	Items                   []LadderFarmingItemOut `json:"items"`
	Packs                   []LadderPackSummaryOut `json:"packs"`
	TotalUniqueItems        int                    `json:"totalUniqueItems"`
	TotalRaidItems          int                    `json:"totalRaidItems"`
	TotalCarriedTransitions int                    `json:"totalCarriedTransitions"`
}

// LadderResultOut mirrors main.LevelingLadderResult.
type LadderResultOut struct {
	Success            bool                     `json:"success"`
	ErrorMessage       string                   `json:"errorMessage,omitempty"`
	TimeTaken          float64                  `json:"timeTaken"`
	Breakpoints        []int                    `json:"breakpoints"`
	PreferCarryForward bool                     `json:"preferCarryForward"`
	Milestones         []LadderMilestoneOut     `json:"milestones"`
	StatProgression    []LadderStatRowOut       `json:"statProgression"`
	FarmingSummary     *LadderFarmingSummaryOut `json:"farmingSummary,omitempty"`
	Warnings           []rules.GearsetWarning   `json:"warnings,omitempty"`
}

func loadSolveCorpus(db *sql.DB, req SolveRequest, extraPre []string) (
	[]rules.PriorityEntry, []rules.SolveItem, []rules.AugmentRecord,
	[]rules.FiligreeRecord, map[string]map[int][]rules.Buff, []string, error,
) {
	entries, _, err := rules.ParseStatPriorities(req.StatPriorities)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	priorityNames := make([]string, len(entries))
	for i, e := range entries {
		priorityNames[i] = e.Stat
	}

	maxML := req.MaxLevel
	if maxML <= 0 {
		maxML = 36
	}
	w1List, w2List, _, _, _ := ResolveWeaponLists(req)

	preMap := make(map[string]bool)
	var preEqNames []string
	for _, nm := range req.PreEquipped {
		if nm != "" && !preMap[nm] {
			preMap[nm] = true
			preEqNames = append(preEqNames, nm)
		}
	}
	for _, nm := range extraPre {
		if nm != "" && !preMap[nm] {
			preMap[nm] = true
			preEqNames = append(preEqNames, nm)
		}
	}

	var ownedItemsFilter []string
	if req.OwnedPreferenceMode == "strict" && len(req.OwnedNames) > 0 {
		ownedItemsFilter = req.OwnedNames
	}

	artSlotInput := req.ReservedMinorArtifactSlot
	if req.IsDinoArtifact {
		if artSlotInput != "" {
			artSlotInput += " (dino)"
		} else {
			artSlotInput = "(dino)"
		}
	}

	subSel := rules.BuildPrioritySubSelections(entries)
	items, err := rules.ParseItemsForSolve(db, rules.SolveItemsRequest{
		MaxML:                 maxML,
		MinML:                 req.MinLevel,
		Priorities:            priorityNames,
		PrioritySubSelections: subSel,
		AllowedArmor:      req.ArmorRestriction,
		AllowedArmorTypes: req.AllowedArmorTypes,
		AllowedW1:         w1List,
		AllowedW2:         w2List,
		AllowGoMF:         !req.ExcludeGemOfManyFacets,
		ArtSlotInput:      artSlotInput,
		ExcludedPacks:     req.ExcludedPacks,
		PreEquippedNames:     preEqNames,
		OwnedNames:           ownedItemsFilter,
		BypassRareOwnedNames: req.OwnedNames,
		ExcludedItems:        req.ExcludedItems,
		ExcludeRareItems:     req.ExcludeRareItems,
		MaxASF:               req.MaxASF,
		MinMaxDex:            req.MinMaxDex,
		RequireCentered:      req.RequireCentered,
		IncludeInline:        req.EnableInlineAugments,
	})
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}

	preFilledAugNames := flattenAllPreFilledAugNames(req.PreFilledAugments)
	maxLvlPtr := &maxML
	augments, err := rules.ParseAugmentsForSolve(db, rules.SolveAugmentsRequest{
		MaxML:                 maxML,
		MinML:                 req.MinLevel,
		Priorities:            priorityNames,
		PrioritySubSelections: subSel,
		PreFilledNames:        preFilledAugNames,
		OwnedNames:            ownedItemsFilter,
		BypassRareOwnedNames:  req.OwnedNames,
		ExcludeRareAugments:   ResolveExcludeRareAugments(req.ExcludeRareItems, req.RareAugmentPolicy),
		ExcludeRaidAugments:   ResolveExcludeRaidAugments(req.RaidItemLimit, req.RaidAugmentPolicy),
		MaxLevel:              maxLvlPtr,
		IncludeSetAugs:        req.EnableSetAugments,
	})
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}

	includeRare := true
	if req.IncludeRareFiligrees != nil {
		includeRare = *req.IncludeRareFiligrees
	}
	wantedFils := make(map[string]bool)
	for _, list := range req.PreFilledFiligrees {
		for _, n := range list {
			if n != "" {
				wantedFils[n] = true
			}
		}
	}
	var filigrees []rules.FiligreeRecord
	var filSets map[string]map[int][]rules.Buff
	if maxML >= 20 {
		filigrees, filSets, err = rules.ParseFiligreesForSolve(db, priorityNames, wantedFils, includeRare)
		if err != nil {
			return nil, nil, nil, nil, nil, nil, err
		}
	}
	topSets, err := rules.ParseTopLevelSets(db, priorityNames)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	sets := make(map[string]map[int][]rules.Buff, len(topSets)+len(filSets))
	for k, v := range topSets {
		sets[k] = v
	}
	for k, v := range filSets {
		sets[k] = v
	}

	reqSlots := DeriveRequiredSlots(items)
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return entries, items, augments, filigrees, sets, reqSlots, nil
}

// RunSwapSet optimizes up to MaxSwappedSlots slot replacements relative to BaseEquipped.
func RunSwapSet(db *sql.DB, req SwapRequest) (rules.EvalResult, SolveReport, error) {
	var extraPre []string
	for _, nm := range req.BaseEquipped {
		if nm != "" {
			extraPre = append(extraPre, nm)
		}
	}
	entries, items, augments, filigrees, sets, reqSlots, err := loadSolveCorpus(db, req.SolveRequest, extraPre)
	if err != nil {
		return rules.EvalResult{}, SolveReport{Failed: true, Reason: err.Error()}, err
	}
	_, _, reqW2, w1Elig, w2Elig := ResolveWeaponLists(req.SolveRequest)

	var coreTiers []SetTierKey
	if req.PreserveCoreSets {
		itemSetsByName := make(map[string][]string, len(items))
		for _, it := range items {
			itemSetsByName[it.Name] = it.Sets
		}
		pieceCounts := make(map[string]int)
		for _, nm := range req.BaseEquipped {
			for _, sn := range itemSetsByName[nm] {
				pieceCounts[sn]++
			}
		}
		for sn, cnt := range pieceCounts {
			bestM := 0
			for m := range sets[sn] {
				if cnt >= m && m > bestM {
					bestM = m
				}
			}
			if bestM > 0 {
				coreTiers = append(coreTiers, SetTierKey{SetName: sn, Pieces: bestM})
			}
		}
	}

	var ownedNamesForModel []string
	if req.OwnedPreferenceMode == "prefer" {
		ownedNamesForModel = req.OwnedNames
	}

	m, err := BuildModel(CreateModelOptions{
		Items:                  items,
		Sets:                   sets,
		Augments:               augments,
		Filigrees:              filigrees,
		Entries:                entries,
		ArtSlots:               req.MinorArtifactFiligreeSlots,
		WeaponSlots:            req.WeaponFiligreeSlots,
		RequiredSlots:          reqSlots,
		RaidItemLimit:          req.RaidItemLimit,
		RareItemLimit:          req.RareItemLimit,
		RaidAugmentPolicy:      req.RaidAugmentPolicy,
		PreEquipped:            req.PreEquipped,
		PreFilledAugments:      req.PreFilledAugments,
		PreFilledFiligrees:     req.PreFilledFiligrees,
		Weapon1EligibleTypes:   w1Elig,
		Weapon2EligibleTypes:   w2Elig,
		RequireWeapon2:         reqW2,
		MaximizeColorlessFirst: req.MaximizeColorlessFirst,
		GearPreference:         req.GearPreference,
		BaselineBonuses:        req.BaselineBonuses,
		EnableSetAugments:      req.EnableSetAugments,
		EnableInlineAugments:   req.EnableInlineAugments,
		MaxASF:                 req.MaxASF,
		PreventAugmentMLBump:   req.PreventAugmentMLBump,
		OwnedNames:             ownedNamesForModel,
		OwnedPreferenceMode:    req.OwnedPreferenceMode,
		UnownedItemPenalty:     req.UnownedItemPenalty,
		RaidItemPenalty:        req.RaidItemPenalty,
		BonusEquivalenceRules:  req.BonusEquivalenceRules,
		TierSlacks:             req.TierSlacks,
		ReservedAugmentSlots:   req.ReservedAugmentSlots,
		SwapConfig: &SwapConfig{
			BaseEquipped:     req.BaseEquipped,
			BaseFiligrees:    req.PreFilledFiligrees,
			AllowedSwapSlots: req.SwapSlots,
			MaxSwappedSlots:  req.MaxSwappedSlots,
			PreserveCoreSets: req.PreserveCoreSets,
			CoreSetTiers:     coreTiers,
		},
	})
	if err != nil {
		return rules.EvalResult{}, SolveReport{Failed: true, Reason: err.Error()}, err
	}
	outcome, err := SolveTiered(m, req.MaxSearchTime)
	if err != nil {
		return rules.EvalResult{}, SolveReport{Failed: true, Reason: err.Error()}, err
	}
	if outcome.Report.Failed {
		return rules.EvalResult{}, outcome.Report, nil
	}
	ev := BuildEvalResult(m, outcome.Sol, outcome.Report)
	return ev, outcome.Report, nil
}

// VariantItemOut represents one alternative gearset in Top-K results.
type VariantItemOut struct {
	Rank     int              `json:"rank"`
	Result   rules.EvalResult `json:"result"`
	DiffCount int             `json:"diffCount"`
}

// RunTopK solves up to K diverse gearsets by adding no-good exclusion cuts.
func RunTopK(db *sql.DB, req SolveRequest) ([]VariantItemOut, SolveReport, error) {
	k := req.TopK
	if k <= 1 {
		ev, rep, err := RunOptimization(db, req)
		if err != nil || rep.Failed {
			return nil, rep, err
		}
		return []VariantItemOut{{Rank: 1, Result: ev, DiffCount: 0}}, rep, nil
	}
	if k > 5 {
		k = 5
	}
	minDiff := req.TopKMinDiff
	if minDiff <= 0 {
		minDiff = 2
	}

	entries, items, augments, filigrees, sets, reqSlots, err := loadSolveCorpus(db, req, nil)
	if err != nil {
		return nil, SolveReport{Failed: true, Reason: err.Error()}, err
	}
	_, _, reqW2, w1Elig, w2Elig := ResolveWeaponLists(req)
	var ownedNamesForModel []string
	if req.OwnedPreferenceMode == "prefer" {
		ownedNamesForModel = req.OwnedNames
	}

	var variants []VariantItemOut
	var firstReport SolveReport
	var excludedSets []map[ItemSlotKey]bool

	for rank := 1; rank <= k; rank++ {
		m, err := BuildModel(CreateModelOptions{
			Items: items, Sets: sets, Augments: augments, Filigrees: filigrees,
			Entries: entries, ArtSlots: req.MinorArtifactFiligreeSlots, WeaponSlots: req.WeaponFiligreeSlots,
			RequiredSlots: reqSlots, RaidItemLimit: req.RaidItemLimit,
			RareItemLimit: req.RareItemLimit, RaidAugmentPolicy: req.RaidAugmentPolicy,
			PreEquipped: req.PreEquipped, PreFilledAugments: req.PreFilledAugments,
			PreFilledFiligrees: req.PreFilledFiligrees,
			Weapon1EligibleTypes: w1Elig, Weapon2EligibleTypes: w2Elig,
			RequireWeapon2: reqW2, MaximizeColorlessFirst: req.MaximizeColorlessFirst,
			GearPreference: req.GearPreference, MinKeepK: k,
			PreserveParadigms: true, BaselineBonuses: req.BaselineBonuses,
			EnableSetAugments: req.EnableSetAugments, EnableInlineAugments: req.EnableInlineAugments,
			MaxASF: req.MaxASF, PreventAugmentMLBump: req.PreventAugmentMLBump,
			OwnedNames: ownedNamesForModel, OwnedPreferenceMode: req.OwnedPreferenceMode,
			UnownedItemPenalty: req.UnownedItemPenalty, RaidItemPenalty: req.RaidItemPenalty,
			BonusEquivalenceRules: req.BonusEquivalenceRules, TierSlacks: req.TierSlacks,
			ReservedAugmentSlots: req.ReservedAugmentSlots,
		})
		if err != nil {
			break
		}
		for _, prev := range excludedSets {
			var cut LinExpr
			for xk := range prev {
				if col, ok := m.X[xk]; ok {
					cut.AddTerm(col, 1)
				}
			}
			if len(cut.Terms) > 0 {
				effDiff := minDiff
				if effDiff >= len(cut.Terms) {
					effDiff = len(cut.Terms) - 1
					if effDiff < 1 {
						effDiff = 1
					}
				}
				m.Builder.AddLE(cut, float64(len(cut.Terms)-effDiff))
			}
		}
		outcome, err := SolveTiered(m, req.MaxSearchTime)
		if err != nil || outcome.Report.Failed {
			if rank == 1 {
				return nil, outcome.Report, err
			}
			break
		}
		if rank == 1 {
			firstReport = outcome.Report
		}
		ev := BuildEvalResult(m, outcome.Sol, outcome.Report)
		active := make(map[ItemSlotKey]bool)
		for xk, col := range m.X {
			if outcome.Sol[col] > 0.5 {
				active[xk] = true
			}
		}
		excludedSets = append(excludedSets, active)
		diff := 0
		if rank > 1 && len(variants) > 0 {
			for slot, nm := range ev.GearSet {
				if variants[0].Result.GearSet[slot] != nm {
					diff++
				}
			}
		}
		variants = append(variants, VariantItemOut{Rank: rank, Result: ev, DiffCount: diff})
	}
	return variants, firstReport, nil
}

// RunLevelingLadder solves a sequence of level breakpoints with optional carry-forward reuse.
func RunLevelingLadder(db *sql.DB, req LadderRequest) (LadderResultOut, error) {
	started := time.Now()
	bpSet := make(map[int]bool)
	var breakpoints []int
	for _, lv := range req.LadderBreakpoints {
		if lv >= 1 && lv <= 36 && !bpSet[lv] {
			bpSet[lv] = true
			breakpoints = append(breakpoints, lv)
		}
	}
	sort.Ints(breakpoints)
	if len(breakpoints) == 0 {
		breakpoints = []int{10, 20, 29, 36}
	}

	entries, _, err := rules.ParseStatPriorities(req.StatPriorities)
	if err != nil {
		return LadderResultOut{Success: false, ErrorMessage: err.Error()}, err
	}

	var milestones []LadderMilestoneOut
	var prevEquipped map[string]string
	var carryItems []string
	totalCarriedTransitions := 0

	type farmKey struct {
		name string
		slot string
	}
	farmMap := make(map[farmKey]*LadderFarmingItemOut)
	itemMetaByName := make(map[string]rules.SolveItem)

	perBudget := req.MaxSearchTime
	if perBudget <= 0 {
		perBudget = 30
	}
	if len(breakpoints) > 1 {
		perBudget = perBudget / float64(len(breakpoints))
		if perBudget < 10 {
			perBudget = 10
		}
	}

	for _, lv := range breakpoints {
		bpReq := req.SolveRequest
		bpReq.MaxLevel = lv
		bpReq.MinLevel = nil
		bpReq.MaxSearchTime = perBudget
		bpReq.PreEquipped = nil
		bpReq.PreFilledAugments = nil
		bpReq.PreFilledFiligrees = nil
		if lv < 20 {
			z := 0
			bpReq.MinorArtifactFiligreeSlots = &z
		} else if lv < 29 {
			o := 1
			bpReq.MinorArtifactFiligreeSlots = &o
		} else if lv < 33 {
			t := 3
			bpReq.MinorArtifactFiligreeSlots = &t
		}

		eList, items, augments, filigrees, sets, reqSlots, err := loadSolveCorpus(db, bpReq, nil)
		if err != nil {
			milestones = append(milestones, LadderMilestoneOut{
				Level: lv, Success: false, ErrorMessage: err.Error(),
				CarryForwardSlots: []string{}, NewSlots: []string{},
			})
			continue
		}
		for _, it := range items {
			itemMetaByName[it.Name] = it
		}
		_, _, reqW2, w1Elig, w2Elig := ResolveWeaponLists(bpReq)

		var ownedNamesForModel []string
		if bpReq.OwnedPreferenceMode == "prefer" {
			ownedNamesForModel = bpReq.OwnedNames
		}
		m, err := BuildModel(CreateModelOptions{
			Items:                  items,
			Sets:                   sets,
			Augments:               augments,
			Filigrees:              filigrees,
			Entries:                eList,
			ArtSlots:               bpReq.MinorArtifactFiligreeSlots,
			WeaponSlots:            bpReq.WeaponFiligreeSlots,
			RequiredSlots:          reqSlots,
			RaidItemLimit:          bpReq.RaidItemLimit,
			RareItemLimit:          bpReq.RareItemLimit,
			RaidAugmentPolicy:      bpReq.RaidAugmentPolicy,
			Weapon1EligibleTypes:   w1Elig,
			Weapon2EligibleTypes:   w2Elig,
			RequireWeapon2:         reqW2,
			MaximizeColorlessFirst: bpReq.MaximizeColorlessFirst,
			GearPreference:         bpReq.GearPreference,
			BaselineBonuses:        bpReq.BaselineBonuses,
			EnableSetAugments:      bpReq.EnableSetAugments,
			EnableInlineAugments:   bpReq.EnableInlineAugments,
			MaxASF:                 bpReq.MaxASF,
			PreventAugmentMLBump:   bpReq.PreventAugmentMLBump,
			OwnedNames:             ownedNamesForModel,
			OwnedPreferenceMode:    bpReq.OwnedPreferenceMode,
			UnownedItemPenalty:     bpReq.UnownedItemPenalty,
			RaidItemPenalty:        bpReq.RaidItemPenalty,
			BonusEquivalenceRules:  bpReq.BonusEquivalenceRules,
			TierSlacks:             bpReq.TierSlacks,
			ReservedAugmentSlots:   bpReq.ReservedAugmentSlots,
			CarryForwardItems:      carryItems,
			PreferCarryForward:     req.PreferCarryForward,
		})
		if err != nil {
			milestones = append(milestones, LadderMilestoneOut{
				Level: lv, Success: false, ErrorMessage: err.Error(),
				CarryForwardSlots: []string{}, NewSlots: []string{},
			})
			continue
		}
		outcome, err := SolveTiered(m, perBudget)
		if err != nil || outcome.Report.Failed {
			msg := ""
			if err != nil {
				msg = err.Error()
			} else {
				msg = outcome.Report.Reason
			}
			milestones = append(milestones, LadderMilestoneOut{
				Level: lv, Success: false, ErrorMessage: msg,
				CarryForwardSlots: []string{}, NewSlots: []string{},
			})
			continue
		}

		ev := BuildEvalResult(m, outcome.Sol, outcome.Report)
		var carrySlots, newSlots []string
		nextCarry := make([]string, 0, len(ev.GearSet))
		for slot, itemName := range ev.GearSet {
			nextCarry = append(nextCarry, itemName)
			if prevEquipped != nil && prevEquipped[slot] == itemName {
				carrySlots = append(carrySlots, slot)
				totalCarriedTransitions++
			} else {
				newSlots = append(newSlots, slot)
			}
			fk := farmKey{name: itemName, slot: slot}
			fi, ok := farmMap[fk]
			if !ok {
				meta := itemMetaByName[itemName]
				fi = &LadderFarmingItemOut{
					Name: itemName, Slot: slot, ML: meta.ML, Pack: meta.Pack, IsRaid: meta.IsRaid,
					IsRare: meta.IsRare, RareSource: meta.RareSource,
					FirstLevel: lv, LastLevel: lv,
				}
				farmMap[fk] = fi
			}
			fi.LastLevel = lv
			fi.Levels = append(fi.Levels, lv)
		}
		sort.Strings(carrySlots)
		sort.Strings(newSlots)
		if carrySlots == nil {
			carrySlots = []string{}
		}
		if newSlots == nil {
			newSlots = []string{}
		}
		prevEquipped = ev.GearSet
		carryItems = nextCarry

		evCopy := ev
		milestones = append(milestones, LadderMilestoneOut{
			Level:             lv,
			Success:           true,
			Result:            &evCopy,
			CarryForwardSlots: carrySlots,
			NewSlots:          newSlots,
			CarriedCount:      len(carrySlots),
			TotalSlots:        len(ev.GearSet),
		})
	}

	statProg := make([]LadderStatRowOut, 0, len(entries))
	for _, e := range entries {
		vals := make(map[string]float64)
		for _, ms := range milestones {
			if ms.Success && ms.Result != nil {
				vals[strconv.Itoa(ms.Level)] = ms.Result.RealizedStats[e.Stat]
			}
		}
		statProg = append(statProg, LadderStatRowOut{Stat: e.Stat, Tier: e.Tier, Values: vals})
	}

	var farmItems []LadderFarmingItemOut
	packCounts := make(map[string]*LadderPackSummaryOut)
	totalRaid := 0
	for _, fi := range farmMap {
		farmItems = append(farmItems, *fi)
		if fi.IsRaid {
			totalRaid++
		}
		pkName := "Other / Base Game"
		if fi.Pack != nil && *fi.Pack != "" {
			pkName = *fi.Pack
		}
		ps, ok := packCounts[pkName]
		if !ok {
			ps = &LadderPackSummaryOut{Pack: pkName}
			packCounts[pkName] = ps
		}
		ps.ItemCount++
		if fi.IsRaid {
			ps.RaidCount++
		}
	}
	sort.Slice(farmItems, func(i, j int) bool {
		if farmItems[i].FirstLevel != farmItems[j].FirstLevel {
			return farmItems[i].FirstLevel < farmItems[j].FirstLevel
		}
		return farmItems[i].Name < farmItems[j].Name
	})
	var packs []LadderPackSummaryOut
	for _, ps := range packCounts {
		packs = append(packs, *ps)
	}
	sort.Slice(packs, func(i, j int) bool {
		if packs[i].ItemCount != packs[j].ItemCount {
			return packs[i].ItemCount > packs[j].ItemCount
		}
		return packs[i].Pack < packs[j].Pack
	})

	anySuccess := false
	for _, ms := range milestones {
		if ms.Success {
			anySuccess = true
			break
		}
	}
	errMsg := ""
	if !anySuccess {
		errMsg = fmt.Sprintf("All %d leveling breakpoints failed to solve.", len(breakpoints))
	}

	return LadderResultOut{
		Success:            anySuccess,
		ErrorMessage:       errMsg,
		TimeTaken:          round2(time.Since(started).Seconds()),
		Breakpoints:        breakpoints,
		PreferCarryForward: req.PreferCarryForward,
		Milestones:         milestones,
		StatProgression:    statProg,
		FarmingSummary: &LadderFarmingSummaryOut{
			Items:                   farmItems,
			Packs:                   packs,
			TotalUniqueItems:        len(farmItems),
			TotalRaidItems:          totalRaid,
			TotalCarriedTransitions: totalCarriedTransitions,
		},
	}, nil
}
