"""Catalog-backed replacements for optimizer.py's XML parsers.

Phase 4 of docs/0.5.0/00_ETL_START_HERE.md. Same signatures, same return
shapes, same candidacy semantics as `optimizer.parse_items` /
`parse_augments` / `parse_filigrees` / `parse_sets` — but reading
`catalog.db` instead of walking 8779 XML files.

WHY THIS IS NOT IN `python/rules/`
----------------------------------
Every function here applies SEARCH RESTRICTIONS: the ML window, the armor and
weapon-style filters, excluded packs, owned-items. `python/rules/` is defined
by not knowing those exist (§7 of START_HERE). Candidacy lives with the
search, which is `optimizer.py`'s side of the line — so this module sits
beside it, and imports `rules` for naming exactly as `optimizer` does.

WHAT IS DELIBERATELY PRESERVED
------------------------------
These are bug-for-bug reproductions of the XML versions, because the Phase 1
differential snapshot proves them equal and that proof is the whole point:

* `parse_sets` / `parse_filigrees` build the full dict SKELETON (every set,
  every piece_count bucket) BEFORE filtering effects by priority, so a set
  whose effects all filter out still appears with empty buckets. Emitting only
  surviving rows drops 190 of 263 sets — measured, not theorised.
* A filigree's `set` is its FIRST `<SetBonus>` only, matching
  `findtext('SetBonus')`. The catalog stores every membership in
  `filigree_set`; this reader takes `position = 0` to stay identical. The
  richer data is there for whoever wants it (0.5.1), it just is not exposed
  through this compatibility surface.
* `effect_target.position = 0` throughout, matching the extractors'
  first-`<Item>`-only behaviour (decision 8, still open).
"""

from __future__ import annotations

import gzip
import json
import os
import shutil
import sqlite3
import tempfile
import xml.etree.ElementTree as ET
from pathlib import Path
from typing import Dict, List, Optional, Tuple

from rules.constants import (
    PROC_AUGMENT_ALIASES, PROC_BONUS_TYPE, PROC_ZERO_EFFECT_AUGMENT_NAMES,
    WEAPON_BASE_STATS,
)
from rules.extract import (
    COLORLESS_AUGMENT_NAME_PATTERN,
    EXEMPT_AUGMENT_BONUS_TYPES,
    EXEMPT_AUGMENT_TYPE_PREFIXES,
    ICONIC_LOW_ML_AUGMENTS,
    _canonical_bonus_type,
    _effect_buffs_from_node,
    is_min_ml_exempt_augment,
    wanted_weapon_stats_for,
)
from rules.naming import _is_proc_presence_flag_type, _proc_priority_match, normalize_stat_name, normalize_all_stat_names
from rules.provenance import _resolve_pack_closure

# Set by app.go (replacing DDO_DATA_PATH). Falls back to a dev-local build so
# `python solver.py` keeps working from a checkout, mirroring how base_dir
# resolution worked before.
CATALOG_ENV_VAR = "DDO_CATALOG_DB"
_DEFAULT_CATALOG = "catalog.db"
_SQL_CHUNK = 450
_LEVEL_VALUE2_RAW_TYPES = frozenset({
    "Weapon_Alacrity", "WeaponAlacrityClass", "SneakAttackDamage", "SaveBonus",
})


def resolve_catalog_file(candidate_paths) -> Optional[str]:
    """Return an existing SQLite catalog path, transparently decompressing
    sibling `<name>.gz` into a content-addressed temp file if uncompressed `.db`
    is absent."""
    env_path = os.environ.get(CATALOG_ENV_VAR)
    if env_path and os.path.exists(env_path):
        return env_path

    for cand in candidate_paths:
        if os.path.exists(cand):
            return str(cand)
        gz_path = Path(str(cand) + ".gz")
        if gz_path.exists():
            meta_path = gz_path.parent / "catalog.meta.json"
            tag = "default"
            if meta_path.exists():
                try:
                    meta = json.loads(meta_path.read_text())
                    tag = (meta.get("content_hash") or f"v{meta.get('catalog_version', '0')}")[:16]
                except Exception:
                    pass
            else:
                st = gz_path.stat()
                tag = f"{st.st_mtime_ns}_{st.st_size}"
            cache_dir = Path(tempfile.gettempdir()) / "gogearset-catalog-cache"
            cache_dir.mkdir(parents=True, exist_ok=True)
            out_db = cache_dir / f"catalog-{tag}.db"
            if not out_db.exists() or out_db.stat().st_size == 0:
                fd, tmp_name = tempfile.mkstemp(dir=str(cache_dir), suffix=".db.tmp")
                os.close(fd)
                try:
                    with gzip.open(gz_path, "rb") as src, open(tmp_name, "wb") as dst:
                        shutil.copyfileobj(src, dst)
                    os.replace(tmp_name, out_db)
                finally:
                    if os.path.exists(tmp_name):
                        os.unlink(tmp_name)
            return str(out_db)
    return None


def catalog_path() -> str:
    return os.environ.get(CATALOG_ENV_VAR) or _DEFAULT_CATALOG


def _chunks(seq, size: int = _SQL_CHUNK):
    uniq = list(dict.fromkeys(seq))
    for i in range(0, len(uniq), size):
        yield uniq[i:i + size]


def connect(path: Optional[str] = None) -> sqlite3.Connection:
    """Read-only, immutable. `immutable=1` is honest — nothing writes the
    catalog while the app runs — and lets SQLite skip locking entirely
    (START_HERE §5.2.3)."""
    p = path or catalog_path()
    if not os.path.exists(p):
        raise FileNotFoundError(
            f"catalog not found at {p!r}. Set {CATALOG_ENV_VAR}, or build one "
            f"with `python -m etl` (see docs/0.5.0/00_ETL_START_HERE.md)."
        )
    return sqlite3.connect(f"file:{p}?mode=ro&immutable=1", uri=True)


def _buffs(raw_type, raw_target, bonus_type, value, priorities,
           wanted_weapon_stats=None, with_raw=False):
    """(stat, bonus_type, value[, (raw_type, raw_target)]) for all priorities
    claimed by this raw buff."""
    b_type = _canonical_bonus_type(bonus_type)
    if raw_type in WEAPON_BASE_STATS:
        if not wanted_weapon_stats:
            return []
        user_name = wanted_weapon_stats.get(raw_type)
        if not user_name:
            return []
        entry = (user_name, b_type, value)
        return [(entry, (raw_type, None))] if with_raw else [entry]

    if b_type == PROC_BONUS_TYPE and _is_proc_presence_flag_type(raw_type):
        proc_stat = _proc_priority_match(raw_type, priorities)
        if not proc_stat:
            return []
        entry = (proc_stat, PROC_BONUS_TYPE, 1.0)
        return [(entry, (raw_type, None))] if with_raw else [entry]

    stats = normalize_all_stat_names(raw_type, raw_target, "", priorities,
                                     bonus_type=b_type)
    if with_raw:
        return [((st, b_type, value), (raw_type, raw_target)) for st in stats]
    return [(st, b_type, value) for st in stats]


