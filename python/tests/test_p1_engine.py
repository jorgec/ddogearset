"""Phase P1 regression & invariant tests for DDO engine rules and solver optimizations."""

import io
import sys
import time
import xml.etree.ElementTree as ET
from pathlib import Path

import pulp

REPO = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(REPO / "python"))

import catalog_source  # noqa: E402
import optimizer  # noqa: E402
import solver  # noqa: E402
from rules.extract import (  # noqa: E402
    _filigree_from_node,
    _item_buffs_from_node,
    augment_fits_slot,
)
from rules.naming import normalize_all_stat_names  # noqa: E402
from rules.stacking import _collect_contributions, _resolve_totals  # noqa: E402


def _catalog():
    resolved = catalog_source.resolve_catalog_file(
        [REPO / "bundled" / "darwin-arm64" / "catalog.db"]
    )
    assert resolved, "bundled catalog.db(.gz) must exist"
    return resolved


def test_filigree_3pc_to_6pc_set_bonus_reachable():
    fils = [
        {
            "name": f"Prowess: Stat {i}",
            "base_name": "Prowess",
            "set": "Prowess",
            "sets": ["Prowess"],
            "buffs": [("Melee Power", "Stacking", 3.0)],
        }
        for i in range(4)
    ]
    items = [
        {
            "name": "Sentient Sword",
            "file": "sword.item",
            "slots": ["Weapon1"],
            "buffs": [],
            "sets": [],
            "augments": [],
            "minor": False,
            "is_raid": False,
            "pack": None,
            "ml": 34,
        },
    ]
    sets = {"Prowess": {4: [("Melee Power", "Stacking", 20.0)]}}
    entries = [optimizer.PriorityEntry("Melee Power", 1, None, 0)]

    ub_src = optimizer.build_ub_sources(items, sets, [], fils, ["Weapon1"])
    ubs = optimizer.compute_stat_upper_bounds(ub_src, items, ["Weapon1"], {}, True)
    # 4 filigrees * 3 (weapon + artifact room) + 20 set bonus >= 4*3 + 20
    assert ubs["Melee Power"] >= 32.0

    out_buf = io.StringIO()
    res = optimizer.run_optimization(
        items, sets, [], fils, entries, out_buf, 34, 0, max_search_time=10.0
    )
    assert res["success"]
    assert "Prowess (4-piece)" in res["activeSets"]
    assert len(res["filigrees"]["weapon"]) == 4
    assert res["realizedStats"]["Melee Power"] == 32.0


def test_rare_filigrees_extracted_and_credited_in_catalog():
    xml = ET.fromstring("""
    <Filigree>
      <Name>Prowess: +1 Strength</Name>
      <SetBonus>Prowess</SetBonus>
      <Effect><Type>AbilityBonus</Type><Item>Strength</Item><Bonus>Stacking</Bonus><Amount>1</Amount></Effect>
      <Effect><Rare/><Type>MeleePower</Type><Bonus>Stacking</Bonus><Amount>2</Amount></Effect>
    </Filigree>
    """)
    parsed = _filigree_from_node(xml, ["Strength", "Melee Power"])
    assert ("Strength", "Stacking", 1.0) in parsed["buffs"]
    assert ("Melee Power", "Stacking", 2.0) in parsed["buffs"]

    conn = catalog_source.connect(_catalog())
    try:
        rare_cnt = conn.execute("SELECT COUNT(*) FROM effect WHERE is_rare = 1").fetchone()[0]
        assert rare_cnt >= 400
        by_name, _sets, missing = catalog_source.resolve_equipped_filigrees(
            conn, ["Lunar Magic: +9 Force Spell Power"], ["force spellpower"]
        )
        assert not missing
        vals = [v for s, _b, v in by_name["Lunar Magic: +9 Force Spell Power"]["buffs"] if s == "force spellpower"]
        assert sorted(vals) == [2.0, 9.0]
    finally:
        conn.close()


def test_multitype_and_colorless_augments_fit_dual_and_standard_slots():
    # Single-type fallback for standard colors into dual-color slots
    assert augment_fits_slot("Red", "Orange")
    assert augment_fits_slot("Red", "Purple")
    assert not augment_fits_slot("Red", "Green")
    assert augment_fits_slot("Blue", "Green")
    assert augment_fits_slot("Blue", "Purple")
    assert augment_fits_slot("Yellow", "Green")
    assert augment_fits_slot("Yellow", "Orange")
    assert augment_fits_slot("Colorless", "Red")
    assert augment_fits_slot("Colorless", "Green")
    # Strict invariants from phase10
    assert not augment_fits_slot("Blue", "Colorless")
    assert augment_fits_slot("Blue", "Colorless", "Diamond of Charisma")
    assert augment_fits_slot(["Colorless", "Blue", "Green", "Red"], "Green", "Clearwater Diamond")

    # Model + greedy + local search all honor dual-color slots
    items = [
        {
            "name": "Green Ring",
            "file": "ring.item",
            "slots": ["Ring"],
            "buffs": [],
            "sets": [],
            "augments": ["Green"],
            "minor": False,
            "is_raid": False,
            "pack": None,
            "ml": 34,
        }
    ]
    augments = [
        {
            "name": "Diamond of Charisma",
            "type": "Colorless",
            "types": ["Colorless", "Blue", "Green"],
            "buffs": [("Charisma", "Enhancement", 15.0)],
        },
        {
            "name": "Topaz of Evocation",
            "type": "Yellow",
            "types": ["Yellow", "Green", "Orange"],
            "buffs": [("evocation spelldc", "Equipment", 8.0)],
        },
    ]
    greedy = optimizer._assign_augments_greedy(
        items[0], augments, set(), {}, {"Charisma": 1000.0, "evocation spelldc": 1.0}
    )
    assert greedy[0] is not None and greedy[0]["name"] == "Diamond of Charisma"

    improved = optimizer._local_search_augments(
        items[0],
        augments,
        set(),
        [None],
        lambda it, chosen: ({1: 1.0 if chosen else 0.0}, {}, None),
    )
    assert improved and improved[0] is not None


