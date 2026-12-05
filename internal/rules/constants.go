package rules

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

const (
	ProcBonusType       = "Proc"
	WeaponBaseSlot      = "Weapon1"
	WeaponBaseBonusType = "WeaponBase:Weapon1"

	WeaponStatDamage    = "weapon damage"
	WeaponStatDice      = "base damage dice"
	WeaponStatCritMult  = "critical multiplier"
	WeaponStatCritRange = "critical threat range"
	WeaponStatComposite = "weapon base damage"

	ValidationPrefix = "Stat priority validation failed: "
	MinTier          = 1
	MaxTier          = 5
)

var WeaponBaseStats = map[string]bool{
	WeaponStatDamage:    true,
	WeaponStatDice:      true,
	WeaponStatCritMult:  true,
	WeaponStatCritRange: true,
	WeaponStatComposite: true,
}

var StackingTypes = map[string]bool{
	"stacking": true,
	"mythic":   true,
	"reaper":   true,
}

var bonusTypeCanonical = map[string]string{
	"resistance": "Resistance",
}

func CanonicalBonusType(bt string) string {
	cleaned := strings.TrimSpace(bt)
	if cleaned == "" {
		return bt
	}
	if canon, ok := bonusTypeCanonical[strings.ToLower(cleaned)]; ok {
		return canon
	}
	return cleaned
}

func NormBonus(bt string) string {
	return CanonicalBonusType(bt)
}

func IsStacking(bt string) bool {
	return StackingTypes[strings.ToLower(strings.TrimSpace(bt))]
}

var capSuffixRe = regexp.MustCompile(`\[\d+\]`)
var capNumberRe = regexp.MustCompile(`\[(\d+)\]`)

func StripCapSuffix(name string) string {
	return strings.TrimSpace(capSuffixRe.ReplaceAllString(name, ""))
}

func NormalizeStatKey(name string) string {
	return strings.ToLower(StripCapSuffix(name))
}

func capFromSuffix(raw string) *float64 {
	m := capNumberRe.FindStringSubmatch(raw)
	if len(m) < 2 {
		return nil
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return nil
	}
	return &v
}

var ProcPresenceFlagTypes = []string{
	"antimagic spike", "bitter frostbite", "blunt trauma", "brazen brilliance",
	"brilliance of the shattered sun", "burning glory", "cerulean wave",
	"coalesced flame", "coronach", "dripping with magma", "enhanced bloodrage", "eternal fire",
	"eternal holy burst", "freezing ice", "grip of venom", "inflict blight",
	"legendary negation", "lightning lash", "lingering acidic burn",
	"memory of binding", "memory of butchery", "mind tear", "nightsinger",
	"noxious venom spike", "overwhelming despair", "quenched", "relentlessfury", "revel in blood",
	"rippling energy", "royalty's frigid response", "rupturing echo",
	"shadow spike", "sinister chill", "sound and silence", "sounding",
	"spell resonance", "spell turmoil", "stone prison", "tendon slice",
	"the artblade's gift", "the mummy's gift", "titania's warmth",
	"vile grip of the hidden hand", "vulkoor's bite",
	"alchemical fire attunement", "alchemical water attunement",
	"alchemical air attunement", "alchemical earth attunement",
	// Debuffs & Vulnerability markers (curated so "Invulnerability" / "Vulnerability Guard" never match)
	"fetters of unreality", "flamebitten", "frostbite",
	"firevulnerability", "electricvulnerability", "coldvulnerability", "acidvulnerability",
	"improved destruction", "destruction",
	"improved shattermantle", "shattermantle",
	"legendary ash", "legendary dust", "legendary vacuum", "legendary salt", "legendary ooze",
}

var ProcZeroEffectAugmentNames = map[string]bool{
	"legendary affirmation": true, "legendary ash": true, "legendary dust": true, "legendary ice": true,
	"legendary ooze": true, "legendary salt": true, "legendary steam": true, "legendary vacuum": true,
	"alchemical fire attunement": true, "alchemical water attunement": true,
	"alchemical air attunement": true, "alchemical earth attunement": true, "paranoia": true,
}

