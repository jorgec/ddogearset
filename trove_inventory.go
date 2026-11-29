package main

// Parses a Trove inventory export (CSV) into the set of item/augment names the
// user actually owns, so the solver can be constrained to only select gear
// they have — see docs/TROVE_INVENTORY_IMPORT_SPEC.md for the full spec and
// the real-data validation behind the filter choices below.
//
// Deliberately NOT filigree-aware and NOT random-loot-aware (see the spec's
// "Scope" section) — DDOBuilderV2 is treated as the definitive source, and a
// CSV row whose Name doesn't match it is silently dropped.

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"goGearset/internal/appdb"
	"goGearset/internal/models"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// troveNameInfo accumulates the distinct Character/Location values seen for
// one owned name across the CSV — a name can appear more than once (the same
// character banking and re-inventorying it, or two characters both owning
// one), and the Owned Items screen wants to show all of them, not just
// whichever row happened to survive a plain dedup.
type troveNameInfo struct {
	characters map[string]bool
	locations  map[string]bool
}

func newTroveNameInfo() *troveNameInfo {
	return &troveNameInfo{characters: map[string]bool{}, locations: map[string]bool{}}
}

// sortedJoin renders a string set as a stable, human-readable list for
// display (e.g. in the Owned Items table's Character/Location columns).
func sortedJoin(set map[string]bool) string {
	vals := make([]string, 0, len(set))
	for v := range set {
		vals = append(vals, v)
	}
	sort.Strings(vals)
	return strings.Join(vals, ", ")
}

func parseTroveInventoryCSV(csvContent string) (names map[string]*troveNameInfo, totalRows int, err error) {
	// Trove's export has shown up with a UTF-8 BOM in testing (EC-2 in the
	// spec) — strip it before handing off to encoding/csv, which doesn't
	// otherwise know to skip it.
	trimmed := strings.TrimPrefix(csvContent, "\uFEFF")

	r := csv.NewReader(bytes.NewReader([]byte(trimmed)))
	r.FieldsPerRecord = -1 // tolerate ragged rows rather than aborting the whole file

	header, err := r.Read()
	if err == io.EOF {
		return map[string]*troveNameInfo{}, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("reading CSV header: %w", err)
	}

	colIndex := make(map[string]int, len(header))
	for i, col := range header {
		colIndex[strings.TrimSpace(col)] = i
	}
	locationCol, ok := colIndex["Location"]
	if !ok {
		return nil, 0, fmt.Errorf("CSV is missing a 'Location' column")
	}
	characterCol, ok := colIndex["Character"]
	if !ok {
		return nil, 0, fmt.Errorf("CSV is missing a 'Character' column")
	}
	nameCol, ok := colIndex["Name"]
	if !ok {
		return nil, 0, fmt.Errorf("CSV is missing a 'Name' column")
	}
	// Only SubscriptionHash, Character, Location, Tab, and Name are
	// guaranteed to be present in a Trove export — Binding is optional.
	bindingCol, hasBinding := colIndex["Binding"]

	names = make(map[string]*troveNameInfo)
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, 0, fmt.Errorf("reading CSV row %d: %w", totalRows+1, err)
		}
		totalRows++

		if locationCol >= len(row) || characterCol >= len(row) || nameCol >= len(row) {
			continue // ragged row missing one of the columns we need — skip, don't abort
		}
		location := row[locationCol]
		if location == "SharedCrafting" {
			continue
		}
		if hasBinding && bindingCol < len(row) {
			binding := row[bindingCol]
			if binding != "BtA" && binding != "BtC" {
				continue
			}
		}
		name := strings.TrimSpace(row[nameCol])
		if name == "" {
			continue
		}
		character := strings.TrimSpace(row[characterCol])

		info, exists := names[name]
		if !exists {
			info = newTroveNameInfo()
			names[name] = info
		}
		if character != "" {
			info.characters[character] = true
		}
		if location != "" {
			info.locations[location] = true
		}
	}

	return names, totalRows, nil
}

// TroveOwnedItem is one row in the Owned Items screen's list — just enough to
// render a list entry; the full detail is fetched separately (ItemDetail.svelte
// self-fetches by name).
type TroveOwnedItem struct {
	Name      string `json:"name"`
	MinLevel  int    `json:"minLevel"`
	PackID    string `json:"packId,omitempty"`
	Character string `json:"character,omitempty"`
	Location  string `json:"location,omitempty"`
}

// TroveLoadResult is everything one import produces, in one reply.
type TroveLoadResult struct {
	Success      bool             `json:"success"`
	ErrorMessage string           `json:"errorMessage,omitempty"`
	FileName     string           `json:"fileName"`
	TotalRows    int              `json:"totalRows"`
	OwnedNames   []string         `json:"ownedNames"`
	Items        []TroveOwnedItem `json:"items"`
}

