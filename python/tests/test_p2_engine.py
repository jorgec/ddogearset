"""Phase P2-A tests for HiGHS backend, exact MILP compactions, Top-K diversity,
paradigm comparison, and recalculate restriction sentinels."""

import io
import os
import sys
from pathlib import Path

import pytest

REPO = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(REPO / "python"))

import catalog_source  # noqa: E402
import optimizer  # noqa: E402
import solver  # noqa: E402


def _catalog():
    resolved = catalog_source.resolve_catalog_file(
        [REPO / "bundled" / "darwin-arm64" / "catalog.db"]
    )
    assert resolved, "bundled catalog.db(.gz) must exist"
    return resolved


def _mk_item(name, slots, buffs=(), augments=(), sets=(), ml=32, minor=False, is_raid=False):
    return {
        "name": name,
        "file": f"{name}.item",
        "slots": list(slots),
        "buffs": list(buffs),
        "augments": list(augments),
        "sets": list(sets),
        "minor": minor,
        "is_raid": is_raid,
        "ml": ml,
        "pack": None,
    }


def _mk_aug(name, aug_type, buffs, ml=28):
    types = aug_type if isinstance(aug_type, list) else [aug_type]
    return {
        "name": name,
        "type": types[0],
        "types": types,
        "buffs": list(buffs),
        "ml": ml,
    }


def test_highs_vs_glpk_optimality_parity(monkeypatch):
    items = [
        _mk_item("Helm Alpha", ["Helmet"], [("Intelligence", "Enhancement", 15.0), ("PRR", "Enhancement", 30.0)],
                 augments=["Colorless", "Blue"], sets=["Arcane"]),
        _mk_item("Helm Beta", ["Helmet"], [("Intelligence", "Enhancement", 13.0), ("PRR", "Enhancement", 36.0)],
                 augments=["Yellow"]),
        _mk_item("Necklace Arcane", ["Necklace"], [("Intelligence", "Insightful", 7.0), ("Force Spellpower", "Equipment", 150.0)],
                 sets=["Arcane"]),
        _mk_item("Cloak Shield", ["Cloak"], [("PRR", "Insightful", 18.0), ("MRR", "Enhancement", 34.0)],
                 augments=["Green"]),
        _mk_item("Ring One", ["Ring"], [("Force Spellpower", "Insightful", 75.0), ("Evocation SpellDC", "Equipment", 6.0)],
                 augments=["Yellow"]),
        _mk_item("Ring Two", ["Ring"], [("Evocation SpellDC", "Insightful", 3.0), ("Intelligence", "Quality", 3.0)],
                 augments=["Colorless"]),
        _mk_item("Orb", ["Weapon1"], [("Evocation SpellDC", "Profane", 2.0), ("Force Spelllore", "Equipment", 22.0)],
                 augments=["Red", "Purple"]),
    ]
    sets = {
        "Arcane": {2: [("Intelligence", "Artifact", 4.0), ("Evocation SpellDC", "Artifact", 3.0)]}
    }
    augments = [
        _mk_aug("Topaz of Evocation", "Yellow", [("Evocation SpellDC", "Equipment", 2.0)]),
        _mk_aug("Diamond of Int +2", "Colorless", [("Intelligence", "Festive", 2.0)]),
        _mk_aug("Sapphire of PRR", "Blue", [("PRR", "Enhancement", 20.0)]),
        _mk_aug("Ruby of Fire", "Red", [("Force Spellpower", "Implement", 30.0)]),
    ]
    filigrees = [
        {"name": "Eye of the Beholder: Int", "base_name": "Eye", "set": "Eye", "sets": ["Eye"],
         "buffs": [("Intelligence", "Stacking", 2.0)]},
    ]
    entries = [
        optimizer.PriorityEntry("Evocation SpellDC", 1, None, 0),
        optimizer.PriorityEntry("Intelligence", 2, None, 0),
        optimizer.PriorityEntry("Force Spellpower", 2, None, 1),
        optimizer.PriorityEntry("PRR", 3, None, 0),
    ]

    results = {}
    for backend in ("highs", "glpk"):
        monkeypatch.setenv("DDO_SOLVER", backend)
        assert optimizer.resolve_solver_backend() == backend
        results[backend] = optimizer.run_optimization(
            items, sets, augments, filigrees, entries, io.StringIO(), 34, 4,
            max_search_time=15,
        )
        assert results[backend]["success"] is True

    for stat in ("Evocation SpellDC", "Intelligence", "Force Spellpower", "PRR"):
        assert results["highs"]["realizedStats"][stat] == pytest.approx(
            results["glpk"]["realizedStats"][stat], abs=1e-4
        )
    assert results["highs"]["tierScores"] == pytest.approx(results["glpk"]["tierScores"], abs=1e-4)


