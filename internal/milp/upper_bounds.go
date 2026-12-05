package milp

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"goGearset/internal/rules"
)

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ComputeTierWeights computes {tier: {stat: weight}}.
// For ranked/auto tiers, each tier's weights sum to 1.0 (using custom Weights when
// provided, or the default 0.6 * 0.4^i decay). For "per_point" tiers, raw weights
// are preserved so 1 point of stat S contributes exactly Weight[S] to G_t.
func ComputeTierWeights(entries []rules.PriorityEntry) map[int]map[string]float64 {
	byTier := make(map[int][]rules.PriorityEntry)
	for _, e := range entries {
		byTier[e.Tier] = append(byTier[e.Tier], e)
	}
	out := make(map[int]map[string]float64, len(byTier))
	for tier, list := range byTier {
		ordered := make([]rules.PriorityEntry, len(list))
		copy(ordered, list)
		sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Order < ordered[j].Order })

		isPerPoint := len(ordered) > 0 && ordered[0].WeightUnit == "per_point"
		if isPerPoint {
			m := make(map[string]float64, len(ordered))
			for _, e := range ordered {
				if e.Weight != nil && *e.Weight > 0 {
					m[e.Stat] = *e.Weight
				}
			}
			out[tier] = m
			continue
		}

		hasCustom := false
		for _, e := range ordered {
			if e.Weight != nil && *e.Weight > 0 {
				hasCustom = true
				break
			}
		}

		raw := make([]float64, len(ordered))
		total := 0.0
		for i, e := range ordered {
			var w float64
			if hasCustom {
				if e.Weight != nil && *e.Weight > 0 {
					w = *e.Weight
				} else {
					w = WeightFloor
				}
			} else {
				w = math.Max(0.6*math.Pow(0.4, float64(i)), WeightFloor)
			}
			raw[i] = w
			total += w
		}
		if total <= 0 {
			continue
		}
		m := make(map[string]float64, len(ordered))
		for i, e := range ordered {
			m[e.Stat] = raw[i] / total
		}
		out[tier] = m
	}
	return out
}

func augmentSlotBudget(items []rules.SolveItem, requiredSlots []string) int {
	total := 0
	for _, slot := range requiredSlots {
		wanted := slot
		if slot == "Ring_1" || slot == "Ring_2" {
			wanted = "Ring"
		}
		best := 0
		for _, it := range items {
			if containsStr(it.Slots, wanted) && len(it.Augments) > best {
				best = len(it.Augments)
			}
		}
		total += best
	}
	return total
}

func stackingFamilyBound(entries []SourceEntry, requiredSlots []string, augBudget int) float64 {
	reqSet := make(map[string]bool, len(requiredSlots))
	for _, s := range requiredSlots {
		reqSet[s] = true
	}

	total := 0.0
	perSlot := make(map[string]float64)
	for _, e := range entries {
		if e.Origin != OriginItem || e.Slot == "" {
			continue
		}
		if e.Slot == "Ring" {
			if reqSet["Ring_1"] || reqSet["Ring_2"] {
				if e.Val > perSlot["Ring"] {
					perSlot["Ring"] = e.Val
				}
			}
			continue
		}
		if !reqSet[e.Slot] {
			continue
		}
		if e.Val > perSlot[e.Slot] {
			perSlot[e.Slot] = e.Val
		}
	}
	ringCount := 0
	if reqSet["Ring_1"] {
		ringCount++
	}
	if reqSet["Ring_2"] {
		ringCount++
	}
	for slot, v := range perSlot {
		if v <= 0 {
			continue
		}
		if slot == "Ring" {
			total += float64(ringCount) * v
		} else {
			total += v
		}
	}

	perAug := make(map[string]float64)
	for _, e := range entries {
		if e.Origin != OriginAugment {
			continue
		}
		key := e.AugKey
		if key == "" {
			key = e.SourceName
		}
		if prev, ok := perAug[key]; !ok || e.Val > prev {
			perAug[key] = e.Val
		}
	}
	if len(perAug) > 0 && augBudget > 0 {
		vals := make([]float64, 0, len(perAug))
		for _, v := range perAug {
			if v > 0 {
				vals = append(vals, v)
			}
		}
		sort.Slice(vals, func(i, j int) bool { return vals[i] > vals[j] })
		for i := 0; i < len(vals) && i < augBudget; i++ {
			total += vals[i]
		}
	}

	perFil := make(map[string]float64)
	for _, e := range entries {
		if e.Origin != OriginFiligree {
			continue
		}
		key := e.FilBase
		if key == "" {
			key = strings.TrimSpace(e.SourceName)
		}
		if prev, ok := perFil[key]; !ok || e.Val > prev {
			perFil[key] = e.Val
		}
	}
	if len(perFil) > 0 {
		vals := make([]float64, 0, len(perFil))
		for _, v := range perFil {
			if v > 0 {
				vals = append(vals, v)
			}
		}
		sort.Slice(vals, func(i, j int) bool { return vals[i] > vals[j] })
		for i := 0; i < len(vals) && i < MaxWeaponFiligrees; i++ {
			total += vals[i]
		}
		for i := 0; i < len(vals) && i < MaxArtifactFiligrees; i++ {
			total += vals[i]
		}
	}

	for _, e := range entries {
		if e.Origin == OriginSet && e.Val > 0 {
			total += e.Val
		}
	}
	return total
}

