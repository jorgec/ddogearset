"""Unit tests for rare-drop, rare-crafted, and raid-crafted provenance rules."""

import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))

from rules.provenance import (  # noqa: E402
    _resolve_is_raid,
    resolve_all_augment_provenance,
    resolve_item_rarity,
)


def test_item_rarity_and_wilderness_exclusion():
    all_dl = {
        "Legendary Bastard Sword of the Golden Age": "Magic of Myth Drannor, rare drop in any end chest",
        "Bastard Sword of the Undying Age": "Ritual Table, Turn in \nLegendary Bastard Sword of the Golden Age \n120 Barrier Fragments",
        "Abyssal Compass": "Catalyst Crafting, Turn in Planar Compass, its Abyssal Catalyst and 50 Abyssal Gems at the Strange Catalyst Forge",
        "Perfected Bloodstone": "Lahar, Turn in Nebula Fragment",
        "Gravekeeper's Armor": "Land of Lamordia, red-named rare encounter chests",
        "Borderlands Stick": "The Borderlands, chest (Rare Encounters)",
        "Legendary Cataclysmic Bastard Sword": "Relentless, staff quarters chests, or turn in 25 Legendary Bleak Alternators, Conductors, Insulators, Resistors and Mementos",
        "Green Steel Bastard Sword": "Altar of Fecundity, Manufactured Ingredient Recipes",
        "Flawless Shadow Dragonhide Armor": "Magma Forge, Thunder-Forged Shadowscale Armor Upgrades",
        "Overwhelming Impact": "Schism Shard Crafting, Turn in 5 Schism Shards, Legendary Echo of Whelm, and Sentient Jewel of Whelm",
    }

    rare_memo = {}
    assert resolve_item_rarity("Legendary Bastard Sword of the Golden Age", all_dl["Legendary Bastard Sword of the Golden Age"], all_dl, rare_memo) == (True, "rare_drop")
    assert resolve_item_rarity("Bastard Sword of the Undying Age", all_dl["Bastard Sword of the Undying Age"], all_dl, rare_memo) == (True, "rare_ingredient")
    assert resolve_item_rarity("Abyssal Compass", all_dl["Abyssal Compass"], all_dl, rare_memo) == (True, "catalyst_crafting")
    assert resolve_item_rarity("Perfected Bloodstone", all_dl["Perfected Bloodstone"], all_dl, rare_memo) == (True, "nebula_fragment")
    # Wilderness rare encounters and raid mementos must NOT be flagged is_rare
    assert resolve_item_rarity("Gravekeeper's Armor", all_dl["Gravekeeper's Armor"], all_dl, rare_memo) == (False, None)
    assert resolve_item_rarity("Borderlands Stick", all_dl["Borderlands Stick"], all_dl, rare_memo) == (False, None)
    assert resolve_item_rarity("Legendary Cataclysmic Bastard Sword", all_dl["Legendary Cataclysmic Bastard Sword"], all_dl, rare_memo) == (False, None)

    raid_names = frozenset({"Relentless"})
    raid_memo = {}
    assert _resolve_is_raid("Bastard Sword of the Undying Age", all_dl["Bastard Sword of the Undying Age"], raid_names, all_dl, raid_memo) is True
    assert _resolve_is_raid("Perfected Bloodstone", all_dl["Perfected Bloodstone"], raid_names, all_dl, raid_memo) is True
    assert _resolve_is_raid("Green Steel Bastard Sword", all_dl["Green Steel Bastard Sword"], raid_names, all_dl, raid_memo) is True
    assert _resolve_is_raid("Flawless Shadow Dragonhide Armor", all_dl["Flawless Shadow Dragonhide Armor"], raid_names, all_dl, raid_memo) is True
    assert _resolve_is_raid("Overwhelming Impact", all_dl["Overwhelming Impact"], raid_names, all_dl, raid_memo) is True
    assert _resolve_is_raid("Legendary Cataclysmic Bastard Sword", all_dl["Legendary Cataclysmic Bastard Sword"], raid_names, all_dl, raid_memo) is True


def test_augment_provenance_and_sibling_propagation():
    augs = [
        {
            "name": "Solar Gem of Enduring (Heroic)",
            "colour": "Sun",
            "min_level": 1,
            "description": "+5% Legendary Bonus to Maximum Hit Points.\nDrops in: Secrets of the Red Wizards, end chest (rare)",
        },
        {
            "name": "Solar Gem of Enduring (Epic)",
            "colour": "Sun",
            "min_level": 20,
            "description": "+?% Legendary Bonus to Maximum Hit Points.",
        },
        {
            "name": "Solar Gem of Strength (Heroic)",
            "colour": "Sun",
            "min_level": 1,
            "description": "+2 Artifact Bonus to Strength\nDrops in: The House of Gems, end chest",
        },
        {
            "name": "Woeful Flames (Legendary)",
            "colour": "Woeful Slot (Weapon)",
            "min_level": 34,
            "description": "Legendary Ash",
        },
        {
            "name": "Horn: Relentless Fury",
            "colour": "IoD: Accessory: Horn Slot",
            "min_level": 31,
            "description": "Relentless Fury",
        },
        {
            "name": "Esoterica",
            "colour": "Colorless",
            "min_level": 30,
            "description": "Requires: 50 Threads of Fate, Empty Soul Vessel and Cloak of the Mountain",
        },
        {
            "name": "+16 Strength (Catalyst Crafting)",
            "colour": "Nearly Complete: Ability Score (Legendary)",
            "min_level": 30,
            "description": "+16 Strength",
        },
        {
            "name": "Topaz of Quick Movements",
            "colour": "Yellow",
            "min_level": 6,
            "description": "Drops in U48: Any Feywild rare encounter chest.",
        },
    ]

    prov = resolve_all_augment_provenance(augs)
    assert prov[("Solar Gem of Enduring (Heroic)", "Sun")] == (True, False, "rare_drop")
    assert prov[("Solar Gem of Enduring (Epic)", "Sun")] == (True, False, "rare_drop")
    assert prov[("Solar Gem of Strength (Heroic)", "Sun")] == (False, False, None)
    # Raid Mementos: is_raid=True, is_rare=False, rare_source="raid_memento"
    assert prov[("Woeful Flames (Legendary)", "Woeful Slot (Weapon)")] == (False, True, "raid_memento")
    assert prov[("Horn: Relentless Fury", "IoD: Accessory: Horn Slot")] == (False, True, "dino_raid")
    assert prov[("Esoterica", "Colorless")] == (False, True, "raid_augment")
    assert prov[("+16 Strength (Catalyst Crafting)", "Nearly Complete: Ability Score (Legendary)")] == (True, False, "catalyst_crafting")
    assert prov[("Topaz of Quick Movements", "Yellow")] == (False, False, None)
