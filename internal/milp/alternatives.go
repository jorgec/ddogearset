package milp

import (
	"database/sql"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"goGearset/internal/rules"
)

// WeaponFamilyKey computes the diversity key for slot alternatives matching python/optimizer.py.
func WeaponFamilyKey(item rules.SolveItem) *string {
	if item.WeaponType == "" {
		return nil
	}
	wsRegex := regexp.MustCompile(`\s+`)
	normName := wsRegex.ReplaceAllString(strings.ToLower(item.Name), "")
	normType := wsRegex.ReplaceAllString(strings.ToLower(item.WeaponType), "")
	if normType != "" && strings.HasSuffix(normName, normType) && len(normName) > len(normType) {
		res := normName[:len(normName)-len(normType)]
		return &res
	}
	return nil
}

type altCandidate struct {
	item    rules.SolveItem
	augs    []*rules.AugmentRecord
	scores  map[int]float64
	z       map[string]float64
	penalty float64
}

// FindSlotAlternativesRequest is the Go equivalent of AlternativesPayload.
type FindSlotAlternativesRequest struct {
	SolveRequest
	TargetSlot  string `json:"target_slot"`
	CurrentItem string `json:"current_item"`
	Count       int    `json:"count"`
}

// AlternativeItemOut is one ranked candidate for the target slot.
type AlternativeItemOut struct {
	Rank           int                      `json:"rank"`
	ItemName       string                   `json:"itemName"`
	Slot           string                   `json:"slot"`
	ML             int                      `json:"ml"`
	IsRaid         bool                     `json:"isRaid"`
	IsMinor        bool                     `json:"isMinor"`
	TierScores     map[string]float64       `json:"tierScores"`
	ObjectiveScore float64                  `json:"objectiveScore"`
	StatDeltas     map[string]float64       `json:"statDeltas"`
	Augments       []rules.AugmentAssignment `json:"augments"`
	Filigrees      map[string][]string      `json:"filigrees"`
}

// AlternativesResultOut is what FindSlotAlternatives hands back.
type AlternativesResultOut struct {
	Success            bool                 `json:"success"`
	Slot               string               `json:"slot"`
	BaselineTierScores map[string]float64   `json:"baselineTierScores"`
	Alternatives       []AlternativeItemOut `json:"alternatives"`
	Warnings           []string             `json:"warnings,omitempty"`
	ErrorMessage       string               `json:"errorMessage,omitempty"`
}

type contribEntry struct {
	val    float64
	origin string
	name   string
}

func collectAltContributions(
	equipped []struct {
		slot string
		item rules.SolveItem
	},
	augList []*rules.AugmentRecord,
	filWeapon []rules.FiligreeRecord,
	filArtifact []rules.FiligreeRecord,
	sets map[string]map[int][]rules.Buff,
	baselines []rules.BaselineBonus,
) map[StatBTKey][]contribEntry {
	contrib := make(map[StatBTKey][]contribEntry)
	add := func(stat, bt string, val float64, origin, name string) {
		sk := StatBTKey{Stat: stat, BonusType: rules.NormBonus(bt)}
		contrib[sk] = append(contrib[sk], contribEntry{val: val, origin: origin, name: name})
	}

	for _, eq := range equipped {
		for _, b := range eq.item.Buffs {
			if b.BonusType == rules.WeaponBaseBonusType && eq.slot != rules.WeaponBaseSlot {
				continue
			}
			add(b.Stat, b.BonusType, b.Value, "item", eq.item.Name)
		}
	}

	for _, aug := range augList {
		if aug == nil {
			continue
		}
		for _, b := range aug.Buffs {
			add(b.Stat, b.BonusType, b.Value, "augment", aug.Name)
		}
	}

	for _, f := range filWeapon {
		for _, b := range f.Buffs {
			add(b.Stat, b.BonusType, b.Value, "filigree", f.Name)
		}
	}
	for _, f := range filArtifact {
		for _, b := range f.Buffs {
			add(b.Stat, b.BonusType, b.Value, "filigree", f.Name)
		}
	}

	for _, bb := range baselines {
		stat := strings.TrimSpace(bb.Stat)
		bt := rules.NormBonus(bb.BonusType)
		if stat == "" || bt == "" || bb.Value == 0 {
			continue
		}
		src := strings.TrimSpace(bb.Source)
		lbl := "Build Baseline"
		if src != "" {
			lbl = fmt.Sprintf("Baseline (%s)", src)
		}
		add(stat, bt, bb.Value, "baseline", lbl)
	}

	// Set bonuses
	pieceCounts := make(map[string]int)
	for _, eq := range equipped {
		for _, s := range eq.item.Sets {
			pieceCounts[s]++
		}
	}
	for _, aug := range augList {
		if aug != nil {
			for _, s := range aug.Sets {
				pieceCounts[s]++
			}
		}
	}
	for _, f := range filWeapon {
		if len(f.Sets) > 0 {
			for _, s := range f.Sets {
				pieceCounts[s]++
			}
		} else if f.Set != "" {
			pieceCounts[f.Set]++
		}
	}
	for _, f := range filArtifact {
		if len(f.Sets) > 0 {
			for _, s := range f.Sets {
				pieceCounts[s]++
			}
		} else if f.Set != "" {
			pieceCounts[f.Set]++
		}
	}

	for k, tiers := range sets {
		pieces := pieceCounts[k]
		if pieces <= 0 {
			continue
		}
		for m, buffs := range tiers {
			if pieces >= m {
				for _, b := range buffs {
					add(b.Stat, b.BonusType, b.Value, "set", fmt.Sprintf("%s (%d Piece)", k, m))
				}
			}
		}
	}

	return contrib
}

