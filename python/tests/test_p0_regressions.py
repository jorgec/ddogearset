"""P0 regression tests for stat-naming false positives, display-truth purity,
and non-WAL catalog readability.
"""

import sqlite3
import sys
from pathlib import Path

import pulp
import pytest

REPO = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(REPO / "python"))
sys.path.insert(0, str(REPO))

import optimizer  # noqa: E402
from rules.naming import ELEMENT_SPELL_TERMS, normalize_all_stat_names  # noqa: E402
from etl.load import build_catalog  # noqa: E402
from etl.transform import TransformResult  # noqa: E402


def test_element_spell_terms_no_false_positives():
    all_sp_priorities = [f"{ele} spellpower" for ele in ELEMENT_SPELL_TERMS]

    false_positive_cases = [
        ("HealingAmplification", None),
        ("HealingAmplification", "All"),
        ("NegativeHealingAmplification", None),
        ("HealingLore", None),
        ("HealingLore", "Positive"),
        ("LightningLore", None),
        ("SuperiorLightningResistance", "Electric"),
        ("VoidLore", None),
        ("VoidLoreNumeral", None),
        ("RadianceLore", None),
        ("Alignment Absorption", None),
        ("SpellLore", "Light/Alignment"),
        ("SpellCriticalDamage", "Light/Alignment"),
        ("SpellLore", "Rust"),
        ("SpellCriticalDamage", "Rust"),
        ("KineticLore", None),
        ("AlchemicalEarthAttunement", None),
        ("Elemental Resonance", None),
        ("Spell Resonance", None),
    ]
    for raw_type, raw_target in false_positive_cases:
        matched = normalize_all_stat_names(
            raw_type, raw_target, "", all_sp_priorities, bonus_type="Equipment"
        )
        assert matched == [], (
            f"false positive: ({raw_type!r}, {raw_target!r}) matched spellpower {matched}"
        )

    true_positive_cases = [
        ("Glaciation", None, "cold spellpower"),
        ("Combustion", None, "fire spellpower"),
        ("Magnetism", None, "electric spellpower"),
        ("Corrosion", None, "acid spellpower"),
        ("Resonance", None, "sonic spellpower"),
        ("Devotion", None, "positive spellpower"),
        ("Nullification", None, "negative spellpower"),
        ("Radiance", None, "light spellpower"),
        ("Reconstruction", None, "repair spellpower"),
        ("Impulse", None, "force spellpower"),
        ("Power of the Silver Flame", None, "positive spellpower"),
        ("Potency", None, "cold spellpower"),
        ("UniversalSpellPower", None, "force spellpower"),
    ]
    for raw_type, raw_target, expected_prio in true_positive_cases:
        matched = normalize_all_stat_names(
            raw_type, raw_target, "", all_sp_priorities, bonus_type="Equipment"
        )
        assert expected_prio in matched, (
            f"missing true positive: ({raw_type!r}, {raw_target!r}) -> {matched}"
        )


def test_catalog_stat_table_zero_spellpower_false_positives():
    import catalog_source
    resolved = catalog_source.resolve_catalog_file([REPO / "bundled" / "darwin-arm64" / "catalog.db"])
    if not resolved:
        pytest.skip("bundled darwin-arm64 catalog not present")
    catalog_path = Path(resolved)

    all_sp_priorities = [f"{ele} spellpower" for ele in ELEMENT_SPELL_TERMS]
    conn = sqlite3.connect(f"file:{catalog_path}?mode=ro&immutable=1", uri=True)
    try:
        rows = conn.execute("SELECT raw_type, raw_target FROM stat").fetchall()
    finally:
        conn.close()

    non_power_markers = (
        "lore",
        "amplification",
        "criticaldamage",
        "critical damage",
        "intensity",
        "resistance",
        "absorption",
        "attunement",
    )
    bad = []
    for raw_type, raw_target in rows:
        rt_lower = (raw_type or "").lower()
        if any(m in rt_lower for m in non_power_markers) or rt_lower in (
            "elemental resonance",
            "spell resonance",
        ):
            matched = normalize_all_stat_names(
                raw_type, raw_target, "", all_sp_priorities, bonus_type="Equipment"
            )
            if matched:
                bad.append((raw_type, raw_target, matched))
    assert bad == [], f"catalog stat rows falsely matched spellpower: {bad}"


def test_build_sources_preserves_exact_spellpower_values():
    items = [
        {
            "name": "Multi Element Stick",
            "file": "multi.item",
            "slots": ["Weapon1"],
            "buffs": [
                ("fire spellpower", "Equipment", 150.0),
                ("cold spellpower", "Equipment", 150.0),
            ],
            "sets": [],
            "augments": [],
            "minor": False,
            "is_raid": False,
            "pack": None,
            "ml": 34,
        }
    ]
    augments = [
        {
            "name": "Ruby of Combustion",
            "types": ["Red"],
            "buffs": [("fire spellpower", "Equipment", 120.0)],
            "ml": 30,
        }
    ]
    x = {(0, "Weapon1"): pulp.LpVariable("x_0", cat="Binary")}
    y = {(0, 0, "Red"): pulp.LpVariable("y_0", cat="Binary")}
    sources = optimizer.build_sources(items, {}, augments, [], x, y, {}, {}, {})

    item_vals = [val for val, _v, name, kind in sources[("fire spellpower", "Equipment")] if kind == "item"]
    aug_vals = [val for val, _v, name, kind in sources[("fire spellpower", "Equipment")] if kind == "augment"]
    assert item_vals == [150.0]
    assert aug_vals == [120.0]


def test_etl_catalog_is_non_wal_and_readable_mode_ro(tmp_path):
    out_path = tmp_path / "catalog.db"
    build_catalog(
        TransformResult(),
        out_path,
        registry_path=tmp_path / "missing_registry.json",
        ddobuilder_commit="deadbeef",
        etl_version="test",
        source_file_count=0,
        min_app_version="0.5.0",
        catalog_version=1,
        built_at="2026-11-27T00:00:00Z",
        ddobuilder_version="2.0.0.87",
    )

    conn = sqlite3.connect(f"file:{out_path}?mode=ro", uri=True)
    try:
        journal = conn.execute("PRAGMA journal_mode").fetchone()
        assert journal == ("delete",)
        meta = conn.execute("SELECT catalog_version FROM catalog_meta WHERE id = 1").fetchone()
        assert meta == (1,)
        for tbl in ("item", "augment", "filigree", "gear_set"):
            ddl_sql = conn.execute(
                "SELECT sql FROM sqlite_master WHERE type='table' AND name=?",
                (tbl,),
            ).fetchone()[0]
            assert "WITHOUT ROWID" not in ddl_sql.upper()
    finally:
        conn.close()