def _buff(raw_type, raw_target, bonus_type, value, priorities, wanted_weapon_stats=None):
    """One (stat, bonus_type, value) triple, or None if no priority claims it."""
    res = _buffs(raw_type, raw_target, bonus_type, value, priorities, wanted_weapon_stats)
    return res[0] if res else None


def _load_item_children(conn, items: Dict[str, dict], include_effects: bool = True) -> None:
    uuids = list(items.keys())
    if not uuids:
        return
    for batch in _chunks(uuids):
        ph = ",".join("?" * len(batch))
        for item_uuid, colour in conn.execute(
            f"SELECT item_uuid, colour FROM item_augment_slot WHERE item_uuid IN ({ph}) "
            f"ORDER BY item_uuid, position",
            batch,
        ):
            items[item_uuid]['augments'].append(colour)
        for item_uuid, set_name in conn.execute(
            f"SELECT its.item_uuid, gs.name FROM item_set its "
            f"JOIN gear_set gs ON gs.uuid = its.set_uuid "
            f"WHERE its.item_uuid IN ({ph})",
            batch,
        ):
            items[item_uuid]['sets'].append(set_name)
        if include_effects:
            for item_uuid, bonus_type, value, raw_type, raw_target in conn.execute(
                f"SELECT ef.source_uuid, ef.bonus_type, ef.value, s.raw_type, s.raw_target "
                f"FROM effect ef "
                f"JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0 "
                f"JOIN stat s ON s.uuid = et.stat_uuid "
                f"WHERE ef.source_uuid IN ({ph}) "
                f"ORDER BY ef.source_uuid, ef.ordinal",
                batch,
            ):
                items[item_uuid]['raw_buffs'].append((raw_type, raw_target, bonus_type, value))


def _load_items(conn) -> Dict[str, dict]:
    items: Dict[str, dict] = {}
    for (uuid_, name, source_file, ml, weapon_type, damage_type, armor_type,
         is_minor, is_raid, craftable_family, pack, drop_loc) in conn.execute("""
        SELECT uuid, name, source_file, min_level, weapon_type, damage_type,
               armor_type, is_minor_artifact, is_raid, craftable_family,
               adventure_pack, drop_location
        FROM item
    """):
        items[uuid_] = {
            'name': name, 'file': source_file, 'ml': ml,
            'weapon_type': weapon_type, 'damage_type': damage_type,
            'armor_type': armor_type, 'minor': bool(is_minor),
            'is_raid': bool(is_raid), 'craftable_family': bool(craftable_family),
            'pack': pack, 'drop_location': drop_loc or '',
            'slots': [], 'augments': [], 'sets': [], 'raw_buffs': [],
        }

    for item_uuid, slot in conn.execute("SELECT item_uuid, slot FROM item_slot"):
        items[item_uuid]['slots'].append(slot)
    _load_item_children(conn, items, include_effects=True)
    return items


SHIELD_WEAPON_TYPES = frozenset({
    "buckler", "small shield", "large shield", "tower shield",
})
UNLIMITED_MDB_TYPES = frozenset({
    "cloth", "docent", "buckler", "small shield", "large shield", "orb",
})

# Sanitize known upstream XML typo in DDOBuilderV2 ("The Fury's Rage" min_level=318 -> 18).
_AUGMENT_ML_OVERRIDES = {
    "the fury's rage": 18,
}


def _effective_augment_ml(name: str, ml: int) -> int:
    return _AUGMENT_ML_OVERRIDES.get((name or '').strip().lower(), ml)


def _normalize_grant_color(raw: str) -> str:
    cleaned = (raw or '').strip()
    if cleaned.lower() == 'colroless':
        return 'Colorless'
    return cleaned


def _parse_armor_metrics_from_xml(
    raw_xml: Optional[str],
    armor_type: Optional[str],
    weapon_type: Optional[str],
) -> Tuple[int, Optional[int]]:
    """Return `(asf, max_dex_bonus_or_none)` from item XML."""
    asf = 0
    mdb_raw = None
    if raw_xml:
        try:
            root = ET.fromstring(raw_xml)
            asf_txt = root.findtext('ArcaneSpellFailure')
            if asf_txt is not None and asf_txt.strip():
                asf = int(float(asf_txt.strip()))
            mdb_txt = root.findtext('MaximumDexterityBonus')
            if mdb_txt is not None and mdb_txt.strip():
                mdb_raw = int(float(mdb_txt.strip()))
        except (ET.ParseError, ValueError, TypeError):
            pass

    a_l = (armor_type or '').strip().lower()
    w_l = (weapon_type or '').strip().lower()
    if a_l in UNLIMITED_MDB_TYPES or w_l in UNLIMITED_MDB_TYPES:
        return asf, None
    return asf, mdb_raw


def _parse_augment_set_info(raw_xml: Optional[str]) -> Tuple[List[str], bool]:
    if not raw_xml or ('SetBonus' not in raw_xml and 'SuppressSetBonus' not in raw_xml):
        return [], False
    try:
        root = ET.fromstring(raw_xml)
    except ET.ParseError:
        return [], False
    sets = [s.text.strip() for s in root.findall('SetBonus') if s.text and s.text.strip()]
    suppress = root.find('SuppressSetBonus') is not None
    return sets, suppress


