package main

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"goGearset/internal/appdb"
	"goGearset/internal/catalog"
	"goGearset/internal/models"
	"goGearset/internal/services"
)

// CatalogPackInfo summarizes an AdventurePack/Expansion present in the loaded catalog.
type CatalogPackInfo struct {
	Name        string `json:"name"`
	ItemCount   int    `json:"itemCount"`
	IsExpansion bool   `json:"isExpansion"`
}

// CatalogRaidItem is a slim summary of one raid item used by the Per-Raid Selector modal.
type CatalogRaidItem struct {
	Name     string   `json:"name"`
	MinLevel int      `json:"minLevel"`
	Slots    []string `json:"slots"`
	IsMinor  bool     `json:"isMinor"`
}

// CatalogRaidGroup groups raid items by their source raid quest.
type CatalogRaidGroup struct {
	Name          string            `json:"name"`
	AdventurePack string            `json:"adventurePack"`
	MinLevel      int               `json:"minLevel"`
	MaxLevel      int               `json:"maxLevel"`
	Items         []CatalogRaidItem `json:"items"`
}

// RaidSelectionRule records a user's per-raid item allow/exclude rule:
//   - Mode "all": allow all items from this raid (default)
//   - Mode "none": exclude all items from this raid (0 items)
//   - Mode "choose": allow only the named items in Items
type RaidSelectionRule struct {
	Mode  string   `json:"mode"`
	Items []string `json:"items,omitempty"`
}

// CatalogSnapshot is an immutable point-in-time view of all parsed catalog data
// plus UUID/name/pack/raid indexes. Readers load the atomic pointer lock-free.
type CatalogSnapshot struct {
	DBPath           string
	Source           string
	Meta             catalog.Meta
	Items            []models.XMLItem
	Augments         []models.XMLAugment
	Filigrees        []models.XMLFiligree
	SetBonuses       []models.XMLSetBonus
	Packs            []CatalogPackInfo
	Raids            []CatalogRaidGroup
	ItemsByName      map[string]int
	ItemsByNameLower map[string]int
	AugmentsByName   map[string]int
	FiligreesByName  map[string]int
	SetsByName       map[string]int
	ByUUID           *appdb.SQLCatalog
}

// knownExpansions lists the DDO paid expansions in release order so GetCatalogPacks
// presents them grouped cleanly ahead of adventure packs.
var knownExpansions = []string{
	"Menace of the Underdark",
	"Shadowfell Conspiracy",
	"Mists of Ravenloft",
	"Masterminds of Sharn",
	"Fables of the Feywild",
	"Sinister Secret of Saltmarsh",
	"The Isle of Dread",
	"Vecna Unleashed",
	"Magic of Myth Drannor",
	"Chill of Ravenloft",
	"Terror of Demogorgon",
}

var knownExpansionOrder = func() map[string]int {
	m := make(map[string]int, len(knownExpansions))
	for i, name := range knownExpansions {
		m[name] = i
	}
	return m
}()