func resolveAltTotals(contrib map[StatBTKey][]contribEntry, excludeFiligrees bool) map[string]float64 {
	totals := make(map[string]float64)
	for k, entries := range contrib {
		var vals []float64
		for _, e := range entries {
			if excludeFiligrees && e.origin == "filigree" {
				continue
			}
			vals = append(vals, e.val)
		}
		if len(vals) == 0 {
			continue
		}
		if rules.IsStacking(k.BonusType) {
			s := 0.0
			for _, v := range vals {
				s += v
			}
			totals[k.Stat] += s
		} else {
			mx := vals[0]
			for _, v := range vals[1:] {
				if v > mx {
					mx = v
				}
			}
			totals[k.Stat] += mx
		}
	}
	return totals
}

func computeTierVector(
	contrib map[StatBTKey][]contribEntry,
	weights map[int]map[string]float64,
	ubAll, ubNofil map[string]float64,
) (map[int]float64, map[string]float64) {
	zAll := resolveAltTotals(contrib, false)
	zNofil := resolveAltTotals(contrib, true)

	scores := make(map[int]float64, len(weights))
	for tier, tierWeights := range weights {
		magnitude := 0.0
		breadth := 0.0
		for stat, w := range tierWeights {
			var total, ub float64
			if tier == 1 {
				total = zAll[stat]
				ub = ubAll[stat]
				if ub < UBFloor {
					ub = UBFloor
				}
			} else {
				total = zNofil[stat]
				ub = ubNofil[stat]
				if ub < UBFloor {
					ub = UBFloor
				}
			}
			n := 0.0
			if ub > 0 {
				n = math.Min(1.0, total/ub)
			}
			magnitude += w * n
			if tier == 4 {
				theta, isWpn := WeaponTier4Baselines[strings.ToLower(stat)]
				displayTotal := zAll[stat]
				if isWpn {
					if displayTotal >= theta {
						breadth += 1.0
					}
				} else {
					if displayTotal > 0 {
						breadth += 1.0
					}
				}
			}
		}
		if tier == 4 {
			wSum := 0.0
			for _, w := range tierWeights {
				wSum += w
			}
			scale := 1.0 + wSum
			scores[tier] = scale*breadth + magnitude
		} else {
			scores[tier] = magnitude
		}
	}
	return scores, zAll
}

func collapsedScore(scores map[int]float64) float64 {
	tot := 0.0
	for t := 1; t <= 5; t++ {
		tot += math.Pow(10.0, float64(5-t)) * scores[t]
	}
	return tot
}

func altCandidatePenalty(item *rules.SolveItem, augs []*rules.AugmentRecord, contrib map[StatBTKey][]contribEntry) float64 {
	p := 0.0
	if item != nil {
		p = LambdaItem
	}
	dup := 0
	credited := make(map[StatBTKey]float64)
	for k, entries := range contrib {
		if rules.IsStacking(k.BonusType) {
			continue
		}
		mx := 0.0
		for _, e := range entries {
			if e.val > mx {
				mx = e.val
			}
		}
		credited[k] = mx
	}

	var own []rules.Buff
	if item != nil {
		own = append(own, item.Buffs...)
	}
	for _, a := range augs {
		if a != nil {
			own = append(own, a.Buffs...)
		}
	}
	for _, b := range own {
		if rules.IsStacking(b.BonusType) {
			continue
		}
		sk := StatBTKey{Stat: b.Stat, BonusType: rules.NormBonus(b.BonusType)}
		if b.Value < credited[sk] {
			dup++
		}
	}
	return p + LambdaDup*float64(dup)
}