func normalizeBaselineBonuses(baselineBonuses []rules.BaselineBonus, entries []rules.PriorityEntry) (map[StatBTKey]float64, map[string]float64, map[StatBTKey]string) {
	statLookup := make(map[string]string, len(entries))
	for _, e := range entries {
		statLookup[strings.ToLower(e.Stat)] = e.Stat
	}
	byStatBT := make(map[StatBTKey]float64)
	labels := make(map[StatBTKey]string)
	for _, raw := range baselineBonuses {
		stRaw := strings.TrimSpace(raw.Stat)
		bt := rules.NormBonus(raw.BonusType)
		val := raw.Value
		if stRaw == "" || bt == "" || val <= 0 {
			continue
		}
		stat := stRaw
		if mapped, ok := statLookup[strings.ToLower(stRaw)]; ok {
			stat = mapped
		}
		key := StatBTKey{Stat: stat, BonusType: bt}
		if rules.IsStacking(bt) {
			byStatBT[key] += val
		} else if val > byStatBT[key] {
			byStatBT[key] = val
		}
		src := strings.TrimSpace(raw.Source)
		if src != "" {
			labels[key] = fmt.Sprintf("Baseline (%s)", src)
		} else {
			labels[key] = "Build Baseline"
		}
	}
	totals := make(map[string]float64)
	for k, v := range byStatBT {
		totals[k.Stat] += v
	}
	return byStatBT, totals, labels
}

func computeStatUpperBounds(
	sources map[StatBTKey][]SourceEntry,
	items []rules.SolveItem,
	requiredSlots []string,
	caps map[string]float64,
	includeFiligrees bool,
	baselineByStatBT map[StatBTKey]float64,
) map[string]float64 {
	augBudget := augmentSlotBudget(items, requiredSlots)
	perStat := make(map[string]float64)
	seen := make(map[string]bool)

	keys := make(map[StatBTKey]bool, len(sources)+len(baselineByStatBT))
	for k := range sources {
		keys[k] = true
	}
	for k := range baselineByStatBT {
		keys[k] = true
	}

	for k := range keys {
		srclist := sources[k]
		bVal := baselineByStatBT[k]
		if len(srclist) == 0 && bVal <= 0 {
			continue
		}
		seen[k.Stat] = true

		var eligible []SourceEntry
		if includeFiligrees {
			eligible = srclist
		} else {
			for _, e := range srclist {
				if e.Origin != OriginFiligree {
					eligible = append(eligible, e)
				}
			}
		}
		if len(eligible) == 0 && bVal <= 0 {
			continue
		}

		var ub float64
		if rules.IsStacking(k.BonusType) {
			fb := 0.0
			if len(eligible) > 0 {
				fb = stackingFamilyBound(eligible, requiredSlots, augBudget)
			}
			ub = bVal + fb
		} else {
			gearMax := 0.0
			for _, e := range eligible {
				if e.Val > gearMax {
					gearMax = e.Val
				}
			}
			ub = math.Max(gearMax, bVal)
		}
		if ub > 0 {
			perStat[k.Stat] += ub
		}
	}

	out := make(map[string]float64, len(seen))
	for stat := range seen {
		ub := perStat[stat]
		if c, ok := caps[stat]; ok && c < ub {
			ub = c
		}
		if ub < UBFloor {
			ub = UBFloor
		}
		out[stat] = ub
	}
	return out
}

