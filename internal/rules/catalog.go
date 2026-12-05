package rules

import (
	"database/sql"
	"encoding/xml"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type RecalculateRequest struct {
	GearsetName        string                 `json:"gearset_name"`
	MaxLevel           int                    `json:"max_level"`
	BuildType          string                 `json:"build_type"`
	StatPriorities     []PriorityInput        `json:"stat_priorities"`
	PreEquipped        map[string]string      `json:"pre_equipped"`
	PreFilledAugments  map[string]interface{} `json:"pre_filled_augments"`
	PreFilledFiligrees map[string][]string    `json:"pre_filled_filigrees"`
	BaselineBonuses    []BaselineBonus        `json:"baseline_bonuses,omitempty"`
}

type StatSearchEntry struct {
	SourceType string   `json:"sourceType"`
	SourceName string   `json:"sourceName"`
	BonusType  string   `json:"bonusType"`
	Value      float64  `json:"value"`
	ML         int      `json:"ml"`
	Slots      []string `json:"slots,omitempty"`
	Pack       *string  `json:"pack,omitempty"`
}

const sqlChunkSize = 400

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func evalBuffs(
	rawType, rawTarget, bonusType string,
	value float64,
	priorities []string,
	wantedWeaponStats map[string]string,
	withRaw bool,
) []Buff {
	return evalBuffsEx(rawType, rawTarget, bonusType, value, priorities, wantedWeaponStats, withRaw, true, nil)
}

func evalBuffsEx(
	rawType, rawTarget, bonusType string,
	value float64,
	priorities []string,
	wantedWeaponStats map[string]string,
	withRaw bool,
	isWeaponSource bool,
	subSelections map[string][]string,
) []Buff {
	bt := CanonicalBonusType(bonusType)
	if WeaponBaseStats[rawType] {
		if len(wantedWeaponStats) == 0 {
			return nil
		}
		userName, ok := wantedWeaponStats[rawType]
		if !ok || userName == "" {
			return nil
		}
		return []Buff{{
			Stat:      userName,
			BonusType: bt,
			Value:     value,
			RawType:   rawType,
			RawTarget: "",
			HasRaw:    withRaw,
		}}
	}

	if bt == ProcBonusType && IsProcPresenceFlagType(rawType) {
		procStats := ProcPriorityMatches(rawType, priorities, isWeaponSource, subSelections)
		if len(procStats) == 0 {
			return nil
		}
		out := make([]Buff, 0, len(procStats))
		for _, ps := range procStats {
			out = append(out, Buff{
				Stat:      ps,
				BonusType: ProcBonusType,
				Value:     1.0,
				RawType:   rawType,
				RawTarget: "",
				HasRaw:    withRaw,
			})
		}
		return out
	}

	stats := NormalizeAllStatNames(rawType, rawTarget, "", priorities, bt)
	if len(stats) == 0 {
		return nil
	}
	out := make([]Buff, 0, len(stats))
	for _, st := range stats {
		out = append(out, Buff{
			Stat:      st,
			BonusType: bt,
			Value:     value,
			RawType:   rawType,
			RawTarget: rawTarget,
			HasRaw:    withRaw,
		})
	}
	return out
}

func loadTiers(db *sql.DB, originHint string, priorities []string) (map[string]map[int][]Buff, error) {
	sets := make(map[string]map[int][]Buff)
	rows, err := db.Query(`
		SELECT gs.name, st.piece_count FROM set_tier st
		JOIN gear_set gs ON gs.uuid = st.set_uuid
		WHERE st.origin_hint = ?
		ORDER BY gs.name, st.piece_count`, originHint)
	if err != nil {
		return nil, fmt.Errorf("querying set_tier (%s): %w", originHint, err)
	}
	for rows.Next() {
		var name string
		var cnt int
		if err := rows.Scan(&name, &cnt); err != nil {
			rows.Close()
			return nil, err
		}
		if sets[name] == nil {
			sets[name] = make(map[int][]Buff)
		}
		if _, ok := sets[name][cnt]; !ok {
			sets[name][cnt] = nil
		}
	}
	rows.Close()

	efRows, err := db.Query(`
		SELECT gs.name, st.piece_count, ef.bonus_type, ef.value, s.raw_type, COALESCE(s.raw_target, '')
		FROM set_tier st
		JOIN gear_set gs ON gs.uuid = st.set_uuid
		JOIN effect ef ON ef.source_uuid = st.uuid
		JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0
		JOIN stat s ON s.uuid = et.stat_uuid
		WHERE st.origin_hint = ?
		ORDER BY gs.name, st.piece_count, ef.ordinal`, originHint)
	if err != nil {
		return nil, fmt.Errorf("querying set_tier effects (%s): %w", originHint, err)
	}
	defer efRows.Close()
	for efRows.Next() {
		var setName, bt, rawType, rawTarget string
		var cnt int
		var val float64
		if err := efRows.Scan(&setName, &cnt, &bt, &val, &rawType, &rawTarget); err != nil {
			return nil, err
		}
		for _, b := range evalBuffs(rawType, rawTarget, bt, val, priorities, nil, false) {
			sets[setName][cnt] = append(sets[setName][cnt], b)
		}
	}
	return sets, efRows.Err()
}

func ParseTopLevelSets(db *sql.DB, priorities []string) (map[string]map[int][]Buff, error) {
	return loadTiers(db, "top_level", priorities)
}

func ResolveEquippedItems(db *sql.DB, names []string, priorities []string) (map[string]ItemRecord, []string, error) {
	wanted := make([]string, 0, len(names))
	seen := make(map[string]bool)
	for _, n := range names {
		if strings.TrimSpace(n) != "" && !seen[n] {
			seen[n] = true
			wanted = append(wanted, n)
		}
	}
	if len(wanted) == 0 {
		return map[string]ItemRecord{}, nil, nil
	}

	type rawItem struct {
		uuid       string
		name       string
		file       string
		ml         int
		minor      bool
		isRaid     bool
		isRare     bool
		rareSource string
		pack       *string
		slots      []string
		sets       []string
		buffs      []Buff
	}
	byUUID := make(map[string]*rawItem)
	foundNames := make(map[string]bool)

	hasRare := tableHasColumn(db, "item", "is_rare") && tableHasColumn(db, "item", "rare_source")
	scanItemRows := func(rows *sql.Rows) error {
		defer rows.Close()
		for rows.Next() {
			var uuid, name, srcFile, rareSource string
			var ml int
			var isMinor, isRaid, isRare int
			var pack sql.NullString
			if hasRare {
				if err := rows.Scan(&uuid, &name, &srcFile, &ml, &isMinor, &isRaid, &isRare, &rareSource, &pack); err != nil {
					return err
				}
			} else {
				if err := rows.Scan(&uuid, &name, &srcFile, &ml, &isMinor, &isRaid, &pack); err != nil {
					return err
				}
			}
			var packPtr *string
			if pack.Valid && pack.String != "" {
				p := pack.String
				packPtr = &p
			}
			if _, exists := byUUID[uuid]; !exists {
				byUUID[uuid] = &rawItem{
					uuid:       uuid,
					name:       name,
					file:       srcFile,
					ml:         ml,
					minor:      isMinor != 0,
					isRaid:     isRaid != 0,
					isRare:     isRare != 0,
					rareSource: rareSource,
					pack:       packPtr,
				}
			}
			foundNames[name] = true
		}
		return rows.Err()
	}

	itemSelectCols := "uuid, name, source_file, min_level, is_minor_artifact, is_raid, adventure_pack"
	if hasRare {
		itemSelectCols = "uuid, name, source_file, min_level, is_minor_artifact, is_raid, is_rare, COALESCE(rare_source, ''), adventure_pack"
	}

	for i := 0; i < len(wanted); i += sqlChunkSize {
		end := i + sqlChunkSize
		if end > len(wanted) {
			end = len(wanted)
		}
		chunk := wanted[i:end]
		args := make([]interface{}, len(chunk))
		for idx, w := range chunk {
			args[idx] = w
		}
		rows, err := db.Query(
			`SELECT `+itemSelectCols+` FROM item WHERE name IN (`+placeholders(len(chunk))+`)`,
			args...,
		)
		if err != nil {
			return nil, nil, err
		}
		if err := scanItemRows(rows); err != nil {
			return nil, nil, err
		}
	}

	lowerToReq := make(map[string]string)
	for _, req := range wanted {
		if foundNames[req] {
			continue
		}
		rows, err := db.Query(
			`SELECT `+itemSelectCols+` FROM item WHERE lower(name) = ?`,
			strings.ToLower(strings.TrimSpace(req)),
		)
		if err != nil {
			return nil, nil, err
		}
		if err := scanItemRows(rows); err != nil {
			return nil, nil, err
		}
		lowerToReq[strings.ToLower(strings.TrimSpace(req))] = req
	}

	uuids := make([]string, 0, len(byUUID))
	for u := range byUUID {
		uuids = append(uuids, u)
	}
	sort.Strings(uuids)

	wantedWeaponStats := WantedWeaponStatsFor(priorities)

	for i := 0; i < len(uuids); i += sqlChunkSize {
		end := i + sqlChunkSize
		if end > len(uuids) {
			end = len(uuids)
		}
		chunk := uuids[i:end]
		args := make([]interface{}, len(chunk))
		for idx, u := range chunk {
			args[idx] = u
		}
		ph := placeholders(len(chunk))

		sRows, err := db.Query(`SELECT item_uuid, slot FROM item_slot WHERE item_uuid IN (`+ph+`)`, args...)
		if err != nil {
			return nil, nil, err
		}
		for sRows.Next() {
			var iu, slot string
			if err := sRows.Scan(&iu, &slot); err != nil {
				sRows.Close()
				return nil, nil, err
			}
			byUUID[iu].slots = append(byUUID[iu].slots, slot)
		}
		sRows.Close()

		setRows, err := db.Query(`SELECT its.item_uuid, gs.name FROM item_set its JOIN gear_set gs ON gs.uuid = its.set_uuid WHERE its.item_uuid IN (`+ph+`)`, args...)
		if err != nil {
			return nil, nil, err
		}
		for setRows.Next() {
			var iu, sName string
			if err := setRows.Scan(&iu, &sName); err != nil {
				setRows.Close()
				return nil, nil, err
			}
			byUUID[iu].sets = append(byUUID[iu].sets, sName)
		}
		setRows.Close()

		efRows, err := db.Query(`
			SELECT ef.source_uuid, ef.bonus_type, ef.value, s.raw_type, COALESCE(s.raw_target, '')
			FROM effect ef
			JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0
			JOIN stat s ON s.uuid = et.stat_uuid
			WHERE ef.source_uuid IN (`+ph+`)
			ORDER BY ef.source_uuid, ef.ordinal`, args...)
		if err != nil {
			return nil, nil, err
		}
		for efRows.Next() {
			var iu, bt, rt, rtarget string
			var val float64
			if err := efRows.Scan(&iu, &bt, &val, &rt, &rtarget); err != nil {
				efRows.Close()
				return nil, nil, err
			}
			for _, b := range evalBuffs(rt, rtarget, bt, val, priorities, wantedWeaponStats, true) {
				byUUID[iu].buffs = append(byUUID[iu].buffs, b)
			}
		}
		efRows.Close()
	}

	byName := make(map[string]ItemRecord, len(byUUID))
	for _, u := range uuids {
		it := byUUID[u]
		rec := ItemRecord{
			Name:   it.name,
			File:   it.file,
			ML:     it.ml,
			Slots:  it.slots,
			Buffs:  it.buffs,
			Sets:   it.sets,
			Minor:      it.minor,
			IsRaid:     it.isRaid,
			IsRare:     it.isRare,
			RareSource: it.rareSource,
			Pack:       it.pack,
		}
		byName[it.name] = rec
		if reqAlias, ok := lowerToReq[strings.ToLower(strings.TrimSpace(it.name))]; ok {
			if _, exists := byName[reqAlias]; !exists {
				byName[reqAlias] = rec
			}
		}
	}

	var missing []string
	for _, n := range wanted {
		if _, ok := byName[n]; !ok {
			missing = append(missing, n)
		}
	}
	return byName, missing, nil
}

type xmlAugmentMeta struct {
	Types            []string `xml:"Type"`
	SetBonuses       []string `xml:"SetBonus"`
	SuppressSetBonus *string  `xml:"SuppressSetBonus"`
	ChooseLevel      *string  `xml:"ChooseLevel"`
	Levels           string   `xml:"Levels"`
	LevelValue       string   `xml:"LevelValue"`
	LevelValue2      string   `xml:"LevelValue2"`
}

func parseAugmentXMLMeta(rawXML, fallbackColour string) xmlAugmentMeta {
	var meta xmlAugmentMeta
	if rawXML != "" {
		_ = xml.Unmarshal([]byte(rawXML), &meta)
	}
	var cleaned []string
	for _, t := range meta.Types {
		if ts := strings.TrimSpace(t); ts != "" {
			cleaned = append(cleaned, ts)
		}
	}
	if len(cleaned) == 0 && fallbackColour != "" {
		cleaned = []string{fallbackColour}
	}
	meta.Types = cleaned
	var cleanSets []string
	for _, s := range meta.SetBonuses {
		if ss := strings.TrimSpace(s); ss != "" {
			cleanSets = append(cleanSets, ss)
		}
	}
	meta.SetBonuses = cleanSets
	return meta
}

func ResolveEquippedAugments(db *sql.DB, names []string, priorities []string) (map[string][]AugmentRecord, []string, error) {
	wantedSet := make(map[string]bool)
	for _, n := range names {
		if strings.TrimSpace(n) != "" {
			wantedSet[n] = true
		}
	}
	if len(wantedSet) == 0 {
		return map[string][]AugmentRecord{}, nil, nil
	}
	wanted := make([]string, 0, len(wantedSet))
	for n := range wantedSet {
		wanted = append(wanted, n)
	}
	sort.Strings(wanted)

	type rawAug struct {
		uuid   string
		name   string
		colour string
		ml     int
		rawXML string
		types  []string
		sets   []string
		sup    bool
		buffs  []Buff
	}
	byUUID := make(map[string]*rawAug)

	for i := 0; i < len(wanted); i += sqlChunkSize {
		end := i + sqlChunkSize
		if end > len(wanted) {
			end = len(wanted)
		}
		chunk := wanted[i:end]
		args := make([]interface{}, len(chunk))
		for idx, w := range chunk {
			args[idx] = w
		}
		rows, err := db.Query(
			`SELECT uuid, name, colour, min_level, COALESCE(raw_xml, '')
			 FROM augment WHERE name IN (`+placeholders(len(chunk))+`)`,
			args...,
		)
		if err != nil {
			return nil, nil, err
		}
		for rows.Next() {
			var uuid, name, colour, rawXML string
			var ml int
			if err := rows.Scan(&uuid, &name, &colour, &ml, &rawXML); err != nil {
				rows.Close()
				return nil, nil, err
			}
			meta := parseAugmentXMLMeta(rawXML, colour)
			byUUID[uuid] = &rawAug{
				uuid:   uuid,
				name:   name,
				colour: colour,
				ml:     ml,
				rawXML: rawXML,
				types:  meta.Types,
				sets:   meta.SetBonuses,
				sup:    meta.SuppressSetBonus != nil,
			}
		}
		rows.Close()
	}

	uuids := make([]string, 0, len(byUUID))
	for u := range byUUID {
		uuids = append(uuids, u)
	}
	sort.Strings(uuids)

	for i := 0; i < len(uuids); i += sqlChunkSize {
		end := i + sqlChunkSize
		if end > len(uuids) {
			end = len(uuids)
		}
		chunk := uuids[i:end]
		args := make([]interface{}, len(chunk))
		for idx, u := range chunk {
			args[idx] = u
		}
		efRows, err := db.Query(`
			SELECT ef.source_uuid, ef.bonus_type, ef.value, s.raw_type, COALESCE(s.raw_target, '')
			FROM effect ef
			JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0
			JOIN stat s ON s.uuid = et.stat_uuid
			WHERE ef.source_uuid IN (`+placeholders(len(chunk))+`)
			ORDER BY ef.source_uuid, ef.ordinal`, args...)
		if err != nil {
			return nil, nil, err
		}
		for efRows.Next() {
			var au, bt, rt, rtarget string
			var val float64
			if err := efRows.Scan(&au, &bt, &val, &rt, &rtarget); err != nil {
				efRows.Close()
				return nil, nil, err
			}
			for _, b := range evalBuffs(rt, rtarget, bt, val, priorities, nil, false) {
				byUUID[au].buffs = append(byUUID[au].buffs, b)
			}
		}
		efRows.Close()
	}

	out := make(map[string][]AugmentRecord)
	for _, u := range uuids {
		a := byUUID[u]
		nameLower := strings.ToLower(strings.TrimSpace(a.name))
		hasProc := false
		for _, b := range a.buffs {
			if b.BonusType == ProcBonusType {
				hasProc = true
				break
			}
		}
		if !hasProc && ProcZeroEffectAugmentNames[nameLower] {
			isWpn := AugmentIsWeaponCompatible(a.types, a.name)
			for _, ps := range ProcPriorityMatches(a.name, priorities, isWpn, nil) {
				a.buffs = append(a.buffs, Buff{Stat: ps, BonusType: ProcBonusType, Value: 1.0})
				hasProc = true
			}
		}
		if !hasProc {
			if alias, ok := ProcAugmentAliases[nameLower]; ok {
				isWpn := AugmentIsWeaponCompatible(a.types, a.name)
				for _, ps := range ProcPriorityMatches(alias, priorities, isWpn, nil) {
					a.buffs = append(a.buffs, Buff{Stat: ps, BonusType: ProcBonusType, Value: 1.0})
				}
			}
		}
		out[a.name] = append(out[a.name], AugmentRecord{
			Name:             a.name,
			Type:             a.colour,
			Types:            a.types,
			Buffs:            a.buffs,
			Sets:             a.sets,
			SuppressSetBonus: a.sup,
			ML:               a.ml,
		})
	}

	var missing []string
	for _, n := range wanted {
		if _, ok := out[n]; !ok {
			missing = append(missing, n)
		}
	}
	return out, missing, nil
}

type xmlInlineEffect struct {
	Types  []string `xml:"Type"`
	Bonus  string   `xml:"Bonus"`
	Items  []string `xml:"Item"`
	Amount string   `xml:"Amount"`
}

type xmlInlineOption struct {
	Name       string            `xml:"Name"`
	MinLevel   string            `xml:"MinLevel"`
	Effects    []xmlInlineEffect `xml:"Effect"`
	SetBonuses []string          `xml:"SetBonus"`
}

type xmlInlineItemAugment struct {
	Type    string            `xml:"Type"`
	Options []xmlInlineOption `xml:"Augment"`
}

type xmlInlineItem struct {
	SetBonuses   []string               `xml:"SetBonus"`
	ItemAugments []xmlInlineItemAugment `xml:"ItemAugment"`
}

type InlineChoiceQuery struct {
	SlotType   string
	ChoiceName string
}

func ResolveInlineAugmentsForEquipped(
	db *sql.DB,
	itemName string,
	choiceNames []InlineChoiceQuery,
	priorities []string,
) ([]AugmentRecord, []string, bool) {
	if len(choiceNames) == 0 || strings.TrimSpace(itemName) == "" {
		return nil, nil, false
	}
	var rawXML string
	err := db.QueryRow(`SELECT COALESCE(raw_xml, '') FROM item WHERE name = ? LIMIT 1`, itemName).Scan(&rawXML)
	if err == sql.ErrNoRows {
		err = db.QueryRow(`SELECT COALESCE(raw_xml, '') FROM item WHERE lower(name) = ? LIMIT 1`, strings.ToLower(strings.TrimSpace(itemName))).Scan(&rawXML)
	}
	if err != nil || rawXML == "" {
		return nil, nil, false
	}

	var parsed xmlInlineItem
	if err := xml.Unmarshal([]byte(rawXML), &parsed); err != nil {
		return nil, nil, false
	}

	type inlineOpt struct {
		name  string
		ml    int
		buffs []Buff
		sets  []string
	}
	type inlineSlot struct {
		typ     string
		options []inlineOpt
	}

	var slots []inlineSlot
	hasInlineSet := false
	for _, ia := range parsed.ItemAugments {
		if len(ia.Options) == 0 {
			continue
		}
		var opts []inlineOpt
		for _, opt := range ia.Options {
			nm := strings.TrimSpace(opt.Name)
			if nm == "" {
				continue
			}
			ml := 0
			if mlS := strings.TrimSpace(opt.MinLevel); mlS != "" {
				if v, err := strconv.ParseFloat(mlS, 64); err == nil {
					ml = int(v)
				}
			}
			var buffs []Buff
			for _, ef := range opt.Effects {
				val, err := strconv.ParseFloat(strings.TrimSpace(ef.Amount), 64)
				if err != nil || strings.TrimSpace(ef.Bonus) == "" {
					continue
				}
				itemsList := ef.Items
				if len(itemsList) == 0 {
					itemsList = []string{""}
				}
				for _, t := range ef.Types {
					if strings.TrimSpace(t) == "" {
						continue
					}
					for _, it := range itemsList {
						buffs = append(buffs, evalBuffs(t, it, ef.Bonus, val, priorities, nil, false)...)
					}
				}
			}
			nameL := strings.ToLower(nm)
			hasProc := false
			for _, b := range buffs {
				if b.BonusType == ProcBonusType {
					hasProc = true
					break
				}
			}
			if !hasProc && ProcZeroEffectAugmentNames[nameL] {
				for _, ps := range ProcPriorityMatches(nm, priorities, true, nil) {
					buffs = append(buffs, Buff{Stat: ps, BonusType: ProcBonusType, Value: 1.0})
					hasProc = true
				}
			}
			if !hasProc {
				if alias, ok := ProcAugmentAliases[nameL]; ok {
					for _, ps := range ProcPriorityMatches(alias, priorities, true, nil) {
						buffs = append(buffs, Buff{Stat: ps, BonusType: ProcBonusType, Value: 1.0})
					}
				}
			}
			var optSets []string
			for _, s := range opt.SetBonuses {
				if ss := strings.TrimSpace(s); ss != "" {
					optSets = append(optSets, ss)
				}
			}
			if len(optSets) > 0 {
				hasInlineSet = true
			}
			opts = append(opts, inlineOpt{name: nm, ml: ml, buffs: buffs, sets: optSets})
		}
		if len(opts) > 0 {
			slots = append(slots, inlineSlot{typ: strings.TrimSpace(ia.Type), options: opts})
		}
	}

	var directSets []string
	if hasInlineSet {
		for _, s := range parsed.SetBonuses {
			if ss := strings.TrimSpace(s); ss != "" {
				directSets = append(directSets, ss)
			}
		}
	}

	var resolved []AugmentRecord
	usedPos := make(map[int]bool)
	for _, q := range choiceNames {
		cl := strings.ToLower(strings.TrimSpace(q.ChoiceName))
		tl := strings.ToLower(strings.TrimSpace(q.SlotType))

		type cand struct {
			idx int
			sl  inlineSlot
		}
		cands := make([]cand, len(slots))
		for i, sl := range slots {
			cands[i] = cand{idx: i, sl: sl}
		}
		sort.SliceStable(cands, func(i, j int) bool {
			mi := strings.ToLower(cands[i].sl.typ) == tl
			mj := strings.ToLower(cands[j].sl.typ) == tl
			if mi != mj {
				return mi
			}
			return cands[i].idx < cands[j].idx
		})

		for _, c := range cands {
			if usedPos[c.idx] {
				continue
			}
			var matchedOpt *inlineOpt
			for i := range c.sl.options {
				if strings.ToLower(c.sl.options[i].name) == cl {
					matchedOpt = &c.sl.options[i]
					break
				}
			}
			if matchedOpt != nil {
				usedPos[c.idx] = true
				typ := q.SlotType
				if typ == "" {
					typ = c.sl.typ
				}
				resolved = append(resolved, AugmentRecord{
					Name:     matchedOpt.name,
					Type:     typ,
					Types:    []string{typ},
					Buffs:    matchedOpt.buffs,
					Sets:     matchedOpt.sets,
					IsInline: true,
					ML:       matchedOpt.ml,
				})
				break
			}
		}
	}
	return resolved, directSets, hasInlineSet
}

func ResolveEquippedFiligrees(db *sql.DB, names []string, priorities []string) (map[string]FiligreeRecord, map[string]map[int][]Buff, []string, error) {
	wanted := make([]string, 0, len(names))
	seen := make(map[string]bool)
	for _, n := range names {
		if strings.TrimSpace(n) != "" && !seen[n] {
			seen[n] = true
			wanted = append(wanted, n)
		}
	}
	if len(wanted) == 0 {
		return map[string]FiligreeRecord{}, map[string]map[int][]Buff{}, nil, nil
	}

	filSets, err := loadTiers(db, "filigree_file", priorities)
	if err != nil {
		return nil, nil, nil, err
	}

	byUUID := make(map[string]*FiligreeRecord)
	for i := 0; i < len(wanted); i += sqlChunkSize {
		end := i + sqlChunkSize
		if end > len(wanted) {
			end = len(wanted)
		}
		chunk := wanted[i:end]
		args := make([]interface{}, len(chunk))
		for idx, w := range chunk {
			args[idx] = w
		}
		rows, err := db.Query(`
			SELECT f.uuid, f.name, fb.name
			FROM filigree f
			JOIN filigree_base fb ON fb.uuid = f.base_uuid
			WHERE f.name IN (`+placeholders(len(chunk))+`)`, args...)
		if err != nil {
			return nil, nil, nil, err
		}
		for rows.Next() {
			var uuid, name, baseName string
			if err := rows.Scan(&uuid, &name, &baseName); err != nil {
				rows.Close()
				return nil, nil, nil, err
			}
			byUUID[uuid] = &FiligreeRecord{Name: name, BaseName: baseName}
		}
		rows.Close()
	}

	uuids := make([]string, 0, len(byUUID))
	for u := range byUUID {
		uuids = append(uuids, u)
	}
	sort.Strings(uuids)

	for i := 0; i < len(uuids); i += sqlChunkSize {
		end := i + sqlChunkSize
		if end > len(uuids) {
			end = len(uuids)
		}
		chunk := uuids[i:end]
		args := make([]interface{}, len(chunk))
		for idx, u := range chunk {
			args[idx] = u
		}
		ph := placeholders(len(chunk))

		fsRows, err := db.Query(`
			SELECT fs.filigree_uuid, gs.name
			FROM filigree_set fs
			JOIN gear_set gs ON gs.uuid = fs.set_uuid
			WHERE fs.filigree_uuid IN (`+ph+`)
			ORDER BY fs.position`, args...)
		if err != nil {
			return nil, nil, nil, err
		}
		for fsRows.Next() {
			var fu, sn string
			if err := fsRows.Scan(&fu, &sn); err != nil {
				fsRows.Close()
				return nil, nil, nil, err
			}
			if byUUID[fu].Set == "" {
				byUUID[fu].Set = sn
			}
			byUUID[fu].Sets = append(byUUID[fu].Sets, sn)
		}
		fsRows.Close()

		efRows, err := db.Query(`
			SELECT ef.source_uuid, ef.bonus_type, ef.value, s.raw_type, COALESCE(s.raw_target, '')
			FROM effect ef
			JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0
			JOIN stat s ON s.uuid = et.stat_uuid
			WHERE ef.source_uuid IN (`+ph+`)
			ORDER BY ef.source_uuid, ef.ordinal`, args...)
		if err != nil {
			return nil, nil, nil, err
		}
		for efRows.Next() {
			var fu, bt, rt, rtarget string
			var val float64
			if err := efRows.Scan(&fu, &bt, &val, &rt, &rtarget); err != nil {
				efRows.Close()
				return nil, nil, nil, err
			}
			for _, b := range evalBuffs(rt, rtarget, bt, val, priorities, nil, false) {
				byUUID[fu].Buffs = append(byUUID[fu].Buffs, b)
			}
		}
		efRows.Close()
	}

	byName := make(map[string]FiligreeRecord, len(byUUID))
	for _, u := range uuids {
		f := byUUID[u]
		byName[f.Name] = *f
	}
	var missing []string
	for _, n := range wanted {
		if _, ok := byName[n]; !ok {
			missing = append(missing, n)
		}
	}
	sort.Strings(missing)
	return byName, filSets, missing, nil
}

func PrioritiesWithNoSource(db *sql.DB, priorities []string) ([]string, error) {
	wantedWeaponStats := WantedWeaponStatsFor(priorities)
	remaining := append([]string(nil), priorities...)
	matched := make(map[string]bool)

	rows, err := db.Query(`
		SELECT DISTINCT s.raw_type, COALESCE(s.raw_target, ''), e.bonus_type
		FROM effect_target t
		JOIN stat s ON s.uuid = t.stat_uuid
		JOIN effect e ON e.uuid = t.effect_uuid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		if len(remaining) == 0 {
			break
		}
		var rt, rtarget, bt string
		if err := rows.Scan(&rt, &rtarget, &bt); err != nil {
			return nil, err
		}
		var still []string
		for _, p := range remaining {
			if len(evalBuffs(rt, rtarget, bt, 1.0, []string{p}, wantedWeaponStats, false)) > 0 {
				matched[p] = true
			} else {
				still = append(still, p)
			}
		}
		remaining = still
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var out []string
	for _, p := range priorities {
		if !matched[p] {
			out = append(out, p)
		}
	}
	return out, nil
}

func flattenAugmentPairs(entry interface{}) []InlineChoiceQuery {
	var pairs []InlineChoiceQuery
	switch m := entry.(type) {
	case map[string]interface{}:
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, col := range keys {
			switch v := m[col].(type) {
			case string:
				pairs = append(pairs, InlineChoiceQuery{SlotType: col, ChoiceName: v})
			case []interface{}:
				for _, elem := range v {
					if s, ok := elem.(string); ok {
						pairs = append(pairs, InlineChoiceQuery{SlotType: col, ChoiceName: s})
					}
				}
			case []string:
				for _, s := range v {
					pairs = append(pairs, InlineChoiceQuery{SlotType: col, ChoiceName: s})
				}
			}
		}
	case []interface{}:
		for _, elem := range m {
			if s, ok := elem.(string); ok {
				pairs = append(pairs, InlineChoiceQuery{SlotType: "", ChoiceName: s})
			}
		}
	case []string:
		for _, s := range m {
			pairs = append(pairs, InlineChoiceQuery{SlotType: "", ChoiceName: s})
		}
	}
	return pairs
}

func Recalculate(db *sql.DB, req RecalculateRequest) (EvalResult, error) {
	entries, _, err := ParseStatPriorities(req.StatPriorities)
	if err != nil {
		return EvalResult{Success: false, ErrorMessage: err.Error()}, nil
	}
	priorityNames := make([]string, len(entries))
	for i, e := range entries {
		priorityNames[i] = e.Stat
	}

	var equippedNames []string
	for _, n := range req.PreEquipped {
		if strings.TrimSpace(n) != "" {
			equippedNames = append(equippedNames, n)
		}
	}
	if len(equippedNames) == 0 {
		return EvalResult{
			Success:      false,
			ErrorMessage: ValidationPrefix + "there is no equipped gear to recalculate.",
		}, nil
	}

	sets, err := ParseTopLevelSets(db, priorityNames)
	if err != nil {
		return EvalResult{}, err
	}

	var unresolved []UnresolvedRef
	itemsByName, missingItems, err := ResolveEquippedItems(db, equippedNames, priorityNames)
	if err != nil {
		return EvalResult{}, err
	}
	for _, m := range missingItems {
		unresolved = append(unresolved, UnresolvedRef{Kind: "item", Name: m})
	}

	slotNames := make([]string, 0, len(req.PreEquipped))
	for s := range req.PreEquipped {
		slotNames = append(slotNames, s)
	}
	sort.Strings(slotNames)

	equipped := make([]EquippedSlot, 0, len(slotNames))
	equippedBySlot := make(map[string]ItemRecord)
	for _, s := range slotNames {
		nm := req.PreEquipped[s]
		if it, ok := itemsByName[nm]; ok {
			equipped = append(equipped, EquippedSlot{Slot: s, Item: it})
			equippedBySlot[s] = it
		}
	}

	var wantedAugs []string
	for _, entry := range req.PreFilledAugments {
		for _, p := range flattenAugmentPairs(entry) {
			if strings.TrimSpace(p.ChoiceName) != "" {
				wantedAugs = append(wantedAugs, p.ChoiceName)
			}
		}
	}
	augsByName, missingAugs, err := ResolveEquippedAugments(db, wantedAugs, priorityNames)
	if err != nil {
		return EvalResult{}, err
	}

	augsBySlot := make(map[string][]AugmentRecord)
	resolvedInline := make(map[string]bool)
	for _, s := range slotNames {
		entry, ok := req.PreFilledAugments[s]
		if !ok {
			continue
		}
		pairs := flattenAugmentPairs(entry)
		var chosen []AugmentRecord
		var missingForSlot []InlineChoiceQuery
		for _, p := range pairs {
			if strings.TrimSpace(p.ChoiceName) == "" {
				continue
			}
			matches := augsByName[p.ChoiceName]
			if len(matches) == 0 {
				missingForSlot = append(missingForSlot, p)
				continue
			}
			pick := matches[0]
			if p.SlotType != "" {
				cl := strings.ToLower(strings.TrimSpace(p.SlotType))
				for _, m := range matches {
					matched := false
					for _, t := range m.Types {
						if strings.ToLower(strings.TrimSpace(t)) == cl {
							matched = true
							break
						}
					}
					if matched {
						pick = m
						break
					}
				}
			}
			chosen = append(chosen, pick)
		}
		if len(missingForSlot) > 0 {
			if eqItem, exists := equippedBySlot[s]; exists {
				inl, directSets, override := ResolveInlineAugmentsForEquipped(db, eqItem.Name, missingForSlot, priorityNames)
				for _, r := range inl {
					chosen = append(chosen, r)
					resolvedInline[r.Name] = true
				}
				if override {
					for idx := range equipped {
						if equipped[idx].Slot == s {
							equipped[idx].Item.Sets = directSets
						}
					}
				}
			}
		}
		if len(chosen) > 0 {
			augsBySlot[s] = chosen
		}
	}

	for _, m := range missingAugs {
		if !resolvedInline[m] {
			unresolved = append(unresolved, UnresolvedRef{Kind: "augment", Name: m})
		}
	}

	var filNames []string
	filNames = append(filNames, req.PreFilledFiligrees["weapon"]...)
	filNames = append(filNames, req.PreFilledFiligrees["artifact"]...)
	filByName, filSets, missingFils, err := ResolveEquippedFiligrees(db, filNames, priorityNames)
	if err != nil {
		return EvalResult{}, err
	}
	for _, m := range missingFils {
		unresolved = append(unresolved, UnresolvedRef{Kind: "filigree", Name: m})
	}

	for k, tiers := range filSets {
		if sets[k] == nil {
			sets[k] = tiers
		} else {
			for cnt, buffs := range tiers {
				sets[k][cnt] = buffs
			}
		}
	}

	bucketFiligrees := func(bucket string) []FiligreeRecord {
		raw := req.PreFilledFiligrees[bucket]
		out := make([]FiligreeRecord, 0, len(raw))
		for _, nm := range raw {
			if strings.TrimSpace(nm) == "" {
				out = append(out, FiligreeRecord{Name: nm})
				continue
			}
			if f, ok := filByName[nm]; ok {
				out = append(out, f)
			}
		}
		return out
	}

	filWeapon := bucketFiligrees("weapon")
	filArtifact := bucketFiligrees("artifact")

	res := EvaluateGearset(equipped, augsBySlot, filWeapon, filArtifact, sets, entries, unresolved, req.BaselineBonuses)
	unmatched, err := PrioritiesWithNoSource(db, priorityNames)
	if err == nil {
		res.UnmatchedPriorities = unmatched
	}
	return res, nil
}

func resolveChooseLevelValues(meta xmlAugmentMeta, maxLevel int) (v1 float64, hasV2 bool, v2 float64, chosenLvl int, ok bool) {
	if meta.ChooseLevel == nil {
		return 0, false, 0, 0, false
	}
	lvlFields := strings.Fields(meta.Levels)
	valFields := strings.Fields(meta.LevelValue)
	if len(lvlFields) == 0 || len(lvlFields) != len(valFields) {
		return 0, false, 0, 0, false
	}
	levels := make([]int, len(lvlFields))
	values := make([]float64, len(valFields))
	for i := range lvlFields {
		l, err1 := strconv.Atoi(lvlFields[i])
		v, err2 := strconv.ParseFloat(valFields[i], 64)
		if err1 != nil || err2 != nil {
			return 0, false, 0, 0, false
		}
		levels[i] = l
		values[i] = v
	}

	var values2 []float64
	if v2Fields := strings.Fields(meta.LevelValue2); len(v2Fields) == len(levels) {
		parsed2 := make([]float64, len(levels))
		valid := true
		for i, s := range v2Fields {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil {
				valid = false
				break
			}
			parsed2[i] = v
		}
		if valid {
			values2 = parsed2
		}
	}

	bestIdx := -1
	for i, l := range levels {
		if l <= maxLevel {
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return 0, false, 0, 0, false
	}
	if values2 != nil {
		return values[bestIdx], true, values2[bestIdx], levels[bestIdx], true
	}
	return values[bestIdx], false, 0, levels[bestIdx], true
}

var levelValue2RawTypes = map[string]bool{
	"SneakAttackDamage": true,
	"Weapon_Alacrity":   true,
	"SaveBonus":         true,
}

func effectiveAugmentML(name string, ml int) int {
	if strings.EqualFold(strings.TrimSpace(name), "the fury's rage") {
		return 18
	}
	return ml
}

func SearchCatalogByStat(db *sql.DB, query string, minLevel, maxLevel int) ([]StatSearchEntry, error) {
	priorities := []string{query}
	targetKey := NormalizeStatKey(query)
	wantedWeaponStats := WantedWeaponStatsFor(priorities)
	results := make([]StatSearchEntry, 0)

	// 1. Items in [minLevel, maxLevel]
	itemSlots := make(map[string][]string)
	sRows, err := db.Query(`
		SELECT its.item_uuid, its.slot
		FROM item_slot its
		JOIN item i ON i.uuid = its.item_uuid
		WHERE i.min_level BETWEEN ? AND ?`, minLevel, maxLevel)
	if err != nil {
		return nil, err
	}
	for sRows.Next() {
		var iu, sl string
		if err := sRows.Scan(&iu, &sl); err != nil {
			sRows.Close()
			return nil, err
		}
		itemSlots[iu] = append(itemSlots[iu], sl)
	}
	sRows.Close()

	iRows, err := db.Query(`
		SELECT i.uuid, i.name, i.min_level, i.adventure_pack,
		       ef.bonus_type, ef.value, s.raw_type, COALESCE(s.raw_target, '')
		FROM item i
		JOIN effect ef ON ef.source_uuid = i.uuid
		JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0
		JOIN stat s ON s.uuid = et.stat_uuid
		WHERE i.min_level BETWEEN ? AND ?
		ORDER BY i.uuid, ef.ordinal`, minLevel, maxLevel)
	if err != nil {
		return nil, err
	}
	for iRows.Next() {
		var iu, name, bt, rt, rtarget string
		var ml int
		var pack sql.NullString
		var val float64
		if err := iRows.Scan(&iu, &name, &ml, &pack, &bt, &val, &rt, &rtarget); err != nil {
			iRows.Close()
			return nil, err
		}
		var packPtr *string
		if pack.Valid && pack.String != "" {
			p := pack.String
			packPtr = &p
		}
		for _, b := range evalBuffs(rt, rtarget, bt, val, priorities, wantedWeaponStats, false) {
			if NormalizeStatKey(b.Stat) == targetKey {
				results = append(results, StatSearchEntry{
					SourceType: "item",
					SourceName: name,
					BonusType:  b.BonusType,
					Value:      b.Value,
					ML:         ml,
					Slots:      itemSlots[iu],
					Pack:       packPtr,
				})
			}
		}
	}
	iRows.Close()

	// 2. Augments
	type augRow struct {
		name      string
		colour    string
		ml        int
		rawXML    string
		rawBuffs  []struct{ rt, rtarget, bt string; val float64 }
	}
	augs := make(map[string]*augRow)
	aRows, err := db.Query(`SELECT uuid, name, colour, min_level, COALESCE(raw_xml, '') FROM augment`)
	if err != nil {
		return nil, err
	}
	for aRows.Next() {
		var u, nm, col, rawXML string
		var ml int
		if err := aRows.Scan(&u, &nm, &col, &ml, &rawXML); err != nil {
			aRows.Close()
			return nil, err
		}
		augs[u] = &augRow{name: nm, colour: col, ml: effectiveAugmentML(nm, ml), rawXML: rawXML}
	}
	aRows.Close()

	aeRows, err := db.Query(`
		SELECT ef.source_uuid, ef.bonus_type, ef.value, s.raw_type, COALESCE(s.raw_target, '')
		FROM effect ef
		JOIN augment a ON a.uuid = ef.source_uuid
		JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0
		JOIN stat s ON s.uuid = et.stat_uuid
		ORDER BY ef.source_uuid, ef.ordinal`)
	if err != nil {
		return nil, err
	}
	for aeRows.Next() {
		var u, bt, rt, rtarget string
		var val float64
		if err := aeRows.Scan(&u, &bt, &val, &rt, &rtarget); err != nil {
			aeRows.Close()
			return nil, err
		}
		if a := augs[u]; a != nil {
			a.rawBuffs = append(a.rawBuffs, struct {
				rt, rtarget, bt string
				val             float64
			}{rt, rtarget, bt, val})
		}
	}
	aeRows.Close()

	for _, a := range augs {
		var v1, v2 float64
		var hasV2, isScaled bool
		if strings.Contains(a.rawXML, "<ChooseLevel") {
			meta := parseAugmentXMLMeta(a.rawXML, a.colour)
			v1, hasV2, v2, _, isScaled = resolveChooseLevelValues(meta, maxLevel)
		}
		if !isScaled {
			if a.ml < minLevel || a.ml > maxLevel {
				continue
			}
		}
		for _, rb := range a.rawBuffs {
			val := rb.val
			if isScaled {
				if hasV2 && levelValue2RawTypes[rb.rt] {
					val = v2
				} else {
					val = v1
				}
			}
			for _, b := range evalBuffs(rb.rt, rb.rtarget, rb.bt, val, priorities, nil, false) {
				if NormalizeStatKey(b.Stat) == targetKey {
					results = append(results, StatSearchEntry{
						SourceType: "augment",
						SourceName: a.name,
						BonusType:  b.BonusType,
						Value:      b.Value,
						ML:         a.ml,
					})
				}
			}
		}
		nameLower := strings.ToLower(strings.TrimSpace(a.name))
		if ProcZeroEffectAugmentNames[nameLower] {
			if ps := ProcPriorityMatch(a.name, priorities); ps != "" && NormalizeStatKey(ps) == targetKey {
				results = append(results, StatSearchEntry{
					SourceType: "augment",
					SourceName: a.name,
					BonusType:  ProcBonusType,
					Value:      1.0,
					ML:         a.ml,
				})
			}
		}
		if alias, ok := ProcAugmentAliases[nameLower]; ok {
			if ps := ProcPriorityMatch(alias, priorities); ps != "" && NormalizeStatKey(ps) == targetKey {
				results = append(results, StatSearchEntry{
					SourceType: "augment",
					SourceName: a.name,
					BonusType:  ProcBonusType,
					Value:      1.0,
					ML:         a.ml,
				})
			}
		}
	}

	// 3. Filigrees
	fRows, err := db.Query(`
		SELECT f.name, ef.bonus_type, ef.value, s.raw_type, COALESCE(s.raw_target, '')
		FROM filigree f
		JOIN effect ef ON ef.source_uuid = f.uuid
		JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0
		JOIN stat s ON s.uuid = et.stat_uuid
		ORDER BY f.name, ef.ordinal`)
	if err != nil {
		return nil, err
	}
	for fRows.Next() {
		var name, bt, rt, rtarget string
		var val float64
		if err := fRows.Scan(&name, &bt, &val, &rt, &rtarget); err != nil {
			fRows.Close()
			return nil, err
		}
		for _, b := range evalBuffs(rt, rtarget, bt, val, priorities, nil, false) {
			if NormalizeStatKey(b.Stat) == targetKey {
				results = append(results, StatSearchEntry{
					SourceType: "filigree",
					SourceName: name,
					BonusType:  b.BonusType,
					Value:      b.Value,
					ML:         0,
				})
			}
		}
	}
	fRows.Close()

	sort.SliceStable(results, func(i, j int) bool {
		return results[i].Value > results[j].Value
	})
	return results, nil
}