def _parse_inline_slots_from_xml(
    raw_xml: str,
    priorities,
    max_ml: int,
    *,
    keep_unmatched: bool = False,
    pre_filled_names: Optional[set] = None,
) -> Tuple[List[dict], Optional[List[str]]]:
    """Parse `<ItemAugment><Augment>` craftable choices from item XML.

    Returns `(inline_slots, direct_sets_override_or_none)`. When any inline choice
    contains `<SetBonus>`, returns top-level `root.findall('SetBonus')` so nested
    set tags are not leaked into native item sets.
    """
    try:
        root = ET.fromstring(raw_xml)
    except ET.ParseError:
        return [], None

    inline_slots: List[dict] = []
    has_inline_set_bonus = False
    pre_l = {n.strip().lower() for n in (pre_filled_names or set())}

    for ia_pos, ia_node in enumerate(root.findall('ItemAugment')):
        opt_nodes = ia_node.findall('Augment')
        if not opt_nodes:
            continue
        ia_type = (ia_node.findtext('Type') or '').strip()
        options: List[dict] = []
        for aug_node in opt_nodes:
            opt_name = (aug_node.findtext('Name') or '').strip()
            if not opt_name:
                continue
            ml_txt = aug_node.findtext('MinLevel')
            try:
                opt_ml = int(float(ml_txt.strip())) if ml_txt and ml_txt.strip() else 0
            except (ValueError, TypeError):
                opt_ml = 0
            if opt_ml > max_ml and opt_name.lower() not in pre_l:
                continue

            buffs = []
            for ef in aug_node.findall('Effect'):
                buffs.extend(_effect_buffs_from_node(ef, priorities, keep_unmatched=keep_unmatched))

            name_l = opt_name.lower()
            has_proc = any(b[1] == PROC_BONUS_TYPE for b in buffs)
            if not has_proc and name_l in PROC_ZERO_EFFECT_AUGMENT_NAMES:
                ps = _proc_priority_match(opt_name, priorities)
                if ps:
                    buffs.append((ps, PROC_BONUS_TYPE, 1.0))
                    has_proc = True
            if not has_proc:
                alias_proc = PROC_AUGMENT_ALIASES.get(name_l)
                if alias_proc:
                    ps = _proc_priority_match(alias_proc, priorities)
                    if ps:
                        buffs.append((ps, PROC_BONUS_TYPE, 1.0))

            opt_sets = [s.text.strip() for s in aug_node.findall('SetBonus') if s.text and s.text.strip()]
            if opt_sets:
                has_inline_set_bonus = True

            grants = []
            for tag in ('GrantAugment', 'AddAugment'):
                for g in aug_node.findall(tag):
                    if g.text and g.text.strip():
                        grants.append(_normalize_grant_color(g.text))

            options.append({
                'name': opt_name,
                'ml': opt_ml,
                'buffs': buffs,
                'sets': opt_sets,
                'grant_augments': grants,
            })

        if options:
            inline_slots.append({
                'pos': ia_pos,
                'type': ia_type,
                'options': options,
            })

    direct_sets = None
    if has_inline_set_bonus:
        direct_sets = [s.text.strip() for s in root.findall('SetBonus') if s.text and s.text.strip()]
    return inline_slots, direct_sets