var ProcAugmentAliases = map[string]string{
	"flamefang":                    "alchemical fire attunement",
	"icefang":                      "alchemical water attunement",
	"sparkfang":                    "alchemical air attunement",
	"meltfang":                     "alchemical earth attunement",
	"dolorous flames (legendary)":  "alchemical fire attunement",
	"dolorous chill (legendary)":   "alchemical water attunement",
	"dolorous sparks (legendary)":  "alchemical air attunement",
	"dolorous acid (legendary)":    "alchemical earth attunement",
	"dolorous dimlight (legendary)": "legendary steam",
	"woeful flames (legendary)":    "legendary ash",
	"woeful chill (legendary)":     "legendary ice",
	"woeful sparks (legendary)":    "legendary vacuum",
	"woeful acid (legendary)":      "legendary dust",
	"woeful dimlight (legendary)":  "legendary affirmation",
	"woeful magma (legendary)":     "dripping with magma",
	"woeful acidburn (legendary)":  "lingering acidic burn",
	"woeful frostbite (legendary)": "bitter frostbite",
	"woeful lightning (legendary)": "lightning lash",
	"woeful echoes (legendary)":    "rupturing echo",
	"woeful energy (legendary)":    "rippling energy",
	"woeful venom (legendary)":     "grip of venom",
	"woeful salt (legendary)":      "legendary salt",
	"woeful shadows (legendary)":   "legendary ooze",
	"miserable destruction (legendary)": "destruction",
	"miserable destruction (heroic)":    "destruction",
	"sovereign rune of destruction":     "destruction",
	"sparkhorn":                         "vulnerability",
	"1st degree burns":                  "vulnerability",
	"3rd degree burns":                  "vulnerability",
}

var IconicLowMLAugments = map[string]bool{
	"the master's gift":           true,
	"globe of true imperial blood": true,
	"draconic soul gem":           true,
	"ruby of adamantine":          true,
	"ruby of byeshk":              true,
	"ruby of cold iron":           true,
	"ruby of good":                true,
	"ruby of metalline":           true,
	"ruby of silver":              true,
}

var ExemptAugmentTypePrefixes = []string{
	"greensteel",
	"deck curse",
	"equipment tier",
	"accessory ",
	"slavelords",
	"sovereign rune",
}

var ExemptAugmentBonusTypes = map[string]bool{
	"festive":     true,
	"exceptional": true,
	"vitality":    true,
	"luck":        true,
	"morale":      true,
	"alchemical":  true,
	"proc":        true,
	"stacking":    true,
}

func IsMinMLExemptAugment(name string, augTypes []string, bonusTypes []string) bool {
	if IconicLowMLAugments[strings.ToLower(strings.TrimSpace(name))] {
		return true
	}
	for _, t := range augTypes {
		tl := strings.ToLower(strings.TrimSpace(t))
		for _, prefix := range ExemptAugmentTypePrefixes {
			if strings.HasPrefix(tl, prefix) {
				return true
			}
		}
	}
	for _, bt := range bonusTypes {
		if ExemptAugmentBonusTypes[strings.ToLower(strings.TrimSpace(bt))] {
			return true
		}
	}
	return false
}

// BonusEquivalenceRule marks [MinVal, MaxVal] on (Stat, BonusType) as equally optimal
// for trade-offs in the MILP objective.
type BonusEquivalenceRule struct {
	Stat      string  `json:"stat"`
	BonusType string  `json:"bonus_type"`
	MinVal    float64 `json:"min_val"`
	MaxVal    float64 `json:"max_val"`
}

