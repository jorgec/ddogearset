package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

const (
	shareCodePrefix        = "DDOGS1:"
	shareCodeMaxEncodedLen = 64 * 1024
	shareCodeMaxDecodedLen = 256 * 1024
	discordSoftCharLimit   = 1900
)

// ShareCodeResult wraps a compact DDOGS1 share string for clipboard/Discord sharing.
type ShareCodeResult struct {
	Success         bool   `json:"success"`
	Code            string `json:"code"`
	ByteLength      int    `json:"byteLength"`
	DiscordFriendly bool   `json:"discordFriendly"`
	ErrorMessage    string `json:"errorMessage,omitempty"`
}

// DecodedShareCode holds a validated build payload decoded from a DDOGS1 share string
// together with summary counts for UI import previews.
type DecodedShareCode struct {
	Success       bool                `json:"success"`
	ErrorMessage  string              `json:"errorMessage,omitempty"`
	Payload       OptimizationPayload `json:"payload"`
	GearsetName   string              `json:"gearsetName"`
	MaxLevel      int                 `json:"maxLevel"`
	BuildType     string              `json:"buildType"`
	WeaponStyle   string              `json:"weaponStyle"`
	PriorityCount int                 `json:"priorityCount"`
	SlotCount     int                 `json:"slotCount"`
	AugmentCount  int                 `json:"augmentCount"`
	FiligreeCount int                 `json:"filigreeCount"`
	BaselineCount int                 `json:"baselineCount"`
}

func sanitizeSharePayload(src OptimizationPayload) OptimizationPayload {
	clean := src
	// Strip user-local inventory lists and ephemeral filenames to keep share codes
	// compact, private, and safe under Discord message limits.
	clean.OwnedItemNames = nil
	clean.OutputFilename = ""
	clean.ChecklistOwned = nil
	clean.CalculateOnly = false
	clean.Mode = ""
	if clean.OwnedPreferenceMode == "all" {
		clean.OwnedPreferenceMode = ""
	}
	if clean.GearPreference == "balanced" {
		clean.GearPreference = ""
	}
	if len(clean.PreEquipped) == 0 {
		clean.PreEquipped = nil
	} else {
		pe := make(map[string]string, len(clean.PreEquipped))
		for k, v := range clean.PreEquipped {
			if strings.TrimSpace(v) != "" {
				pe[k] = strings.TrimSpace(v)
			}
		}
		clean.PreEquipped = pe
	}
	if len(clean.PreFilledAugments) == 0 {
		clean.PreFilledAugments = nil
	}
	if len(clean.PreFilledFiligrees) == 0 || (len(clean.PreFilledFiligrees["weapon"]) == 0 && len(clean.PreFilledFiligrees["artifact"]) == 0) {
		clean.PreFilledFiligrees = nil
	}
	return clean
}

// EncodeShareCode encodes a build configuration into a versioned DDOGS1:<gzip+base64url> string.
func (a *App) EncodeShareCode(payload OptimizationPayload) ShareCodeResult {
	clean := sanitizeSharePayload(payload)
	rawJSON, err := json.Marshal(clean)
	if err != nil {
		return ShareCodeResult{
			Success:      false,
			ErrorMessage: fmt.Sprintf("Failed to serialize build for share code: %v", err),
		}
	}

	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return ShareCodeResult{
			Success:      false,
			ErrorMessage: fmt.Sprintf("Failed to compress share code: %v", err),
		}
	}
	if _, err := gz.Write(rawJSON); err != nil {
		_ = gz.Close()
		return ShareCodeResult{
			Success:      false,
			ErrorMessage: fmt.Sprintf("Failed to compress share code: %v", err),
		}
	}
	if err := gz.Close(); err != nil {
		return ShareCodeResult{
			Success:      false,
			ErrorMessage: fmt.Sprintf("Failed to finalize share code: %v", err),
		}
	}

	code := shareCodePrefix + base64.RawURLEncoding.EncodeToString(buf.Bytes())
	return ShareCodeResult{
		Success:         true,
		Code:            code,
		ByteLength:      len(code),
		DiscordFriendly: len(code) <= discordSoftCharLimit,
	}
}

func cleanShareInput(raw string) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "```")
	trimmed = strings.TrimSuffix(trimmed, "```")
	trimmed = strings.TrimSpace(trimmed)
	// Strip whitespace/newlines introduced when copying wrapped chat messages.
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, trimmed)
}

