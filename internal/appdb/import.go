package appdb

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/google/uuid"
)

// buildNamespace seeds the deterministic build UUIDs minted below. Fixed
// forever: changing it would give every already-imported file a new identity
// and re-import all of them as duplicates.
var buildNamespace = uuid.NewSHA1(uuid.NameSpaceURL, []byte("ddogearset:build"))

// Status values for ImportOutcome.
const (
	StatusImported        = "imported"
	StatusAlreadyImported = "already-imported"
	StatusFailed          = "failed"
)

// Orphan is a name the file referenced that no catalog row answers to.
//
// Reported, never fatal. A gearset saved two game updates ago can legitimately
// name an item that has since been removed, and refusing the whole import over
// one missing trinket would strand the other thirteen slots. This is what
// gearset_slot's denormalized item_name is for (schema §5.3).
type Orphan struct {
	Kind   string `json:"kind"` // item | augment | filigree
	Slot   string `json:"slot,omitempty"`
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
}

// ImportOutcome is the per-file result. Deliberately a value, not an error:
// importing ten files where one fails should report nine successes and one
// diagnosis, not abort at the first problem.
type ImportOutcome struct {
	SourceFile string   `json:"sourceFile"`
	BuildUUID  string   `json:"buildUuid"`
	BuildName  string   `json:"buildName"`
	Status     string   `json:"status"`
	Orphans    []Orphan `json:"orphans,omitempty"`
	Error      string   `json:"error,omitempty"`
}

// savedGearset is the on-disk .ddogearset shape, read loosely on purpose:
// files exist from several app versions and this reads the parts that have
// been stable, not the whole struct.
type savedGearset struct {
	Version     string                 `json:"version"`
	AppVersion  string                 `json:"app_version"`
	GearsetName string                 `json:"gearset_name"`
	SavedAt     string                 `json:"saved_at"`
	Config      map[string]interface{} `json:"config"`
	Result      map[string]interface{} `json:"result"`
}

// Catalog is the lookup surface an import needs. An interface so tests can
// drive imports against a handful of rows instead of a 58 MB file.
type Catalog interface {
	ItemUUID(name string) (string, bool)
	AugmentUUID(name, colour string) (string, bool)
	FiligreeUUID(name string) (string, bool)
}

// CatalogNames resolves stored UUIDs back to the active catalog's current
// canonical names so upstream renames heal transparently on load.
type CatalogNames interface {
	ItemName(uuid string) (string, bool)
	AugmentName(uuid string) (string, bool)
	FiligreeName(uuid string) (string, bool)
}

// InlineAugmentLookup resolves item-embedded <ItemAugment><Augment> choices
// stored in item XML rather than the generic `augment` table.
type InlineAugmentLookup interface {
	HasInlineAugment(itemName, slotType, choiceName string) bool
}

// SQLCatalog resolves names against a real catalog.db.
//
// Everything is loaded up front rather than queried per name: an import
// resolves on the order of 60 names per file, and one pass over three small
// tables beats 60 round trips through the driver.
type SQLCatalog struct {
	items           map[string]string
	augments        map[string]string // name \x1f colour
	filigrees       map[string]string
	itemsByUUID     map[string]string
	augmentsByUUID  map[string]string
	filigreesByUUID map[string]string
	inlineAugments  map[string]bool
}

// NewSQLCatalog reads the name→uuid and uuid→name maps out of an open catalog.db.
func NewSQLCatalog(catalog *sql.DB) (*SQLCatalog, error) {
	c := &SQLCatalog{
		items:           map[string]string{},
		augments:        map[string]string{},
		filigrees:       map[string]string{},
		itemsByUUID:     map[string]string{},
		augmentsByUUID:  map[string]string{},
		filigreesByUUID: map[string]string{},
		inlineAugments:  map[string]bool{},
	}
	load := func(query string, into func(cols []string)) error {
		rows, err := catalog.Query(query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a, b, c string
			var dest []interface{}
			cols, _ := rows.Columns()
			switch len(cols) {
			case 2:
				dest = []interface{}{&a, &b}
			default:
				dest = []interface{}{&a, &b, &c}
			}
			if err := rows.Scan(dest...); err != nil {
				return err
			}
			into([]string{a, b, c})
		}
		return rows.Err()
	}

	if err := load("SELECT name, uuid FROM item", func(c2 []string) {
		c.items[normalizeName(c2[0])] = c2[1]
		c.itemsByUUID[c2[1]] = c2[0]
	}); err != nil {
		return nil, fmt.Errorf("loading item names: %w", err)
	}
	// name+colour, because name alone is not a key: the real corpus has two
	// different "Deathblock" augments in different colour slots (see
	// etl/transform.py's augment section).
	if err := load("SELECT name, colour, uuid FROM augment", func(c2 []string) {
		c.augments[augmentKey(c2[0], c2[1])] = c2[2]
		c.augmentsByUUID[c2[2]] = c2[0]
	}); err != nil {
		return nil, fmt.Errorf("loading augment names: %w", err)
	}
	if err := load("SELECT name, uuid FROM filigree", func(c2 []string) {
		c.filigrees[normalizeName(c2[0])] = c2[1]
		c.filigreesByUUID[c2[1]] = c2[0]
	}); err != nil {
		return nil, fmt.Errorf("loading filigree names: %w", err)
	}
	var hasRawXML int
	if err := catalog.QueryRow(
		"SELECT COUNT(*) FROM pragma_table_info('item') WHERE name = 'raw_xml'",
	).Scan(&hasRawXML); err == nil && hasRawXML > 0 {
		type xmlInlineOpt struct {
			Name string `xml:"Name"`
		}
		type xmlInlineSlot struct {
			Type    string         `xml:"Type"`
			Augments []xmlInlineOpt `xml:"Augment"`
		}
		type xmlInlineRoot struct {
			ItemAugments []xmlInlineSlot `xml:"ItemAugment"`
		}
		rows, err := catalog.Query("SELECT name, raw_xml FROM item WHERE instr(raw_xml, '<Augment>') > 0")
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var itemName, rawXML string
				if err := rows.Scan(&itemName, &rawXML); err != nil {
					continue
				}
				var parsed xmlInlineRoot
				if err := xml.Unmarshal([]byte("<Root>"+rawXML+"</Root>"), &parsed); err != nil {
					continue
				}
				inNorm := normalizeName(itemName)
				for _, ia := range parsed.ItemAugments {
					stNorm := normalizeName(ia.Type)
					for _, opt := range ia.Augments {
						cn := normalizeName(opt.Name)
						if cn == "" {
							continue
						}
						c.inlineAugments[inNorm+"\x1f"+cn] = true
						if stNorm != "" {
							c.inlineAugments[inNorm+"\x1f"+stNorm+"\x1f"+cn] = true
						}
					}
				}
			}
		}
	}
	return c, nil
}