// PriorityInput mirrors the JSON wire input for one stat priority.
type PriorityInput struct {
	Stat          string   `json:"stat"`
	Tier          int      `json:"tier,omitempty"`
	Cap           *float64 `json:"cap,omitempty"`
	MinFloor      *float64 `json:"min_floor,omitempty"`
	SubSelections []string `json:"sub_selections,omitempty"`
	Weight        *float64 `json:"weight,omitempty"`
	WeightUnit    string   `json:"weight_unit,omitempty"` // "" | "auto" | "per_point"
	Tolerance     *float64 `json:"tolerance,omitempty"`
	Parity        string   `json:"parity,omitempty"` // "" | "even"
	BaseScore     *int     `json:"base_score,omitempty"`
	Value         float64  `json:"value,omitempty"`
}

// PriorityEntry is a validated, normalized priority entry.
type PriorityEntry struct {
	Stat          string
	Tier          int
	Cap           *float64
	Order         int
	MinFloor      *int
	SubSelections []string
	Weight        *float64
	WeightUnit    string
	Tolerance     *float64
	Parity        string
	BaseScore     *int
}

func legacyTier(value float64) int {
	if value >= 100 {
		return 1
	}
	if value >= 75 {
		return 2
	}
	if value >= 50 {
		return 3
	}
	if value >= 25 {
		return 4
	}
	return 5
}

