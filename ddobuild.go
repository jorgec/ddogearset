package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"goGearset/internal/models"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// DDOBuildGearEntry represents one selectable (Life, Build, EquippedGear) snapshot
// inside a Maetrim DDOBuilderV2 .DDOBuild file.
type DDOBuildGearEntry struct {
	LifeIndex                  int                    `json:"lifeIndex"`
	LifeName                   string                 `json:"lifeName"`
	Race                       string                 `json:"race"`
	Alignment                  string                 `json:"alignment"`
	BuildIndex                 int                    `json:"buildIndex"`
	Level                      int                    `json:"level"`
	ClampedLevel               int                    `json:"clampedLevel"`
	Classes                    []string               `json:"classes"`
	ClassSummary               string                 `json:"classSummary"`
	GearsetName                string                 `json:"gearsetName"`
	IsActiveGear               bool                   `json:"isActiveGear"`
	Equipped                   map[string]string      `json:"equipped"`
	Augments                   map[string]interface{} `json:"augments"`
	Filigrees                  map[string][]string    `json:"filigrees"`
	SlotCount                  int                    `json:"slotCount"`
	MatchedCatalogCount        int                    `json:"matchedCatalogCount"`
	UnmatchedItems             []string               `json:"unmatchedItems,omitempty"`
	MinorArtifactSlot          string                 `json:"minorArtifactSlot,omitempty"`
	MinorArtifactFiligreeSlots int                    `json:"minorArtifactFiligreeSlots"`
	InferredBuildType          string                 `json:"inferredBuildType"`
	InferredWeaponStyle        string                 `json:"inferredWeaponStyle"`
	InferredOffhandStyle       string                 `json:"inferredOffhandStyle"`
	InferredArmorRestrictions  []string               `json:"inferredArmorRestrictions,omitempty"`
	InferredMaxASF             *int                   `json:"inferredMaxAsf,omitempty"`
	InferredRequireCentered    bool                   `json:"inferredRequireCentered"`
	InferredRunearmUse         bool                   `json:"inferredRunearmUse"`
	InferredNotes              []string               `json:"inferredNotes,omitempty"`
}

// DDOBuildInspection is the result of parsing a .DDOBuild file or XML string.
type DDOBuildInspection struct {
	Success            bool                `json:"success"`
	ErrorMessage       string              `json:"errorMessage,omitempty"`
	FilePath           string              `json:"filePath,omitempty"`
	FileName           string              `json:"fileName,omitempty"`
	Builds             []DDOBuildGearEntry `json:"builds"`
	DefaultIndex       int                 `json:"defaultIndex"`
	SuggestedBaselines []BaselineBonus     `json:"suggestedBaselines,omitempty"`
	Warnings           []string            `json:"warnings,omitempty"`
}

// DDOBuildExportResult reports the outcome of Clipboard or .DDOBuild XML export.
type DDOBuildExportResult struct {
	Success       bool     `json:"success"`
	ErrorMessage  string   `json:"errorMessage,omitempty"`
	FilePath      string   `json:"filePath,omitempty"`
	ClipboardText string   `json:"clipboardText,omitempty"`
	SlotCount     int      `json:"slotCount"`
	Warnings      []string `json:"warnings,omitempty"`
}

// --- XML Wire Structures for .DDOBuild -------------------------------------

type ddoBuildDoc struct {
	Character *ddoBuildCharacter `xml:"Character"`
}

type ddoBuildCharacter struct {
	SpecialFeats ddoBuildSpecialFeats `xml:"SpecialFeats"`
	Lives        []ddoBuildLife       `xml:"Life"`
}

type ddoBuildSpecialFeats struct {
	TrainedFeats []ddoBuildTrainedFeat `xml:"TrainedFeat"`
}

type ddoBuildTrainedFeat struct {
	FeatName string `xml:"FeatName"`
	Type     string `xml:"Type"`
}

type ddoBuildLife struct {
	Name         string               `xml:"Name"`
	Race         string               `xml:"Race"`
	Alignment    string               `xml:"Alignment"`
	SpecialFeats ddoBuildSpecialFeats `xml:"SpecialFeats"`
	Builds       []ddoBuildEntry      `xml:"Build"`
}

type ddoBuildLevelTraining struct {
	Class string `xml:"Class"`
}

type ddoBuildEntry struct {
	Level         int                     `xml:"Level"`
	Class1        string                  `xml:"Class1"`
	Class2        string                  `xml:"Class2"`
	Class3        string                  `xml:"Class3"`
	LevelTraining []ddoBuildLevelTraining `xml:"LevelTraining"`
	ActiveGear    string                  `xml:"ActiveGear"`
	EquippedGear  []ddoBuildEquippedGear  `xml:"EquippedGear"`
}

type ddoBuildEquippedGear struct {
	Name              string              `xml:"Name"`
	Helmet            *ddoBuildSlotItem   `xml:"Helmet"`
	Necklace          *ddoBuildSlotItem   `xml:"Necklace"`
	Trinket           *ddoBuildSlotItem   `xml:"Trinket"`
	Cloak             *ddoBuildSlotItem   `xml:"Cloak"`
	Belt              *ddoBuildSlotItem   `xml:"Belt"`
	Goggles           *ddoBuildSlotItem   `xml:"Goggles"`
	Gloves            *ddoBuildSlotItem   `xml:"Gloves"`
	Boots             *ddoBuildSlotItem   `xml:"Boots"`
	Bracers           *ddoBuildSlotItem   `xml:"Bracers"`
	Armor             *ddoBuildSlotItem   `xml:"Armor"`
	MainHand          *ddoBuildSlotItem   `xml:"MainHand"`
	OffHand           *ddoBuildSlotItem   `xml:"OffHand"`
	Ring1             *ddoBuildSlotItem   `xml:"Ring1"`
	Ring2             *ddoBuildSlotItem   `xml:"Ring2"`
	Personality       string              `xml:"Personality"`
	NumFiligrees      int                 `xml:"NumFiligrees"`
	WeaponFiligrees   []ddoBuildFiligree  `xml:"Filigree"`
	ArtifactFiligrees []ddoBuildFiligree  `xml:"ArtifactFiligree"`
}

type ddoBuildSlotItem struct {
	Name          string                `xml:"Name"`
	MinorArtifact *string               `xml:"MinorArtifact"`
	ItemAugments  []ddoBuildItemAugment `xml:"ItemAugment"`
}

type ddoBuildItemAugment struct {
	Type            string `xml:"Type"`
	SelectedAugment string `xml:"SelectedAugment"`
}

type ddoBuildFiligree struct {
	Name string `xml:"Name"`
}

type ddoBuildSlotSpec struct {
	DDOBuildTag   string
	GoGearsetSlot string
	ClipboardTag  string
}