// matchItemByName resolves a CSV item name against itemsCache case-insensitively,
// falling back to exact-name lookup when itemsByNameLower has not been populated.
func (a *App) matchItemByName(name string) (models.XMLItem, bool) {
	snap := a.catalog.Load()
	if snap == nil {
		return models.XMLItem{}, false
	}
	if snap.ItemsByNameLower != nil {
		if idx, ok := snap.ItemsByNameLower[strings.ToLower(strings.TrimSpace(name))]; ok && idx < len(snap.Items) {
			return snap.Items[idx], true
		}
	}
	if idx, ok := snap.ItemsByName[name]; ok && idx < len(snap.Items) {
		return snap.Items[idx], true
	}
	return models.XMLItem{}, false
}

func mergeCsvField(existing, incoming string) string {
	if existing == "" {
		return incoming
	}
	if incoming == "" {
		return existing
	}
	seen := map[string]bool{}
	for _, part := range strings.Split(existing, ", ") {
		if p := strings.TrimSpace(part); p != "" {
			seen[p] = true
		}
	}
	for _, part := range strings.Split(incoming, ", ") {
		if p := strings.TrimSpace(part); p != "" {
			seen[p] = true
		}
	}
	return sortedJoin(seen)
}

// persistTroveToAppDB stores the imported Trove snapshot in app.db so restarts
// keep the player's inventory across launches.
func (a *App) persistTroveToAppDB(fileName string, totalRows int, items []TroveOwnedItem, names map[string]*troveNameInfo) {
	if a.appDB == nil {
		return
	}

	var catalogCat appdb.Catalog
	if resolver, closeCatalog, err := a.nameResolver(); err == nil {
		defer closeCatalog()
		catalogCat = resolver
	}

	ownedRecords := make([]appdb.OwnedItemRecord, 0, len(items))
	if catalogCat != nil {
		for _, it := range items {
			uuid, ok := catalogCat.ItemUUID(it.Name)
			if !ok {
				continue
			}
			ownedRecords = append(ownedRecords, appdb.OwnedItemRecord{
				ItemUUID:  uuid,
				ItemName:  it.Name,
				Character: it.Character,
				Location:  it.Location,
			})
		}
	}

	nameRecords := make([]appdb.TroveNameRecord, 0, len(names))
	for name, info := range names {
		nameRecords = append(nameRecords, appdb.TroveNameRecord{
			Name:      name,
			Character: sortedJoin(info.characters),
			Location:  sortedJoin(info.locations),
		})
	}

	inv := appdb.TroveInventory{
		FileName:  fileName,
		TotalRows: totalRows,
		Items:     ownedRecords,
		Names:     nameRecords,
	}
	if err := appdb.SaveTroveInventory(a.appDB, inv); err != nil {
		a.addLog("Warning: could not persist Trove inventory: " + err.Error())
	}
}

// LoadTroveFromPath imports a Trove export CSV from disk, matches items against
// the catalog, and persists the inventory to app.db when available.
func (a *App) LoadTroveFromPath(path string) TroveLoadResult {
	fileName := filepath.Base(path)

	content, err := os.ReadFile(path)
	if err != nil {
		a.addLog("Failed to read Trove inventory CSV: " + err.Error())
		return TroveLoadResult{Success: false, FileName: fileName, ErrorMessage: "could not read " + fileName + ": " + err.Error()}
	}

	names, totalRows, err := parseTroveInventoryCSV(string(content))
	if err != nil {
		a.addLog("Failed to parse Trove inventory CSV: " + err.Error())
		return TroveLoadResult{Success: false, FileName: fileName, ErrorMessage: err.Error()}
	}

	ownedNames := make([]string, 0, len(names))
	for n := range names {
		ownedNames = append(ownedNames, n)
	}
	sort.Strings(ownedNames)

	// Wait for loadCaches before matching so imports during startup have a
	// happens-before edge against cache writes and never match an empty cache.
	select {
	case <-a.cachesReady():
	case <-time.After(catalogWaitTimeout):
		msg := catalogLoadingMsg
		a.addLog("Trove import: " + msg)
		return TroveLoadResult{Success: false, FileName: fileName, ErrorMessage: msg, TotalRows: totalRows}
	}
	snap := a.catalog.Load()
	if snap == nil || len(snap.Items) == 0 {
		msg := "the item catalog is unavailable — see the System Console for why"
		a.addLog("Trove import: " + msg)
		return TroveLoadResult{Success: false, FileName: fileName, ErrorMessage: msg, TotalRows: totalRows}
	}

	mergedByCanonical := make(map[string]TroveOwnedItem, len(names))
	for name, info := range names {
		it, ok := a.matchItemByName(name)
		if !ok {
			continue
		}
		charStr := sortedJoin(info.characters)
		locStr := sortedJoin(info.locations)
		if prev, exists := mergedByCanonical[it.Name]; exists {
			prev.Character = mergeCsvField(prev.Character, charStr)
			prev.Location = mergeCsvField(prev.Location, locStr)
			mergedByCanonical[it.Name] = prev
		} else {
			mergedByCanonical[it.Name] = TroveOwnedItem{
				Name:      it.Name,
				MinLevel:  it.MinLevel,
				PackID:    it.PackID,
				Character: charStr,
				Location:  locStr,
			}
		}
	}
	items := make([]TroveOwnedItem, 0, len(mergedByCanonical))
	for _, it := range mergedByCanonical {
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })

	a.persistTroveToAppDB(fileName, totalRows, items, names)

	a.addLog(fmt.Sprintf("Trove import from %s: %d rows, %d owned names, %d matched to real items.",
		fileName, totalRows, len(ownedNames), len(items)))
	return TroveLoadResult{
		Success:    true,
		FileName:   fileName,
		TotalRows:  totalRows,
		OwnedNames: ownedNames,
		Items:      items,
	}
}