def parse_items(catalog, max_ml, priorities, allowed_armor, allowed_w1_list,
                allowed_w2_list, allow_gomf, art_slot_input, excluded_packs=None,
                pre_equipped_names=None, min_ml=None, owned_names=None,
                excluded_items=None, *,
                allowed_armor_types=None,
                max_asf=None,
                min_max_dex=None,
                require_centered=False,
                include_inline_augments=False,
                extra_min_ml_exempt_names=None) -> List[dict]:
    """SQL-filtered item loader preserving optimizer.parse_items semantics."""
    if min_ml is None:
        min_ml = max(0, max_ml - 10)
    pre_eq_list = [n for n in dict.fromkeys(pre_equipped_names or []) if (n or '').strip()]
    pre_eq_lower = {n.strip().lower() for n in pre_eq_list}
    exempt_min_ml_lower = {
        n.strip().lower() for n in (extra_min_ml_exempt_names or ()) if (n or '').strip()
    } - pre_eq_lower
    owned_lower = {n.strip().lower() for n in owned_names if n and n.strip()} if owned_names is not None else None
    excluded_lower = {n.strip().lower() for n in (excluded_items or []) if n and n.strip()}
    need_armor_xml = (max_asf is not None) or (min_max_dex is not None)

    conn = catalog if isinstance(catalog, sqlite3.Connection) else connect(catalog)
    try:
        # Stage 1: push coarse ML, pre-equipped, GoMF, and direct pack filters into SQLite.
        where_clauses = []
        params = []
        ml_clauses = ["min_level BETWEEN ? AND ?"]
        ml_params = [min_ml, max_ml]
        too_many_pre = len(pre_eq_lower) > _SQL_CHUNK
        if pre_eq_lower and not too_many_pre:
            ph_pre = ",".join("?" * len(pre_eq_lower))
            ml_clauses.append(f"lower(name) IN ({ph_pre})")
            ml_params.extend(sorted(pre_eq_lower))
        if exempt_min_ml_lower:
            if len(exempt_min_ml_lower) <= _SQL_CHUNK:
                ph_ex = ",".join("?" * len(exempt_min_ml_lower))
                ml_clauses.append(f"(min_level <= ? AND lower(name) IN ({ph_ex}))")
                ml_params.append(max_ml)
                ml_params.extend(sorted(exempt_min_ml_lower))
            else:
                ml_clauses = ["min_level <= ?"]
                ml_params = [max_ml]
        if not too_many_pre:
            where_clauses.append("(" + " OR ".join(ml_clauses) + ")")
            params.extend(ml_params)

        if not allow_gomf:
            if pre_eq_list and len(pre_eq_list) <= _SQL_CHUNK:
                ph_pre = ",".join("?" * len(pre_eq_list))
                where_clauses.append(
                    f"(instr(name, 'Gem of Many Facets') = 0 OR lower(name) IN ({ph_pre}))"
                )
                params.extend(sorted(pre_eq_lower))
            elif not pre_eq_list:
                where_clauses.append("instr(name, 'Gem of Many Facets') = 0")

        excluded_packs_set = set(excluded_packs) if excluded_packs else set()
        if excluded_packs_set and len(excluded_packs_set) <= 200 and not pre_eq_list:
            ph_pk = ",".join("?" * len(excluded_packs_set))
            where_clauses.append(
                f"(adventure_pack IS NULL OR adventure_pack NOT IN ({ph_pk}))"
            )
            params.extend(sorted(excluded_packs_set))

        xml_expr = (
            "CASE WHEN (armor_type IS NOT NULL AND armor_type != '') "
            "OR lower(coalesce(weapon_type, '')) IN ('buckler','small shield','large shield','tower shield') "
            "THEN raw_xml ELSE '' END"
            if need_armor_xml else "''"
        )
        sql = (
            "SELECT uuid, name, source_file, min_level, weapon_type, damage_type, "
            "armor_type, is_minor_artifact, is_raid, craftable_family, "
            f"adventure_pack, drop_location, {xml_expr} FROM item"
        )
        if where_clauses:
            sql += " WHERE " + " AND ".join(where_clauses)

        raw_items: Dict[str, dict] = {}
        for (uuid_, name, source_file, ml, weapon_type, damage_type, armor_type,
             is_minor, is_raid, craftable_family, pack, drop_loc, armor_xml) in conn.execute(sql, params):
            raw_items[uuid_] = {
                'name': name, 'file': source_file, 'ml': ml,
                'weapon_type': weapon_type, 'damage_type': damage_type,
                'armor_type': armor_type, 'minor': bool(is_minor),
                'is_raid': bool(is_raid), 'craftable_family': bool(craftable_family),
                'pack': pack, 'drop_location': drop_loc or '',
                'armor_xml': armor_xml or '',
                'slots': [], 'augments': [], 'sets': [], 'raw_buffs': [],
            }

        for batch in _chunks(raw_items.keys()):
            ph = ",".join("?" * len(batch))
            for item_uuid, slot in conn.execute(
                f"SELECT item_uuid, slot FROM item_slot WHERE item_uuid IN ({ph})",
                batch,
            ):
                raw_items[item_uuid]['slots'].append(slot)

        all_drop_locations = {}
        pack_lookup = {}
        if excluded_packs_set:
            for nm, dl, pk in conn.execute(
                "SELECT name, drop_location, adventure_pack FROM item"
            ):
                all_drop_locations[nm] = dl or ''
                if pk:
                    pack_lookup[nm] = pk

        allowed_armor_norm = allowed_armor.strip().lower() if allowed_armor else None
        allowed_armor_list = {
            a.strip().lower() for a in (allowed_armor_types or [])
            if a and a.strip() and a.strip().lower() != 'any'
        }
        wanted_weapon_stats = wanted_weapon_stats_for(priorities)

        force_dino = False
        if art_slot_input:
            art_slot_input = art_slot_input.lower().strip()
            if '(dino)' in art_slot_input:
                force_dino = True
                art_slot_input = art_slot_input.replace('(dino)', '').strip()
            if art_slot_input == 'any':
                art_slot_input = ''

        pack_closure_memo = {}
        surviving: Dict[str, dict] = {}
        for uuid_, it in raw_items.items():
            name = it['name']
            name_l = name.strip().lower()
            is_pre_equipped = name_l in pre_eq_lower

            if not is_pre_equipped:
                if it['ml'] > max_ml or (it['ml'] < min_ml and name_l not in exempt_min_ml_lower):
                    continue
                if not allow_gomf and "Gem of Many Facets" in name:
                    continue
                if excluded_lower and name_l in excluded_lower:
                    continue

            weapon_type = it['weapon_type']
            armor_type = it['armor_type']
            is_minor = it['minor']
            slots = list(it['slots'])
            if not slots:
                continue
            original_slots = slots.copy()

            asf = 0
            mdb = None
            is_shield = (weapon_type or '').strip().lower() in SHIELD_WEAPON_TYPES
            if need_armor_xml and (('Armor' in slots) or ('Weapon2' in slots and is_shield)):
                asf, mdb = _parse_armor_metrics_from_xml(it['armor_xml'], armor_type, weapon_type)

            if not is_pre_equipped:
                if is_minor and art_slot_input:
                    matched_slots = [s for s in slots if art_slot_input in s.lower()]
                    if not matched_slots:
                        continue
                    if force_dino and 'dinosaur bone' not in name.lower():
                        continue
                    slots = matched_slots
                elif is_minor and force_dino and not art_slot_input:
                    if 'dinosaur bone' not in name.lower():
                        continue

                w_type_lower = (weapon_type or '').lower()
                if 'Weapon1' in slots:
                    if allowed_w1_list and w_type_lower not in allowed_w1_list:
                        slots.remove('Weapon1')
                if 'Weapon2' in slots:
                    if allowed_w2_list:
                        if 'none' in allowed_w2_list:
                            slots.remove('Weapon2')
                        elif w_type_lower not in allowed_w2_list:
                            slots.remove('Weapon2')
                    if 'Weapon2' in slots and is_shield:
                        if require_centered:
                            slots.remove('Weapon2')
                        elif max_asf is not None and asf > max_asf:
                            slots.remove('Weapon2')
                        elif min_max_dex is not None and mdb is not None and mdb < min_max_dex:
                            slots.remove('Weapon2')

                if 'Armor' in slots:
                    at_l = (armor_type or '').strip().lower()
                    if allowed_armor_list:
                        if not at_l or at_l not in allowed_armor_list:
                            slots.remove('Armor')
                    elif allowed_armor_norm:
                        if not at_l or allowed_armor_norm not in at_l:
                            slots.remove('Armor')
                    if 'Armor' in slots and require_centered and at_l != 'cloth':
                        slots.remove('Armor')
                    if 'Armor' in slots and max_asf is not None and asf > max_asf:
                        slots.remove('Armor')
                    if 'Armor' in slots and min_max_dex is not None and mdb is not None and mdb < min_max_dex:
                        slots.remove('Armor')

            if not slots:
                slots = original_slots if is_pre_equipped else []
                if not slots:
                    continue

            if not is_pre_equipped and excluded_packs_set and it['pack'] in excluded_packs_set:
                continue
            if not is_pre_equipped and excluded_packs_set and not it['pack']:
                required_packs = _resolve_pack_closure(
                    name, it['drop_location'], all_drop_locations,
                    pack_lookup, pack_closure_memo)
                if required_packs & excluded_packs_set:
                    continue
            if not is_pre_equipped and owned_lower is not None and name_l not in owned_lower:
                continue

            it['slots'] = slots
            if max_asf is not None and (('Armor' in slots) or ('Weapon2' in slots and is_shield)):
                it['asf'] = asf
            surviving[uuid_] = it

        # Stage 2: load child tables (augments, sets, effects) ONLY for surviving items.
        _load_item_children(conn, surviving, include_effects=True)

        if include_inline_augments and surviving:
            for batch in _chunks(surviving.keys()):
                ph = ",".join("?" * len(batch))
                for item_uuid, raw_xml in conn.execute(
                    f"SELECT uuid, raw_xml FROM item WHERE uuid IN ({ph}) AND instr(raw_xml, '<Augment>') > 0",
                    batch,
                ):
                    slots_parsed, direct_sets = _parse_inline_slots_from_xml(
                        raw_xml, priorities, max_ml, keep_unmatched=False
                    )
                    if slots_parsed:
                        surviving[item_uuid]['inline_slots'] = slots_parsed
                    if direct_sets is not None:
                        surviving[item_uuid]['sets'] = direct_sets
    finally:
        if not isinstance(catalog, sqlite3.Connection):
            conn.close()

    out = []
    for it in surviving.values():
        buffs = []
        for raw_type, raw_target, bonus_type, value in it['raw_buffs']:
            for b in _buffs(raw_type, raw_target, bonus_type, value, priorities,
                           wanted_weapon_stats=wanted_weapon_stats):
                buffs.append(b)

        entry = {
            'name': it['name'], 'file': it['file'], 'slots': it['slots'], 'buffs': buffs,
            'sets': it['sets'], 'augments': it['augments'], 'minor': it['minor'],
            'is_raid': it['is_raid'], 'pack': it['pack'], 'ml': it['ml'],
            'weapon_type': it['weapon_type'], 'damage_type': it['damage_type'],
            'craftable_family': it['craftable_family'],
        }
        if 'asf' in it:
            entry['asf'] = it['asf']
        if 'inline_slots' in it:
            entry['inline_slots'] = it['inline_slots']
        out.append(entry)
    return out