var ddoBuildSlotSpecs = []ddoBuildSlotSpec{
	{DDOBuildTag: "Goggles", GoGearsetSlot: "Goggles", ClipboardTag: "Goggles"},
	{DDOBuildTag: "Helmet", GoGearsetSlot: "Helmet", ClipboardTag: "Helm"},
	{DDOBuildTag: "Necklace", GoGearsetSlot: "Necklace", ClipboardTag: "Necklace"},
	{DDOBuildTag: "Trinket", GoGearsetSlot: "Trinket", ClipboardTag: "Trinket"},
	{DDOBuildTag: "Armor", GoGearsetSlot: "Armor", ClipboardTag: "Armor"},
	{DDOBuildTag: "Cloak", GoGearsetSlot: "Cloak", ClipboardTag: "Cloak"},
	{DDOBuildTag: "Bracers", GoGearsetSlot: "Bracers", ClipboardTag: "Bracers"},
	{DDOBuildTag: "Belt", GoGearsetSlot: "Belt", ClipboardTag: "Belt"},
	{DDOBuildTag: "Ring1", GoGearsetSlot: "Ring_1", ClipboardTag: "Ring1"},
	{DDOBuildTag: "Boots", GoGearsetSlot: "Boots", ClipboardTag: "Boots"},
	{DDOBuildTag: "Gloves", GoGearsetSlot: "Gloves", ClipboardTag: "Gloves"},
	{DDOBuildTag: "Ring2", GoGearsetSlot: "Ring_2", ClipboardTag: "Ring2"},
	{DDOBuildTag: "MainHand", GoGearsetSlot: "Weapon1", ClipboardTag: "Weapon"},
	{DDOBuildTag: "OffHand", GoGearsetSlot: "Weapon2", ClipboardTag: "Offhand"},
}

func (eg *ddoBuildEquippedGear) slotItemByTag(tag string) *ddoBuildSlotItem {
	switch tag {
	case "Helmet":
		return eg.Helmet
	case "Necklace":
		return eg.Necklace
	case "Trinket":
		return eg.Trinket
	case "Cloak":
		return eg.Cloak
	case "Belt":
		return eg.Belt
	case "Goggles":
		return eg.Goggles
	case "Gloves":
		return eg.Gloves
	case "Boots":
		return eg.Boots
	case "Bracers":
		return eg.Bracers
	case "Armor":
		return eg.Armor
	case "MainHand":
		return eg.MainHand
	case "OffHand":
		return eg.OffHand
	case "Ring1":
		return eg.Ring1
	case "Ring2":
		return eg.Ring2
	default:
		return nil
	}
}

func isNonGameplayAugmentType(augType string) bool {
	trimmed := strings.TrimSpace(augType)
	if trimmed == "" {
		return true
	}
	lower := strings.ToLower(trimmed)
	if lower == "mythic" || lower == "deck curse" {
		return true
	}
	return strings.HasPrefix(lower, "reaper ")
}

type pastLifeEffectSpec struct {
	Stat      string
	BonusType string
	Value     float64
	MaxStacks int
}

var knownPastLifeBonusTable = map[string][]pastLifeEffectSpec{
	"Past Life: Barbarian":                              {{Stat: "hit points", BonusType: "Past Life", Value: 10, MaxStacks: 3}},
	"Past Life: Paladin":                                {{Stat: "healing amplification", BonusType: "Past Life", Value: 10, MaxStacks: 3}},
	"Past Life: Wizard":                                 {{Stat: "spell penetration", BonusType: "Past Life", Value: 2, MaxStacks: 3}},
	"Past Life: Favored Soul":                           {{Stat: "spell penetration", BonusType: "Past Life", Value: 1, MaxStacks: 3}, {Stat: "spell points", BonusType: "Past Life", Value: 20, MaxStacks: 3}},
	"Past Life: Sorcerer":                               {{Stat: "evocation spelldc", BonusType: "Past Life", Value: 1, MaxStacks: 3}, {Stat: "spell points", BonusType: "Past Life", Value: 20, MaxStacks: 3}},
	"Past Life: Cleric":                                 {{Stat: "conjuration spelldc", BonusType: "Past Life", Value: 1, MaxStacks: 3}},
	"Past Life: Warlock":                                {{Stat: "mrr", BonusType: "Past Life", Value: 3, MaxStacks: 3}},
	"Past Life: Purple Dragon Knight":                   {{Stat: "prr", BonusType: "Past Life", Value: 3, MaxStacks: 3}},
	"Past Life: Deep Gnome":                             {{Stat: "mrr", BonusType: "Past Life", Value: 3, MaxStacks: 3}},
	"Past Life: Shadar-Kai":                             {{Stat: "dodge", BonusType: "Past Life", Value: 1, MaxStacks: 3}},
	"Past Life: Divine Sphere: Ancient Blessings":       {{Stat: "healing amplification", BonusType: "Past Life", Value: 5, MaxStacks: 3}},
	"Past Life: Divine Sphere: Brace":                   {{Stat: "all saves", BonusType: "Past Life", Value: 1, MaxStacks: 3}},
	"Past Life: Divine Sphere: Power Over Life and Death": {{Stat: "all spellpower", BonusType: "Past Life", Value: 10, MaxStacks: 3}},
	"Past Life: Martial Sphere: Doublestrike":           {{Stat: "doublestrike", BonusType: "Past Life", Value: 3, MaxStacks: 3}},
	"Past Life: Martial Sphere: Fortification":          {{Stat: "fortification", BonusType: "Past Life", Value: 10, MaxStacks: 3}},
	"Past Life: Martial Sphere: Ancient Tactics":        {{Stat: "combat mastery", BonusType: "Past Life", Value: 3, MaxStacks: 3}},
	"Past Life: Primal Sphere: Doubleshot":              {{Stat: "doubleshot", BonusType: "Past Life", Value: 3, MaxStacks: 3}},
	"Inherent Physical Resistance":                      {{Stat: "prr", BonusType: "Inherent", Value: 1, MaxStacks: 4}},
	"Inherent Magical Resistance":                       {{Stat: "mrr", BonusType: "Inherent", Value: 1, MaxStacks: 4}},
	"Inherent Melee Power":                              {{Stat: "melee power", BonusType: "Inherent", Value: 1, MaxStacks: 4}},
	"Inherent Ranged Power":                             {{Stat: "ranged power", BonusType: "Inherent", Value: 1, MaxStacks: 4}},
	"Inherent Spell Power":                              {{Stat: "all spellpower", BonusType: "Inherent", Value: 1, MaxStacks: 4}},
}

