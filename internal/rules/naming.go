package rules

import (
	"regexp"
	"strings"
)

var whitespaceRe = regexp.MustCompile(`\s+`)

func stripWSLower(s string) string {
	return strings.ToLower(whitespaceRe.ReplaceAllString(s, ""))
}

// IsProcPresenceFlagType matches Shape A proc buff types, tolerant of spacing.
func IsProcPresenceFlagType(bType string) bool {
	norm := stripWSLower(bType)
	if norm == "" {
		return false
	}
	for _, n := range ProcPresenceFlagTypes {
		if strings.Contains(norm, stripWSLower(n)) {
			return true
		}
	}
	return false
}

// ProcCategories maps canonical proc names (lowercase) to one of:
// "damage", "attunement", "debuff", "cc".
var ProcCategories = map[string]string{
	// Damage procs
	"bitter frostbite":                "damage",
	"dripping with magma":             "damage",
	"grip of venom":                   "damage",
	"lightning lash":                  "damage",
	"lingering acidic burn":           "damage",
	"revel in blood":                  "damage",
	"rippling energy":                 "damage",
	"rupturing echo":                  "damage",
	"inflict blight":                  "damage",
	"eternal fire":                    "damage",
	"eternal holy burst":              "damage",
	"noxious venom spike":             "damage",
	"coalesced flame":                 "damage",
	"blunt trauma":                    "damage",
	"shadow spike":                    "damage",
	"sinister chill":                  "damage",
	"cerulean wave":                   "damage",
	"brazen brilliance":               "damage",
	"brilliance of the shattered sun": "damage",
	"burning glory":                   "damage",
	"royalty's frigid response":       "damage",
	"vulkoor's bite":                  "damage",
	// Elemental attunements
	"alchemical fire attunement":  "attunement",
	"alchemical water attunement": "attunement",
	"alchemical air attunement":   "attunement",
	"alchemical earth attunement": "attunement",
	// Debuffs
	"legendary salt":        "debuff",
	"legendary dust":        "debuff",
	"legendary ash":         "debuff",
	"legendary ooze":        "debuff",
	"legendary vacuum":      "debuff",
	"vulnerability":         "debuff",
	"fetters of unreality":  "debuff",
	"flamebitten":           "debuff",
	"frostbite":             "debuff",
	"firevulnerability":     "debuff",
	"electricvulnerability": "debuff",
	"coldvulnerability":     "debuff",
	"acidvulnerability":     "debuff",
	"improved destruction":  "debuff",
	"destruction":           "debuff",
	"improved shattermantle": "debuff",
	"shattermantle":         "debuff",
	"legendary ice":         "debuff",
	"freezing ice":          "debuff",
	"overwhelming despair":  "debuff",
	"spell turmoil":         "debuff",
	"mind tear":             "debuff",
	"quenched":              "debuff",
	"tendon slice":          "debuff",
	"antimagic spike":       "debuff",
	"legendary negation":    "debuff",
	"legendary steam":       "debuff",
	// Crowd Control / Utility
	"coronach":                     "cc",
	"memory of binding":            "cc",
	"memory of butchery":           "cc",
	"nightsinger":                  "cc",
	"sound and silence":            "cc",
	"sounding":                     "cc",
	"spell resonance":              "cc",
	"stone prison":                 "cc",
	"the artblade's gift":          "cc",
	"the mummy's gift":             "cc",
	"vile grip of the hidden hand": "cc",
	"titania's warmth":             "cc",
	"paranoia":                     "cc",
	"legendary affirmation":        "cc",
}

// ProcCanonicalTags maps a proc name to extra canonical tags (e.g. "legendary vacuum" -> "vulnerability")
// so users searching or filtering by general debuff names match all equivalent sources.
var ProcCanonicalTags = map[string][]string{
	"legendary vacuum":       {"vulnerability", "vacuum"},
	"fetters of unreality":   {"vulnerability"},
	"flamebitten":            {"vulnerability"},
	"frostbite":              {"vulnerability"},
	"firevulnerability":      {"vulnerability"},
	"electricvulnerability":  {"vulnerability"},
	"coldvulnerability":      {"vulnerability"},
	"acidvulnerability":      {"vulnerability"},
	"improved destruction":   {"destruction"},
	"improved shattermantle": {"shattermantle"},
	"legendary salt":         {"salt"},
	"legendary dust":         {"dust"},
	"legendary ash":          {"ash"},
	"legendary ooze":         {"ooze"},
	"legendary ice":          {"freezing ice", "ice"},
}

