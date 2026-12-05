package milp

import (
	"database/sql"
	"sort"
	"strings"

	"goGearset/internal/rules"
)

var (
	slashingWeapons = []string{
		"bastard sword", "battle axe", "dwarven axe", "falchion", "great axe",
		"great sword", "hand axe", "kama", "khopesh", "kukri", "longsword",
		"scimitar", "shortsword", "shuriken", "sickle",
	}
	bludgeoningWeapons = []string{
		"club", "great club", "handwraps", "heavy mace", "light hammer",
		"light mace", "maul", "morningstar", "quarterstaff", "unarmed", "warhammer",
	}
	piercingWeapons = []string{
		"dagger", "dart", "heavy pick", "light pick", "rapier",
	}
	oneHandedWeaponTypes = []string{
		"bastard sword", "battle axe", "club", "dagger", "dwarven axe", "hand axe",
		"heavy mace", "heavy pick", "kama", "khopesh", "kukri", "light hammer",
		"light mace", "light pick", "longsword", "morningstar", "rapier",
		"scimitar", "shortsword", "sickle", "warhammer",
	}
	twfWeapons = []string{
		"dagger", "kukri", "rapier", "scimitar", "longsword", "khopesh", "handwraps",
		"shortsword", "kama", "sickle", "battle axe", "hand axe", "dwarven waraxe",
		"bastard sword", "heavy mace", "light mace", "morningstar", "club",
		"light pick", "heavy pick", "warhammer",
	}
	thfWeapons = []string{
		"great sword", "falchion", "great axe", "maul", "quarterstaff", "great club",
	}
	swashWeapons = []string{
		"dagger", "kukri", "rapier", "shortsword", "hand axe", "kama", "sickle",
		"light mace", "light pick", "heavy pick", "throwing dagger", "throwing axe", "dart",
	}
	shieldTypes    = []string{"buckler", "small shield", "large shield", "tower shield"}
	runearmOffhand = []string{"rune arm", "runearm"}
)

func weaponTypesForDamageType(dt string) []string {
	switch strings.ToLower(strings.TrimSpace(dt)) {
	case "slashing":
		return slashingWeapons
	case "bludgeoning":
		return bludgeoningWeapons
	case "piercing":
		return piercingWeapons
	default:
		return nil
	}
}

// SolveRequest mirrors the Go/JSON OptimizationPayload fields needed for MILP solving.
type SolveRequest struct {
	MaxLevel                   int                    `json:"max_level"`
	MinLevel                   *int                   `json:"min_level"`
	BuildType                  string                 `json:"build_type"`
	WeaponStyle                string                 `json:"weapon_style"`
	Swashbuckling              bool                   `json:"swashbuckling"`
	OffhandStyle               string                 `json:"offhand_style"`
	WeaponDamageType           string                 `json:"weapon_damage_type"`
	WeaponType                 string                 `json:"weapon_type"`
	CasterRestrictWeaponFam    *bool                  `json:"caster_restrict_weapon_families"`
	RunearmUse                 bool                   `json:"runearm_use"`
	StatPriorities             []rules.PriorityInput  `json:"stat_priorities"`
	ArmorRestriction           string                 `json:"armor_restriction"`
	AllowedArmorTypes          []string               `json:"allowed_armor_types"`
	ReservedMinorArtifactSlot  string                 `json:"reserved_minor_artifact_slot"`
	MinorArtifactFiligreeSlots *int                   `json:"minor_artifact_filigree_slots"`
	WeaponFiligreeSlots        *int                   `json:"weapon_filigree_slots"`
	ExcludeGemOfManyFacets     bool                   `json:"exclude_gem_of_many_facets"`
	ExcludeRareItems           bool                   `json:"exclude_rare_items"`
	ExcludedPacks              []string               `json:"excluded_packs"`
	ExcludedItems              []string               `json:"excluded_items"`
	RaidItemLimit              *int                   `json:"raid_item_limit"`
	RareItemLimit              *int                   `json:"rare_item_limit,omitempty"`
	RaidAugmentPolicy          string                 `json:"raid_augment_policy,omitempty"`
	RareAugmentPolicy          string                 `json:"rare_augment_policy,omitempty"`
	IsDinoArtifact             bool                   `json:"is_dino_artifact"`
	PreEquipped                map[string]string      `json:"pre_equipped"`
	PreFilledAugments          map[string]interface{} `json:"pre_filled_augments"`
	PreFilledFiligrees         map[string][]string    `json:"pre_filled_filigrees"`
	MaxSearchTime              float64                `json:"max_search_time"`
	MaximizeColorlessFirst     bool                   `json:"maximize_colorless_first"`
	GearPreference             string                 `json:"gear_preference"`
	IncludeRareFiligrees       *bool                  `json:"include_rare_filigrees"`
	BaselineBonuses            []rules.BaselineBonus  `json:"baseline_bonuses"`
	EnableSetAugments          bool                   `json:"enable_set_augments"`
	EnableInlineAugments       bool                   `json:"enable_inline_augments"`
	MaxASF                     *int                   `json:"max_asf"`
	MinMaxDex                  *int                   `json:"min_max_dex"`
	RequireCentered            bool                   `json:"require_centered"`
	PreventAugmentMLBump       bool                   `json:"prevent_augment_ml_bump"`
	OwnedNames                 []string               `json:"owned_item_names"`
	OwnedPreferenceMode        string                 `json:"owned_preference_mode"`
	UnownedItemPenalty         float64                `json:"unowned_item_penalty"`
	RaidItemPenalty            float64                `json:"raid_item_penalty"`
	TopK                       int                          `json:"top_k,omitempty"`
	TopKMinDiff                int                          `json:"diversity_min_diff,omitempty"`
	BonusEquivalenceRules      []rules.BonusEquivalenceRule `json:"bonus_equivalence_rules,omitempty"`
	TierSlacks                 map[int]float64              `json:"tier_slacks,omitempty"`
	ReservedAugmentSlots       map[string]int               `json:"reserved_augment_slots,omitempty"`
	EnableCrossSlotAugRepack   *bool                        `json:"enable_cross_slot_aug_repack,omitempty"`
}