// normalizeName trims and case-folds. Saved files carry names typed or copied
// by hand across several app versions; a trailing space should not orphan an
// item that is plainly present.
func normalizeName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func augmentKey(name, colour string) string {
	return normalizeName(name) + "\x1f" + normalizeName(colour)
}

func (c *SQLCatalog) ItemUUID(name string) (string, bool) {
	v, ok := c.items[normalizeName(name)]
	return v, ok
}

func (c *SQLCatalog) AugmentUUID(name, colour string) (string, bool) {
	if v, ok := c.augments[augmentKey(name, colour)]; ok {
		return v, true
	}
	// Colour is not always recorded faithfully in older saves. Fall back to a
	// unique name match, and only a unique one — resolving an ambiguous name to
	// whichever row happened to load first is exactly the silent mis-identity
	// the UUID registry exists to prevent.
	var found string
	matches := 0
	prefix := normalizeName(name) + "\x1f"
	for k, v := range c.augments {
		if strings.HasPrefix(k, prefix) {
			matches++
			found = v
		}
	}
	if matches == 1 {
		return found, true
	}
	return "", false
}

func (c *SQLCatalog) FiligreeUUID(name string) (string, bool) {
	v, ok := c.filigrees[normalizeName(name)]
	return v, ok
}

func (c *SQLCatalog) ItemName(uuid string) (string, bool) {
	v, ok := c.itemsByUUID[uuid]
	return v, ok
}

func (c *SQLCatalog) AugmentName(uuid string) (string, bool) {
	v, ok := c.augmentsByUUID[uuid]
	return v, ok
}

func (c *SQLCatalog) FiligreeName(uuid string) (string, bool) {
	v, ok := c.filigreesByUUID[uuid]
	return v, ok
}

func (c *SQLCatalog) HasInlineAugment(itemName, slotType, choiceName string) bool {
	inNorm := normalizeName(itemName)
	cn := normalizeName(choiceName)
	if inNorm == "" || cn == "" {
		return false
	}
	if stNorm := normalizeName(slotType); stNorm != "" {
		if c.inlineAugments[inNorm+"\x1f"+stNorm+"\x1f"+cn] {
			return true
		}
	}
	return c.inlineAugments[inNorm+"\x1f"+cn]
}

// BuildUUIDForFile is the deterministic identity of an imported file: a v5 UUID
// over the file's exact bytes.
//
// Content-addressed, so re-importing the same file resolves to the same build
// and the second import is a no-op rather than a duplicate. An EDITED file
// hashes differently and imports as a new build, which is the honest answer —
// it is different content, and the app cannot know whether the edit was a fix
// or a fork.
func BuildUUIDForFile(content []byte) string {
	sum := sha256.Sum256(content)
	return uuid.NewSHA1(buildNamespace, []byte(hex.EncodeToString(sum[:]))).String()
}

// ImportFile imports one .ddogearset into app.db.
//
// Additive and idempotent: a build that is already present is left completely
// alone and reported as StatusAlreadyImported. It is never updated in place,
// because the row may have been edited in the app since it was imported and the
// file cannot know that. Re-import is not a sync.
func ImportFile(app *sql.DB, catalog Catalog, path, appVersion string) ImportOutcome {
	content, err := os.ReadFile(path)
	if err != nil {
		return ImportOutcome{SourceFile: path, Status: StatusFailed,
			Error: fmt.Sprintf("reading %s: %v", path, err)}
	}
	return ImportContent(app, catalog, content, path, appVersion)
}