// AugmentIsWeaponCompatible returns true if an augment's slot types indicate it can
// be slotted into a weapon (used to scope "any weapon proc").
func AugmentIsWeaponCompatible(augTypes []string, augName string) bool {
	for _, t := range augTypes {
		tl := strings.ToLower(strings.TrimSpace(t))
		if tl == "" {
			continue
		}
		if tl == "red" || tl == "purple" || tl == "orange" ||
			strings.Contains(tl, "(weapon)") ||
			strings.Contains(tl, "weapon:") ||
			strings.HasPrefix(tl, "greensteel weapon") ||
			strings.HasPrefix(tl, "thunderforged") ||
			strings.HasPrefix(tl, "legendary alchemical") ||
			strings.HasPrefix(tl, "sovereign rune") ||
			tl == "sealed in fire" {
			return true
		}
	}
	return false
}

func resolveProcInfo(candidateText string) (canonical string, category string, tags []string) {
	candNorm := stripWSLower(candidateText)
	if candNorm == "" {
		return "", "", nil
	}
	// Exact / longest-key match against ProcCategories (handles "Legendary Vile Grip of the Hidden Hand" -> "vile grip of the hidden hand")
	bestKey := ""
	for k := range ProcCategories {
		if strings.Contains(candNorm, stripWSLower(k)) {
			if len(k) > len(bestKey) {
				bestKey = k
			}
		}
	}
	if bestKey == "" {
		return strings.ToLower(strings.TrimSpace(candidateText)), "", nil
	}
	cat := ProcCategories[bestKey]
	tagSet := map[string]bool{bestKey: true}
	var outTags []string
	outTags = append(outTags, bestKey)
	for _, t := range ProcCanonicalTags[bestKey] {
		if !tagSet[t] {
			tagSet[t] = true
			outTags = append(outTags, t)
		}
	}
	return bestKey, cat, outTags
}

// ProcPriorityMatches returns all user priorities matched by candidateText,
// supporting exact proc names, canonical debuff tags ("vulnerability", "salt", "dust", ...),
// and wildcard priorities ("any proc", "any weapon proc", "any damage proc",
// "any elemental attunement", "any debuff") with optional sub_selections OR-filtering.
func ProcPriorityMatches(candidateText string, priorities []string, isWeaponSource bool, subSelections map[string][]string) []string {
	candNorm := stripWSLower(candidateText)
	if candNorm == "" {
		return nil
	}
	canon, cat, tags := resolveProcInfo(candidateText)

	matchesSubSelection := func(subs []string) bool {
		if len(subs) == 0 {
			return true
		}
		for _, sub := range subs {
			subNorm := stripWSLower(sub)
			if subNorm == "" {
				continue
			}
			if strings.Contains(candNorm, subNorm) {
				return true
			}
			for _, t := range tags {
				if strings.Contains(stripWSLower(t), subNorm) || strings.Contains(subNorm, stripWSLower(t)) {
					return true
				}
			}
		}
		return false
	}

	var out []string
	seen := make(map[string]bool)
	for _, p := range priorities {
		pBase := StripCapSuffix(p)
		pClean := strings.ToLower(strings.TrimSpace(pBase))
		pNorm := stripWSLower(pBase)
		if pNorm == "" || seen[pBase] {
			continue
		}

		matched := false
		switch pClean {
		case "any proc":
			matched = canon != "" && matchesSubSelection(subSelections[pClean])
		case "any weapon proc":
			matched = isWeaponSource && canon != "" && matchesSubSelection(subSelections[pClean])
		case "any damage proc":
			matched = cat == "damage" && matchesSubSelection(subSelections[pClean])
		case "any elemental attunement":
			matched = cat == "attunement" && matchesSubSelection(subSelections[pClean])
		case "any debuff", "debuff", "debuffs":
			matched = cat == "debuff" && matchesSubSelection(subSelections[pClean])
		default:
			if strings.Contains(candNorm, pNorm) {
				matched = true
			} else {
				for _, t := range tags {
					if stripWSLower(t) == pNorm {
						matched = true
						break
					}
				}
			}
		}

		if matched {
			seen[pBase] = true
			out = append(out, pBase)
		}
	}
	return out
}

