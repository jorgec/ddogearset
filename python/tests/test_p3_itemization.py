"""Phase P3-1 integration & unit tests for deep DDO itemization, soft acquisition,
armor legality, baseline bonuses, min_floor slacks, augment ML contagion, and Swap-Set mode.
"""

import io
import json
import sqlite3
import subprocess
import sys
from pathlib import Path

import pytest

REPO = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(REPO / "python"))

import catalog_source  # noqa: E402
import optimizer  # noqa: E402
import solver  # noqa: E402
from rules import evaluate  # noqa: E402


def _catalog():
    resolved = catalog_source.resolve_catalog_file(
        [REPO / "bundled" / "darwin-arm64" / "catalog.db"]
    )
    assert resolved, "bundled catalog.db(.gz) must exist"
    return resolved


def _mk_item(
    name,
    slots,
    buffs=(),
    augments=(),
    sets=(),
    ml=32,
    minor=False,
    is_raid=False,
    armor_type=None,
    weapon_type=None,
    asf=None,
    mdb=None,
    inline_slots=(),
):
    d = {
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
    if armor_type is not None:
        d["armor_type"] = armor_type
    if weapon_type is not None:
        d["weapon_type"] = weapon_type
    if asf is not None:
        d["asf"] = asf
    if mdb is not None:
        d["mdb"] = mdb
    if inline_slots:
        d["inline_slots"] = list(inline_slots)
    return d


def _mk_aug(name, aug_type, buffs=(), ml=28, sets=(), suppress_set_bonus=False):
    types = aug_type if isinstance(aug_type, list) else [aug_type]
    return {
        "name": name,
        "type": types[0],
        "types": types,
        "buffs": list(buffs),
        "sets": list(sets),
        "suppress_set_bonus": suppress_set_bonus,
        "ml": ml,
    }


def test_catalog_set_augments_inline_and_armor_metrics():
    cat = _catalog()
    conn = catalog_source.connect(cat)
    try:
        augs = catalog_source.parse_augments(
            conn, 34, ["Intelligence", "PRR"], min_ml=0,
            include_set_augments=True, include_ml=True,
        )
        set_augs = [a for a in augs if a.get("sets")]
        sup_augs = [a for a in set_augs if a.get("suppress_set_bonus")]
        assert len(set_augs) >= 100
        assert len(sup_augs) >= 15
        for a in augs:
            if a["name"].strip().lower() == "the fury's rage":
                assert a["ml"] == 18

        # Gem of Many Facets inline-nested SetBonus must not leak into top-level item['sets']
        items = catalog_source.parse_items(
            conn, 34, ["PRR"], "", [], [], True, "",
            pre_equipped_names=["Legendary Gem of Many Facets"],
            min_ml=20, include_inline_augments=True,
        )
        gem = next((it for it in items if it["name"] == "Legendary Gem of Many Facets"), None)
        assert gem is not None
        assert gem.get("inline_slots")
        # Every top-level set on Gem must match direct XML SetBonus (empty for blank Gem)
        assert gem["sets"] == []

        # Unlimited MDB on Cloth / Docent / Shields & centered weapons check
        cloth_items = catalog_source.parse_items(
            conn, 34, ["PRR"], "", [], [], False, "",
            min_ml=29,
            allowed_armor_types=["Cloth"],
            max_asf=0,
            min_max_dex=20,
            require_centered=True,
        )
        armors = [it for it in cloth_items if "Armor" in it["slots"]]
        assert armors, "Cloth robes have unlimited MDB so min_max_dex=20 must keep them"
        armor_types = {
            row[0] for row in conn.execute(
                "SELECT armor_type FROM item WHERE name IN ({})".format(
                    ",".join("?" * len(armors))
                ),
                [it["name"] for it in armors],
            )
        }
        assert armor_types == {"Cloth"}
        # Centered check removes all shields (Tower/Large/Small/Buckler) from Weapon2
        weapons = [it for it in cloth_items if "Weapon2" in it["slots"]]
        if weapons:
            w2_types = {
                (row[0] or "").strip().lower() for row in conn.execute(
                    "SELECT weapon_type FROM item WHERE name IN ({})".format(
                        ",".join("?" * len(weapons))
                    ),
                    [it["name"] for it in weapons],
                )
            }
            assert not (w2_types & {"tower shield", "large shield", "small shield", "buckler"})
    finally:
        conn.close()


def test_class1_and_class2_suppress_set_augments():
    items = [
        _mk_item("Helm", ["Helmet"], [("Intelligence", "Enhancement", 14.0)], augments=["Colorless"], sets=["Old Set"]),
        _mk_item("Cloak", ["Cloak"], [("Intelligence", "Insightful", 6.0)], augments=["Colorless"], sets=["Old Set"]),
        _mk_item("Boots", ["Boots"], [("PRR", "Enhancement", 30.0)], augments=["Colorless"]),
        _mk_item("Neck", ["Necklace"], [("Intelligence", "Quality", 3.0)], augments=["Yellow"]),
    ]
    sets = {
        "Old Set": {2: [("PRR", "Artifact", 5.0)]},
        "Raid Master": {2: [("Intelligence", "Artifact", 8.0)]},
        "Isle Set": {2: [("Intelligence", "Profane", 3.0)]},
    }
    augments = [
        _mk_aug("Raid Essence", "Colorless", ml=30, sets=["Raid Master"], suppress_set_bonus=True),
        _mk_aug("Isle Emerald", "Colorless", ml=28, sets=["Isle Set"], suppress_set_bonus=False),
        _mk_aug("Topaz Int", "Yellow", buffs=[("Intelligence", "Festive", 2.0)], ml=28),
    ]
    entries = [optimizer.PriorityEntry("Intelligence", 1, None, 0)]
    res = optimizer.run_optimization(
        items, sets, augments, [], entries, io.StringIO(), 34, 4,
        max_search_time=15,
        enable_set_augments=True,
    )
    assert res["success"] is True
    # Optimal 4-slot layout uses Yellow + Colorless for 2x Raid Essence (+8) & 2x Isle Emerald (+3) = 34
    assert res["realizedStats"]["Intelligence"] == pytest.approx(34.0)
    assert any("Raid Master (2-piece)" in s for s in res["activeSets"])
    assert any("Isle Set (2-piece)" in s for s in res["activeSets"])

    # Now test suppression explicitly: only 2 items carrying Old Set + Boots with no slots;
    # slotting 2x Raid Essence MUST suppress Old Set and lose Old Set's PRR bonus.
    items_sup = [
        _mk_item("Helm", ["Helmet"], [("Intelligence", "Enhancement", 14.0)], augments=["Colorless"], sets=["Old Set"]),
        _mk_item("Cloak", ["Cloak"], [("Intelligence", "Insightful", 6.0)], augments=["Colorless"], sets=["Old Set"]),
    ]
    res_sup = optimizer.run_optimization(
        items_sup, sets, [augments[0]], [],
        [optimizer.PriorityEntry("Intelligence", 1, None, 0), optimizer.PriorityEntry("PRR", 2, None, 0)],
        io.StringIO(), 34, 4, max_search_time=15, enable_set_augments=True,
    )
    assert res_sup["success"] is True
    assert res_sup["realizedStats"]["Intelligence"] == pytest.approx(28.0)
    assert any("Raid Master (2-piece)" in s for s in res_sup["activeSets"])
    assert not any("Old Set (2-piece)" in s for s in res_sup["activeSets"])


def test_inline_craftable_with_grant_augment_and_ml_contagion():
    items = [
        _mk_item(
            "Dino Club",
            ["Weapon1"],
            [("PRR", "Enhancement", 10.0)],
            ml=32,
            inline_slots=[{
                "pos": 0,
                "type": "DinoScale",
                "options": [
                    {
                        "name": "Scale: Intelligence",
                        "buffs": [("Intelligence", "Exceptional", 2.0)],
                        "sets": ["Dread"],
                        "grant_augments": ["Colorless"],
                        "ml": 31,
                    },
                    {
                        "name": "Scale: Con",
                        "buffs": [("Constitution", "Exceptional", 2.0)],
                        "sets": [],
                        "grant_augments": [],
                        "ml": 31,
                    },
                ],
            }],
        ),
        _mk_item("Cloak Dread", ["Cloak"], [("Intelligence", "Enhancement", 14.0)], augments=[], ml=30, sets=["Dread"]),
    ]
    sets = {"Dread": {2: [("Intelligence", "Artifact", 4.0)]}}
    augments = [
        # ML 32 cannot slot on ML 30 Cloak when prevent_augment_ml_bump=True,
        # but CAN slot into Dino Club's granted Colorless slot (Club is ML 32)!
        _mk_aug("Festive +2 Int", "Colorless", [("Intelligence", "Festive", 2.0)], ml=32),
    ]
    entries = [optimizer.PriorityEntry("Intelligence", 1, None, 0)]
    res = optimizer.run_optimization(
        items, sets, augments, [], entries, io.StringIO(), 34, 4,
        max_search_time=15,
        enable_inline_augments=True,
        prevent_augment_ml_bump=True,
    )
    assert res["success"] is True
    # 14 (Cloak) + 2 (Inline DinoScale) + 4 (Dread 2-pc) + 2 (Granted Colorless ML32 on ML32 Club) = 22
    assert res["realizedStats"]["Intelligence"] == pytest.approx(22.0)
    augs = res["slots"]["Weapon1"]["augments"]
    assert any(a.get("isInline") and a["name"] == "Scale: Intelligence" for a in augs)
    assert any(a["name"] == "Festive +2 Int" for a in augs)

    # Now make Dino Club ML 30 so Festive +2 Int (ML 32) is blocked on ALL items
    items[0]["ml"] = 30
    res_blocked = optimizer.run_optimization(
        items, sets, augments, [], entries, io.StringIO(), 34, 4,
        max_search_time=15,
        enable_inline_augments=True,
        prevent_augment_ml_bump=True,
    )
    assert res_blocked["success"] is True
    assert res_blocked["realizedStats"]["Intelligence"] == pytest.approx(20.0)


def test_combined_asf_limit_across_armor_and_shield():
    items = [
        _mk_item("Leather 10", ["Armor"], [("PRR", "Enhancement", 20.0)], armor_type="Light Armor", asf=10, mdb=15),
        _mk_item("Buckler 5", ["Weapon2"], [("PRR", "Insightful", 15.0)], weapon_type="Buckler", asf=5, mdb=0),
        _mk_item("Orb 0", ["Weapon2"], [("PRR", "Insightful", 5.0)], weapon_type="Orb", asf=0, mdb=0),
    ]
    entries = [optimizer.PriorityEntry("PRR", 1, None, 0)]

    res_10 = optimizer.run_optimization(
        items, {}, [], [], entries, io.StringIO(), 34, 4,
        max_search_time=15, max_asf=10,
    )
    assert res_10["success"] is True
    assert res_10["slots"]["Weapon2"]["item"]["name"] == "Orb 0"
    assert res_10["realizedStats"]["PRR"] == pytest.approx(25.0)

    res_15 = optimizer.run_optimization(
        items, {}, [], [], entries, io.StringIO(), 34, 4,
        max_search_time=15, max_asf=15,
    )
    assert res_15["success"] is True
    assert res_15["slots"]["Weapon2"]["item"]["name"] == "Buckler 5"
    assert res_15["realizedStats"]["PRR"] == pytest.approx(35.0)


def test_baseline_bonuses_reduces_headroom_and_matches_recalculate():
    items = [
        _mk_item("Eq Helm", ["Helmet"], [("Intelligence", "Equipment", 14.0)]),
        _mk_item("Ins Helm", ["Helmet"], [("Intelligence", "Insightful", 6.0)]),
    ]
    baseline = [{"stat": "Intelligence", "bonus_type": "Equipment", "value": 12.0, "source": "Filigree Set / Enhancement Tree"}]
    entries = [optimizer.PriorityEntry("Intelligence", 1, None, 0)]
    res = optimizer.run_optimization(
        items, {}, [], [], entries, io.StringIO(), 34, 4,
        max_search_time=15, baseline_bonuses=baseline,
    )
    assert res["success"] is True
    # 12 (Equipment baseline) + 6 (Insightful Helm) = 18 > 14 (Equipment Helm)!
    assert res["slots"]["Helmet"]["item"]["name"] == "Ins Helm"
    assert res["realizedStats"]["Intelligence"] == pytest.approx(18.0)

    # Pure evaluate parity check
    ev = evaluate.evaluate_gearset(
        [("Helmet", items[1])], {}, [], [], {}, entries, baseline_bonuses=baseline,
    )
    assert ev["realizedStats"]["Intelligence"] == pytest.approx(18.0)

    # Recalculate restriction sentinel checks
    assert solver.restrictions_present({
        "mode": "recalculate",
        "baseline_bonuses": baseline,
        "max_asf": None,
        "owned_preference_mode": "all",
    }) == []
    assert solver.restrictions_present({"mode": "recalculate", "max_asf": 0}) == ["max_asf"]


def test_min_floor_soft_slack_met_and_unmet():
    items = [
        # Max Int helm has 0 PRR; Floor helm sacrifices 1 Int for 40 PRR
        _mk_item("Pure Int Helm", ["Helmet"], [("Intelligence", "Enhancement", 15.0)]),
        _mk_item("Balanced Helm", ["Helmet"], [("Intelligence", "Enhancement", 14.0), ("PRR", "Enhancement", 40.0)]),
    ]
    entries_met = [
        optimizer.PriorityEntry("Intelligence", 1, None, 0),
        optimizer.PriorityEntry("PRR", 3, None, 0, min_floor=35),
    ]
    res_met = optimizer.run_optimization(
        items, {}, [], [], entries_met, io.StringIO(), 34, 4, max_search_time=15,
    )
    assert res_met["success"] is True
    assert res_met["slots"]["Helmet"]["item"]["name"] == "Balanced Helm"
    assert res_met["realizedStats"]["PRR"] == pytest.approx(40.0)
    assert "unmetFloors" not in res_met

    entries_unmet = [
        optimizer.PriorityEntry("Intelligence", 1, None, 0),
        optimizer.PriorityEntry("PRR", 3, None, 0, min_floor=100),
    ]
    res_unmet = optimizer.run_optimization(
        items, {}, [], [], entries_unmet, io.StringIO(), 34, 4, max_search_time=15,
    )
    assert res_unmet["success"] is True
    assert res_unmet["slots"]["Helmet"]["item"]["name"] == "Balanced Helm"
    assert len(res_unmet.get("unmetFloors", [])) == 1
    assert res_unmet["unmetFloors"][0]["stat"] == "PRR"
    assert res_unmet["unmetFloors"][0]["shortfall"] == pytest.approx(60.0)


def test_soft_owned_preference_and_raid_penalty():
    items = [
        _mk_item("Owned Cloak", ["Cloak"], [("PRR", "Enhancement", 30.0)], is_raid=False),
        _mk_item("Unowned Raid Cloak", ["Cloak"], [("PRR", "Enhancement", 31.0)], is_raid=True),
    ]
    entries = [optimizer.PriorityEntry("PRR", 2, None, 0)]

    res_owned_pref = optimizer.run_optimization(
        items, {}, [], [], entries, io.StringIO(), 34, 4,
        max_search_time=15,
        owned_names={"Owned Cloak"},
        owned_preference_mode="prefer",
        unowned_item_penalty=1.0,
    )
    assert res_owned_pref["success"] is True
    assert res_owned_pref["slots"]["Cloak"]["item"]["name"] == "Owned Cloak"

    res_raid_pen = optimizer.run_optimization(
        items, {}, [], [], entries, io.StringIO(), 34, 4,
        max_search_time=15,
        raid_item_penalty=1.0,
    )
    assert res_raid_pen["success"] is True
    assert res_raid_pen["slots"]["Cloak"]["item"]["name"] == "Owned Cloak"


def test_swap_set_preserves_core_sets_and_limits_changes():
    items = [
        _mk_item("Base Helm", ["Helmet"], [("Intelligence", "Enhancement", 12.0)], sets=["Mage Set"]),
        _mk_item("Base Cloak", ["Cloak"], [("PRR", "Enhancement", 25.0)], sets=["Mage Set"]),
        _mk_item("Base Boots", ["Boots"], [("Constitution", "Enhancement", 10.0)]),
        _mk_item("Upgrade Helm", ["Helmet"], [("Intelligence", "Enhancement", 16.0)]),  # breaks Mage Set
        _mk_item("Upgrade Boots", ["Boots"], [("Intelligence", "Insightful", 7.0), ("Constitution", "Enhancement", 12.0)]),
        _mk_item("Upgrade Cloak", ["Cloak"], [("Intelligence", "Quality", 4.0)]),  # breaks Mage Set
    ]
    sets = {"Mage Set": {2: [("Intelligence", "Artifact", 6.0)]}}
    entries = [optimizer.PriorityEntry("Intelligence", 1, None, 0)]
    base_equipped = {
        "Helmet": "Base Helm",
        "Cloak": "Base Cloak",
        "Boots": "Base Boots",
    }
    res = optimizer.run_swap_set(
        items, sets, [], [], entries, io.StringIO(), 34, 4,
        base_equipped=base_equipped,
        max_swapped_slots=1,
        preserve_core_sets=True,
        max_search_time=15,
    )
    assert res["success"] is True
    assert res["slots"]["Helmet"]["item"]["name"] == "Base Helm"
    assert res["slots"]["Cloak"]["item"]["name"] == "Base Cloak"
    assert res["slots"]["Boots"]["item"]["name"] == "Upgrade Boots"
    assert "Mage Set (2-piece)" in res["activeSets"]
    ss = res["swapSummary"]
    assert ss["changedSlots"] == ["Boots"]
    assert ss["swappedCount"] == 1
    assert ss["statDeltas"]["Intelligence"] == pytest.approx(7.0)
    assert ss["preservedSets"] == ["Mage Set (2-piece)"]


def test_solver_cli_swap_set_and_recalculate_inline_end_to_end():
    cat = _catalog()
    conn = catalog_source.connect(cat)
    try:
        # Find an item in the bundled catalog that has inline Craftable/Augment options with stats
        row = conn.execute(
            "SELECT name, raw_xml FROM item WHERE min_level >= 29 AND instr(raw_xml, '<ItemAugment>') > 0 AND instr(raw_xml, '<Augment>') > 0 LIMIT 1"
        ).fetchone()
        assert row is not None
        item_name, raw_xml = row
        slots, _direct_sets = catalog_source._parse_inline_slots_from_xml(
            raw_xml, ["PRR", "Intelligence", "Constitution", "Strength"], 34,
        )
        chosen_slot = next((s for s in slots if s["options"]), None)
        assert chosen_slot is not None
        opt_name = chosen_slot["options"][0]["name"]

        recalc_payload = {
            "mode": "recalculate",
            "max_level": 34,
            "stat_priorities": [
                {"stat": "Intelligence", "tier": 1},
                {"stat": "PRR", "tier": 2},
            ],
            "pre_equipped": {"Trinket": item_name} if "Trinket" in raw_xml else {"Armor": item_name} if "Armor" in raw_xml else {"Weapon1": item_name},
            "pre_filled_augments": {},
            "baseline_bonuses": [{"stat": "Intelligence", "bonus_type": "Festive", "value": 2}],
        }
        # Match actual first slot of that item from DB
        slot_row = conn.execute(
            "SELECT s.slot FROM item_slot s JOIN item i ON i.uuid = s.item_uuid WHERE i.name = ? LIMIT 1",
            (item_name,),
        ).fetchone()
        slot_name = slot_row[0] if slot_row else "Weapon1"
        if slot_name == "Ring":
            slot_name = "Ring_1"
        recalc_payload["pre_equipped"] = {slot_name: item_name}
        recalc_payload["pre_filled_augments"] = {slot_name: {chosen_slot["type"]: opt_name}}

        proc = subprocess.run(
            [str(REPO / "python" / ".venv" / "bin" / "python"), str(REPO / "python" / "solver.py")],
            input=json.dumps(recalc_payload),
            text=True,
            capture_output=True,
            cwd=str(REPO),
        )
        assert proc.returncode == 0, proc.stderr + proc.stdout
        json_line = next(line for line in proc.stdout.splitlines() if line.startswith("JSON_RESULT:"))
        data = json.loads(json_line[len("JSON_RESULT:"):])
        assert data["success"] is True
        assert data["realizedStats"]["Intelligence"] >= 2.0
        # Inline option should NOT be marked unresolved!
        assert not any(w.get("kind") == "unresolved" and opt_name in w.get("message", "") for w in data.get("warnings", []))
    finally:
        conn.close()