func loadCatalogSnapshot(path, source string) (*CatalogSnapshot, []string, error) {
	if err := services.InitEnrichment(packMappingsJSON); err != nil {
		// Enrichment fallback is survivable; items still load.
		_ = err
	}

	db, err := catalog.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()

	var logs []string
	logSkipped := func(kind string, skipped []string) {
		if len(skipped) > 0 {
			logs = append(logs, fmt.Sprintf("Skipped %d unparseable %s row(s); the rest loaded normally.", len(skipped), kind))
		}
	}

	meta, err := catalog.ReadMeta(db)
	if err == nil {
		logs = append(logs, fmt.Sprintf("Catalog v%d (schema %d, built %s)", meta.CatalogVersion, meta.SchemaVersion, meta.BuiltAt))
	}

	items, skippedItems, err := catalog.LoadItems(db)
	logSkipped("item", skippedItems)
	if err != nil {
		return nil, logs, fmt.Errorf("loading items: %w", err)
	}
	services.EnrichItemsInPlace(items)

	augments, skippedAugs, err := catalog.LoadAugments(db)
	logSkipped("augment", skippedAugs)
	if err != nil {
		return nil, logs, fmt.Errorf("loading augments: %w", err)
	}

	filigrees, skippedFils, err := catalog.LoadFiligrees(db)
	logSkipped("filigree", skippedFils)
	if err != nil {
		return nil, logs, fmt.Errorf("loading filigrees: %w", err)
	}

	sets, skippedSets, err := catalog.LoadSetBonuses(db)
	logSkipped("set bonus", skippedSets)
	if err != nil {
		return nil, logs, fmt.Errorf("loading set bonuses: %w", err)
	}

	byUUID, err := appdb.NewSQLCatalog(db)
	if err != nil {
		return nil, logs, fmt.Errorf("loading UUID index: %w", err)
	}

	itemsByName := buildNameIndex(items, func(it models.XMLItem) string { return it.Name })
	itemsByNameLower := buildNameIndex(items, func(it models.XMLItem) string { return strings.ToLower(strings.TrimSpace(it.Name)) })
	augmentsByName := buildNameIndex(augments, func(g models.XMLAugment) string { return g.Name })
	filigreesByName := buildNameIndex(filigrees, func(f models.XMLFiligree) string { return f.Name })
	setsByName := buildNameIndex(sets, func(s models.XMLSetBonus) string { return s.Type })

	packs := buildPackIndex(items)
	raids, err := buildRaidIndex(db, items, itemsByName)
	if err != nil {
		logs = append(logs, fmt.Sprintf("Warning: failed to index raid items: %v", err))
	}

	snap := &CatalogSnapshot{
		DBPath:           path,
		Source:           source,
		Meta:             meta,
		Items:            items,
		Augments:         augments,
		Filigrees:        filigrees,
		SetBonuses:       sets,
		Packs:            packs,
		Raids:            raids,
		ItemsByName:      itemsByName,
		ItemsByNameLower: itemsByNameLower,
		AugmentsByName:   augmentsByName,
		FiligreesByName:  filigreesByName,
		SetsByName:       setsByName,
		ByUUID:           byUUID,
	}
	return snap, logs, nil
}