// ProcPriorityMatch performs plain substring match against user priorities for proc flags.
func ProcPriorityMatch(candidateText string, priorities []string) string {
	matches := ProcPriorityMatches(candidateText, priorities, true, nil)
	if len(matches) > 0 {
		return matches[0]
	}
	return ""
}

var SkillNames = []string{
	"balance", "bluff", "concentration", "diplomacy", "disable device",
	"haggle", "heal", "hide", "intimidate", "jump", "listen",
	"move silently", "open lock", "perform", "repair", "search",
	"spellcraft", "spot", "swim", "tumble", "use magic device",
}

func PriorityWantsSkill(pClean string) bool {
	if strings.Contains(pClean, "skill") {
		return true
	}
	for _, s := range SkillNames {
		if strings.Contains(pClean, s) {
			return true
		}
	}
	return false
}

var BonusTypePrefixes = map[string]bool{
	"sacred": true, "quality": true, "profane": true, "artifact": true,
	"insightful": true, "exceptional": true, "equipment": true,
	"legendary": true, "enhancement": true, "fortune": true,
}

func SplitBonusTypePrefix(pClean string) (string, string) {
	first, rest, found := strings.Cut(pClean, " ")
	if found && BonusTypePrefixes[first] && rest != "" {
		return first, rest
	}
	return "", pClean
}

type elementTerms struct {
	Power   []string
	Lore    []string
	CritDmg []string
}

