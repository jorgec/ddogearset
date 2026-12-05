package rules

import (
	"database/sql"
	"encoding/xml"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// StandardSlotCompat maps augment color (lowercase) to the item slot colors it fits.
var StandardSlotCompat = map[string]map[string]bool{
	"colorless": {"colorless": true, "red": true, "blue": true, "yellow": true, "green": true, "orange": true, "purple": true},
	"red":       {"red": true, "orange": true, "purple": true},
	"blue":      {"blue": true, "green": true, "purple": true},
	"yellow":    {"yellow": true, "green": true, "orange": true},
}

// ColorlessAugmentNamePattern matches augments whose XML <Type> is Blue/other
// despite fitting in Colorless slots in DDO.
var ColorlessAugmentNamePattern = regexp.MustCompile(
	`^(Diamond of .+|Set Augment: .+|Globe of .+|Clearwater Diamond|` +
		`Essence of the Epic Litany of the Dead|` +
		`\+\d+ Festive .+|` +
		`Ravil's Book of (?:Legendary )?Recipes|The Master's Gift)$`,
)

// ShieldWeaponTypes lists weapon_type strings (lowercase) that behave as shields in Weapon2.
var ShieldWeaponTypes = map[string]bool{
	"buckler": true, "small shield": true, "large shield": true, "tower shield": true,
}

// AugmentFitsSlot reports whether an augment with augTypes fits in slotColor.
func AugmentFitsSlot(augTypes []string, slotColor, augName string) bool {
	slotLower := strings.ToLower(strings.TrimSpace(slotColor))
	typesLower := make(map[string]bool, len(augTypes))
	for _, t := range augTypes {
		tl := strings.ToLower(strings.TrimSpace(t))
		if tl != "" {
			typesLower[tl] = true
		}
	}

	if slotLower == "colorless" {
		if typesLower["colorless"] {
			return true
		}
		return augName != "" && ColorlessAugmentNamePattern.MatchString(strings.TrimSpace(augName))
	}

	if typesLower[slotLower] {
		return true
	}
	for t := range typesLower {
		if compat, ok := StandardSlotCompat[t]; ok && compat[slotLower] {
			return true
		}
	}
	return false
}

// InlineOption represents one craftable option inside an <ItemAugment>.
type InlineOption struct {
	Name          string
	ML            int
	Buffs         []Buff
	Sets          []string
	GrantAugments []string
}

// InlineSlot represents an <ItemAugment> with nested <Augment> options.
type InlineSlot struct {
	Pos     int
	Type    string
	Options []InlineOption
}

// SolveItem extends ItemRecord with fields required by the MILP builder.
type SolveItem struct {
	ItemRecord
	Augments        []string
	WeaponType      string
	DamageType      string
	CraftableFamily bool
	ASF             int
	InlineSlots     []InlineSlot
}

// SolveItemsRequest configures ParseItemsForSolve.
type SolveItemsRequest struct {
	MaxML                 int
	MinML                 *int
	Priorities            []string
	PrioritySubSelections map[string][]string
	AllowedArmor          string
	AllowedArmorTypes     []string
	AllowedW1             []string
	AllowedW2             []string
	AllowGoMF             bool
	ArtSlotInput          string
	ExcludedPacks         []string
	PreEquippedNames      []string
	OwnedNames            []string // nil => no owned filter
	BypassRareOwnedNames  []string // owned items that bypass exclude_rare_items even in all/prefer mode
	ExcludedItems         []string
	ExcludeRareItems      bool
	MaxASF                *int
	MinMaxDex             *int
	RequireCentered       bool
	IncludeInline         bool
	ExtraMinMLExempt      []string
}

// SolveAugmentsRequest configures ParseAugmentsForSolve.
type SolveAugmentsRequest struct {
	MaxML                 int
	MinML                 *int
	Priorities            []string
	PrioritySubSelections map[string][]string
	PreFilledNames        []string
	OwnedNames            []string // nil => no owned filter
	BypassRareOwnedNames  []string // owned augments that bypass exclude_rare/raid_augments
	ExcludeRareAugments   bool
	ExcludeRaidAugments   bool
	MaxLevel              *int
	IncludeSetAugs        bool
}

func tableHasColumn(db *sql.DB, table, col string) bool {
	rows, err := db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil && name == col {
			return true
		}
	}
	return false
}

type rawBuffRow struct {
	rawType, rawTarget, bonusType string
	value                         float64
}

type xmlArmorMetrics struct {
	ASF        string `xml:"ArcaneSpellFailure"`
	MaxDex     string `xml:"MaxDexBonus"`
	ArmorCheck string `xml:"ArmorCheckPenalty"`
}

func parseArmorMetricsFromXML(rawXML, armorType, weaponType string) (int, *int) {
	asf := 0
	var mdb *int
	if rawXML != "" {
		var m xmlArmorMetrics
		if err := xml.Unmarshal([]byte(rawXML), &m); err == nil {
			if v, err := strconv.Atoi(strings.TrimSpace(m.ASF)); err == nil {
				asf = v
			}
			if v, err := strconv.Atoi(strings.TrimSpace(m.MaxDex)); err == nil {
				mdb = &v
			}
		}
	}
	if asf == 0 {
		at := strings.ToLower(strings.TrimSpace(armorType))
		wt := strings.ToLower(strings.TrimSpace(weaponType))
		switch {
		case at == "light":
			asf = 10
		case at == "medium":
			asf = 25
		case at == "heavy":
			asf = 35
		case wt == "buckler":
			asf = 5
		case wt == "small shield":
			asf = 5
		case wt == "large shield":
			asf = 15
		case wt == "tower shield":
			asf = 50
		}
	}
	return asf, mdb
}