func inferBaselinesFromSpecialFeats(feats []ddoBuildTrainedFeat) []BaselineBonus {
	counts := make(map[string]int)
	for _, f := range feats {
		name := strings.TrimSpace(f.FeatName)
		if name != "" {
			counts[name]++
		}
	}
	if len(counts) == 0 {
		return nil
	}

	type aggKey struct {
		Stat      string
		BonusType string
	}
	totals := make(map[aggKey]float64)
	sources := make(map[aggKey][]string)

	featNames := make([]string, 0, len(counts))
	for name := range counts {
		featNames = append(featNames, name)
	}
	sort.Strings(featNames)

	for _, name := range featNames {
		specs, ok := knownPastLifeBonusTable[name]
		if !ok {
			continue
		}
		rawCount := counts[name]
		for _, spec := range specs {
			stacks := rawCount
			if spec.MaxStacks > 0 && stacks > spec.MaxStacks {
				stacks = spec.MaxStacks
			}
			if stacks <= 0 {
				continue
			}
			k := aggKey{Stat: spec.Stat, BonusType: spec.BonusType}
			totals[k] += spec.Value * float64(stacks)
			sources[k] = append(sources[k], fmt.Sprintf("%s (x%d)", name, stacks))
		}
	}

	if len(totals) == 0 {
		return nil
	}
	keys := make([]aggKey, 0, len(totals))
	for k := range totals {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Stat != keys[j].Stat {
			return keys[i].Stat < keys[j].Stat
		}
		return keys[i].BonusType < keys[j].BonusType
	})
	out := make([]BaselineBonus, 0, len(keys))
	for _, k := range keys {
		out = append(out, BaselineBonus{
			Stat:      k.Stat,
			BonusType: k.BonusType,
			Value:     totals[k],
			Source:    strings.Join(sources[k], ", "),
		})
	}
	return out
}

func extractClasses(build ddoBuildEntry) ([]string, map[string]int, string) {
	counts := make(map[string]int)
	for _, lt := range build.LevelTraining {
		c := strings.TrimSpace(lt.Class)
		if c == "" || strings.EqualFold(c, "Unknown") || strings.EqualFold(c, "Epic") || strings.EqualFold(c, "Legendary") {
			continue
		}
		counts[c]++
	}
	if len(counts) > 0 {
		type cc struct {
			name  string
			count int
		}
		pairs := make([]cc, 0, len(counts))
		for n, cnt := range counts {
			pairs = append(pairs, cc{name: n, count: cnt})
		}
		sort.Slice(pairs, func(i, j int) bool {
			if pairs[i].count != pairs[j].count {
				return pairs[i].count > pairs[j].count
			}
			return pairs[i].name < pairs[j].name
		})
		names := make([]string, 0, len(pairs))
		parts := make([]string, 0, len(pairs))
		for _, p := range pairs {
			names = append(names, p.name)
			parts = append(parts, fmt.Sprintf("%d %s", p.count, p.name))
		}
		return names, counts, strings.Join(parts, " / ")
	}

	var fallback []string
	for _, c := range []string{build.Class1, build.Class2, build.Class3} {
		c = strings.TrimSpace(c)
		if c == "" || strings.EqualFold(c, "Unknown") {
			continue
		}
		fallback = append(fallback, c)
		counts[c] = counts[c] + 1
	}
	return fallback, counts, strings.Join(fallback, " / ")
}

func lookupCatalogItem(snap *CatalogSnapshot, name string) (models.XMLItem, bool) {
	if snap == nil || name == "" {
		return models.XMLItem{}, false
	}
	if idx, ok := snap.ItemsByName[name]; ok && idx >= 0 && idx < len(snap.Items) {
		return snap.Items[idx], true
	}
	if idx, ok := snap.ItemsByNameLower[strings.ToLower(strings.TrimSpace(name))]; ok && idx >= 0 && idx < len(snap.Items) {
		return snap.Items[idx], true
	}
	return models.XMLItem{}, false
}

func inferBuildProfile(
	snap *CatalogSnapshot,
	race string,
	classNames []string,
	classCounts map[string]int,
	equipped map[string]string,
) (
	buildType string,
	weaponStyle string,
	offhandStyle string,
	armorRestrictions []string,
	maxASF *int,
	requireCentered bool,
	runearmUse bool,
	notes []string,
) {
	buildType = "Melee"
	weaponStyle = "Two Weapon Fighting"
	offhandStyle = "None"

	primaryClass := ""
	if len(classNames) > 0 {
		primaryClass = classNames[0]
	}

	raceLower := strings.ToLower(strings.TrimSpace(race))
	if raceLower == "warforged" || raceLower == "bladeforged" {
		armorRestrictions = []string{"Docent"}
		notes = append(notes, fmt.Sprintf("Race '%s' forces Docent armor.", race))
	}

	monkLevels := classCounts["Monk"] + classCounts["Sacred Fist"] + classCounts["Monk - Dragon Disciple"] + classCounts["Paladin - Sacred Fist"]
	if strings.EqualFold(primaryClass, "Monk") || strings.EqualFold(primaryClass, "Monk - Dragon Disciple") || strings.EqualFold(primaryClass, "Paladin - Sacred Fist") || monkLevels >= 6 {
		requireCentered = true
		if len(armorRestrictions) == 0 {
			armorRestrictions = []string{"Cloth"}
		}
		notes = append(notes, "Monk centering enabled (Cloth robes + no shields).")
	}

	if classCounts["Artificer"] >= 2 {
		runearmUse = true
	}

	arcaneClasses := map[string]bool{
		"Wizard": true, "Sorcerer": true, "Sorcerer - Wild Mage": true,
		"Warlock": true, "Warlock - Acolyte of the Skin": true,
		"Alchemist": true, "Bard": true, "Bard - Stormsinger": true,
	}
	casterClasses := map[string]bool{
		"Wizard": true, "Sorcerer": true, "Sorcerer - Wild Mage": true,
		"Warlock": true, "Warlock - Acolyte of the Skin": true,
		"Alchemist": true, "Cleric": true, "Cleric - Dark Apostate": true,
		"Favored Soul": true, "Druid": true, "Druid - Blight Caster": true,
	}
	if casterClasses[primaryClass] {
		buildType = "Caster"
		weaponStyle = "Stick and Orb"
	}
	if arcaneClasses[primaryClass] {
		zero := 0
		maxASF = &zero
		notes = append(notes, fmt.Sprintf("%s primary class suggests 0%% combined Arcane Spell Failure.", primaryClass))
	}

	w1Item, hasW1 := lookupCatalogItem(snap, equipped["Weapon1"])
	w2Item, hasW2 := lookupCatalogItem(snap, equipped["Weapon2"])
	armorItem, hasArmor := lookupCatalogItem(snap, equipped["Armor"])

	if hasArmor && len(armorRestrictions) == 0 && strings.TrimSpace(armorItem.Armor) != "" {
		armorRestrictions = []string{strings.TrimSpace(armorItem.Armor)}
	}

	if hasW2 {
		w2Lower := strings.ToLower(strings.TrimSpace(w2Item.Weapon))
		if w2Lower == "rune arm" || w2Lower == "runearm" {
			runearmUse = true
			if buildType == "Caster" {
				weaponStyle = "Stick and Runearm"
			} else {
				offhandStyle = "Runearm"
			}
		} else if w2Lower == "orb" {
			if buildType == "Caster" {
				weaponStyle = "Stick and Orb"
			} else {
				weaponStyle = "Single Weapon Fighting"
				offhandStyle = "Orb"
			}
		} else if w2Lower == "buckler" {
			weaponStyle = "Single Weapon Fighting"
			offhandStyle = "Buckler"
		} else if strings.Contains(w2Lower, "shield") {
			if buildType != "Caster" {
				weaponStyle = "Sword and Board"
			}
			offhandStyle = "Shield"
		}
	}

	if hasW1 {
		w1Lower := strings.ToLower(strings.TrimSpace(w1Item.Weapon))
		switch {
		case w1Lower == "handwraps":
			buildType = "Melee"
			weaponStyle = "Two Weapon Fighting"
		case w1Lower == "great sword" || w1Lower == "falchion" || w1Lower == "great axe" || w1Lower == "maul" || w1Lower == "quarterstaff" || w1Lower == "great club":
			if buildType != "Caster" {
				buildType = "Melee"
			}
			weaponStyle = "Two Handed Fighting"
		case w1Lower == "longbow" || w1Lower == "shortbow":
			buildType = "Ranged"
			weaponStyle = "Bow"
		case w1Lower == "repeating light crossbow" || w1Lower == "repeating heavy crossbow":
			buildType = "Ranged"
			weaponStyle = "Repeating Crossbow"
		case w1Lower == "great crossbow":
			buildType = "Ranged"
			weaponStyle = "Great Crossbow"
		case strings.Contains(w1Lower, "throwing") || w1Lower == "shuriken" || w1Lower == "dart":
			buildType = "Ranged"
			if w1Lower == "shuriken" {
				weaponStyle = "Shuriken"
			} else {
				weaponStyle = "Thrown"
			}
		case buildType == "Melee" && hasW2 && !strings.Contains(strings.ToLower(w2Item.Weapon), "shield") && !strings.EqualFold(w2Item.Weapon, "Orb") && !strings.Contains(strings.ToLower(w2Item.Weapon), "rune"):
			weaponStyle = "Two Weapon Fighting"
		case buildType == "Caster" && hasW2 && !strings.Contains(strings.ToLower(w2Item.Weapon), "shield") && !strings.EqualFold(w2Item.Weapon, "Orb") && !strings.Contains(strings.ToLower(w2Item.Weapon), "rune"):
			weaponStyle = "Dual Caster"
		}
	}
	return
}