def _parse_augment_types(raw_xml: Optional[str], fallback_colour: str) -> List[str]:
    if raw_xml:
        try:
            root = ET.fromstring(raw_xml)
            types = [t.text.strip() for t in root.findall('Type') if t.text and t.text.strip()]
            if types:
                return types
        except ET.ParseError:
            pass
    return [fallback_colour] if fallback_colour else []


def _resolve_level_values_with_ml(
    raw_xml: str, max_level: int
) -> Optional[Tuple[float, Optional[float], int]]:
    """For `<ChooseLevel/>`, return `(val1, val2_or_none, chosen_level)` at `max_level`."""
    try:
        aug_node = ET.fromstring(raw_xml)
    except ET.ParseError:
        return None
    if aug_node.find('ChooseLevel') is None:
        return None
    levels_text = aug_node.findtext('Levels')
    values_text = aug_node.findtext('LevelValue')
    if not levels_text or not values_text:
        return None
    try:
        levels = [int(x) for x in levels_text.strip().split()]
        values = [float(x) for x in values_text.strip().split()]
    except (ValueError, TypeError):
        return None
    if len(levels) != len(values) or not levels:
        return None
    v2_text = aug_node.findtext('LevelValue2')
    values2 = None
    if v2_text:
        try:
            parsed2 = [float(x) for x in v2_text.strip().split()]
            if len(parsed2) == len(levels):
                values2 = parsed2
        except (ValueError, TypeError):
            values2 = None

    best_idx = None
    for idx, lvl in enumerate(levels):
        if lvl <= max_level:
            best_idx = idx
    if best_idx is None:
        return None
    return values[best_idx], (values2[best_idx] if values2 is not None else None), levels[best_idx]


def _resolve_level_values(raw_xml: str, max_level: int) -> Optional[Tuple[float, Optional[float]]]:
    """For an augment with <ChooseLevel/>, return `(val1, val2_or_none)` at `max_level`."""
    resolved = _resolve_level_values_with_ml(raw_xml, max_level)
    return (resolved[0], resolved[1]) if resolved is not None else None


def _resolve_level_value(raw_xml: str, max_level: int) -> Optional[float]:
    resolved = _resolve_level_values(raw_xml, max_level)
    return resolved[0] if resolved is not None else None


def parse_augments(catalog, max_ml, priorities, pre_filled_augment_names=None,
                   min_ml=None, owned_names=None, max_level=None, *,
                   include_set_augments=False, include_ml=False) -> List[dict]:
    """SQL-filtered augment loader with multi-<Type>, LevelValue2, and low-ML exemptions."""
    if min_ml is None:
        min_ml = max(0, max_ml - 10)
    pre_filled_list = [n for n in dict.fromkeys(pre_filled_augment_names or []) if (n or '').strip()]
    pre_filled_lower = {n.strip().lower() for n in pre_filled_list}
    owned_lower = {n.strip().lower() for n in owned_names if n and n.strip()} if owned_names is not None else None

    conn = catalog if isinstance(catalog, sqlite3.Connection) else connect(catalog)
    try:
        augs: Dict[str, dict] = {}
        # Push coarse filter into SQLite while retaining ChooseLevel and low-ML exempt rows.
        clauses = ["(min_level BETWEEN ? AND ?)"]
        params: List = [min_ml, max_ml]
        if max_level is not None:
            clauses.append("instr(raw_xml, '<ChooseLevel') > 0")
        if include_set_augments:
            clauses.append("(instr(raw_xml, '<SetBonus>') > 0 AND (min_level <= ? OR lower(name) = \"the fury's rage\"))")
            params.append(max_ml)
        if pre_filled_list and len(pre_filled_list) <= _SQL_CHUNK:
            ph_pre = ",".join("?" * len(pre_filled_list))
            clauses.append(f"lower(name) IN ({ph_pre})")
            params.extend(sorted(pre_filled_lower))

        if min_ml > 0:
            iconic_ph = ",".join("?" * len(ICONIC_LOW_ML_AUGMENTS))
            prefix_sql = " OR ".join(f"lower(colour) LIKE '{p}%'" for p in EXEMPT_AUGMENT_TYPE_PREFIXES)
            bt_ph = ",".join("?" * len(EXEMPT_AUGMENT_BONUS_TYPES))
            clauses.append(
                f"(min_level <= ? AND ("
                f"lower(name) IN ({iconic_ph}) OR {prefix_sql} OR "
                f"EXISTS (SELECT 1 FROM effect ef WHERE ef.source_uuid = augment.uuid "
                f"AND lower(ef.bonus_type) IN ({bt_ph}))"
                f"))"
            )
            params.append(max_ml)
            params.extend(sorted(ICONIC_LOW_ML_AUGMENTS))
            params.extend(sorted(EXEMPT_AUGMENT_BONUS_TYPES))

        sql = "SELECT uuid, name, colour, min_level, raw_xml FROM augment"
        if not pre_filled_list or len(pre_filled_list) <= _SQL_CHUNK:
            sql += " WHERE " + " OR ".join(clauses)
            rows = conn.execute(sql, params)
        else:
            rows = conn.execute(sql)

        for uuid_, name, colour, ml, raw_xml in rows:
            types = _parse_augment_types(raw_xml, colour)
            eff_ml = _effective_augment_ml(name, ml)
            augs[uuid_] = {
                'name': name, 'type': colour, 'types': types,
                'ml': eff_ml, 'raw_xml': raw_xml, 'raw_buffs': [],
            }

        for batch in _chunks(augs.keys()):
            ph = ",".join("?" * len(batch))
            for aug_uuid, bonus_type, value, raw_type, raw_target in conn.execute(
                f"SELECT ef.source_uuid, ef.bonus_type, ef.value, s.raw_type, s.raw_target "
                f"FROM effect ef "
                f"JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0 "
                f"JOIN stat s ON s.uuid = et.stat_uuid "
                f"WHERE ef.source_uuid IN ({ph}) "
                f"ORDER BY ef.source_uuid, ef.ordinal",
                batch,
            ):
                augs[aug_uuid]['raw_buffs'].append((raw_type, raw_target, bonus_type, value))
    finally:
        if not isinstance(catalog, sqlite3.Connection):
            conn.close()

    out = []
    for a in augs.values():
        name = a['name']
        name_lower = name.strip().lower()
        is_pre_filled = name_lower in pre_filled_lower

        level_values = None
        if max_level is not None and a.get('raw_xml'):
            level_values = _resolve_level_values_with_ml(a['raw_xml'], max_level)

        is_level_scaled = level_values is not None

        if not is_pre_filled and owned_lower is not None and name_lower not in owned_lower:
            continue

        buffs = []
        raw_pairs = []
        for raw_type, raw_target, bonus_type, value in a['raw_buffs']:
            if is_level_scaled:
                v1, v2, _chosen_lvl = level_values
                effective_value = v2 if (v2 is not None and raw_type in _LEVEL_VALUE2_RAW_TYPES) else v1
            else:
                effective_value = value
            for b, raw_p in _buffs(raw_type, raw_target, bonus_type, effective_value,
                                    priorities, with_raw=True):
                buffs.append(b)
                raw_pairs.append(raw_p)

        aug_sets, aug_suppress = ([], False)
        if include_set_augments and a.get('raw_xml'):
            aug_sets, aug_suppress = _parse_augment_set_info(a['raw_xml'])

        raw_bonus_tuples = [(rt, _canonical_bonus_type(bt), val) for rt, _r, bt, val in a['raw_buffs']]
        exempt = is_min_ml_exempt_augment(name, a['types'], buffs or raw_bonus_tuples)
        if include_set_augments and aug_sets:
            exempt = True

        if not is_pre_filled and not is_level_scaled:
            if a['ml'] > max_ml:
                continue
            if a['ml'] < min_ml and not exempt:
                continue

        has_proc = any(b[1] == PROC_BONUS_TYPE for b in buffs)
        if not has_proc and name_lower in PROC_ZERO_EFFECT_AUGMENT_NAMES:
            proc_stat = _proc_priority_match(name, priorities)
            if proc_stat:
                buffs.append((proc_stat, PROC_BONUS_TYPE, 1.0))
                has_proc = True

        if not has_proc:
            alias_proc = PROC_AUGMENT_ALIASES.get(name_lower)
            if alias_proc:
                proc_stat = _proc_priority_match(alias_proc, priorities)
                if proc_stat:
                    buffs.append((proc_stat, PROC_BONUS_TYPE, 1.0))

        if buffs or is_pre_filled or (include_set_augments and aug_sets):
            entry = {'name': name, 'type': a['type'], 'types': a['types'], 'buffs': buffs}
            if include_ml:
                entry['ml'] = level_values[2] if is_level_scaled else a['ml']
            if include_set_augments:
                entry['sets'] = aug_sets
                entry['suppress_set_bonus'] = aug_suppress
            out.append(entry)
    return out