func normalizeGrantColor(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasSuffix(strings.ToLower(s), " augment") {
		s = strings.TrimSpace(s[:len(s)-len(" augment")])
	}
	return s
}

type xmlSolveInlineOpt struct {
	Name          string            `xml:"Name"`
	MinLevel      string            `xml:"MinLevel"`
	Effects       []xmlInlineEffect `xml:"Effect"`
	SetBonuses    []string          `xml:"SetBonus"`
	GrantAugments []string          `xml:"GrantAugment"`
	AddAugments   []string          `xml:"AddAugment"`
}

type xmlSolveInlineItemAug struct {
	Type    string              `xml:"Type"`
	Options []xmlSolveInlineOpt `xml:"Augment"`
}

type xmlSolveInlineItem struct {
	SetBonuses   []string                `xml:"SetBonus"`
	ItemAugments []xmlSolveInlineItemAug `xml:"ItemAugment"`
}

func parseInlineSlotsFromXML(rawXML string, priorities []string, subSelections map[string][]string, isWeaponSource bool, maxML int) ([]InlineSlot, []string, bool) {
	var parsed xmlSolveInlineItem
	if err := xml.Unmarshal([]byte(rawXML), &parsed); err != nil {
		return nil, nil, false
	}
	var out []InlineSlot
	hasInlineSet := false
	for pos, ia := range parsed.ItemAugments {
		if len(ia.Options) == 0 {
			continue
		}
		iaType := strings.TrimSpace(ia.Type)
		var opts []InlineOption
		for _, opt := range ia.Options {
			optName := strings.TrimSpace(opt.Name)
			if optName == "" {
				continue
			}
			optML := 0
			if s := strings.TrimSpace(opt.MinLevel); s != "" {
				if f, err := strconv.ParseFloat(s, 64); err == nil {
					optML = int(f)
				}
			}
			if optML > maxML {
				continue
			}
			var buffs []Buff
			for _, ef := range opt.Effects {
				amt := 0.0
				if s := strings.TrimSpace(ef.Amount); s != "" {
					if f, err := strconv.ParseFloat(s, 64); err == nil {
						amt = f
					}
				}
				rawTarget := strings.Join(ef.Items, ",")
				for _, rt := range ef.Types {
					buffs = append(buffs, evalBuffsEx(rt, rawTarget, ef.Bonus, amt, priorities, nil, false, isWeaponSource, subSelections)...)
				}
			}
			nameL := strings.ToLower(optName)
			hasProc := false
			for _, b := range buffs {
				if b.BonusType == ProcBonusType {
					hasProc = true
					break
				}
			}
			if !hasProc && ProcZeroEffectAugmentNames[nameL] {
				for _, ps := range ProcPriorityMatches(optName, priorities, isWeaponSource, subSelections) {
					buffs = append(buffs, Buff{Stat: ps, BonusType: ProcBonusType, Value: 1})
					hasProc = true
				}
			}
			if !hasProc {
				if alias, ok := ProcAugmentAliases[nameL]; ok {
					for _, ps := range ProcPriorityMatches(alias, priorities, isWeaponSource, subSelections) {
						buffs = append(buffs, Buff{Stat: ps, BonusType: ProcBonusType, Value: 1})
					}
				}
			}
			var optSets []string
			for _, s := range opt.SetBonuses {
				if st := strings.TrimSpace(s); st != "" {
					optSets = append(optSets, st)
				}
			}
			if len(optSets) > 0 {
				hasInlineSet = true
			}
			var grants []string
			for _, g := range append(append([]string(nil), opt.GrantAugments...), opt.AddAugments...) {
				if gn := normalizeGrantColor(g); gn != "" {
					grants = append(grants, gn)
				}
			}
			opts = append(opts, InlineOption{
				Name:          optName,
				ML:            optML,
				Buffs:         buffs,
				Sets:          optSets,
				GrantAugments: grants,
			})
		}
		if len(opts) > 0 {
			out = append(out, InlineSlot{Pos: pos, Type: iaType, Options: opts})
		}
	}
	if hasInlineSet {
		var topSets []string
		for _, s := range parsed.SetBonuses {
			if st := strings.TrimSpace(s); st != "" {
				topSets = append(topSets, st)
			}
		}
		return out, topSets, true
	}
	return out, nil, false
}

var (
	raidUpgradedFromRe = regexp.MustCompile(`(?i)Upgraded from\s+([^,\n]+?)\s+in\s+(?:The\s+)?([A-Z][A-Za-z0-9' \-]+)`)
	raidFromRe         = regexp.MustCompile(`(?i)(?:^|[,;])\s*(?:Upgraded|Crafted)\s+from\s+([^,;\n]+)`)
)

func resolvePackClosure(
	name, dropLoc string,
	allDropLocs map[string]string,
	packLookup map[string]string,
	memo map[string]map[string]bool,
	visiting map[string]bool,
) map[string]bool {
	if cached, ok := memo[name]; ok {
		return cached
	}
	if visiting[name] {
		return nil
	}
	visiting[name] = true
	packs := make(map[string]bool)
	if pk, ok := packLookup[name]; ok && pk != "" {
		packs[pk] = true
	}
	if dropLoc != "" {
		var ingNames []string
		if m := raidUpgradedFromRe.FindStringSubmatch(dropLoc); len(m) >= 2 {
			ingNames = append(ingNames, strings.TrimSpace(m[1]))
		}
		for _, m := range raidFromRe.FindAllStringSubmatch(dropLoc, -1) {
			if len(m) >= 2 {
				ingNames = append(ingNames, strings.TrimSpace(m[1]))
			}
		}
		for _, ing := range ingNames {
			if ing == "" || ing == name {
				continue
			}
			if dl, ok := allDropLocs[ing]; ok {
				for pk := range resolvePackClosure(ing, dl, allDropLocs, packLookup, memo, visiting) {
					packs[pk] = true
				}
			}
		}
	}
	delete(visiting, name)
	memo[name] = packs
	return packs
}