func countPreFilledAugments(augs map[string]interface{}) int {
	total := 0
	for _, entry := range augs {
		switch m := entry.(type) {
		case map[string]interface{}:
			for _, v := range m {
				switch val := v.(type) {
				case string:
					if strings.TrimSpace(val) != "" {
						total++
					}
				case []interface{}:
					for _, x := range val {
						if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
							total++
						}
					}
				case []string:
					for _, s := range val {
						if strings.TrimSpace(s) != "" {
							total++
						}
					}
				}
			}
		case []interface{}:
			total += len(m)
		}
	}
	return total
}

// DecodeShareCode parses and validates a DDOGS1:... compact build share string.
func (a *App) DecodeShareCode(code string) DecodedShareCode {
	cleaned := cleanShareInput(code)
	if cleaned == "" {
		return DecodedShareCode{Success: false, ErrorMessage: "Paste a share code starting with DDOGS1:."}
	}
	if !strings.HasPrefix(cleaned, shareCodePrefix) {
		return DecodedShareCode{
			Success:      false,
			ErrorMessage: "Unsupported or invalid share code format (expected prefix DDOGS1:).",
		}
	}
	if len(cleaned) > shareCodeMaxEncodedLen {
		return DecodedShareCode{
			Success:      false,
			ErrorMessage: "Share code exceeds maximum supported length.",
		}
	}

	b64Part := strings.TrimPrefix(cleaned, shareCodePrefix)
	compressed, err := base64.RawURLEncoding.DecodeString(b64Part)
	if err != nil {
		return DecodedShareCode{
			Success:      false,
			ErrorMessage: "Share code contains invalid characters or was truncated.",
		}
	}

	gz, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return DecodedShareCode{
			Success:      false,
			ErrorMessage: "Share code is corrupted (invalid compressed header).",
		}
	}
	defer gz.Close()

	rawJSON, err := io.ReadAll(io.LimitReader(gz, shareCodeMaxDecodedLen+1))
	if err != nil {
		return DecodedShareCode{
			Success:      false,
			ErrorMessage: "Share code failed integrity verification or was truncated.",
		}
	}
	if len(rawJSON) > shareCodeMaxDecodedLen {
		return DecodedShareCode{
			Success:      false,
			ErrorMessage: "Decoded share payload exceeds size safety limit.",
		}
	}

	var payload OptimizationPayload
	if err := json.Unmarshal(rawJSON, &payload); err != nil {
		return DecodedShareCode{
			Success:      false,
			ErrorMessage: fmt.Sprintf("Share code JSON is invalid: %v", err),
		}
	}

	if payload.MaxLevel <= 0 {
		payload.MaxLevel = 34
	} else if payload.MaxLevel > 34 {
		payload.MaxLevel = 34
	}
	if payload.BuildType == "" {
		payload.BuildType = "Melee"
	}
	if payload.OwnedPreferenceMode == "" {
		payload.OwnedPreferenceMode = "all"
	}
	if payload.GearPreference == "" {
		payload.GearPreference = "balanced"
	}
	if payload.PreEquipped == nil {
		payload.PreEquipped = map[string]string{}
	}
	if payload.PreFilledAugments == nil {
		payload.PreFilledAugments = map[string]interface{}{}
	}
	if payload.PreFilledFiligrees == nil {
		payload.PreFilledFiligrees = map[string][]string{"weapon": {}, "artifact": {}}
	}
	if payload.RaidSelections == nil {
		payload.RaidSelections = map[string]RaidSelectionRule{}
	}
	if payload.ChecklistOwned == nil {
		payload.ChecklistOwned = map[string]bool{}
	}

	filCount := len(payload.PreFilledFiligrees["weapon"]) + len(payload.PreFilledFiligrees["artifact"])
	return DecodedShareCode{
		Success:       true,
		Payload:       payload,
		GearsetName:   strings.TrimSpace(payload.GearsetName),
		MaxLevel:      payload.MaxLevel,
		BuildType:     payload.BuildType,
		WeaponStyle:   payload.WeaponStyle,
		PriorityCount: len(payload.StatPriorities),
		SlotCount:     len(payload.PreEquipped),
		AugmentCount:  countPreFilledAugments(payload.PreFilledAugments),
		FiligreeCount: filCount,
		BaselineCount: len(payload.BaselineBonuses),
	}
}
