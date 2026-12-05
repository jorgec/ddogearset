package milp

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"goGearset/internal/rules"
)

var twoHandedWeaponTypes = map[string]bool{
	"handwraps": true, "quarterstaff": true, "great axe": true, "great sword": true,
	"falchion": true, "maul": true, "great club": true, "longbow": true, "shortbow": true,
}

func buildBucketedSelectors(
	b *Builder,
	srclist []SourceEntry,
	baselineVal float64,
) ([]BucketEntry, LinExpr) {
	bVal := math.Round(baselineVal*1e9) / 1e9
	type bucketKey struct {
		fval    float64
		isFixed bool
	}
	buckets := make(map[bucketKey][]SourceEntry)
	for _, e := range srclist {
		fval := math.Round(e.Val*1e9) / 1e9
		if bVal > 0 && fval <= bVal {
			continue
		}
		k := bucketKey{fval: fval, isFixed: e.Origin == OriginSet}
		buckets[k] = append(buckets[k], e)
	}
	if bVal > 0 {
		buckets[bucketKey{fval: bVal, isFixed: true}] = nil
	}

	keys := make([]bucketKey, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].fval != keys[j].fval {
			return keys[i].fval > keys[j].fval
		}
		return !keys[i].isFixed && keys[j].isFixed
	})

	entriesOut := make([]BucketEntry, 0, len(keys))
	var deltaExpr LinExpr
	var sumD LinExpr
	for _, k := range keys {
		itemsInBucket := buckets[k]
		dCol := b.AddCont(0, 1)
		srcCols := make([]int, len(itemsInBucket))
		if len(itemsInBucket) > 0 {
			var rhs LinExpr
			rhs.AddTerm(dCol, 1)
			for idx, se := range itemsInBucket {
				srcCols[idx] = se.Col
				rhs.AddTerm(se.Col, -1)
			}
			b.AddLE(rhs, 0)
		}
		deltaExpr.AddTerm(dCol, k.fval)
		sumD.AddTerm(dCol, 1)
		entriesOut = append(entriesOut, BucketEntry{
			DCol:    dCol,
			SrcCols: srcCols,
			Val:     k.fval,
			IsFixed: k.isFixed,
		})
	}
	if len(entriesOut) > 0 {
		b.AddLE(sumD, 1)
	}
	return entriesOut, deltaExpr
}

func buildSources(
	items []rules.SolveItem,
	sets map[string]map[int][]rules.Buff,
	augments []rules.AugmentRecord,
	filigrees []rules.FiligreeRecord,
	x map[ItemSlotKey]int,
	yLocked map[AugLockKey]int,
	u map[int]int,
	fw, fm map[int]int,
	wVars map[SetTierKey]int,
	inlineChoices map[InlineKey]InlineMeta,
) map[StatBTKey][]SourceEntry {
	sources := make(map[StatBTKey][]SourceEntry)

	for k, col := range x {
		it := items[k.ItemIdx]
		for _, bf := range it.Buffs {
			if bf.BonusType == rules.WeaponBaseBonusType && k.Slot != rules.WeaponBaseSlot {
				continue
			}
			sk := StatBTKey{Stat: bf.Stat, BonusType: bf.BonusType}
			sources[sk] = append(sources[sk], SourceEntry{
				Val: bf.Value, Col: col, SourceName: it.Name, Origin: OriginItem, Slot: k.Slot,
			})
		}
	}

	for k, col := range yLocked {
		aug := augments[k.AugIdx]
		augKey := fmt.Sprintf("a%d", k.AugIdx)
		for _, bf := range aug.Buffs {
			sk := StatBTKey{Stat: bf.Stat, BonusType: bf.BonusType}
			sources[sk] = append(sources[sk], SourceEntry{
				Val: bf.Value, Col: col, SourceName: aug.Name, Origin: OriginAugment, AugKey: augKey,
			})
		}
	}

	for augIdx, col := range u {
		aug := augments[augIdx]
		augKey := fmt.Sprintf("a%d", augIdx)
		for _, bf := range aug.Buffs {
			sk := StatBTKey{Stat: bf.Stat, BonusType: bf.BonusType}
			sources[sk] = append(sources[sk], SourceEntry{
				Val: bf.Value, Col: col, SourceName: aug.Name, Origin: OriginAugment, AugKey: augKey,
			})
		}
	}

	for ik, meta := range inlineChoices {
		augKey := fmt.Sprintf("inline_%d_%d_%d", ik.ItemIdx, ik.Pos, ik.OptIdx)
		for _, bf := range meta.Opt.Buffs {
			sk := StatBTKey{Stat: bf.Stat, BonusType: bf.BonusType}
			sources[sk] = append(sources[sk], SourceEntry{
				Val: bf.Value, Col: meta.Col, SourceName: meta.Opt.Name, Origin: OriginAugment, AugKey: augKey,
			})
		}
	}

	for idx, f := range filigrees {
		if col, ok := fw[idx]; ok {
			for _, bf := range f.Buffs {
				sk := StatBTKey{Stat: bf.Stat, BonusType: bf.BonusType}
				sources[sk] = append(sources[sk], SourceEntry{
					Val: bf.Value, Col: col, SourceName: f.Name, Origin: OriginFiligree, FilBase: f.Name,
				})
			}
		}
		if col, ok := fm[idx]; ok {
			for _, bf := range f.Buffs {
				sk := StatBTKey{Stat: bf.Stat, BonusType: bf.BonusType}
				sources[sk] = append(sources[sk], SourceEntry{
					Val: bf.Value, Col: col, SourceName: f.Name, Origin: OriginFiligree, FilBase: f.Name,
				})
			}
		}
	}

	for wk, col := range wVars {
		for _, bf := range sets[wk.SetName][wk.Pieces] {
			sk := StatBTKey{Stat: bf.Stat, BonusType: bf.BonusType}
			sources[sk] = append(sources[sk], SourceEntry{
				Val: bf.Value, Col: col, SourceName: fmt.Sprintf("%s (%d Piece)", wk.SetName, wk.Pieces), Origin: OriginSet,
			})
		}
	}

	return sources
}

func flattenPreFilledPairs(entry interface{}) [][2]string {
	var pairs [][2]string
	switch v := entry.(type) {
	case map[string]interface{}:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			switch val := v[k].(type) {
			case string:
				if val != "" {
					pairs = append(pairs, [2]string{k, val})
				}
			case []interface{}:
				for _, item := range val {
					if s, ok := item.(string); ok && s != "" {
						pairs = append(pairs, [2]string{k, s})
					}
				}
			case []string:
				for _, s := range val {
					if s != "" {
						pairs = append(pairs, [2]string{k, s})
					}
				}
			}
		}
	case []interface{}:
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				pairs = append(pairs, [2]string{"", s})
			}
		}
	case []string:
		for _, s := range v {
			if s != "" {
				pairs = append(pairs, [2]string{"", s})
			}
		}
	}
	return pairs
}