var ElementSpellTerms = map[string]elementTerms{
	"cold": {
		Power:   []string{"glaciation", "ice spellpower", "ice spell power", "powerofthefrozenstorm", "power of the frozen storm", "powerofthecreepingdust", "power of creeping dust", "power of the frozen thunderstorm", "powerofthefrozendepths"},
		Lore:    []string{"icelore", "ice lore", "ice spelllore", "ice spell lore", "frozen storm lore", "creepingdustlore", "creeping dust lore", "frozen thunderstorm lore", "frozendepthslore"},
		CritDmg: []string{"iceintensity"},
	},
	"fire": {
		Power:   []string{"combustion", "fire spellpower", "power of the firestorm", "powerofthefirestorm", "power of the flames of darkness", "power of the flames of purity"},
		Lore:    []string{"firelore", "fire lore", "firestorm lore", "purifying flame lore"},
		CritDmg: []string{"fireintensity", "fire intensity"},
	},
	"electric": {
		Power:   []string{"magnetism", "electric spellpower", "electric spell power", "powerofthefrozenstorm", "power of the firestorm", "power of the thunderstorm", "power of the frozen thunderstorm"},
		Lore:    []string{"lightninglore", "lightning lore", "electriclore", "frozen storm lore", "firestorm lore", "thunderstorm lore", "frozen thunderstorm lore"},
		CritDmg: []string{"lightningintensity"},
	},
	"acid": {
		Power:   []string{"corrosion", "acid spellpower", "acid spell power", "powerofthecreepingdust", "poweroftheblight"},
		Lore:    []string{"acidlore", "acid lore", "earthlore", "creepingdustlore", "blightedlore"},
		CritDmg: []string{"acid intensity"},
	},
	"poison": {
		Power:   []string{"poison spellpower", "poisonspellpower", "poweroftheblight", "power of the blight", "power of the moonlit haunt", "powerofthemoonlithaunt"},
		Lore:    []string{"poisonlore", "poison lore", "blightedlore", "blighted lore", "moonlit haunt lore", "moonlithauntlore"},
		CritDmg: []string{"poison spellcriticaldamage"},
	},
	"sonic": {
		Power:   []string{"resonance", "sonic spellpower", "sonic spell power", "power of the thunderstorm", "power of the frozen thunderstorm"},
		Lore:    []string{"soniclore", "sonic lore", "musiclore", "music lore", "thunderstorm lore", "frozen thunderstorm lore"},
		CritDmg: []string{"sonicintensity"},
	},
	"positive": {
		Power:   []string{"devotion", "positive spellpower", "positive spell power", "power of the silver flame", "powerofthedarkrestoration"},
		Lore:    []string{"healinglore", "healing lore", "positivelore", "positive lore", "silver flame lore", "darkrestorationlore", "sacredgroundlore"},
		CritDmg: []string{"healingintensity"},
	},
	"negative": {
		Power:   []string{"nullification", "negative spellpower", "negative spell power", "powerofthefrozendepths", "power of the flames of darkness", "powerofthedarkrestoration", "power of the moonlit haunt", "powerofthemoonlithaunt", "poweroftheblight", "power of the blight"},
		Lore:    []string{"voidlore", "void lore", "voidlorenumeral", "nullificationlore", "darkrestorationlore", "moonlit haunt lore", "moonlithauntlore", "blightedlore", "blighted lore"},
		CritDmg: []string{"voidintensity"},
	},
	"light": {
		Power:   []string{"radiance", "alignment spellpower", "light/alignment spellpower", "light spellpower", "power of the silver flame", "power of the flames of purity"},
		Lore:    []string{"radiancelore", "radiance lore", "light/alignment spelllore", "silver flame lore", "sacredgroundlore"},
		CritDmg: []string{"light/alignment spellcriticaldamage", "radianceintensity"},
	},
	"radiance": {
		Power:   []string{"radiance", "alignment spellpower", "light/alignment spellpower", "light spellpower", "power of the silver flame", "power of the flames of purity"},
		Lore:    []string{"radiancelore", "radiance lore", "light/alignment spelllore", "silver flame lore", "sacredgroundlore"},
		CritDmg: []string{"light/alignment spellcriticaldamage", "radianceintensity"},
	},
	"alignment": {
		Power:   []string{"alignment spellpower", "light/alignment spellpower", "light spellpower", "radiance", "power of the silver flame", "power of the flames of purity"},
		Lore:    []string{"light/alignment spelllore", "radiancelore", "radiance lore", "silver flame lore", "sacredgroundlore"},
		CritDmg: []string{"light/alignment spellcriticaldamage", "radianceintensity"},
	},
	"repair": {
		Power:   []string{"reconstruction", "rust spellpower", "repair spellpower"},
		Lore:    []string{"repairlore", "repair lore", "rustlore"},
		CritDmg: []string{"repairintensity"},
	},
	"reconstruction": {
		Power:   []string{"reconstruction", "rust spellpower", "repair spellpower"},
		Lore:    []string{"repairlore", "repair lore", "rustlore"},
		CritDmg: []string{"repairintensity"},
	},
	"rust": {
		Power:   []string{"rust spellpower", "reconstruction", "repair spellpower"},
		Lore:    []string{"rustlore", "rust lore", "repairlore"},
		CritDmg: []string{"rust spellcriticaldamage", "repairintensity"},
	},
	"force": {
		Power:   []string{"impulse", "force spellpower", "force spell power", "power of the moonlit haunt", "powerofthemoonlithaunt"},
		Lore:    []string{"kineticlore", "kinetic lore", "forcelore", "moonlit haunt lore", "moonlithauntlore"},
		CritDmg: []string{"kineticintensity"},
	},
	"impulse": {
		Power:   []string{"impulse", "force spellpower", "force spell power", "power of the moonlit haunt", "powerofthemoonlithaunt"},
		Lore:    []string{"kineticlore", "kinetic lore", "forcelore", "moonlit haunt lore", "moonlithauntlore"},
		CritDmg: []string{"kineticintensity"},
	},
	"physical": {
		Power:   []string{"physical spellpower", "impulse", "power of the moonlit haunt", "powerofthemoonlithaunt"},
		Lore:    []string{"physical spelllore", "kineticlore", "moonlit haunt lore", "moonlithauntlore"},
		CritDmg: []string{"physical spellcriticaldamage", "kineticintensity"},
	},
	"good": {
		Power:   []string{"good spellpower"},
		Lore:    []string{"good spelllore"},
		CritDmg: []string{"good spellcriticaldamage"},
	},
	"evil": {
		Power:   []string{"evil spellpower", "poweroftheblight", "power of the blight"},
		Lore:    []string{"evil spelllore", "blightedlore", "blighted lore"},
		CritDmg: []string{"evil spellcriticaldamage"},
	},
	"lawful": {
		Power:   []string{"lawful spellpower"},
		Lore:    []string{"lawful spelllore"},
		CritDmg: []string{"lawful spellcriticaldamage"},
	},
	"chaos": {
		Power:   []string{"chaos spellpower"},
		Lore:    []string{"chaos spelllore"},
		CritDmg: []string{"chaos spellcriticaldamage"},
	},
}