func assignAugmentsGreedy(
	item rules.SolveItem,
	augments []rules.AugmentRecord,
	usedNames map[string]bool,
	baseContrib map[StatBTKey][]contribEntry,
	marginal map[string]float64,
) []*rules.AugmentRecord {
	chosen := make([]*rules.AugmentRecord, 0, len(item.Augments))
	used := make(map[string]bool, len(usedNames))
	for k, v := range usedNames {
		used[k] = v
	}

	currentMax := make(map[StatBTKey]float64)
	for k, entries := range baseContrib {
		if !rules.IsStacking(k.BonusType) && len(entries) > 0 {
			mx := 0.0
			for _, e := range entries {
				if e.val > mx {
					mx = e.val
				}
			}
			currentMax[k] = mx
		}
	}

	for _, color := range item.Augments {
		var bestAug *rules.AugmentRecord
		bestGain := 0.0
		for i := range augments {
			aug := &augments[i]
			if used[aug.Name] {
				continue
			}
			types := aug.Types
			if len(types) == 0 && aug.Type != "" {
				types = []string{aug.Type}
			}
			if !rules.AugmentFitsSlot(types, color, aug.Name) {
				continue
			}
			gain := 0.0
			for _, bf := range aug.Buffs {
				coeff := marginal[bf.Stat]
				if coeff <= 0 {
					continue
				}
				if rules.IsStacking(bf.BonusType) {
					gain += coeff * bf.Value
				} else {
					sk := StatBTKey{Stat: bf.Stat, BonusType: rules.NormBonus(bf.BonusType)}
					gain += coeff * math.Max(0.0, bf.Value-currentMax[sk])
				}
			}
			if gain > bestGain {
				bestGain = gain
				bestAug = aug
			}
		}
		if bestAug != nil {
			chosen = append(chosen, bestAug)
			used[bestAug.Name] = true
			for _, bf := range bestAug.Buffs {
				if !rules.IsStacking(bf.BonusType) {
					sk := StatBTKey{Stat: bf.Stat, BonusType: rules.NormBonus(bf.BonusType)}
					currentMax[sk] = math.Max(currentMax[sk], bf.Value)
				}
			}
		} else {
			chosen = append(chosen, nil)
		}
	}
	return chosen
}