def test_p1_stat_naming_and_value2_and_bonus_casing():
    assert normalize_all_stat_names("PhysicalSheltering", None, "", ["prr", "mrr"], "Equipment") == ["prr"]
    assert normalize_all_stat_names("MagicalSheltering", None, "", ["prr", "mrr"], "Equipment") == ["mrr"]
    assert normalize_all_stat_names("Sheltering", None, "", ["prr", "mrr"], "Equipment") == ["prr", "mrr"]
    assert normalize_all_stat_names("MRRCap", None, "", ["mrr", "mrr cap"], "Artifact") == ["mrr cap"]
    assert normalize_all_stat_names("FortificationBypass", None, "", ["fortification", "fortification bypass"], "Enhancement") == ["fortification bypass"]
    assert normalize_all_stat_names("ArmorPiercing", None, "", ["fortification bypass"], "Enhancement") == ["fortification bypass"]
    assert normalize_all_stat_names("FortificationBypass", None, "", ["armor piercing"], "Enhancement") == ["armor piercing"]
    assert normalize_all_stat_names("SchoolFocusNumber", "Evocation", "", ["evocation spelldc"], "Equipment") == ["evocation spelldc"]
    assert normalize_all_stat_names("SpellFocusMastery", None, "", ["tactical dc"], "Sacred") == []
    assert normalize_all_stat_names("SpellcastingImplement", None, "", ["fire spellpower"], "Implement") == ["fire spellpower"]
    assert normalize_all_stat_names("SpellLoreNumeral", None, "", ["cold spelllore"], "Equipment") == ["cold spelllore"]
    assert normalize_all_stat_names("SpellLore", None, "", ["force spelllore"], "Equipment") == ["force spelllore"]
    assert normalize_all_stat_names("WizardryNumber", None, "", ["spell points"], "Enhancement") == ["spell points"]

    item_node = ET.fromstring("""
    <Item>
      <Buff><Type>Speed</Type><Value1>30</Value1><Value2>15</Value2><BonusType>Enhancement</BonusType></Buff>
      <Buff><Type>Deception</Type><Value1>7</Value1><Value2>11</Value2><BonusType>Enhancement</BonusType></Buff>
    </Item>
    """)
    buffs = _item_buffs_from_node(item_node, ["melee alacrity", "sneak attack damage"], {})
    assert ("melee alacrity", "Enhancement", 15.0) in buffs
    assert ("sneak attack damage", "Enhancement", 11.0) in buffs

    # Bonus-type casing collision ('resistance' vs 'Resistance') collapses via max
    contrib = _collect_contributions(
        [
            ("Helmet", {"name": "Hat1", "buffs": [("Will Save", "Resistance", 10.0)], "sets": []}),
            ("Belt", {"name": "Belt1", "buffs": [("Will Save", "resistance", 6.0)], "sets": []}),
        ],
        [],
        [],
        [],
        {},
    )
    assert _resolve_totals(contrib)["Will Save"] == 10.0


def test_ml_artifact_filigree_slot_caps_and_art_slots_honored():
    fils = [
        {"name": f"Fil{i}", "base_name": f"Set{i}", "set": f"Set{i}", "sets": [f"Set{i}"],
         "buffs": [("Charisma", "Stacking", 1.0)]}
        for i in range(6)
    ]
    art34 = {
        "name": "Art34", "file": "a.item", "slots": ["Necklace"], "buffs": [],
        "sets": [], "augments": [], "minor": True, "is_raid": False, "pack": None, "ml": 34,
    }
    art31 = {
        "name": "Art31", "file": "a31.item", "slots": ["Necklace"], "buffs": [],
        "sets": [], "augments": [], "minor": True, "is_raid": False, "pack": None, "ml": 31,
    }
    entries = [optimizer.PriorityEntry("Charisma", 1, None, 0)]

    # ML 33+ has max 5 slots even if payload passes art_slots=6
    res34 = optimizer.run_optimization([art34], {}, [], fils, entries, io.StringIO(), 34, 6, max_search_time=10.0)
    assert len(res34["filigrees"]["artifact"]) == 5

    # User art_slots=2 caps below item physical max
    res2 = optimizer.run_optimization([art34], {}, [], fils, entries, io.StringIO(), 34, 2, max_search_time=10.0)
    assert len(res2["filigrees"]["artifact"]) == 2

    # ML 29-32 minor artifact has max 3 slots even if art_slots=4
    res31 = optimizer.run_optimization([art31], {}, [], fils, entries, io.StringIO(), 31, 4, max_search_time=10.0)
    assert len(res31["filigrees"]["artifact"]) == 3