func appendDDOBuildAugment(augMap map[string]interface{}, slot, augType, augName string) {
	augType = strings.TrimSpace(augType)
	augName = strings.TrimSpace(augName)
	if augType == "" || augName == "" {
		return
	}
	byColor, ok := augMap[slot].(map[string]interface{})
	if !ok {
		byColor = make(map[string]interface{})
		augMap[slot] = byColor
	}
	existing, exists := byColor[augType]
	if !exists {
		byColor[augType] = augName
		return
	}
	switch v := existing.(type) {
	case string:
		byColor[augType] = []string{v, augName}
	case []string:
		byColor[augType] = append(v, augName)
	}
}

// PickDDOBuildFile opens a native OS file dialog to select a .DDOBuild file and inspects it.
func (a *App) PickDDOBuildFile() DDOBuildInspection {
	if a.ctx == nil {
		return DDOBuildInspection{Success: false, ErrorMessage: "application window is not ready"}
	}
	path, err := wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: "Select DDOBuilderV2 File (.DDOBuild)",
		Filters: []wailsRuntime.FileFilter{
			{DisplayName: "DDOBuilder Files (*.DDOBuild, *.xml)", Pattern: "*.DDOBuild;*.ddobuild;*.xml"},
		},
	})
	if err != nil {
		return DDOBuildInspection{Success: false, ErrorMessage: "could not open file dialog: " + err.Error()}
	}
	if strings.TrimSpace(path) == "" {
		return DDOBuildInspection{Success: false}
	}
	return a.InspectDDOBuildFile(path)
}

// InspectDDOBuildFile reads and inspects a .DDOBuild file on disk.
func (a *App) InspectDDOBuildFile(path string) DDOBuildInspection {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return DDOBuildInspection{Success: false, ErrorMessage: "No file path provided."}
	}
	raw, err := os.ReadFile(clean)
	if err != nil {
		return DDOBuildInspection{Success: false, ErrorMessage: fmt.Sprintf("Failed to read %s: %v", clean, err)}
	}
	res := a.InspectDDOBuildContent(filepath.Base(clean), string(raw))
	res.FilePath = clean
	return res
}

