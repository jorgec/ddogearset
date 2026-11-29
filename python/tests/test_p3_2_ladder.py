"""Phase P3-2 tests for multi-breakpoint leveling ladders and carry-forward synergy."""

import io
import json
import os
import subprocess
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


def _mk_item(name, slots, buffs=(), ml=10):
    return {
        "name": name,
        "file": f"{name}.item",
        "slots": list(slots),
        "buffs": list(buffs),
        "augments": [],
        "sets": [],
        "minor": False,
        "is_raid": False,
        "ml": ml,
        "pack": None,
    }


def test_carry_forward_prefers_previous_item_on_tie_and_never_degrades():
    helm_old = _mk_item("Heroic Helm", ["Helmet"], buffs=[("Strength", "Enhancement", 6.0)], ml=10)
    helm_tie = _mk_item("Evening Helm", ["Helmet"], buffs=[("Strength", "Enhancement", 6.0)], ml=20)
    entries = [optimizer.PriorityEntry("Strength", 1, None, 0)]

    res_tie = optimizer.run_optimization(
        [helm_old, helm_tie], {}, [], [], entries, io.StringIO(), 20, 4,
        max_search_time=15,
        carry_forward_items=["Heroic Helm"],
        prefer_carry_forward=True,
    )
    assert res_tie["success"] is True
    assert res_tie["slots"]["Helmet"]["item"]["name"] == "Heroic Helm"

    # Stronger higher-ML item must still beat carry-forward tie-break on Tier 1 stats.
    helm_upgrade = _mk_item("Superior Helm", ["Helmet"], buffs=[("Strength", "Enhancement", 10.0)], ml=20)
    res_up = optimizer.run_optimization(
        [helm_old, helm_upgrade], {}, [], [], entries, io.StringIO(), 20, 4,
        max_search_time=15,
        carry_forward_items=["Heroic Helm"],
        prefer_carry_forward=True,
    )
    assert res_up["success"] is True
    assert res_up["slots"]["Helmet"]["item"]["name"] == "Superior Helm"
    assert res_up["realizedStats"]["Strength"] == pytest.approx(10.0)


def test_catalog_extra_min_ml_exempt_respects_other_legality_filters():
    cat = _catalog()
    conn = catalog_source.connect(cat)
    try:
        row = conn.execute(
            "SELECT i.name, i.adventure_pack FROM item i "
            "JOIN item_slot s ON s.item_uuid = i.uuid "
            "WHERE i.min_level BETWEEN 1 AND 10 AND s.slot = 'Helmet' "
            "AND i.adventure_pack IS NOT NULL AND i.adventure_pack != '' "
            "AND instr(i.name, 'Gem of Many Facets') = 0 "
            "LIMIT 1"
        ).fetchone()
        assert row is not None
        low_helm, pack_name = row

        without_exempt = catalog_source.parse_items(
            conn, 30, ["Strength"], "", [], [], True, "",
            min_ml=20,
        )
        assert low_helm not in {it["name"] for it in without_exempt}

        with_exempt = catalog_source.parse_items(
            conn, 30, ["Strength"], "", [], [], True, "",
            min_ml=20,
            extra_min_ml_exempt_names=[low_helm],
        )
        assert low_helm in {it["name"] for it in with_exempt}

        with_pack_excluded = catalog_source.parse_items(
            conn, 30, ["Strength"], "", [], [], True, "",
            excluded_packs=[pack_name],
            min_ml=20,
            extra_min_ml_exempt_names=[low_helm],
        )
        assert low_helm not in {it["name"] for it in with_pack_excluded}
    finally:
        conn.close()


def test_recalculate_rejects_ladder_fields():
    assert "ladder_breakpoints" in solver.restrictions_present({"ladder_breakpoints": [5, 15, 34]})
    assert "prefer_carry_forward" in solver.restrictions_present({"prefer_carry_forward": True})
    assert solver.restrictions_present({"ladder_breakpoints": [], "prefer_carry_forward": False}) == []


def test_solver_cli_leveling_ladder_end_to_end():
    cat = _catalog()
    conn = catalog_source.connect(cat)
    try:
        # Pick a high-ML item to verify pre_equipped locks at ML 32+ do not break ML 15 milestone.
        row = conn.execute(
            "SELECT i.name, s.slot FROM item i JOIN item_slot s ON s.item_uuid = i.uuid "
            "WHERE i.min_level >= 32 AND s.slot = 'Helmet' LIMIT 1"
        ).fetchone()
        assert row is not None
        high_helm = row[0]

        payload = {
            "mode": "leveling_ladder",
            "ladder_breakpoints": [29, 15, 34, 15],  # deliberately unsorted + duplicate
            "prefer_carry_forward": True,
            "build_type": "Melee",
            "weapon_style": "Two Handed Fighting",
            "armor_restriction": "Light",
            "max_search_time": 30,
            "raid_item_limit": 2,
            "pre_equipped": {"Helmet": high_helm},
            "stat_priorities": [
                {"stat": "Strength", "tier": 1},
                {"stat": "PRR", "tier": 2},
                {"stat": "Constitution", "tier": 3},
            ],
        }
        proc = subprocess.run(
            [str(REPO / "python" / ".venv" / "bin" / "python"), str(REPO / "python" / "solver.py")],
            input=json.dumps(payload),
            text=True,
            capture_output=True,
            cwd=str(REPO),
            env={**os.environ, "DDO_CATALOG_DB": str(cat)},
        )
        assert proc.returncode == 0, proc.stderr + proc.stdout
        json_line = next(line for line in proc.stdout.splitlines() if line.startswith("JSON_RESULT:"))
        data = json.loads(json_line[len("JSON_RESULT:"):])

        assert data["success"] is True
        assert data["breakpoints"] == [15, 29, 34]
        assert data["preferCarryForward"] is True
        milestones = data["milestones"]
        assert [m["level"] for m in milestones] == [15, 29, 34]
        assert all(m["success"] for m in milestones)
        # ML 15 must NOT contain the ML 32+ helmet lock; ML 34 MUST contain it.
        assert milestones[0]["result"]["slots"].get("Helmet", {}).get("item", {}).get("name") != high_helm
        assert milestones[2]["result"]["slots"]["Helmet"]["item"]["name"] == high_helm

        prog_stats = {row["stat"]: row for row in data["statProgression"]}
        assert set(prog_stats.keys()) == {"Strength", "PRR", "Constitution"}
        assert set(prog_stats["Strength"]["values"].keys()) == {"15", "29", "34"}

        fs = data["farmingSummary"]
        assert fs["totalUniqueItems"] == len(fs["items"]) > 0
        # Every unique item name appears once in farmingSummary.items
        assert len({it["name"] for it in fs["items"]}) == len(fs["items"])
        for it in fs["items"]:
            assert it["firstLevel"] <= it["lastLevel"]
            assert len(it["levels"]) >= 1
    finally:
        conn.close()