// BuildModel constructs the complete tiered MILP model in Go.
func BuildModel(opts CreateModelOptions) (*Model, error) {
	b := NewBuilder()
	items := opts.Items
	sets := opts.Sets
	augments := opts.Augments
	filigrees := opts.Filigrees
	entries := append([]rules.PriorityEntry(nil), opts.Entries...)
	requiredSlots := append([]string(nil), opts.RequiredSlots...)
	reqSlotSet := make(map[string]bool, len(requiredSlots))
	for _, s := range requiredSlots {
		reqSlotSet[s] = true
	}

	effectivePre := make(map[string]string)
	if opts.SwapConfig != nil {
		for k, v := range opts.SwapConfig.BaseEquipped {
			effectivePre[k] = v
		}
	} else {
		for k, v := range opts.PreEquipped {
			effectivePre[k] = v
		}
	}

	tierOf := make(map[string]int, len(entries))
	caps := make(map[string]float64)
	for _, e := range entries {
		tierOf[e.Stat] = e.Tier
		if e.Cap != nil {
			caps[e.Stat] = *e.Cap
		}
	}

	baselineByStatBT, baselineTotals, _ := normalizeBaselineBonuses(opts.BaselineBonuses, entries)

	itemIdxByName := make(map[string]int, len(items))
	eligibleSlotsByItem := make(map[int][]string, len(items))
	for i, it := range items {
		if _, exists := itemIdxByName[it.Name]; !exists {
			itemIdxByName[it.Name] = i
		}
		var sl []string
		seen := make(map[string]bool)
		for _, slot := range it.Slots {
			if slot == "Ring" {
				for _, rs := range []string{"Ring_1", "Ring_2"} {
					if !seen[rs] {
						seen[rs] = true
						sl = append(sl, rs)
					}
				}
			} else if !seen[slot] {
				seen[slot] = true
				sl = append(sl, slot)
			}
		}
		if len(sl) > 0 {
			eligibleSlotsByItem[i] = sl
		}
	}

	var hardSlotNotes []string
	restrictWeapon := func(slot string, eligibleTypes []string) {
		if len(eligibleTypes) == 0 || !reqSlotSet[slot] {
			return
		}
		preName := effectivePre[slot]
		otherLocked := make(map[string]bool)
		for s, nm := range effectivePre {
			if s != slot && nm != "" && nm != preName {
				otherLocked[nm] = true
			}
		}
		typesSet := make(map[string]bool, len(eligibleTypes))
		for _, t := range eligibleTypes {
			typesSet[strings.ToLower(strings.TrimSpace(t))] = true
		}
		var slotIndices []int
		for i, sl := range eligibleSlotsByItem {
			if containsStr(sl, slot) {
				slotIndices = append(slotIndices, i)
			}
		}
		var candidates []int
		for _, i := range slotIndices {
			wt := strings.ToLower(items[i].WeaponType)
			if typesSet[wt] && items[i].CraftableFamily && !otherLocked[items[i].Name] {
				candidates = append(candidates, i)
			}
		}
		if len(candidates) == 0 {
			for _, i := range slotIndices {
				wt := strings.ToLower(items[i].WeaponType)
				if typesSet[wt] && !otherLocked[items[i].Name] {
					candidates = append(candidates, i)
				}
			}
			if len(typesSet) > 0 {
				var td []string
				for t := range typesSet {
					if len(t) > 0 {
						td = append(td, strings.ToUpper(t[:1])+t[1:])
					}
				}
				sort.Strings(td)
				hardSlotNotes = append(hardSlotNotes, fmt.Sprintf(
					"No %s weapon from the required craftable families was available for %s under the current filters — fell back to any %s weapon.",
					strings.Join(td, "/"), slot, strings.Join(td, "/"),
				))
			}
		}
		if len(candidates) == 0 {
			for _, i := range slotIndices {
				if !otherLocked[items[i].Name] {
					candidates = append(candidates, i)
				}
			}
		}
		candSet := make(map[int]bool, len(candidates))
		for _, c := range candidates {
			candSet[c] = true
		}
		for _, i := range slotIndices {
			if candSet[i] || (preName != "" && items[i].Name == preName) {
				continue
			}
			eligibleSlotsByItem[i] = removeStr(eligibleSlotsByItem[i], slot)
		}
	}

	restrictWeapon("Weapon1", opts.Weapon1EligibleTypes)
	restrictWeapon("Weapon2", opts.Weapon2EligibleTypes)

	requireWeapon2 := opts.RequireWeapon2
	if w1Pre := effectivePre["Weapon1"]; w1Pre != "" && reqSlotSet["Weapon1"] {
		if w1Idx, ok := itemIdxByName[w1Pre]; ok && containsStr(eligibleSlotsByItem[w1Idx], "Weapon1") {
			if twoHandedWeaponTypes[strings.ToLower(items[w1Idx].WeaponType)] && effectivePre["Weapon2"] == "" {
				requireWeapon2 = false
				for i, sl := range eligibleSlotsByItem {
					if containsStr(sl, "Weapon2") {
						eligibleSlotsByItem[i] = removeStr(sl, "Weapon2")
					}
				}
			}
		}
	}

	for i, sl := range eligibleSlotsByItem {
		if len(sl) == 0 {
			delete(eligibleSlotsByItem, i)
		}
	}

	allItemColorsMap := make(map[string]bool)
	for _, it := range items {
		for _, c := range it.Augments {
			allItemColorsMap[c] = true
		}
		if opts.EnableInlineAugments {
			for _, sl := range it.InlineSlots {
				for _, opt := range sl.Options {
					for _, g := range opt.GrantAugments {
						allItemColorsMap[g] = true
					}
				}
			}
		}
	}
	activeColors := make([]string, 0, len(allItemColorsMap))
	for c := range allItemColorsMap {
		activeColors = append(activeColors, c)
	}
	sort.Strings(activeColors)

	compatAugSets := make(map[string]map[int]bool, len(activeColors))
	usefulColors := make(map[string]bool)
	for _, c := range activeColors {
		m := make(map[int]bool)
		for augIdx, aug := range augments {
			types := aug.Types
			if len(types) == 0 && aug.Type != "" {
				types = []string{aug.Type}
			}
			if rules.AugmentFitsSlot(types, c, aug.Name) {
				m[augIdx] = true
			}
		}
		compatAugSets[c] = m
		if len(m) > 0 {
			usefulColors[c] = true
		}
	}
	if opts.GearPreference == "sun_moon_slots" || opts.PreserveParadigms {
		usefulColors["Sun"] = true
		usefulColors["Moon"] = true
	}
	for resColor, cnt := range opts.ReservedAugmentSlots {
		if cnt <= 0 {
			continue
		}
		for _, c := range activeColors {
			if rules.AugmentFitsSlot([]string{resColor}, c, "Reserved "+resColor) {
				usefulColors[c] = true
			}
		}
	}
	if opts.EnableSetAugments {
		for _, aug := range augments {
			if len(aug.Sets) > 0 {
				types := aug.Types
				if len(types) == 0 && aug.Type != "" {
					types = []string{aug.Type}
				}
				for _, c := range types {
					if c != "" {
						usefulColors[c] = true
					}
				}
			}
		}
	}

	activeSetNames := make(map[string]bool)
	for k, tiers := range sets {
		for _, buffs := range tiers {
			if len(buffs) > 0 {
				activeSetNames[k] = true
				break
			}
		}
	}
	if opts.SwapConfig != nil && opts.SwapConfig.PreserveCoreSets {
		for _, ct := range opts.SwapConfig.CoreSetTiers {
			activeSetNames[ct.SetName] = true
		}
	}

	preEquippedNames := make(map[string]bool)
	preEquippedIndices := make(map[int]bool)
	for s, nm := range effectivePre {
		if reqSlotSet[s] && nm != "" {
			preEquippedNames[nm] = true
			if idx, ok := itemIdxByName[nm]; ok {
				preEquippedIndices[idx] = true
			}
		}
	}

	var ownedLower map[string]bool
	if opts.OwnedNames != nil {
		ownedLower = make(map[string]bool, len(opts.OwnedNames))
		for _, n := range opts.OwnedNames {
			if nl := strings.ToLower(strings.TrimSpace(n)); nl != "" {
				ownedLower[nl] = true
			}
		}
	}
	var cfLower map[string]bool
	if opts.PreferCarryForward && len(opts.CarryForwardItems) > 0 {
		cfLower = make(map[string]bool, len(opts.CarryForwardItems))
		for _, n := range opts.CarryForwardItems {
			if nl := strings.ToLower(strings.TrimSpace(n)); nl != "" {
				cfLower[nl] = true
			}
		}
	}

	minKeepK := opts.MinKeepK
	if minKeepK <= 0 {
		minKeepK = 1
	}
	pruneDominatedItems(
		items, eligibleSlotsByItem, activeSetNames, usefulColors, preEquippedNames,
		minKeepK, opts.PreserveParadigms, ownedLower, opts.OwnedPreferenceMode,
		opts.MaxASF != nil, opts.PreventAugmentMLBump, cfLower,
	)

	ringPreLocked := effectivePre["Ring_1"] != "" || effectivePre["Ring_2"] != ""
	ringCollapsed := opts.SwapConfig == nil && reqSlotSet["Ring_1"] && reqSlotSet["Ring_2"] && !ringPreLocked
	if ringCollapsed {
		for i, sl := range eligibleSlotsByItem {
			if containsStr(sl, "Ring_1") && containsStr(sl, "Ring_2") {
				var csl []string
				seenRing := false
				for _, s := range sl {
					if s == "Ring_1" || s == "Ring_2" {
						if !seenRing {
							csl = append(csl, "Ring")
							seenRing = true
						}
					} else {
						csl = append(csl, s)
					}
				}
				eligibleSlotsByItem[i] = csl
			}
		}
	}

	x := make(map[ItemSlotKey]int)
	xBySlot := make(map[string][]ItemSlotKey)
	xByItem := make(map[int][]ItemSlotKey)
	sortedItemIndices := make([]int, 0, len(eligibleSlotsByItem))
	for i := range eligibleSlotsByItem {
		sortedItemIndices = append(sortedItemIndices, i)
	}
	sort.Ints(sortedItemIndices)

	for _, i := range sortedItemIndices {
		for _, slot := range eligibleSlotsByItem[i] {
			col := b.AddBinary()
			k := ItemSlotKey{ItemIdx: i, Slot: slot}
			x[k] = col
			xBySlot[slot] = append(xBySlot[slot], k)
			xByItem[i] = append(xByItem[i], k)
		}
	}

	itemEquippedExpr := make(map[int]LinExpr, len(xByItem))
	for i, ks := range xByItem {
		var ex LinExpr
		for _, k := range ks {
			ex.AddTerm(x[k], 1)
		}
		itemEquippedExpr[i] = ex
	}

	lockedVars := make(map[ItemSlotKey]bool)
	swapVars := make(map[string]int)
	swapMode := opts.SwapConfig != nil
	type slotItemPair struct {
		slot    string
		itemIdx int
	}
	swappableBaseSlotVar := make(map[slotItemPair]int)

	if opts.SwapConfig != nil {
		baseEq := opts.SwapConfig.BaseEquipped
		allowedSet := make(map[string]bool)
		if len(opts.SwapConfig.AllowedSwapSlots) > 0 {
			for _, s := range opts.SwapConfig.AllowedSwapSlots {
				if reqSlotSet[s] {
					allowedSet[s] = true
				}
			}
		} else {
			for _, s := range requiredSlots {
				allowedSet[s] = true
			}
		}
		maxSwaps := opts.SwapConfig.MaxSwappedSlots
		if maxSwaps <= 0 {
			maxSwaps = 2
		}
		if len(allowedSet) > 0 && maxSwaps > len(allowedSet) {
			maxSwaps = len(allowedSet)
		}
		if maxSwaps < 1 {
			maxSwaps = 1
		}
		for _, s := range requiredSlots {
			baseName := baseEq[s]
			iBase, hasBase := itemIdxByName[baseName]
			xk := ItemSlotKey{ItemIdx: iBase, Slot: s}
			xCol, hasX := x[xk]
			if !allowedSet[s] {
				if hasBase && hasX {
					var ex LinExpr
					ex.AddTerm(xCol, 1)
					b.AddEQ(ex, 1)
					lockedVars[xk] = true
				} else if len(xBySlot[s]) > 0 {
					var ex LinExpr
					for _, k := range xBySlot[s] {
						ex.AddTerm(x[k], 1)
					}
					b.AddEQ(ex, 0)
				}
			} else {
				if hasBase && hasX {
					swCol := b.AddBinary()
					var ex LinExpr
					ex.AddTerm(swCol, 1)
					ex.AddTerm(xCol, 1)
					b.AddEQ(ex, 1) // swap_v + x == 1
					swapVars[s] = swCol
					swappableBaseSlotVar[slotItemPair{slot: s, itemIdx: iBase}] = xCol
				} else if len(xBySlot[s]) > 0 {
					swCol := b.AddBinary()
					var ex LinExpr
					ex.AddTerm(swCol, 1)
					for _, k := range xBySlot[s] {
						ex.AddTerm(x[k], -1)
					}
					b.AddEQ(ex, 0)
					swapVars[s] = swCol
				}
			}
		}
		if len(swapVars) > 0 {
			var ex LinExpr
			for _, col := range swapVars {
				ex.AddTerm(col, 1)
			}
			b.AddLE(ex, float64(maxSwaps))
		}
	} else if len(opts.PreEquipped) > 0 {
		for _, s := range requiredSlots {
			eqName := opts.PreEquipped[s]
			if eqName == "" {
				continue
			}
			if idx, ok := itemIdxByName[eqName]; ok {
				xk := ItemSlotKey{ItemIdx: idx, Slot: s}
				if col, exists := x[xk]; exists {
					var ex LinExpr
					ex.AddTerm(col, 1)
					b.AddEQ(ex, 1)
					lockedVars[xk] = true
				}
			}
		}
	}

	augIdxByName := make(map[string]int, len(augments))
	for idx, a := range augments {
		if _, exists := augIdxByName[a.Name]; !exists {
			augIdxByName[a.Name] = idx
		}
	}

	yLocked := make(map[AugLockKey]int)
	lockedItemColorUsed := make(map[int]map[string]int)
	var unmatchedPreFilledAugs []string
	lockedAugCounts := make(map[int]int)
	type augSetKey struct {
		augIdx  int
		setName string
	}
	lockedSetAugCounts := make(map[augSetKey]int)
	lockedSupItems := make(map[int]bool)
	pinnedInlineChoices := make(map[InlineKey]string)

	if len(opts.PreFilledAugments) > 0 && len(effectivePre) > 0 {
		for _, slot := range requiredSlots {
			augEntry, hasAug := opts.PreFilledAugments[slot]
			eqName, hasEq := effectivePre[slot]
			if !hasAug || !hasEq || eqName == "" {
				continue
			}
			i, ok := itemIdxByName[eqName]
			if !ok || len(xByItem[i]) == 0 {
				continue
			}
			it := items[i]
			pairs := flattenPreFilledPairs(augEntry)
			colorCounts := make(map[string]int)
			for _, c := range it.Augments {
				colorCounts[c]++
			}
			usedColorCounts := make(map[string]int)
			lockedYForItem := make(map[AugLockKey]bool)
			swVar, hasSw := swappableBaseSlotVar[slotItemPair{slot: slot, itemIdx: i}]
			usedInlinePos := make(map[int]bool)

			for _, p := range pairs {
				knownColor, augName := p[0], p[1]
				if augName == "" {
					continue
				}
				matchedIdx, found := augIdxByName[augName]
				if !found {
					matchedPos := -1
					matchedOptL := ""
					if opts.EnableInlineAugments && len(it.InlineSlots) > 0 {
						cL := strings.ToLower(strings.TrimSpace(augName))
						kL := strings.ToLower(strings.TrimSpace(knownColor))
						cands := append([]rules.InlineSlot(nil), it.InlineSlots...)
						sort.Slice(cands, func(a, b int) bool {
							aM := strings.ToLower(strings.TrimSpace(cands[a].Type)) == kL
							bM := strings.ToLower(strings.TrimSpace(cands[b].Type)) == kL
							if aM != bM {
								return aM
							}
							return cands[a].Pos < cands[b].Pos
						})
						for _, sl := range cands {
							if usedInlinePos[sl.Pos] {
								continue
							}
							for _, o := range sl.Options {
								if strings.ToLower(strings.TrimSpace(o.Name)) == cL {
									matchedPos = sl.Pos
									matchedOptL = cL
									break
								}
							}
							if matchedPos >= 0 {
								break
							}
						}
					}
					if matchedPos >= 0 {
						usedInlinePos[matchedPos] = true
						pinnedInlineChoices[InlineKey{ItemIdx: i, Pos: matchedPos}] = matchedOptL
					} else {
						unmatchedPreFilledAugs = append(unmatchedPreFilledAugs, fmt.Sprintf("%s (%s)", augName, slot))
					}
					continue
				}

				matchedAug := augments[matchedIdx]
				augTypes := matchedAug.Types
				if len(augTypes) == 0 && matchedAug.Type != "" {
					augTypes = []string{matchedAug.Type}
				}
				matchedColor := ""
				if knownColor != "" && compatAugSets[knownColor][matchedIdx] &&
					usedColorCounts[knownColor] < colorCounts[knownColor] &&
					!lockedYForItem[AugLockKey{AugIdx: matchedIdx, ItemIdx: i, Color: knownColor}] {
					matchedColor = knownColor
				} else {
					for _, c := range it.Augments {
						if usedColorCounts[c] >= colorCounts[c] {
							continue
						}
						if compatAugSets[c][matchedIdx] &&
							rules.AugmentFitsSlot(augTypes, c, matchedAug.Name) &&
							!lockedYForItem[AugLockKey{AugIdx: matchedIdx, ItemIdx: i, Color: c}] {
							matchedColor = c
							break
						}
					}
				}
				if matchedColor != "" {
					yCol := b.AddBinary()
					lk := AugLockKey{AugIdx: matchedIdx, ItemIdx: i, Color: matchedColor}
					yLocked[lk] = yCol
					if hasSw {
						var ex LinExpr
						ex.AddTerm(yCol, 1)
						ex.AddTerm(swVar, -1)
						b.AddEQ(ex, 0)
					} else {
						var ex LinExpr
						ex.AddTerm(yCol, 1)
						b.AddEQ(ex, 1)
					}
					usedColorCounts[matchedColor]++
					if lockedItemColorUsed[i] == nil {
						lockedItemColorUsed[i] = make(map[string]int)
					}
					lockedItemColorUsed[i][matchedColor]++
					lockedYForItem[lk] = true
					lockedAugCounts[matchedIdx]++
					if matchedAug.SuppressSetBonus {
						lockedSupItems[i] = true
					}
					for _, sn := range matchedAug.Sets {
						lockedSetAugCounts[augSetKey{augIdx: matchedIdx, setName: sn}]++
					}
				} else {
					unmatchedPreFilledAugs = append(unmatchedPreFilledAugs, fmt.Sprintf("%s (%s)", augName, slot))
				}
			}
		}
	}

	// Partition unlocked augments into Class 0 (pooled), Class 1 (multi-copy set), Class 2 (suppressing raid)
	u := make(map[int]int)
	qAug := make(map[int]int)
	type augSigEntry struct {
		isQ    bool
		augIdx int
		col    int
	}
	type augSigKey struct {
		sigColors string
		augML     int
	}
	augsBySig := make(map[augSigKey][]augSigEntry)
	sigColorSlice := make(map[augSigKey][]string)
	var class1Augs, class2SuppressAugs []int

	for augIdx, aug := range augments {
		var augSets []string
		for _, s := range aug.Sets {
			if activeSetNames[s] {
				augSets = append(augSets, s)
			}
		}
		if opts.EnableSetAugments && len(aug.Sets) > 0 {
			if aug.SuppressSetBonus {
				if len(augSets) > 0 {
					class2SuppressAugs = append(class2SuppressAugs, augIdx)
				}
				continue
			} else if len(augSets) > 0 || len(aug.Buffs) > 0 {
				class1Augs = append(class1Augs, augIdx)
				continue
			}
		}
		if lockedAugCounts[augIdx] > 0 {
			continue
		}
		var sc []string
		for _, c := range activeColors {
			if compatAugSets[c][augIdx] {
				sc = append(sc, c)
			}
		}
		if len(sc) == 0 {
			continue
		}
		augML := 0
		if opts.PreventAugmentMLBump {
			augML = aug.ML
		}
		uCol := b.AddBinary()
		u[augIdx] = uCol
		sk := augSigKey{sigColors: strings.Join(sc, "|"), augML: augML}
		augsBySig[sk] = append(augsBySig[sk], augSigEntry{isQ: false, augIdx: augIdx, col: uCol})
		sigColorSlice[sk] = sc
	}

	// Inline craftable choices
	inlineChoices := make(map[InlineKey]InlineMeta)
	type colMLKey struct {
		color string
		ml    int
	}
	grantCapTerms := make(map[colMLKey][]int)
	inlineSetTerms := make(map[string][]int)
	inlineItemSetVars := make(map[int][]int)

	if opts.EnableInlineAugments {
		for _, i := range sortedItemIndices {
			it := items[i]
			if len(it.InlineSlots) == 0 {
				continue
			}
			eqExprI := itemEquippedExpr[i]
			itemMLNode := 0
			if opts.PreventAugmentMLBump {
				itemMLNode = it.ML
			}
			for _, sl := range it.InlineSlots {
				pinnedNameL := pinnedInlineChoices[InlineKey{ItemIdx: i, Pos: sl.Pos}]
				type keptOpt struct {
					opt   rules.InlineOption
					isPin bool
				}
				var kept []keptOpt
				seenFP := make(map[string]bool)
				for _, opt := range sl.Options {
					isPin := pinnedNameL != "" && strings.ToLower(strings.TrimSpace(opt.Name)) == pinnedNameL
					var relSets []string
					for _, s := range opt.Sets {
						if activeSetNames[s] {
							relSets = append(relSets, s)
						}
					}
					sort.Strings(relSets)
					hasVal := len(opt.Buffs) > 0 || len(relSets) > 0 || len(opt.GrantAugments) > 0
					if !isPin && !hasVal {
						continue
					}
					if !isPin {
						var bParts []string
						for _, bf := range opt.Buffs {
							bParts = append(bParts, fmt.Sprintf("%s:%s:%.6g", bf.Stat, bf.BonusType, bf.Value))
						}
						sort.Strings(bParts)
						gParts := append([]string(nil), opt.GrantAugments...)
						sort.Strings(gParts)
						fp := strings.Join(bParts, ",") + "|" + strings.Join(relSets, ",") + "|" + strings.Join(gParts, ",")
						if seenFP[fp] {
							continue
						}
						seenFP[fp] = true
					}
					kept = append(kept, keptOpt{opt: opt, isPin: isPin})
				}
				if len(kept) == 0 {
					continue
				}
				var slotEx LinExpr
				for oIdx, ko := range kept {
					cCol := b.AddBinary()
					ik := InlineKey{ItemIdx: i, Pos: sl.Pos, OptIdx: oIdx}
					inlineChoices[ik] = InlineMeta{Col: cCol, ItemIdx: i, SlotType: sl.Type, Opt: ko.opt}
					slotEx.AddTerm(cCol, 1)
					if ko.isPin {
						var pinEx LinExpr
						pinEx.AddTerm(cCol, 1)
						pinEx.AddExpr(eqExprI, -1)
						b.AddEQ(pinEx, 0)
					}
					for _, gCol := range ko.opt.GrantAugments {
						k := colMLKey{color: gCol, ml: itemMLNode}
						grantCapTerms[k] = append(grantCapTerms[k], cCol)
					}
					for _, sn := range ko.opt.Sets {
						inlineSetTerms[sn] = append(inlineSetTerms[sn], cCol)
						inlineItemSetVars[i] = append(inlineItemSetVars[i], cCol)
					}
				}
				slotEx.AddExpr(eqExprI, -1)
				b.AddLE(slotEx, 0)
			}
		}
	}

	// Class 1 & Class 2 set augments
	type setAugTerm struct {
		col   int
		bound int
	}
	setAugSetContrib := make(map[string][]setAugTerm)
	supVars := make(map[int]int)
	supCols := make(map[string]int)
	supDemandTerms := make(map[colMLKey][]int)

	if opts.EnableSetAugments && (len(class1Augs) > 0 || len(class2SuppressAugs) > 0) {
		for _, augIdx := range class1Augs {
			aug := augments[augIdx]
			var compatCols []string
			for _, c := range activeColors {
				if compatAugSets[c][augIdx] {
					compatCols = append(compatCols, c)
				}
			}
			if len(compatCols) == 0 {
				continue
			}
			compatMap := make(map[string]bool, len(compatCols))
			for _, c := range compatCols {
				compatMap[c] = true
			}
			itemSupply := 0
			for _, i := range sortedItemIndices {
				cnt := 0
				for _, col := range items[i].Augments {
					if compatMap[col] {
						cnt++
					}
				}
				used := 0
				if lockedItemColorUsed[i] != nil {
					for col := range compatMap {
						used += lockedItemColorUsed[i][col]
					}
				}
				if cnt-used > 0 {
					itemSupply += cnt - used
				}
			}
			maxTierNeed := 1
			for _, sn := range aug.Sets {
				for m := range sets[sn] {
					if m > maxTierNeed {
						maxTierNeed = m
					}
				}
			}
			bound := maxTierNeed
			if itemSupply < bound {
				bound = itemSupply
			}
			if bound <= 0 {
				continue
			}
			qCol := b.AddInt(0, float64(bound))
			qAug[augIdx] = qCol
			seenSet := make(map[string]bool)
			for _, sn := range aug.Sets {
				if !seenSet[sn] {
					seenSet[sn] = true
					setAugSetContrib[sn] = append(setAugSetContrib[sn], setAugTerm{col: qCol, bound: bound})
				}
			}
			if len(aug.Buffs) > 0 {
				uCol := b.AddBinary()
				u[augIdx] = uCol
				var e1, e2 LinExpr
				e1.AddTerm(uCol, 1)
				e1.AddTerm(qCol, -1)
				b.AddLE(e1, 0)
				e2.AddTerm(qCol, 1)
				e2.AddTerm(uCol, -float64(bound))
				b.AddLE(e2, 0)
			}
			augML := 0
			if opts.PreventAugmentMLBump {
				augML = aug.ML
			}
			sk := augSigKey{sigColors: strings.Join(compatCols, "|"), augML: augML}
			augsBySig[sk] = append(augsBySig[sk], augSigEntry{isQ: true, augIdx: augIdx, col: qCol})
			sigColorSlice[sk] = compatCols
		}

		if len(class2SuppressAugs) > 0 {
			minRML := math.MaxInt
			for _, aIdx := range class2SuppressAugs {
				if augments[aIdx].ML < minRML {
					minRML = augments[aIdx].ML
				}
			}
			for _, i := range sortedItemIndices {
				if lockedSupItems[i] {
					continue
				}
				itemML := items[i].ML
				if opts.PreventAugmentMLBump && itemML < minRML {
					continue
				}
				cnt := make(map[string]int)
				for _, c := range items[i].Augments {
					cnt[c]++
				}
				var freeGen []string
				for _, c := range GenericAugmentColors {
					used := 0
					if lockedItemColorUsed[i] != nil {
						used = lockedItemColorUsed[i][c]
					}
					if cnt[c]-used > 0 {
						freeGen = append(freeGen, c)
					}
				}
				if len(freeGen) == 0 {
					continue
				}
				supCol := b.AddBinary()
				supVars[i] = supCol
				var eqEx LinExpr
				eqEx.AddTerm(supCol, 1)
				eqEx.AddExpr(itemEquippedExpr[i], -1)
				b.AddLE(eqEx, 0)

				if inlCols := inlineItemSetVars[i]; len(inlCols) > 0 {
					var inlEx LinExpr
					for _, ic := range inlCols {
						inlEx.AddTerm(ic, 1)
					}
					inlEx.AddExpr(itemEquippedExpr[i], -1)
					inlEx.AddTerm(supCol, 1)
					b.AddLE(inlEx, 0)
				}

				mlNode := 0
				if opts.PreventAugmentMLBump {
					mlNode = itemML
				}
				if len(freeGen) == 1 {
					k := colMLKey{color: freeGen[0], ml: mlNode}
					supDemandTerms[k] = append(supDemandTerms[k], supCol)
				} else {
					var sumEx LinExpr
					for _, c := range freeGen {
						scCol := b.AddCont(0, highsInf())
						supCols[fmt.Sprintf("%d|%s", i, c)] = scCol
						k := colMLKey{color: c, ml: mlNode}
						supDemandTerms[k] = append(supDemandTerms[k], scCol)
						sumEx.AddTerm(scCol, 1)
					}
					sumEx.AddTerm(supCol, -1)
					b.AddEQ(sumEx, 0)
				}
			}

			totalSupSupply := len(supVars)
			var activeR []int
			for _, aIdx := range class2SuppressAugs {
				aug := augments[aIdx]
				maxTierNeed := 3
				for _, sn := range aug.Sets {
					for m := range sets[sn] {
						if m > maxTierNeed {
							maxTierNeed = m
						}
					}
				}
				alreadyLocked := 0
				for ak, cnt := range lockedSetAugCounts {
					if ak.augIdx == aIdx {
						alreadyLocked += cnt
					}
				}
				remCap := maxTierNeed - alreadyLocked
				if remCap < 0 {
					remCap = 0
				}
				if totalSupSupply < remCap {
					remCap = totalSupSupply
				}
				if remCap <= 0 {
					continue
				}
				qCol := b.AddInt(0, float64(remCap))
				qAug[aIdx] = qCol
				activeR = append(activeR, aIdx)
				seenSet := make(map[string]bool)
				for _, sn := range aug.Sets {
					if !seenSet[sn] {
						seenSet[sn] = true
						setAugSetContrib[sn] = append(setAugSetContrib[sn], setAugTerm{col: qCol, bound: remCap})
					}
				}
			}

			if len(supVars) > 0 && len(activeR) > 0 {
				var cEx LinExpr
				for _, aIdx := range activeR {
					cEx.AddTerm(qAug[aIdx], 1)
				}
				for _, sv := range supVars {
					cEx.AddTerm(sv, -1)
				}
				b.AddEQ(cEx, 0)
				if opts.PreventAugmentMLBump {
					thrMap := make(map[int]bool)
					for _, aIdx := range activeR {
						thrMap[augments[aIdx].ML] = true
					}
					for thr := range thrMap {
						var mlEx LinExpr
						for _, aIdx := range activeR {
							if augments[aIdx].ML >= thr {
								mlEx.AddTerm(qAug[aIdx], 1)
							}
						}
						for ii, sv := range supVars {
							if items[ii].ML >= thr {
								mlEx.AddTerm(sv, -1)
							}
						}
						b.AddLE(mlEx, 0)
					}
				}
			} else if len(supVars) > 0 {
				var zEx LinExpr
				for _, sv := range supVars {
					zEx.AddTerm(sv, 1)
				}
				b.AddEQ(zEx, 0)
			}
		}
	}

	// Filigrees
	fw := make(map[int]int, len(filigrees))
	fm := make(map[int]int, len(filigrees))
	filIdxByName := make(map[string]int, len(filigrees))
	for idx, f := range filigrees {
		if _, exists := filIdxByName[f.Name]; !exists {
			filIdxByName[f.Name] = idx
		}
		fw[idx] = b.AddBinary()
		fm[idx] = b.AddBinary()
	}

	pfFils := opts.PreFilledFiligrees
	if opts.SwapConfig != nil && len(opts.SwapConfig.BaseFiligrees) > 0 {
		pfFils = opts.SwapConfig.BaseFiligrees
	}
	if len(pfFils) > 0 && len(filigrees) > 0 {
		for _, fname := range pfFils["weapon"] {
			if fname == "" {
				continue
			}
			if idx, ok := filIdxByName[fname]; ok {
				var ex LinExpr
				ex.AddTerm(fw[idx], 1)
				b.AddEQ(ex, 1)
			}
		}
		for _, fname := range pfFils["artifact"] {
			if fname == "" {
				continue
			}
			if idx, ok := filIdxByName[fname]; ok {
				var ex LinExpr
				ex.AddTerm(fm[idx], 1)
				b.AddEQ(ex, 1)
			}
		}
	}

	// Set bonuses
	xItemsBySet := make(map[string]map[int]bool)
	xBySet := make(map[string][]int)
	for _, i := range sortedItemIndices {
		if lockedSupItems[i] {
			continue
		}
		seenSet := make(map[string]bool)
		for _, sn := range items[i].Sets {
			if !seenSet[sn] {
				seenSet[sn] = true
				if xItemsBySet[sn] == nil {
					xItemsBySet[sn] = make(map[int]bool)
				}
				xItemsBySet[sn][i] = true
				for _, k := range xByItem[i] {
					xBySet[sn] = append(xBySet[sn], x[k])
				}
			}
		}
	}
	filBySet := make(map[string][]int)
	for idx, f := range filigrees {
		fSets := f.Sets
		if len(fSets) == 0 && f.Set != "" {
			fSets = []string{f.Set}
		}
		seen := make(map[string]bool)
		for _, k := range fSets {
			if k != "" && !seen[k] {
				seen[k] = true
				filBySet[k] = append(filBySet[k], idx)
			}
		}
	}

	setPiecesExprAndMax := func(k string) (LinExpr, int) {
		itemsK := xItemsBySet[k]
		augC := setAugSetContrib[k]
		inlC := inlineSetTerms[k]
		lockedAugK := 0
		for ak, cnt := range lockedSetAugCounts {
			if ak.setName == k {
				lockedAugK += cnt
			}
		}
		filK := filBySet[k]
		maxP := len(itemsK) + 2*len(filK) + len(inlC) + lockedAugK
		for _, t := range augC {
			maxP += t.bound
		}

		var pieces LinExpr
		for _, col := range xBySet[k] {
			pieces.AddTerm(col, 1)
		}
		for i := range itemsK {
			if supCol, ok := supVars[i]; ok {
				pieces.AddTerm(supCol, -1)
			}
		}
		for _, t := range augC {
			pieces.AddTerm(t.col, 1)
		}
		for _, col := range inlC {
			pieces.AddTerm(col, 1)
		}
		pieces.Const += float64(lockedAugK)
		for _, fIdx := range filK {
			pieces.AddTerm(fw[fIdx], 1)
			pieces.AddTerm(fm[fIdx], 1)
		}
		return pieces, maxP
	}

	wVars := make(map[SetTierKey]int)
	setPiecesExprs := make(map[string]LinExpr)
	for k, tiers := range sets {
		pieces, maxPieces := setPiecesExprAndMax(k)
		var survivingTiers []int
		for m, buffs := range tiers {
			if len(buffs) > 0 && maxPieces >= m {
				survivingTiers = append(survivingTiers, m)
			}
		}
		if len(survivingTiers) == 0 {
			continue
		}
		sort.Ints(survivingTiers)
		setPiecesExprs[k] = pieces
		for _, m := range survivingTiers {
			wCol := b.AddBinary()
			wVars[SetTierKey{SetName: k, Pieces: m}] = wCol
			var cEx LinExpr
			cEx.AddTerm(wCol, float64(m))
			cEx.AddExpr(pieces, -1)
			b.AddLE(cEx, 0)
		}
	}

	if opts.SwapConfig != nil && opts.SwapConfig.PreserveCoreSets {
		for _, ct := range opts.SwapConfig.CoreSetTiers {
			piecesK, ok := setPiecesExprs[ct.SetName]
			if !ok {
				piecesK, _ = setPiecesExprAndMax(ct.SetName)
			}
			b.AddGE(piecesK, float64(ct.Pieces))
		}
	}

	// Slot occupancy & item uniqueness
	for _, slot := range requiredSlots {
		if ringCollapsed && (slot == "Ring_1" || slot == "Ring_2") {
			continue
		}
		if len(xBySlot[slot]) > 0 {
			var ex LinExpr
			for _, k := range xBySlot[slot] {
				ex.AddTerm(x[k], 1)
			}
			b.AddLE(ex, 1)
		}
	}
	if ringCollapsed && len(xBySlot["Ring"]) > 0 {
		var ex LinExpr
		for _, k := range xBySlot["Ring"] {
			ex.AddTerm(x[k], 1)
		}
		b.AddLE(ex, 2)
	}
	for _, i := range sortedItemIndices {
		b.AddLE(itemEquippedExpr[i], 1)
	}

	// Minor artifact constraint
	var minorItemIndices []int
	for _, i := range sortedItemIndices {
		if items[i].Minor {
			minorItemIndices = append(minorItemIndices, i)
		}
	}
	lockedNonMinorSlots := make(map[string]bool)
	lockedMinorCount := 0
	for xk := range lockedVars {
		if items[xk.ItemIdx].Minor {
			lockedMinorCount++
		} else {
			lockedNonMinorSlots[xk.Slot] = true
		}
	}
	var minorVars []int
	hasUnblockedMinor := false
	for _, i := range minorItemIndices {
		for _, k := range xByItem[i] {
			minorVars = append(minorVars, x[k])
			if k.Slot == "Ring" {
				if !lockedNonMinorSlots["Ring_1"] || !lockedNonMinorSlots["Ring_2"] {
					hasUnblockedMinor = true
				}
			} else if !lockedNonMinorSlots[k.Slot] {
				hasUnblockedMinor = true
			}
		}
	}
	if len(minorVars) > 0 && (lockedMinorCount > 0 || hasUnblockedMinor) {
		var ex LinExpr
		for _, col := range minorVars {
			ex.AddTerm(col, 1)
		}
		rhs := 1.0
		if lockedMinorCount > 1 {
			rhs = float64(lockedMinorCount)
		}
		if swapMode && lockedMinorCount == 0 {
			b.AddLE(ex, rhs)
		} else {
			b.AddEQ(ex, rhs)
		}
	}

	// Weapon1 always required (unless swap mode pins Weapon1 empty); Handwraps lock Weapon2; requireWeapon2
	w1PinnedEmpty := swapMode && effectivePre["Weapon1"] == "" && !containsStr(opts.SwapConfig.AllowedSwapSlots, "Weapon1")
	if reqSlotSet["Weapon1"] && len(xBySlot["Weapon1"]) > 0 && !w1PinnedEmpty {
		var ex LinExpr
		for _, k := range xBySlot["Weapon1"] {
			ex.AddTerm(x[k], 1)
		}
		b.AddEQ(ex, 1)
	}
	var hwW1, hwW2 []int
	for _, k := range xBySlot["Weapon1"] {
		if strings.EqualFold(items[k.ItemIdx].WeaponType, "handwraps") {
			hwW1 = append(hwW1, x[k])
		}
	}
	for _, k := range xBySlot["Weapon2"] {
		if strings.EqualFold(items[k.ItemIdx].WeaponType, "handwraps") {
			hwW2 = append(hwW2, x[k])
		}
	}
	if len(hwW1) > 0 && len(xBySlot["Weapon2"]) > 0 {
		var ex LinExpr
		for _, k := range xBySlot["Weapon2"] {
			ex.AddTerm(x[k], 1)
		}
		for _, col := range hwW1 {
			ex.AddTerm(col, 1)
		}
		b.AddLE(ex, 1)
	}
	if len(hwW2) > 0 && len(xBySlot["Weapon1"]) > 0 {
		var ex LinExpr
		for _, k := range xBySlot["Weapon1"] {
			ex.AddTerm(x[k], 1)
		}
		for _, col := range hwW2 {
			ex.AddTerm(col, 1)
		}
		b.AddLE(ex, 1)
	}
	w2PinnedEmpty := swapMode && effectivePre["Weapon2"] == "" && !containsStr(opts.SwapConfig.AllowedSwapSlots, "Weapon2")
	if requireWeapon2 && reqSlotSet["Weapon2"] && len(xBySlot["Weapon2"]) > 0 && !w2PinnedEmpty {
		var ex LinExpr
		for _, k := range xBySlot["Weapon2"] {
			ex.AddTerm(x[k], 1)
		}
		b.AddEQ(ex, 1)
	}

	// Raid item limit (includes raid items AND raid augments such as Soulforge
	// and Lamordia raid-memento augments, unless RaidAugmentPolicy == "allow"
	// explicitly overrides it)
	if opts.RaidItemLimit != nil && *opts.RaidItemLimit >= 0 {
		var raidEx LinExpr
		hasRaid := false
		for _, i := range sortedItemIndices {
			if items[i].IsRaid {
				for _, k := range xByItem[i] {
					raidEx.AddTerm(x[k], 1)
					hasRaid = true
				}
			}
		}
		lockedRaid := 0
		for xk := range lockedVars {
			if items[xk.ItemIdx].IsRaid {
				lockedRaid++
			}
		}
		if opts.RaidAugmentPolicy != "allow" {
			for augIdx, uCol := range u {
				if augments[augIdx].IsRaid || augments[augIdx].RareSource == "raid_memento" {
					raidEx.AddTerm(uCol, 1)
					hasRaid = true
				}
			}
			for augIdx, qCol := range qAug {
				if augments[augIdx].IsRaid || augments[augIdx].RareSource == "raid_memento" {
					raidEx.AddTerm(qCol, 1)
					hasRaid = true
				}
			}
			for augIdx, cnt := range lockedAugCounts {
				if augments[augIdx].IsRaid || augments[augIdx].RareSource == "raid_memento" {
					lockedRaid += cnt
				}
			}
		}
		if hasRaid {
			lim := *opts.RaidItemLimit
			if lockedRaid > lim {
				lim = lockedRaid
			}
			b.AddLE(raidEx, float64(lim))
		}
	}

	// Rare item limit (optional cap from Advanced Tuning)
	if opts.RareItemLimit != nil && *opts.RareItemLimit >= 0 {
		var rareEx LinExpr
		hasRare := false
		for _, i := range sortedItemIndices {
			if items[i].IsRare {
				for _, k := range xByItem[i] {
					rareEx.AddTerm(x[k], 1)
					hasRare = true
				}
			}
		}
		lockedRare := 0
		for xk := range lockedVars {
			if items[xk.ItemIdx].IsRare {
				lockedRare++
			}
		}
		if hasRare {
			lim := *opts.RareItemLimit
			if lockedRare > lim {
				lim = lockedRare
			}
			b.AddLE(rareEx, float64(lim))
		}
	}

	// Max combined ASF
	if opts.MaxASF != nil {
		var asfEx LinExpr
		hasASF := false
		for k, col := range x {
			asfV := items[k.ItemIdx].ASF
			if asfV > 0 && (k.Slot == "Armor" || k.Slot == "Weapon2") {
				asfEx.AddTerm(col, float64(asfV))
				hasASF = true
			}
		}
		if hasASF {
			lockedASF := 0
			for xk := range lockedVars {
				if xk.Slot == "Armor" || xk.Slot == "Weapon2" {
					lockedASF += items[xk.ItemIdx].ASF
				}
			}
			effMax := *opts.MaxASF
			if lockedASF > effMax {
				effMax = lockedASF
				hardSlotNotes = append(hardSlotNotes, fmt.Sprintf(
					"Locked items have combined Arcane Spell Failure %d%%, exceeding limit %d%%.",
					lockedASF, *opts.MaxASF,
				))
			}
			b.AddLE(asfEx, float64(effMax))
		}
	}

	// Augment supply/demand flow equations
	mlNodes := []int{0}
	if opts.PreventAugmentMLBump {
		mlMap := make(map[int]bool)
		for _, i := range sortedItemIndices {
			mlMap[items[i].ML] = true
		}
		mlNodes = make([]int, 0, len(mlMap))
		for m := range mlMap {
			mlNodes = append(mlNodes, m)
		}
		sort.Ints(mlNodes)
	}
	demandTerms := make(map[colMLKey][]int)
	for k, lst := range supDemandTerms {
		demandTerms[k] = append(demandTerms[k], lst...)
	}
	demandConst := make(map[colMLKey]float64)

	if len(opts.ReservedAugmentSlots) > 0 {
		resColors := make([]string, 0, len(opts.ReservedAugmentSlots))
		for c, cnt := range opts.ReservedAugmentSlots {
			if cnt > 0 {
				resColors = append(resColors, c)
			}
		}
		sort.Strings(resColors)
		for _, rc := range resColors {
			cnt := float64(opts.ReservedAugmentSlots[rc])
			var targetNodes []colMLKey
			for _, c := range activeColors {
				if rules.AugmentFitsSlot([]string{rc}, c, "Reserved "+rc) {
					for _, mlN := range mlNodes {
						targetNodes = append(targetNodes, colMLKey{color: c, ml: mlN})
					}
				}
			}
			if len(targetNodes) == 0 {
				var impossible LinExpr
				b.AddGE(impossible, cnt)
				continue
			}
			if len(targetNodes) == 1 {
				demandConst[targetNodes[0]] += cnt
			} else {
				var flowEx LinExpr
				for _, tn := range targetNodes {
					rCol := b.AddCont(0, highsInf())
					flowEx.AddTerm(rCol, 1)
					demandTerms[tn] = append(demandTerms[tn], rCol)
				}
				b.AddEQ(flowEx, cnt)
			}
		}
	}

	sigKeys := make([]augSigKey, 0, len(augsBySig))
	for sk := range augsBySig {
		sigKeys = append(sigKeys, sk)
	}
	sort.Slice(sigKeys, func(a, b int) bool {
		sa, sb := sigColorSlice[sigKeys[a]], sigColorSlice[sigKeys[b]]
		if len(sa) != len(sb) {
			return len(sa) < len(sb)
		}
		if sigKeys[a].sigColors != sigKeys[b].sigColors {
			return sigKeys[a].sigColors < sigKeys[b].sigColors
		}
		return sigKeys[a].augML < sigKeys[b].augML
	})

	for _, sk := range sigKeys {
		augEntries := augsBySig[sk]
		supplyCols := make([]int, len(augEntries))
		for idx, ae := range augEntries {
			supplyCols[idx] = ae.col
		}
		var targetNodes []colMLKey
		for _, c := range sigColorSlice[sk] {
			for _, mlN := range mlNodes {
				if !opts.PreventAugmentMLBump || mlN >= sk.augML {
					targetNodes = append(targetNodes, colMLKey{color: c, ml: mlN})
				}
			}
		}
		if len(targetNodes) == 0 {
			var ex LinExpr
			for _, sc := range supplyCols {
				ex.AddTerm(sc, 1)
			}
			b.AddEQ(ex, 0)
			continue
		}
		if len(targetNodes) == 1 {
			demandTerms[targetNodes[0]] = append(demandTerms[targetNodes[0]], supplyCols...)
		} else {
			var flowEx LinExpr
			for _, tn := range targetNodes {
				fCol := b.AddCont(0, highsInf())
				flowEx.AddTerm(fCol, 1)
				demandTerms[tn] = append(demandTerms[tn], fCol)
			}
			for _, sc := range supplyCols {
				flowEx.AddTerm(sc, -1)
			}
			b.AddEQ(flowEx, 0)
		}
	}

	itemColorCounts := make(map[int]map[string]int, len(sortedItemIndices))
	for _, i := range sortedItemIndices {
		cnt := make(map[string]int)
		for _, c := range items[i].Augments {
			cnt[c]++
		}
		itemColorCounts[i] = cnt
	}

	for _, c := range activeColors {
		for _, mlN := range mlNodes {
			k := colMLKey{color: c, ml: mlN}
			dCols := demandTerms[k]
			dConst := demandConst[k]
			if len(dCols) == 0 && dConst == 0 {
				continue
			}
			var ex LinExpr
			ex.Const = dConst
			for _, dc := range dCols {
				ex.AddTerm(dc, 1)
			}
			for _, i := range sortedItemIndices {
				if opts.PreventAugmentMLBump && items[i].ML != mlN {
					continue
				}
				used := 0
				if lockedItemColorUsed[i] != nil {
					used = lockedItemColorUsed[i][c]
				}
				freeCnt := itemColorCounts[i][c] - used
				if freeCnt > 0 {
					for _, xk := range xByItem[i] {
						ex.AddTerm(x[xk], -float64(freeCnt))
					}
				}
			}
			for _, gc := range grantCapTerms[k] {
				ex.AddTerm(gc, -1)
			}
			b.AddLE(ex, 0)
		}
	}

	// Filigree slot caps
	if len(filigrees) > 0 {
		var fwEx LinExpr
		for _, col := range fw {
			fwEx.AddTerm(col, 1)
		}
		weaponCap := MaxWeaponFiligrees
		if opts.WeaponSlots != nil {
			ws := *opts.WeaponSlots
			if ws < 0 {
				ws = 0
			}
			if ws < weaponCap {
				weaponCap = ws
			}
		}
		if pfFils != nil && len(pfFils["weapon"]) > weaponCap {
			weaponCap = len(pfFils["weapon"])
		}
		b.AddLE(fwEx, float64(weaponCap))

		lockedArtCount := 0
		if pfFils != nil {
			lockedArtCount = len(pfFils["artifact"])
		}
		var fmEx LinExpr
		for _, col := range fm {
			fmEx.AddTerm(col, 1)
		}
		if len(minorItemIndices) > 0 {
			for _, i := range minorItemIndices {
				capVal := minorFiligreeCap(items[i])
				slotsForItem := capVal
				if opts.ArtSlots != nil {
					as := *opts.ArtSlots
					if as < 0 {
						as = 0
					}
					if as < slotsForItem {
						slotsForItem = as
					}
				}
				if lockedArtCount > slotsForItem {
					slotsForItem = lockedArtCount
				}
				fmEx.AddExpr(itemEquippedExpr[i], -float64(slotsForItem))
			}
		}
		b.AddLE(fmEx, 0)
	}

	// Sources & Upper Bounds
	var activeInline map[InlineKey]InlineMeta
	if opts.EnableInlineAugments {
		activeInline = inlineChoices
	}
	sources := buildSources(items, sets, augments, filigrees, x, yLocked, u, fw, fm, wVars, activeInline)
	ubAll := computeStatUpperBounds(sources, items, requiredSlots, caps, true, baselineByStatBT)
	ubNofil := computeStatUpperBounds(sources, items, requiredSlots, caps, false, baselineByStatBT)

	var colorlessNotes []string
	if opts.MaximizeColorlessFirst {
		colorlessAugNames := make(map[string]bool)
		for _, a := range augments {
			isC := rules.ColorlessAugmentNamePattern.MatchString(strings.TrimSpace(a.Name))
			if !isC {
				types := a.Types
				if len(types) == 0 && a.Type != "" {
					types = []string{a.Type}
				}
				for _, t := range types {
					if strings.EqualFold(strings.TrimSpace(t), "colorless") {
						isC = true
						break
					}
				}
			}
			if isC {
				colorlessAugNames[a.Name] = true
			}
		}
		sourcesByStat := make(map[string][]struct {
			bt   string
			list []SourceEntry
		})
		colorlessOverrides := make(map[StatBTKey]float64)
		for k, srclist := range sources {
			sourcesByStat[k.Stat] = append(sourcesByStat[k.Stat], struct {
				bt   string
				list []SourceEntry
			}{bt: k.BonusType, list: srclist})
			t, ok := tierOf[k.Stat]
			if !ok || t < 3 {
				continue
			}
			maxItem, maxColorless := 0.0, 0.0
			for _, e := range srclist {
				if e.Origin == OriginItem && e.Val > maxItem {
					maxItem = e.Val
				}
				if e.Origin == OriginAugment && colorlessAugNames[e.SourceName] && e.Val > maxColorless {
					maxColorless = e.Val
				}
			}
			if maxColorless > 0 && maxColorless >= maxItem-1 {
				colorlessOverrides[k] = maxColorless
			}
		}
		if len(colorlessOverrides) > 0 {
			augBudget := augmentSlotBudget(items, requiredSlots)
			for _, ubDict := range []map[string]float64{ubAll, ubNofil} {
				for stat := range ubDict {
					if t, ok := tierOf[stat]; !ok || t < 3 {
						continue
					}
					replacement := 0.0
					seenBTs := make(map[string]bool)
					for _, pair := range sourcesByStat[stat] {
						seenBTs[pair.bt] = true
						k := StatBTKey{Stat: stat, BonusType: pair.bt}
						bVal := baselineByStatBT[k]
						if len(pair.list) == 0 && bVal <= 0 {
							continue
						}
						if ov, ok := colorlessOverrides[k]; ok {
							replacement += math.Max(ov, bVal)
						} else if rules.IsStacking(pair.bt) {
							replacement += bVal + stackingFamilyBound(pair.list, requiredSlots, augBudget)
						} else {
							gm := 0.0
							for _, e := range pair.list {
								if e.Val > gm {
									gm = e.Val
								}
							}
							replacement += math.Max(gm, bVal)
						}
					}
					for bKey, bVal := range baselineByStatBT {
						if bKey.Stat == stat && !seenBTs[bKey.BonusType] {
							replacement += bVal
						}
					}
					if replacement > 0 {
						if c, ok := caps[stat]; ok && c < replacement {
							replacement = c
						}
						if replacement < UBFloor {
							replacement = UBFloor
						}
						ubDict[stat] = replacement
					}
				}
			}
			for k, augVal := range colorlessOverrides {
				maxItem := 0.0
				for _, e := range sources[k] {
					if e.Origin == OriginItem && e.Val > maxItem {
						maxItem = e.Val
					}
				}
				colorlessNotes = append(colorlessNotes, fmt.Sprintf("'%s' (%s): colorless augment covers %.0f of max %.0f", k.Stat, k.BonusType, augVal, maxItem))
			}
			sort.Strings(colorlessNotes)
		}
	}

	var usableEntries []rules.PriorityEntry
	var unmatched []string
	for _, e := range entries {
		if _, ok := ubAll[e.Stat]; ok {
			usableEntries = append(usableEntries, e)
		} else {
			unmatched = append(unmatched, e.Stat)
		}
	}
	weights := ComputeTierWeights(usableEntries)
	flatWeights := make(map[string]float64)
	for _, tm := range weights {
		for s, w := range tm {
			flatWeights[s] = w
		}
	}

	notes := append([]string(nil), hardSlotNotes...)
	if len(colorlessNotes) > 0 {
		notes = append(notes, "Maximize colorless first: "+strings.Join(colorlessNotes, "; "))
	}
	if len(unmatchedPreFilledAugs) > 0 {
		notes = append(notes, "Pre-filled augment(s) not credited (no matching augment data found): "+strings.Join(unmatchedPreFilledAugs, ", "))
	}

	// z (display truth) and z_nofil
	allStatBTMap := make(map[StatBTKey]bool, len(sources)+len(baselineByStatBT))
	for k := range sources {
		allStatBTMap[k] = true
	}
	for k := range baselineByStatBT {
		allStatBTMap[k] = true
	}
	allStatBTKeys := make([]StatBTKey, 0, len(allStatBTMap))
	for k := range allStatBTMap {
		allStatBTKeys = append(allStatBTKeys, k)
	}
	sort.Slice(allStatBTKeys, func(a, b int) bool {
		if allStatBTKeys[a].Stat != allStatBTKeys[b].Stat {
			return allStatBTKeys[a].Stat < allStatBTKeys[b].Stat
		}
		return allStatBTKeys[a].BonusType < allStatBTKeys[b].BonusType
	})

	z := make(map[StatBTKey]int)
	zNofil := make(map[StatBTKey]int)
	zExprs := make(map[StatBTKey]LinExpr)
	zConst := make(map[StatBTKey]float64)
	dVars := make(map[StatBTKey][]BucketEntry)
	dnVars := make(map[StatBTKey][]BucketEntry)
	zEffExpr := make(map[StatBTKey]LinExpr)
	zNofilEffExpr := make(map[StatBTKey]LinExpr)
	var equivTieBonus LinExpr

	equivByStatBT := make(map[StatBTKey][]rules.BonusEquivalenceRule)
	for _, r := range opts.BonusEquivalenceRules {
		stL := strings.ToLower(strings.TrimSpace(r.Stat))
		btC := rules.NormBonus(r.BonusType)
		if stL == "" || btC == "" || r.MaxVal <= r.MinVal {
			continue
		}
		ek := StatBTKey{Stat: stL, BonusType: btC}
		equivByStatBT[ek] = append(equivByStatBT[ek], r)
	}
	applyEquivToBuckets := func(buckets []BucketEntry, ek StatBTKey) (LinExpr, bool, float64) {
		rList := equivByStatBT[ek]
		if len(rList) == 0 {
			return LinExpr{}, false, 0
		}
		var ex LinExpr
		maxTarget := 0.0
		for _, be := range buckets {
			eff := be.Val
			for _, r := range rList {
				if be.Val >= r.MinVal-1e-9 && be.Val <= r.MaxVal+1e-9 && r.MaxVal > eff {
					eff = r.MaxVal
				}
				if r.MaxVal > maxTarget {
					maxTarget = r.MaxVal
				}
			}
			ex.AddTerm(be.DCol, eff)
		}
		return ex, true, maxTarget
	}

	for _, k := range allStatBTKeys {
		srclist := sources[k]
		bVal := baselineByStatBT[k]
		if len(srclist) == 0 && bVal <= 0 {
			continue
		}
		zCol := b.AddCont(0, highsInf())
		z[k] = zCol

		if rules.IsStacking(k.BonusType) {
			var rhs LinExpr
			rhs.Const = bVal
			for _, se := range srclist {
				rhs.AddTerm(se.Col, se.Val)
			}
			zExprs[k] = rhs
			zConst[k] = bVal
			var eq LinExpr
			eq.AddTerm(zCol, 1)
			eq.AddExpr(rhs, -1)
			b.AddEQ(eq, 0)
		} else {
			entryList, deltas := buildBucketedSelectors(b, srclist, bVal)
			dVars[k] = entryList
			zExprs[k] = deltas
			var eq LinExpr
			eq.AddTerm(zCol, 1)
			eq.AddExpr(deltas, -1)
			b.AddEQ(eq, 0)
			if effEx, hasEq, maxT := applyEquivToBuckets(entryList, StatBTKey{Stat: strings.ToLower(k.Stat), BonusType: k.BonusType}); hasEq {
				zEffExpr[k] = effEx
				if maxT > 0 {
					equivTieBonus.AddTerm(zCol, 1e-4/maxT)
				}
			}
		}

		t, hasT := tierOf[k.Stat]
		hasFil := false
		for _, se := range srclist {
			if se.Origin == OriginFiligree {
				hasFil = true
				break
			}
		}
		if !hasT || t < 2 || !hasFil {
			zNofil[k] = zCol
			if effEx, ok := zEffExpr[k]; ok {
				zNofilEffExpr[k] = effEx
			}
			continue
		}
		var sub []SourceEntry
		for _, se := range srclist {
			if se.Origin != OriginFiligree {
				sub = append(sub, se)
			}
		}
		znCol := b.AddCont(0, highsInf())
		if len(sub) == 0 {
			var eq LinExpr
			eq.AddTerm(znCol, 1)
			b.AddEQ(eq, bVal)
		} else if rules.IsStacking(k.BonusType) {
			var eq LinExpr
			eq.AddTerm(znCol, 1)
			for _, se := range sub {
				eq.AddTerm(se.Col, -se.Val)
			}
			b.AddEQ(eq, bVal)
		} else {
			dnList, dnDeltas := buildBucketedSelectors(b, sub, bVal)
			dnVars[k] = dnList
			var eq LinExpr
			eq.AddTerm(znCol, 1)
			eq.AddExpr(dnDeltas, -1)
			b.AddEQ(eq, 0)
			if effEx, hasEq, _ := applyEquivToBuckets(dnList, StatBTKey{Stat: strings.ToLower(k.Stat), BonusType: k.BonusType}); hasEq {
				zNofilEffExpr[k] = effEx
			}
		}
		zNofil[k] = znCol
	}

	byStat := make(map[string][]string)
	for k := range z {
		byStat[k.Stat] = append(byStat[k.Stat], k.BonusType)
	}

	// n_s normalized attainment (and per_point raw attainment + even-parity support)
	n := make(map[string]int)
	zGainCols := make(map[string]int)
	perPointTiers := make(map[int]bool)
	perPointTierUB := make(map[int]float64)
	statExprs := make(map[string]LinExpr)
	toleranceByStat := make(map[string]float64)
	var parityTieBonus LinExpr
	upperBounds := make(map[string]float64)
	headroom := make(map[string]float64)
	for _, e := range usableEntries {
		stat := e.Stat
		if _, exists := n[stat]; exists {
			continue
		}
		if e.WeightUnit == "per_point" {
			perPointTiers[e.Tier] = true
		}
		if e.Tolerance != nil && *e.Tolerance > 0 {
			toleranceByStat[stat] = *e.Tolerance
		}

		tier := e.Tier
		srcMap := zNofil
		effMap := zNofilEffExpr
		ub := ubNofil[stat]
		if ub == 0 {
			ub = UBFloor
		}
		if tier == 1 {
			srcMap = z
			effMap = zEffExpr
			ub = ubAll[stat]
		}
		var totalEx LinExpr
		var trueTotalEx LinExpr
		for _, bt := range byStat[stat] {
			sk := StatBTKey{Stat: stat, BonusType: bt}
			if effEx, hasEff := effMap[sk]; hasEff {
				totalEx.AddExpr(effEx, 1)
			} else if zc, ok := srcMap[sk]; ok {
				totalEx.AddTerm(zc, 1)
			}
			if zc, ok := z[sk]; ok {
				trueTotalEx.AddTerm(zc, 1)
			}
		}
		statExprs[stat] = trueTotalEx
		bTot := baselineTotals[stat]
		hr := math.Max(0.0, ub-bTot)

		// Optional even-parity transformation: rewards complete +2 modifier steps.
		effTotalEx := totalEx
		effBTot := bTot
		effUB := ub
		effHR := hr
		if e.Parity == "even" {
			baseScore := 0.0
			if e.BaseScore != nil {
				baseScore = float64(*e.BaseScore)
			}
			cappedEx := totalEx
			if e.Cap != nil {
				capCol := b.AddCont(0, *e.Cap)
				var capLe LinExpr
				capLe.AddTerm(capCol, 1)
				capLe.AddExpr(totalEx, -1)
				b.AddLE(capLe, 0)
				cappedEx = LinExpr{Terms: []Term{{Col: capCol, Coeff: 1}}}
			}
			maxM := math.Floor((baseScore + ub) / 2.0)
			mCol := b.AddInt(0, maxM)
			var parLe LinExpr
			parLe.AddTerm(mCol, 2.0)
			parLe.AddExpr(cappedEx, -1)
			b.AddLE(parLe, baseScore)

			basePairs := math.Floor(baseScore / 2.0)
			var parGainEx LinExpr
			parGainEx.AddTerm(mCol, 2.0)
			parGainEx.Const = -2.0 * basePairs
			effTotalEx = parGainEx

			effBTot = 2.0*math.Floor((baseScore+bTot)/2.0) - 2.0*basePairs
			effUB = 2.0*math.Floor((baseScore+ub)/2.0) - 2.0*basePairs
			effHR = math.Max(0.0, effUB-effBTot)

			parityTieBonus.AddExpr(trueTotalEx, 1e-5)
		}

		if perPointTiers[tier] {
			gCol := b.AddCont(0, math.Max(0.0, effHR))
			if effHR > 1e-9 {
				var eq LinExpr
				eq.AddTerm(gCol, 1)
				eq.AddExpr(effTotalEx, -1)
				b.AddLE(eq, -effBTot)
			} else {
				var eq LinExpr
				eq.AddTerm(gCol, 1)
				b.AddEQ(eq, 0)
			}
			zGainCols[stat] = gCol
			if w, ok := weights[tier][stat]; ok {
				perPointTierUB[tier] += w * math.Max(0.0, effHR)
			}
		}

		nCol := b.AddCont(0, 1.0)
		if effBTot <= 0.0 {
			if effUB <= 0.0 {
				var eq LinExpr
				eq.AddTerm(nCol, 1)
				b.AddEQ(eq, 0)
			} else {
				var eq LinExpr
				eq.AddTerm(nCol, effUB)
				eq.AddExpr(effTotalEx, -1)
				b.AddLE(eq, 0)
			}
		} else if effHR > 1e-9 {
			var eq LinExpr
			eq.AddTerm(nCol, effHR)
			eq.AddExpr(effTotalEx, -1)
			b.AddLE(eq, -effBTot)
		} else {
			val := 0.0
			if effUB > 0 && effBTot >= effUB-1e-6 {
				val = 1.0
			}
			var eq LinExpr
			eq.AddTerm(nCol, 1)
			b.AddEQ(eq, val)
		}
		n[stat] = nCol
		upperBounds[stat] = ub
		headroom[stat] = hr

		if tier >= 2 && ub <= UBFloor && ubAll[stat] > UBFloor {
			notes = append(notes, fmt.Sprintf("'%s' (tier %d) is only obtainable from filigrees, which tiers 2+ do not consider; it contributes 0 to its tier goal.", stat, tier))
		}
	}

	// Stage-0 minimum floor slacks
	floorSlack := make(map[string]int)
	floorTargets := make(map[string]float64)
	var floorGoalExpr LinExpr
	hasFloors := false
	for _, e := range entries {
		if e.MinFloor == nil || *e.MinFloor <= 0 {
			continue
		}
		if _, exists := floorSlack[e.Stat]; exists {
			continue
		}
		reqFl := float64(*e.MinFloor)
		hasFloors = true
		floorTargets[e.Stat] = reqFl
		slCol := b.AddCont(0, reqFl)
		floorSlack[e.Stat] = slCol
		var eq LinExpr
		for _, bt := range byStat[e.Stat] {
			if zc, ok := z[StatBTKey{Stat: e.Stat, BonusType: bt}]; ok {
				eq.AddTerm(zc, 1)
			}
		}
		eq.AddTerm(slCol, 1)
		b.AddGE(eq, reqFl)

		wf := (1.0 + 0.1*math.Max(0, float64(6-e.Tier))) / (1.0 + 0.1*float64(e.Order))
		floorGoalExpr.AddTerm(slCol, -(wf / reqFl))
	}
	var floorGoalPtr *LinExpr
	if hasFloors {
		floorGoalPtr = &floorGoalExpr
	}

	// Tier-4 breadth binaries
	present := make(map[string]int)
	for _, e := range usableEntries {
		if e.Tier != 4 {
			continue
		}
		if _, exists := present[e.Stat]; exists {
			continue
		}
		stat := e.Stat
		pCol := b.AddBinary()
		if theta, isWpn := WeaponTier4Baselines[strings.ToLower(stat)]; isWpn {
			var eq LinExpr
			eq.AddTerm(pCol, theta)
			for _, bt := range byStat[stat] {
				if zc, ok := z[StatBTKey{Stat: stat, BonusType: bt}]; ok {
					eq.AddTerm(zc, -1)
				}
			}
			b.AddLE(eq, 0)
		} else {
			var indCols []int
			for _, bt := range byStat[stat] {
				k := StatBTKey{Stat: stat, BonusType: bt}
				if rules.IsStacking(bt) {
					for _, se := range sources[k] {
						if se.Val > 0 {
							indCols = append(indCols, se.Col)
						}
					}
				} else {
					for _, be := range dVars[k] {
						if be.Val > 0 && len(be.SrcCols) > 0 {
							indCols = append(indCols, be.DCol)
						}
					}
				}
			}
			if e.Cap != nil && baselineTotals[stat] >= *e.Cap {
				var eq LinExpr
				eq.AddTerm(pCol, 1)
				b.AddEQ(eq, 1)
			} else if len(indCols) > 0 {
				var eq LinExpr
				eq.AddTerm(pCol, 1)
				for _, ic := range indCols {
					eq.AddTerm(ic, -1)
				}
				b.AddLE(eq, 0)
			} else {
				var eq LinExpr
				eq.AddTerm(pCol, 1)
				b.AddEQ(eq, 0)
			}
		}
		present[stat] = pCol
	}

	// Goal expressions G_t
	goals := make(map[int]LinExpr, len(weights))
	for tier, tw := range weights {
		var gEx LinExpr
		wSum := 0.0
		for s, w := range tw {
			wSum += w
			if perPointTiers[tier] {
				if gc, ok := zGainCols[s]; ok {
					gEx.AddTerm(gc, w)
				}
			} else if nc, ok := n[s]; ok {
				gEx.AddTerm(nc, w)
			}
		}
		if tier == 4 && !perPointTiers[tier] {
			breadthScale := 1.0 + wSum
			for s := range tw {
				if pc, ok := present[s]; ok {
					gEx.AddTerm(pc, breadthScale)
				}
			}
		}
		goals[tier] = gEx
	}

	// Consolidation penalties
	var penaltyItem LinExpr
	for _, col := range x {
		penaltyItem.AddTerm(col, 1)
	}
	var penaltyDup LinExpr
	for k, srclist := range sources {
		if rules.IsStacking(k.BonusType) {
			continue
		}
		hasNonSet := false
		for _, se := range srclist {
			if se.Origin != OriginSet {
				penaltyDup.AddTerm(se.Col, 1)
				hasNonSet = true
			}
		}
		if !hasNonSet {
			continue
		}
		for _, be := range dVars[k] {
			if !be.IsFixed {
				penaltyDup.AddTerm(be.DCol, -1)
			}
		}
	}

	// Soft acquisition penalties
	hasPrefer := opts.OwnedPreferenceMode == "prefer" && ownedLower != nil
	unownedW := 0.0
	if hasPrefer {
		unownedW = clamp(opts.UnownedItemPenalty, 0, 1)
	}
	raidW := clamp(opts.RaidItemPenalty, 0, 1)

	var pUnownedCols, pRaidCols []int
	if hasPrefer {
		for _, i := range sortedItemIndices {
			if preEquippedIndices[i] {
				continue
			}
			if !ownedLower[strings.ToLower(strings.TrimSpace(items[i].Name))] {
				for _, k := range xByItem[i] {
					pUnownedCols = append(pUnownedCols, x[k])
				}
			}
		}
	}
	if raidW > 0 {
		for _, i := range sortedItemIndices {
			if items[i].IsRaid {
				for _, k := range xByItem[i] {
					if !lockedVars[k] {
						pRaidCols = append(pRaidCols, x[k])
					}
				}
			}
		}
	}

	denom := math.Max(1.0, float64(len(requiredSlots)))
	var softTie, softTier, softCons LinExpr
	if len(pUnownedCols) > 0 {
		for _, col := range pUnownedCols {
			softTie.AddTerm(col, 1e-6)
			if unownedW > 0 {
				softTier.AddTerm(col, unownedW/denom)
			}
			softCons.AddTerm(col, math.Max(2.0, 2.0+4.0*unownedW))
		}
	}
	if len(pRaidCols) > 0 {
		for _, col := range pRaidCols {
			softTie.AddTerm(col, 1e-6)
			if raidW > 0 {
				softTier.AddTerm(col, raidW/denom)
			}
			softCons.AddTerm(col, math.Max(1.5, 1.5+4.0*raidW))
		}
	}
	var cfCols []int
	if cfLower != nil {
		for _, i := range sortedItemIndices {
			if preEquippedIndices[i] {
				continue
			}
			if cfLower[strings.ToLower(strings.TrimSpace(items[i].Name))] {
				for _, k := range xByItem[i] {
					cfCols = append(cfCols, x[k])
				}
			}
		}
	}
	for _, col := range cfCols {
		softCons.AddTerm(col, -0.5)
	}

	// Filigree tie-break
	var filTie LinExpr
	if len(filigrees) > 0 {
		scores := make([]float64, len(filigrees))
		maxScore := 0.0
		for idx, f := range filigrees {
			sc := 0.0
			for _, bf := range f.Buffs {
				w := flatWeights[bf.Stat]
				ub := upperBounds[bf.Stat]
				if w > 0 && ub > 0 {
					sc += w * (bf.Value / ub)
				}
			}
			scores[idx] = sc
			if sc > maxScore {
				maxScore = sc
			}
		}
		if maxScore > 0 {
			for idx, sc := range scores {
				if sc > 0 {
					w := sc / maxScore
					filTie.AddTerm(fw[idx], w)
					filTie.AddTerm(fm[idx], w)
				}
			}
		}
	}

	// Gear preference bonus
	var prefBonus LinExpr
	if opts.GearPreference == "set_bonuses" && len(wVars) > 0 {
		for _, col := range wVars {
			prefBonus.AddTerm(col, EpsSetPref)
		}
	} else if opts.GearPreference == "sun_moon_slots" {
		for _, i := range sortedItemIndices {
			sm := 0
			for _, c := range items[i].Augments {
				if c == "Sun" || c == "Moon" {
					sm++
				}
			}
			if sm > 0 {
				for _, k := range xByItem[i] {
					prefBonus.AddTerm(x[k], EpsSunMoonPref*float64(sm))
				}
			}
		}
	} else if opts.GearPreference == "augment_flexibility" {
		for _, i := range sortedItemIndices {
			if augCnt := len(items[i].Augments); augCnt > 0 {
				for _, k := range xByItem[i] {
					prefBonus.AddTerm(x[k], EpsSunMoonPref*float64(augCnt))
				}
			}
		}
		for _, col := range u {
			prefBonus.AddTerm(col, -EpsSunMoonPref)
		}
		for _, col := range qAug {
			prefBonus.AddTerm(col, -EpsSunMoonPref)
		}
	}
	for _, col := range cfCols {
		prefBonus.AddTerm(col, EpsCarryForward)
	}

	return &Model{
		Builder: b, X: x, XByItem: xByItem, YLocked: yLocked, U: u, QAug: qAug,
		SupVars: supVars, SupCols: supCols, InlineChoices: activeInline,
		Fw: fw, Fm: fm, WVars: wVars, SetPiecesExprs: setPiecesExprs,
		Z: z, ZNofil: zNofil, ZExprs: zExprs, ZConst: zConst, DVars: dVars, DNVars: dnVars,
		N: n, Present: present, Goals: goals,
		PenaltyItem: penaltyItem, PenaltyDup: penaltyDup, FiligreeTie: filTie, PreferenceBonus: prefBonus,
		FloorGoal: floorGoalPtr, FloorSlack: floorSlack, FloorTargets: floorTargets, HasFloors: hasFloors,
		SoftPenaltyTie: softTie, SoftPenaltyTier: softTier, SoftPenaltyCons: softCons,
		SwapVars: swapVars, SwapMode: swapMode,
		UpperBounds: upperBounds, UpperBoundsAll: ubAll, UpperBoundsNofil: ubNofil,
		Weights: weights, Unmatched: unmatched, Notes: notes,
		Items: items, Sets: sets, Augments: augments, Filigrees: filigrees,
		RequiredSlots: requiredSlots, Entries: entries, TierOf: tierOf, Caps: caps,
		Sources: sources, PreEquippedIndices: preEquippedIndices, LockedSupItems: lockedSupItems,
		BaselineBonuses: opts.BaselineBonuses, BaselineByStatBT: baselineByStatBT,
		BaselineTotals: baselineTotals, Headroom: headroom,
		PreventAugmentMLBump: opts.PreventAugmentMLBump,
		CompatAugSets:        compatAugSets,
		LockedItemColorUsed:  lockedItemColorUsed,
		PinnedInlineChoices:  pinnedInlineChoices,
		EquivTieBonus:        equivTieBonus,
		ParityTieBonus:       parityTieBonus,
		PerPointTiers:        perPointTiers,
		PerPointTierUB:       perPointTierUB,
		TierSlacks:           opts.TierSlacks,
		StatExprs:            statExprs,
		ToleranceByStat:      toleranceByStat,
	}, nil
}

func highsInf() float64 { return 1e200 }

func removeStr(slice []string, target string) []string {
	out := make([]string, 0, len(slice))
	for _, s := range slice {
		if s != target {
			out = append(out, s)
		}
	}
	return out
}