var UniversalPowerTerms = []string{
	"potency", "universalspellpower", "universal spell power", "universal spellpower",
	"all spellpower", "all spell power", "spellpower all", "spellcastingimplement",
}

var UniversalLoreTerms = []string{
	"universalspelllore", "universal spell lore", "universal spell crit",
	"all spelllore", "all spell lore", "spelllore all", "spell lore weapon",
	"spelllorenumeral",
}

var UniversalCritDmgTerms = []string{
	"universalspellcriticaldamage", "universal spell critical damage",
	"all spellcriticaldamage", "all spell critical damage", "spellcriticaldamage all",
	"all spell critical damage", "spell critical damage all",
}

var TacticalPriorityMarkers = []string{
	"tactical", "stun", "trip", "sunder", "assassinate", "combat mastery",
}

func MatchTerms(pClean string) (direct []string, implied []string) {
	direct = []string{pClean, strings.ReplaceAll(pClean, " ", "")}

	switch pClean {
	case "prr":
		direct = append(direct, "physical resistance", "physicalresistancerating", "physicalsheltering", "physical sheltering")
	case "mrr":
		direct = append(direct, "magical resistance", "magicalresistancerating", "magicalsheltering", "magical sheltering")
	case "hamp", "healing amp", "healing amplification":
		direct = append(direct, "healingamplification", "healing amplification")
	case "negative healing amp", "negative healing amplification", "negative amplification":
		direct = append(direct, "negativehealingamplification", "negativeamplification")
	case "hp", "hit points", "hitpoints":
		direct = append(direct, "hitpoints", "hit points")
	case "all saves", "saves":
		direct = append(direct, "all savebonus", "parryingnumber")
	case "armor piercing", "fortification bypass":
		direct = append(direct, "armorpiercing", "armor piercing", "fortificationbypass", "fortification bypass")
	case "melee alacrity":
		direct = append(direct, "weapon_alacrity", "melee weaponalacrityclass")
	case "ranged alacrity":
		direct = append(direct, "weapon_alacrity", "ranged weaponalacrityclass")
	case "spell points":
		direct = append(direct, "wizardrynumber", "wizardry")
	case "stun", "stunning":
		direct = append(direct, "stunning", "stun tacticaldc")
		implied = append(implied, "combatmastery", "combat mastery")
	case "trip", "vertigo":
		direct = append(direct, "vertigo", "trip tacticaldc")
		implied = append(implied, "combatmastery", "combat mastery")
	case "sunder", "shatter":
		direct = append(direct, "shatter", "sunder tacticaldc")
		implied = append(implied, "combatmastery", "combat mastery")
	case "tactical dc":
		direct = append(direct, "combatmastery", "combat mastery", "all tacticaldc")
	case "sneak attack attack":
		direct = append(direct, "sneakattackattack", "deception", "sneak attack")
	case "sneak attack damage":
		direct = append(direct, "sneakattackdamage", "sneak attack damage")
	case "sneak attack dice":
		direct = append(direct, "sneakattackdice", "sneak attack dice")
	case "deception":
		direct = append(direct, "deception", "improved deception", "sneakattackdamage")
	case "imbue dice", "bonus imbue dice":
		direct = append(direct, "imbuedice", "imbue dice", "bonus imbue dice")
	case "helpless damage", "damage vs helpless":
		direct = append(direct, "helplessdamage", "helpless damage", "damage vs helpless")
	}

	if strings.HasSuffix(pClean, " absorption") {
		ele := strings.TrimSpace(strings.TrimSuffix(pClean, " absorption"))
		if ele != "" {
			direct = append(direct, ele+" energyabsorbance", ele+"energyabsorbance", ele+" absorption")
		}
	}

	if strings.Contains(pClean, "spell power") || strings.Contains(pClean, "spellpower") {
		direct = append(direct, strings.ReplaceAll(pClean, "spell power", "spellpower"))
		ele := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(pClean, "spell power", ""), "spellpower", ""))
		if et, ok := ElementSpellTerms[ele]; ok && len(et.Power) > 0 {
			direct = append(direct, et.Power...)
		}
		if ele == "all" || ele == "universal" || ele == "universal spell" {
			direct = append(direct, UniversalPowerTerms...)
		} else {
			implied = append(implied, UniversalPowerTerms...)
		}
	}

	if strings.Contains(pClean, "spell crit chance") || strings.Contains(pClean, "spell lore") || strings.Contains(pClean, "spelllore") {
		ele := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(pClean, "spell crit chance", ""), "spell lore", ""), "spelllore", ""))
		direct = append(direct, ele+" spelllore", ele+" spell lore")
		if et, ok := ElementSpellTerms[ele]; ok && len(et.Lore) > 0 {
			direct = append(direct, et.Lore...)
		}
		if ele == "all" || ele == "universal" || ele == "universal spell" {
			direct = append(direct, UniversalLoreTerms...)
		} else {
			implied = append(implied, UniversalLoreTerms...)
		}
	}

	if strings.Contains(pClean, "spell crit damage") || strings.Contains(pClean, "spell critical damage") || strings.Contains(pClean, "spellcriticaldamage") {
		ele := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(pClean, "spell crit damage", ""), "spell critical damage", ""), "spellcriticaldamage", ""))
		direct = append(direct, ele+" spellcriticaldamage", ele+" spell critical damage")
		if et, ok := ElementSpellTerms[ele]; ok && len(et.CritDmg) > 0 {
			direct = append(direct, et.CritDmg...)
		}
		if ele == "all" || ele == "universal" || ele == "universal spell" {
			direct = append(direct, UniversalCritDmgTerms...)
		} else {
			implied = append(implied, UniversalCritDmgTerms...)
		}
	}

	wantsTactical := false
	for _, m := range TacticalPriorityMarkers {
		if strings.Contains(pClean, m) {
			wantsTactical = true
			break
		}
	}
	if !wantsTactical && (strings.Contains(pClean, "dc") || strings.Contains(pClean, "focus")) {
		school := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(pClean, "dc", ""), "focus", ""), "spell", ""))
		if school != "" && school != "mastery" && school != "all" && school != "universal" {
			direct = append(direct,
				school+" spellfocus",
				school+" spell focus",
				school+" schoolfocusnumber",
				school+" spelldc",
			)
		}
		universalDC := []string{"spell focus mastery", "spellfocusmastery", "all spelldc", "spellfocus", "spellfocusnumber"}
		if pClean == "spell focus mastery" || pClean == "spellfocusmastery" || pClean == "all spelldc" || pClean == "universal spelldc" {
			direct = append(direct, universalDC...)
		} else {
			implied = append(implied, universalDC...)
		}
	}

	return direct, implied
}