// InspectDDOBuildContent parses a DDOBuilderV2 XML document and extracts all gearsets, profiles, and suggested past-life baselines.
func (a *App) InspectDDOBuildContent(filename, content string) DDOBuildInspection {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return DDOBuildInspection{Success: false, FileName: filename, ErrorMessage: "The .DDOBuild file is empty."}
	}

	var doc ddoBuildDoc
	dec := xml.NewDecoder(strings.NewReader(trimmed))
	if err := dec.Decode(&doc); err != nil || doc.Character == nil {
		errMsg := "invalid XML"
		if err != nil {
			errMsg = err.Error()
		} else {
			errMsg = "missing <Character> root element"
		}
		return DDOBuildInspection{
			Success:      false,
			FileName:     filename,
			ErrorMessage: fmt.Sprintf("Could not parse .DDOBuild file: %s", errMsg),
		}
	}

	snap := a.catalog.Load()
	charFeats := append([]ddoBuildTrainedFeat(nil), doc.Character.SpecialFeats.TrainedFeats...)

	var entries []DDOBuildGearEntry
	var globalWarnings []string
	clampedAny := false
	seenUnmatched := make(map[string]bool)

	for lIdx, life := range doc.Character.Lives {
		lifeName := strings.TrimSpace(life.Name)
		race := strings.TrimSpace(life.Race)
		alignment := strings.TrimSpace(life.Alignment)

		for bIdx, bld := range life.Builds {
			if len(bld.EquippedGear) == 0 {
				continue
			}
			classNames, classCounts, classSummary := extractClasses(bld)
			rawLevel := bld.Level
			clampedLevel := rawLevel
			if clampedLevel <= 0 {
				clampedLevel = 36
			} else if clampedLevel > 36 {
				clampedLevel = 36
				clampedAny = true
			}
			activeGearName := strings.TrimSpace(bld.ActiveGear)

			for _, eg := range bld.EquippedGear {
				equipped := make(map[string]string)
				augments := make(map[string]interface{})
				var unmatched []string
				matchedCount := 0
				minorSlot := ""
				minorFils := 5

				for _, spec := range ddoBuildSlotSpecs {
					si := eg.slotItemByTag(spec.DDOBuildTag)
					if si == nil {
						continue
					}
					itemName := strings.TrimSpace(si.Name)
					if itemName == "" {
						continue
					}
					equipped[spec.GoGearsetSlot] = itemName
					catItem, found := lookupCatalogItem(snap, itemName)
					if found {
						matchedCount++
						if catItem.MinorArtifact != nil {
							if spec.GoGearsetSlot == "Ring_1" || spec.GoGearsetSlot == "Ring_2" {
								minorSlot = "Ring"
							} else {
								minorSlot = spec.GoGearsetSlot
							}
							if catItem.MinLevel >= 33 {
								minorFils = 5
							} else if catItem.MinLevel >= 29 {
								minorFils = 3
							} else if catItem.MinLevel >= 20 {
								minorFils = 1
							}
						}
					} else {
						unmatched = append(unmatched, itemName)
						if !seenUnmatched[itemName] {
							seenUnmatched[itemName] = true
						}
					}
					for _, ia := range si.ItemAugments {
						if isNonGameplayAugmentType(ia.Type) {
							continue
						}
						if strings.TrimSpace(ia.SelectedAugment) != "" {
							appendDDOBuildAugment(augments, spec.GoGearsetSlot, ia.Type, ia.SelectedAugment)
						}
					}
				}

				wFils := make([]string, 0, len(eg.WeaponFiligrees))
				for _, f := range eg.WeaponFiligrees {
					if fn := strings.TrimSpace(f.Name); fn != "" {
						wFils = append(wFils, fn)
					}
				}
				aFils := make([]string, 0, len(eg.ArtifactFiligrees))
				for _, f := range eg.ArtifactFiligrees {
					if fn := strings.TrimSpace(f.Name); fn != "" {
						aFils = append(aFils, fn)
					}
				}
				filMap := map[string][]string{
					"weapon":   wFils,
					"artifact": aFils,
				}
				if len(aFils) > minorFils {
					minorFils = len(aFils)
				}

				gearName := strings.TrimSpace(eg.Name)
				if gearName == "" {
					gearName = "Standard"
				}
				bType, wStyle, oStyle, armorRestr, maxASF, reqCentered, runearm, profNotes := inferBuildProfile(
					snap, race, classNames, classCounts, equipped,
				)

				entries = append(entries, DDOBuildGearEntry{
					LifeIndex:                  lIdx,
					LifeName:                   lifeName,
					Race:                       race,
					Alignment:                  alignment,
					BuildIndex:                 bIdx,
					Level:                      rawLevel,
					ClampedLevel:               clampedLevel,
					Classes:                    classNames,
					ClassSummary:               classSummary,
					GearsetName:                gearName,
					IsActiveGear:               activeGearName != "" && strings.EqualFold(gearName, activeGearName),
					Equipped:                   equipped,
					Augments:                   augments,
					Filigrees:                  filMap,
					SlotCount:                  len(equipped),
					MatchedCatalogCount:        matchedCount,
					UnmatchedItems:             unmatched,
					MinorArtifactSlot:          minorSlot,
					MinorArtifactFiligreeSlots: minorFils,
					InferredBuildType:          bType,
					InferredWeaponStyle:        wStyle,
					InferredOffhandStyle:       oStyle,
					InferredArmorRestrictions:  armorRestr,
					InferredMaxASF:             maxASF,
					InferredRequireCentered:    reqCentered,
					InferredRunearmUse:         runearm,
					InferredNotes:              profNotes,
				})
			}
		}
		if len(life.SpecialFeats.TrainedFeats) > 0 {
			charFeats = append(charFeats, life.SpecialFeats.TrainedFeats...)
		}
	}

	if len(entries) == 0 {
		return DDOBuildInspection{
			Success:      false,
			FileName:     filename,
			ErrorMessage: "No <EquippedGear> snapshots were found inside this .DDOBuild file.",
		}
	}

	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Level != entries[j].Level {
			return entries[i].Level > entries[j].Level
		}
		if entries[i].IsActiveGear != entries[j].IsActiveGear {
			return entries[i].IsActiveGear
		}
		if entries[i].BuildIndex != entries[j].BuildIndex {
			return entries[i].BuildIndex > entries[j].BuildIndex
		}
		return entries[i].GearsetName < entries[j].GearsetName
	})

	if clampedAny {
		globalWarnings = append(globalWarnings, "Build level exceeds goGearset cap (ML 36); imported target level will be clamped to 36.")
	}
	if len(seenUnmatched) > 0 && snap != nil {
		globalWarnings = append(globalWarnings, fmt.Sprintf("%d item name(s) in this file did not match the loaded catalog.", len(seenUnmatched)))
	}

	return DDOBuildInspection{
		Success:            true,
		FileName:           filename,
		Builds:             entries,
		DefaultIndex:       0,
		SuggestedBaselines: inferBaselinesFromSpecialFeats(charFeats),
		Warnings:           globalWarnings,
	}
}