// ImportContent is ImportFile for callers that already hold the bytes.
//
// The frontend is one: its file picker is a browser <input type="file">, which
// yields content and never a filesystem path. `sourceLabel` is recorded as the
// provenance and is a filename in that case rather than a path — it is for
// telling a human where a build came from, not for reading anything back.
func ImportContent(app *sql.DB, catalog Catalog, content []byte,
	sourceLabel, appVersion string) ImportOutcome {
	out := ImportOutcome{SourceFile: sourceLabel, Status: StatusFailed}

	var saved savedGearset
	if err := json.Unmarshal(content, &saved); err != nil {
		out.Error = fmt.Sprintf("%s is not a readable .ddogearset: %v", sourceLabel, err)
		return out
	}
	path := sourceLabel

	out.BuildUUID = BuildUUIDForFile(content)
	out.BuildName = buildName(saved, path)

	var exists int
	if err := app.QueryRow("SELECT count(*) FROM build WHERE uuid = ?", out.BuildUUID).Scan(&exists); err != nil {
		out.Error = fmt.Sprintf("checking for an existing build: %v", err)
		return out
	}
	if exists > 0 {
		out.Status = StatusAlreadyImported
		return out
	}

	tx, err := app.Begin()
	if err != nil {
		out.Error = fmt.Sprintf("starting transaction: %v", err)
		return out
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	orphans, err := writeBuild(tx, catalog, saved, out.BuildUUID, out.BuildName, path, appVersion, "")
	if err != nil {
		out.Error = err.Error()
		return out
	}
	if err := tx.Commit(); err != nil {
		out.Error = fmt.Sprintf("committing import: %v", err)
		return out
	}

	out.Orphans = orphans
	out.Status = StatusImported
	return out
}

func buildName(saved savedGearset, path string) string {
	if n := strings.TrimSpace(saved.GearsetName); n != "" {
		return n
	}
	if cfg := saved.Config; cfg != nil {
		if n, _ := cfg["gearset_name"].(string); strings.TrimSpace(n) != "" {
			return strings.TrimSpace(n)
		}
	}
	base := path
	if i := strings.LastIndexAny(base, "/\\"); i >= 0 {
		base = base[i+1:]
	}
	return strings.TrimSuffix(base, ".ddogearset")
}

// writeBuild inserts a build and everything hanging off it.
//
// The single writer for BOTH entry points — ImportFile and SaveBuild. They
// differ only in where the content came from and what identity it gets; the
// mapping from a config map to rows is one implementation on purpose, because
// two would drift and the drift would show up as an export that no longer
// round-trips.
//
// `importedFrom` is the source path for an import and nil for a save.
func writeBuild(tx *sql.Tx, catalog Catalog, saved savedGearset,
	buildUUID, name string, importedFrom interface{}, appVersion, createdAt string) ([]Orphan, error) {

	cfg := saved.Config
	if cfg == nil {
		cfg = map[string]interface{}{}
	}
	savedAt := createdAt
	if savedAt == "" {
		savedAt = saved.SavedAt
	}
	if savedAt == "" {
		savedAt = nowRFC3339()
	}
	fileAppVersion := saved.AppVersion
	if fileAppVersion == "" {
		fileAppVersion = appVersion
	}
	if fileAppVersion == "" {
		fileAppVersion = "unknown"
	}

	gearPref := stringOr(cfg, "gear_preference", "balanced")
	if strings.TrimSpace(gearPref) == "" {
		gearPref = "balanced"
	}
	ownedMode := strings.ToLower(strings.TrimSpace(stringOr(cfg, "owned_preference_mode", "all")))
	if ownedMode != "all" && ownedMode != "prefer" && ownedMode != "only" {
		ownedMode = "all"
	}
	armorJSON := "[]"
	if armors := stringList(cfg, "armor_restrictions"); len(armors) > 0 {
		if b, err := json.Marshal(armors); err == nil {
			armorJSON = string(b)
		}
	}
	equivJSON := "[]"
	if rawEquiv, ok := cfg["bonus_equivalence_rules"]; ok && rawEquiv != nil {
		if b, err := json.Marshal(rawEquiv); err == nil {
			equivJSON = string(b)
		}
	}
	slacksJSON := "{}"
	if rawSlacks, ok := cfg["tier_slacks"]; ok && rawSlacks != nil {
		if b, err := json.Marshal(rawSlacks); err == nil {
			slacksJSON = string(b)
		}
	}
	resAugJSON := "{}"
	if rawResAug, ok := cfg["reserved_augment_slots"]; ok && rawResAug != nil {
		if b, err := json.Marshal(rawResAug); err == nil {
			resAugJSON = string(b)
		}
	}
	enableRepack := boolOr(cfg, "enable_cross_slot_aug_repack", true)

	raidAugPol := stringOr(cfg, "raid_augment_policy", "auto")
	if raidAugPol == "" {
		raidAugPol = "auto"
	}
	rareAugPol := stringOr(cfg, "rare_augment_policy", "auto")
	if rareAugPol == "" {
		rareAugPol = "auto"
	}
	_, err := tx.Exec(`
		INSERT INTO build (uuid, name, created_at, updated_at, app_version,
			imported_from, max_level, build_type, weapon_style, offhand_style,
			weapon_damage_type, swashbuckling, runearm_use, armor_restriction,
			reserved_minor_artifact_slot, minor_artifact_filigree_slots,
			is_dino_artifact, exclude_gem_of_many_facets, raid_item_limit,
			caster_restrict_weapon_families, max_search_time,
			maximize_colorless_first, gear_preference,
			armor_restrictions_json, max_asf, min_max_dex, require_centered,
			owned_preference_mode, unowned_item_penalty, raid_item_penalty,
			enable_set_augments, enable_inline_augments, prevent_augment_ml_bump,
			bonus_equivalence_json, tier_slacks_json, reserved_augment_slots_json,
			enable_cross_slot_aug_repack,
			exclude_rare_items, rare_item_limit, raid_augment_policy, rare_augment_policy)
		VALUES (?,?,?,?,?, ?,?,?,?,?, ?,?,?,?, ?,?, ?,?,?, ?,?, ?,?, ?,?,?,?, ?,?,?, ?,?,?, ?,?,?,?, ?,?,?,?)
		ON CONFLICT(uuid) DO UPDATE SET
			name = excluded.name,
			updated_at = excluded.updated_at,
			app_version = excluded.app_version,
			max_level = excluded.max_level,
			build_type = excluded.build_type,
			weapon_style = excluded.weapon_style,
			offhand_style = excluded.offhand_style,
			weapon_damage_type = excluded.weapon_damage_type,
			swashbuckling = excluded.swashbuckling,
			runearm_use = excluded.runearm_use,
			armor_restriction = excluded.armor_restriction,
			reserved_minor_artifact_slot = excluded.reserved_minor_artifact_slot,
			minor_artifact_filigree_slots = excluded.minor_artifact_filigree_slots,
			is_dino_artifact = excluded.is_dino_artifact,
			exclude_gem_of_many_facets = excluded.exclude_gem_of_many_facets,
			raid_item_limit = excluded.raid_item_limit,
			caster_restrict_weapon_families = excluded.caster_restrict_weapon_families,
			max_search_time = excluded.max_search_time,
			maximize_colorless_first = excluded.maximize_colorless_first,
			gear_preference = excluded.gear_preference,
			armor_restrictions_json = excluded.armor_restrictions_json,
			max_asf = excluded.max_asf,
			min_max_dex = excluded.min_max_dex,
			require_centered = excluded.require_centered,
			owned_preference_mode = excluded.owned_preference_mode,
			unowned_item_penalty = excluded.unowned_item_penalty,
			raid_item_penalty = excluded.raid_item_penalty,
			enable_set_augments = excluded.enable_set_augments,
			enable_inline_augments = excluded.enable_inline_augments,
			prevent_augment_ml_bump = excluded.prevent_augment_ml_bump,
			bonus_equivalence_json = excluded.bonus_equivalence_json,
			tier_slacks_json = excluded.tier_slacks_json,
			reserved_augment_slots_json = excluded.reserved_augment_slots_json,
			enable_cross_slot_aug_repack = excluded.enable_cross_slot_aug_repack,
			exclude_rare_items = excluded.exclude_rare_items,
			rare_item_limit = excluded.rare_item_limit,
			raid_augment_policy = excluded.raid_augment_policy,
			rare_augment_policy = excluded.rare_augment_policy`,
		buildUUID, name, savedAt, savedAt, fileAppVersion,
		importedFrom,
		intOr(cfg, "max_level", 34), stringOr(cfg, "build_type", ""),
		nullString(stringOr(cfg, "weapon_style", "")),
		nullString(stringOr(cfg, "offhand_style", "")),
		nullString(stringOr(cfg, "weapon_damage_type", "")),
		boolOr(cfg, "swashbuckling", false), boolOr(cfg, "runearm_use", false),
		nullString(stringOr(cfg, "armor_restriction", "")),
		nullString(stringOr(cfg, "reserved_minor_artifact_slot", "")),
		intOr(cfg, "minor_artifact_filigree_slots", 4),
		boolOr(cfg, "is_dino_artifact", false),
		boolOr(cfg, "exclude_gem_of_many_facets", false),
		intOr(cfg, "raid_item_limit", -1),
		// Absent means TRUE, matching solver.py's own default for an old saved
		// file — the Go zero value would silently opt every legacy build out.
		boolOr(cfg, "caster_restrict_weapon_families", true),
		intOr(cfg, "max_search_time", 0),
		boolOr(cfg, "maximize_colorless_first", false),
		gearPref,
		armorJSON,
		nullIntPtr(cfg, "max_asf"),
		nullIntPtr(cfg, "min_max_dex"),
		boolOr(cfg, "require_centered", false),
		ownedMode,
		floatOr(cfg, "unowned_item_penalty", 0),
		floatOr(cfg, "raid_item_penalty", 0),
		boolOr(cfg, "enable_set_augments", false),
		boolOr(cfg, "enable_inline_augments", false),
		boolOr(cfg, "prevent_augment_ml_bump", false),
		equivJSON,
		slacksJSON,
		resAugJSON,
		enableRepack,
		boolOr(cfg, "exclude_rare_items", false),
		nullIntPtr(cfg, "rare_item_limit"),
		raidAugPol,
		rareAugPol,
	)
	if err != nil {
		return nil, fmt.Errorf("inserting build: %w", err)
	}

	if err := insertPriorities(tx, buildUUID, cfg); err != nil {
		return nil, err
	}
	if err := insertBaselineBonuses(tx, buildUUID, cfg); err != nil {
		return nil, err
	}
	if err := insertStringList(tx, buildUUID, cfg, "excluded_packs",
		"INSERT OR IGNORE INTO build_excluded_pack (build_uuid, pack) VALUES (?,?)"); err != nil {
		return nil, err
	}
	for _, rawName := range stringList(cfg, "excluded_items") {
		name := strings.TrimSpace(rawName)
		if name == "" {
			continue
		}
		if _, err := tx.Exec(
			"INSERT OR IGNORE INTO build_excluded_item (build_uuid, item_name) VALUES (?,?)",
			buildUUID, name); err != nil {
			return nil, fmt.Errorf("inserting excluded_items %q: %w", name, err)
		}
	}
	for key, kind := range map[string]string{
		"caster_spellpowers": "spellpower", "caster_schools": "school"} {
		for _, v := range stringList(cfg, key) {
			if _, err := tx.Exec(
				"INSERT OR IGNORE INTO build_caster_option (build_uuid, kind, value) VALUES (?,?,?)",
				buildUUID, kind, v); err != nil {
				return nil, fmt.Errorf("inserting caster option: %w", err)
			}
		}
	}
	if err := insertChecklistOwned(tx, buildUUID, cfg); err != nil {
		return nil, err
	}
	if err := insertRaidSelections(tx, buildUUID, cfg); err != nil {
		return nil, err
	}

	return insertGearset(tx, catalog, buildUUID, OriginEquipped, saved)
}

func insertRaidSelections(tx *sql.Tx, buildUUID string, cfg map[string]interface{}) error {
	raw, ok := cfg["raid_selections"]
	if !ok || raw == nil {
		return nil
	}
	selMap, ok := raw.(map[string]interface{})
	if !ok {
		return nil
	}
	for _, raidName := range sortedKeys(selMap) {
		if strings.TrimSpace(raidName) == "" {
			continue
		}
		entry, ok := selMap[raidName].(map[string]interface{})
		if !ok {
			continue
		}
		mode := strings.ToLower(strings.TrimSpace(stringOr(entry, "mode", "all")))
		if mode != "none" && mode != "choose" {
			continue
		}
		var itemNames []string
		if mode == "choose" {
			if rawItems, ok := entry["items"].([]interface{}); ok {
				for _, ri := range rawItems {
					if s, ok := ri.(string); ok && strings.TrimSpace(s) != "" {
						itemNames = append(itemNames, s)
					}
				}
			} else if rawStrs, ok := entry["items"].([]string); ok {
				for _, s := range rawStrs {
					if strings.TrimSpace(s) != "" {
						itemNames = append(itemNames, s)
					}
				}
			}
			sort.Strings(itemNames)
		}
		if itemNames == nil {
			itemNames = []string{}
		}
		itemsBytes, err := json.Marshal(itemNames)
		if err != nil {
			return fmt.Errorf("marshaling raid_selections items for %q: %w", raidName, err)
		}
		if _, err := tx.Exec(
			"INSERT INTO build_raid_selection (build_uuid, raid_name, mode, items_json) VALUES (?,?,?,?)",
			buildUUID, raidName, mode, string(itemsBytes),
		); err != nil {
			return fmt.Errorf("inserting raid_selection %q: %w", raidName, err)
		}
	}
	return nil
}

func insertChecklistOwned(tx *sql.Tx, buildUUID string, cfg map[string]interface{}) error {
	raw, ok := cfg["checklist_owned"]
	if !ok || raw == nil {
		return nil
	}
	entries := map[string]bool{}
	switch m := raw.(type) {
	case map[string]bool:
		for k, v := range m {
			entries[k] = v
		}
	case map[string]interface{}:
		for k, v := range m {
			if b, ok := v.(bool); ok {
				entries[k] = b
			}
		}
	}
	for _, itemName := range sortedKeys(entries) {
		if strings.TrimSpace(itemName) == "" {
			continue
		}
		owned := 0
		if entries[itemName] {
			owned = 1
		}
		if _, err := tx.Exec(
			"INSERT INTO build_checklist_owned (build_uuid, item_name, owned) VALUES (?,?,?)",
			buildUUID, itemName, owned); err != nil {
			return fmt.Errorf("inserting checklist_owned %q: %w", itemName, err)
		}
	}
	return nil
}

func insertPriorities(tx *sql.Tx, buildUUID string, cfg map[string]interface{}) error {
	raw, _ := cfg["stat_priorities"].([]interface{})
	position := 0
	for _, entry := range raw {
		e, ok := entry.(map[string]interface{})
		if !ok {
			continue
		}
		text, _ := e["stat"].(string)
		if strings.TrimSpace(text) == "" {
			continue
		}
		tier := intOr(e, "tier", 0)
		if tier < 1 || tier > 5 {
			// Legacy "Shape B" files carry `value` instead of `tier`. The
			// migration from value to tier lives in solver.py's
			// parse_stat_priorities and is NOT duplicated here — a second
			// implementation of a rule is how the two drift. Park it in the
			// lowest tier so the priority survives the import; Phase 2 routes
			// these through the real migration when it wires the app up.
			tier = 5
		}
		var cap interface{}
		if c, present := e["cap"]; present && c != nil {
			cap = c
		}
		var minFloor interface{}
		if mf, present := e["min_floor"]; present && mf != nil {
			minFloor = mf
		}
		var weight interface{}
		if w, present := e["weight"]; present && w != nil {
			weight = w
		}
		var weightUnit interface{}
		if wu, ok := e["weight_unit"].(string); ok && wu != "" {
			weightUnit = wu
		}
		var tolerance interface{}
		if tol, present := e["tolerance"]; present && tol != nil {
			tolerance = tol
		}
		var parity interface{}
		if par, ok := e["parity"].(string); ok && par != "" {
			parity = par
		}
		var baseScore interface{}
		if bs, present := e["base_score"]; present && bs != nil {
			baseScore = bs
		}
		var subSelJSON interface{}
		if sub, present := e["sub_selections"]; present && sub != nil {
			if b, err := json.Marshal(sub); err == nil && string(b) != "null" && string(b) != "[]" {
				subSelJSON = string(b)
			}
		}
		if _, err := tx.Exec(
			`INSERT INTO build_priority (build_uuid, position, raw_text, tier, cap, min_floor,
			 weight, weight_unit, tolerance, parity, base_score, sub_selections_json)
			 VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			buildUUID, position, text, tier, cap, minFloor,
			weight, weightUnit, tolerance, parity, baseScore, subSelJSON); err != nil {
			return fmt.Errorf("inserting priority %q: %w", text, err)
		}
		position++
	}
	return nil
}

func insertBaselineBonuses(tx *sql.Tx, buildUUID string, cfg map[string]interface{}) error {
	raw, ok := cfg["baseline_bonuses"].([]interface{})
	if !ok || len(raw) == 0 {
		return nil
	}
	position := 0
	for _, entry := range raw {
		e, ok := entry.(map[string]interface{})
		if !ok {
			continue
		}
		stat := strings.TrimSpace(stringOr(e, "stat", ""))
		bonusType := strings.TrimSpace(stringOr(e, "bonus_type", ""))
		val := floatOr(e, "value", 0)
		source := strings.TrimSpace(stringOr(e, "source", ""))
		if stat == "" || bonusType == "" || val <= 0 {
			continue
		}
		if _, err := tx.Exec(
			"INSERT INTO build_baseline_bonus (build_uuid, position, stat, bonus_type, value, source) VALUES (?,?,?,?,?,?)",
			buildUUID, position, stat, bonusType, val, source); err != nil {
			return fmt.Errorf("inserting baseline_bonus %q: %w", stat, err)
		}
		position++
	}
	return nil
}

func insertStringList(tx *sql.Tx, buildUUID string, cfg map[string]interface{},
	key, query string) error {
	for _, v := range stringList(cfg, key) {
		if _, err := tx.Exec(query, buildUUID, v); err != nil {
			return fmt.Errorf("inserting %s %q: %w", key, v, err)
		}
	}
	return nil
}

// insertGearset writes a gearset under the given origin.
//
// An IMPORT always passes 'equipped': a .ddogearset records one gearset, and
// after a save that gearset is what the user has. Nothing imports as a
// suggestion — a suggestion is the live output of a solve, and resurrecting a
// years-old one as if it were pending would invent state the file never
// claimed. SaveSuggestion passes 'suggested' through the same writer, so the
// two nodes can never diverge in how they are stored.
//
// Where the gearset lives in the file varies by how it was saved: pinned into
// `config.pre_equipped`, or only in `result.gearSet` when a solve was saved
// without writing the picks back. Real files exist in both shapes — the same
// survey scripts/capture_oracle.py's reconstruct_gearset was written from, and
// the same precedence.
func insertGearset(tx *sql.Tx, catalog Catalog, buildUUID, origin string, saved savedGearset) ([]Orphan, error) {
	var orphans []Orphan
	cfg := saved.Config
	if cfg == nil {
		cfg = map[string]interface{}{}
	}
	result := saved.Result
	if result == nil {
		result = map[string]interface{}{}
	}

	items := stringMap(cfg, "pre_equipped")
	if len(items) == 0 {
		items = stringMap(result, "gearSet")
	}
	for _, slot := range sortedKeys(items) {
		itemName := items[slot]
		if strings.TrimSpace(itemName) == "" {
			continue
		}
		itemUUID, ok := catalog.ItemUUID(itemName)
		if !ok {
			orphans = append(orphans, Orphan{Kind: "item", Slot: slot, Name: itemName,
				Detail: "no item of this name in the catalog"})
			// Recorded, then SKIPPED: gearset_slot.item_uuid is NOT NULL, and
			// inventing a placeholder UUID would put a value in the join key
			// that resolves to nothing. orphan_reference is where it lives.
			if err := recordOrphan(tx, buildUUID, "item", slot, itemName,
				"no item of this name in the catalog"); err != nil {
				return nil, err
			}
			continue
		}
		if _, err := tx.Exec(`INSERT INTO gearset_slot
			(build_uuid, origin, slot, item_uuid, item_name) VALUES (?,?,?,?,?)`,
			buildUUID, origin, slot, itemUUID, itemName); err != nil {
			return nil, fmt.Errorf("inserting slot %s: %w", slot, err)
		}
	}

	augOrphans, err := insertAugments(tx, catalog, buildUUID, origin, cfg, result)
	if err != nil {
		return nil, err
	}
	orphans = append(orphans, augOrphans...)

	filOrphans, err := insertFiligrees(tx, catalog, buildUUID, origin, cfg, result)
	if err != nil {
		return nil, err
	}
	orphans = append(orphans, filOrphans...)

	return orphans, nil
}

func collectSlotAugments(perSlot map[string]map[string][]string, slot string, raw interface{}) {
	switch v := raw.(type) {
	case map[string]interface{}:
		for colour, val := range v {
			switch a := val.(type) {
			case string:
				if a != "" {
					appendNested(perSlot, slot, colour, a)
				}
			case []interface{}:
				for _, elem := range a {
					if s, _ := elem.(string); s != "" {
						appendNested(perSlot, slot, colour, s)
					}
				}
			case []string:
				for _, s := range a {
					if s != "" {
						appendNested(perSlot, slot, colour, s)
					}
				}
			}
		}
	case map[string]string:
		for colour, s := range v {
			if s != "" {
				appendNested(perSlot, slot, colour, s)
			}
		}
	case []interface{}:
		for _, name := range v {
			if s, _ := name.(string); s != "" {
				appendNested(perSlot, slot, "", s)
			}
		}
	case []string:
		for _, s := range v {
			if s != "" {
				appendNested(perSlot, slot, "", s)
			}
		}
	}
}

func insertAugments(tx *sql.Tx, catalog Catalog, buildUUID, origin string,
	cfg, result map[string]interface{}) ([]Orphan, error) {
	var orphans []Orphan

	// slot -> colour -> []name. Older files stored a plain list of names per
	// slot instead; modern configs may store either a single name string or a
	// list of names when multiple slots share a colour.
	perSlot := map[string]map[string][]string{}
	switch rawAugs := cfg["pre_filled_augments"].(type) {
	case map[string]interface{}:
		for slot, raw := range rawAugs {
			collectSlotAugments(perSlot, slot, raw)
		}
	case map[string]map[string]interface{}:
		for slot, raw := range rawAugs {
			collectSlotAugments(perSlot, slot, raw)
		}
	case map[string]map[string]string:
		for slot, raw := range rawAugs {
			collectSlotAugments(perSlot, slot, raw)
		}
	}
	inlineKeys := map[string]bool{}
	useResultSlots := len(perSlot) == 0
	for slot, raw := range mapOf(result, "slots") {
		sd, _ := raw.(map[string]interface{})
		list, _ := sd["augments"].([]interface{})
		for _, a := range list {
			am, _ := a.(map[string]interface{})
			name, _ := am["name"].(string)
			colour, _ := am["color"].(string)
			if boolOr(am, "isInline", false) || boolOr(am, "is_inline", false) {
				inlineKeys[slot+"\x1f"+augmentKey(name, colour)] = true
				inlineKeys[slot+"\x1f"+augmentKey(name, "")] = true
			}
			if useResultSlots && name != "" {
				appendNested(perSlot, slot, colour, name)
			}
		}
	}

	equippedBySlot := stringMap(cfg, "pre_equipped")
	if len(equippedBySlot) == 0 {
		equippedBySlot = stringMap(result, "gearSet")
	}

	for _, slot := range sortedKeys(perSlot) {
		for _, colour := range sortedKeys(perSlot[slot]) {
			position := 0
			for _, name := range perSlot[slot][colour] {
				augUUID, ok := catalog.AugmentUUID(name, colour)
				isInline := 0
				if !ok {
					matchedInline := inlineKeys[slot+"\x1f"+augmentKey(name, colour)] ||
						inlineKeys[slot+"\x1f"+augmentKey(name, "")]
					if !matchedInline {
						if lookup, okLookup := catalog.(InlineAugmentLookup); okLookup {
							if eqItem := equippedBySlot[slot]; eqItem != "" && lookup.HasInlineAugment(eqItem, colour, name) {
								matchedInline = true
							}
						}
					}
					if matchedInline {
						augUUID = "inline:" + normalizeName(colour) + ":" + normalizeName(name)
						isInline = 1
					} else {
						detail := "no augment of this name in the catalog"
						if colour != "" {
							detail = fmt.Sprintf("no augment %q in a %q slot", name, colour)
						}
						orphans = append(orphans, Orphan{Kind: "augment", Slot: slot, Name: name, Detail: detail})
						if err := recordOrphan(tx, buildUUID, "augment", slot, name, detail); err != nil {
							return nil, err
						}
						continue
					}
				}
				if _, err := tx.Exec(`INSERT INTO gearset_augment
					(build_uuid, origin, slot, colour, position, augment_uuid, augment_name, is_inline)
					VALUES (?,?,?,?,?,?,?,?)`,
					buildUUID, origin, slot, colour, position, augUUID, name, isInline); err != nil {
					return nil, fmt.Errorf("inserting augment %s/%s: %w", slot, name, err)
				}
				position++
			}
		}
	}
	return orphans, nil
}

func insertFiligrees(tx *sql.Tx, catalog Catalog, buildUUID, origin string,
	cfg, result map[string]interface{}) ([]Orphan, error) {
	var orphans []Orphan

	buckets := map[string][]string{}
	for _, bucket := range []string{"weapon", "artifact"} {
		buckets[bucket] = stringSlice(mapOf(cfg, "pre_filled_filigrees")[bucket])
	}
	if len(buckets["weapon"])+len(buckets["artifact"]) == 0 {
		for _, bucket := range []string{"weapon", "artifact"} {
			buckets[bucket] = stringSlice(mapOf(result, "filigrees")[bucket])
		}
	}

	for _, bucket := range []string{"artifact", "weapon"} {
		// `position` is the array index, and it is STORAGE, not semantics —
		// nothing may read meaning into a filigree's index. 0.5.1 Phase 0
		// measured this list reordering wholesale between the XML and catalog
		// eras without a single number changing
		// (python/tests/fixtures/known_deltas.yaml).
		position := 0
		for _, name := range buckets[bucket] {
			if strings.TrimSpace(name) == "" {
				// Empty entries are real in saved files — a known corruption
				// class (capture_oracle.py's `empty-filigree-entry`). Dropped
				// rather than stored: an empty string is not a filigree.
				continue
			}
			filUUID, ok := catalog.FiligreeUUID(name)
			if !ok {
				orphans = append(orphans, Orphan{Kind: "filigree", Name: name,
					Detail: "no filigree of this name in the catalog"})
				if err := recordOrphan(tx, buildUUID, "filigree", bucket, name,
					"no filigree of this name in the catalog"); err != nil {
					return nil, err
				}
				continue
			}
			if _, err := tx.Exec(`INSERT INTO gearset_filigree
				(build_uuid, origin, bucket, position, filigree_uuid, filigree_name)
				VALUES (?,?,?,?,?,?)`,
				buildUUID, origin, bucket, position, filUUID, name); err != nil {
				return nil, fmt.Errorf("inserting filigree %s[%d]: %w", bucket, position, err)
			}
			position++
		}
	}
	return orphans, nil
}

func recordOrphan(tx *sql.Tx, buildUUID, kind, slot, name, detail string) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO orphan_reference
		(build_uuid, kind, slot, name, detail) VALUES (?,?,?,?,?)`,
		buildUUID, kind, slot, name, detail)
	if err != nil {
		return fmt.Errorf("recording orphan %s %q: %w", kind, name, err)
	}
	return nil
}

// --- small JSON accessors --------------------------------------------------
// The saved files are read as generic maps (see savedGearset), so these carry
// the "absent, wrong type, or null" handling in one place instead of at every
// call site.

func stringOr(m map[string]interface{}, key, fallback string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return fallback
}

func intOr(m map[string]interface{}, key string, fallback int) int {
	switch v := m[key].(type) {
	case float64: // every JSON number arrives as float64
		return int(v)
	case int:
		return v
	}
	return fallback
}

func boolOr(m map[string]interface{}, key string, fallback bool) bool {
	if v, ok := m[key].(bool); ok {
		return v
	}
	return fallback
}

func floatOr(m map[string]interface{}, key string, fallback float64) float64 {
	switch v := m[key].(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	}
	return fallback
}

func nullIntPtr(m map[string]interface{}, key string) interface{} {
	raw, present := m[key]
	if !present || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return nil
}

func nullString(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

func stringList(m map[string]interface{}, key string) []string {
	return stringSlice(m[key])
}

func stringSlice(raw interface{}) []string {
	switch list := raw.(type) {
	case []string:
		out := make([]string, len(list))
		copy(out, list)
		return out
	case []interface{}:
		out := make([]string, 0, len(list))
		for _, v := range list {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func mapOf(m map[string]interface{}, key string) map[string]interface{} {
	v, _ := m[key].(map[string]interface{})
	if v == nil {
		return map[string]interface{}{}
	}
	return v
}

func stringMap(m map[string]interface{}, key string) map[string]string {
	if typed, ok := m[key].(map[string]string); ok {
		out := make(map[string]string, len(typed))
		for k, v := range typed {
			out[k] = v
		}
		return out
	}
	out := map[string]string{}
	for k, v := range mapOf(m, key) {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

func appendNested(m map[string]map[string][]string, outer, inner, value string) {
	if m[outer] == nil {
		m[outer] = map[string][]string{}
	}
	m[outer][inner] = append(m[outer][inner], value)
}

// Map iteration order is random in Go, and these drive INSERT order. Sorting
// keeps an import of the same file byte-identical across runs, which is what
// makes "importing twice changes nothing" checkable rather than merely likely.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