func anyContains(haystack string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}

func dedupStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func NormalizeAllStatNames(typ, item, desc string, priorities []string, bonusType string) []string {
	typL := strings.ToLower(typ)
	itemL := strings.ToLower(item)
	descL := strings.ToLower(desc)
	btL := strings.ToLower(strings.TrimSpace(bonusType))

	isSkillBuff := strings.Contains(typL, "skill") || strings.Contains(itemL, "skill")
	isHirelingBuff := strings.Contains(typL, "hireling") || strings.Contains(itemL, "hireling")
	isSaveBuff := strings.Contains(typL, "save") || strings.Contains(itemL, "save")
	isLoreBuff := strings.Contains(typL, "lore")
	isCritDmgBuff := strings.Contains(typL, "criticaldamage") || strings.Contains(typL, "critical damage") || strings.Contains(typL, "intensity")
	isAmpBuff := strings.Contains(typL, "amplification")
	isDefenseBuff := strings.Contains(typL, "resistance") || strings.Contains(typL, "absorption")
	isAttunementBuff := strings.Contains(typL, "attunement")
	isMRRCap := strings.Contains(typL, "mrrcap")
	isFortBypass := strings.Contains(typL, "fortificationbypass") || strings.Contains(typL, "armorpiercing")
	isDodgeCap := strings.Contains(typL, "dodgecap")
	isDodgeBypass := strings.Contains(typL, "dodgebypass")
	isNegAmp := strings.Contains(typL, "negativehealingamplification") || strings.Contains(typL, "negativeamplification")
	isHPPct := strings.Contains(typL, "hitpointspercent") || typL == "legendary conditioning"
	isAllAbilitiesBuff := typL == "profane well rounded" || (typL == "abilitybonus" && itemL == "all")
	isUniversalSpellLore := typL == "spelllore" && (itemL == "" || itemL == "iii" || itemL == "vi")

	combined := strings.ToLower(itemL + " " + typL + " " + descL)

	var directMatches []string
	var impliedMatches []string

	for _, p := range priorities {
		pBase := StripCapSuffix(p)
		reqBonus, pClean := SplitBonusTypePrefix(strings.ToLower(pBase))
		if reqBonus != "" && reqBonus != btL {
			continue
		}
		if WeaponBaseStats[pClean] {
			continue
		}
		if isSaveBuff && !strings.Contains(pClean, "save") && !strings.Contains(pClean, "resist") {
			continue
		}
		if isSkillBuff && !PriorityWantsSkill(pClean) {
			continue
		}
		if isHirelingBuff && !strings.Contains(pClean, "hireling") {
			continue
		}
		if isMRRCap && !strings.Contains(pClean, "cap") {
			continue
		}
		if isFortBypass && !strings.Contains(pClean, "bypass") && !strings.Contains(pClean, "piercing") {
			continue
		}
		if isDodgeCap && !strings.Contains(pClean, "cap") {
			continue
		}
		if isDodgeBypass && !strings.Contains(pClean, "bypass") {
			continue
		}
		if isNegAmp && !strings.Contains(pClean, "negative") {
			continue
		}
		if isHPPct && !strings.Contains(pClean, "percent") && !strings.Contains(pClean, "%") {
			continue
		}

		wantsSpellpower := strings.Contains(pClean, "spell power") || strings.Contains(pClean, "spellpower")
		wantsLore := strings.Contains(pClean, "spell crit chance") || strings.Contains(pClean, "spell lore") || strings.Contains(pClean, "spelllore")
		wantsCritDmg := strings.Contains(pClean, "spell crit damage") || strings.Contains(pClean, "spell critical damage") || strings.Contains(pClean, "spellcriticaldamage")

		if wantsSpellpower && (isLoreBuff || isCritDmgBuff || isAmpBuff || isDefenseBuff || isAttunementBuff || typL == "elemental resonance" || typL == "spell resonance") {
			continue
		}
		if wantsLore && (isCritDmgBuff || isAmpBuff || isDefenseBuff || isAttunementBuff) {
			continue
		}
		if wantsCritDmg && (isLoreBuff || isAmpBuff || isDefenseBuff || isAttunementBuff) {
			continue
		}

		if wantsLore && isUniversalSpellLore {
			if pClean == "all spelllore" || pClean == "all spell lore" || pClean == "universal spelllore" || pClean == "universal spell lore" {
				directMatches = append(directMatches, pBase)
			} else {
				impliedMatches = append(impliedMatches, pBase)
			}
			continue
		}

		if (pClean == "prr" || pClean == "mrr") && typL == "sheltering" {
			directMatches = append(directMatches, pBase)
			continue
		}

		if (pClean == "all saves" || pClean == "saves") && typL == "resistance" && itemL == "" {
			directMatches = append(directMatches, pBase)
			continue
		}

		if isAllAbilitiesBuff {
			switch pClean {
			case "strength", "dexterity", "constitution", "intelligence", "wisdom", "charisma", "all abilities", "ability scores":
				directMatches = append(directMatches, pBase)
				continue
			}
		}

		if typL == "legendary conditioning" {
			switch pClean {
			case "hit points %", "hp %", "hit points percent", "hp percent", "hitpointspercent", "hitpoints percent":
				directMatches = append(directMatches, pBase)
				continue
			}
		}

		direct, implied := MatchTerms(pClean)
		if anyContains(combined, direct) {
			directMatches = append(directMatches, pBase)
		} else if anyContains(combined, implied) {
			impliedMatches = append(impliedMatches, pBase)
		}
	}

	if len(directMatches) > 0 {
		return dedupStrings(directMatches)
	}
	if len(impliedMatches) > 0 {
		return dedupStrings(impliedMatches)
	}
	return nil
}

func NormalizeStatName(typ, item, desc string, priorities []string, bonusType string) string {
	matches := NormalizeAllStatNames(typ, item, desc, priorities, bonusType)
	if len(matches) > 0 {
		return matches[0]
	}
	return ""
}

func WantedWeaponStatsFor(priorities []string) map[string]string {
	wanted := make(map[string]string)
	for _, p := range priorities {
		base := StripCapSuffix(p)
		low := strings.ToLower(base)
		if WeaponBaseStats[low] {
			wanted[low] = base
		}
	}
	return wanted
}