// IsDiscontinuedItem reports whether an item's drop_location belongs to
// content that no longer drops in-game (e.g. pre-U57 Temple of Elemental
// Evil Part One / Part Two chest loot).
func IsDiscontinuedItem(dropLocation string) bool {
	dl := strings.ToLower(strings.TrimSpace(dropLocation))
	return strings.HasPrefix(dl, "temple of elemental evil part one") ||
		strings.HasPrefix(dl, "temple of elemental evil part two")
}

// ParseItemsForSolve loads and filters items from catalog.db for MILP optimization.
func ParseItemsForSolve(db *sql.DB, req SolveItemsRequest) ([]SolveItem, error) {
	minML := int(math.Max(0, float64(req.MaxML-10)))
	if req.MinML != nil {
		minML = *req.MinML
	}

	preEqLower := make(map[string]bool)
	for _, n := range req.PreEquippedNames {
		if nl := strings.ToLower(strings.TrimSpace(n)); nl != "" {
			preEqLower[nl] = true
		}
	}
	exemptLower := make(map[string]bool)
	for _, n := range req.ExtraMinMLExempt {
		if nl := strings.ToLower(strings.TrimSpace(n)); nl != "" && !preEqLower[nl] {
			exemptLower[nl] = true
		}
	}
	var ownedLower map[string]bool
	if req.OwnedNames != nil {
		ownedLower = make(map[string]bool, len(req.OwnedNames))
		for _, n := range req.OwnedNames {
			if nl := strings.ToLower(strings.TrimSpace(n)); nl != "" {
				ownedLower[nl] = true
			}
		}
	}
	excludedLower := make(map[string]bool)
	for _, n := range req.ExcludedItems {
		if nl := strings.ToLower(strings.TrimSpace(n)); nl != "" {
			excludedLower[nl] = true
		}
	}
	excludedPacksSet := make(map[string]bool, len(req.ExcludedPacks))
	for _, p := range req.ExcludedPacks {
		if p != "" {
			excludedPacksSet[p] = true
		}
	}

	needArmorXML := req.MaxASF != nil || req.MinMaxDex != nil
	xmlExpr := "''"
	if needArmorXML {
		xmlExpr = "CASE WHEN (armor_type IS NOT NULL AND armor_type != '') OR lower(coalesce(weapon_type, '')) IN ('buckler','small shield','large shield','tower shield') THEN raw_xml ELSE '' END"
	}

	var whereClauses []string
	var params []interface{}
	mlClauses := []string{"min_level BETWEEN ? AND ?"}
	mlParams := []interface{}{minML, req.MaxML}
	tooManyPre := len(preEqLower) > sqlChunkSize
	if len(preEqLower) > 0 && !tooManyPre {
		mlClauses = append(mlClauses, fmt.Sprintf("lower(name) IN (%s)", placeholders(len(preEqLower))))
		for _, n := range sortedKeys(preEqLower) {
			mlParams = append(mlParams, n)
		}
	}
	if len(exemptLower) > 0 {
		if len(exemptLower) <= sqlChunkSize {
			mlClauses = append(mlClauses, fmt.Sprintf("(min_level <= ? AND lower(name) IN (%s))", placeholders(len(exemptLower))))
			mlParams = append(mlParams, req.MaxML)
			for _, n := range sortedKeys(exemptLower) {
				mlParams = append(mlParams, n)
			}
		} else {
			mlClauses = []string{"min_level <= ?"}
			mlParams = []interface{}{req.MaxML}
		}
	}
	if !tooManyPre {
		whereClauses = append(whereClauses, "("+strings.Join(mlClauses, " OR ")+")")
		params = append(params, mlParams...)
	}

	if !req.AllowGoMF {
		if len(preEqLower) > 0 && !tooManyPre {
			whereClauses = append(whereClauses, fmt.Sprintf("(instr(name, 'Gem of Many Facets') = 0 OR lower(name) IN (%s))", placeholders(len(preEqLower))))
			for _, n := range sortedKeys(preEqLower) {
				params = append(params, n)
			}
		} else if len(preEqLower) == 0 {
			whereClauses = append(whereClauses, "instr(name, 'Gem of Many Facets') = 0")
		}
	}
	if len(excludedPacksSet) > 0 && len(excludedPacksSet) <= 200 && len(preEqLower) == 0 {
		whereClauses = append(whereClauses, fmt.Sprintf("(adventure_pack IS NULL OR adventure_pack NOT IN (%s))", placeholders(len(excludedPacksSet))))
		for _, p := range sortedKeys(excludedPacksSet) {
			params = append(params, p)
		}
	}

	hasRare := tableHasColumn(db, "item", "is_rare") && tableHasColumn(db, "item", "rare_source")
	rareCols := ""
	if hasRare {
		rareCols = ", is_rare, COALESCE(rare_source, '')"
	}
	query := "SELECT uuid, name, source_file, min_level, weapon_type, damage_type, armor_type, is_minor_artifact, is_raid" + rareCols + ", craftable_family, adventure_pack, COALESCE(drop_location, ''), " + xmlExpr + " FROM item"
	if len(whereClauses) > 0 {
		query += " WHERE " + strings.Join(whereClauses, " AND ")
	}
	rows, err := db.Query(query, params...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type rawEntry struct {
		uuid, name, file, weaponType, damageType, armorType, dropLoc, armorXML, rareSource string
		pack                                                                             *string
		ml, asf                                                                          int
		mdb                                                                              *int
		minor, isRaid, isRare, craftFam, hasASF                                          bool
		slots, augments, sets                                                            []string
		rawBuffs                                                                         []rawBuffRow
		inlineSlots                                                                      []InlineSlot
	}
	rawItems := make(map[string]*rawEntry)
	var rawUUIDs []string
	for rows.Next() {
		var u, nm, sf, dl, ax, rs string
		var wt, dt, at, pk sql.NullString
		var ml, im, ir, irare, cf int
		if hasRare {
			if err := rows.Scan(&u, &nm, &sf, &ml, &wt, &dt, &at, &im, &ir, &irare, &rs, &cf, &pk, &dl, &ax); err != nil {
				return nil, err
			}
		} else {
			if err := rows.Scan(&u, &nm, &sf, &ml, &wt, &dt, &at, &im, &ir, &cf, &pk, &dl, &ax); err != nil {
				return nil, err
			}
		}
		var packPtr *string
		if pk.Valid {
			s := pk.String
			packPtr = &s
		}
		rawItems[u] = &rawEntry{
			uuid: u, name: nm, file: sf, ml: ml,
			weaponType: wt.String, damageType: dt.String, armorType: at.String,
			minor: im != 0, isRaid: ir != 0, isRare: irare != 0, rareSource: rs, craftFam: cf != 0,
			pack: packPtr, dropLoc: dl, armorXML: ax,
		}
		rawUUIDs = append(rawUUIDs, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for start := 0; start < len(rawUUIDs); start += sqlChunkSize {
		end := start + sqlChunkSize
		if end > len(rawUUIDs) {
			end = len(rawUUIDs)
		}
		batch := rawUUIDs[start:end]
		args := make([]interface{}, len(batch))
		for i, u := range batch {
			args[i] = u
		}
		sRows, err := db.Query("SELECT item_uuid, slot FROM item_slot WHERE item_uuid IN ("+placeholders(len(batch))+")", args...)
		if err != nil {
			return nil, err
		}
		for sRows.Next() {
			var iu, sl string
			if err := sRows.Scan(&iu, &sl); err != nil {
				sRows.Close()
				return nil, err
			}
			if it := rawItems[iu]; it != nil {
				it.slots = append(it.slots, sl)
			}
		}
		sRows.Close()
	}

	allDropLocs := make(map[string]string)
	packLookup := make(map[string]string)
	if len(excludedPacksSet) > 0 {
		dRows, err := db.Query("SELECT name, COALESCE(drop_location, ''), adventure_pack FROM item")
		if err != nil {
			return nil, err
		}
		for dRows.Next() {
			var nm, dl string
			var pk sql.NullString
			if err := dRows.Scan(&nm, &dl, &pk); err == nil {
				allDropLocs[nm] = dl
				if pk.Valid && pk.String != "" {
					packLookup[nm] = pk.String
				}
			}
		}
		dRows.Close()
	}

	allowedArmorNorm := strings.ToLower(strings.TrimSpace(req.AllowedArmor))
	allowedArmorList := make(map[string]bool)
	for _, a := range req.AllowedArmorTypes {
		if al := strings.ToLower(strings.TrimSpace(a)); al != "" && al != "any" {
			allowedArmorList[al] = true
		}
	}
	w1Set := toLowerSet(req.AllowedW1)
	w2Set := toLowerSet(req.AllowedW2)

	artSlotInput := strings.ToLower(strings.TrimSpace(req.ArtSlotInput))
	forceDino := false
	if strings.Contains(artSlotInput, "(dino)") {
		forceDino = true
		artSlotInput = strings.TrimSpace(strings.ReplaceAll(artSlotInput, "(dino)", ""))
	}
	if artSlotInput == "any" {
		artSlotInput = ""
	}

	bypassRareOwned := make(map[string]bool, len(req.BypassRareOwnedNames)+len(req.OwnedNames))
	for _, n := range req.BypassRareOwnedNames {
		if nl := strings.ToLower(strings.TrimSpace(n)); nl != "" {
			bypassRareOwned[nl] = true
		}
	}
	for _, n := range req.OwnedNames {
		if nl := strings.ToLower(strings.TrimSpace(n)); nl != "" {
			bypassRareOwned[nl] = true
		}
	}

	packMemo := make(map[string]map[string]bool)
	surviving := make(map[string]*rawEntry)
	var survUUIDs []string

	for _, u := range rawUUIDs {
		it := rawItems[u]
		nameL := strings.ToLower(strings.TrimSpace(it.name))
		isPre := preEqLower[nameL]
		if !isPre {
			if it.ml > req.MaxML || (it.ml < minML && !exemptLower[nameL]) {
				continue
			}
			if !req.AllowGoMF && strings.Contains(it.name, "Gem of Many Facets") {
				continue
			}
			if excludedLower[nameL] {
				continue
			}
			if IsDiscontinuedItem(it.dropLoc) {
				continue
			}
			if req.ExcludeRareItems && it.isRare && !bypassRareOwned[nameL] {
				continue
			}
		}
		if len(it.slots) == 0 {
			continue
		}
		origSlots := append([]string(nil), it.slots...)
		slots := append([]string(nil), it.slots...)

		wtL := strings.ToLower(strings.TrimSpace(it.weaponType))
		isShield := ShieldWeaponTypes[wtL]
		if needArmorXML && (containsString(slots, "Armor") || (containsString(slots, "Weapon2") && isShield)) {
			it.asf, it.mdb = parseArmorMetricsFromXML(it.armorXML, it.armorType, it.weaponType)
		}

		if !isPre {
			if it.minor && artSlotInput != "" {
				var matched []string
				for _, s := range slots {
					if strings.Contains(strings.ToLower(s), artSlotInput) {
						matched = append(matched, s)
					}
				}
				if len(matched) == 0 {
					continue
				}
				if forceDino && !strings.Contains(nameL, "dinosaur bone") {
					continue
				}
				slots = matched
			} else if it.minor && forceDino && artSlotInput == "" {
				if !strings.Contains(nameL, "dinosaur bone") {
					continue
				}
			}

			if containsString(slots, "Weapon1") && len(w1Set) > 0 && !w1Set[wtL] {
				slots = removeString(slots, "Weapon1")
			}
			if containsString(slots, "Weapon2") {
				if len(w2Set) > 0 {
					if w2Set["none"] || !w2Set[wtL] {
						slots = removeString(slots, "Weapon2")
					}
				}
				if containsString(slots, "Weapon2") && isShield {
					if req.RequireCentered {
						slots = removeString(slots, "Weapon2")
					} else if req.MaxASF != nil && it.asf > *req.MaxASF {
						slots = removeString(slots, "Weapon2")
					} else if req.MinMaxDex != nil && it.mdb != nil && *it.mdb < *req.MinMaxDex {
						slots = removeString(slots, "Weapon2")
					}
				}
			}
			if containsString(slots, "Armor") {
				atL := strings.ToLower(strings.TrimSpace(it.armorType))
				if len(allowedArmorList) > 0 {
					if atL == "" || !allowedArmorList[atL] {
						slots = removeString(slots, "Armor")
					}
				} else if allowedArmorNorm != "" {
					if atL == "" || !strings.Contains(atL, allowedArmorNorm) {
						slots = removeString(slots, "Armor")
					}
				}
				if containsString(slots, "Armor") && req.RequireCentered && atL != "cloth" {
					slots = removeString(slots, "Armor")
				}
				if containsString(slots, "Armor") && req.MaxASF != nil && it.asf > *req.MaxASF {
					slots = removeString(slots, "Armor")
				}
				if containsString(slots, "Armor") && req.MinMaxDex != nil && it.mdb != nil && *it.mdb < *req.MinMaxDex {
					slots = removeString(slots, "Armor")
				}
			}
		}

		if len(slots) == 0 {
			if isPre {
				slots = origSlots
			} else {
				continue
			}
		}

		if !isPre && len(excludedPacksSet) > 0 {
			if it.pack != nil && excludedPacksSet[*it.pack] {
				continue
			}
			if it.pack == nil || *it.pack == "" {
				reqPacks := resolvePackClosure(it.name, it.dropLoc, allDropLocs, packLookup, packMemo, make(map[string]bool))
				blocked := false
				for pk := range reqPacks {
					if excludedPacksSet[pk] {
						blocked = true
						break
					}
				}
				if blocked {
					continue
				}
			}
		}
		if !isPre && ownedLower != nil && !ownedLower[nameL] {
			continue
		}

		it.slots = slots
		if req.MaxASF != nil && (containsString(slots, "Armor") || (containsString(slots, "Weapon2") && isShield)) {
			it.hasASF = true
		}
		surviving[u] = it
		survUUIDs = append(survUUIDs, u)
	}

	// Stage 2: load child tables ONLY for surviving items.
	for start := 0; start < len(survUUIDs); start += sqlChunkSize {
		end := start + sqlChunkSize
		if end > len(survUUIDs) {
			end = len(survUUIDs)
		}
		batch := survUUIDs[start:end]
		ph := placeholders(len(batch))
		args := make([]interface{}, len(batch))
		for i, u := range batch {
			args[i] = u
		}

		aRows, err := db.Query("SELECT item_uuid, colour FROM item_augment_slot WHERE item_uuid IN ("+ph+") ORDER BY item_uuid, position", args...)
		if err != nil {
			return nil, err
		}
		for aRows.Next() {
			var iu, col string
			if err := aRows.Scan(&iu, &col); err == nil && surviving[iu] != nil {
				surviving[iu].augments = append(surviving[iu].augments, col)
			}
		}
		aRows.Close()

		setRows, err := db.Query("SELECT iset.item_uuid, gs.name FROM item_set iset JOIN gear_set gs ON gs.uuid = iset.set_uuid WHERE iset.item_uuid IN ("+ph+")", args...)
		if err != nil {
			return nil, err
		}
		for setRows.Next() {
			var iu, sn string
			if err := setRows.Scan(&iu, &sn); err == nil && surviving[iu] != nil {
				surviving[iu].sets = append(surviving[iu].sets, sn)
			}
		}
		setRows.Close()

		efRows, err := db.Query("SELECT ef.source_uuid, COALESCE(ef.bonus_type, ''), ef.value, s.raw_type, COALESCE(s.raw_target, '') FROM effect ef JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0 JOIN stat s ON s.uuid = et.stat_uuid WHERE ef.source_uuid IN ("+ph+") ORDER BY ef.source_uuid, ef.ordinal", args...)
		if err != nil {
			return nil, err
		}
		for efRows.Next() {
			var su, bt, rt, rtg string
			var val float64
			if err := efRows.Scan(&su, &bt, &val, &rt, &rtg); err == nil && surviving[su] != nil {
				surviving[su].rawBuffs = append(surviving[su].rawBuffs, rawBuffRow{rawType: rt, rawTarget: rtg, bonusType: bt, value: val})
			}
		}
		efRows.Close()

		if req.IncludeInline {
			inRows, err := db.Query("SELECT uuid, raw_xml FROM item WHERE uuid IN ("+ph+") AND instr(raw_xml, '<Augment>') > 0", args...)
			if err != nil {
				return nil, err
			}
			for inRows.Next() {
				var iu, rx string
				if err := inRows.Scan(&iu, &rx); err == nil && surviving[iu] != nil {
					isWpn := containsString(surviving[iu].slots, "Weapon1") || containsString(surviving[iu].slots, "Weapon2")
					slotsParsed, directSets, hasOverride := parseInlineSlotsFromXML(rx, req.Priorities, req.PrioritySubSelections, isWpn, req.MaxML)
					if len(slotsParsed) > 0 {
						surviving[iu].inlineSlots = slotsParsed
					}
					if hasOverride {
						surviving[iu].sets = directSets
					}
				}
			}
			inRows.Close()
		}
	}

	wantedWpn := WantedWeaponStatsFor(req.Priorities)
	out := make([]SolveItem, 0, len(survUUIDs))
	for _, u := range survUUIDs {
		it := surviving[u]
		isWpn := containsString(it.slots, "Weapon1") || containsString(it.slots, "Weapon2")
		var buffs []Buff
		for _, rb := range it.rawBuffs {
			buffs = append(buffs, evalBuffsEx(rb.rawType, rb.rawTarget, rb.bonusType, rb.value, req.Priorities, wantedWpn, false, isWpn, req.PrioritySubSelections)...)
		}
		asfVal := 0
		if it.hasASF {
			asfVal = it.asf
		}
		out = append(out, SolveItem{
			ItemRecord: ItemRecord{
				Name: it.name, File: it.file, ML: it.ml, Slots: it.slots,
				Buffs: buffs, Sets: it.sets, Minor: it.minor, IsRaid: it.isRaid,
				IsRare: it.isRare, RareSource: it.rareSource, Pack: it.pack,
			},
			Augments:        it.augments,
			WeaponType:      it.weaponType,
			DamageType:      it.damageType,
			CraftableFamily: it.craftFam,
			ASF:             asfVal,
			InlineSlots:     it.inlineSlots,
		})
	}
	return out, nil
}

// ParseAugmentsForSolve loads and filters augments from catalog.db for MILP optimization.
func ParseAugmentsForSolve(db *sql.DB, req SolveAugmentsRequest) ([]AugmentRecord, error) {
	minML := int(math.Max(0, float64(req.MaxML-10)))
	if req.MinML != nil {
		minML = *req.MinML
	}
	preFilledLower := make(map[string]bool)
	for _, n := range req.PreFilledNames {
		if nl := strings.ToLower(strings.TrimSpace(n)); nl != "" {
			preFilledLower[nl] = true
		}
	}
	var ownedLower map[string]bool
	if req.OwnedNames != nil {
		ownedLower = make(map[string]bool, len(req.OwnedNames))
		for _, n := range req.OwnedNames {
			if nl := strings.ToLower(strings.TrimSpace(n)); nl != "" {
				ownedLower[nl] = true
			}
		}
	}

	clauses := []string{"(min_level BETWEEN ? AND ?)"}
	params := []interface{}{minML, req.MaxML}
	if req.MaxLevel != nil {
		clauses = append(clauses, "instr(raw_xml, '<ChooseLevel') > 0")
	}
	if req.IncludeSetAugs {
		clauses = append(clauses, `(instr(raw_xml, '<SetBonus>') > 0 AND (min_level <= ? OR lower(name) = "the fury's rage"))`)
		params = append(params, req.MaxML)
	}
	tooManyPre := len(preFilledLower) > sqlChunkSize
	if len(preFilledLower) > 0 && !tooManyPre {
		clauses = append(clauses, fmt.Sprintf("lower(name) IN (%s)", placeholders(len(preFilledLower))))
		for _, n := range sortedKeys(preFilledLower) {
			params = append(params, n)
		}
	}
	if minML > 0 {
		var prefixSQLs []string
		for _, p := range ExemptAugmentTypePrefixes {
			prefixSQLs = append(prefixSQLs, fmt.Sprintf("lower(colour) LIKE '%s%%'", p))
		}
		clauses = append(clauses, fmt.Sprintf(
			"(min_level <= ? AND (lower(name) IN (%s) OR %s OR EXISTS (SELECT 1 FROM effect ef WHERE ef.source_uuid = augment.uuid AND lower(ef.bonus_type) IN (%s))))",
			placeholders(len(IconicLowMLAugments)),
			strings.Join(prefixSQLs, " OR "),
			placeholders(len(ExemptAugmentBonusTypes)),
		))
		params = append(params, req.MaxML)
		for _, n := range sortedKeys(IconicLowMLAugments) {
			params = append(params, n)
		}
		for _, bt := range sortedKeys(ExemptAugmentBonusTypes) {
			params = append(params, bt)
		}
	}

	hasAugProv := tableHasColumn(db, "augment", "is_rare") &&
		tableHasColumn(db, "augment", "is_raid") &&
		tableHasColumn(db, "augment", "rare_source")
	augProvCols := ""
	if hasAugProv {
		augProvCols = ", is_rare, is_raid, COALESCE(rare_source, '')"
	}
	query := "SELECT uuid, name, COALESCE(colour, ''), min_level" + augProvCols + ", COALESCE(raw_xml, '') FROM augment"
	if !tooManyPre {
		query += " WHERE " + strings.Join(clauses, " OR ")
	}
	var rows *sql.Rows
	var err error
	if !tooManyPre {
		rows, err = db.Query(query, params...)
	} else {
		rows, err = db.Query(query)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type rawAug struct {
		uuid, name, colour, rareSource, rawXML string
		types                                  []string
		ml                                     int
		isRare, isRaid                         bool
		rawBuffs                               []rawBuffRow
	}
	rawAugs := make(map[string]*rawAug)
	var augUUIDs []string
	for rows.Next() {
		var u, nm, col, rs, rx string
		var ml, irare, iraid int
		if hasAugProv {
			if err := rows.Scan(&u, &nm, &col, &ml, &irare, &iraid, &rs, &rx); err != nil {
				return nil, err
			}
		} else {
			if err := rows.Scan(&u, &nm, &col, &ml, &rx); err != nil {
				return nil, err
			}
		}
		meta := parseAugmentXMLMeta(rx, col)
		rawAugs[u] = &rawAug{
			uuid: u, name: nm, colour: col, rareSource: rs, rawXML: rx,
			isRare: irare != 0, isRaid: iraid != 0,
			types: meta.Types, ml: effectiveAugmentML(nm, ml),
		}
		augUUIDs = append(augUUIDs, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for start := 0; start < len(augUUIDs); start += sqlChunkSize {
		end := start + sqlChunkSize
		if end > len(augUUIDs) {
			end = len(augUUIDs)
		}
		batch := augUUIDs[start:end]
		args := make([]interface{}, len(batch))
		for i, u := range batch {
			args[i] = u
		}
		efRows, err := db.Query("SELECT ef.source_uuid, COALESCE(ef.bonus_type, ''), ef.value, s.raw_type, COALESCE(s.raw_target, '') FROM effect ef JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0 JOIN stat s ON s.uuid = et.stat_uuid WHERE ef.source_uuid IN ("+placeholders(len(batch))+") ORDER BY ef.source_uuid, ef.ordinal", args...)
		if err != nil {
			return nil, err
		}
		for efRows.Next() {
			var su, bt, rt, rtg string
			var val float64
			if err := efRows.Scan(&su, &bt, &val, &rt, &rtg); err == nil && rawAugs[su] != nil {
				rawAugs[su].rawBuffs = append(rawAugs[su].rawBuffs, rawBuffRow{rawType: rt, rawTarget: rtg, bonusType: bt, value: val})
			}
		}
		efRows.Close()
	}

	bypassRareAug := make(map[string]bool, len(req.BypassRareOwnedNames)+len(req.OwnedNames))
	for _, n := range req.BypassRareOwnedNames {
		if nl := strings.ToLower(strings.TrimSpace(n)); nl != "" {
			bypassRareAug[nl] = true
		}
	}
	for _, n := range req.OwnedNames {
		if nl := strings.ToLower(strings.TrimSpace(n)); nl != "" {
			bypassRareAug[nl] = true
		}
	}

	out := make([]AugmentRecord, 0, len(augUUIDs))
	for _, u := range augUUIDs {
		a := rawAugs[u]
		nameL := strings.ToLower(strings.TrimSpace(a.name))
		isPre := preFilledLower[nameL]
		if !isPre && ownedLower != nil && !ownedLower[nameL] {
			continue
		}
		if !isPre && !bypassRareAug[nameL] {
			if req.ExcludeRareAugments && a.isRare {
				continue
			}
			if req.ExcludeRaidAugments && a.isRaid {
				continue
			}
		}

		meta := parseAugmentXMLMeta(a.rawXML, a.colour)
		isLevelScaled := false
		var lv1, lv2 float64
		var hasV2 bool
		var chosenLvl int
		if req.MaxLevel != nil {
			lv1, hasV2, lv2, chosenLvl, isLevelScaled = resolveChooseLevelValues(meta, *req.MaxLevel)
		}

		var buffs []Buff
		isWpnAug := AugmentIsWeaponCompatible(a.types, a.name)
		for _, rb := range a.rawBuffs {
			effVal := rb.value
			if isLevelScaled {
				if hasV2 && levelValue2RawTypes[rb.rawType] {
					effVal = lv2
				} else {
					effVal = lv1
				}
			}
			buffs = append(buffs, evalBuffsEx(rb.rawType, rb.rawTarget, rb.bonusType, effVal, req.Priorities, nil, false, isWpnAug, req.PrioritySubSelections)...)
		}

		var augSets []string
		augSuppress := false
		if req.IncludeSetAugs {
			augSets = meta.SetBonuses
			augSuppress = meta.SuppressSetBonus != nil
		}

		var bTypes []string
		if len(buffs) > 0 {
			for _, b := range buffs {
				bTypes = append(bTypes, b.BonusType)
			}
		} else {
			for _, rb := range a.rawBuffs {
				bTypes = append(bTypes, CanonicalBonusType(rb.bonusType))
			}
		}
		exempt := IsMinMLExemptAugment(a.name, a.types, bTypes)
		if req.IncludeSetAugs && len(augSets) > 0 {
			exempt = true
		}

		if !isPre && !isLevelScaled {
			if a.ml > req.MaxML {
				continue
			}
			if a.ml < minML && !exempt {
				continue
			}
		}

		hasProc := false
		for _, b := range buffs {
			if b.BonusType == ProcBonusType {
				hasProc = true
				break
			}
		}
		if !hasProc && ProcZeroEffectAugmentNames[nameL] {
			for _, ps := range ProcPriorityMatches(a.name, req.Priorities, isWpnAug, req.PrioritySubSelections) {
				buffs = append(buffs, Buff{Stat: ps, BonusType: ProcBonusType, Value: 1})
				hasProc = true
			}
		}
		if !hasProc {
			if alias, ok := ProcAugmentAliases[nameL]; ok {
				for _, ps := range ProcPriorityMatches(alias, req.Priorities, isWpnAug, req.PrioritySubSelections) {
					buffs = append(buffs, Buff{Stat: ps, BonusType: ProcBonusType, Value: 1})
				}
			}
		}

		if len(buffs) > 0 || isPre || (req.IncludeSetAugs && len(augSets) > 0) {
			effML := a.ml
			if isLevelScaled {
				effML = chosenLvl
			}
			out = append(out, AugmentRecord{
				Name:             a.name,
				Type:             a.colour,
				Types:            a.types,
				Buffs:            buffs,
				Sets:             augSets,
				SuppressSetBonus: augSuppress,
				IsRare:           a.isRare,
				IsRaid:           a.isRaid,
				RareSource:       a.rareSource,
				ML:               effML,
			})
		}
	}
	return out, nil
}

// ParseFiligreesForSolve loads filigree candidates and filigree set tiers from catalog.db.
func ParseFiligreesForSolve(
	db *sql.DB,
	priorities []string,
	wantedNames map[string]bool,
	includeRare bool,
) ([]FiligreeRecord, map[string]map[int][]Buff, error) {
	sets, err := loadTiers(db, "filigree_file", priorities)
	if err != nil {
		return nil, nil, err
	}

	rows, err := db.Query("SELECT f.uuid, f.name, fb.name FROM filigree f JOIN filigree_base fb ON fb.uuid = f.base_uuid")
	if err != nil {
		return nil, nil, err
	}
	fils := make(map[string]*FiligreeRecord)
	var filUUIDs []string
	for rows.Next() {
		var u, nm, bn string
		if err := rows.Scan(&u, &nm, &bn); err != nil {
			rows.Close()
			return nil, nil, err
		}
		fils[u] = &FiligreeRecord{Name: nm, BaseName: bn}
		filUUIDs = append(filUUIDs, u)
	}
	rows.Close()

	fsRows, err := db.Query("SELECT fs.filigree_uuid, gs.name FROM filigree_set fs JOIN gear_set gs ON gs.uuid = fs.set_uuid ORDER BY fs.position")
	if err != nil {
		return nil, nil, err
	}
	for fsRows.Next() {
		var fu, sn string
		if err := fsRows.Scan(&fu, &sn); err == nil && fils[fu] != nil {
			if fils[fu].Set == "" {
				fils[fu].Set = sn
			}
			fils[fu].Sets = append(fils[fu].Sets, sn)
		}
	}
	fsRows.Close()

	rareClause := ""
	if !includeRare {
		rareClause = " AND ef.is_rare = 0"
	}
	for start := 0; start < len(filUUIDs); start += sqlChunkSize {
		end := start + sqlChunkSize
		if end > len(filUUIDs) {
			end = len(filUUIDs)
		}
		batch := filUUIDs[start:end]
		args := make([]interface{}, len(batch))
		for i, u := range batch {
			args[i] = u
		}
		efRows, err := db.Query("SELECT ef.source_uuid, COALESCE(ef.bonus_type, ''), ef.value, s.raw_type, COALESCE(s.raw_target, '') FROM effect ef JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0 JOIN stat s ON s.uuid = et.stat_uuid WHERE ef.source_uuid IN ("+placeholders(len(batch))+")"+rareClause+" ORDER BY ef.source_uuid, ef.ordinal", args...)
		if err != nil {
			return nil, nil, err
		}
		for efRows.Next() {
			var su, bt, rt, rtg string
			var val float64
			if err := efRows.Scan(&su, &bt, &val, &rt, &rtg); err == nil && fils[su] != nil {
				fils[su].Buffs = append(fils[su].Buffs, evalBuffs(rt, rtg, bt, val, priorities, nil, false)...)
			}
		}
		efRows.Close()
	}

	activeSets := make(map[string]bool)
	for sName, tiers := range sets {
		for _, buffs := range tiers {
			if len(buffs) > 0 {
				activeSets[sName] = true
				break
			}
		}
	}

	var out []FiligreeRecord
	for _, u := range filUUIDs {
		f := fils[u]
		hasActiveSet := false
		for _, sn := range f.Sets {
			if activeSets[sn] {
				hasActiveSet = true
				break
			}
		}
		if len(f.Buffs) > 0 || hasActiveSet || (wantedNames != nil && wantedNames[f.Name]) {
			out = append(out, *f)
		}
	}
	return out, sets, nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func toLowerSet(in []string) map[string]bool {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]bool, len(in))
	for _, s := range in {
		if sl := strings.ToLower(strings.TrimSpace(s)); sl != "" {
			out[sl] = true
		}
	}
	return out
}

func containsString(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}

func removeString(slice []string, target string) []string {
	out := make([]string, 0, len(slice))
	for _, s := range slice {
		if s != target {
			out = append(out, s)
		}
	}
	return out
}