def test_real_catalog_ml34_caster_model_compaction_under_10k_vars():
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

        model = optimizer.create_model(
            items, sets, augs, fils, entries, 4,
            ["Helmet", "Necklace", "Trinket", "Cloak", "Belt", "Ring_1", "Ring_2",
             "Gloves", "Boots", "Bracers", "Armor", "Goggles", "Weapon1", "Weapon2"],
        )
        n_vars = len(model.prob.variables())
        assert n_vars < 10000, f"expected compacted model < 10k vars, got {n_vars}"
    finally:
        conn.close()


def test_bucketed_d_vars_and_penalty_dup_exactness():
    items = [
        _mk_item("Hat Equal", ["Helmet"], [("Intelligence", "Enhancement", 10.0)], sets=["SetSame"]),
        _mk_item("Boots Higher", ["Boots"], [("Intelligence", "Enhancement", 10.0)]),
        _mk_item("Gloves Wasted", ["Gloves"], [("Intelligence", "Enhancement", 8.0), ("PRR", "Enhancement", 10.0)]),
        _mk_item("Cape Helper", ["Cloak"], [("PRR", "Enhancement", 10.0)], sets=["SetSame"]),
    ]
    sets = {"SetSame": {2: [("Intelligence", "Enhancement", 10.0)]}}
    entries = [
        optimizer.PriorityEntry("Intelligence", 1, None, 0),
        optimizer.PriorityEntry("PRR", 2, None, 0),
    ]
    res = optimizer.run_optimization(
        items, sets, [], [], entries, io.StringIO(), 34, 4, max_search_time=10,
    )
    assert res["success"] is True
    assert res["realizedStats"]["Intelligence"] == pytest.approx(10.0)
    assert res["realizedStats"]["PRR"] == pytest.approx(10.0)
    # Consolidation must avoid equippping Gloves Wasted (+8 Int wasted, PRR already covered or swaps).
    assert res["tierReport"]["consolidation"]["duplicateSources"] == 0


