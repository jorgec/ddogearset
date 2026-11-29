package appdb

import (
	"database/sql"
	"fmt"
	"sort"
)

// AccountContentPrefs stores the player's account-level expansion/pack ownership
// so every build shares one source of truth across restarts and New Build resets.
type AccountContentPrefs struct {
	Mode      string          `json:"mode"`
	PackOwned map[string]bool `json:"packOwned"`
}

// LoadAccountContentPrefs returns stored account pack ownership preferences,
// defaulting to mode "all_except" with an empty pack map when unset.
func LoadAccountContentPrefs(db *sql.DB) (AccountContentPrefs, error) {
	out := AccountContentPrefs{
		Mode:      "all_except",
		PackOwned: map[string]bool{},
	}
	var mode string
	err := db.QueryRow(`SELECT mode FROM account_content_pref WHERE id = 1`).Scan(&mode)
	if err != nil && err != sql.ErrNoRows {
		return out, fmt.Errorf("reading account_content_pref: %w", err)
	}
	if mode != "" {
		out.Mode = mode
	}

	rows, err := db.Query(`SELECT pack, owned FROM account_pack ORDER BY pack ASC`)
	if err != nil {
		return out, fmt.Errorf("reading account_pack: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var pack string
		var owned int
		if err := rows.Scan(&pack, &owned); err != nil {
			return out, fmt.Errorf("scanning account_pack: %w", err)
		}
		out.PackOwned[pack] = owned != 0
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("iterating account_pack: %w", err)
	}
	return out, nil
}

// SaveAccountContentPrefs atomically replaces the player's account-level
// pack ownership state in one transaction.
func SaveAccountContentPrefs(db *sql.DB, prefs AccountContentPrefs) error {
	mode := prefs.Mode
	if mode != "only_owned" {
		mode = "all_except"
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	if _, err := tx.Exec(`
		INSERT INTO account_content_pref (id, mode, updated_at) VALUES (1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET mode = excluded.mode, updated_at = excluded.updated_at`,
		mode, nowRFC3339()); err != nil {
		return fmt.Errorf("saving account_content_pref: %w", err)
	}

	if _, err := tx.Exec(`DELETE FROM account_pack`); err != nil {
		return fmt.Errorf("clearing account_pack: %w", err)
	}

	packs := make([]string, 0, len(prefs.PackOwned))
	for p := range prefs.PackOwned {
		if p != "" {
			packs = append(packs, p)
		}
	}
	sort.Strings(packs)
	for _, p := range packs {
		owned := 0
		if prefs.PackOwned[p] {
			owned = 1
		}
		if _, err := tx.Exec(`INSERT INTO account_pack (pack, owned) VALUES (?, ?)`, p, owned); err != nil {
			return fmt.Errorf("saving account_pack %q: %w", p, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing account content prefs: %w", err)
	}
	return nil
}

// UpdateBuildChecklist replaces only the build's checklist_owned rows atomically.
func UpdateBuildChecklist(db *sql.DB, buildUUID string, checklist map[string]bool) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("starting checklist transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM build WHERE uuid = ?`, buildUUID).Scan(&exists); err != nil {
		if err == sql.ErrNoRows {
			return fmt.Errorf("build %q does not exist", buildUUID)
		}
		return fmt.Errorf("checking build %q: %w", buildUUID, err)
	}

	if _, err := tx.Exec(`DELETE FROM build_checklist_owned WHERE build_uuid = ?`, buildUUID); err != nil {
		return fmt.Errorf("clearing build checklist: %w", err)
	}

	items := make([]string, 0, len(checklist))
	for name := range checklist {
		if name != "" {
			items = append(items, name)
		}
	}
	sort.Strings(items)
	for _, item := range items {
		owned := 0
		if checklist[item] {
			owned = 1
		}
		if _, err := tx.Exec(
			`INSERT INTO build_checklist_owned (build_uuid, item_name, owned) VALUES (?, ?, ?)`,
			buildUUID, item, owned,
		); err != nil {
			return fmt.Errorf("saving checklist entry %q: %w", item, err)
		}
	}

	if _, err := tx.Exec(`UPDATE build SET updated_at = ? WHERE uuid = ?`, nowRFC3339(), buildUUID); err != nil {
		return fmt.Errorf("updating build timestamp: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing build checklist: %w", err)
	}
	return nil
}
