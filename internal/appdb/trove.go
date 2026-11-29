package appdb

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// OwnedItemRecord represents one catalog-matched owned item stored in app.db.
type OwnedItemRecord struct {
	ItemUUID  string
	ItemName  string
	Character string
	Location  string
}

// TroveNameRecord represents one raw CSV name (item or augment) stored in app.db.
type TroveNameRecord struct {
	Name      string
	Character string
	Location  string
}

// TroveInventory holds the player's persisted Trove inventory and metadata.
type TroveInventory struct {
	FileName   string
	TotalRows  int
	ImportedAt string
	Items      []OwnedItemRecord
	Names      []TroveNameRecord
}

// SaveTroveInventory replaces the persisted Trove inventory in a single transaction.
func SaveTroveInventory(db *sql.DB, inv TroveInventory) error {
	importedAt := strings.TrimSpace(inv.ImportedAt)
	if importedAt == "" {
		importedAt = nowRFC3339()
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("starting trove save transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	for _, table := range []string{"owned_item", "trove_owned_name", "trove_meta"} {
		if _, err := tx.Exec("DELETE FROM " + table); err != nil {
			return fmt.Errorf("clearing %s: %w", table, err)
		}
	}

	for _, it := range inv.Items {
		uuid := strings.TrimSpace(it.ItemUUID)
		name := strings.TrimSpace(it.ItemName)
		if uuid == "" || name == "" {
			continue
		}
		if _, err := tx.Exec(`
			INSERT INTO owned_item (item_uuid, item_name, imported_at, character, location)
			VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(item_uuid) DO UPDATE SET
				item_name = excluded.item_name,
				imported_at = excluded.imported_at,
				character = excluded.character,
				location = excluded.location`,
			uuid, name, importedAt, it.Character, it.Location); err != nil {
			return fmt.Errorf("saving owned_item %q: %w", name, err)
		}
	}

	for _, nr := range inv.Names {
		name := strings.TrimSpace(nr.Name)
		if name == "" {
			continue
		}
		if _, err := tx.Exec(`
			INSERT OR REPLACE INTO trove_owned_name (name, character, location)
			VALUES (?, ?, ?)`,
			name, nr.Character, nr.Location); err != nil {
			return fmt.Errorf("saving trove_owned_name %q: %w", name, err)
		}
	}

	if _, err := tx.Exec(`
		INSERT INTO trove_meta (id, file_name, total_rows, imported_at)
		VALUES (1, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			file_name = excluded.file_name,
			total_rows = excluded.total_rows,
			imported_at = excluded.imported_at`,
		inv.FileName, inv.TotalRows, importedAt); err != nil {
		return fmt.Errorf("saving trove_meta: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing trove save: %w", err)
	}
	return nil
}

// LoadTroveInventory loads the persisted Trove inventory, healing item renames
// through cat when non-nil and returning found=false if none has been saved.
func LoadTroveInventory(db *sql.DB, cat CatalogNames) (TroveInventory, bool, error) {
	var inv TroveInventory
	err := db.QueryRow(`
		SELECT file_name, total_rows, imported_at
		  FROM trove_meta
		 WHERE id = 1`).Scan(&inv.FileName, &inv.TotalRows, &inv.ImportedAt)
	if err == sql.ErrNoRows {
		return TroveInventory{}, false, nil
	}
	if err != nil {
		return TroveInventory{}, false, fmt.Errorf("reading trove_meta: %w", err)
	}

	itemRows, err := db.Query(`
		SELECT item_uuid, item_name, character, location
		  FROM owned_item
		 ORDER BY item_name ASC`)
	if err != nil {
		return TroveInventory{}, false, fmt.Errorf("reading owned_item: %w", err)
	}

	healedNames := make([]TroveNameRecord, 0)
	for itemRows.Next() {
		var rec OwnedItemRecord
		if err := itemRows.Scan(&rec.ItemUUID, &rec.ItemName, &rec.Character, &rec.Location); err != nil {
			itemRows.Close()
			return TroveInventory{}, false, fmt.Errorf("scanning owned_item: %w", err)
		}
		if cat != nil {
			if currentName, ok := cat.ItemName(rec.ItemUUID); ok && currentName != "" {
				if !strings.EqualFold(currentName, rec.ItemName) {
					healedNames = append(healedNames, TroveNameRecord{
						Name:      currentName,
						Character: rec.Character,
						Location:  rec.Location,
					})
				}
				rec.ItemName = currentName
			}
		}
		inv.Items = append(inv.Items, rec)
	}
	if err := itemRows.Err(); err != nil {
		itemRows.Close()
		return TroveInventory{}, false, fmt.Errorf("iterating owned_item: %w", err)
	}
	itemRows.Close()
	sort.Slice(inv.Items, func(i, j int) bool { return inv.Items[i].ItemName < inv.Items[j].ItemName })

	nameRows, err := db.Query(`
		SELECT name, character, location
		  FROM trove_owned_name
		 ORDER BY name ASC`)
	if err != nil {
		return TroveInventory{}, false, fmt.Errorf("reading trove_owned_name: %w", err)
	}
	defer nameRows.Close()

	seenNames := make(map[string]bool)
	for nameRows.Next() {
		var rec TroveNameRecord
		if err := nameRows.Scan(&rec.Name, &rec.Character, &rec.Location); err != nil {
			return TroveInventory{}, false, fmt.Errorf("scanning trove_owned_name: %w", err)
		}
		inv.Names = append(inv.Names, rec)
		seenNames[normalizeName(rec.Name)] = true
	}
	if err := nameRows.Err(); err != nil {
		return TroveInventory{}, false, fmt.Errorf("iterating trove_owned_name: %w", err)
	}

	for _, hn := range healedNames {
		if !seenNames[normalizeName(hn.Name)] {
			inv.Names = append(inv.Names, hn)
			seenNames[normalizeName(hn.Name)] = true
		}
	}
	sort.Slice(inv.Names, func(i, j int) bool { return inv.Names[i].Name < inv.Names[j].Name })

	return inv, true, nil
}

// ClearTroveInventory removes all persisted Trove inventory data in a single transaction.
func ClearTroveInventory(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("starting trove clear transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	for _, table := range []string{"owned_item", "trove_owned_name", "trove_meta"} {
		if _, err := tx.Exec("DELETE FROM " + table); err != nil {
			return fmt.Errorf("clearing %s: %w", table, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing trove clear: %w", err)
	}
	return nil
}