func resolveExportGear(payload OptimizationPayload, result ResultPayload) (
	equipped map[string]string,
	augmentsBySlot map[string][]AugmentAssignment,
	filigrees map[string][]string,
) {
	equipped = make(map[string]string)
	augmentsBySlot = make(map[string][]AugmentAssignment)
	filigrees = map[string][]string{
		"weapon":   append([]string(nil), payload.PreFilledFiligrees["weapon"]...),
		"artifact": append([]string(nil), payload.PreFilledFiligrees["artifact"]...),
	}

	if result.Success && len(result.Slots) > 0 {
		for slot, rawDetail := range result.Slots {
			detailMap, ok := rawDetail.(map[string]interface{})
			if !ok {
				continue
			}
			if itemMap, ok := detailMap["item"].(map[string]interface{}); ok {
				if name, ok := itemMap["name"].(string); ok && strings.TrimSpace(name) != "" {
					equipped[slot] = strings.TrimSpace(name)
				}
			}
			if augSlice, ok := detailMap["augments"].([]interface{}); ok {
				for _, rawAug := range augSlice {
					augMap, ok := rawAug.(map[string]interface{})
					if !ok {
						continue
					}
					c, _ := augMap["color"].(string)
					n, _ := augMap["name"].(string)
					if strings.TrimSpace(n) != "" {
						augmentsBySlot[slot] = append(augmentsBySlot[slot], AugmentAssignment{
							Color: strings.TrimSpace(c),
							Name:  strings.TrimSpace(n),
						})
					}
				}
			}
		}
		if len(result.Filigrees) > 0 {
			if len(result.Filigrees["weapon"]) > 0 {
				filigrees["weapon"] = append([]string(nil), result.Filigrees["weapon"]...)
			}
			if len(result.Filigrees["artifact"]) > 0 {
				filigrees["artifact"] = append([]string(nil), result.Filigrees["artifact"]...)
			}
		}
	}

	for slot, name := range payload.PreEquipped {
		if equipped[slot] == "" && strings.TrimSpace(name) != "" {
			equipped[slot] = strings.TrimSpace(name)
		}
	}
	if len(augmentsBySlot) == 0 && len(payload.PreFilledAugments) > 0 {
		for slot, rawEntry := range payload.PreFilledAugments {
			if m, ok := rawEntry.(map[string]interface{}); ok {
				colors := make([]string, 0, len(m))
				for c := range m {
					colors = append(colors, c)
				}
				sort.Strings(colors)
				for _, c := range colors {
					switch v := m[c].(type) {
					case string:
						if strings.TrimSpace(v) != "" {
							augmentsBySlot[slot] = append(augmentsBySlot[slot], AugmentAssignment{Color: c, Name: strings.TrimSpace(v)})
						}
					case []interface{}:
						for _, elem := range v {
							if s, ok := elem.(string); ok && strings.TrimSpace(s) != "" {
								augmentsBySlot[slot] = append(augmentsBySlot[slot], AugmentAssignment{Color: c, Name: strings.TrimSpace(s)})
							}
						}
					case []string:
						for _, s := range v {
							if strings.TrimSpace(s) != "" {
								augmentsBySlot[slot] = append(augmentsBySlot[slot], AugmentAssignment{Color: c, Name: strings.TrimSpace(s)})
							}
						}
					}
				}
			}
		}
	}
	return equipped, augmentsBySlot, filigrees
}

func orderAugmentsForItem(snap *CatalogSnapshot, itemName string, augs []AugmentAssignment) []AugmentAssignment {
	if snap == nil || len(augs) <= 1 {
		return augs
	}
	idx, ok := snap.ItemsByName[itemName]
	if !ok {
		idx, ok = snap.ItemsByNameLower[strings.ToLower(itemName)]
	}
	if !ok || idx < 0 || idx >= len(snap.Items) {
		return augs
	}
	slotOrder := snap.Items[idx].ItemAugments
	if len(slotOrder) == 0 {
		return augs
	}
	used := make([]bool, len(augs))
	ordered := make([]AugmentAssignment, 0, len(augs))
	for _, slotAug := range slotOrder {
		slotType := strings.TrimSpace(slotAug.Type)
		for i, aug := range augs {
			if used[i] {
				continue
			}
			if strings.EqualFold(aug.Color, slotType) {
				used[i] = true
				ordered = append(ordered, aug)
				break
			}
		}
	}
	for i, aug := range augs {
		if !used[i] {
			ordered = append(ordered, aug)
		}
	}
	return ordered
}

var augLevelsRe = regexp.MustCompile(`(?s)<Levels[^>]*>\s*([^<]*)\s*</Levels>`)

func resolveAugmentLevelAndIndex(snap *CatalogSnapshot, augName string, maxLevel int) (level int, index int) {
	if snap == nil {
		return 0, 0
	}
	idx, ok := snap.AugmentsByName[augName]
	if !ok || idx < 0 || idx >= len(snap.Augments) {
		return 0, 0
	}
	aug := snap.Augments[idx]
	if !strings.Contains(aug.RawXML, "<ChooseLevel") {
		return aug.MinLevel, 0
	}
	m := augLevelsRe.FindStringSubmatch(aug.RawXML)
	if len(m) < 2 {
		return aug.MinLevel, 0
	}
	fields := strings.Fields(m[1])
	bestIdx := 0
	bestLvl := 0
	for i, f := range fields {
		lv, err := strconv.Atoi(f)
		if err != nil {
			continue
		}
		if maxLevel <= 0 || lv <= maxLevel {
			if lv >= bestLvl {
				bestLvl = lv
				bestIdx = i
			}
		}
	}
	return bestLvl, bestIdx
}

func clipboardAugmentText(snap *CatalogSnapshot, augName string, maxLevel int) string {
	if snap != nil {
		if idx, ok := snap.AugmentsByName[augName]; ok && idx >= 0 && idx < len(snap.Augments) {
			aug := snap.Augments[idx]
			for _, line := range strings.Split(aug.Description, "\n") {
				trimmed := strings.TrimSpace(line)
				if trimmed != "" {
					ml, _ := resolveAugmentLevelAndIndex(snap, augName, maxLevel)
					if ml <= 0 {
						ml = 1
					}
					return fmt.Sprintf("%s (ML %d)", trimmed, ml)
				}
			}
		}
	}
	return fmt.Sprintf("%s (ML 30)", augName)
}

// ExportDDOBuildClipboard formats the current/solved gearset using exact prefixes parsed by
// Maetrim's EquippedGear::ProcessClipboardLine and ApplyClipboardItemAugment.
func (a *App) ExportDDOBuildClipboard(payload OptimizationPayload, result ResultPayload) string {
	snap := a.catalog.Load()
	equipped, augmentsBySlot, _ := resolveExportGear(payload, result)
	var lines []string
	for _, spec := range ddoBuildSlotSpecs {
		itemName := equipped[spec.GoGearsetSlot]
		if itemName == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s: %s", spec.ClipboardTag, itemName))
		orderedAugs := orderAugmentsForItem(snap, itemName, augmentsBySlot[spec.GoGearsetSlot])
		for _, aug := range orderedAugs {
			color := strings.TrimSpace(aug.Color)
			if color == "" {
				color = "Colorless"
			}
			// EquippedGear::ProcessClipboardLine splits at the first ':', so strip ':' from slot labels.
			color = strings.ReplaceAll(color, ":", " -")
			lines = append(lines, fmt.Sprintf(" - %s: %s", color, clipboardAugmentText(snap, aug.Name, payload.MaxLevel)))
		}
	}
	return strings.Join(lines, "\n")
}

var itemAugmentBlockRe = regexp.MustCompile(`(?s)<ItemAugment>.*?</ItemAugment>`)
var itemAugmentTypeRe = regexp.MustCompile(`<Type>\s*([^<]*)\s*</Type>`)
var noAutoUpdateRe = regexp.MustCompile(`\s*<NoAutoUpdate\s*/>`)

