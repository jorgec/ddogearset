package milp

import (
	"testing"

	"goGearset/internal/rules"
)

func TestFindSlotAlternatives_NativeGo(t *testing.T) {
	db := openBundledCatalogForTest(t)
	defer db.Close()

	req := FindSlotAlternativesRequest{
		SolveRequest: SolveRequest{
			BuildType: "Melee",
			MaxLevel:  34,
			StatPriorities: []rules.PriorityInput{
				{Stat: "Melee Power", Tier: 1},
				{Stat: "Strength", Tier: 2},
			},
			PreEquipped: map[string]string{
				"Helmet": "Legendary Dread Curse",
				"Cloak":  "Legendary Mantle of Escher",
			},
		},
		TargetSlot:  "Helmet",
		CurrentItem: "Legendary Dread Curse",
		Count:       5,
	}

	res, err := FindSlotAlternatives(db, req)
	if err != nil {
		t.Fatalf("FindSlotAlternatives error: %v", err)
	}
	if !res.Success {
		t.Fatalf("FindSlotAlternatives failed: %s", res.ErrorMessage)
	}
	if len(res.Alternatives) == 0 {
		t.Fatalf("expected alternatives, got 0")
	}
	t.Logf("Got %d alternatives for Helmet", len(res.Alternatives))
	for _, alt := range res.Alternatives {
		t.Logf("Rank %d: %s (Objective: %f, TierScores: %+v)", alt.Rank, alt.ItemName, alt.ObjectiveScore, alt.TierScores)
		if alt.ItemName == "Legendary Dread Curse" {
			t.Errorf("CurrentItem Legendary Dread Curse should have been excluded")
		}
	}
}