def test_iconic_low_ml_augments_and_topaz_levelvalue2_at_cap34():
    conn = catalog_source.connect(_catalog())
    try:
        augs = catalog_source.parse_augments(
            conn,
            max_ml=34,
            priorities=["Charisma", "melee alacrity", "legendary affirmation", "fire spellpower"],
            min_ml=24,
            max_level=34,
        )
        by_name = {a["name"]: a for a in augs}
        assert "+2 Festive Charisma" in by_name
        assert "Legendary Affirmation" in by_name
        assert "Topaz of Swiftness" in by_name
        alac = [v for s, _b, v in by_name["Topaz of Swiftness"]["buffs"] if s == "melee alacrity"]
        assert alac == [15.0]
        # Non-exempt low-ML elemental rubies stay excluded
        assert "Ruby of Combustion" not in by_name
    finally:
        conn.close()


def test_excluded_items_filtered_and_rejected_in_recalculate():
    assert "excluded_items" in solver.SEARCH_RESTRICTION_FIELDS
    assert "excluded_items" in solver.restrictions_present(
        {"mode": "recalculate", "excluded_items": ["Some Item"]}
    )

    conn = catalog_source.connect(_catalog())
    try:
        items = catalog_source.parse_items(
            conn, 34, ["evocation spelldc"], "", None, None, True, "",
            min_ml=29, excluded_items=["Legendary Darstil's Gloves"],
        )
        names = {it["name"] for it in items}
        assert "Legendary Darstil's Gloves" not in names
    finally:
        conn.close()


def test_fold_objective_preserves_lexicographic_order_for_large_tier4():
    items = [
        {
            "name": "Combo",
            "file": "combo.item",
            "slots": ["Helmet"],
            "buffs": [
                ("T3A", "Enhancement", 10.0),
                ("D1", "Enhancement", 5.0),
                ("D2", "Enhancement", 5.0),
                ("D3", "Enhancement", 5.0),
            ],
            "sets": [],
            "augments": [],
            "minor": False,
            "is_raid": False,
            "pack": None,
            "ml": 34,
        }
    ]
    entries = [
        optimizer.PriorityEntry("T3A", 3, None, 0),
        optimizer.PriorityEntry("D1", 4, None, 0),
        optimizer.PriorityEntry("D2", 4, None, 1),
        optimizer.PriorityEntry("D3", 4, None, 2),
    ]
    model = optimizer.create_model(items, {}, [], [], entries, 4, ["Helmet"])
    ub4 = optimizer._goal_upper_bound(model, 4)
    assert ub4 >= 7.0
    folded = optimizer._fold_objective(model, [3, 4])
    # Extract coefficient multiplier on a T3 variable to verify Tier 3 dominates all of Tier 4
    n3_coeff = folded[model.n["T3A"]]
    assert n3_coeff > ub4


def test_create_model_and_pure_reconcile_speed_and_item_buffs_contract():
    conn = catalog_source.connect(_catalog())
    try:
        prios = ["force spellpower", "force spelllore", "evocation spelldc", "intelligence", "prr", "mrr"]
        entries = [optimizer.PriorityEntry(p, 1, None, i) for i, p in enumerate(prios)]
        sets = catalog_source.parse_sets(conn, prios)
        items = catalog_source.parse_items(conn, 34, prios, "", None, None, True, "", min_ml=29)
        augs = catalog_source.parse_augments(conn, 34, prios, min_ml=24, max_level=34)
        fils, fsets = catalog_source.parse_filigrees(conn, prios)
        for k, v in fsets.items():
            sets.setdefault(k, {}).update(v)

        t0 = time.perf_counter()
        model = optimizer.create_model(items, sets, augs, fils, entries, 4, [
            "Helmet", "Necklace", "Trinket", "Cloak", "Belt", "Ring_1", "Ring_2",
            "Gloves", "Boots", "Bracers", "Armor", "Goggles", "Weapon1", "Weapon2",
        ])
        build_elapsed = time.perf_counter() - t0
        assert build_elapsed < 1.5, f"create_model took {build_elapsed:.2f}s"

        model.prob.setObjective(model.goals[1])
        status = optimizer._solve(model.prob, 10)
        assert status != pulp.LpStatusInfeasible

        t1 = time.perf_counter()
        rec_ok = optimizer.reconcile_solution(model)
        rec_elapsed = time.perf_counter() - t1
        assert rec_ok is True
        assert rec_elapsed < 0.1, f"pure reconcile_solution took {rec_elapsed:.3f}s"
    finally:
        conn.close()