def _load_tiers(conn, origin_hint: str, priorities, include_rare: bool = True) -> Dict[str, Dict[int, list]]:
    """{set_name: {piece_count: [(stat, bonus, value), ...]}}."""
    sets: Dict[str, Dict[int, list]] = {}
    for set_name, piece_count in conn.execute("""
        SELECT gs.name, st.piece_count FROM set_tier st
        JOIN gear_set gs ON gs.uuid = st.set_uuid
        WHERE st.origin_hint = ?
        ORDER BY gs.name, st.piece_count
    """, (origin_hint,)):
        sets.setdefault(set_name, {}).setdefault(piece_count, [])

    rare_clause = "" if include_rare else "AND ef.is_rare = 0"
    for set_name, piece_count, bonus_type, value, raw_type, raw_target in conn.execute(f"""
        SELECT gs.name, st.piece_count, ef.bonus_type, ef.value, s.raw_type, s.raw_target
        FROM set_tier st
        JOIN gear_set gs ON gs.uuid = st.set_uuid
        JOIN effect ef ON ef.source_uuid = st.uuid
        JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0
        JOIN stat s ON s.uuid = et.stat_uuid
        WHERE st.origin_hint = ? {rare_clause}
        ORDER BY gs.name, st.piece_count, ef.ordinal
    """, (origin_hint,)):
        for b in _buffs(raw_type, raw_target, bonus_type, value, priorities):
            sets[set_name][piece_count].append(b)
    return sets


def parse_sets(catalog, priorities) -> Dict[str, Dict[int, list]]:
    conn = catalog if isinstance(catalog, sqlite3.Connection) else connect(catalog)
    try:
        return _load_tiers(conn, "top_level", priorities)
    finally:
        if not isinstance(catalog, sqlite3.Connection):
            conn.close()


def parse_filigrees(catalog, priorities, wanted_filigree_names=None, include_rare: bool = True):
    conn = catalog if isinstance(catalog, sqlite3.Connection) else connect(catalog)
    try:
        sets = _load_tiers(conn, "filigree_file", priorities, include_rare=include_rare)

        fils: Dict[str, dict] = {}
        for uuid_, name, base_name in conn.execute("""
            SELECT f.uuid, f.name, fb.name FROM filigree f
            JOIN filigree_base fb ON fb.uuid = f.base_uuid
        """):
            fils[uuid_] = {'name': name, 'base_name': base_name,
                          'set': None, 'sets': [], 'buffs': []}
        for fil_uuid, set_name in conn.execute("""
            SELECT fs.filigree_uuid, gs.name FROM filigree_set fs
            JOIN gear_set gs ON gs.uuid = fs.set_uuid
            ORDER BY fs.position
        """):
            if fils[fil_uuid]['set'] is None:
                fils[fil_uuid]['set'] = set_name
            fils[fil_uuid]['sets'].append(set_name)

        rare_clause = "" if include_rare else "AND ef.is_rare = 0"
        for batch in _chunks(fils.keys()):
            ph = ",".join("?" * len(batch))
            for fil_uuid, bonus_type, value, raw_type, raw_target in conn.execute(
                f"SELECT ef.source_uuid, ef.bonus_type, ef.value, s.raw_type, s.raw_target "
                f"FROM effect ef "
                f"JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0 "
                f"JOIN stat s ON s.uuid = et.stat_uuid "
                f"WHERE ef.source_uuid IN ({ph}) {rare_clause} "
                f"ORDER BY ef.source_uuid, ef.ordinal",
                batch,
            ):
                for b in _buffs(raw_type, raw_target, bonus_type, value, priorities):
                    fils[fil_uuid]['buffs'].append(b)

        active_set_names = {s for s, tiers in sets.items() if any(tiers.values())}
        cands = [
            f for f in fils.values()
            if f['buffs'] or any(s in active_set_names for s in f['sets']) or
               (wanted_filigree_names and f['name'] in wanted_filigree_names)
        ]
        return cands, sets
    finally:
        if not isinstance(catalog, sqlite3.Connection):
            conn.close()


def known_adventure_pack_names(catalog) -> set:
    conn = catalog if isinstance(catalog, sqlite3.Connection) else connect(catalog)
    try:
        rows = conn.execute(
            "SELECT DISTINCT adventure_pack FROM item WHERE adventure_pack IS NOT NULL")
        return {r[0] for r in rows}
    finally:
        if not isinstance(catalog, sqlite3.Connection):
            conn.close()


