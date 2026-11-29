package main

import (
	"fmt"
	"strings"
	"testing"
)

func intPtr(v int) *int { return &v }

func TestEncodeDecodeShareCode_FullRoundTripAndCompactness(t *testing.T) {
	app := NewApp()
	owned := make([]string, 3000)
	for i := range owned {
		owned[i] = fmt.Sprintf("Personal Vault Item #%d", i)
	}

	orig := OptimizationPayload{
		GearsetName:                "Endgame Handwraps Monk",
		MaxLevel:                   34,
		BuildType:                  "Melee",
		WeaponStyle:                "Two Weapon Fighting",
		ArmorRestriction:           "Cloth",
		ArmorRestrictions:          []string{"Cloth"},
		MaxASF:                     intPtr(0),
		MinMaxDex:                  intPtr(28),
		RequireCentered:            true,
		ReservedMinorArtifactSlot:  "Ring",
		MinorArtifactFiligreeSlots: 4,
		RaidItemLimit:              3,
		OwnedItemNames:             owned,
		OwnedPreferenceMode:        "prefer",
		UnownedItemPenalty:         0.35,
		RaidItemPenalty:            0.15,
		EnableSetAugments:          true,
		EnableInlineAugments:       true,
		PreventAugmentMLBump:       true,
		BaselineBonuses: []BaselineBonus{
			{Stat: "hit points", BonusType: "Past Life", Value: 30, Source: "Past Life: Barbarian (x3)"},
			{Stat: "prr", BonusType: "Inherent", Value: 4, Source: "Inherent Physical Resistance (x4)"},
		},
		StatPriorities: []StatPriorityEntry{
			{Stat: "wisdom", Tier: 1, Cap: intPtr(96), MinFloor: intPtr(84)},
			{Stat: "melee power", Tier: 1},
			{Stat: "prr", Tier: 2, MinFloor: intPtr(200)},
			{Stat: "dodge", Tier: 3, Cap: intPtr(40)},
		},
		PreEquipped: map[string]string{
			"Helmet":  "Legendary Dread Stalker's Skullcap",
			"Weapon1": "Legendary Handwraps of the Flame",
			"Ring_2":  "The Bitter Band",
		},
		PreFilledAugments: map[string]interface{}{
			"Helmet": map[string]interface{}{
				"Green":     "Sapphire of Greater Heroism",
				"Colorless": "Globe of True Imperial Blood",
			},
		},
		PreFilledFiligrees: map[string][]string{
			"weapon":   {"Dreadbringer: +3 Melee Power", "Shattered Device: +3 Melee Power"},
			"artifact": {"Treachery: +3 Melee Power"},
		},
	}

	enc := app.EncodeShareCode(orig)
	if !enc.Success {
		t.Fatalf("EncodeShareCode failed: %s", enc.ErrorMessage)
	}
	if !strings.HasPrefix(enc.Code, "DDOGS1:") {
		t.Fatalf("expected DDOGS1: prefix, got %q", enc.Code[:min(12, len(enc.Code))])
	}
	if !enc.DiscordFriendly || enc.ByteLength >= 1900 {
		t.Fatalf("expected Discord-friendly share code (<1900 chars) after stripping Trove inventory, got %d bytes", enc.ByteLength)
	}

	// Simulate Discord wrapping across lines / markdown fences.
	wrapped := "```\n" + enc.Code[:40] + "\n" + enc.Code[40:] + "\n```"
	dec := app.DecodeShareCode(wrapped)
	if !dec.Success {
		t.Fatalf("DecodeShareCode failed: %s", dec.ErrorMessage)
	}
	if dec.GearsetName != orig.GearsetName {
		t.Errorf("GearsetName = %q, want %q", dec.GearsetName, orig.GearsetName)
	}
	if dec.MaxLevel != 34 || dec.PriorityCount != 4 || dec.SlotCount != 3 || dec.AugmentCount != 2 || dec.FiligreeCount != 3 || dec.BaselineCount != 2 {
		t.Errorf("unexpected summary counts: %+v", dec)
	}
	if len(dec.Payload.OwnedItemNames) != 0 {
		t.Errorf("expected OwnedItemNames to be stripped, got %d items", len(dec.Payload.OwnedItemNames))
	}
	if !dec.Payload.RequireCentered || dec.Payload.MaxASF == nil || *dec.Payload.MaxASF != 0 || dec.Payload.MinMaxDex == nil || *dec.Payload.MinMaxDex != 28 {
		t.Errorf("P3-1 armor legality fields lost in round trip: %+v", dec.Payload)
	}
	if dec.Payload.StatPriorities[0].MinFloor == nil || *dec.Payload.StatPriorities[0].MinFloor != 84 {
		t.Errorf("MinFloor lost in round trip: %+v", dec.Payload.StatPriorities[0])
	}
	if len(dec.Payload.BaselineBonuses) != 2 || dec.Payload.BaselineBonuses[1].Value != 4 {
		t.Errorf("BaselineBonuses lost in round trip: %+v", dec.Payload.BaselineBonuses)
	}
}

func TestDecodeShareCode_RejectsInvalidInputs(t *testing.T) {
	app := NewApp()
	cases := []struct {
		name string
		code string
	}{
		{"empty", "   "},
		{"wrong prefix", "DDOGS9:AAAA"},
		{"bad base64", "DDOGS1:!!!not-base64!!!"},
		{"corrupt gzip", "DDOGS1:SGVsbG8gd29ybGQ"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := app.DecodeShareCode(tc.code)
			if res.Success {
				t.Fatalf("expected failure for %s", tc.name)
			}
			if res.ErrorMessage == "" {
				t.Errorf("expected helpful ErrorMessage for %s", tc.name)
			}
		})
	}
}