// ResolveExcludeRaidAugments determines whether raid-ingredient augments should be
// filtered out: "exclude" -> true, "allow" -> false, "auto"/"" -> true iff RaidItemLimit == 0.
func ResolveExcludeRaidAugments(raidLimit *int, policy string) bool {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case "exclude":
		return true
	case "allow":
		return false
	default:
		return raidLimit != nil && *raidLimit == 0
	}
}

// ResolveExcludeRareAugments determines whether rare-drop augments should be
// filtered out: "exclude" -> true, "allow" -> false, "auto"/"" -> follows ExcludeRareItems.
func ResolveExcludeRareAugments(excludeRareItems bool, policy string) bool {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case "exclude":
		return true
	case "allow":
		return false
	default:
		return excludeRareItems
	}
}

// ResolveWeaponLists computes W1/W2 filters matching python/solver.py.
func ResolveWeaponLists(req SolveRequest) (w1List, w2List []string, requireW2 bool, w1Elig, w2Elig []string) {
	exactWT := strings.ToLower(strings.TrimSpace(req.WeaponType))
	if req.BuildType == "Tank" {
		if exactWT != "" {
			return []string{exactWT}, []string{"large shield"}, true, []string{exactWT}, []string{"large shield"}
		}
		return []string{"longsword"}, []string{"large shield"}, true, []string{"longsword"}, []string{"large shield"}
	}

	ws := req.WeaponStyle
	switch ws {
	case "Two Handed Fighting":
		w1List = thfWeapons
		w2List = []string{"none"}
	case "Two Weapon Fighting":
		w1List = twfWeapons
		w2List = twfWeapons
	case "Single Weapon Fighting":
		if req.Swashbuckling {
			w1List = swashWeapons
			w2List = append([]string{"none", "buckler", "orb"}, runearmOffhand...)
		} else {
			w1List = twfWeapons
			switch req.OffhandStyle {
			case "Buckler":
				w2List = []string{"buckler"}
			case "Shield":
				w2List = shieldTypes
			case "Orb":
				w2List = []string{"orb"}
			case "Runearm":
				w2List = runearmOffhand
				requireW2 = true
			default:
				w2List = []string{"none"}
			}
		}
	case "Sword and Board":
		w1List = twfWeapons
		w2List = shieldTypes
	case "Bow":
		w1List = []string{"longbow", "shortbow"}
		w2List = []string{"none"}
		w1Elig = []string{"longbow"}
	case "Repeating Crossbow":
		w1List = []string{"repeating light crossbow", "repeating heavy crossbow"}
		if req.RunearmUse {
			w2List = runearmOffhand
		} else {
			w2List = []string{"none"}
		}
		requireW2 = req.RunearmUse
		w1Elig = []string{"repeating heavy crossbow"}
	case "Great Crossbow":
		w1List = []string{"great crossbow"}
		if req.RunearmUse {
			w2List = runearmOffhand
		} else {
			w2List = []string{"none"}
		}
		requireW2 = req.RunearmUse
		w1Elig = []string{"great crossbow"}
	case "Dual Crossbow":
		w1List = []string{"light crossbow", "heavy crossbow"}
		if req.RunearmUse {
			w2List = runearmOffhand
		} else {
			w2List = []string{"none"}
		}
		requireW2 = req.RunearmUse
		w1Elig = []string{"heavy crossbow"}
	case "Thrown":
		w1List = []string{"throwing dagger", "throwing axe", "dart"}
		w2List = []string{"kama"}
		requireW2 = true
		w1Elig = w1List
		w2Elig = []string{"kama"}
	case "Shuriken":
		w1List = []string{"shuriken"}
		w2List = []string{"kama"}
		requireW2 = true
		w1Elig = []string{"shuriken"}
		w2Elig = []string{"kama"}
	case "Dual Caster":
		w1List = oneHandedWeaponTypes
		w2List = oneHandedWeaponTypes
		requireW2 = true
	case "Stick and Orb":
		w1List = oneHandedWeaponTypes
		w2List = []string{"orb"}
		requireW2 = true
	case "Stick and Shield":
		w1List = oneHandedWeaponTypes
		w2List = shieldTypes
		requireW2 = true
	case "Stick and Runearm":
		w1List = oneHandedWeaponTypes
		w2List = runearmOffhand
		requireW2 = true
	case "Crossbow and Runearm":
		w1List = []string{"light crossbow", "heavy crossbow", "repeating light crossbow", "repeating heavy crossbow", "great crossbow"}
		w2List = runearmOffhand
		requireW2 = true
	case "Single Handed Weapon and Runearm":
		w1List = oneHandedWeaponTypes
		w2List = runearmOffhand
		requireW2 = true
	case "Quarterstaff":
		w1List = []string{"quarterstaff"}
		w2List = []string{"none"}
	case "Two-Handed Weapon":
		w1List = append(append([]string(nil), thfWeapons...), "light crossbow", "heavy crossbow", "repeating light crossbow", "repeating heavy crossbow", "great crossbow")
		w2List = []string{"none"}
	case "Any":
		w1List = nil
		w2List = nil
	default:
		w1List = twfWeapons
		w2List = twfWeapons
	}

	if req.BuildType == "Melee" && req.WeaponDamageType != "" && exactWT == "" {
		if dtList := weaponTypesForDamageType(req.WeaponDamageType); len(dtList) > 0 {
			w1Elig = dtList
		}
	}
	if req.BuildType != "Caster" && exactWT != "" {
		w1List = []string{exactWT}
		if req.BuildType == "Ranged" {
			w1Elig = []string{exactWT}
		} else {
			w1Elig = nil
		}
	}

	restrictFam := true
	if req.CasterRestrictWeaponFam != nil {
		restrictFam = *req.CasterRestrictWeaponFam
	}
	if req.BuildType == "Caster" && restrictFam {
		if w1List != nil {
			w1Elig = w1List
		}
		if ws == "Dual Caster" && w2List != nil {
			w2Elig = w2List
		}
	}
	return w1List, w2List, requireW2, w1Elig, w2Elig
}