func minorFiligreeCap(it rules.SolveItem) int {
	if !it.Minor {
		return 0
	}
	if it.Name == "Epic Voice of the Master" {
		return 1
	}
	switch {
	case it.ML >= 33:
		return 5
	case it.ML >= 29:
		return 3
	case it.ML >= 20:
		return 1
	default:
		return 0
	}
}

type itemDesc struct {
	idx         int
	slotKey     string
	minor       bool
	minorCap    int
	isRaid      bool
	isHW        bool
	isOwned     bool
	asf         int
	ml          int
	hasAnySet   bool
	hasSunMoon  bool
	actSets     map[string]int
	uAugs       map[string]int
	bs          map[StatBTKey]float64
	bn          map[StatBTKey][]float64
	strength    float64
	actSetCount int
	uAugCount   int
	name        string
}

func pruneDominatedItems(
	items []rules.SolveItem,
	eligibleSlotsByItem map[int][]string,
	activeSetNames map[string]bool,
	usefulColors map[string]bool,
	preEquippedNames map[string]bool,
	minKeepK int,
	preserveParadigms bool,
	ownedLower map[string]bool,
	ownedPreferenceMode string,
	checkASF, checkML bool,
	carryForwardLower map[string]bool,
) int {
	preferOwned := ownedPreferenceMode == "prefer" && ownedLower != nil
	partitions := make(map[string][]*itemDesc)
	slotTupByPart := make(map[string][]string)

	for i, sl := range eligibleSlotsByItem {
		it := items[i]
		if preEquippedNames[it.Name] {
			continue
		}
		nameL := strings.ToLower(strings.TrimSpace(it.Name))
		if carryForwardLower != nil && carryForwardLower[nameL] {
			continue
		}
		if len(it.InlineSlots) > 0 {
			continue
		}

		bs := make(map[StatBTKey]float64)
		bn := make(map[StatBTKey][]float64)
		for _, b := range it.Buffs {
			k := StatBTKey{Stat: b.Stat, BonusType: b.BonusType}
			if rules.IsStacking(b.BonusType) {
				bs[k] += b.Value
			} else {
				bn[k] = append(bn[k], b.Value)
			}
		}
		var bnSigParts []string
		var bnKeys []StatBTKey
		for k := range bn {
			bnKeys = append(bnKeys, k)
			sort.Slice(bn[k], func(a, b int) bool { return bn[k][a] > bn[k][b] })
		}
		sort.Slice(bnKeys, func(a, b int) bool {
			if bnKeys[a].Stat != bnKeys[b].Stat {
				return bnKeys[a].Stat < bnKeys[b].Stat
			}
			return bnKeys[a].BonusType < bnKeys[b].BonusType
		})
		for _, k := range bnKeys {
			bnSigParts = append(bnSigParts, fmt.Sprintf("%s|%s:%d", k.Stat, k.BonusType, len(bn[k])))
		}

		actSets := make(map[string]int)
		actSetCount := 0
		for _, s := range it.Sets {
			if activeSetNames[s] {
				actSets[s]++
				actSetCount++
			}
		}
		uAugs := make(map[string]int)
		uAugCount := 0
		hasSunMoon := false
		for _, c := range it.Augments {
			if c == "Sun" || c == "Moon" {
				hasSunMoon = true
			}
			if usefulColors[c] {
				uAugs[c]++
				uAugCount++
			}
		}

		slotSorted := append([]string(nil), sl...)
		sort.Strings(slotSorted)
		slotKey := strings.Join(slotSorted, ",")

		strength := 0.0
		for _, v := range bs {
			if v > 0 {
				strength += v
			}
		}
		for _, vs := range bn {
			for _, v := range vs {
				strength += v
			}
		}

		isOwned := true
		if preferOwned {
			isOwned = ownedLower[nameL]
		}
		asfVal := 0
		if checkASF {
			asfVal = it.ASF
		}
		mlVal := 0
		if checkML {
			mlVal = it.ML
		}

		desc := &itemDesc{
			idx: i, slotKey: slotKey, minor: it.Minor, minorCap: minorFiligreeCap(it),
			isRaid: it.IsRaid, isHW: strings.EqualFold(it.WeaponType, "handwraps"),
			isOwned: isOwned, asf: asfVal, ml: mlVal,
			hasAnySet: len(it.Sets) > 0, hasSunMoon: hasSunMoon,
			actSets: actSets, uAugs: uAugs, bs: bs, bn: bn,
			strength: strength, actSetCount: actSetCount, uAugCount: uAugCount,
			name: it.Name,
		}
		partKey := fmt.Sprintf("%s|%v|%s", slotKey, it.Minor, strings.Join(bnSigParts, ";"))
		partitions[partKey] = append(partitions[partKey], desc)
		slotTupByPart[partKey] = slotSorted
	}

	dominates := func(da, db *itemDesc) bool {
		if da.minorCap < db.minorCap {
			return false
		}
		if da.isRaid && !db.isRaid {
			return false
		}
		if preferOwned && !da.isOwned && db.isOwned {
			return false
		}
		if checkASF && da.asf > db.asf {
			return false
		}
		if checkML && da.ml < db.ml {
			return false
		}
		if da.isHW && !db.isHW {
			return false
		}
		if preserveParadigms {
			if da.hasAnySet && !db.hasAnySet {
				return false
			}
			if da.hasSunMoon && !db.hasSunMoon {
				return false
			}
		}
		for k, cnt := range db.actSets {
			if da.actSets[k] < cnt {
				return false
			}
		}
		for c, cnt := range db.uAugs {
			if da.uAugs[c] < cnt {
				return false
			}
		}
		for k, valsB := range db.bn {
			valsA := da.bn[k]
			for j := range valsB {
				if valsA[j] < valsB[j] {
					return false
				}
			}
		}
		for k, va := range da.bs {
			if va < db.bs[k] {
				return false
			}
		}
		for k, vb := range db.bs {
			if da.bs[k] < vb {
				return false
			}
		}
		return true
	}

	extraKeep := 0
	if minKeepK > 1 {
		extraKeep = minKeepK - 1
	}
	var pruned []int
	for partKey, group := range partitions {
		if len(group) <= 1 {
			continue
		}
		sl := slotTupByPart[partKey]
		kSlot := 1
		if (containsStr(sl, "Ring_1") && containsStr(sl, "Ring_2")) ||
			(containsStr(sl, "Weapon1") && containsStr(sl, "Weapon2")) {
			kSlot = 2
		}
		kNeed := kSlot + extraKeep
		if len(group) <= kNeed {
			continue
		}
		sort.Slice(group, func(a, b int) bool {
			da, db := group[a], group[b]
			if da.strength != db.strength {
				return da.strength > db.strength
			}
			if da.actSetCount != db.actSetCount {
				return da.actSetCount > db.actSetCount
			}
			if da.uAugCount != db.uAugCount {
				return da.uAugCount > db.uAugCount
			}
			if da.ml != db.ml {
				return da.ml > db.ml
			}
			if da.isRaid != db.isRaid {
				return !da.isRaid
			}
			if da.name != db.name {
				return da.name < db.name
			}
			return da.idx < db.idx
		})

		var survivors []*itemDesc
		for _, db := range group {
			domCount := 0
			for _, da := range survivors {
				if dominates(da, db) {
					domCount++
					if domCount >= kNeed {
						break
					}
				}
			}
			if domCount >= kNeed {
				pruned = append(pruned, db.idx)
			} else {
				survivors = append(survivors, db)
			}
		}
	}

	for _, idx := range pruned {
		delete(eligibleSlotsByItem, idx)
	}
	return len(pruned)
}

func containsStr(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}