def resolve_equipped_items(catalog, names, priorities):
    """Items by exact (or case-insensitive fallback) name via SQLite index.
    Attaches `buff_raw` so evaluators can expose rawType/rawTarget without
    altering `parse_items`'s minimal shape."""
    conn = catalog if isinstance(catalog, sqlite3.Connection) else connect(catalog)
    try:
        wanted = [n for n in dict.fromkeys(names) if (n or '').strip()]
        if not wanted:
            return {}, []
        wanted_weapon_stats = wanted_weapon_stats_for(priorities)

        raw_items: Dict[str, dict] = {}
        for batch in _chunks(wanted):
            ph = ",".join("?" * len(batch))
            for (uuid_, name, source_file, ml, weapon_type, damage_type, armor_type,
                 is_minor, is_raid, craftable_family, pack, drop_loc) in conn.execute(
                f"SELECT uuid, name, source_file, min_level, weapon_type, damage_type, "
                f"armor_type, is_minor_artifact, is_raid, craftable_family, "
                f"adventure_pack, drop_location FROM item WHERE name IN ({ph})",
                batch,
            ):
                raw_items[uuid_] = {
                    'name': name, 'file': source_file, 'ml': ml,
                    'weapon_type': weapon_type, 'damage_type': damage_type,
                    'armor_type': armor_type, 'minor': bool(is_minor),
                    'is_raid': bool(is_raid), 'craftable_family': bool(craftable_family),
                    'pack': pack, 'drop_location': drop_loc or '',
                    'slots': [], 'augments': [], 'sets': [], 'raw_buffs': [],
                }

        found_names = {it['name'] for it in raw_items.values()}
        still_missing = [n for n in wanted if n not in found_names]
        lower_to_req = {}
        for req in still_missing:
            rows = conn.execute(
                "SELECT uuid, name, source_file, min_level, weapon_type, damage_type, "
                "armor_type, is_minor_artifact, is_raid, craftable_family, "
                "adventure_pack, drop_location FROM item WHERE lower(name) = ?",
                (req.strip().lower(),),
            ).fetchall()
            for (uuid_, name, source_file, ml, weapon_type, damage_type, armor_type,
                 is_minor, is_raid, craftable_family, pack, drop_loc) in rows:
                if uuid_ not in raw_items:
                    raw_items[uuid_] = {
                        'name': name, 'file': source_file, 'ml': ml,
                        'weapon_type': weapon_type, 'damage_type': damage_type,
                        'armor_type': armor_type, 'minor': bool(is_minor),
                        'is_raid': bool(is_raid), 'craftable_family': bool(craftable_family),
                        'pack': pack, 'drop_location': drop_loc or '',
                        'slots': [], 'augments': [], 'sets': [], 'raw_buffs': [],
                    }
                lower_to_req[name.strip().lower()] = req

        for batch in _chunks(raw_items.keys()):
            ph = ",".join("?" * len(batch))
            for item_uuid, slot in conn.execute(
                f"SELECT item_uuid, slot FROM item_slot WHERE item_uuid IN ({ph})",
                batch,
            ):
                raw_items[item_uuid]['slots'].append(slot)
        _load_item_children(conn, raw_items, include_effects=True)

        by_name = {}
        for it in raw_items.values():
            buffs = []
            buff_raw = []
            for raw_type, raw_target, bonus_type, value in it['raw_buffs']:
                for b, raw_p in _buffs(raw_type, raw_target, bonus_type, value,
                                        priorities, wanted_weapon_stats=wanted_weapon_stats,
                                        with_raw=True):
                    buffs.append(b)
                    buff_raw.append(raw_p)
            item_dict = {
                'name': it['name'], 'file': it['file'], 'slots': list(it['slots']),
                'buffs': buffs, 'buff_raw': buff_raw,
                'sets': it['sets'], 'augments': it['augments'],
                'minor': it['minor'], 'is_raid': it['is_raid'], 'pack': it['pack'],
                'ml': it['ml'], 'weapon_type': it['weapon_type'],
                'damage_type': it['damage_type'],
                'craftable_family': it['craftable_family'],
            }
            by_name[it['name']] = item_dict
            req_alias = lower_to_req.get(it['name'].strip().lower())
            if req_alias and req_alias not in by_name:
                by_name[req_alias] = item_dict

        missing = [n for n in wanted if n not in by_name]
        return by_name, missing
    finally:
        if not isinstance(catalog, sqlite3.Connection):
            conn.close()


def resolve_equipped_augments(catalog, names, priorities):
    """Augments by name using augment_name_idx, preserving ambiguous multi-entry lists."""
    conn = catalog if isinstance(catalog, sqlite3.Connection) else connect(catalog)
    try:
        wanted = {n for n in names if (n or '').strip()}
        if not wanted:
            return {}, []

        augs: Dict[str, dict] = {}
        for batch in _chunks(sorted(wanted)):
            ph = ",".join("?" * len(batch))
            for uuid_, name, colour, ml, raw_xml in conn.execute(
                f"SELECT uuid, name, colour, min_level, raw_xml FROM augment WHERE name IN ({ph})",
                batch,
            ):
                types = _parse_augment_types(raw_xml, colour)
                augs[uuid_] = {
                    'name': name, 'type': colour, 'types': types,
                    'ml': ml, 'raw_xml': raw_xml, 'raw_buffs': [],
                }

        for batch in _chunks(augs.keys()):
            ph = ",".join("?" * len(batch))
            for aug_uuid, bonus_type, value, raw_type, raw_target in conn.execute(
                f"SELECT ef.source_uuid, ef.bonus_type, ef.value, s.raw_type, s.raw_target "
                f"FROM effect ef "
                f"JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0 "
                f"JOIN stat s ON s.uuid = et.stat_uuid "
                f"WHERE ef.source_uuid IN ({ph}) "
                f"ORDER BY ef.source_uuid, ef.ordinal",
                batch,
            ):
                augs[aug_uuid]['raw_buffs'].append((raw_type, raw_target, bonus_type, value))

        out = {}
        for a in augs.values():
            name = a['name']
            buffs = []
            for raw_type, raw_target, bonus_type, value in a['raw_buffs']:
                for b in _buffs(raw_type, raw_target, bonus_type, value, priorities):
                    buffs.append(b)
            name_lower = name.strip().lower()
            has_proc = any(b[1] == PROC_BONUS_TYPE for b in buffs)
            if not has_proc and name_lower in PROC_ZERO_EFFECT_AUGMENT_NAMES:
                proc_stat = _proc_priority_match(name, priorities)
                if proc_stat:
                    buffs.append((proc_stat, PROC_BONUS_TYPE, 1.0))
                    has_proc = True
            if not has_proc:
                alias_proc = PROC_AUGMENT_ALIASES.get(name_lower)
                if alias_proc:
                    proc_stat = _proc_priority_match(alias_proc, priorities)
                    if proc_stat:
                        buffs.append((proc_stat, PROC_BONUS_TYPE, 1.0))
            aug_sets, aug_suppress = _parse_augment_set_info(a.get('raw_xml'))
            aug_entry = {
                'name': name, 'type': a['type'], 'types': a['types'], 'buffs': buffs,
            }
            if aug_sets:
                aug_entry['sets'] = aug_sets
            if aug_suppress:
                aug_entry['suppress_set_bonus'] = True
            out.setdefault(name, []).append(aug_entry)

        missing = sorted(n for n in wanted if n not in out)
        return out, missing
    finally:
        if not isinstance(catalog, sqlite3.Connection):
            conn.close()