def test_bipartite_flow_augment_pooling_dual_color_and_locked(monkeypatch):
    monkeypatch.setenv("DDO_SOLVER", "highs")
    items = [
        _mk_item("PreEquipped Armor", ["Armor"], [("PRR", "Enhancement", 30.0)],
                 augments=["Green", "Colorless"]),
        _mk_item("Flex Belt", ["Belt"], [], augments=["Orange", "Purple"]),
    ]
    augments = [
        _mk_aug("Locked Sapphire", "Blue", [("MRR", "Enhancement", 20.0)]),
        _mk_aug("Topaz Spellpower", "Yellow", [("Force Spellpower", "Enhancement", 50.0)]),
        _mk_aug("Ruby Fire", "Red", [("Fire Spellpower", "Enhancement", 50.0)]),
        _mk_aug("Diamond Int", "Colorless", [("Intelligence", "Enhancement", 12.0)]),
    ]
    entries = [
        optimizer.PriorityEntry("PRR", 1, None, 0),
        optimizer.PriorityEntry("MRR", 1, None, 1),
        optimizer.PriorityEntry("Force Spellpower", 1, None, 2),
        optimizer.PriorityEntry("Fire Spellpower", 1, None, 3),
        optimizer.PriorityEntry("Intelligence", 1, None, 4),
    ]
    res = optimizer.run_optimization(
        items, {}, augments, [], entries, io.StringIO(), 34, 4,
        pre_equipped={"Armor": "PreEquipped Armor"},
        pre_filled_augments={"Armor": {"Green": "Locked Sapphire"}},
        max_search_time=10,
    )
    assert res["success"] is True
    # Locked Sapphire fills Green on Armor; Colorless gets Diamond Int;
    # Flex Belt Orange(Red|Yellow) + Purple(Red|Blue) gets Ruby Fire + Topaz Spellpower.
    assert res["realizedStats"]["MRR"] == pytest.approx(20.0)
    assert res["realizedStats"]["Force Spellpower"] == pytest.approx(50.0)
    assert res["realizedStats"]["Fire Spellpower"] == pytest.approx(50.0)
    assert res["realizedStats"]["Intelligence"] == pytest.approx(12.0)


def test_dominance_pruning_and_ring_symmetry_collapse():
    # Six inferior Ring variants + two superior distinct Rings.
    items = [
        _mk_item("Best Ring A", ["Ring"], [("Strength", "Enhancement", 15.0)]),
        _mk_item("Best Ring B", ["Ring"], [("Strength", "Insightful", 7.0)]),
    ] + [
        _mk_item(f"Weak Ring {k}", ["Ring"], [("Strength", "Enhancement", float(k + 1))], ml=20 + k)
        for k in range(6)
    ]
    entries = [optimizer.PriorityEntry("Strength", 1, None, 0)]
    model = optimizer.create_model(items, {}, [], [], entries, 4, ["Ring_1", "Ring_2"])
    # Ring collapse uses 'Ring' key instead of 'Ring_1'/'Ring_2' pairs.
    assert all(slot == "Ring" for (_i, slot) in model.x.keys())
    # Weak Ring variants strictly dominated by Best Ring A (>=2 keep threshold allows keeping at most k_need).
    assert len(model.x) < len(items)

    res = optimizer.run_optimization(
        items, {}, [], [], entries, io.StringIO(), 34, 4, max_search_time=10,
    )
    assert res["success"] is True
    assert res["realizedStats"]["Strength"] == pytest.approx(22.0)
    assert sorted(res["gearSet"].get(s) for s in ("Ring_1", "Ring_2")) == [
        "Best Ring A", "Best Ring B",
    ]


def test_top_k_diverse_gearsets():
    items = [
        _mk_item("Helm Best", ["Helmet"], [("Strength", "Enhancement", 15.0)]),
        _mk_item("Helm Mid", ["Helmet"], [("Strength", "Enhancement", 13.0)]),
        _mk_item("Helm Low", ["Helmet"], [("Strength", "Enhancement", 11.0)]),
        _mk_item("Belt Ins", ["Belt"], [("Strength", "Insightful", 7.0)]),
        _mk_item("Belt Alt", ["Belt"], [("Strength", "Insightful", 5.0)]),
        _mk_item("Belt Low", ["Belt"], [("Strength", "Insightful", 3.0)]),
    ]
    entries = [optimizer.PriorityEntry("Strength", 1, None, 0)]
    res = optimizer.run_optimization(
        items, {}, [], [], entries, io.StringIO(), 34, 4,
        max_search_time=10, top_k=3, diversity_min_diff=2,
    )
    assert res["success"] is True
    alts = res.get("alternativeGearsets") or []
    assert len(alts) == 2

    all_variants = [res] + alts
    sets_of_items = [
        frozenset(v["gearSet"].values())
        for v in all_variants
    ]
    # All 3 variants must have distinct item combinations and non-increasing tier scores.
    assert len(set(sets_of_items)) == 3
    scores = [v["tierScores"]["1"] for v in all_variants]
    assert scores[0] >= scores[1] >= scores[2]
    assert all(len(a["changedSlots"]) >= 1 for a in alts)