func patchSlotItemXML(slotTag string, catItem models.XMLItem, itemName string, augs []AugmentAssignment, snap *CatalogSnapshot, maxLevel int) string {
	esc := html.EscapeString
	if strings.TrimSpace(catItem.RawXML) == "" {
		var buf strings.Builder
		fmt.Fprintf(&buf, "          <%s>\n", slotTag)
		fmt.Fprintf(&buf, "            <Name>%s</Name>\n", esc(itemName))
		for _, aug := range augs {
			c := aug.Color
			if c == "" {
				c = "Colorless"
			}
			_, lvlIdx := resolveAugmentLevelAndIndex(snap, aug.Name, maxLevel)
			fmt.Fprintf(&buf, "            <ItemAugment>\n")
			fmt.Fprintf(&buf, "              <Type>%s</Type>\n", esc(c))
			fmt.Fprintf(&buf, "              <SelectedAugment>%s</SelectedAugment>\n", esc(aug.Name))
			fmt.Fprintf(&buf, "              <SelectedLevelIndex>%d</SelectedLevelIndex>\n", lvlIdx)
			fmt.Fprintf(&buf, "            </ItemAugment>\n")
		}
		fmt.Fprintf(&buf, "          </%s>", slotTag)
		return buf.String()
	}

	used := make([]bool, len(augs))
	patchedInner := itemAugmentBlockRe.ReplaceAllStringFunc(catItem.RawXML, func(block string) string {
		m := itemAugmentTypeRe.FindStringSubmatch(block)
		if len(m) < 2 {
			return block
		}
		slotType := strings.TrimSpace(m[1])
		for idx, aug := range augs {
			if used[idx] {
				continue
			}
			if strings.EqualFold(aug.Color, slotType) || aug.Color == "" {
				used[idx] = true
				_, lvlIdx := resolveAugmentLevelAndIndex(snap, aug.Name, maxLevel)
				insertion := fmt.Sprintf("\n              <SelectedAugment>%s</SelectedAugment>\n              <SelectedLevelIndex>%d</SelectedLevelIndex>", esc(aug.Name), lvlIdx)
				if strings.Contains(block, "</ItemAugment>") {
					return strings.Replace(block, "</ItemAugment>", insertion+"\n            </ItemAugment>", 1)
				}
			}
		}
		return block
	})

	patchedInner = noAutoUpdateRe.ReplaceAllString(patchedInner, "")
	trimmedInner := strings.TrimSpace(patchedInner)
	// models.XMLItem.RawXML (`xml:",innerxml"`) already strips outer <Item>; guard in case raw XML carries one.
	if strings.HasPrefix(trimmedInner, "<Item>") && strings.HasSuffix(trimmedInner, "</Item>") {
		trimmedInner = strings.TrimSuffix(strings.TrimPrefix(trimmedInner, "<Item>"), "</Item>")
	}

	// Append any unmatched augments (e.g. granted by inline slots) so nothing is lost on round-trip.
	var extraBuf strings.Builder
	for idx, aug := range augs {
		if used[idx] {
			continue
		}
		c := aug.Color
		if c == "" {
			c = "Colorless"
		}
		_, lvlIdx := resolveAugmentLevelAndIndex(snap, aug.Name, maxLevel)
		fmt.Fprintf(&extraBuf, "\n            <ItemAugment>\n              <Type>%s</Type>\n              <SelectedAugment>%s</SelectedAugment>\n              <SelectedLevelIndex>%d</SelectedLevelIndex>\n            </ItemAugment>", esc(c), esc(aug.Name), lvlIdx)
	}

	return fmt.Sprintf("          <%s>\n            %s%s\n          </%s>", slotTag, strings.TrimSpace(trimmedInner), extraBuf.String(), slotTag)
}

func buildEquippedGearXML(snap *CatalogSnapshot, payload OptimizationPayload, result ResultPayload, gearsetName string) (string, int, []string) {
	equipped, augmentsBySlot, filigrees := resolveExportGear(payload, result)
	if strings.TrimSpace(gearsetName) == "" {
		gearsetName = strings.TrimSpace(payload.GearsetName)
	}
	if gearsetName == "" {
		gearsetName = "goGearset Export"
	}

	var warnings []string
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "        <EquippedGear>\n")
	fmt.Fprintf(&buf, "          <Name>%s</Name>\n", html.EscapeString(gearsetName))

	slotOrder := []ddoBuildSlotSpec{
		{DDOBuildTag: "Helmet", GoGearsetSlot: "Helmet"},
		{DDOBuildTag: "Necklace", GoGearsetSlot: "Necklace"},
		{DDOBuildTag: "Trinket", GoGearsetSlot: "Trinket"},
		{DDOBuildTag: "Cloak", GoGearsetSlot: "Cloak"},
		{DDOBuildTag: "Belt", GoGearsetSlot: "Belt"},
		{DDOBuildTag: "Goggles", GoGearsetSlot: "Goggles"},
		{DDOBuildTag: "Gloves", GoGearsetSlot: "Gloves"},
		{DDOBuildTag: "Boots", GoGearsetSlot: "Boots"},
		{DDOBuildTag: "Bracers", GoGearsetSlot: "Bracers"},
		{DDOBuildTag: "Armor", GoGearsetSlot: "Armor"},
		{DDOBuildTag: "MainHand", GoGearsetSlot: "Weapon1"},
		{DDOBuildTag: "OffHand", GoGearsetSlot: "Weapon2"},
		{DDOBuildTag: "Ring1", GoGearsetSlot: "Ring_1"},
		{DDOBuildTag: "Ring2", GoGearsetSlot: "Ring_2"},
	}

	for _, spec := range slotOrder {
		itemName := equipped[spec.GoGearsetSlot]
		if itemName == "" {
			continue
		}
		catItem, found := lookupCatalogItem(snap, itemName)
		if !found && snap != nil {
			warnings = append(warnings, fmt.Sprintf("%s (%s) not found in loaded catalog; wrote minimal XML node.", spec.GoGearsetSlot, itemName))
		}
		buf.WriteString(patchSlotItemXML(spec.DDOBuildTag, catItem, itemName, augmentsBySlot[spec.GoGearsetSlot], snap, payload.MaxLevel))
		buf.WriteByte('\n')
	}

	wFils := filigrees["weapon"]
	if len(wFils) > 0 {
		fmt.Fprintf(&buf, "          <NumFiligrees>%d</NumFiligrees>\n", len(wFils))
		for _, f := range wFils {
			if strings.TrimSpace(f) == "" {
				continue
			}
			fmt.Fprintf(&buf, "          <Filigree>\n            <Name>%s</Name>\n            <Rare/>\n          </Filigree>\n", html.EscapeString(strings.TrimSpace(f)))
		}
	}
	for _, f := range filigrees["artifact"] {
		if strings.TrimSpace(f) == "" {
			continue
		}
		fmt.Fprintf(&buf, "          <ArtifactFiligree>\n            <Name>%s</Name>\n            <Rare/>\n          </ArtifactFiligree>\n", html.EscapeString(strings.TrimSpace(f)))
	}
	buf.WriteString("        </EquippedGear>")
	return buf.String(), len(equipped), warnings
}