// DeriveRequiredSlots returns the ordered list of DDO gear slots present in items.
func DeriveRequiredSlots(items []rules.SolveItem) []string {
	avail := make(map[string]bool)
	for _, it := range items {
		for _, s := range it.Slots {
			if s == "Ring" {
				avail["Ring_1"] = true
				avail["Ring_2"] = true
			} else {
				avail[s] = true
			}
		}
	}
	base := []string{
		"Helmet", "Necklace", "Trinket", "Cloak", "Belt", "Ring_1", "Ring_2",
		"Gloves", "Boots", "Bracers", "Armor", "Goggles", "Weapon1", "Weapon2",
	}
	var out []string
	for _, s := range base {
		if avail[s] {
			out = append(out, s)
		}
	}
	return out
}

func flattenAllPreFilledAugNames(pf map[string]interface{}) []string {
	var out []string
	for _, entry := range pf {
		for _, p := range flattenPreFilledPairs(entry) {
			if p[1] != "" {
				out = append(out, p[1])
			}
		}
	}
	return out
}

// RunOptimization executes a full native Go + HiGHS optimization from catalog.db.
func RunOptimization(db *sql.DB, req SolveRequest) (rules.EvalResult, SolveReport, error) {
	entries, _, err := rules.ParseStatPriorities(req.StatPriorities)
	if err != nil {
		return rules.EvalResult{}, SolveReport{Failed: true, Reason: err.Error()}, err
	}
	priorityNames := make([]string, len(entries))
	for i, e := range entries {
		priorityNames[i] = e.Stat
	}

	maxML := req.MaxLevel
	if maxML <= 0 {
		maxML = 36
	}
	w1List, w2List, reqW2, w1Elig, w2Elig := ResolveWeaponLists(req)

	var preEqNames []string
	for _, nm := range req.PreEquipped {
		if nm != "" {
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
		return rules.EvalResult{}, SolveReport{Failed: true, Reason: err.Error()}, err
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
		return rules.EvalResult{}, SolveReport{Failed: true, Reason: err.Error()}, err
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
			return rules.EvalResult{}, SolveReport{Failed: true, Reason: err.Error()}, err
		}
	}
	topSets, err := rules.ParseTopLevelSets(db, priorityNames)
	if err != nil {
		return rules.EvalResult{}, SolveReport{Failed: true, Reason: err.Error()}, err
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