def resolve_inline_augments_for_equipped(catalog, item_name: str, choice_names: List[Tuple[str, str]],
                                         priorities, max_level: int = 34) -> Tuple[List[dict], Optional[List[str]]]:
    """Resolve inline `<ItemAugment><Augment>` choices on a single equipped item.

    `choice_names` is a list of `(slot_type, choice_name)`.
    Returns `(resolved_aug_dicts, direct_item_sets_override_or_none)`.
    """
    if not choice_names or not (item_name or '').strip():
        return [], None
    conn = catalog if isinstance(catalog, sqlite3.Connection) else connect(catalog)
    try:
        row = conn.execute(
            "SELECT raw_xml FROM item WHERE name = ? LIMIT 1",
            (item_name,),
        ).fetchone()
        if not row:
            row = conn.execute(
                "SELECT raw_xml FROM item WHERE lower(name) = ? LIMIT 1",
                (item_name.strip().lower(),),
            ).fetchone()
        if not row or not row[0]:
            return [], None

        pre_names = {c for _, c in choice_names if c}
        inline_slots, direct_sets = _parse_inline_slots_from_xml(
            row[0], priorities, max_level=999, keep_unmatched=True, pre_filled_names=pre_names
        )

        resolved: List[dict] = []
        used_pos = set()
        for slot_type, choice_name in choice_names:
            c_l = (choice_name or '').strip().lower()
            t_l = (slot_type or '').strip().lower()
            found = None
            # Search slots matching `slot_type` first, then fall back across all inline slots.
            candidates = list(enumerate(inline_slots))
            candidates.sort(key=lambda pair: (0 if pair[1]['type'].strip().lower() == t_l else 1, pair[0]))
            for idx, sl in candidates:
                if idx in used_pos:
                    continue
                for opt in sl['options']:
                    if opt['name'].strip().lower() == c_l:
                        found = (idx, sl['type'], opt)
                        break
                if found is not None:
                    break
            if found is not None:
                idx, matched_type, opt = found
                used_pos.add(idx)
                resolved.append({
                    'name': opt['name'],
                    'type': slot_type or matched_type,
                    'types': [slot_type or matched_type],
                    'buffs': opt['buffs'],
                    'sets': opt['sets'],
                    'suppress_set_bonus': False,
                    'is_inline': True,
                    'ml': opt['ml'],
                })
        return resolved, direct_sets
    finally:
        if not isinstance(catalog, sqlite3.Connection):
            conn.close()


def resolve_equipped_filigrees(catalog, names, priorities, include_rare: bool = True):
    """Filigrees by name using SQLite filter, plus filigree_file set tiers."""
    conn = catalog if isinstance(catalog, sqlite3.Connection) else connect(catalog)
    try:
        wanted = [n for n in dict.fromkeys(names) if (n or '').strip()]
        if not wanted:
            return {}, {}, []

        filigree_sets = _load_tiers(conn, "filigree_file", priorities, include_rare=include_rare)
        fils: Dict[str, dict] = {}
        for batch in _chunks(wanted):
            ph = ",".join("?" * len(batch))
            for uuid_, name, base_name in conn.execute(
                f"SELECT f.uuid, f.name, fb.name FROM filigree f "
                f"JOIN filigree_base fb ON fb.uuid = f.base_uuid "
                f"WHERE f.name IN ({ph})",
                batch,
            ):
                fils[uuid_] = {'name': name, 'base_name': base_name,
                              'set': None, 'sets': [], 'buffs': []}

        rare_clause = "" if include_rare else "AND ef.is_rare = 0"
        for batch in _chunks(fils.keys()):
            ph = ",".join("?" * len(batch))
            for fil_uuid, set_name in conn.execute(
                f"SELECT fs.filigree_uuid, gs.name FROM filigree_set fs "
                f"JOIN gear_set gs ON gs.uuid = fs.set_uuid "
                f"WHERE fs.filigree_uuid IN ({ph}) ORDER BY fs.position",
                batch,
            ):
                if fils[fil_uuid]['set'] is None:
                    fils[fil_uuid]['set'] = set_name
                fils[fil_uuid]['sets'].append(set_name)
            for fil_uuid, bonus_type, value, raw_type, raw_target in conn.execute(
                f"SELECT ef.source_uuid, ef.bonus_type, ef.value, s.raw_type, s.raw_target "
                f"FROM effect ef "
                f"JOIN effect_target et ON et.effect_uuid = ef.uuid AND et.position = 0 "
                f"JOIN stat s ON s.uuid = et.stat_uuid "
                f"WHERE ef.source_uuid IN ({ph}) {rare_clause} "
                f"ORDER BY ef.source_uuid, ef.ordinal",
                batch,
            ):
                for b in _buffs(raw_type, raw_target, bonus_type, value, priorities):
                    fils[fil_uuid]['buffs'].append(b)

        by_name = {f['name']: f for f in fils.values()}
        missing = sorted({n for n in wanted if n not in by_name})
        return by_name, filigree_sets, missing
    finally:
        if not isinstance(catalog, sqlite3.Connection):
            conn.close()


def priorities_with_no_source(catalog, priorities):
    """Priority names that nothing in the CATALOG grants.

    The solve path answered this from its candidate pool, so a stat that existed
    but had been filtered out looked identical to a typo. Asking the catalog
    instead makes it the question it was always meant to be: does anything in
    the game grant this at all?

    Bonus type is part of the question, not decoration. A priority like
    "insightful spell focus mastery" names a stat AND the bonus type that has to
    carry it, so testing every stat against one hardcoded bonus type reports
    every bonus-type-prefixed priority as unmatched — which is exactly what a
    first version of this did, and what the oracle differential caught.
    """
    conn = catalog if isinstance(catalog, sqlite3.Connection) else connect(catalog)
    try:
        wanted_weapon_stats = wanted_weapon_stats_for(priorities)
        remaining = list(priorities)
        matched = set()
        for raw_type, raw_target, bonus_type in conn.execute("""
            SELECT DISTINCT s.raw_type, s.raw_target, e.bonus_type
              FROM effect_target t
              JOIN stat s   ON s.uuid = t.stat_uuid
              JOIN effect e ON e.uuid = t.effect_uuid
        """):
            if not remaining:
                break
            still = []
            for p in remaining:
                if _buff(raw_type, raw_target, bonus_type, 1.0, [p],
                         wanted_weapon_stats=wanted_weapon_stats):
                    matched.add(p)
                else:
                    still.append(p)
            remaining = still
        return [p for p in priorities if p not in matched]
    finally:
        if not isinstance(catalog, sqlite3.Connection):
            conn.close()