func localSearchAugments(
	item rules.SolveItem,
	augments []rules.AugmentRecord,
	usedNames map[string]bool,
	initial []*rules.AugmentRecord,
	evalFn func(it *rules.SolveItem, candAugs []*rules.AugmentRecord) (map[int]float64, map[string]float64, map[StatBTKey][]contribEntry),
) []*rules.AugmentRecord {
	colors := item.Augments
	if len(colors) == 0 {
		return nil
	}

	compatible := make([][]*rules.AugmentRecord, len(colors))
	for pos, color := range colors {
		var pool []*rules.AugmentRecord
		for i := range augments {
			aug := &augments[i]
			if usedNames[aug.Name] {
				continue
			}
			types := aug.Types
			if len(types) == 0 && aug.Type != "" {
				types = []string{aug.Type}
			}
			if rules.AugmentFitsSlot(types, color, aug.Name) {
				pool = append(pool, aug)
			}
		}
		sort.Slice(pool, func(i, j int) bool {
			magI, magJ := 0.0, 0.0
			for _, b := range pool[i].Buffs {
				magI += math.Abs(b.Value)
			}
			for _, b := range pool[j].Buffs {
				magJ += math.Abs(b.Value)
			}
			if magI != magJ {
				return magI > magJ
			}
			return pool[i].Name < pool[j].Name
		})
		if len(pool) > 8 {
			pool = pool[:8]
		}
		compatible[pos] = pool
	}

	current := make([]*rules.AugmentRecord, len(colors))
	for i := range colors {
		if i < len(initial) {
			current[i] = initial[i]
		}
	}

	scoreOf := func(assign []*rules.AugmentRecord) float64 {
		sc, _, _ := evalFn(&item, assign)
		return collapsedScore(sc)
	}

	bestScore := scoreOf(current)
	for pass := 0; pass < 2; pass++ {
		changed := false
		for pos := range colors {
			taken := make(map[string]bool)
			for i, a := range current {
				if a != nil && i != pos {
					taken[a.Name] = true
				}
			}
			candidates := append([]*rules.AugmentRecord{nil}, compatible[pos]...)
			for _, cand := range candidates {
				if cand != nil && taken[cand.Name] {
					continue
				}
				if (cand == nil && current[pos] == nil) ||
					(cand != nil && current[pos] != nil && cand.Name == current[pos].Name) {
					continue
				}
				trial := make([]*rules.AugmentRecord, len(colors))
				copy(trial, current)
				trial[pos] = cand
				s := scoreOf(trial)
				if s > bestScore+1e-12 {
					bestScore = s
					current = trial
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
	return current
}

// FindSlotAlternatives computes the alternatives list for a specific slot.
func FindSlotAlternatives(db *sql.DB, req FindSlotAlternativesRequest) (AlternativesResultOut, error) {
	if req.TargetSlot == "" {
		return AlternativesResultOut{
			Success:      false,
			ErrorMessage: "No target slot was supplied.",
		}, nil
	}

	entries, items, augments, filigrees, sets, reqSlots, err := loadSolveCorpus(db, req.SolveRequest, nil)
	if err != nil {
		return AlternativesResultOut{Success: false, ErrorMessage: err.Error()}, err
	}

	caps := make(map[string]float64)
	tierOf := make(map[string]int)
	for _, e := range entries {
		tierOf[e.Stat] = e.Tier
		if e.Cap != nil {
			caps[e.Stat] = *e.Cap
		}
	}

	var warnings []string
	count := req.Count
	if count < 3 {
		count = 3
	} else if count > 10 {
		count = 10
	}

	byName := make(map[string]rules.SolveItem, len(items))
	for _, it := range items {
		if _, exists := byName[it.Name]; !exists {
			byName[it.Name] = it
		}
	}

	equippedItems := req.PreEquipped
	nameSlots := make(map[string][]string)
	for s, nm := range equippedItems {
		if nm != "" {
			nameSlots[nm] = append(nameSlots[nm], s)
		}
	}

	duplicatedNames := make(map[string]bool)
	for nm, slots := range nameSlots {
		if len(slots) > 1 {
			duplicatedNames[nm] = true
			sort.Strings(slots)
			warnings = append(warnings, fmt.Sprintf("Item '%s' is equipped in more than one slot (%s); it was excluded from the candidate list.", nm, strings.Join(slots, ", ")))
		}
	}

	var fixed []struct {
		slot string
		item rules.SolveItem
	}
	excludedNames := make(map[string]bool)
	for k := range duplicatedNames {
		excludedNames[k] = true
	}
	for s, nm := range equippedItems {
		if nm == "" {
			continue
		}
		excludedNames[nm] = true
		if s == req.TargetSlot {
			continue
		}
		it, ok := byName[nm]
		if !ok {
			warnings = append(warnings, fmt.Sprintf("Equipped item '%s' for slot '%s' was not found in the data files and was ignored.", nm, s))
			continue
		}
		fixed = append(fixed, struct {
			slot string
			item rules.SolveItem
		}{slot: s, item: it})
	}
	if req.CurrentItem != "" {
		excludedNames[req.CurrentItem] = true
	}

	// Fixed augments
	augByName := make(map[string]rules.AugmentRecord, len(augments))
	for _, a := range augments {
		augByName[a.Name] = a
	}
	var fixedAugments []*rules.AugmentRecord
	usedAugNames := make(map[string]bool)
	for s, entry := range req.PreFilledAugments {
		if s == req.TargetSlot {
			continue
		}
		for _, pair := range flattenPreFilledPairs(entry) {
			nm := pair[1]
			if nm != "" {
				if aug, ok := augByName[nm]; ok {
					fixedAugments = append(fixedAugments, &aug)
					usedAugNames[nm] = true
				}
			}
		}
	}

	// Filigrees
	filByName := make(map[string]rules.FiligreeRecord, len(filigrees))
	for _, f := range filigrees {
		filByName[f.Name] = f
	}
	var filWeapon, filArtifact []rules.FiligreeRecord
	for _, nm := range req.PreFilledFiligrees["weapon"] {
		if f, ok := filByName[nm]; ok {
			filWeapon = append(filWeapon, f)
		}
	}
	for _, nm := range req.PreFilledFiligrees["artifact"] {
		if f, ok := filByName[nm]; ok {
			filArtifact = append(filArtifact, f)
		}
	}

	// Upper Bounds
	dummyX := make(map[ItemSlotKey]int)
	for idx, it := range items {
		for _, s := range it.Slots {
			if s == "Ring" {
				dummyX[ItemSlotKey{ItemIdx: idx, Slot: "Ring_1"}] = 0
				dummyX[ItemSlotKey{ItemIdx: idx, Slot: "Ring_2"}] = 0
			} else {
				dummyX[ItemSlotKey{ItemIdx: idx, Slot: s}] = 0
			}
		}
	}
	dummyU := make(map[int]int, len(augments))
	for i := range augments {
		dummyU[i] = 0
	}
	dummyFW := make(map[int]int, len(filigrees))
	dummyFM := make(map[int]int, len(filigrees))
	for i := range filigrees {
		dummyFW[i] = 0
		dummyFM[i] = 0
	}
	dummyW := make(map[SetTierKey]int)
	for k, tiers := range sets {
		for m := range tiers {
			dummyW[SetTierKey{SetName: k, Pieces: m}] = 0
		}
	}

	baselineByStatBT, _, _ := normalizeBaselineBonuses(req.BaselineBonuses, entries)
	ubSources := buildSources(items, sets, augments, filigrees, dummyX, nil, dummyU, dummyFW, dummyFM, dummyW, nil)
	ubAll := computeStatUpperBounds(ubSources, items, reqSlots, caps, true, baselineByStatBT)
	ubNofil := computeStatUpperBounds(ubSources, items, reqSlots, caps, false, baselineByStatBT)

	var usableEntries []rules.PriorityEntry
	for _, e := range entries {
		if _, ok := ubAll[e.Stat]; ok {
			usableEntries = append(usableEntries, e)
		}
	}
	weights := ComputeTierWeights(usableEntries)

	evaluate := func(candItem *rules.SolveItem, candAugs []*rules.AugmentRecord) (map[int]float64, map[string]float64, map[StatBTKey][]contribEntry) {
		eq := make([]struct {
			slot string
			item rules.SolveItem
		}, len(fixed))
		copy(eq, fixed)
		if candItem != nil {
			eq = append(eq, struct {
				slot string
				item rules.SolveItem
			}{slot: req.TargetSlot, item: *candItem})
		}
		var allAugs []*rules.AugmentRecord
		allAugs = append(allAugs, fixedAugments...)
		for _, a := range candAugs {
			if a != nil {
				allAugs = append(allAugs, a)
			}
		}
		contrib := collectAltContributions(eq, allAugs, filWeapon, filArtifact, sets, req.BaselineBonuses)
		scores, zAll := computeTierVector(contrib, weights, ubAll, ubNofil)
		return scores, zAll, contrib
	}

	// Baseline
	var baselineItem *rules.SolveItem
	if it, ok := byName[req.CurrentItem]; ok {
		baselineItem = &it
	}
	var baselineAugs []*rules.AugmentRecord
	if entry, ok := req.PreFilledAugments[req.TargetSlot]; ok {
		for _, pair := range flattenPreFilledPairs(entry) {
			if aug, ok := augByName[pair[1]]; ok {
				baselineAugs = append(baselineAugs, &aug)
			}
		}
	}
	baselineScores, baselineZ, _ := evaluate(baselineItem, baselineAugs)

	baseContrib := collectAltContributions(fixed, fixedAugments, filWeapon, filArtifact, sets, req.BaselineBonuses)
	marginal := make(map[string]float64)
	for tier, tierWeights := range weights {
		scale := math.Pow(10.0, float64(5-tier))
		for stat, w := range tierWeights {
			ub := ubAll[stat]
			if ub < UBFloor {
				ub = UBFloor
			}
			if ub > 0 {
				marginal[stat] = scale * (w / ub)
			}
		}
	}

	var candidates []altCandidate
	for _, it := range items {
		wantedSlot := req.TargetSlot
		if wantedSlot == "Ring_1" || wantedSlot == "Ring_2" {
			wantedSlot = "Ring"
		}
		if !containsStr(it.Slots, wantedSlot) {
			continue
		}
		if excludedNames[it.Name] {
			continue
		}
		augs := assignAugmentsGreedy(it, augments, usedAugNames, baseContrib, marginal)
		scores, zAll, contrib := evaluate(&it, augs)
		penalty := altCandidatePenalty(&it, augs, contrib)
		candidates = append(candidates, altCandidate{
			item:    it,
			augs:    augs,
			scores:  scores,
			z:       zAll,
			penalty: penalty,
		})
	}

	sortCandidates := func(cands []altCandidate) {
		sort.SliceStable(cands, func(i, j int) bool {
			for t := 1; t <= 5; t++ {
				diff := cands[i].scores[t] - cands[j].scores[t]
				if math.Abs(diff) > 1e-9 {
					return diff > 0
				}
			}
			if math.Abs(cands[i].penalty-cands[j].penalty) > 1e-9 {
				return cands[i].penalty < cands[j].penalty
			}
			return cands[i].item.Name < cands[j].item.Name
		})
	}

	sortCandidates(candidates)

	topN := 15
	if 3*count > topN {
		topN = 3 * count
	}
	if topN > len(candidates) {
		topN = len(candidates)
	}

	for i := 0; i < topN; i++ {
		cand := &candidates[i]
		improved := localSearchAugments(cand.item, augments, usedAugNames, cand.augs, evaluate)
		if improved != nil {
			cand.augs = improved
			scores, zAll, contrib := evaluate(&cand.item, improved)
			cand.scores = scores
			cand.z = zAll
			cand.penalty = altCandidatePenalty(&cand.item, improved, contrib)
		}
	}
	sortCandidates(candidates)

	// Diversity filter
	var diverse []altCandidate
	seenFamilyKeys := make(map[string]bool)
	var sameFamilyFallback []altCandidate
	for _, cand := range candidates {
		fam := WeaponFamilyKey(cand.item)
		if fam == nil || !seenFamilyKeys[*fam] {
			diverse = append(diverse, cand)
			if fam != nil {
				seenFamilyKeys[*fam] = true
			}
		} else {
			sameFamilyFallback = append(sameFamilyFallback, cand)
		}
		if len(diverse) >= count {
			break
		}
	}
	if len(diverse) < count {
		needed := count - len(diverse)
		if needed > len(sameFamilyFallback) {
			needed = len(sameFamilyFallback)
		}
		diverse = append(diverse, sameFamilyFallback[:needed]...)
		sortCandidates(diverse)
	}
	candidates = diverse

	out := make([]AlternativeItemOut, 0, count)
	limit := count
	if limit > len(candidates) {
		limit = len(candidates)
	}
	for rank := 1; rank <= limit; rank++ {
		cand := candidates[rank-1]
		tierScoresMap := make(map[string]float64)
		for t := 1; t <= 5; t++ {
			if _, ok := weights[t]; ok {
				tierScoresMap[fmt.Sprintf("%d", t)] = cand.scores[t]
			}
		}
		statDeltasMap := make(map[string]float64)
		for _, e := range entries {
			statDeltasMap[e.Stat] = math.Round((cand.z[e.Stat]-baselineZ[e.Stat])*1e6) / 1e6
		}

		var augAssignments []rules.AugmentAssignment
		for idx, c := range cand.item.Augments {
			if idx < len(cand.augs) && cand.augs[idx] != nil {
				augAssignments = append(augAssignments, rules.AugmentAssignment{
					Color: c,
					Name:  cand.augs[idx].Name,
				})
			}
		}

		var filWNames, filANames []string
		for _, f := range filWeapon {
			filWNames = append(filWNames, f.Name)
		}
		for _, f := range filArtifact {
			filANames = append(filANames, f.Name)
		}

		out = append(out, AlternativeItemOut{
			Rank:           rank,
			ItemName:       cand.item.Name,
			Slot:           req.TargetSlot,
			ML:             cand.item.ML,
			IsRaid:         cand.item.IsRaid,
			IsMinor:        cand.item.Minor,
			TierScores:     tierScoresMap,
			ObjectiveScore: collapsedScore(cand.scores),
			StatDeltas:     statDeltasMap,
			Augments:       augAssignments,
			Filigrees: map[string][]string{
				"weapon":   filWNames,
				"artifact": filANames,
			},
		})
	}

	baselineTierScoresMap := make(map[string]float64)
	for t := 1; t <= 5; t++ {
		if _, ok := weights[t]; ok {
			baselineTierScoresMap[fmt.Sprintf("%d", t)] = baselineScores[t]
		}
	}

	return AlternativesResultOut{
		Success:            true,
		Slot:               req.TargetSlot,
		BaselineTierScores: baselineTierScoresMap,
		Alternatives:       out,
		Warnings:           warnings,
	}, nil
}