// ParseStatPriorities validates stat priorities matching python/solver.py's parse_stat_priorities.
func ParseStatPriorities(raw []PriorityInput) ([]PriorityEntry, []string, error) {
	if len(raw) == 0 {
		return nil, nil, fmt.Errorf("%sno stat priorities were provided.", ValidationPrefix)
	}

	hasTier := false
	for _, e := range raw {
		if e.Tier != 0 {
			hasTier = true
			break
		}
	}

	type seenEntry struct {
		name string
		tier int
	}
	seen := make(map[string]seenEntry)
	tierCounts := make(map[int]int)
	var entries []PriorityEntry
	var warnings []string

	for _, e := range raw {
		name := strings.TrimSpace(e.Stat)
		if name == "" {
			continue
		}
		tier := e.Tier
		if hasTier {
			if tier == 0 {
				return nil, nil, fmt.Errorf("%sentry '%s' is missing a tier.", ValidationPrefix, name)
			}
		} else {
			tier = legacyTier(e.Value)
		}

		base := StripCapSuffix(name)
		key := NormalizeStatKey(name)

		if tier < MinTier || tier > MaxTier {
			return nil, nil, fmt.Errorf("%s'%s' has invalid tier %d (must be 1-5).", ValidationPrefix, base, tier)
		}
		if prev, exists := seen[key]; exists {
			if prev.tier == tier {
				return nil, nil, fmt.Errorf("%s'%s' is listed more than once in tier %d.", ValidationPrefix, prev.name, tier)
			}
			return nil, nil, fmt.Errorf("%s'%s' appears in more than one tier (tiers %d and %d). Each stat may be listed only once.", ValidationPrefix, prev.name, prev.tier, tier)
		}
		seen[key] = seenEntry{name: base, tier: tier}

		suffixCap := capFromSuffix(name)
		var finalCap *float64
		if e.Cap != nil {
			c := *e.Cap
			if math.IsNaN(c) || math.IsInf(c, 0) || c != math.Trunc(c) || int(c) <= 0 {
				return nil, nil, fmt.Errorf("%s'%s' has invalid cap %v (must be a positive integer).", ValidationPrefix, base, c)
			}
			cv := float64(int(c))
			finalCap = &cv
			if suffixCap != nil && *suffixCap != cv {
				warnings = append(warnings, fmt.Sprintf(
					"Priority '%s' declares cap %d and suffix cap %d; using the cap field (%d).",
					name, int(cv), int(*suffixCap), int(cv)))
			}
		} else {
			finalCap = suffixCap
		}

		var minFloor *int
		if e.MinFloor != nil {
			mf := *e.MinFloor
			if math.IsNaN(mf) || math.IsInf(mf, 0) || mf != math.Trunc(mf) || int(mf) < 0 {
				return nil, nil, fmt.Errorf("%s'%s' has invalid min_floor %v (must be a non-negative integer).", ValidationPrefix, base, mf)
			}
			if int(mf) > 0 {
				v := int(mf)
				minFloor = &v
			}
		}

		var subSel []string
		if len(e.SubSelections) > 0 {
			seenSub := make(map[string]bool, len(e.SubSelections))
			for _, s := range e.SubSelections {
				sl := strings.ToLower(strings.TrimSpace(s))
				if sl != "" && !seenSub[sl] {
					seenSub[sl] = true
					subSel = append(subSel, sl)
				}
			}
		}

		order := tierCounts[tier]
		tierCounts[tier] = order + 1

		var weight *float64
		if e.Weight != nil {
			w := *e.Weight
			if math.IsNaN(w) || math.IsInf(w, 0) || w < 0 {
				return nil, nil, fmt.Errorf("%s'%s' has invalid weight %v (must be non-negative).", ValidationPrefix, base, w)
			}
			weight = &w
		}
		wu := strings.ToLower(strings.TrimSpace(e.WeightUnit))
		if wu != "" && wu != "auto" && wu != "per_point" {
			return nil, nil, fmt.Errorf("%s'%s' has invalid weight_unit %q (must be 'auto' or 'per_point').", ValidationPrefix, base, e.WeightUnit)
		}
		if wu == "per_point" && (weight == nil || *weight <= 0) {
			return nil, nil, fmt.Errorf("%s'%s' uses weight_unit 'per_point' and must specify a positive weight.", ValidationPrefix, base)
		}
		var tol *float64
		if e.Tolerance != nil {
			tv := *e.Tolerance
			if math.IsNaN(tv) || math.IsInf(tv, 0) || tv < 0 {
				return nil, nil, fmt.Errorf("%s'%s' has invalid tolerance %v (must be non-negative).", ValidationPrefix, base, tv)
			}
			if tv > 0 {
				tol = &tv
			}
		}
		par := strings.ToLower(strings.TrimSpace(e.Parity))
		if par != "" && par != "even" {
			return nil, nil, fmt.Errorf("%s'%s' has invalid parity %q (must be 'even' or empty).", ValidationPrefix, base, e.Parity)
		}
		var baseScore *int
		if e.BaseScore != nil {
			bs := *e.BaseScore
			if bs < 0 {
				return nil, nil, fmt.Errorf("%s'%s' has invalid base_score %d (must be non-negative).", ValidationPrefix, base, bs)
			}
			baseScore = &bs
		}

		entries = append(entries, PriorityEntry{
			Stat:          base,
			Tier:          tier,
			Cap:           finalCap,
			Order:         order,
			MinFloor:      minFloor,
			SubSelections: subSel,
			Weight:        weight,
			WeightUnit:    wu,
			Tolerance:     tol,
			Parity:        par,
			BaseScore:     baseScore,
		})
	}

	if len(entries) == 0 {
		return nil, nil, fmt.Errorf("%sno stat priorities were provided.", ValidationPrefix)
	}

	// Ensure a single tier does not mix per_point and auto/ranked weight units.
	tierUnits := make(map[int]string)
	for _, e := range entries {
		u := e.WeightUnit
		if u == "" {
			u = "auto"
		}
		if prev, ok := tierUnits[e.Tier]; ok && prev != u {
			return nil, nil, fmt.Errorf("%stier %d mixes 'per_point' and 'auto' weight modes; all stats in a tier must use the same mode.", ValidationPrefix, e.Tier)
		}
		tierUnits[e.Tier] = u
	}

	return entries, warnings, nil
}

// BuildPrioritySubSelections builds a lowercase stat -> sub-selections lookup map.
func BuildPrioritySubSelections(entries []PriorityEntry) map[string][]string {
	var out map[string][]string
	for _, e := range entries {
		if len(e.SubSelections) > 0 {
			if out == nil {
				out = make(map[string][]string)
			}
			out[strings.ToLower(strings.TrimSpace(e.Stat))] = e.SubSelections
		}
	}
	return out
}