def test_compare_paradigms_set_bonuses_vs_sun_moon_preserving_filigrees():
    items = [
        _mk_item("Weapon", ["Weapon1"], []),
        _mk_item("Set Helm", ["Helmet"], [("Spell Power", "Enhancement", 100.0)], sets=["MageSet"]),
        _mk_item("Set Boots", ["Boots"], [("PRR", "Enhancement", 20.0)], sets=["MageSet"]),
        _mk_item("Solar Helm", ["Helmet"], [("Spell Power", "Enhancement", 90.0)], augments=["Sun"]),
        _mk_item("Lunar Boots", ["Boots"], [("PRR", "Enhancement", 15.0)], augments=["Moon"]),
    ]
    sets = {
        "MageSet": {2: [("Spell Power", "Artifact", 40.0)]},
        "Eye Filigree": {2: [("Spell Power", "Stacking", 25.0)]},
    }
    augments = [
        _mk_aug("Solar Gem of Magic", "Sun", [("Spell Power", "Artifact", 50.0)]),
        _mk_aug("Lunar Gem of Defense", "Moon", [("PRR", "Artifact", 35.0)]),
    ]
    filigrees = [
        {"name": "Eye: Magic 1", "base_name": "Eye1", "set": "Eye Filigree",
         "sets": ["Eye Filigree"], "buffs": [("Spell Power", "Stacking", 5.0)]},
        {"name": "Eye: Magic 2", "base_name": "Eye2", "set": "Eye Filigree",
         "sets": ["Eye Filigree"], "buffs": [("Spell Power", "Stacking", 5.0)]},
    ]
    entries = [
        optimizer.PriorityEntry("Spell Power", 1, None, 0),
        optimizer.PriorityEntry("PRR", 2, None, 0),
    ]
    res = optimizer.run_optimization(
        items, sets, augments, filigrees, entries, io.StringIO(), 34, 4,
        max_search_time=10, compare_paradigms=True,
    )
    assert res["success"] is True
    pc = res.get("paradigmComparison")
    assert pc and set(pc.keys()) == {"balanced", "set_bonuses", "sun_moon_slots"}
    assert pc["balanced"]["feasible"] is True
    assert pc["set_bonuses"]["feasible"] is True
    assert pc["sun_moon_slots"]["feasible"] is True

    # Set bonuses paradigm must not use Sun/Moon items.
    sb_names = set(pc["set_bonuses"]["gearSet"].values())
    assert "Solar Helm" not in sb_names
    assert "Lunar Boots" not in sb_names
    assert "Set Helm" in sb_names

    # Sun/Moon paradigm must not use item-set items, while filigree set bonuses stay active.
    sm_names = set(pc["sun_moon_slots"]["gearSet"].values())
    assert "Set Helm" not in sm_names
    assert "Set Boots" not in sm_names
    assert "Solar Helm" in sm_names
    assert any("Eye Filigree" in lbl for lbl in pc["sun_moon_slots"]["activeSets"])


def test_recalculate_refuses_topk_compare_and_raid_selections():
    # Defaults / sentinels are accepted
    assert solver.restrictions_present({
        "top_k": 1,
        "diversity_min_diff": 2,
        "compare_paradigms": False,
        "raid_selections": {},
        "raid_item_limit": -1,
    }) == []

    # Non-sentinel values are rejected for recalculate mode
    found = solver.restrictions_present({
        "top_k": 3,
        "compare_paradigms": True,
        "raid_selections": {"The Chronoscope": {"mode": "none"}},
    })
    assert set(found) == {"top_k", "compare_paradigms", "raid_selections"}
