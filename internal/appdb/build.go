package appdb

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// namedBuildNamespace mints identities for builds SAVED IN THE APP, as opposed
// to imported from a file (buildNamespace, over file bytes).
//
// A named build's identity is its name, so saving twice updates one row instead
// of accumulating a new one per keystroke of the Save button. Renaming
// therefore creates a NEW build and leaves the old one — "Save As", which is
// the non-destructive reading and the one that cannot lose work. Explicit build
// management is 0.5.2's problem.
var namedBuildNamespace = uuid.NewSHA1(uuid.NameSpaceURL, []byte("ddogearset:named-build"))

// BuildUUIDForName is the identity of an app-saved build with a given name.
// Case- and whitespace-insensitive, so "My Caster" and "my caster " are the
// same build rather than two that look identical in a list.
func BuildUUIDForName(name string) string {
	return uuid.NewSHA1(namedBuildNamespace, []byte(normalizeName(name))).String()
}

// BuildSummary is one row of a build list: enough to show and choose, without
// loading a whole configuration.
type BuildSummary struct {
	UUID         string `json:"uuid"`
	Name         string `json:"name"`
	BuildType    string `json:"buildType"`
	WeaponStyle  string `json:"weaponStyle"`
	MaxLevel     int    `json:"maxLevel"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
	ImportedFrom string `json:"importedFrom,omitempty"`
	SlotCount    int    `json:"slotCount"`
	OrphanCount  int    `json:"orphanCount"`
}

// SaveResult reports what a save did.
type SaveResult struct {
	UUID    string   `json:"uuid"`
	Name    string   `json:"name"`
	Created bool     `json:"created"`
	Orphans []Orphan `json:"orphans,omitempty"`
}

// SaveBuild writes a build and its equipped gearset, replacing any previous
// version of that build.
//
// `config` is an OptimizationPayload marshaled to a generic map. Passing it that
// way rather than as a typed struct keeps this package independent of the app's
// wire types, and — more usefully — means a save and an import travel through
// exactly the same writer (writeBuild), so an exported file re-imports to the
// same rows it came from.
//
// Replace-then-write inside ONE transaction: a save that failed halfway through
// after deleting the old rows would destroy a gearset to store nothing, which is
// the one thing app.db must never do.
func SaveBuild(db *sql.DB, catalog Catalog, config map[string]interface{}, appVersion string) (SaveResult, error) {
	name := strings.TrimSpace(stringOr(config, "gearset_name", ""))
	if name == "" {
		// An unnamed save gets a fresh identity every time, matching what the
		// app has always done with unnamed gearsets: write a new timestamped
		// file. Collapsing them all into one row would silently overwrite the
		// previous unnamed save, which nobody asked for.
		name = "Untitled"
		return saveBuildAs(db, catalog, config, uuid.NewString(), name, appVersion)
	}
	return saveBuildAs(db, catalog, config, BuildUUIDForName(name), name, appVersion)
}

// SaveBuildAs writes a build under a caller-supplied identity, for the case
// where the caller already knows which build it is holding.
func SaveBuildAs(db *sql.DB, catalog Catalog, config map[string]interface{},
	buildUUID, appVersion string) (SaveResult, error) {
	name := strings.TrimSpace(stringOr(config, "gearset_name", ""))
	if name == "" {
		name = "Untitled"
	}
	return saveBuildAs(db, catalog, config, buildUUID, name, appVersion)
}

func saveBuildAs(db *sql.DB, catalog Catalog, config map[string]interface{},
	buildUUID, name, appVersion string) (SaveResult, error) {
	out := SaveResult{UUID: buildUUID, Name: name}

	var createdAt string
	err := db.QueryRow("SELECT created_at FROM build WHERE uuid = ?", buildUUID).Scan(&createdAt)
	switch {
	case err == sql.ErrNoRows:
		out.Created = true
		createdAt = nowRFC3339()
	case err != nil:
		return out, fmt.Errorf("looking up build: %w", err)
	}

	tx, err := db.Begin()
	if err != nil {
		return out, fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	// Clear only the build's configuration & gearset child tables inside the
	// transaction, leaving `build` (and its `run` history) intact — deleting
	// the `build` row directly would cascade-wipe every `run` row.
	for _, table := range []string{
		"build_priority",
		"build_baseline_bonus",
		"build_excluded_pack",
		"build_excluded_item",
		"build_caster_option",
		"build_checklist_owned",
		"build_raid_selection",
		"gearset_slot",
		"gearset_augment",
		"gearset_filigree",
		"orphan_reference",
	} {
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE build_uuid = ?", buildUUID); err != nil {
			return out, fmt.Errorf("clearing %s for previous build: %w", table, err)
		}
	}

	saved := savedGearset{
		GearsetName: name,
		AppVersion:  appVersion,
		Config:      config,
	}
	orphans, err := writeBuild(tx, catalog, saved, buildUUID, name, nil, appVersion, createdAt)
	if err != nil {
		return out, err
	}
	// created_at is preserved across saves; updated_at moves. writeBuild sets
	// both from createdAt because an import has only one timestamp to work
	// with, so a save corrects updated_at afterwards, in the same transaction.
	if _, err := tx.Exec("UPDATE build SET updated_at = ? WHERE uuid = ?",
		nowRFC3339(), buildUUID); err != nil {
		return out, fmt.Errorf("stamping updated_at: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return out, fmt.Errorf("committing save: %w", err)
	}
	out.Orphans = orphans
	return out, nil
}

// ListBuilds returns every stored build, newest first.
//
// Ordered by created_at, not updated_at: the list is how someone finds a build
// they made, and a build's position should not move because they opened it.
// updated_at is still returned, for showing when it last changed.
func ListBuilds(db *sql.DB) ([]BuildSummary, error) {
	rows, err := db.Query(`
		SELECT b.uuid, b.name, b.build_type, COALESCE(b.weapon_style, ''),
		       b.max_level, b.created_at, b.updated_at, COALESCE(b.imported_from, ''),
		       (SELECT count(*) FROM gearset_slot s
		         WHERE s.build_uuid = b.uuid AND s.origin = 'equipped'),
		       (SELECT count(*) FROM orphan_reference o WHERE o.build_uuid = b.uuid)
		  FROM build b
		 ORDER BY b.created_at DESC, b.name ASC`)
	if err != nil {
		return nil, fmt.Errorf("listing builds: %w", err)
	}
	defer rows.Close()

	// Non-nil so an empty database marshals to [] rather than null — the
	// frontend iterates this directly.
	out := []BuildSummary{}
	for rows.Next() {
		var b BuildSummary
		if err := rows.Scan(&b.UUID, &b.Name, &b.BuildType, &b.WeaponStyle,
			&b.MaxLevel, &b.CreatedAt, &b.UpdatedAt, &b.ImportedFrom,
			&b.SlotCount, &b.OrphanCount); err != nil {
			return nil, fmt.Errorf("reading build row: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// LoadedBuild is a stored build read back into the shape the app configures
// solves with.
type LoadedBuild struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
	// Config is an OptimizationPayload-shaped map: the caller unmarshals it
	// into its own type. Deliberately NOT the typed struct — see SaveBuild.
	Config  map[string]interface{} `json:"config"`
	Orphans []Orphan               `json:"orphans,omitempty"`
	// Stats are deliberately absent. app.db stores what you configured and what
	// you have equipped; the NUMBERS come from recalculating it (Phase 4).
	// Storing them would mean carrying a second answer that silently goes stale
	// the moment the catalog updates — which is exactly what run.catalog_commit
	// exists to make visible when run history lands in Phase 6.
}

// LoadBuild reads one build back out using stored tombstone names.
func LoadBuild(db *sql.DB, buildUUID string) (LoadedBuild, error) {
	return LoadBuildWithCatalog(db, nil, buildUUID)
}

// LoadBuildWithCatalog reads one build back out, resolving stored entity UUIDs
// against `catalog` (when non-nil) so upstream renames heal automatically and
// removed items surface as orphans.
func LoadBuildWithCatalog(db *sql.DB, catalog CatalogNames, buildUUID string) (LoadedBuild, error) {
	out := LoadedBuild{UUID: buildUUID, Config: map[string]interface{}{}}

	var name, buildType string
	var weaponStyle, offhandStyle, weaponDamageType, armorRestriction, reservedSlot, gearPref, armorJSON, ownedMode sql.NullString
	var equivJSON, slacksJSON, resAugJSON, raidAugPolicy, rareAugPolicy sql.NullString
	var maxLevel, minorSlots, raidLimit, maxSearchTime int
	var maxASF, minMaxDex, rareItemLimit sql.NullInt64
	var unownedPen, raidPen float64
	var swashbuckling, runearm, isDino, excludeGomf, excludeRare, casterRestrict, maxColorless, reqCentered, enableSetAugs, enableInlineAugs, preventMLBump, enableCrossSlotRepack int
	err := db.QueryRow(`
		SELECT name, build_type, weapon_style, offhand_style, weapon_damage_type,
		       armor_restriction, reserved_minor_artifact_slot, max_level,
		       minor_artifact_filigree_slots, raid_item_limit,
		       COALESCE(max_search_time, 0), swashbuckling, runearm_use,
		       is_dino_artifact, exclude_gem_of_many_facets,
		       caster_restrict_weapon_families,
		       maximize_colorless_first, gear_preference,
		       armor_restrictions_json, max_asf, min_max_dex, require_centered,
		       owned_preference_mode, unowned_item_penalty, raid_item_penalty,
		       enable_set_augments, enable_inline_augments, prevent_augment_ml_bump,
		       bonus_equivalence_json, tier_slacks_json, reserved_augment_slots_json,
		       enable_cross_slot_aug_repack,
		       exclude_rare_items, rare_item_limit, raid_augment_policy, rare_augment_policy
		  FROM build WHERE uuid = ?`, buildUUID).Scan(
		&name, &buildType, &weaponStyle, &offhandStyle, &weaponDamageType,
		&armorRestriction, &reservedSlot, &maxLevel, &minorSlots, &raidLimit,
		&maxSearchTime, &swashbuckling, &runearm, &isDino, &excludeGomf,
		&casterRestrict, &maxColorless, &gearPref,
		&armorJSON, &maxASF, &minMaxDex, &reqCentered,
		&ownedMode, &unownedPen, &raidPen,
		&enableSetAugs, &enableInlineAugs, &preventMLBump,
		&equivJSON, &slacksJSON, &resAugJSON, &enableCrossSlotRepack,
		&excludeRare, &rareItemLimit, &raidAugPolicy, &rareAugPolicy)
	if err == sql.ErrNoRows {
		return out, fmt.Errorf("no build with id %s", buildUUID)
	}
	if err != nil {
		return out, fmt.Errorf("reading build: %w", err)
	}
	out.Name = name

	cfg := out.Config
	cfg["gearset_name"] = name
	cfg["build_type"] = buildType
	cfg["max_level"] = maxLevel
	cfg["weapon_style"] = weaponStyle.String
	cfg["offhand_style"] = offhandStyle.String
	cfg["armor_restriction"] = armorRestriction.String
	cfg["reserved_minor_artifact_slot"] = reservedSlot.String
	cfg["minor_artifact_filigree_slots"] = minorSlots
	cfg["raid_item_limit"] = raidLimit
	cfg["swashbuckling"] = swashbuckling != 0
	cfg["runearm_use"] = runearm != 0
	cfg["is_dino_artifact"] = isDino != 0
	cfg["exclude_gem_of_many_facets"] = excludeGomf != 0
	cfg["exclude_rare_items"] = excludeRare != 0
	if rareItemLimit.Valid {
		cfg["rare_item_limit"] = int(rareItemLimit.Int64)
	}
	rap := strings.TrimSpace(raidAugPolicy.String)
	if rap == "" {
		rap = "auto"
	}
	cfg["raid_augment_policy"] = rap
	rareAp := strings.TrimSpace(rareAugPolicy.String)
	if rareAp == "" {
		rareAp = "auto"
	}
	cfg["rare_augment_policy"] = rareAp
	cfg["caster_restrict_weapon_families"] = casterRestrict != 0
	cfg["maximize_colorless_first"] = maxColorless != 0
	pref := strings.TrimSpace(gearPref.String)
	if pref == "" {
		pref = "balanced"
	}
	cfg["gear_preference"] = pref
	if armorJSON.Valid && armorJSON.String != "" && armorJSON.String != "[]" {
		var armors []string
		if err := json.Unmarshal([]byte(armorJSON.String), &armors); err == nil && len(armors) > 0 {
			cfg["armor_restrictions"] = armors
		}
	}
	if maxASF.Valid {
		cfg["max_asf"] = int(maxASF.Int64)
	}
	if minMaxDex.Valid {
		cfg["min_max_dex"] = int(minMaxDex.Int64)
	}
	cfg["require_centered"] = reqCentered != 0
	om := strings.TrimSpace(ownedMode.String)
	if om == "" {
		om = "all"
	}
	cfg["owned_preference_mode"] = om
	cfg["unowned_item_penalty"] = unownedPen
	cfg["raid_item_penalty"] = raidPen
	cfg["enable_set_augments"] = enableSetAugs != 0
	cfg["enable_inline_augments"] = enableInlineAugs != 0
	cfg["prevent_augment_ml_bump"] = preventMLBump != 0
	cfg["enable_cross_slot_aug_repack"] = enableCrossSlotRepack != 0
	if equivJSON.Valid && equivJSON.String != "" && equivJSON.String != "[]" {
		var equivs []map[string]interface{}
		if err := json.Unmarshal([]byte(equivJSON.String), &equivs); err == nil && len(equivs) > 0 {
			cfg["bonus_equivalence_rules"] = equivs
		}
	}
	if slacksJSON.Valid && slacksJSON.String != "" && slacksJSON.String != "{}" {
		var slacks map[string]float64
		if err := json.Unmarshal([]byte(slacksJSON.String), &slacks); err == nil && len(slacks) > 0 {
			cfg["tier_slacks"] = slacks
		}
	}
	if resAugJSON.Valid && resAugJSON.String != "" && resAugJSON.String != "{}" {
		var resAug map[string]int
		if err := json.Unmarshal([]byte(resAugJSON.String), &resAug); err == nil && len(resAug) > 0 {
			cfg["reserved_augment_slots"] = resAug
		}
	}
	if weaponDamageType.Valid && weaponDamageType.String != "" {
		cfg["weapon_damage_type"] = weaponDamageType.String
	}
	if maxSearchTime > 0 {
		cfg["max_search_time"] = maxSearchTime
	}

	priorities, err := loadPriorities(db, buildUUID)
	if err != nil {
		return out, err
	}
	cfg["stat_priorities"] = priorities

	baselines, err := loadBaselineBonuses(db, buildUUID)
	if err != nil {
		return out, err
	}
	if len(baselines) > 0 {
		cfg["baseline_bonuses"] = baselines
	}

	packs, err := loadStrings(db,
		"SELECT pack FROM build_excluded_pack WHERE build_uuid = ? ORDER BY pack", buildUUID)
	if err != nil {
		return out, err
	}
	cfg["excluded_packs"] = packs

	excludedItems, err := loadStrings(db,
		"SELECT item_name FROM build_excluded_item WHERE build_uuid = ? ORDER BY item_name", buildUUID)
	if err != nil {
		return out, err
	}
	cfg["excluded_items"] = excludedItems

	for _, pair := range []struct{ kind, key string }{
		{"spellpower", "caster_spellpowers"}, {"school", "caster_schools"}} {
		values, err := loadStrings(db,
			"SELECT value FROM build_caster_option WHERE build_uuid = ? AND kind = '"+
				pair.kind+"' ORDER BY value", buildUUID)
		if err != nil {
			return out, err
		}
		cfg[pair.key] = values
	}

	checklist, err := loadChecklistOwned(db, buildUUID)
	if err != nil {
		return out, err
	}
	if len(checklist) > 0 {
		cfg["checklist_owned"] = checklist
	}

	raidSelections, err := loadRaidSelections(db, buildUUID)
	if err != nil {
		return out, err
	}
	if len(raidSelections) > 0 {
		cfg["raid_selections"] = raidSelections
	}

	dynOrphans, err := loadGearsetOrigin(db, catalog, buildUUID, OriginEquipped, cfg)
	if err != nil {
		return out, err
	}
	orphans, err := loadOrphans(db, buildUUID)
	if err != nil {
		return out, err
	}
	out.Orphans = mergeOrphans(orphans, dynOrphans)
	return out, nil
}

func loadChecklistOwned(db *sql.DB, buildUUID string) (map[string]bool, error) {
	rows, err := db.Query(
		"SELECT item_name, owned FROM build_checklist_owned WHERE build_uuid = ? ORDER BY item_name",
		buildUUID)
	if err != nil {
		return nil, fmt.Errorf("reading checklist_owned: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var itemName string
		var owned int
		if err := rows.Scan(&itemName, &owned); err != nil {
			return nil, fmt.Errorf("reading checklist_owned row: %w", err)
		}
		out[itemName] = owned != 0
	}
	return out, rows.Err()
}

func loadRaidSelections(db *sql.DB, buildUUID string) (map[string]map[string]interface{}, error) {
	rows, err := db.Query(
		"SELECT raid_name, mode, items_json FROM build_raid_selection WHERE build_uuid = ? ORDER BY raid_name",
		buildUUID)
	if err != nil {
		return nil, fmt.Errorf("reading build_raid_selection: %w", err)
	}
	defer rows.Close()
	out := map[string]map[string]interface{}{}
	for rows.Next() {
		var raidName, mode, itemsJSON string
		if err := rows.Scan(&raidName, &mode, &itemsJSON); err != nil {
			return nil, fmt.Errorf("scanning build_raid_selection: %w", err)
		}
		entry := map[string]interface{}{"mode": mode}
		if mode == "choose" {
			var items []string
			if err := json.Unmarshal([]byte(itemsJSON), &items); err == nil {
				entry["items"] = items
			} else {
				entry["items"] = []string{}
			}
		}
		out[raidName] = entry
	}
	return out, rows.Err()
}

func mergeOrphans(persisted, dynamic []Orphan) []Orphan {
	if len(dynamic) == 0 {
		return persisted
	}
	type key struct{ kind, slot, name string }
	seen := make(map[key]bool, len(persisted)+len(dynamic))
	out := make([]Orphan, 0, len(persisted)+len(dynamic))
	for _, o := range persisted {
		k := key{o.Kind, o.Slot, o.Name}
		if !seen[k] {
			seen[k] = true
			out = append(out, o)
		}
	}
	for _, o := range dynamic {
		k := key{o.Kind, o.Slot, o.Name}
		if !seen[k] {
			seen[k] = true
			out = append(out, o)
		}
	}
	return out
}

func loadPriorities(db *sql.DB, buildUUID string) ([]map[string]interface{}, error) {
	rows, err := db.Query(
		`SELECT raw_text, tier, cap, min_floor,
		        weight, weight_unit, tolerance, parity, base_score, sub_selections_json
		   FROM build_priority WHERE build_uuid = ? ORDER BY position`,
		buildUUID)
	if err != nil {
		return nil, fmt.Errorf("reading priorities: %w", err)
	}
	defer rows.Close()

	out := []map[string]interface{}{}
	for rows.Next() {
		var text string
		var tier int
		var cap, minFloor, weight, tolerance sql.NullFloat64
		var weightUnit, parity, subSelJSON sql.NullString
		var baseScore sql.NullInt64
		if err := rows.Scan(&text, &tier, &cap, &minFloor,
			&weight, &weightUnit, &tolerance, &parity, &baseScore, &subSelJSON); err != nil {
			return nil, fmt.Errorf("reading priority: %w", err)
		}
		entry := map[string]interface{}{"stat": text, "tier": tier}
		if cap.Valid {
			entry["cap"] = cap.Float64
		}
		if minFloor.Valid {
			entry["min_floor"] = int(minFloor.Float64)
		}
		if weight.Valid {
			entry["weight"] = weight.Float64
		}
		if weightUnit.Valid && weightUnit.String != "" {
			entry["weight_unit"] = weightUnit.String
		}
		if tolerance.Valid {
			entry["tolerance"] = tolerance.Float64
		}
		if parity.Valid && parity.String != "" {
			entry["parity"] = parity.String
		}
		if baseScore.Valid {
			entry["base_score"] = int(baseScore.Int64)
		}
		if subSelJSON.Valid && subSelJSON.String != "" {
			var subs []string
			if err := json.Unmarshal([]byte(subSelJSON.String), &subs); err == nil && len(subs) > 0 {
				entry["sub_selections"] = subs
			}
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

func loadBaselineBonuses(db *sql.DB, buildUUID string) ([]map[string]interface{}, error) {
	rows, err := db.Query(
		"SELECT stat, bonus_type, value, source FROM build_baseline_bonus WHERE build_uuid = ? ORDER BY position",
		buildUUID)
	if err != nil {
		return nil, fmt.Errorf("reading baseline bonuses: %w", err)
	}
	defer rows.Close()
	out := []map[string]interface{}{}
	for rows.Next() {
		var stat, btype, source string
		var val float64
		if err := rows.Scan(&stat, &btype, &val, &source); err != nil {
			return nil, fmt.Errorf("reading baseline bonus: %w", err)
		}
		entry := map[string]interface{}{
			"stat":       stat,
			"bonus_type": btype,
			"value":      val,
		}
		if source != "" {
			entry["source"] = source
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

func loadStrings(db *sql.DB, query string, args ...interface{}) ([]string, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query %q: %w", query, err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// loadGearsetOrigin reconstructs pre_equipped / pre_filled_augments /
// pre_filled_filigrees from ONE node of a build's gearset.
//
// LoadBuild always passes 'equipped'. What the solver most recently SUGGESTED
// is a different set of rows and never leaks into a configuration — the failure
// this two-node split exists to make impossible (schema §5.4). The parameter
// exists so the suggestion can be READ (to show it, or to hand it to a
// recalculation), never so a caller can load one as if it were the other.
func loadGearsetOrigin(db *sql.DB, catalog CatalogNames, buildUUID, origin string, cfg map[string]interface{}) ([]Orphan, error) {
	var dynOrphans []Orphan

	equipped := map[string]string{}
	rows, err := db.Query(
		"SELECT slot, item_uuid, item_name FROM gearset_slot WHERE build_uuid = ? AND origin = ? ORDER BY slot",
		buildUUID, origin)
	if err != nil {
		return nil, fmt.Errorf("reading gearset slots: %w", err)
	}
	for rows.Next() {
		var slot, itemUUID, name string
		if err := rows.Scan(&slot, &itemUUID, &name); err != nil {
			rows.Close()
			return nil, err
		}
		if catalog != nil {
			currentName, ok := catalog.ItemName(itemUUID)
			if !ok {
				dynOrphans = append(dynOrphans, Orphan{
					Kind:   "item",
					Slot:   slot,
					Name:   name,
					Detail: fmt.Sprintf("%s is no longer in the catalog", name),
				})
				continue
			}
			name = currentName
		}
		equipped[slot] = name
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	cfg["pre_equipped"] = equipped

	grouped := map[string]map[string][]string{}
	rows, err = db.Query(`SELECT slot, colour, augment_uuid, augment_name, is_inline FROM gearset_augment
		WHERE build_uuid = ? AND origin = ? ORDER BY slot, colour, position`, buildUUID, origin)
	if err != nil {
		return nil, fmt.Errorf("reading gearset augments: %w", err)
	}
	for rows.Next() {
		var slot, colour, augUUID, name string
		var isInline int
		if err := rows.Scan(&slot, &colour, &augUUID, &name, &isInline); err != nil {
			rows.Close()
			return nil, err
		}
		if catalog != nil && isInline == 0 {
			currentName, ok := catalog.AugmentName(augUUID)
			if !ok {
				dynOrphans = append(dynOrphans, Orphan{
					Kind:   "augment",
					Slot:   slot,
					Name:   name,
					Detail: fmt.Sprintf("%s is no longer in the catalog", name),
				})
				continue
			}
			name = currentName
		}
		appendNested(grouped, slot, colour, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	augments := map[string]map[string]interface{}{}
	for _, slot := range sortedKeys(grouped) {
		augments[slot] = map[string]interface{}{}
		for _, colour := range sortedKeys(grouped[slot]) {
			names := grouped[slot][colour]
			if len(names) == 1 {
				augments[slot][colour] = names[0]
			} else if len(names) > 1 {
				augments[slot][colour] = names
			}
		}
	}
	cfg["pre_filled_augments"] = augments

	filigrees := map[string][]string{"weapon": {}, "artifact": {}}
	rows, err = db.Query(`SELECT bucket, filigree_uuid, filigree_name FROM gearset_filigree
		WHERE build_uuid = ? AND origin = ? ORDER BY bucket, position`, buildUUID, origin)
	if err != nil {
		return nil, fmt.Errorf("reading gearset filigrees: %w", err)
	}
	for rows.Next() {
		var bucket, filUUID, name string
		if err := rows.Scan(&bucket, &filUUID, &name); err != nil {
			rows.Close()
			return nil, err
		}
		if catalog != nil {
			currentName, ok := catalog.FiligreeName(filUUID)
			if !ok {
				dynOrphans = append(dynOrphans, Orphan{
					Kind:   "filigree",
					Slot:   bucket,
					Name:   name,
					Detail: fmt.Sprintf("%s is no longer in the catalog", name),
				})
				continue
			}
			name = currentName
		}
		filigrees[bucket] = append(filigrees[bucket], name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	cfg["pre_filled_filigrees"] = filigrees
	return dynOrphans, nil
}

func loadOrphans(db *sql.DB, buildUUID string) ([]Orphan, error) {
	rows, err := db.Query(`SELECT kind, COALESCE(slot,''), name, COALESCE(detail,'')
		FROM orphan_reference WHERE build_uuid = ? ORDER BY kind, name`, buildUUID)
	if err != nil {
		return nil, fmt.Errorf("reading orphan references: %w", err)
	}
	defer rows.Close()
	var out []Orphan
	for rows.Next() {
		var o Orphan
		if err := rows.Scan(&o.Kind, &o.Slot, &o.Name, &o.Detail); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// DeleteBuild removes a build and, by cascade, everything belonging to it.
func DeleteBuild(db *sql.DB, buildUUID string) error {
	res, err := db.Exec("DELETE FROM build WHERE uuid = ?", buildUUID)
	if err != nil {
		return fmt.Errorf("deleting build: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no build with id %s", buildUUID)
	}
	return nil
}

// ConfigJSON is a convenience for callers that want the loaded config as JSON
// to unmarshal into their own payload type.
func (b LoadedBuild) ConfigJSON() ([]byte, error) {
	return json.Marshal(b.Config)
}