func buildPackIndex(items []models.XMLItem) []CatalogPackInfo {
	counts := make(map[string]int)
	for _, it := range items {
		pack := strings.TrimSpace(it.AdventurePack)
		if pack == "" {
			continue
		}
		counts[pack]++
	}
	for _, exp := range knownExpansions {
		if _, exists := counts[exp]; !exists {
			counts[exp] = 0
		}
	}
	out := make([]CatalogPackInfo, 0, len(counts))
	for name, cnt := range counts {
		_, isExp := knownExpansionOrder[name]
		out = append(out, CatalogPackInfo{
			Name:        name,
			ItemCount:   cnt,
			IsExpansion: isExp,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsExpansion != out[j].IsExpansion {
			return out[i].IsExpansion
		}
		if out[i].IsExpansion {
			return knownExpansionOrder[out[i].Name] < knownExpansionOrder[out[j].Name]
		}
		return out[i].Name < out[j].Name
	})
	return out
}

const otherRaidGroupName = "Other Raid / Upgraded Items"

func buildRaidIndex(db *sql.DB, items []models.XMLItem, itemsByName map[string]int) ([]CatalogRaidGroup, error) {
	qRows, err := db.Query(`SELECT name, COALESCE(adventure_pack, '') FROM quest WHERE is_raid = 1`)
	if err != nil {
		return nil, fmt.Errorf("querying raid quests: %w", err)
	}
	type raidQuest struct {
		name      string
		nameLower string
		pack      string
	}
	var quests []raidQuest
	questPack := map[string]string{}
	for qRows.Next() {
		var name, pack string
		if err := qRows.Scan(&name, &pack); err != nil {
			qRows.Close()
			return nil, fmt.Errorf("scanning raid quest: %w", err)
		}
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		quests = append(quests, raidQuest{
			name:      name,
			nameLower: strings.ToLower(name),
			pack:      strings.TrimSpace(pack),
		})
		questPack[name] = strings.TrimSpace(pack)
	}
	if err := qRows.Err(); err != nil {
		qRows.Close()
		return nil, err
	}
	qRows.Close()

	// Sort longest name first so longer specific titles suppress shorter substrings
	// within the same clause (e.g. "Legendary Vision of Destruction" vs "Vision of Destruction").
	sort.Slice(quests, func(i, j int) bool {
		if len(quests[i].nameLower) != len(quests[j].nameLower) {
			return len(quests[i].nameLower) > len(quests[j].nameLower)
		}
		return quests[i].name < quests[j].name
	})

	matchClause := func(clauseLower string) []string {
		var hits []raidQuest
		for _, q := range quests {
			if strings.Contains(clauseLower, q.nameLower) {
				hits = append(hits, q)
			}
		}
		var out []string
		for _, h := range hits {
			shadowed := false
			for _, other := range hits {
				if h.name != other.name && strings.Contains(other.nameLower, h.nameLower) {
					shadowed = true
					break
				}
			}
			if !shadowed {
				out = append(out, h.name)
			}
		}
		return out
	}

	matchDropLocation := func(dl string) []string {
		if dl == "" || len(quests) == 0 {
			return nil
		}
		clauses := strings.FieldsFunc(dl, func(r rune) bool {
			return r == ',' || r == ';'
		})
		seen := map[string]bool{}
		var matched []string
		for _, cl := range clauses {
			for _, name := range matchClause(strings.ToLower(cl)) {
				if !seen[name] {
					seen[name] = true
					matched = append(matched, name)
				}
			}
		}
		if len(matched) == 0 {
			for _, name := range matchClause(strings.ToLower(dl)) {
				if !seen[name] {
					seen[name] = true
					matched = append(matched, name)
				}
			}
		}
		return matched
	}

	iRows, err := db.Query(`
		SELECT COALESCE(family_uuid, ''), name, min_level, COALESCE(drop_location, ''),
		       COALESCE(adventure_pack, ''), is_raid, is_minor_artifact
		  FROM item`)
	if err != nil {
		return nil, fmt.Errorf("querying raid items: %w", err)
	}
	type dbItem struct {
		familyUUID string
		name       string
		minLevel   int
		dropLoc    string
		pack       string
		isRaid     bool
		isMinor    bool
		direct     []string
	}
	var all []dbItem
	familyRaids := map[string]map[string]bool{}
	for iRows.Next() {
		var row dbItem
		var raidInt, minorInt int
		if err := iRows.Scan(&row.familyUUID, &row.name, &row.minLevel, &row.dropLoc, &row.pack, &raidInt, &minorInt); err != nil {
			iRows.Close()
			return nil, fmt.Errorf("scanning item: %w", err)
		}
		row.isRaid = raidInt != 0
		row.isMinor = minorInt != 0
		row.direct = matchDropLocation(row.dropLoc)
		if row.familyUUID != "" && len(row.direct) > 0 {
			if familyRaids[row.familyUUID] == nil {
				familyRaids[row.familyUUID] = map[string]bool{}
			}
			for _, rn := range row.direct {
				familyRaids[row.familyUUID][rn] = true
			}
		}
		all = append(all, row)
	}
	if err := iRows.Err(); err != nil {
		iRows.Close()
		return nil, err
	}
	iRows.Close()

	grouped := map[string]map[string]CatalogRaidItem{}
	packVotes := map[string]map[string]int{}

	addToGroup := func(groupName string, row dbItem) {
		if grouped[groupName] == nil {
			grouped[groupName] = map[string]CatalogRaidItem{}
			packVotes[groupName] = map[string]int{}
		}
		var slots []string
		if idx, ok := itemsByName[row.name]; ok && idx < len(items) {
			for _, s := range items[idx].EquipmentSlot.Slots {
				slots = append(slots, s.Local)
			}
		}
		grouped[groupName][row.name] = CatalogRaidItem{
			Name:     row.name,
			MinLevel: row.minLevel,
			Slots:    slots,
			IsMinor:  row.isMinor,
		}
		if p := strings.TrimSpace(row.pack); p != "" {
			packVotes[groupName][p]++
		}
	}

	for _, row := range all {
		if !row.isRaid {
			continue
		}
		targets := row.direct
		if len(targets) == 0 && row.familyUUID != "" && len(familyRaids[row.familyUUID]) > 0 {
			for rn := range familyRaids[row.familyUUID] {
				targets = append(targets, rn)
			}
			sort.Strings(targets)
		}
		if len(targets) == 0 {
			dlLow := strings.ToLower(row.dropLoc)
			if strings.Contains(dlLow, "abyssal catalyst") || strings.Contains(dlLow, "strange catalyst forge") {
				targets = []string{"Terror of the Demon Lords"}
			} else {
				targets = []string{otherRaidGroupName}
			}
		}
		for _, t := range targets {
			addToGroup(t, row)
		}
	}

	out := make([]CatalogRaidGroup, 0, len(grouped))
	for groupName, itemMap := range grouped {
		if len(itemMap) == 0 {
			continue
		}
		groupItems := make([]CatalogRaidItem, 0, len(itemMap))
		minL, maxL := 0, 0
		for _, it := range itemMap {
			if len(groupItems) == 0 || it.MinLevel < minL {
				minL = it.MinLevel
			}
			if it.MinLevel > maxL {
				maxL = it.MinLevel
			}
			groupItems = append(groupItems, it)
		}
		sort.Slice(groupItems, func(i, j int) bool {
			if groupItems[i].MinLevel != groupItems[j].MinLevel {
				return groupItems[i].MinLevel > groupItems[j].MinLevel
			}
			return groupItems[i].Name < groupItems[j].Name
		})
		pack := questPack[groupName]
		if pack == "" {
			bestCnt := 0
			for p, cnt := range packVotes[groupName] {
				if cnt > bestCnt || (cnt == bestCnt && p < pack) {
					bestCnt = cnt
					pack = p
				}
			}
		}
		out = append(out, CatalogRaidGroup{
			Name:          groupName,
			AdventurePack: pack,
			MinLevel:      minL,
			MaxLevel:      maxL,
			Items:         groupItems,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == otherRaidGroupName && out[j].Name != otherRaidGroupName {
			return false
		}
		if out[j].Name == otherRaidGroupName && out[i].Name != otherRaidGroupName {
			return true
		}
		if out[i].MaxLevel != out[j].MaxLevel {
			return out[i].MaxLevel > out[j].MaxLevel
		}
		return out[i].Name < out[j].Name
	})

	return out, nil
}

// expandRaidSelectionExclusions computes all raid item names to exclude based on per-raid rules.
// Multi-raid items use union inclusion: excluded only if EVERY raid containing the item disallows it.
func expandRaidSelectionExclusions(raids []CatalogRaidGroup, selections map[string]RaidSelectionRule) []string {
	if len(selections) == 0 || len(raids) == 0 {
		return nil
	}
	seenInRaid := make(map[string]bool)
	anyAllowed := make(map[string]bool)

	for _, raid := range raids {
		rule, ok := selections[raid.Name]
		mode := "all"
		if ok && rule.Mode != "" {
			mode = strings.ToLower(strings.TrimSpace(rule.Mode))
		}
		var chosen map[string]bool
		if mode == "choose" {
			chosen = make(map[string]bool, len(rule.Items))
			for _, name := range rule.Items {
				chosen[name] = true
			}
		}
		for _, it := range raid.Items {
			seenInRaid[it.Name] = true
			allowed := true
			switch mode {
			case "none":
				allowed = false
			case "choose":
				allowed = chosen[it.Name]
			}
			if allowed {
				anyAllowed[it.Name] = true
			}
		}
	}

	var excluded []string
	for name := range seenInRaid {
		if !anyAllowed[name] {
			excluded = append(excluded, name)
		}
	}
	sort.Strings(excluded)
	return excluded
}

// GetCatalogPacks returns every expansion/adventure pack present in the active catalog.
func (a *App) GetCatalogPacks() []CatalogPackInfo {
	if a.catalog.Load() == nil {
		a.awaitCaches("GetCatalogPacks")
	}
	snap := a.catalog.Load()
	if snap == nil || len(snap.Packs) == 0 {
		return []CatalogPackInfo{}
	}
	out := make([]CatalogPackInfo, len(snap.Packs))
	copy(out, snap.Packs)
	return out
}

// GetCatalogRaids returns raid quests and their items grouped from the active catalog.
func (a *App) GetCatalogRaids() []CatalogRaidGroup {
	if a.catalog.Load() == nil {
		a.awaitCaches("GetCatalogRaids")
	}
	snap := a.catalog.Load()
	if snap == nil || len(snap.Raids) == 0 {
		return []CatalogRaidGroup{}
	}
	out := make([]CatalogRaidGroup, len(snap.Raids))
	copy(out, snap.Raids)
	return out
}