// GetPersistedTrove returns any previously saved Trove inventory from app.db,
// healing item names against the active catalog when available.
func (a *App) GetPersistedTrove() TroveLoadResult {
	if a.appDB == nil {
		return TroveLoadResult{Success: false}
	}
	if !a.awaitCaches("GetPersistedTrove") {
		return TroveLoadResult{Success: false}
	}

	var catNames appdb.CatalogNames
	if resolver, closeCatalog, err := a.nameResolver(); err == nil {
		defer closeCatalog()
		catNames = resolver
	}

	inv, found, err := appdb.LoadTroveInventory(a.appDB, catNames)
	if err != nil {
		a.addLog("Warning: failed to load persisted Trove inventory: " + err.Error())
		return TroveLoadResult{Success: false}
	}
	if !found {
		return TroveLoadResult{Success: false}
	}

	nameSet := make(map[string]bool, len(inv.Names)+len(inv.Items))
	ownedNames := make([]string, 0, len(inv.Names))
	for _, nr := range inv.Names {
		if nr.Name != "" && !nameSet[nr.Name] {
			nameSet[nr.Name] = true
			ownedNames = append(ownedNames, nr.Name)
		}
	}

	items := make([]TroveOwnedItem, 0, len(inv.Items))
	for _, rec := range inv.Items {
		item := TroveOwnedItem{
			Name:      rec.ItemName,
			Character: rec.Character,
			Location:  rec.Location,
		}
		if matched, ok := a.matchItemByName(rec.ItemName); ok {
			item.Name = matched.Name
			item.MinLevel = matched.MinLevel
			item.PackID = matched.PackID
		}
		if !nameSet[item.Name] {
			nameSet[item.Name] = true
			ownedNames = append(ownedNames, item.Name)
		}
		items = append(items, item)
	}
	sort.Strings(ownedNames)
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })

	return TroveLoadResult{
		Success:    true,
		FileName:   inv.FileName,
		TotalRows:  inv.TotalRows,
		OwnedNames: ownedNames,
		Items:      items,
	}
}

// ClearPersistedTrove deletes any persisted Trove inventory from app.db.
func (a *App) ClearPersistedTrove() error {
	if a.appDB == nil {
		return nil
	}
	if err := appdb.ClearTroveInventory(a.appDB); err != nil {
		return err
	}
	a.addLog("Cleared persisted Trove inventory.")
	return nil
}

// PickTroveCSV opens a native OS file picker for a Trove CSV export and
// imports the chosen file directly without sending file bytes across IPC.
func (a *App) PickTroveCSV() TroveLoadResult {
	if a.ctx == nil {
		return TroveLoadResult{Success: false, ErrorMessage: "application window is not ready"}
	}
	path, err := wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: "Select Trove Inventory CSV",
		Filters: []wailsRuntime.FileFilter{
			{DisplayName: "CSV Files (*.csv)", Pattern: "*.csv"},
		},
	})
	if err != nil {
		return TroveLoadResult{Success: false, ErrorMessage: "could not open file dialog: " + err.Error()}
	}
	if strings.TrimSpace(path) == "" {
		// User cancelled the native dialog — return cleanly with empty ErrorMessage.
		return TroveLoadResult{Success: false}
	}
	return a.LoadTroveFromPath(path)
}