var buildLevelTagRe = regexp.MustCompile(`<Level>\s*(\d+)\s*</Level>`)

func patchDDOBuildXML(sourceXML string, equippedGearXML string) (string, error) {
	if _, err := xml.NewDecoder(strings.NewReader(sourceXML)).Token(); err != nil {
		return "", fmt.Errorf("source .DDOBuild is invalid XML: %w", err)
	}
	// Locate all top-level <Build ...>...</Build> spans and pick the highest-level build.
	type span struct {
		start int
		end   int
		level int
	}
	var builds []span
	searchFrom := 0
	for {
		relStart := strings.Index(sourceXML[searchFrom:], "<Build")
		if relStart < 0 {
			break
		}
		absStart := searchFrom + relStart
		nextCharIdx := absStart + len("<Build")
		if nextCharIdx < len(sourceXML) {
			ch := sourceXML[nextCharIdx]
			if ch != '>' && ch != ' ' && ch != '\t' && ch != '\r' && ch != '\n' {
				searchFrom = nextCharIdx
				continue
			}
		}
		relClose := strings.Index(sourceXML[absStart:], "</Build>")
		if relClose < 0 {
			break
		}
		absClose := absStart + relClose
		lvl := 0
		if m := buildLevelTagRe.FindStringSubmatch(sourceXML[absStart:absClose]); len(m) == 2 {
			lvl, _ = strconv.Atoi(m[1])
		}
		builds = append(builds, span{start: absStart, end: absClose, level: lvl})
		searchFrom = absClose + len("</Build>")
	}
	if len(builds) == 0 {
		return "", fmt.Errorf("no <Build>...</Build> section found in source .DDOBuild")
	}

	best := builds[0]
	for _, b := range builds[1:] {
		if b.level >= best.level {
			best = b
		}
	}

	insertAt := best.end
	if lastGearEnd := strings.LastIndex(sourceXML[best.start:best.end], "</EquippedGear>"); lastGearEnd >= 0 {
		insertAt = best.start + lastGearEnd + len("</EquippedGear>")
	}
	patched := sourceXML[:insertAt] + "\n" + equippedGearXML + sourceXML[insertAt:]

	var check ddoBuildDoc
	if err := xml.NewDecoder(strings.NewReader(patched)).Decode(&check); err != nil {
		return "", fmt.Errorf("patched XML failed validation: %w", err)
	}
	return patched, nil
}

// WriteDDOBuildXMLToPath writes either a patched copy of sourceDDOBuildPath or a standalone <EquippedGear> XML file.
// Refuses in-place overwrites of sourceDDOBuildPath.
func (a *App) WriteDDOBuildXMLToPath(outPath string, payload OptimizationPayload, result ResultPayload, gearsetName string, sourceDDOBuildPath string) DDOBuildExportResult {
	target := strings.TrimSpace(outPath)
	if target == "" {
		return DDOBuildExportResult{Success: false, ErrorMessage: "No destination path provided."}
	}
	source := strings.TrimSpace(sourceDDOBuildPath)
	if source != "" {
		absOut, errOut := filepath.Abs(target)
		absSrc, errSrc := filepath.Abs(source)
		if errOut == nil && errSrc == nil && strings.EqualFold(absOut, absSrc) {
			return DDOBuildExportResult{
				Success:      false,
				ErrorMessage: "Refusing to overwrite the original .DDOBuild file in place; save to a new copy instead.",
			}
		}
	}

	snap := a.catalog.Load()
	gearXML, slotCount, warnings := buildEquippedGearXML(snap, payload, result, gearsetName)
	if slotCount == 0 {
		return DDOBuildExportResult{
			Success:      false,
			ErrorMessage: "No equipped or solved items are present to export.",
		}
	}

	var outputContent string
	if source != "" {
		srcBytes, err := os.ReadFile(source)
		if err != nil {
			return DDOBuildExportResult{Success: false, ErrorMessage: fmt.Sprintf("Failed to read source .DDOBuild: %v", err)}
		}
		patched, err := patchDDOBuildXML(string(srcBytes), gearXML)
		if err != nil {
			return DDOBuildExportResult{Success: false, ErrorMessage: err.Error()}
		}
		outputContent = patched
	} else {
		outputContent = gearXML + "\n"
	}

	if err := os.WriteFile(target, []byte(outputContent), 0644); err != nil {
		return DDOBuildExportResult{Success: false, ErrorMessage: fmt.Sprintf("Failed to write export file: %v", err)}
	}
	return DDOBuildExportResult{
		Success:   true,
		FilePath:  target,
		SlotCount: slotCount,
		Warnings:  warnings,
	}
}

// SaveDDOBuildXML prompts the user with a Save dialog and writes a standalone <EquippedGear> XML or a
// non-destructive patched copy of sourceDDOBuildPath.
func (a *App) SaveDDOBuildXML(payload OptimizationPayload, result ResultPayload, gearsetName string, sourceDDOBuildPath string) DDOBuildExportResult {
	if a.ctx == nil {
		return DDOBuildExportResult{Success: false, ErrorMessage: "application window is not ready"}
	}
	source := strings.TrimSpace(sourceDDOBuildPath)
	defaultName := "goGearset_gearset.xml"
	filters := []wailsRuntime.FileFilter{
		{DisplayName: "XML Files (*.xml)", Pattern: "*.xml"},
	}
	title := "Save Standalone EquippedGear XML"
	if source != "" {
		base := filepath.Base(source)
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		if ext == "" {
			ext = ".DDOBuild"
		}
		defaultName = stem + "_geared" + ext
		title = "Save Patched .DDOBuild Copy"
		filters = []wailsRuntime.FileFilter{
			{DisplayName: "DDOBuilder Files (*.DDOBuild)", Pattern: "*.DDOBuild;*.ddobuild"},
		}
	} else if nm := strings.TrimSpace(gearsetName); nm != "" {
		defaultName = strings.ReplaceAll(nm, " ", "_") + "_gearset.xml"
	}

	outPath, err := wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{
		Title:           title,
		DefaultFilename: defaultName,
		Filters:         filters,
	})
	if err != nil {
		return DDOBuildExportResult{Success: false, ErrorMessage: "could not open save dialog: " + err.Error()}
	}
	if strings.TrimSpace(outPath) == "" {
		return DDOBuildExportResult{Success: false}
	}
	return a.WriteDDOBuildXMLToPath(outPath, payload, result, gearsetName, source)
}
