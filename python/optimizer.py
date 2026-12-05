"""DDO gearset optimizer — tiered (lexicographic) priority solver.

Phase 10 (docs/PHASE10_PLAN.md) replaces the flat weighted-sum ILP with a
sequential lexicographic solve over up to five user-defined priority tiers,
followed by a consolidation stage and a post-solve reconciliation LP.

Key invariants (see docs/PHASE10_PLAN.md §1.1 / §14.2):
  INV-1  `z[(stat, b_type)]` is display truth, built over *all* sources
         (filigrees included). Output is extracted only from the reconciled
         solution, never from a raw tier stage.
  INV-3  A tier's achieved goal value is locked on the goal expression `G_t`,
         never on `prob.objective`.
  INV-4  The consolidation penalty `P` and the filigree tie-break `B` are never
         part of any locked expression.
  INV-5  The model is constructed once; stages call `prob.setObjective(...)`
         and append lock constraints.
  INV-7  Slots are never required to be filled — occupancy is `<= 1`, never
         `== 1`. Do not "fix" this into an equality.
"""

import os
import glob
import shutil
import time
import xml.etree.ElementTree as ET
import pulp
import re
import collections
import functools
from dataclasses import dataclass, field
from typing import Optional, List, Dict, Tuple, Any

# --- python/rules/ : the domain rules ---------------------------------------
# XML -> effects, stat naming, bonus-type stacking, set counting. See
# docs/0.5.0/00_ETL_START_HERE.md §7. The dependency runs one way only:
# optimizer imports rules, never the reverse. etl/ imports rules too.
#
# Re-exported here rather than referenced as `rules.x` so every existing
# `optimizer.X` call site — including ~40 in the test suite — keeps working.
# These names are re-exports, not definitions: change them in python/rules/.
from rules.constants import (
    MAX_ARTIFACT_FILIGREES,
    MAX_WEAPON_FILIGREES,
    PROC_BONUS_TYPE,
    PROC_PRESENCE_FLAG_TYPES,
    PROC_ZERO_EFFECT_AUGMENT_NAMES,
    WEAPON_BASE_BONUS_TYPE,
    WEAPON_BASE_SLOT,
    WEAPON_BASE_STATS,
    WEAPON_COMPOSITE_COMPONENTS,
    WEAPON_STAT_COMPOSITE,
    WEAPON_STAT_CRIT_MULT,
    WEAPON_STAT_CRIT_RANGE,
    WEAPON_STAT_DAMAGE,
    WEAPON_STAT_DICE,
)
from rules.stacking import (
    STACKING_TYPES,
    _collect_contributions,
    _is_stacking,
    _norm_bonus,
    _resolve_totals,
)
from rules.naming import (
    BONUS_TYPE_PREFIXES,
    SKILL_NAMES,
    _is_proc_presence_flag_type,
    _priority_wants_skill,
    _proc_priority_match,
    _split_bonus_type_prefix,
    normalize_stat_key,
    normalize_stat_name,
    strip_cap_suffix,
)
from rules.provenance import (
    CRAFTABLE_FAMILY_DROPLOCATION_SUBSTRINGS,
    CRAFTABLE_FAMILY_NAME_SUBSTRINGS,
    ONE_HANDED_WEAPON_TYPES,
    RAID_UPGRADE_TIER_PREFIXES,
    WEAPON_DAMAGE_TYPES,
    _all_item_name_drop_locations,
    _is_craftable_family_weapon,
    _raid_ingredient_names,
    _resolve_is_raid,
    _resolve_pack_closure,
    weapon_types_for_damage_type,
)
from rules.extract import (
    COLORLESS_AUGMENT_NAME_PATTERN,
    ITEM_SLOT_TAGS,
    _augment_from_node,
    _effect_buffs_from_node,
    _filigree_from_node,
    _float_text,
    _item_buffs_from_node,
    _item_from_node,
    _item_provenance,
    _item_slots_from_node,
    _raw_stat_name,
    _weapon_base_buffs,
    augment_fits_slot,
    is_min_ml_exempt_augment,
    parse_sets,
    wanted_weapon_stats_for,
)
from rules.evaluate import evaluate_gearset

# ---------------------------------------------------------------------------
# Module-level tunable constants (docs/PHASE10_PLAN.md §3.6, §3.10, §4.5, §4.6)
# ---------------------------------------------------------------------------

# §3.6 — floor for the geometric intra-tier weight decay. 0.6*0.4**i reaches
# ~1.6e-4 at i=8 and ~1e-9 at i=13; without the floor the tail of a long tier
# becomes numerically indistinguishable from zero.
WEIGHT_FLOOR = 1e-4

# §3.4 — per-stat upper bounds never go below this, so we never divide by (or
# multiply through) a zero normalizer.
UB_FLOOR = 1e-6

# §3.7 — tier-4 breadth multiplier. Provably safe: the magnitude term is
# bounded by Sum(w_s * 1) == 1 because n_s carries upBound=1.0, so one extra
# included stat (+2.0) always outweighs the entire magnitude term.
M_TIER4 = 2.0

# §4.6 — folding multiplier used when a stage produces no incumbent. Strictly
# exceeds the max value of any single lower goal (G_4 <= 2*|tier4| + 1, others
# <= 1) for realistic tier sizes, so folding preserves tier priority without
# the 1e20-scale big-M a global single-solve would need.
M_FOLD = 4.0

# §3.10 role A — tie-break inside tier stages. Must stay strictly below the
# smallest meaningful goal difference (~5e-3); worst case here is ~2.4e-5.
LAMBDA_ITEM_TIE = 1e-6
LAMBDA_DUP_TIE = 1e-7

# §3.10 role B — the dedicated consolidation stage, where every G_t is already
# locked so aggressiveness is structurally free.
LAMBDA_ITEM = 1.0
LAMBDA_DUP = 0.1
EPS_FIL = 1e-3

# §3.11 — gear preference tiebreakers. Same scale as LAMBDA_ITEM_TIE so they
# only break ties, never override a real stat difference.
EPS_SET_PREF = 1e-6
EPS_SUNMOON_PREF = 1e-6
EPS_CARRY_FORWARD = 5e-6

# §4.5 — time-budget split across tier stages. Tunable; nothing depends on the
# exact values. Front-loaded because early tiers dominate the search space.
TIER_SHARES = [0.35, 0.25, 0.18, 0.12, 0.10]
MIN_TOTAL_BUDGET = 10.0
MAX_TOTAL_BUDGET = 1800.0
DEFAULT_SEARCH_TIME = 60.0
CONSOLIDATION_SHARE = 0.15
CONSOLIDATION_MIN = 5.0
CONSOLIDATION_MAX = 30.0
STAGE_FLOOR_SECONDS = 5.0

# §6 — the reconciliation LP is a pure LP over z/d with every binary fixed. Its
# budget is fixed and NOT drawn from max_search_time.
RECONCILE_TMLIM = 15

TOP_K_MAX = 5
TOP_K_DEFAULT_DIFF = 2






# §15.6 — tier-4 "meaningful bar" per weapon-base stat. A weapon is essentially
# always equipped, so the generic "one credited source" rule would make
# present_s trivially 1 and tier-4 breadth toothless for these stats.
# `weapon damage` is "> 1.0"; the epsilon makes the strict inequality linear.
WEAPON_TIER4_BASELINES = {
    WEAPON_STAT_CRIT_MULT: 3.0,
    WEAPON_STAT_CRIT_RANGE: 2.0,
    WEAPON_STAT_DAMAGE: 1.0 + 1e-6,
}















def safe_name(s):
    return re.sub(r'[^a-zA-Z0-9_]', '_', str(s))


def _weapon_family_key(item):
    """Diversity key for find_slot_alternatives (per explicit instruction: a
    'reskin' of an already-suggested weapon — same named line, just a
    different weapon type — is not a true alternative). Real DDO themed
    weapon sets name every type variant identically apart from the type
    itself, e.g. 'Legendary Cataclysmic Greataxe' / '...Falchion' / '...Great
    Crossbow' (verified against the real corpus: ~30 Cataclysmic variants,
    one per weapon type, all sharing the same augment slots/buffs). Returns
    the shared prefix (a same-family signal) when `item`'s name literally
    ends with its own weapon type (ignoring whitespace/case); returns None
    for non-weapons or names that don't follow this pattern (e.g. unique
    named items like 'Arctica, the Mystic Cold' are never deduped against
    anything — nothing else shares that exact name)."""
    weapon_type = item.get('weapon_type')
    if not weapon_type:
        return None
    norm_name = re.sub(r'\s+', '', item.get('name', '')).lower()
    norm_type = re.sub(r'\s+', '', weapon_type).lower()
    if norm_type and norm_name.endswith(norm_type) and len(norm_name) > len(norm_type):
        return norm_name[:-len(norm_type)]
    return None










def _clamp(v, lo, hi):
    return max(lo, min(hi, v))


def _val(var):
    """varValue with a None-safe default. GLPK leaves values unset on a run that
    produced no incumbent."""
    v = getattr(var, 'varValue', None)
    return 0.0 if v is None else float(v)















# ---------------------------------------------------------------------------
# Per-node extractors — "what does this node GRANT?"
#
# Split out of parse_items/parse_augments/parse_filigrees so the same extraction
# can be reached by two different candidacy rules:
#
#     the search   candidacy = "is this a candidate for the model?"
#     the ETL      candidacy = none at all — the catalog holds everything
#
# See docs/0.5.0/00_ETL_START_HERE.md Phase 1. These functions contain NO search
# restriction: no ML window, no armor or weapon-style filter, no pack exclusion,
# no owned-items check. All of that stays in the parse_* callers below, which is
# what makes it structurally impossible for the catalog to inherit one.
# ---------------------------------------------------------------------------















def parse_items(base_dir, max_ml, priorities, allowed_armor, allowed_w1_list, allowed_w2_list, allow_gomf, art_slot_input, excluded_packs=None, quests_lookup=None, pre_equipped_names=None, min_ml=None, owned_names=None, excluded_items=None):
    # min_ml=None means the level-relative default floor, max_ml - 10.
    if min_ml is None:
        min_ml = max(0, max_ml - 10)
    pre_eq_lower = {n.strip().lower() for n in (pre_equipped_names or []) if n and n.strip()}
    owned_lower = {n.strip().lower() for n in owned_names if n and n.strip()} if owned_names is not None else None
    excluded_lower = {n.strip().lower() for n in (excluded_items or []) if n and n.strip()}
    items = []
    allowed_armor = allowed_armor.strip().lower() if allowed_armor else None

    wanted_weapon_stats = wanted_weapon_stats_for(priorities)

    force_dino = False
    if art_slot_input:
        art_slot_input = art_slot_input.lower().strip()
        if '(dino)' in art_slot_input:
            force_dino = True
            art_slot_input = art_slot_input.replace('(dino)', '').strip()

    # docs/RAID_DETECTION_SPEC.md — computed once per call, not per item: the
    # raid-name set (from Quests.xml via quests_lookup) and the full
    # unfiltered name->DropLocation index (needed to walk upgrade chains back
    # to a base item that may itself be below today's ML floor). `raid_memo`
    # is shared across every item in this call so the graph walk's cost is
    # paid once per distinct item name, not once per item that references it.
    raid_names = frozenset(
        qname for qname, qinfo in (quests_lookup or {}).items() if qinfo.get('is_raid')
    ) if quests_lookup else frozenset()
    raid_all_drop_locations = _all_item_name_drop_locations(base_dir) if quests_lookup else {}
    raid_memo = {}

    # Pack closure: build a name→pack lookup from the full unfiltered corpus,
    # so _resolve_pack_closure can trace ingredient chains back through items
    # that are below today's ML floor or otherwise filtered out.
    pack_closure_memo = {}
    pack_lookup = {}
    if quests_lookup and excluded_packs:
        for iname, idl in raid_all_drop_locations.items():
            for qname, qinfo in quests_lookup.items():
                if qname in idl:
                    p = qinfo.get('AdventurePack')
                    if p:
                        pack_lookup[iname] = p
                    break

    for item_file in glob.glob(os.path.join(base_dir, 'Items', '*.item')):
        try:
            tree = ET.parse(item_file)
            root = tree.getroot()

            for item_node in root.findall('.//Item'):
                name = item_node.findtext('Name') or 'Unknown'
                name_lower = name.strip().lower()
                is_pre_equipped = name_lower in pre_eq_lower

                ml_node = item_node.find('MinLevel')
                ml = int(ml_node.text) if ml_node is not None and ml_node.text else 0

                if not is_pre_equipped:
                    if ml < min_ml or ml > max_ml:
                        continue
                    if not allow_gomf and "Gem of Many Facets" in name:
                        continue
                    if excluded_lower and name_lower in excluded_lower:
                        continue

                weapon_type = item_node.findtext('Weapon')
                is_minor = item_node.find('MinorArtifact') is not None

                slots = _item_slots_from_node(item_node)

                if not slots:
                    continue

                original_slots = slots.copy()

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

                    armor_type = item_node.findtext('Armor')
                    if 'Armor' in slots and allowed_armor:
                        if not armor_type or allowed_armor not in armor_type.strip().lower():
                            slots.remove('Armor')

                if not slots:
                    slots = original_slots if is_pre_equipped else []
                    if not slots:
                        continue

                provenance = _item_provenance(
                    item_node, name, quests_lookup, raid_names,
                    raid_all_drop_locations, raid_memo)
                _drop_location, item_pack, item_is_raid = provenance

                if not is_pre_equipped and excluded_packs and item_pack in excluded_packs:
                    continue

                if not is_pre_equipped and excluded_packs and not item_pack:
                    item_dl = _drop_location or ''
                    required_packs = _resolve_pack_closure(
                        name, item_dl, raid_all_drop_locations,
                        pack_lookup, pack_closure_memo)
                    if required_packs & set(excluded_packs):
                        continue

                # docs/TROVE_INVENTORY_IMPORT_SPEC.md — exact-name membership
                # only, no fuzzy matching; DDOBuilderV2 is the definitive
                # source and a CSV name that doesn't match anything here is
                # simply never seen again after LoadTroveInventory. Bypassed
                # for pre-equipped items for the same reason as the ml/pack
                # checks above: something already locked into the gearset
                # must never be silently dropped by a pool filter.
                if not is_pre_equipped and owned_lower is not None and name_lower not in owned_lower:
                    continue

                items.append(_item_from_node(
                    item_node, item_file, slots, priorities,
                    wanted_weapon_stats, provenance))
        except Exception:
            pass
    return items




def flatten_pre_filled_augment_names(pre_filled_augments):
    """Extracts every augment name referenced by a pre_filled_augments payload,
    across both accepted shapes (see create_model's `pairs` handling): the new
    {color: name} / {color: [names]} dict format, and the legacy positional
    list-of-names format. Used to bypass parse_augments' ML floor for augments
    that are already slotted into a pre-equipped item."""
    names = set()
    for aug_entry in (pre_filled_augments or {}).values():
        if isinstance(aug_entry, dict):
            for v in aug_entry.values():
                if isinstance(v, list):
                    names.update(n for n in v if n)
                elif v:
                    names.add(v)
        else:
            names.update(n for n in (aug_entry or []) if n)
    return names








def parse_augments(base_dir, max_ml, priorities, pre_filled_augment_names=None, min_ml=None, owned_names=None):
    """`pre_filled_augment_names` mirrors parse_items' `pre_equipped_names` bypass
    (see is_pre_equipped there): an augment already slotted into a pre-equipped
    item is not optional gear-search inventory, it's a fact about the current
    build, so the min_ml floor (meant to keep the *search space* to
    endgame-relevant items) must not silently drop it. Without this, any
    pre-filled augment below the floor (e.g. the MinLevel-22 Festive line)
    fails to match in create_model, and the aggregate
    `sum(y) == total_pre_filled_augments` constraint (which counts every
    payload entry, matched or not) turns that single miss into a hard
    infeasibility for the whole calculate-only solve.

    `min_ml=None` means the level-relative default floor, max_ml - 10."""
    if min_ml is None:
        min_ml = max(0, max_ml - 10)
    augments = []
    pre_filled_lower = {n.strip().lower() for n in (pre_filled_augment_names or []) if n and n.strip()}
    owned_lower = {n.strip().lower() for n in owned_names if n and n.strip()} if owned_names is not None else None
    for aug_file in glob.glob(os.path.join(base_dir, 'Augments', '*.xml')):
        try:
            tree = ET.parse(aug_file)
            for aug_node in tree.findall('.//Augment'):
                name = aug_node.findtext('Name') or 'Unknown'
                name_lower = name.strip().lower()
                is_pre_filled = name_lower in pre_filled_lower

                if not is_pre_filled and owned_lower is not None and name_lower not in owned_lower:
                    continue

                augment = _augment_from_node(aug_node, priorities)
                if augment is None:
                    continue

                ml_node = aug_node.find('MinLevel')
                ml = int(ml_node.text) if ml_node is not None and ml_node.text else 0
                exempt = is_min_ml_exempt_augment(
                    name, augment.get('types') or augment['type'], augment['buffs'])
                if not is_pre_filled:
                    if ml > max_ml:
                        continue
                    if ml < min_ml and not exempt:
                        continue

                if augment['buffs'] or is_pre_filled:
                    augments.append(augment)
        except Exception:
            pass
    return augments


def parse_filigrees(base_dir, priorities):
    filigrees = []
    sets = {}

    for xml_file in glob.glob(os.path.join(base_dir, 'FiligreeSets', '*.xml')):
        try:
            tree = ET.parse(xml_file)

            for set_node in tree.findall('.//SetBonus'):
                name_node = set_node.find('Type')
                if name_node is None:
                    continue
                name = name_node.text
                if not name:
                    continue

                if name not in sets:
                    sets[name] = {}

                for buff_node in set_node.findall('Buff'):
                    count = buff_node.findtext('EquippedCount')
                    if not count: continue
                    count = int(count)

                    if count not in sets[name]:
                        sets[name][count] = []

                    for effect_node in buff_node.findall('Effect'):
                        sets[name][count].extend(
                            _effect_buffs_from_node(effect_node, priorities))

            for f_node in tree.findall('.//Filigree'):
                filigree = _filigree_from_node(f_node, priorities)
                if filigree:
                    filigrees.append(filigree)
        except Exception:
            pass

    active_set_names = {s for s, tiers in sets.items() if any(tiers.values())}
    filigrees = [
        f for f in filigrees
        if f['buffs'] or (f.get('set') in active_set_names) or any(s in active_set_names for s in f.get('sets', []))
    ]
    return filigrees, sets


# ---------------------------------------------------------------------------
# §2.1 / §8.1 — data model
# ---------------------------------------------------------------------------

@dataclass(frozen=True)
class PriorityEntry:
    """One user priority. §2.1.

    `stat` is the BASE name ("[N]" already stripped) because that is what
    `normalize_stat_name` returns and therefore what keys `sources`.
    `order` is the 0-based index WITHIN its tier, taken from array order.
    """
    stat: str
    tier: int
    cap: Optional[float] = None
    order: int = 0
    min_floor: Optional[float] = None


@dataclass
class Model:
    """Replaces create_model()'s 8-tuple return; too many members to keep
    positional (§8.1)."""
    prob: Any
    x: Dict[Tuple[int, str], Any] = field(default_factory=dict)
    y: Dict[Tuple[int, int, str], Any] = field(default_factory=dict)
    fw: Dict[int, Any] = field(default_factory=dict)
    fm: Dict[int, Any] = field(default_factory=dict)
    w_vars: Dict[Tuple[str, int], Any] = field(default_factory=dict)
    z: Dict[Tuple[str, str], Any] = field(default_factory=dict)
    # aliases z where the two cannot differ (§3.3)
    z_nofil: Dict[Tuple[str, str], Any] = field(default_factory=dict)
    # (d_var, source_var, val, origin)
    d_vars: Dict[Tuple[str, str], list] = field(default_factory=dict)
    dn_vars: Dict[Tuple[str, str], list] = field(default_factory=dict)
    n: Dict[str, Any] = field(default_factory=dict)
    present: Dict[str, Any] = field(default_factory=dict)
    goals: Dict[int, Any] = field(default_factory=dict)
    penalty_item: Any = None
    penalty_dup: Any = None
    filigree_tiebreak: Any = None
    preference_bonus: Any = None
    # 4-tuples (tracked_var, val, source_name, origin) — §3.1
    sources_tracking: Dict[Tuple[str, str], list] = field(default_factory=dict)
    upper_bounds: Dict[str, float] = field(default_factory=dict)
    weights: Dict[int, Dict[str, float]] = field(default_factory=dict)
    unmatched: List[str] = field(default_factory=list)

    # --- additions beyond the spec's minimal listing -----------------------
    items: List[dict] = field(default_factory=list)
    sets: Dict[str, dict] = field(default_factory=dict)
    augments: List[dict] = field(default_factory=list)
    filigrees: List[dict] = field(default_factory=list)
    required_slots: List[str] = field(default_factory=list)
    entries: List[PriorityEntry] = field(default_factory=list)
    tier_of: Dict[str, int] = field(default_factory=dict)
    caps: Dict[str, float] = field(default_factory=dict)
    sources: Dict[Tuple[str, str], list] = field(default_factory=dict)
    upper_bounds_all: Dict[str, float] = field(default_factory=dict)
    upper_bounds_nofil: Dict[str, float] = field(default_factory=dict)
    notes: List[str] = field(default_factory=list)
    item_equipped_expr: Dict[int, Any] = field(default_factory=dict)
    pre_equipped_indices: set = field(default_factory=set)

    # --- P3-1 deep itemization, floors, baseline, soft costs, swap ---------
    q_aug: Dict[int, Any] = field(default_factory=dict)
    sup_vars: Dict[int, Any] = field(default_factory=dict)
    sup_cols: Dict[Tuple[int, str], Any] = field(default_factory=dict)
    locked_sup_items: set = field(default_factory=set)
    inline_choices: Dict[Tuple[int, int, int], dict] = field(default_factory=dict)
    floor_goal: Any = None
    floor_slack: Dict[str, Any] = field(default_factory=dict)
    floor_targets: Dict[str, float] = field(default_factory=dict)
    has_floors: bool = False
    floor_shortfalls: List[dict] = field(default_factory=list)
    soft_penalty_tie: Any = None
    soft_penalty_tier: Any = None
    soft_penalty_cons: Any = None
    swap_vars: Dict[str, Any] = field(default_factory=dict)
    swap_mode: bool = False
    baseline_bonuses: List[dict] = field(default_factory=list)
    baseline_by_stat_bt: Dict[Tuple[str, str], float] = field(default_factory=dict)
    baseline_totals: Dict[str, float] = field(default_factory=dict)
    headroom: Dict[str, float] = field(default_factory=dict)
    prevent_augment_ml_bump: bool = False


# ---------------------------------------------------------------------------
# §3.6 — intra-tier weights
# ---------------------------------------------------------------------------

def compute_tier_weights(entries):
    """{tier: {stat: weight}}; each tier's weights sum to 1.0. §3.6.

    Replaces compute_priority_bias wholesale: the old `value >= 100` gate
    *becomes* tier 1 via the legacy migration in solver.py, and intra-tier rank
    now comes from array order instead of a magnitude the user had to invent.
    """
    by_tier = collections.defaultdict(list)
    for e in entries:
        by_tier[e.tier].append(e)

    out = {}
    for tier, tier_entries in by_tier.items():
        ordered = sorted(tier_entries, key=lambda e: e.order)
        raw = [max(0.6 * (0.4 ** i), WEIGHT_FLOOR) for i in range(len(ordered))]
        total = sum(raw)
        if total <= 0:
            continue
        out[tier] = {e.stat: raw[i] / total for i, e in enumerate(ordered)}
    return out


# ---------------------------------------------------------------------------
# §3.4 — per-stat upper bounds
# ---------------------------------------------------------------------------

class _UBVar:
    """Metadata-only stand-in for an LpVariable, used when upper bounds are
    needed without constructing a PuLP model (the alternatives path, §7.3)."""

    __slots__ = ('ddo_slot', 'ddo_aug', 'ddo_fil_base', 'name', 'varValue')

    def __init__(self, name='ub', ddo_slot=None, ddo_aug=None, ddo_fil_base=None):
        self.name = name
        self.ddo_slot = ddo_slot
        self.ddo_aug = ddo_aug
        self.ddo_fil_base = ddo_fil_base
        self.varValue = None


def _augment_slot_budget(items, required_slots):
    """AUG_SLOT_BUDGET (§3.4): computed structurally, not guessed. For each
    required slot take the largest augment-slot count among items placeable
    there, then sum across slots. Augment-color compatibility is deliberately
    ignored — ignoring it only loosens the bound, which is safe."""
    total = 0
    for slot in required_slots:
        wanted = 'Ring' if slot in ('Ring_1', 'Ring_2') else slot
        best = 0
        for item in items:
            if wanted in item.get('slots', []):
                best = max(best, len(item.get('augments', [])))
        total += best
    return total


def _stacking_family_bound(entries, required_slots, aug_budget):
    """Sum of four capacity-respecting family bounds (§3.4). A naive
    "sum every stacking source" bound is unusable as a normalizer: a stat with
    200 stacking sources would land at z/UB ~ 0.01 while a purely non-stacking
    stat sits at ~1.0 — exactly the scale distortion UB-normalization exists to
    remove."""
    total = 0.0

    # Family 'item': at most one item per slot (optimizer occupancy constraint).
    per_slot = collections.defaultdict(float)
    for val, var, _sname, origin in entries:
        if origin != 'item':
            continue
        slot = getattr(var, 'ddo_slot', None)
        if slot is None:
            continue
        if slot == 'Ring':
            if 'Ring_1' in required_slots or 'Ring_2' in required_slots:
                per_slot['Ring'] = max(per_slot['Ring'], val)
            continue
        if slot not in required_slots:
            continue
        per_slot[slot] = max(per_slot[slot], val)
    ring_count = sum(1 for rs in ('Ring_1', 'Ring_2') if rs in required_slots)
    for slot, v in per_slot.items():
        if v <= 0:
            continue
        total += (ring_count * v) if slot == 'Ring' else v

    # Family 'augment': each augment is usable once; budget is the structural
    # number of augment slots across the gearset.
    per_aug = {}
    for val, var, sname, origin in entries:
        if origin != 'augment':
            continue
        key = getattr(var, 'ddo_aug', None)
        if key is None:
            key = sname
        per_aug[key] = max(per_aug.get(key, val), val)
    if per_aug and aug_budget > 0:
        top = sorted((v for v in per_aug.values() if v > 0), reverse=True)
        total += sum(top[:aug_budget])

    # Family 'filigree': dedupe per individual named filigree per bucket.
    per_fil = {}
    for val, var, sname, origin in entries:
        if origin != 'filigree':
            continue
        key = getattr(var, 'ddo_fil_base', None)
        if key is None:
            key = str(sname).strip()
        per_fil[key] = max(per_fil.get(key, val), val)
    if per_fil:
        top = sorted((v for v in per_fil.values() if v > 0), reverse=True)
        total += sum(top[:MAX_WEAPON_FILIGREES])
        total += sum(top[:MAX_ARTIFACT_FILIGREES])

    # Family 'set': multiple m-tiers of one set are legitimately simultaneously
    # active (m*w <= pieces), so every set source can contribute.
    total += sum(val for val, _v, _s, origin in entries if origin == 'set' and val > 0)

    return total


_GENERIC_AUGMENT_COLORS = (
    'Colorless', 'Blue', 'Green', 'Orange', 'Purple', 'Red', 'Yellow',
)


def _normalize_baseline_bonuses(baseline_bonuses, entries):
    """Collapse baseline_bonuses into `(by_stat_bt, totals_by_stat, labels)`.

    Maps priority stats case-insensitively to `entries` spelling so baseline
    bonuses match gear `sources` keys directly.
    """
    stat_lookup = {e.stat.lower(): e.stat for e in (entries or ())}
    by_stat_bt = {}
    labels = {}
    for raw in baseline_bonuses or ():
        st_raw = (raw.get('stat') or '').strip()
        bt = _norm_bonus(raw.get('bonus_type') or '')
        try:
            val = float(raw.get('value') or 0)
        except (ValueError, TypeError):
            val = 0.0
        if not st_raw or not bt or val <= 0:
            continue
        stat = stat_lookup.get(st_raw.lower(), st_raw)
        key = (stat, bt)
        if _is_stacking(bt):
            by_stat_bt[key] = by_stat_bt.get(key, 0.0) + val
        else:
            by_stat_bt[key] = max(by_stat_bt.get(key, 0.0), val)
        src = (raw.get('source') or '').strip()
        labels[key] = f"Baseline ({src})" if src else "Build Baseline"

    totals = collections.defaultdict(float)
    for (stat, _bt), val in by_stat_bt.items():
        totals[stat] += val
    return by_stat_bt, dict(totals), labels


def compute_stat_upper_bounds(sources, items, required_slots, caps, include_filigrees,
                              baseline_by_stat_bt=None):
    """Per-stat UB. §3.4.

    Call twice: include_filigrees=True for tier-1 stats, False for tier-2+.
    Stats with no sources at all are omitted entirely (EC-4).
    """
    aug_budget = _augment_slot_budget(items, required_slots)
    per_stat = collections.defaultdict(float)
    seen = set()

    keys = set(sources.keys())
    if baseline_by_stat_bt:
        keys |= set(baseline_by_stat_bt.keys())

    for (stat, b_type) in keys:
        srclist = sources.get((stat, b_type), ())
        b_val = (baseline_by_stat_bt or {}).get((stat, b_type), 0.0)
        if not srclist and b_val <= 0:
            continue
        seen.add(stat)

        eligible = list(srclist) if include_filigrees else [t for t in srclist if t[3] != 'filigree']
        if not eligible and b_val <= 0:
            continue

        if _is_stacking(b_type):
            ub = b_val + (_stacking_family_bound(eligible, required_slots, aug_budget) if eligible else 0.0)
        else:
            gear_max = max((t[0] for t in eligible), default=0.0)
            ub = max(gear_max, b_val)

        per_stat[stat] += max(0.0, ub)

    out = {}
    for stat in seen:
        ub = per_stat.get(stat, 0.0)
        if stat in caps:
            ub = min(ub, float(caps[stat]))
        out[stat] = max(ub, UB_FLOOR)
    return out


# ---------------------------------------------------------------------------
# §3.1 — source construction with provenance
# ---------------------------------------------------------------------------

def build_sources(items, sets, augments, filigrees, x, y, fw, fm, w_vars, inline_choices=None):
    """Build `sources[(stat, b_type)] -> [(val, var, source_name, origin)]`.

    `origin` is one of 'item' | 'augment' | 'filigree' | 'set' (§3.1) and drives
    z_nofil construction, the upper-bound families, and the P_dup filter.
    """
    sources = collections.defaultdict(list)

    for (i, s), var in x.items():
        try:
            setattr(var, 'ddo_slot', s)
        except AttributeError:
            pass
        for stat, b_type, val in items[i]['buffs']:
            if b_type == WEAPON_BASE_BONUS_TYPE and s != WEAPON_BASE_SLOT:
                continue
            sources[(stat, b_type)].append((val, var, items[i]['name'], 'item'))

    for (a, i, c), var in y.items():
        try:
            setattr(var, 'ddo_aug', a)
        except AttributeError:
            pass
        for stat, b_type, val in augments[a]['buffs']:
            sources[(stat, b_type)].append((val, var, augments[a]['name'], 'augment'))

    if inline_choices:
        for (i_idx, ia_pos, o_idx), meta in inline_choices.items():
            var = meta['var']
            opt = meta['opt']
            try:
                setattr(var, 'ddo_aug', f"inline_{i_idx}_{ia_pos}_{o_idx}")
            except AttributeError:
                pass
            for stat, b_type, val in opt.get('buffs', ()):
                sources[(stat, b_type)].append((val, var, opt['name'], 'augment'))

    for idx, f in enumerate(filigrees):
        for holder in (fw, fm):
            var = holder.get(idx)
            if var is None:
                continue
            try:
                setattr(var, 'ddo_fil_base', f['name'])
            except AttributeError:
                pass
        for stat, b_type, val in f['buffs']:
            if idx in fw:
                sources[(stat, b_type)].append((val, fw[idx], f['name'], 'filigree'))
            if idx in fm:
                sources[(stat, b_type)].append((val, fm[idx], f['name'], 'filigree'))

    for (k, m), var in w_vars.items():
        for stat, b_type, val in sets[k][m]:
            sources[(stat, b_type)].append((val, var, f"{k} ({m} Piece)", 'set'))

    return sources


def build_ub_sources(items, sets, augments, filigrees, required_slots):
    """Metadata-only mirror of build_sources for callers that need upper bounds
    without a PuLP model (§7.3 — alternatives must use the same UB_s the main
    solve would compute, from the full parsed pool)."""
    x = {}
    for i, item in enumerate(items):
        for slot in item['slots']:
            if slot == 'Ring':
                for rs in ('Ring_1', 'Ring_2'):
                    x[(i, rs)] = _UBVar(ddo_slot=rs)
            else:
                x[(i, slot)] = _UBVar(ddo_slot=slot)

    # Augment-color compatibility is deliberately ignored here (§3.4) — it only
    # loosens the bound, which is safe.
    y = {(a, 0, 'any'): _UBVar(ddo_aug=a) for a in range(len(augments))}

    fw = {idx: _UBVar(ddo_fil_base=f['name']) for idx, f in enumerate(filigrees)}
    fm = {idx: _UBVar(ddo_fil_base=f['name']) for idx, f in enumerate(filigrees)}

    w_vars = {}
    for k, tiers in sets.items():
        for m in tiers.keys():
            w_vars[(k, m)] = _UBVar()

    return build_sources(items, sets, augments, filigrees, x, y, fw, fm, w_vars)


# ---------------------------------------------------------------------------
# §3 — model construction
# ---------------------------------------------------------------------------

def _compute_preference_bonus(items, item_equipped_expr, w_vars, gear_preference):
    """Build §3.11 gear preference tie-break expression."""
    if gear_preference == "set_bonuses" and w_vars:
        return EPS_SET_PREF * pulp.LpAffineExpression([(v, 1) for v in w_vars.values()])
    if gear_preference == "sun_moon_slots":
        sm_pairs = []
        for i, eq_expr in item_equipped_expr.items():
            sm_count = sum(1 for c in items[i].get('augments', []) if c in ('Sun', 'Moon'))
            if sm_count > 0:
                for var in eq_expr.keys():
                    sm_pairs.append((var, sm_count))
        if sm_pairs:
            return EPS_SUNMOON_PREF * pulp.LpAffineExpression(sm_pairs)
    return pulp.lpSum([])


def _minor_filigree_cap(item):
    """Mirror of create_model's artifact filigree cap so dominance pruning is exact."""
    if not item.get('minor'):
        return 0
    if item['name'] == "Epic Voice of the Master":
        return 1
    ml = item.get('ml', 0)
    if ml >= 33:
        return 5
    if ml >= 29:
        return 3
    if ml >= 20:
        return 1
    return 0


def _prune_dominated_items(items, eligible_slots_by_item, active_set_names, useful_colors,
                           pre_equipped_names, min_keep_k=1, preserve_paradigms=False,
                           owned_lower=None, owned_preference_mode='all',
                           check_asf=False, check_ml=False,
                           carry_forward_lower=None):
    """Exact dominance pruning for unlocked items sharing identical eligible slots."""
    descriptors = {}
    partitions = collections.defaultdict(list)
    prefer_owned = (owned_preference_mode == 'prefer' and owned_lower is not None)
    for i, sl in eligible_slots_by_item.items():
        it = items[i]
        if it['name'] in pre_equipped_names:
            continue
        if carry_forward_lower and it['name'].strip().lower() in carry_forward_lower:
            continue
        if it.get('inline_slots'):
            continue
        bs = collections.defaultdict(float)
        bn = collections.defaultdict(list)
        for stat, b_type, val in it.get('buffs') or ():
            fval = float(val)
            if _is_stacking(b_type):
                bs[(stat, b_type)] += fval
            else:
                bn[(stat, b_type)].append(fval)
        bn_sorted = {k: tuple(sorted(v, reverse=True)) for k, v in bn.items()}
        augs = it.get('augments') or ()
        act_sets = collections.Counter(k for k in (it.get('sets') or ()) if k in active_set_names)
        u_augs = collections.Counter(c for c in augs if c in useful_colors)
        slot_tup = tuple(sorted(sl))
        is_minor = bool(it.get('minor'))
        is_owned = (it['name'].strip().lower() in owned_lower) if prefer_owned else True
        item_asf = int(it.get('asf') or 0) if check_asf else 0
        item_ml = int(it.get('ml') or 0) if check_ml else 0
        desc = {
            'idx': i,
            'slot_tup': slot_tup,
            'minor': is_minor,
            'minor_cap': _minor_filigree_cap(it),
            'is_raid': bool(it.get('is_raid')),
            'is_hw': ((it.get('weapon_type') or '').lower() == 'handwraps'),
            'is_owned': is_owned,
            'asf': item_asf,
            'ml': item_ml,
            'has_any_set': bool(it.get('sets')),
            'has_sunmoon': any(c in ('Sun', 'Moon') for c in augs),
            'act_sets': act_sets,
            'u_augs': u_augs,
            'bs': dict(bs),
            'bn': bn_sorted,
            'strength': sum(v for v in bs.values() if v > 0) + sum(sum(vs) for vs in bn_sorted.values()),
            'rank_key': (-int(it.get('ml') or 0), bool(it.get('is_raid')), it['name'], i),
        }
        descriptors[i] = desc
        part_key = (
            slot_tup,
            is_minor,
            frozenset(bn_sorted.keys()),
            tuple((k, len(bn_sorted[k])) for k in sorted(bn_sorted)),
        )
        partitions[part_key].append(desc)

    def _dominates(da, db):
        if da['minor_cap'] < db['minor_cap']:
            return False
        if da['is_raid'] and not db['is_raid']:
            return False
        if prefer_owned and not da['is_owned'] and db['is_owned']:
            return False
        if check_asf and da['asf'] > db['asf']:
            return False
        if check_ml and da['ml'] < db['ml']:
            return False
        if da['is_hw'] and not db['is_hw']:
            return False
        if preserve_paradigms:
            if da['has_any_set'] and not db['has_any_set']:
                return False
            if da['has_sunmoon'] and not db['has_sunmoon']:
                return False
        sets_a, sets_b = da['act_sets'], db['act_sets']
        for k, cnt in sets_b.items():
            if sets_a.get(k, 0) < cnt:
                return False
        augs_a, augs_b = da['u_augs'], db['u_augs']
        for c, cnt in augs_b.items():
            if augs_a.get(c, 0) < cnt:
                return False
        bn_a, bn_b = da['bn'], db['bn']
        for k, vals_b in bn_b.items():
            vals_a = bn_a[k]
            for va, vb in zip(vals_a, vals_b):
                if va < vb:
                    return False
        bs_a, bs_b = da['bs'], db['bs']
        for k in set(bs_a.keys()) | set(bs_b.keys()):
            if bs_a.get(k, 0.0) < bs_b.get(k, 0.0):
                return False
        return True

    pruned = []
    extra_keep = max(0, int(min_keep_k or 1) - 1)
    for part_key, group in partitions.items():
        if len(group) <= 1:
            continue
        slot_tup = part_key[0]
        k_slot = 2 if (('Ring_1' in slot_tup and 'Ring_2' in slot_tup)
                       or ('Weapon1' in slot_tup and 'Weapon2' in slot_tup)) else 1
        k_need = k_slot + extra_keep
        if len(group) <= k_need:
            continue
        group.sort(key=lambda d: (-d['strength'], -sum(d['act_sets'].values()),
                                  -sum(d['u_augs'].values()), d['rank_key']))
        survivors = []
        for db in group:
            dom_count = 0
            for da in survivors:
                if _dominates(da, db):
                    dom_count += 1
                    if dom_count >= k_need:
                        break
            if dom_count >= k_need:
                pruned.append(db['idx'])
            else:
                survivors.append(db)

    for idx in pruned:
        eligible_slots_by_item.pop(idx, None)
    return len(pruned)


def _build_bucketed_selectors(prob, srclist, prefix, counter_start, baseline_val=0.0):
    """Partition non-stacking sources into continuous value buckets split by origin == 'set'.

    When `baseline_val > 0`, adds a free constant bucket `d_base` at `baseline_val`
    (marked `is_fixed=True` so penalty_dup ignores it) and ignores gear buckets with
    value <= `baseline_val`.
    """
    b_val = round(float(baseline_val or 0.0), 9)
    buckets = {}
    for val, var, sname, origin in srclist:
        fval = round(float(val), 9)
        if b_val > 0 and fval <= b_val:
            continue
        is_fixed = (origin == 'set')
        key = (fval, is_fixed)
        if key not in buckets:
            buckets[key] = []
        buckets[key].append((var, float(val), sname, origin))

    if b_val > 0:
        buckets[(b_val, True)] = []

    ordered_keys = sorted(buckets.keys(), key=lambda k: (-k[0], k[1]))
    entries_out = []
    deltas = []
    ordered_items = []
    ctr = counter_start
    for key in ordered_keys:
        fval, is_fixed = key
        items_in_bucket = buckets[key]
        d_var = pulp.LpVariable(f"{prefix}_{ctr}", lowBound=0, upBound=1, cat="Continuous")
        ctr += 1
        src_vars = tuple(t[0] for t in items_in_bucket)
        if items_in_bucket:
            prob += d_var <= pulp.lpSum(src_vars)
        deltas.append(fval * d_var)
        entries_out.append((d_var, src_vars, fval, is_fixed))
        ordered_items.append((d_var, items_in_bucket))
    if entries_out:
        prob += pulp.lpSum([e[0] for e in entries_out]) <= 1
    return entries_out, deltas, ordered_items, ctr


def create_model(items, sets, augments, filigrees, entries, art_slots, required_slots,
                 raid_item_limit=None, pre_equipped=None, pre_filled_augments=None,
                 pre_filled_filigrees=None,
                 weapon1_eligible_types=None, weapon2_eligible_types=None, require_weapon2=False,
                 maximize_colorless_first=False, gear_preference="balanced",
                 min_keep_k=1, preserve_paradigms=False, *,
                 baseline_bonuses=None,
                 enable_set_augments=False,
                 enable_inline_augments=False,
                 max_asf=None,
                 prevent_augment_ml_bump=False,
                 owned_names=None,
                 owned_preference_mode="all",
                 unowned_item_penalty=0.0,
                 raid_item_penalty=0.0,
                 swap_config=None,
                 carry_forward_items=None,
                 prefer_carry_forward=False,
                 weapon_slots=None):
    """Build the PuLP model once (INV-5). Sets NO objective — every stage does
    that itself via prob.setObjective()."""
    if pre_equipped is None:
        pre_equipped = {}
    if pre_filled_augments is None:
        pre_filled_augments = {}
    if pre_filled_filigrees is None:
        pre_filled_filigrees = {}

    if swap_config:
        effective_pre_equipped = dict(swap_config.get('base_equipped') or {})
        pre_equipped_for_pool = effective_pre_equipped
    else:
        effective_pre_equipped = dict(pre_equipped)
        pre_equipped_for_pool = effective_pre_equipped

    entries = list(entries or [])
    tier_of = {e.stat: e.tier for e in entries}
    caps = {e.stat: float(e.cap) for e in entries if e.cap is not None}

    baseline_by_stat_bt, baseline_totals, baseline_labels = _normalize_baseline_bonuses(
        baseline_bonuses, entries
    )

    prob = pulp.LpProblem("DDO_Gear_Optimization", pulp.LpMaximize)

    item_idx_by_name = {}
    eligible_slots_by_item = {}
    for i, item in enumerate(items):
        item_idx_by_name.setdefault(item['name'], i)
        slots_exp = []
        seen_slots = set()
        for slot in item['slots']:
            if slot == 'Ring':
                for rs in ('Ring_1', 'Ring_2'):
                    if rs not in seen_slots:
                        seen_slots.add(rs)
                        slots_exp.append(rs)
            elif slot not in seen_slots:
                seen_slots.add(slot)
                slots_exp.append(slot)
        if slots_exp:
            eligible_slots_by_item[i] = slots_exp

    hard_slot_notes = []

    def _restrict_weapon_slot_to_craftable_family(slot, eligible_types):
        """Prune disqualified slot candidates before x variables are created."""
        if not eligible_types or slot not in required_slots:
            return
        pre_equipped_name = pre_equipped_for_pool.get(slot)
        other_locked_names = {
            name for s, name in pre_equipped_for_pool.items()
            if s != slot and name and name != pre_equipped_name
        }
        types = {t.strip().lower() for t in eligible_types}
        slot_indices = [i for i, sl in eligible_slots_by_item.items() if slot in sl]

        def _matches_type(i):
            return (items[i].get('weapon_type') or '').lower() in types

        def _is_available(i):
            return items[i]['name'] not in other_locked_names

        candidates = [
            i for i in slot_indices
            if _matches_type(i) and items[i].get('craftable_family') and _is_available(i)
        ]
        if not candidates:
            candidates = [i for i in slot_indices if _matches_type(i) and _is_available(i)]
            types_desc = '/'.join(sorted(t.title() for t in types))
            hard_slot_notes.append(
                f"No {types_desc} weapon from the required craftable families "
                f"(Dinosaur Bone, Undying Age, Legendary Green Steel, Defiled Reliquary, "
                f"Viktranium Experiment crafting, Den of Vipers) was available for {slot} "
                f"under the current filters — fell back to any {types_desc} weapon."
            )
        if not candidates:
            candidates = [i for i in slot_indices if _is_available(i)]

        candidate_set = set(candidates)
        for i in slot_indices:
            if i in candidate_set:
                continue
            if pre_equipped_name and items[i]['name'] == pre_equipped_name:
                continue
            eligible_slots_by_item[i].remove(slot)

    _restrict_weapon_slot_to_craftable_family('Weapon1', weapon1_eligible_types)
    _restrict_weapon_slot_to_craftable_family('Weapon2', weapon2_eligible_types)

    two_handed_types = {
        'handwraps', 'quarterstaff', 'great axe', 'great sword',
        'falchion', 'maul', 'great club', 'longbow', 'shortbow',
    }
    w1_pre = pre_equipped_for_pool.get('Weapon1')
    w1_pre_idx = item_idx_by_name.get(w1_pre) if w1_pre else None
    w1_locked_two_handed = (
        'Weapon1' in required_slots
        and w1_pre_idx is not None
        and 'Weapon1' in eligible_slots_by_item.get(w1_pre_idx, ())
        and (items[w1_pre_idx].get('weapon_type') or '').lower() in two_handed_types
    )
    if w1_locked_two_handed and not pre_equipped_for_pool.get('Weapon2'):
        require_weapon2 = False
        for sl in eligible_slots_by_item.values():
            if 'Weapon2' in sl:
                sl.remove('Weapon2')

    # Prune empty slot lists after weapon restrictions.
    eligible_slots_by_item = {i: sl for i, sl in eligible_slots_by_item.items() if sl}

    # Precompute augment color compatibility before dominance pruning & pooling.
    all_item_colors = {c for it in items for c in (it.get('augments') or ())}
    if enable_inline_augments:
        for it in items:
            for sl in it.get('inline_slots') or ():
                for opt in sl.get('options') or ():
                    for g in opt.get('grant_augments') or ():
                        all_item_colors.add(g)

    compatible_augs_by_color = {}
    for color in all_item_colors:
        compatible_augs_by_color[color] = [
            aug_idx for aug_idx, aug in enumerate(augments)
            if augment_fits_slot(aug.get('types') or aug['type'], color, aug['name'])
        ]
    compatible_aug_sets = {c: set(lst) for c, lst in compatible_augs_by_color.items()}

    useful_colors = {c for c, lst in compatible_augs_by_color.items() if lst}
    if gear_preference == "sun_moon_slots" or preserve_paradigms:
        useful_colors.add('Sun')
        useful_colors.add('Moon')
    if enable_set_augments:
        for aug in augments:
            if aug.get('sets'):
                for c in (aug.get('types') or [aug.get('type')]):
                    if c:
                        useful_colors.add(c)

    active_set_names = {
        k for k, tiers in sets.items()
        if any(buffs for buffs in tiers.values())
    }
    if swap_config and swap_config.get('preserve_core_sets'):
        for k, _m in swap_config.get('core_set_tiers') or ():
            active_set_names.add(k)

    pre_equipped_names = {
        name for s, name in pre_equipped_for_pool.items()
        if s in required_slots and name
    }
    pre_equipped_indices = {
        item_idx_by_name[name] for name in pre_equipped_names
        if name in item_idx_by_name
    }

    owned_lower = (
        {n.strip().lower() for n in owned_names if n and n.strip()}
        if owned_names is not None else None
    )

    cf_lower = (
        {n.strip().lower() for n in (carry_forward_items or ()) if n and n.strip()}
        if prefer_carry_forward and carry_forward_items else None
    )

    # 1. Exact item dominance pruning (computed over unpruned _augment_slot_budget later).
    _prune_dominated_items(
        items, eligible_slots_by_item, active_set_names, useful_colors,
        pre_equipped_names, min_keep_k=min_keep_k,
        preserve_paradigms=preserve_paradigms,
        owned_lower=owned_lower,
        owned_preference_mode=owned_preference_mode,
        check_asf=(max_asf is not None),
        check_ml=bool(prevent_augment_ml_bump),
        carry_forward_lower=cf_lower,
    )

    # 2. Ring symmetry collapse when neither Ring_1 nor Ring_2 is pre_equipped (disabled in swap mode).
    ring_pre_locked = bool(pre_equipped_for_pool.get('Ring_1')) or bool(pre_equipped_for_pool.get('Ring_2'))
    ring_collapsed = (
        not swap_config
        and 'Ring_1' in required_slots
        and 'Ring_2' in required_slots
        and not ring_pre_locked
    )
    if ring_collapsed:
        for i, sl in list(eligible_slots_by_item.items()):
            if 'Ring_1' in sl and 'Ring_2' in sl:
                collapsed_sl = []
                seen_ring = False
                for s in sl:
                    if s in ('Ring_1', 'Ring_2'):
                        if not seen_ring:
                            collapsed_sl.append('Ring')
                            seen_ring = True
                    else:
                        collapsed_sl.append(s)
                eligible_slots_by_item[i] = collapsed_sl

    x = {}
    x_by_slot = collections.defaultdict(list)
    x_by_item = collections.defaultdict(list)
    for i, sl in eligible_slots_by_item.items():
        for slot in sl:
            var = pulp.LpVariable(f"x_{i}_{slot}", cat="Binary")
            x[(i, slot)] = var
            x_by_slot[slot].append((i, var))
            x_by_item[i].append((slot, var))

    item_equipped_expr = {
        i: pulp.lpSum([v for _, v in svs])
        for i, svs in x_by_item.items()
    }

    locked_vars = set()
    swap_vars = {}
    swap_mode = bool(swap_config)
    swappable_base_slot_var = {}
    if swap_config:
        base_eq = swap_config.get('base_equipped') or {}
        allowed_swaps = {s for s in (swap_config.get('allowed_swap_slots') or required_slots) if s in required_slots}
        max_swaps = int(_clamp(int(swap_config.get('max_swapped_slots') or 2), 1, max(1, len(allowed_swaps))))
        for s in required_slots:
            base_name = base_eq.get(s)
            i_base = item_idx_by_name.get(base_name) if base_name else None
            if s not in allowed_swaps:
                if i_base is not None and (i_base, s) in x:
                    prob += x[(i_base, s)] == 1, f"SwapPin_{s}"
                    locked_vars.add((i_base, s))
                elif x_by_slot.get(s):
                    prob += pulp.lpSum([v for _, v in x_by_slot[s]]) == 0, f"SwapEmpty_{s}"
            else:
                if i_base is not None and (i_base, s) in x:
                    swap_v = pulp.LpVariable(f"swapped_{safe_name(s)}", cat="Binary")
                    prob += swap_v == 1 - x[(i_base, s)], f"SwapInd_{s}"
                    swap_vars[s] = swap_v
                    swappable_base_slot_var[(s, i_base)] = x[(i_base, s)]
                elif x_by_slot.get(s):
                    swap_v = pulp.LpVariable(f"swapped_{safe_name(s)}", cat="Binary")
                    prob += swap_v == pulp.lpSum([v for _, v in x_by_slot[s]]), f"SwapInd_{s}"
                    swap_vars[s] = swap_v
        if swap_vars:
            prob += pulp.lpSum(swap_vars.values()) <= max_swaps, "Max_Swap_Slots"
    elif pre_equipped:
        for slot, eq_name in pre_equipped.items():
            if slot in required_slots and eq_name:
                i = item_idx_by_name.get(eq_name)
                if i is not None and (i, slot) in x:
                    prob += x[(i, slot)] == 1
                    locked_vars.add((i, slot))

    aug_idx_by_name = {}
    for idx, a in enumerate(augments):
        aug_idx_by_name.setdefault(a['name'], idx)

    y_locked = {}
    locked_item_color_used = collections.Counter()
    matched_pre_filled_augment_count = 0
    unmatched_pre_filled_augments = []
    locked_aug_counts = collections.Counter()
    locked_set_aug_counts = collections.Counter()
    locked_sup_items = set()
    pinned_inline_choices = set()  # (item_idx, ia_pos, opt_name_lower)

    if pre_filled_augments and pre_equipped_for_pool:
        for slot, aug_entry in pre_filled_augments.items():
            if slot in required_slots and slot in pre_equipped_for_pool:
                eq_name = pre_equipped_for_pool[slot]
                i = item_idx_by_name.get(eq_name)
                if i is None or i not in x_by_item:
                    continue
                item = items[i]
                if isinstance(aug_entry, dict):
                    pairs = []
                    for k, v in aug_entry.items():
                        if isinstance(v, list):
                            for name in v:
                                pairs.append((k, name))
                        else:
                            pairs.append((k, v))
                else:
                    pairs = [(None, aug_name) for aug_name in aug_entry]
                color_counts = collections.Counter(item['augments'])
                used_color_counts = collections.Counter()
                locked_y_for_item = set()
                swappable_var = swappable_base_slot_var.get((slot, i))
                used_inline_pos = set()

                for known_color, aug_name in pairs:
                    if not aug_name:
                        continue
                    matched_aug_idx = aug_idx_by_name.get(aug_name)
                    if matched_aug_idx is None:
                        # Check inline craftable slots on item `i` before flagging unmatched.
                        matched_inline = None
                        if enable_inline_augments and item.get('inline_slots'):
                            c_l = aug_name.strip().lower()
                            k_l = (known_color or '').strip().lower()
                            cands = sorted(
                                item['inline_slots'],
                                key=lambda sl: (0 if sl['type'].strip().lower() == k_l else 1, sl['pos']),
                            )
                            for sl in cands:
                                if sl['pos'] in used_inline_pos:
                                    continue
                                if any(o['name'].strip().lower() == c_l for o in sl.get('options') or ()):
                                    matched_inline = (sl['pos'], c_l)
                                    break
                        if matched_inline is not None:
                            used_inline_pos.add(matched_inline[0])
                            pinned_inline_choices.add((i, matched_inline[0], matched_inline[1]))
                            matched_pre_filled_augment_count += 1
                        else:
                            unmatched_pre_filled_augments.append(f"{aug_name} ({slot})")
                        continue
                    matched_aug = augments[matched_aug_idx]
                    aug_types = matched_aug.get('types') or matched_aug['type']
                    matched_color = None
                    if (known_color
                            and matched_aug_idx in compatible_aug_sets.get(known_color, ())
                            and used_color_counts[known_color] < color_counts[known_color]
                            and (matched_aug_idx, i, known_color) not in locked_y_for_item):
                        matched_color = known_color
                    else:
                        for c in color_counts:
                            if used_color_counts[c] >= color_counts[c]:
                                continue
                            if (matched_aug_idx in compatible_aug_sets.get(c, ())
                                    and augment_fits_slot(aug_types, c, matched_aug['name'])
                                    and (matched_aug_idx, i, c) not in locked_y_for_item):
                                matched_color = c
                                break
                    if matched_color:
                        y_var = pulp.LpVariable(
                            f"y_{matched_aug_idx}_{i}_{safe_name(matched_color)}",
                            cat="Binary",
                        )
                        y_locked[(matched_aug_idx, i, matched_color)] = y_var
                        if swappable_var is not None:
                            prob += y_var == swappable_var
                        else:
                            prob += y_var == 1
                        used_color_counts[matched_color] += 1
                        locked_item_color_used[(i, matched_color)] += 1
                        locked_y_for_item.add((matched_aug_idx, i, matched_color))
                        locked_aug_counts[matched_aug_idx] += 1
                        if matched_aug.get('suppress_set_bonus'):
                            locked_sup_items.add(i)
                        for s_name in matched_aug.get('sets') or ():
                            locked_set_aug_counts[(matched_aug_idx, s_name)] = (
                                locked_set_aug_counts.get((matched_aug_idx, s_name), 0) + 1
                            )
                        matched_pre_filled_augment_count += 1
                    else:
                        unmatched_pre_filled_augments.append(f"{aug_name} ({slot})")

    # 3. Partition unlocked augments into Class 0 (pooled), Class 1 (multi-copy set), Class 2 (suppressing Raid).
    active_colors = sorted(set(all_item_colors))
    u = {}
    q_aug = {}
    augs_by_sig = collections.defaultdict(list)
    class1_augs = []
    class2_suppress_augs = []
    set_aug_set_contrib = collections.defaultdict(list)

    for aug_idx, aug in enumerate(augments):
        aug_sets = [s for s in (aug.get('sets') or ()) if s in active_set_names]
        if enable_set_augments and aug.get('sets'):
            if aug.get('suppress_set_bonus'):
                if aug_sets:
                    class2_suppress_augs.append(aug_idx)
                continue
            elif aug_sets or aug.get('buffs'):
                class1_augs.append(aug_idx)
                continue

        if locked_aug_counts[aug_idx] > 0:
            continue
        sig_colors = frozenset(c for c in active_colors if aug_idx in compatible_aug_sets.get(c, ()))
        if not sig_colors:
            continue
        aug_ml = int(aug.get('ml') or 0) if prevent_augment_ml_bump else 0
        u[aug_idx] = pulp.LpVariable(f"u_{aug_idx}", cat="Binary")
        augs_by_sig[(sig_colors, aug_ml)].append(aug_idx)

    # Inline craftable choices (<ItemAugment><Augment>) per ordinal item slot
    inline_choices = {}
    grant_cap_terms = collections.defaultdict(list)
    inline_set_terms = collections.defaultdict(list)
    inline_item_set_vars = collections.defaultdict(list)

    if enable_inline_augments:
        pinned_map = {(ii, pos): oname for (ii, pos, oname) in pinned_inline_choices}
        for i in sorted(x_by_item.keys()):
            inline_slots = items[i].get('inline_slots')
            if not inline_slots:
                continue
            eq_expr_i = item_equipped_expr[i]
            item_ml_node = int(items[i].get('ml') or 0) if prevent_augment_ml_bump else 0
            for sl in inline_slots:
                ia_pos = sl['pos']
                pinned_name_l = pinned_map.get((i, ia_pos))
                kept_opts = []
                seen_fp = set()
                for opt in sl.get('options') or ():
                    is_pin = bool(pinned_name_l and opt['name'].strip().lower() == pinned_name_l)
                    rel_sets = tuple(sorted(s for s in (opt.get('sets') or ()) if s in active_set_names))
                    has_val = bool(opt.get('buffs')) or bool(rel_sets) or bool(opt.get('grant_augments'))
                    if not is_pin and not has_val:
                        continue
                    if not is_pin:
                        fp = (
                            tuple(sorted(opt.get('buffs') or ())),
                            rel_sets,
                            tuple(sorted(opt.get('grant_augments') or ())),
                        )
                        if fp in seen_fp:
                            continue
                        seen_fp.add(fp)
                    kept_opts.append((opt, is_pin))
                if not kept_opts:
                    continue
                slot_vars = []
                for o_idx, (opt, is_pin) in enumerate(kept_opts):
                    c_var = pulp.LpVariable(f"inl_{i}_{ia_pos}_{o_idx}", cat="Binary")
                    inline_choices[(i, ia_pos, o_idx)] = {
                        'var': c_var,
                        'item_idx': i,
                        'slot_type': sl['type'],
                        'opt': opt,
                    }
                    slot_vars.append(c_var)
                    if is_pin:
                        prob += c_var == eq_expr_i
                    for g_col in opt.get('grant_augments') or ():
                        grant_cap_terms[(g_col, item_ml_node)].append(c_var)
                    for s_name in opt.get('sets') or ():
                        inline_set_terms[s_name].append(c_var)
                        inline_item_set_vars[i].append(c_var)
                prob += pulp.lpSum(slot_vars) <= eq_expr_i, f"InlineExcl_{i}_{ia_pos}"

    y = dict(y_locked)
    for aug_idx, u_var in u.items():
        y[(aug_idx, -1, 'pool')] = u_var

    # Class 1 & Class 2 bounded copy-count variables
    sup_vars = {}
    sup_cols = {}
    sup_demand_terms = collections.defaultdict(list)
    if enable_set_augments and (class1_augs or class2_suppress_augs):
        for aug_idx in class1_augs:
            aug = augments[aug_idx]
            compat_cols = [c for c in active_colors if aug_idx in compatible_aug_sets.get(c, ())]
            if not compat_cols:
                continue
            item_supply = sum(
                max(0, sum(1 for col in (items[i].get('augments') or ()) if col in compat_cols)
                    - sum(locked_item_color_used.get((i, col), 0) for col in compat_cols))
                for i in x_by_item
            )
            max_tier_need = max(
                (m for s_name in (aug.get('sets') or ()) for m in sets.get(s_name, {}).keys()),
                default=1,
            )
            bound = min(max_tier_need, max(0, item_supply))
            if bound <= 0:
                continue
            q_var = pulp.LpVariable(f"qaug_{aug_idx}", lowBound=0, upBound=bound, cat="Integer")
            q_aug[aug_idx] = q_var
            for s_name in set(aug.get('sets') or ()):
                set_aug_set_contrib[s_name].append((q_var, bound))
            if aug.get('buffs'):
                u_var = pulp.LpVariable(f"u_{aug_idx}", cat="Binary")
                u[aug_idx] = u_var
                y[(aug_idx, -1, 'pool')] = u_var
                prob += u_var <= q_var
                prob += q_var <= bound * u_var

            sig_c = frozenset(compat_cols)
            aug_ml = int(aug.get('ml') or 0) if prevent_augment_ml_bump else 0
            augs_by_sig[(sig_c, aug_ml)].append(('q', aug_idx, q_var))

        if class2_suppress_augs:
            min_r_ml = min(int(augments[a].get('ml') or 0) for a in class2_suppress_augs)
            for i in sorted(x_by_item.keys()):
                if i in locked_sup_items:
                    continue
                item_ml = int(items[i].get('ml') or 0)
                if prevent_augment_ml_bump and item_ml < min_r_ml:
                    continue
                item_col_cnt = collections.Counter(items[i].get('augments') or ())
                free_gen = [
                    c for c in _GENERIC_AUGMENT_COLORS
                    if item_col_cnt.get(c, 0) - locked_item_color_used.get((i, c), 0) > 0
                ]
                if not free_gen:
                    continue
                sup_i = pulp.LpVariable(f"sup_{i}", cat="Binary")
                sup_vars[i] = sup_i
                prob += sup_i <= item_equipped_expr[i], f"SupEq_{i}"
                if i in inline_item_set_vars:
                    prob += pulp.lpSum(inline_item_set_vars[i]) <= item_equipped_expr[i] - sup_i, f"SupInlSet_{i}"
                ml_node = item_ml if prevent_augment_ml_bump else 0
                if len(free_gen) == 1:
                    sup_demand_terms[(free_gen[0], ml_node)].append(sup_i)
                else:
                    cols_i = []
                    for c in free_gen:
                        sc_var = pulp.LpVariable(f"supcol_{i}_{safe_name(c)}", lowBound=0, cat="Continuous")
                        sup_cols[(i, c)] = sc_var
                        sup_demand_terms[(c, ml_node)].append(sc_var)
                        cols_i.append(sc_var)
                    prob += pulp.lpSum(cols_i) == sup_i, f"SupCol_{i}"

            total_sup_supply = len(sup_vars)
            active_r = []
            for a_idx in class2_suppress_augs:
                aug = augments[a_idx]
                max_tier_need = max(
                    (m for s_name in (aug.get('sets') or ()) for m in sets.get(s_name, {}).keys()),
                    default=3,
                )
                already_locked = sum(
                    cnt for (la, _sn), cnt in locked_set_aug_counts.items() if la == a_idx
                )
                rem_cap = min(max(0, max_tier_need - already_locked), total_sup_supply)
                if rem_cap <= 0:
                    continue
                q_var = pulp.LpVariable(f"qaug_{a_idx}", lowBound=0, upBound=rem_cap, cat="Integer")
                q_aug[a_idx] = q_var
                active_r.append(a_idx)
                for s_name in set(aug.get('sets') or ()):
                    set_aug_set_contrib[s_name].append((q_var, rem_cap))
            if sup_vars and active_r:
                prob += (
                    pulp.lpSum([q_aug[a_idx] for a_idx in active_r])
                    == pulp.lpSum(sup_vars.values()),
                    "Sup_RaidAug_Coupling",
                )
                if prevent_augment_ml_bump:
                    thresholds = sorted({int(augments[a_idx].get('ml') or 0) for a_idx in active_r})
                    for thr in thresholds:
                        lhs = [q_aug[a_idx] for a_idx in active_r if int(augments[a_idx].get('ml') or 0) >= thr]
                        rhs = [sv for ii, sv in sup_vars.items() if int(items[ii].get('ml') or 0) >= thr]
                        prob += pulp.lpSum(lhs) <= pulp.lpSum(rhs), f"SupML_{thr}"
            elif sup_vars:
                prob += pulp.lpSum(sup_vars.values()) == 0, "Sup_Zero"

    fw = {}
    fm = {}
    fil_idx_by_name = {}
    for idx, f in enumerate(filigrees):
        fil_idx_by_name.setdefault(f['name'], idx)
        fw[idx] = pulp.LpVariable(f"fw_{idx}", cat="Binary")
        fm[idx] = pulp.LpVariable(f"fm_{idx}", cat="Binary")

    pf_fils = (swap_config.get('base_filigrees') if swap_config else pre_filled_filigrees) or {}
    if pf_fils and filigrees:
        w_fils = pf_fils.get('weapon', [])
        a_fils = pf_fils.get('artifact', [])

        for fname in w_fils:
            if not fname:
                continue
            idx = fil_idx_by_name.get(fname)
            if idx is not None:
                prob += fw[idx] == 1

        for fname in a_fils:
            if not fname:
                continue
            idx = fil_idx_by_name.get(fname)
            if idx is not None:
                prob += fm[idx] == 1

    x_items_by_set = collections.defaultdict(set)
    x_by_set = collections.defaultdict(list)
    for i, svs in x_by_item.items():
        if i in locked_sup_items:
            continue
        vars_i = [v for _, v in svs]
        for k in set(items[i].get('sets') or ()):
            x_items_by_set[k].add(i)
            x_by_set[k].extend(vars_i)

    fil_by_set = collections.defaultdict(list)
    for idx, f in enumerate(filigrees):
        f_sets = f.get('sets') or ([f['set']] if f.get('set') else [])
        for k in set(f_sets):
            if k:
                fil_by_set[k].append(idx)

    def _set_pieces_expr_and_max(k):
        items_k = x_items_by_set.get(k, set())
        aug_c = set_aug_set_contrib.get(k, ())
        inl_c = inline_set_terms.get(k, ())
        locked_aug_k = sum(cnt for (_a, sn), cnt in locked_set_aug_counts.items() if sn == k)
        fil_k = fil_by_set.get(k, ()) if filigrees else ()
        max_p = (
            len(items_k)
            + (2 * len(fil_k))
            + sum(b for _v, b in aug_c)
            + len(inl_c)
            + locked_aug_k
        )
        pieces = pulp.lpSum(x_by_set.get(k, ()))
        if sup_vars:
            sup_k = [sup_vars[i] for i in items_k if i in sup_vars]
            if sup_k:
                pieces -= pulp.lpSum(sup_k)
        if aug_c:
            pieces += pulp.lpSum([qv for qv, _b in aug_c])
        if inl_c:
            pieces += pulp.lpSum(inl_c)
        if locked_aug_k:
            pieces += locked_aug_k
        if fil_k:
            pieces += pulp.lpSum([fw[idx] + fm[idx] for idx in fil_k])
        return pieces, max_p

    w_vars = {}
    set_pieces_exprs = {}
    for k, tiers in sets.items():
        pieces, max_pieces = _set_pieces_expr_and_max(k)
        surviving_tiers = [m for m, buffs in tiers.items() if buffs and max_pieces >= m]
        if not surviving_tiers:
            continue
        set_pieces_exprs[k] = pieces
        k_safe = safe_name(k)
        for m in surviving_tiers:
            w_var = pulp.LpVariable(f"w_{k_safe}_{m}", cat="Binary")
            w_vars[(k, m)] = w_var
            prob += m * w_var <= pieces

    if swap_config and swap_config.get('preserve_core_sets'):
        for k_core, m_core in swap_config.get('core_set_tiers') or ():
            if k_core in set_pieces_exprs:
                pieces_k = set_pieces_exprs[k_core]
            else:
                pieces_k, _mp = _set_pieces_expr_and_max(k_core)
            prob += pieces_k >= int(m_core), f"SwapKeepSet_{safe_name(k_core)}_{int(m_core)}"

    z = {}

    for slot in required_slots:
        if ring_collapsed and slot in ('Ring_1', 'Ring_2'):
            continue
        if x_by_slot[slot]:
            prob += pulp.lpSum([v for _, v in x_by_slot[slot]]) <= 1
    if ring_collapsed and x_by_slot.get('Ring'):
        prob += pulp.lpSum([v for _, v in x_by_slot['Ring']]) <= 2

    for i, eq_expr in item_equipped_expr.items():
        prob += eq_expr <= 1

    minor_item_indices = [i for i in x_by_item if items[i].get('minor')]
    minor_vars = []
    locked_non_minor_slots = {s for (i, s) in locked_vars if not items[i].get('minor')}
    locked_minor_count = sum(1 for (i, s) in locked_vars if items[i].get('minor'))
    has_unblocked_minor = False
    for i in minor_item_indices:
        for s, var in x_by_item[i]:
            minor_vars.append(var)
            if s == 'Ring':
                if 'Ring_1' not in locked_non_minor_slots or 'Ring_2' not in locked_non_minor_slots:
                    has_unblocked_minor = True
            elif s not in locked_non_minor_slots:
                has_unblocked_minor = True
    if minor_vars and (locked_minor_count > 0 or has_unblocked_minor):
        prob += pulp.lpSum(minor_vars) == max(1, locked_minor_count)

    if 'Weapon1' in required_slots and x_by_slot['Weapon1']:
        prob += pulp.lpSum([v for _, v in x_by_slot['Weapon1']]) == 1, "Weapon1_Always_Required"

    handwraps_in_w1 = [
        v for i, v in x_by_slot.get('Weapon1', ())
        if (items[i].get('weapon_type') or '').lower() == 'handwraps'
    ]
    handwraps_in_w2 = [
        v for i, v in x_by_slot.get('Weapon2', ())
        if (items[i].get('weapon_type') or '').lower() == 'handwraps'
    ]
    if handwraps_in_w1 and x_by_slot.get('Weapon2'):
        w2_all = [v for _, v in x_by_slot['Weapon2']]
        prob += (pulp.lpSum(w2_all) <= 1 - pulp.lpSum(handwraps_in_w1)), "Handwraps_In_W1_Locks_Weapon2"
    if handwraps_in_w2 and x_by_slot.get('Weapon1'):
        w1_all = [v for _, v in x_by_slot['Weapon1']]
        prob += (pulp.lpSum(w1_all) <= 1 - pulp.lpSum(handwraps_in_w2)), "Handwraps_In_W2_Locks_Weapon1"

    if require_weapon2 and 'Weapon2' in required_slots and x_by_slot.get('Weapon2'):
        prob += pulp.lpSum([v for _, v in x_by_slot['Weapon2']]) == 1, "Weapon2_Required"

    if raid_item_limit is not None and raid_item_limit >= 0:
        raid_vars = [
            v for i, svs in x_by_item.items() if items[i].get('is_raid')
            for _, v in svs
        ]
        locked_raid_count = sum(1 for (i, _s) in locked_vars if items[i].get('is_raid'))
        if raid_vars:
            prob += pulp.lpSum(raid_vars) <= max(raid_item_limit, locked_raid_count), "Max_Raid_Items"

    if max_asf is not None:
        asf_pairs = []
        for (i, s), var in x.items():
            asf_v = int(items[i].get('asf') or 0)
            if asf_v > 0 and s in ('Armor', 'Weapon2'):
                asf_pairs.append((var, asf_v))
        if asf_pairs:
            locked_asf_sum = sum(int(items[i].get('asf') or 0) for (i, s) in locked_vars if s in ('Armor', 'Weapon2'))
            effective_max_asf = max(int(max_asf), locked_asf_sum)
            if locked_asf_sum > int(max_asf):
                hard_slot_notes.append(
                    f"Locked items have combined Arcane Spell Failure {locked_asf_sum}%, exceeding limit {int(max_asf)}%."
                )
            prob += pulp.LpAffineExpression(asf_pairs) <= effective_max_asf, "Max_Combined_ASF"

    # Build (color, ml_node) supply & demand flow equations
    ml_nodes = (
        sorted({int(items[i].get('ml') or 0) for i in x_by_item})
        if prevent_augment_ml_bump else [0]
    )
    demand_terms = collections.defaultdict(list)
    for (k, ml_t), lst in sup_demand_terms.items():
        demand_terms[(k, ml_t)].extend(lst)

    for sig_idx, (sig, aug_ml) in enumerate(
        sorted(augs_by_sig.keys(), key=lambda key: (len(key[0]), sorted(key[0]), key[1]))
    ):
        aug_entries = augs_by_sig[(sig, aug_ml)]
        supply_vars = [
            entry[2] if isinstance(entry, tuple) else u[entry]
            for entry in aug_entries
        ]
        target_nodes = [
            (c, ml_n)
            for c in sorted(sig)
            for ml_n in ml_nodes
            if (not prevent_augment_ml_bump) or ml_n >= aug_ml
        ]
        if not target_nodes:
            prob += pulp.lpSum(supply_vars) == 0, f"AugInfeas_{sig_idx}"
            continue
        if len(target_nodes) == 1:
            demand_terms[target_nodes[0]].extend(supply_vars)
        else:
            flow_vars = []
            for c, ml_n in target_nodes:
                f_var = pulp.LpVariable(
                    f"aflow_{sig_idx}_{safe_name(c)}_{ml_n}",
                    lowBound=0,
                    cat="Continuous",
                )
                flow_vars.append(f_var)
                demand_terms[(c, ml_n)].append(f_var)
            prob += (
                pulp.lpSum(flow_vars) == pulp.lpSum(supply_vars),
                f"AugFlow_{sig_idx}",
            )

    item_color_counts = {
        i: collections.Counter(items[i].get('augments') or ())
        for i in x_by_item
    }
    for c in active_colors:
        for ml_n in ml_nodes:
            d_terms = demand_terms.get((c, ml_n))
            if not d_terms:
                continue
            cap_pairs = []
            for i, svs in x_by_item.items():
                if prevent_augment_ml_bump and int(items[i].get('ml') or 0) != ml_n:
                    continue
                free_cnt = item_color_counts[i].get(c, 0) - locked_item_color_used.get((i, c), 0)
                if free_cnt > 0:
                    for _slot, var in svs:
                        cap_pairs.append((var, free_cnt))
            rhs = pulp.LpAffineExpression(cap_pairs) if cap_pairs else 0
            g_terms = grant_cap_terms.get((c, ml_n))
            if g_terms:
                rhs = rhs + pulp.lpSum(g_terms)
            prob += (
                pulp.lpSum(d_terms) <= rhs,
                f"AugCap_{safe_name(c)}_{ml_n}",
            )

    if filigrees:
        max_w_slots = MAX_WEAPON_FILIGREES
        if weapon_slots is not None:
            max_w_slots = min(MAX_WEAPON_FILIGREES, max(0, int(weapon_slots)))
        locked_weapon_count = len((pf_fils or {}).get('weapon') or [])
        max_w_slots = max(max_w_slots, locked_weapon_count)
        prob += pulp.lpSum(fw.values()) <= max_w_slots

        locked_art_count = len((pf_fils or {}).get('artifact') or [])
        max_fm_slots_expr = []
        for i in minor_item_indices:
            item = items[i]
            if item['name'] == "Epic Voice of the Master":
                item_cap = 1
            elif item.get('ml', 0) >= 33:
                item_cap = 5
            elif item.get('ml', 0) >= 29:
                item_cap = 3
            elif item.get('ml', 0) >= 20:
                item_cap = 1
            else:
                item_cap = 0

            slots_for_item = min(max(0, int(art_slots)), item_cap) if art_slots is not None else item_cap
            slots_for_item = max(slots_for_item, locked_art_count)
            max_fm_slots_expr.append(slots_for_item * item_equipped_expr[i])

        if max_fm_slots_expr:
            prob += pulp.lpSum(fm.values()) <= pulp.lpSum(max_fm_slots_expr)
        else:
            prob += pulp.lpSum(fm.values()) <= 0

    # ---- sources, upper bounds, usable priorities -------------------------
    sources = build_sources(
        items, sets, augments, filigrees, x, y, fw, fm, w_vars,
        inline_choices=inline_choices if enable_inline_augments else None,
    )

    ub_all = compute_stat_upper_bounds(
        sources, items, required_slots, caps, True, baseline_by_stat_bt=baseline_by_stat_bt
    )
    ub_nofil = compute_stat_upper_bounds(
        sources, items, required_slots, caps, False, baseline_by_stat_bt=baseline_by_stat_bt
    )

    colorless_covered_notes = []
    if maximize_colorless_first:
        colorless_aug_names = {
            a['name'] for a in augments
            if 'colorless' in {str(t).strip().lower() for t in (a.get('types') or [a['type']])}
            or COLORLESS_AUGMENT_NAME_PATTERN.match(a['name'].strip())
        }
        tier_of_stat = {e.stat: e.tier for e in entries}
        sources_by_stat = collections.defaultdict(list)
        colorless_ub_overrides = {}
        for (stat, b_type), srclist in sources.items():
            sources_by_stat[stat].append((b_type, srclist))
            tier = tier_of_stat.get(stat)
            if tier is None or tier < 3:
                continue
            max_item = max((val for val, var, sname, origin in srclist
                           if origin == 'item'), default=0.0)
            max_colorless = max(
                (val for val, var, sname, origin in srclist
                 if origin == 'augment' and sname in colorless_aug_names),
                default=0.0)
            if max_colorless > 0 and max_colorless >= max_item - 1:
                colorless_ub_overrides[(stat, b_type)] = max_colorless

        if colorless_ub_overrides:
            aug_budget = _augment_slot_budget(items, required_slots)
            for ub_dict in (ub_all, ub_nofil):
                for stat in list(ub_dict.keys()):
                    tier = tier_of_stat.get(stat)
                    if tier is None or tier < 3:
                        continue
                    replacement = 0.0
                    seen_bts = set()
                    for bt, srclist in sources_by_stat.get(stat, ()):
                        seen_bts.add(bt)
                        b_val = baseline_by_stat_bt.get((stat, bt), 0.0)
                        if not srclist and b_val <= 0:
                            continue
                        if (stat, bt) in colorless_ub_overrides:
                            replacement += max(colorless_ub_overrides[(stat, bt)], b_val)
                        elif _is_stacking(bt):
                            replacement += b_val + _stacking_family_bound(
                                srclist, required_slots, aug_budget)
                        else:
                            replacement += max(max(t[0] for t in srclist), b_val)
                    for (bs_stat, bs_bt), b_val in baseline_by_stat_bt.items():
                        if bs_stat == stat and bs_bt not in seen_bts:
                            replacement += b_val
                    if replacement > 0:
                        if stat in caps:
                            replacement = min(replacement, float(caps[stat]))
                        ub_dict[stat] = max(replacement, UB_FLOOR)
            for (stat, b_type), aug_val in colorless_ub_overrides.items():
                colorless_covered_notes.append(
                    f"'{stat}' ({b_type}): colorless augment covers "
                    f"{aug_val:.0f} of max {max((v for v, _, _, o in sources[(stat, b_type)] if o == 'item'), default=0):.0f}")

    usable_entries = [e for e in entries if e.stat in ub_all]
    unmatched = [e.stat for e in entries if e.stat not in ub_all]
    weights = compute_tier_weights(usable_entries)

    flat_weights = {}
    for tier_map in weights.values():
        flat_weights.update(tier_map)

    notes = list(hard_slot_notes)

    if colorless_covered_notes:
        notes.append(
            "Maximize colorless first: " + "; ".join(colorless_covered_notes))

    if unmatched_pre_filled_augments:
        notes.append(
            "Pre-filled augment(s) not credited (no matching augment data found): "
            + ", ".join(unmatched_pre_filled_augments))

    listed = {e.stat.lower() for e in entries}
    if WEAPON_STAT_COMPOSITE in listed and (listed & WEAPON_COMPOSITE_COMPONENTS):
        notes.append(
            "'weapon base damage' is listed alongside one of its components "
            "('weapon damage' / 'base damage dice'); the two overlap and the "
            "combination should be blocked in the priority picker.")

    # ---- z (display truth, INV-1) and z_nofil (§3.3) -----------------------
    source_counter = 0
    z_counter = 0
    sources_tracking = collections.defaultdict(list)
    d_vars = {}
    dn_vars = {}
    z_nofil = {}

    all_stat_bt_keys = sorted(set(sources.keys()) | set(baseline_by_stat_bt.keys()))
    for (stat, b_type) in all_stat_bt_keys:
        srclist = sources.get((stat, b_type), ())
        b_val = baseline_by_stat_bt.get((stat, b_type), 0.0)
        if not srclist and b_val <= 0:
            continue
        z_counter += 1
        z_var = pulp.LpVariable(f"z_{z_counter}_{safe_name(stat)}_{safe_name(b_type)}", lowBound=0)
        z[(stat, b_type)] = z_var

        if _is_stacking(b_type):
            expr = [val * var for val, var, _sn, _orig in srclist]
            for val, var, sname, origin in srclist:
                sources_tracking[(stat, b_type)].append((var, val, sname, origin))
            prob += z_var == (b_val + pulp.lpSum(expr) if b_val > 0 else pulp.lpSum(expr))
        else:
            entry_list, deltas, ordered_items, source_counter = _build_bucketed_selectors(
                prob, srclist, "d", source_counter, baseline_val=b_val
            )
            for d_var, items_in_bucket in ordered_items:
                if not items_in_bucket and b_val > 0:
                    sources_tracking[(stat, b_type)].append(
                        (d_var, b_val, baseline_labels.get((stat, b_type), "Build Baseline"), 'baseline')
                    )
                for _var, v, sname, origin in items_in_bucket:
                    sources_tracking[(stat, b_type)].append((d_var, v, sname, origin))
            prob += z_var == pulp.lpSum(deltas)
            d_vars[(stat, b_type)] = entry_list

        tier = tier_of.get(stat)
        has_filigree = any(t[3] == 'filigree' for t in srclist)
        if tier is None or tier < 2 or not has_filigree:
            z_nofil[(stat, b_type)] = z_var
            continue

        sub = [t for t in srclist if t[3] != 'filigree']
        zn_var = pulp.LpVariable(f"zn_{z_counter}_{safe_name(stat)}_{safe_name(b_type)}", lowBound=0)
        if not sub:
            prob += zn_var == b_val
        elif _is_stacking(b_type):
            expr_nf = [val * var for val, var, _s, _o in sub]
            prob += zn_var == (b_val + pulp.lpSum(expr_nf) if b_val > 0 else pulp.lpSum(expr_nf))
        else:
            dn_list, dn_deltas, _dn_items, source_counter = _build_bucketed_selectors(
                prob, sub, "dn", source_counter, baseline_val=b_val
            )
            prob += zn_var == pulp.lpSum(dn_deltas)
            dn_vars[(stat, b_type)] = dn_list

        z_nofil[(stat, b_type)] = zn_var

    # ---- n_s: normalized excess-over-baseline attainment (§3.5) ------------
    by_stat = collections.defaultdict(list)
    for (stat, b_type) in z.keys():
        by_stat[stat].append(b_type)

    n = {}
    upper_bounds = {}
    headroom = {}
    for e in usable_entries:
        stat = e.stat
        if stat in n:
            continue
        tier = e.tier
        src = z if tier == 1 else z_nofil
        total = pulp.lpSum([src[(stat, bt)] for bt in by_stat.get(stat, [])])
        ub = ub_all[stat] if tier == 1 else ub_nofil.get(stat, UB_FLOOR)
        b_tot = float(baseline_totals.get(stat, 0.0))
        hr = max(0.0, ub - b_tot)

        n_var = pulp.LpVariable(f"n_{safe_name(stat)}", lowBound=0, upBound=1.0)
        if b_tot <= 0.0:
            prob += ub * n_var <= total
        elif hr > 1e-9:
            prob += hr * n_var <= total - b_tot
        else:
            prob += n_var == (1.0 if (ub > 0 and b_tot >= ub - 1e-6) else 0.0)
        n[stat] = n_var
        upper_bounds[stat] = ub
        headroom[stat] = hr

        if tier >= 2 and ub <= UB_FLOOR and ub_all.get(stat, 0.0) > UB_FLOOR:
            notes.append(
                f"'{stat}' (tier {tier}) is only obtainable from filigrees, which "
                f"tiers 2+ do not consider; it contributes 0 to its tier goal.")

    # ---- Stage-0 minimum floor soft slacks --------------------------------
    floor_slack = {}
    floor_targets = {}
    floor_goal_terms = []
    has_floors = False
    for e in entries:
        if e.min_floor is None or float(e.min_floor) <= 0:
            continue
        if e.stat in floor_slack:
            continue
        req_fl = float(e.min_floor)
        has_floors = True
        floor_targets[e.stat] = req_fl
        slack_v = pulp.LpVariable(f"flslack_{safe_name(e.stat)}", lowBound=0, upBound=req_fl, cat="Continuous")
        floor_slack[e.stat] = slack_v
        tot_disp = pulp.lpSum([z[(e.stat, bt)] for bt in by_stat.get(e.stat, [])])
        prob += tot_disp + slack_v >= req_fl, f"MinFloor_{safe_name(e.stat)}"
        w_f = (1.0 + 0.1 * max(0, 6 - e.tier)) / (1.0 + 0.1 * e.order)
        floor_goal_terms.append(-(w_f / req_fl) * slack_v)
    floor_goal = pulp.lpSum(floor_goal_terms) if floor_goal_terms else None

    # ---- tier-4 breadth binaries (§3.7) -----------------------------------
    present = {}
    for e in usable_entries:
        if e.tier != 4 or e.stat in present:
            continue
        stat = e.stat
        p_var = pulp.LpVariable(f"present_{safe_name(stat)}", cat="Binary")

        theta = WEAPON_TIER4_BASELINES.get(stat.lower())
        if theta is not None:
            total = pulp.lpSum([z[(stat, bt)] for bt in by_stat.get(stat, [])])
            prob += theta * p_var <= total
        else:
            indicators = []
            for bt in by_stat.get(stat, []):
                key = (stat, bt)
                if _is_stacking(bt):
                    indicators.extend([var for val, var, _s, _o in sources.get(key, ()) if val > 0])
                else:
                    indicators.extend([dv for dv, svs, val, _isfixed in d_vars.get(key, ()) if val > 0 and svs])
            if e.cap and baseline_totals.get(stat, 0.0) >= float(e.cap):
                prob += p_var == 1
            elif indicators:
                prob += p_var <= pulp.lpSum(indicators)
            else:
                prob += p_var == 0
        present[stat] = p_var

    # ---- goal expressions G_t (§3.7) --------------------------------------
    goals = {}
    for tier, tier_weights in weights.items():
        magnitude = pulp.lpSum([w * n[s] for s, w in tier_weights.items() if s in n])
        if tier == 4:
            breadth_scale = 1.0 + sum(tier_weights.values())  # == 2.0 by construction
            breadth = pulp.lpSum([present[s] for s in tier_weights if s in present])
            goals[tier] = breadth_scale * breadth + magnitude
        else:
            goals[tier] = magnitude

    # ---- consolidation penalty P (§3.9) -----------------------------------
    penalty_item = pulp.lpSum(list(x.values()))

    dup_terms = []
    for (stat, b_type), srclist in sources.items():
        if _is_stacking(b_type):
            continue
        nonset_vars = [var for _v, var, _sn, orig in srclist if orig != 'set']
        if not nonset_vars:
            continue
        nonset_d = [
            d_var for d_var, _bvars, _val_, is_fixed in d_vars.get((stat, b_type), ())
            if not is_fixed
        ]
        dup_terms.extend(nonset_vars)
        for d_var in nonset_d:
            dup_terms.append(-d_var)
    penalty_dup = pulp.lpSum(dup_terms)

    # ---- soft acquisition penalties (owned_preference_mode, raid_penalty) --
    has_prefer = (owned_preference_mode == 'prefer' and owned_lower is not None)
    unowned_w = float(_clamp(float(unowned_item_penalty or 0.0), 0.0, 1.0)) if has_prefer else 0.0
    raid_w = float(_clamp(float(raid_item_penalty or 0.0), 0.0, 1.0))
    locked_slots_set = {s for (_i, s) in locked_vars}

    p_unowned_vars = []
    if has_prefer:
        for i, svs in x_by_item.items():
            if i in pre_equipped_indices:
                continue
            if items[i]['name'].strip().lower() not in owned_lower:
                for _s, v in svs:
                    p_unowned_vars.append(v)

    p_raid_vars = []
    if raid_w > 0:
        for i, svs in x_by_item.items():
            if items[i].get('is_raid'):
                for s, v in svs:
                    if (i, s) not in locked_vars:
                        p_raid_vars.append(v)

    denom = max(1, len(required_slots))
    tie_parts = []
    tier_parts = []
    cons_parts = []
    if p_unowned_vars:
        p_u_expr = pulp.lpSum(p_unowned_vars)
        tie_parts.append(1e-6 * p_u_expr)
        if unowned_w > 0:
            tier_parts.append((unowned_w / denom) * p_u_expr)
        cons_parts.append(max(2.0, 2.0 + 4.0 * unowned_w) * p_u_expr)
    if p_raid_vars:
        p_r_expr = pulp.lpSum(p_raid_vars)
        tie_parts.append(1e-6 * p_r_expr)
        if raid_w > 0:
            tier_parts.append((raid_w / denom) * p_r_expr)
        cons_parts.append(max(1.5, 1.5 + 4.0 * raid_w) * p_r_expr)

    cf_vars = []
    if cf_lower:
        for i, svs in x_by_item.items():
            if i in pre_equipped_indices:
                continue
            if items[i]['name'].strip().lower() in cf_lower:
                for _s, v in svs:
                    cf_vars.append(v)
    if cf_vars:
        cons_parts.append(-0.5 * pulp.lpSum(cf_vars))

    soft_penalty_tie = pulp.lpSum(tie_parts) if tie_parts else pulp.lpSum([])
    soft_penalty_tier = pulp.lpSum(tier_parts) if tier_parts else pulp.lpSum([])
    soft_penalty_cons = pulp.lpSum(cons_parts) if cons_parts else pulp.lpSum([])

    # ---- filigree tie-break B (§3.8) --------------------------------------
    filigree_tiebreak = pulp.lpSum([])
    if filigrees:
        scores = []
        for idx, f in enumerate(filigrees):
            score = 0.0
            for stat, b_type, val in f['buffs']:
                w = flat_weights.get(stat)
                ub = upper_bounds.get(stat)
                if w and ub:
                    score += w * (val / ub)
            scores.append(score)
        max_score = max(scores) if scores else 0.0
        if max_score > 0:
            filigree_tiebreak = pulp.lpSum([
                (score / max_score) * (fw[idx] + fm[idx])
                for idx, score in enumerate(scores) if score > 0
            ])

    # ---- §3.11 gear preference bonus ----------------------------------------
    preference_bonus = _compute_preference_bonus(
        items, item_equipped_expr, w_vars, gear_preference
    )
    if cf_vars:
        preference_bonus = preference_bonus + EPS_CARRY_FORWARD * pulp.lpSum(cf_vars)

    return Model(
        prob=prob, x=x, y=y, fw=fw, fm=fm, w_vars=w_vars,
        z=z, z_nofil=z_nofil, d_vars=d_vars, dn_vars=dn_vars,
        n=n, present=present, goals=goals,
        penalty_item=penalty_item, penalty_dup=penalty_dup,
        filigree_tiebreak=filigree_tiebreak,
        preference_bonus=preference_bonus,
        sources_tracking=sources_tracking,
        upper_bounds=upper_bounds, weights=weights, unmatched=unmatched,
        items=items, sets=sets, augments=augments, filigrees=filigrees,
        required_slots=list(required_slots), entries=entries,
        tier_of=tier_of, caps=caps, sources=dict(sources),
        upper_bounds_all=ub_all, upper_bounds_nofil=ub_nofil,
        notes=notes,
        item_equipped_expr=item_equipped_expr,
        pre_equipped_indices=pre_equipped_indices,
        q_aug=q_aug,
        sup_vars=sup_vars,
        sup_cols=sup_cols,
        locked_sup_items=locked_sup_items,
        inline_choices=inline_choices,
        floor_goal=floor_goal,
        floor_slack=floor_slack,
        floor_targets=floor_targets,
        has_floors=has_floors,
        soft_penalty_tie=soft_penalty_tie,
        soft_penalty_tier=soft_penalty_tier,
        soft_penalty_cons=soft_penalty_cons,
        swap_vars=swap_vars,
        swap_mode=swap_mode,
        baseline_bonuses=list(baseline_bonuses or ()),
        baseline_by_stat_bt=baseline_by_stat_bt,
        baseline_totals=baseline_totals,
        headroom=headroom,
        prevent_augment_ml_bump=bool(prevent_augment_ml_bump),
    )


# ---------------------------------------------------------------------------
# §4 — solve driver helpers
# ---------------------------------------------------------------------------

def resolve_glpsol_path():
    """GLPSOL_PATH is set by app.go's runSolver() to the bundled glpsol binary
    it just extracted (alongside its shared libraries — see extractSolver in
    app.go and build_releases.sh's per-platform staging). Falling back to a
    PATH lookup keeps `python solver.py` usable directly from a dev checkout,
    without the Go app in the loop, as long as GLPK is installed locally.
    Returns None if neither resolves to anything."""
    env_path = os.environ.get("GLPSOL_PATH")
    if env_path and os.path.isfile(env_path):
        return env_path
    return shutil.which("glpsol")


def _glpk_cmd(tmlim=None, msg=1):
    """Centralizes the GLPK invocation formerly duplicated at two call sites.

    glpsol's path, and the directory solver_progress.log is written into,
    both come from resolve_glpsol_path() rather than a hardcoded install path
    / the process's CWD — a hardcoded "/opt/homebrew/bin/glpsol" only ever
    worked on one specific Homebrew-on-Apple-Silicon machine, and CWD is not
    guaranteed writable once this runs from an installed app bundle. Callers
    that can fail fast should call resolve_glpsol_path() themselves first
    (see solver.py's main()) — this function still raises if it's missing,
    but _solve()'s broad except would otherwise swallow that into a generic
    "no feasible solution" rather than surfacing the real cause.
    """
    glpsol_path = resolve_glpsol_path()
    if not glpsol_path:
        raise RuntimeError(
            "glpsol not found. Set GLPSOL_PATH, or install GLPK so 'glpsol' is on PATH.")
    env_log_dir = (os.environ.get("DDO_SOLVER_LOG_DIR") or "").strip()
    if env_log_dir and os.path.isdir(env_log_dir) and os.access(env_log_dir, os.W_OK):
        log_dir = env_log_dir
    else:
        log_dir = os.path.dirname(glpsol_path) or "."
        if not os.access(log_dir, os.W_OK):
            import tempfile
            log_dir = tempfile.gettempdir()
    options = ["--log", os.path.join(log_dir, "solver_progress.log")]
    if tmlim:
        # GLPK's --tmlim takes integer seconds.
        options += ["--tmlim", str(int(max(1, round(tmlim))))]
    return pulp.GLPK_CMD(msg=msg, path=glpsol_path, options=options)


def resolve_solver_backend():
    """Return active MIP solver backend ('highs', 'glpk', or None).
    Honors DDO_SOLVER ('auto', 'highs', 'glpk')."""
    pref = (os.environ.get("DDO_SOLVER") or "auto").strip().lower()
    if pref == "glpk":
        return "glpk" if resolve_glpsol_path() else None
    if pref == "highs":
        try:
            return "highs" if pulp.HiGHS(msg=False).available() else None
        except Exception:
            return None
    try:
        if pulp.HiGHS(msg=False).available():
            return "highs"
    except Exception:
        pass
    return "glpk" if resolve_glpsol_path() else None


def _make_solver(tmlim=None, msg=0):
    backend = resolve_solver_backend()
    if backend == "highs":
        kwargs = {
            "msg": bool(msg),
            "gapRel": 1e-6,
            "threads": min(4, os.cpu_count() or 1),
        }
        if tmlim is not None:
            kwargs["timeLimit"] = float(max(1.0, float(tmlim)))
        return pulp.HiGHS(**kwargs)
    if backend == "glpk":
        return _glpk_cmd(tmlim=tmlim, msg=msg)
    raise RuntimeError(
        "No MIP solver backend available (highspy unavailable and glpsol not found).")


def _has_incumbent(prob):
    """True iff solver produced a usable incumbent and every LpVariable has a value.

    Checks status/sol_status so HiGHS/GLPK timeouts without an incumbent cannot pass
    through stale variable values.
    """
    if getattr(prob, "status", None) == pulp.LpStatusNotSolved:
        return False
    if getattr(prob, "sol_status", None) == pulp.LpSolutionNoSolutionFound:
        return False
    for v in prob.variables():
        if v.varValue is None:
            return False
    return True


def _snapshot(prob):
    """var.name -> varValue. prob.solve() overwrites varValue on every variable,
    so a failed stage would otherwise destroy the previous solution."""
    return {v.name: v.varValue for v in prob.variables()}


def _restore(prob, snap):
    if not snap:
        return
    for v in prob.variables():
        if v.name in snap:
            v.varValue = snap[v.name]


def _solve(prob, tmlim):
    try:
        status = prob.solve(_make_solver(tmlim=tmlim, msg=0))
    except Exception:
        for v in prob.variables():
            v.varValue = None
        return pulp.LpStatusNotSolved
    if (status == pulp.LpStatusNotSolved
            or getattr(prob, "sol_status", pulp.LpSolutionOptimal) == pulp.LpSolutionNoSolutionFound):
        for v in prob.variables():
            v.varValue = None
    return status


def _lock_tolerance(value):
    """§4.4 — float hygiene only. NOT the (out-of-scope) tier_slack knob.
    Do not widen this to make consolidation more aggressive: it would silently
    change tier semantics.

    This is the tolerance BUILT INTO the constraint (`G_t >= V_t - tol`). The
    post-solve self-check must use _lock_check_tolerance() instead — see there.
    """
    return max(1e-5, abs(value) * 1e-6)


# Numerical headroom the post-solve self-check needs ON TOP of the tolerance
# already baked into the tier_lock_t constraint. Two independent sources, both
# strictly numerical (neither one relaxes tier semantics):
#
#   * GLPK's own primal feasibility tolerance (--tol_bnd, default 1e-7): a row
#     is "satisfied" once it is within that of its bound, so a returned solution
#     may sit up to ~1e-7 below the lock's RHS in GLPK's own arithmetic.
#   * The solution file round trip: glpsol's -w writer emits 12 significant
#     digits, so every n_s / present_s value we read back carries ~1e-12
#     relative error, and G_t recomputed from them inherits it.
#
# 1e-6 absolute keeps a 10x margin over the first and dwarfs the second, while
# staying 10x TIGHTER than _lock_tolerance's own 1e-5 floor — the worst-case
# accepted regression moves from 1e-5 to 1.1e-5 on goals of magnitude ~1, which
# is still pure float hygiene and not a semantic change.
LOCK_CHECK_SLACK_ABS = 1e-6
LOCK_CHECK_SLACK_REL = 1e-9


def _lock_check_tolerance(value):
    """Tolerance for verifying a previously locked tier still holds (§4.6).

    MUST be strictly looser than _lock_tolerance(). The lock constraint is
    `G_t >= V_t - _lock_tolerance(V_t)`, and every later stage maximizes a
    different goal, so the solver deliberately spends that entire slack and
    parks G_t exactly ON the bound. Checking with the same tolerance therefore
    tests `recomputed_G_t < RHS` against a value the solver set equal to RHS —
    a zero-margin comparison whose outcome is decided by whether the 12-digit
    round trip through GLPK's solution file rounded the last digit up or down.
    That coin flip, not any real regression, was the source of the spurious
    "lock_violation" statuses (each one discarded a good incumbent and left the
    run degraded).
    """
    return _lock_tolerance(value) + max(LOCK_CHECK_SLACK_ABS,
                                        abs(value) * LOCK_CHECK_SLACK_REL)


def _first_lock_violation(model, locked, locked_floors=None):
    """The lowest locked tier (or 'floor') whose goal no longer holds, or None."""
    for j in sorted(locked):
        if _goal_value(model.goals[j]) < locked[j] - _lock_check_tolerance(locked[j]):
            return j
    if locked_floors:
        for stat, locked_slack in locked_floors.items():
            sv = model.floor_slack.get(stat)
            if sv is not None and _val(sv) > locked_slack + _lock_check_tolerance(locked_slack):
                return f"floor:{stat}"
    return None


def _goal_value(expr):
    v = pulp.value(expr)
    return 0.0 if v is None else float(v)


def _goal_upper_bound(model, tier):
    tier_weights = model.weights.get(tier, {})
    mag_ub = sum(w for s, w in tier_weights.items() if s in model.n)
    if tier == 4:
        breadth_scale = 1.0 + sum(tier_weights.values())
        breadth_ub = sum(1.0 for s in tier_weights if s in model.present)
        return breadth_scale * breadth_ub + mag_ub
    return mag_ub


def _fold_objective(model, pending):
    """§4.6 — carry every not-yet-locked tier goal, most significant first, with
    dynamic coefficients exceeding the lower tiers' exact combined upper bound."""
    if len(pending) == 1:
        return model.goals[pending[0]]
    terms = []
    ub_lower = 0.0
    for t in reversed(pending):
        coeff = 1.0 if not terms else max(M_FOLD, ub_lower + 1.0)
        terms.append(coeff * model.goals[t])
        ub_lower += coeff * _goal_upper_bound(model, t)
    return pulp.lpSum(terms)


def _tie_penalty(model):
    base = (LAMBDA_ITEM_TIE * model.penalty_item
            + LAMBDA_DUP_TIE * model.penalty_dup
            - model.preference_bonus)
    soft_tie = getattr(model, "soft_penalty_tie", None)
    if soft_tie is not None and len(soft_tie) > 0:
        base = base + soft_tie
    return base


def _stage_budgets(tiers, max_search_time):
    """§4.5 — one total wall-clock budget shared across all stages."""
    total = max_search_time if max_search_time and max_search_time > 0 else DEFAULT_SEARCH_TIME
    total = _clamp(float(total), MIN_TOTAL_BUDGET, MAX_TOTAL_BUDGET)
    cons = _clamp(CONSOLIDATION_SHARE * total, CONSOLIDATION_MIN, CONSOLIDATION_MAX)
    tier_budget = max(0.0, total - cons)

    if not tiers:
        return [], cons, total

    shares = [TIER_SHARES[t - 1] if 1 <= t <= len(TIER_SHARES) else TIER_SHARES[-1] for t in tiers]
    share_sum = sum(shares) or 1.0
    shares = [s / share_sum for s in shares]

    if tier_budget < STAGE_FLOOR_SECONDS * len(tiers):
        # Degenerate low-budget case: even split, no floor.
        budgets = [tier_budget / len(tiers)] * len(tiers)
    else:
        budgets = [max(STAGE_FLOOR_SECONDS, s * tier_budget) for s in shares]

    return budgets, cons, total


def _equipped_count(model):
    return sum(1 for v in model.x.values() if _val(v) > 0.5)


def solve_tiered(model, max_search_time, out_file):
    """Run the tier stages (§4), the consolidation stage (§5) and the
    reconciliation LP (§6). Leaves the final variable values on `model`.

    Returns the tierReport dict described in §9, or
    {"failed": True, "reason": ...} when stage 1 is genuinely infeasible.

    Why emptying a slot can never violate a not-yet-locked tier's eventual lock
    (§14.4) — three points, stated here so this does not resurface as an open
    question:

      1. V_k is MEASURED, not aspirational. It is recorded from the stage's own
         solved variable values, so whatever slots were empty when stage k
         solved are simply part of the solution that produced V_k.
      2. Locks never constrain which items are equipped. Every tier_lock_t is
         `G_t >= V_t - tol_t`, an inequality over n_s (and present_s); slot
         occupancy is unconstrained by any lock, so a later stage is always free
         to re-fill a slot or reach the same G_t via a different item set.
      3. No item is ever dropped before every tier is locked. Consolidation runs
         strictly after the last tier stage, with ALL tier_lock_* constraints
         simultaneously present, so every removal is validated against every
         tier at once.

    Model reuse note: pulp.GLPK_CMD is file-based and writes a fresh LP on every
    solve(), so building the model once saves CONSTRUCTION time only. There is
    no warm start across stages. If solve time comes to dominate, the known next
    lever is PULP_CBC_CMD, which supports warmStart — out of scope here.
    """
    prob = model.prob
    report = {
        "stages": [],
        "consolidation": None,
        "reconciliation": None,
        "totalElapsedSeconds": 0.0,
        "degraded": False,
        "notes": list(model.notes),
    }

    tiers = sorted(model.goals.keys())
    budgets, cons_budget, total_budget = _stage_budgets(tiers, max_search_time)

    if out_file:
        out_file.write(f"Search budget: {total_budget:.1f}s total "
                       f"({len(tiers)} tier stage(s), {cons_budget:.1f}s consolidation reserve)\n")

    run_start = time.time()
    carry = 0.0
    pending = []
    locked = {}
    locked_floors = {}
    snap = None
    abort_stages = False

    # ---- Stage 0: minimize soft floor shortfalls when min_floor is set ----
    if getattr(model, "has_floors", False) and getattr(model, "floor_goal", None) is not None:
        stage0_budget = _clamp(0.15 * total_budget, 2.0, min(15.0, 0.25 * total_budget))
        prob.setObjective(model.floor_goal - _tie_penalty(model))
        t0 = time.time()
        status0 = _solve(prob, stage0_budget)
        elapsed0 = time.time() - t0
        carry += max(0.0, stage0_budget - elapsed0)

        stage0 = {
            "tier": 0,
            "goalValue": None,
            "status": "unknown",
            "proven": False,
            "budgetSeconds": round(stage0_budget, 2),
            "elapsedSeconds": round(elapsed0, 2),
            "folded": [],
        }
        if status0 == pulp.LpStatusInfeasible:
            return {"failed": True,
                    "reason": "Solver could not find a valid combination of gear that "
                              "satisfies all of your constraints. Try clearing some locked "
                              "items or reducing requirements."}
        if _has_incumbent(prob):
            sol_status0 = getattr(prob, "sol_status", pulp.LpSolutionOptimal)
            stage0["proven"] = (status0 == pulp.LpStatusOptimal and sol_status0 == pulp.LpSolutionOptimal)
            stage0["status"] = "optimal" if stage0["proven"] else "time_limited"
            stage0["goalValue"] = round(_goal_value(model.floor_goal), 6)
            for stat, sv in model.floor_slack.items():
                achieved_slack = max(0.0, _val(sv))
                locked_floors[stat] = achieved_slack
                cname = f"stage_lock_floor_{safe_name(stat)}"
                if cname not in prob.constraints:
                    prob += (sv <= achieved_slack + _lock_tolerance(achieved_slack), cname)
            snap = _snapshot(prob)
            report["stages"].append(stage0)
        else:
            stage0["status"] = "no_incumbent"
            report["stages"].append(stage0)
            report["degraded"] = True
            note0 = (f"Floor pre-stage produced no incumbent within its {stage0_budget:.1f}s budget; "
                     f"continuing without hard floor locks.")
            if out_file:
                out_file.write("!! " + note0 + "\n")
            report["notes"].append(note0)

    for k, tier in enumerate(tiers):
        if abort_stages:
            break
        pending.append(tier)
        budget = budgets[k] + carry

        tier_obj = _fold_objective(model, pending) - _tie_penalty(model)
        soft_tier = getattr(model, "soft_penalty_tier", None)
        if soft_tier is not None and len(soft_tier) > 0 and max(pending) >= 2:
            tier_obj = tier_obj - soft_tier
        prob.setObjective(tier_obj)

        t0 = time.time()
        status = _solve(prob, budget)
        elapsed = time.time() - t0
        carry = max(0.0, budget - elapsed)

        stage = {
            "tier": tier,
            "goalValue": None,
            "status": "unknown",
            "proven": False,
            "budgetSeconds": round(budget, 2),
            "elapsedSeconds": round(elapsed, 2),
            "folded": [t for t in pending if t != tier],
        }

        if status == pulp.LpStatusInfeasible:
            if k == 0 and snap is None:
                return {"failed": True,
                        "reason": "Solver could not find a valid combination of gear that "
                                  "satisfies all of your constraints. Try clearing some locked "
                                  "items or reducing requirements."}
            # Should be impossible: the previous solution remains feasible.
            msg = (f"Tier {tier} stage reported INFEASIBLE despite a feasible incumbent from "
                   f"an earlier stage. Restoring the last-good solution and skipping the "
                   f"remaining tier stages.")
            if out_file:
                out_file.write("!! " + msg + "\n")
            report["notes"].append(msg)
            report["degraded"] = True
            stage["status"] = "infeasible"
            report["stages"].append(stage)
            _restore(prob, snap)
            abort_stages = True
            continue

        incumbent = _has_incumbent(prob)
        if not incumbent:
            stage["status"] = "no_incumbent"
            report["stages"].append(stage)
            report["degraded"] = True
            note = (f"Tier {tier} stage produced no incumbent within its {budget:.1f}s budget; "
                    f"its goal was folded into the next stage.")
            if out_file:
                out_file.write("!! " + note + "\n")
            report["notes"].append(note)
            _restore(prob, snap)
            if k == len(tiers) - 1 and snap is None:
                return {"failed": True,
                        "reason": "Solver ran out of time before finding any feasible gearset. "
                                  "Try increasing the search time or relaxing constraints."}
            # `pending` keeps this tier; it gets folded into the next stage.
            continue

        # Guard (§4.6): recompute every previously locked goal and verify it
        # still holds. Firing here means GLPK returned something that misses the
        # lock by more than any numerical explanation allows, so the incumbent is
        # not trustworthy — treat the stage as "no incumbent". The check runs at
        # _lock_check_tolerance(), NOT _lock_tolerance(); see the former's
        # docstring for why using the constraint's own tolerance here made this
        # guard fire on essentially every stage.
        violated = _first_lock_violation(model, locked, locked_floors)
        if violated is not None:
            note = (f"Tier {tier} stage returned a solution violating the tier {violated} lock "
                    f"(unexplained solver deviation); restored the last-good solution.")
            if out_file:
                out_file.write("!! " + note + "\n")
            report["notes"].append(note)
            report["degraded"] = True
            stage["status"] = "lock_violation"
            report["stages"].append(stage)
            _restore(prob, snap)
            continue

        sol_status = getattr(prob, "sol_status", pulp.LpSolutionOptimal)
        stage["proven"] = (status == pulp.LpStatusOptimal and sol_status == pulp.LpSolutionOptimal)
        stage["status"] = "optimal" if stage["proven"] else "time_limited"
        stage["goalValue"] = round(_goal_value(model.goals[tier]), 6)

        # Lock every pending tier at its ACHIEVED value (never a target), on the
        # goal expression rather than the objective (INV-3).
        for t in pending:
            v = _goal_value(model.goals[t])
            locked[t] = v
            name = f"tier_lock_{t}"
            if name not in prob.constraints:
                prob += (model.goals[t] >= v - _lock_tolerance(v), name)
        pending = []
        snap = _snapshot(prob)
        report["stages"].append(stage)

    if snap is None and tiers:
        return {"failed": True,
                "reason": "Solver could not find a valid combination of gear that satisfies "
                          "all of your constraints. Try clearing some locked items or reducing "
                          "requirements."}

    # ---- §5 consolidation stage ------------------------------------------
    if snap is not None:
        pre_cons = snap
        pre_cons_items = _equipped_count(model)
        cons_budget += carry
        if getattr(model, "swap_mode", False):
            cons_obj = (
                -10.0 * pulp.lpSum(model.swap_vars.values())
                - LAMBDA_DUP * model.penalty_dup
                + EPS_FIL * model.filigree_tiebreak
                + model.preference_bonus
            )
        else:
            cons_obj = (
                -(LAMBDA_ITEM * model.penalty_item + LAMBDA_DUP * model.penalty_dup)
                + EPS_FIL * model.filigree_tiebreak
                + model.preference_bonus
            )
        soft_cons = getattr(model, "soft_penalty_cons", None)
        if soft_cons is not None and len(soft_cons) > 0:
            cons_obj = cons_obj - soft_cons
        prob.setObjective(cons_obj)
        t0 = time.time()
        status = _solve(prob, cons_budget)
        elapsed = time.time() - t0

        cons_proven = (
            status == pulp.LpStatusOptimal
            and getattr(prob, "sol_status", pulp.LpSolutionOptimal) == pulp.LpSolutionOptimal
        )
        cons = {"status": "optimal" if cons_proven else "time_limited",
                "elapsedSeconds": round(elapsed, 2),
                "itemsEquipped": 0, "duplicateSources": 0}

        ok = _has_incumbent(prob) and status != pulp.LpStatusInfeasible
        if ok and _first_lock_violation(model, locked, locked_floors) is not None:
            ok = False
        if ok and pre_cons_items > 0 and _equipped_count(model) == 0:
            # EC-27 — structurally unreachable in practice; defensive only.
            report["notes"].append("Consolidation produced an empty gearset; restored the "
                                   "pre-consolidation solution.")
            report["degraded"] = True
            ok = False

        if not ok:
            # Consolidation is a quality improvement, never a correctness
            # requirement (EC-23).
            cons["status"] = "restored"
            _restore(prob, pre_cons)
        else:
            snap = _snapshot(prob)

        cons["itemsEquipped"] = _equipped_count(model)
        cons["duplicateSources"] = int(round(_goal_value(model.penalty_dup)))
        report["consolidation"] = cons

    # NOTE: w_vars are not in the consolidation objective, so GLPK may return
    # them at arbitrary feasible values (including 0). This is deliberately
    # harmless — §6 recomputes them deterministically before anything is
    # displayed. It is not a bug.

    # ---- §6 reconciliation LP --------------------------------------------
    t0 = time.time()
    rec_ok = reconcile_solution(model)
    report["reconciliation"] = {
        "status": "optimal" if rec_ok else "failed",
        "elapsedSeconds": round(time.time() - t0, 2),
    }
    if not rec_ok:
        # EC-24 — should be impossible (a pure LP over a feasible point).
        report["degraded"] = True
        report["notes"].append("Reconciliation LP failed; displayed stats were taken from the "
                               "pre-reconciliation solution.")
        _restore(model.prob, snap)

    report["totalElapsedSeconds"] = round(time.time() - run_start, 2)
    return report


# ---------------------------------------------------------------------------
# §6 — post-solve reconciliation
# ---------------------------------------------------------------------------

def _fix_binary(var):
    if var is None or var.varValue is None:
        return
    value = float(round(var.varValue))
    var.lowBound = value
    var.upBound = value
    var.varValue = value


def reconcile_solution(model, tmlim=RECONCILE_TMLIM):
    """Recompute set tiers, display totals (z/z_nofil), non-stacking selectors,
    attainment (n_s), floor slacks, and Tier-4 presence directly from solved binary choices."""
    active_x = {k for k, v in model.x.items() if _val(v) > 0.5}
    active_fw = {idx for idx, v in model.fw.items() if _val(v) > 0.5}
    active_fm = {idx for idx, v in model.fm.items() if _val(v) > 0.5}
    suppressed_items = set(getattr(model, "locked_sup_items", ()) or ())
    for i, sv in (getattr(model, "sup_vars", None) or {}).items():
        if _val(sv) > 0.5:
            suppressed_items.add(i)

    piece_counts = collections.Counter()
    for i, _s in active_x:
        if i in suppressed_items:
            continue
        for k in model.items[i].get('sets', ()) or ():
            piece_counts[k] += 1
    for (a_idx, ii, _col), y_var in model.y.items():
        if ii >= 0 and _val(y_var) > 0.5:
            for k in model.augments[a_idx].get('sets', ()) or ():
                if k:
                    piece_counts[k] += 1
    for a_idx, qv in (getattr(model, "q_aug", None) or {}).items():
        cnt = int(round(_val(qv)))
        if cnt > 0:
            for k in model.augments[a_idx].get('sets', ()) or ():
                if k:
                    piece_counts[k] += cnt
    for meta in (getattr(model, "inline_choices", None) or {}).values():
        if _val(meta['var']) > 0.5:
            for k in meta['opt'].get('sets', ()) or ():
                if k:
                    piece_counts[k] += 1
    for idx in active_fw:
        f = model.filigrees[idx]
        for k in (f.get('sets') or ([f['set']] if f.get('set') else [])):
            if k:
                piece_counts[k] += 1
    for idx in active_fm:
        f = model.filigrees[idx]
        for k in (f.get('sets') or ([f['set']] if f.get('set') else [])):
            if k:
                piece_counts[k] += 1

    for (k, m), w_var in model.w_vars.items():
        w_var.varValue = 1.0 if piece_counts.get(k, 0) >= m else 0.0

    totals_all = collections.defaultdict(float)
    totals_nofil = collections.defaultdict(float)
    positive_display = collections.Counter()
    baseline_by_stat_bt = getattr(model, "baseline_by_stat_bt", None) or {}
    all_keys = sorted(set(model.sources.keys()) | set(baseline_by_stat_bt.keys()))

    for (stat, b_type) in all_keys:
        srclist = model.sources.get((stat, b_type), ())
        b_val = baseline_by_stat_bt.get((stat, b_type), 0.0)
        if not srclist and b_val <= 0:
            continue
        active_vals = [val for val, var, _sn, _orig in srclist if _val(var) > 0.5]
        if _is_stacking(b_type):
            z_val = b_val + sum(active_vals)
        else:
            candidates = ([b_val] if b_val > 0 else []) + active_vals
            z_val = max(candidates, default=0.0)
            chosen = False
            for d_var, src_vars, val, _is_set in model.d_vars.get((stat, b_type), ()):
                has_active = any(_val(sv) > 0.5 for sv in src_vars) if src_vars else (b_val > 0)
                if not chosen and has_active and abs(val - z_val) < 1e-6:
                    d_var.varValue = 1.0
                    chosen = True
                else:
                    d_var.varValue = 0.0
        model.z[(stat, b_type)].varValue = z_val
        totals_all[stat] += z_val
        if b_val > 0 or any(v > 0 for v in active_vals):
            positive_display[stat] += 1

        zn_var = model.z_nofil.get((stat, b_type))
        if zn_var is not None and zn_var is not model.z[(stat, b_type)]:
            active_nf = [
                val for val, var, _sn, orig in srclist
                if orig != 'filigree' and _val(var) > 0.5
            ]
            if _is_stacking(b_type):
                zn_val = b_val + sum(active_nf)
            else:
                candidates_nf = ([b_val] if b_val > 0 else []) + active_nf
                zn_val = max(candidates_nf, default=0.0)
                chosen_nf = False
                for dn_var, src_vars, val, _is_set in model.dn_vars.get((stat, b_type), ()):
                    has_active = any(_val(sv) > 0.5 for sv in src_vars) if src_vars else (b_val > 0)
                    if not chosen_nf and has_active and abs(val - zn_val) < 1e-6:
                        dn_var.varValue = 1.0
                        chosen_nf = True
                    else:
                        dn_var.varValue = 0.0
            zn_var.varValue = zn_val
            totals_nofil[stat] += zn_val
        else:
            totals_nofil[stat] += z_val

    baseline_totals = getattr(model, "baseline_totals", None) or {}
    headroom_map = getattr(model, "headroom", None) or {}
    for stat, n_var in model.n.items():
        ub = model.upper_bounds.get(stat, UB_FLOOR)
        b_tot = float(baseline_totals.get(stat, 0.0))
        hr = headroom_map.get(stat, max(0.0, ub - b_tot))
        tier = model.tier_of.get(stat)
        tot = totals_all[stat] if tier == 1 else totals_nofil[stat]
        if b_tot <= 0.0:
            n_var.varValue = min(1.0, max(0.0, tot / ub if ub > 0 else 0.0))
        elif hr > 1e-9:
            n_var.varValue = min(1.0, max(0.0, (tot - b_tot) / hr))
        else:
            n_var.varValue = 1.0 if (ub > 0 and b_tot >= ub - 1e-6) else 0.0

    for stat, sv in (getattr(model, "floor_slack", None) or {}).items():
        target = float((getattr(model, "floor_targets", None) or {}).get(stat, 0.0))
        sv.varValue = max(0.0, min(target, target - totals_all[stat]))

    for stat, p_var in model.present.items():
        theta = WEAPON_TIER4_BASELINES.get(stat.lower())
        if theta is not None:
            p_var.varValue = 1.0 if totals_all[stat] >= theta else 0.0
        else:
            p_var.varValue = 1.0 if positive_display[stat] > 0 else 0.0

    return True


# ---------------------------------------------------------------------------
# §7 — alternatives (enumeration, no ILP for item selection)
# ---------------------------------------------------------------------------

def _slot_matches(item, slot):
    wanted = 'Ring' if slot in ('Ring_1', 'Ring_2') else slot
    return wanted in item.get('slots', [])






def _tier_vector(contrib, weights, tier_of, ub_all, ub_nofil):
    """Score a gearset as its tier vector (G1..G5) by pure evaluation — the same
    w_s weights and n_s = min(1, Z_s/UB_s) normalization as the main solve. Tier
    stages are never re-run per candidate."""
    z_all = _resolve_totals(contrib, exclude_filigrees=False)
    z_nofil = _resolve_totals(contrib, exclude_filigrees=True)

    scores = {}
    for tier, tier_weights in weights.items():
        magnitude = 0.0
        breadth = 0.0
        for stat, w in tier_weights.items():
            if tier == 1:
                total = z_all.get(stat, 0.0)
                ub = ub_all.get(stat, UB_FLOOR)
            else:
                total = z_nofil.get(stat, 0.0)
                ub = ub_nofil.get(stat, UB_FLOOR)
            n = min(1.0, total / ub) if ub > 0 else 0.0
            magnitude += w * n
            if tier == 4:
                theta = WEAPON_TIER4_BASELINES.get(stat.lower())
                display_total = z_all.get(stat, 0.0)
                if theta is not None:
                    breadth += 1.0 if display_total >= theta else 0.0
                else:
                    breadth += 1.0 if display_total > 0 else 0.0
        if tier == 4:
            scale = 1.0 + sum(tier_weights.values())
            scores[tier] = scale * breadth + magnitude
        else:
            scores[tier] = magnitude
    return scores, z_all


def _collapsed_score(tier_scores):
    """§7.6 — display collapse. DISPLAY SUGAR ONLY, non-authoritative: it
    preserves the lexicographic ordering only when the higher-tier gap exceeds
    ~0.333. Rank / TierScores are the authoritative outputs."""
    return sum((10.0 ** (5 - t)) * tier_scores.get(t, 0.0) for t in range(1, 6))


def _lex_key(tier_scores, penalty):
    return tuple(tier_scores.get(t, 0.0) for t in range(1, 6)) + (-penalty,)


def _augment_marginal_weights(weights, tier_of, ub_all):
    """Collapsed per-stat coefficient used only for intra-item augment choice.

    Documented approximation (§7.4): with G_t in [0,1] (<= 3 for tier 4) the
    maximum contribution of all tiers below t is <= 0.333 * 10**(5-t), a factor-
    3 margin. It is never used for the authoritative candidate ranking.
    """
    out = {}
    for tier, tier_weights in weights.items():
        scale = 10.0 ** (5 - tier)
        for stat, w in tier_weights.items():
            ub = ub_all.get(stat, UB_FLOOR)
            out[stat] = scale * (w / ub if ub > 0 else 0.0)
    return out


def _assign_augments_greedy(item, augments, used_names, base_contrib, marginal):
    """Phase A (§7.4): iterate the item's color slots in XML order and pick the
    not-yet-used compatible augment with the highest marginal gain. Instant, no
    solver.

    Returns a list ALIGNED to `item['augments']` (the color slots), with None
    where no compatible augment was worth taking, so colors and augments stay
    paired in the output.
    """
    chosen = []
    used = set(used_names)

    # Running credited maxima for non-stacking bonus types, so marginal gain is
    # measured against what the rest of the gearset already provides.
    current_max = {}
    for key, entries in base_contrib.items():
        if not _is_stacking(key[1]) and entries:
            current_max[key] = max(v for v, _o, _n in entries)

    for color in item.get('augments', []) or []:
        best_idx = None
        best_gain = 0.0
        for a_idx, aug in enumerate(augments):
            if aug['name'] in used:
                continue
            if not augment_fits_slot(aug.get('types') or aug['type'], color, aug['name']):
                continue
            gain = 0.0
            for stat, b_type, val in aug['buffs']:
                coeff = marginal.get(stat)
                if not coeff:
                    continue
                if _is_stacking(b_type):
                    gain += coeff * val
                else:
                    gain += coeff * max(0.0, val - current_max.get((stat, b_type), 0.0))
            if gain > best_gain:
                best_gain = gain
                best_idx = a_idx
        if best_idx is None:
            chosen.append(None)
            continue
        aug = augments[best_idx]
        chosen.append(aug)
        used.add(aug['name'])
        for stat, b_type, val in aug['buffs']:
            if not _is_stacking(b_type):
                key = (stat, b_type)
                current_max[key] = max(current_max.get(key, 0.0), val)
    return chosen


def _candidate_penalty(item, aug_list, contrib):
    """§7.5 — P evaluated arithmetically from the candidate's own contribution."""
    aug_list = [a for a in aug_list if a is not None]
    p = LAMBDA_ITEM * (1.0 if item is not None else 0.0)
    dup = 0
    credited = {}
    for key, entries in contrib.items():
        if _is_stacking(key[1]):
            continue
        credited[key] = max((v for v, _o, _n in entries), default=0.0)
    own = list(item['buffs']) if item is not None else []
    for aug in aug_list:
        own.extend(aug['buffs'])
    for stat, b_type, val in own:
        if _is_stacking(b_type):
            continue
        if val < credited.get((stat, b_type), 0.0):
            dup += 1
    return p + LAMBDA_DUP * dup


def find_slot_alternatives(items, sets, augments, filigrees, entries, required_slots,
                           equipped_items, pre_filled_augments, pre_filled_filigrees,
                           target_slot, current_item, count,
                           upper_bounds_all, upper_bounds_nofil, weights):
    """Enumeration-based, target-slot-only alternatives (§7).

    Every OTHER slot is hard-locked to `equipped_items`, so "which item goes in
    this slot" is a single decision requiring no ILP at all. Cold-callable: no
    prior optimization run is required, and `equipped_items` may be a gearset
    the user assembled by hand.
    """
    warnings = []
    count = int(_clamp(int(count or 0), 3, 10))
    tier_of = {e.stat: e.tier for e in entries}

    by_name = {}
    for idx, item in enumerate(items):
        by_name.setdefault(item['name'], idx)

    # Resolve the fixed gearset.
    equipped_items = dict(equipped_items or {})
    name_slots = collections.defaultdict(list)
    for slot, name in equipped_items.items():
        if name:
            name_slots[name].append(slot)

    duplicated_names = set()
    for name, slots in name_slots.items():
        if len(slots) > 1:
            duplicated_names.add(name)
            warnings.append(
                f"Item '{name}' is equipped in more than one slot "
                f"({', '.join(sorted(slots))}); it was excluded from the candidate list.")

    fixed = []           # (slot, item dict)
    excluded_names = set(duplicated_names)
    for slot, name in equipped_items.items():
        if not name:
            continue
        excluded_names.add(name)
        if slot == target_slot:
            continue
        idx = by_name.get(name)
        if idx is None:
            warnings.append(
                f"Equipped item '{name}' for slot '{slot}' was not found in the data files "
                f"and was ignored.")
            continue
        fixed.append((slot, items[idx]))

    if current_item:
        excluded_names.add(current_item)

    # Fixed augments / filigrees for the other slots.
    fixed_augments = []
    used_aug_names = set()
    aug_by_name = {a['name']: a for a in augments}
    for slot, aug_entry in (pre_filled_augments or {}).items():
        if slot == target_slot:
            continue
        names = []
        if isinstance(aug_entry, dict):
            for v in aug_entry.values():
                names.extend(v if isinstance(v, list) else [v])
        elif isinstance(aug_entry, (list, tuple)):
            names.extend(aug_entry)
        for name in names:
            aug = aug_by_name.get(name)
            if aug is not None:
                fixed_augments.append(aug)
                used_aug_names.add(name)

    fil_by_name = {f['name']: f for f in filigrees}
    fil_weapon = [fil_by_name[n] for n in (pre_filled_filigrees or {}).get('weapon', []) or []
                  if n in fil_by_name]
    fil_artifact = [fil_by_name[n] for n in (pre_filled_filigrees or {}).get('artifact', []) or []
                    if n in fil_by_name]

    def evaluate(candidate_item, candidate_augs):
        equipped = list(fixed)
        if candidate_item is not None:
            equipped.append((target_slot, candidate_item))
        chosen = [a for a in (candidate_augs or []) if a is not None]
        contrib = _collect_contributions(
            equipped, fixed_augments + chosen, fil_weapon, fil_artifact, sets)
        scores, z_all = _tier_vector(contrib, weights, tier_of, upper_bounds_all, upper_bounds_nofil)
        return scores, z_all, contrib

    # Baseline = the gearset exactly as passed in (EC-13: the target slot may be
    # empty and current_item may be "").
    baseline_item = items[by_name[current_item]] if current_item and current_item in by_name else None
    baseline_augs = []
    baseline_entry = (pre_filled_augments or {}).get(target_slot)
    if baseline_entry:
        names = []
        if isinstance(baseline_entry, dict):
            for v in baseline_entry.values():
                names.extend(v if isinstance(v, list) else [v])
        else:
            names.extend(baseline_entry)
        baseline_augs = [aug_by_name[n] for n in names if n in aug_by_name]

    baseline_scores, baseline_z, _bc = evaluate(baseline_item, baseline_augs)

    # Candidate pool (§7.3).
    base_contrib = _collect_contributions(fixed, fixed_augments, fil_weapon, fil_artifact, sets)
    marginal = _augment_marginal_weights(weights, tier_of, upper_bounds_all)

    candidates = []
    for idx, item in enumerate(items):
        if not _slot_matches(item, target_slot):
            continue
        if item['name'] in excluded_names:
            continue
        augs = _assign_augments_greedy(item, augments, used_aug_names, base_contrib, marginal)
        scores, z_all, contrib = evaluate(item, augs)
        penalty = _candidate_penalty(item, augs, contrib)
        candidates.append({
            'item': item, 'augs': augs, 'scores': scores,
            'z': z_all, 'penalty': penalty, 'contrib': contrib,
        })

    candidates.sort(key=lambda c: (_lex_key(c['scores'], c['penalty']), _negname(c['item']['name'])),
                    reverse=True)

    # Phase B (§7.4): re-assign augments for the top candidates only.
    #
    # DEVIATION (documented): the spec calls for a 2s per-candidate GLPK ILP
    # here. The collapsed score is not linear in the augment binaries (it mixes
    # max-over-sources with min(1, Z/UB)), so an honest ILP would require a
    # miniature d/n model per candidate, and up to 30 file-based GLPK process
    # spawns per request. A deterministic best-response local search over a
    # pre-filtered augment shortlist reaches the same assignment for the small
    # slot counts involved (<= 5 colors) at a fraction of the cost.
    top_n = max(15, 3 * count)
    for cand in candidates[:top_n]:
        improved = _local_search_augments(
            cand['item'], augments, used_aug_names, cand['augs'], evaluate)
        if improved is not None:
            cand['augs'] = improved
            scores, z_all, contrib = evaluate(cand['item'], improved)
            cand['scores'] = scores
            cand['z'] = z_all
            cand['contrib'] = contrib
            cand['penalty'] = _candidate_penalty(cand['item'], improved, contrib)

    candidates.sort(key=lambda c: (_lex_key(c['scores'], c['penalty']), _negname(c['item']['name'])),
                    reverse=True)

    # Diversity filter (explicit instruction): don't let a single "reskinned"
    # weapon family (same named line, different weapon type — see
    # _weapon_family_key) fill every alternative slot. Walk the score-sorted
    # list once, keeping only the single best-scoring candidate per family
    # key; same-family runners-up are held back as a fallback fill in case
    # the pool doesn't have enough distinct families to reach `count` (a true
    # alternative that scores slightly lower is still preferred over a
    # same-family repeat, but never return fewer alternatives than the pool
    # actually supports).
    diverse = []
    seen_family_keys = set()
    same_family_fallback = []
    for cand in candidates:
        fam = _weapon_family_key(cand['item'])
        if fam is None or fam not in seen_family_keys:
            diverse.append(cand)
            if fam is not None:
                seen_family_keys.add(fam)
        else:
            same_family_fallback.append(cand)
        if len(diverse) >= count:
            break
    if len(diverse) < count:
        diverse.extend(same_family_fallback[:count - len(diverse)])
        diverse.sort(key=lambda c: (_lex_key(c['scores'], c['penalty']), _negname(c['item']['name'])),
                     reverse=True)
    candidates = diverse

    priority_stats = [e.stat for e in entries]
    out = []
    for rank, cand in enumerate(candidates[:count], start=1):
        item = cand['item']
        out.append({
            "rank": rank,
            "itemName": item['name'],
            "slot": target_slot,
            "ml": item.get('ml', 0),
            "isRaid": bool(item.get('is_raid', False)),
            "isMinor": bool(item.get('minor', False)),
            # Not rounded: ObjectiveScore must reproduce the §7.6 collapse of
            # these exact numbers to within 1e-6 (AC-38).
            "tierScores": {str(t): cand['scores'].get(t, 0.0) for t in range(1, 6)
                           if t in weights},
            "objectiveScore": _collapsed_score(cand['scores']),
            "statDeltas": {s: round(cand['z'].get(s, 0.0) - baseline_z.get(s, 0.0), 6)
                           for s in priority_stats},
            "augments": [{"color": c, "name": a['name']}
                         for c, a in zip(item.get('augments', []), cand['augs']) if a is not None],
            "filigrees": {"weapon": [f['name'] for f in fil_weapon],
                          "artifact": [f['name'] for f in fil_artifact]},
        })

    return {
        "success": True,
        "slot": target_slot,
        "baselineTierScores": {str(t): baseline_scores.get(t, 0.0)
                               for t in range(1, 6) if t in weights},
        "alternatives": out,
        "warnings": warnings,
    }


class _negname(str):
    """Sort helper: makes ItemName ascend while everything else descends under a
    single reverse=True sort (§7.5 determinism requirement)."""

    def __lt__(self, other):
        return str.__gt__(self, other)

    def __gt__(self, other):
        return str.__lt__(self, other)

    def __le__(self, other):
        return str.__ge__(self, other)

    def __ge__(self, other):
        return str.__le__(self, other)


def _local_search_augments(item, augments, used_names, initial, evaluate, shortlist=8, passes=2):
    """Best-response local search over one item's augment slots. See the
    DEVIATION note in find_slot_alternatives."""
    colors = list(item.get('augments', []) or [])
    if not colors:
        return None

    compatible = []
    for color in colors:
        pool = [a for a in augments
                if a['name'] not in used_names
                and augment_fits_slot(a.get('types') or a['type'], color, a['name'])]
        # Pre-filter by raw buff magnitude so the search stays cheap.
        pool.sort(key=lambda a: (-sum(abs(v) for _s, _b, v in a['buffs']), a['name']))
        compatible.append(pool[:shortlist])

    current = list(initial) + [None] * (len(colors) - len(initial))
    current = current[:len(colors)]

    def score_of(assign):
        chosen = [a for a in assign if a is not None]
        scores, _z, _c = evaluate(item, chosen)
        return _collapsed_score(scores)

    best_score = score_of(current)
    for _ in range(passes):
        changed = False
        for pos in range(len(colors)):
            taken = {a['name'] for i, a in enumerate(current) if a is not None and i != pos}
            for cand in compatible[pos] + [None]:
                if cand is not None and cand['name'] in taken:
                    continue
                if (cand is None and current[pos] is None) or \
                        (cand is not None and current[pos] is not None and cand['name'] == current[pos]['name']):
                    continue
                trial = list(current)
                trial[pos] = cand
                s = score_of(trial)
                if s > best_score + 1e-12:
                    best_score = s
                    current = trial
                    changed = True
        if not changed:
            break

    return current


# ---------------------------------------------------------------------------
# Output
# ---------------------------------------------------------------------------

def _assign_pooled_augments(equipped_list, equipped_idx, augments, y,
                            q_aug=None, sup_vars=None,
                            prevent_ml_bump=False, granted_by_item=None):
    """Map locked, Raid suppressing set, Class 1 multi-copy set, and pooled augments cleanly."""
    locked_for_item = collections.defaultdict(list)
    pool_aug_indices = []
    for (a, ii, c), y_var in y.items():
        if _val(y_var) <= 0.5:
            continue
        if ii >= 0:
            locked_for_item[ii].append((a, c))
        else:
            # Skip Class 1 buff u-bridge variables represented via q_aug copy counts
            if q_aug and a in q_aug:
                continue
            pool_aug_indices.append(a)

    sup_aug_list = []
    for a_idx, qv in sorted((q_aug or {}).items(), key=lambda t: t[0]):
        cnt = int(round(_val(qv)))
        if cnt <= 0:
            continue
        if augments[a_idx].get('suppress_set_bonus'):
            sup_aug_list.extend([a_idx] * cnt)
        else:
            pool_aug_indices.extend([a_idx] * cnt)

    assigned_by_slot = {slot: [] for slot, _it in equipped_list}
    remaining_by_slot = {}
    sup_slot_list = []
    for slot, item in equipped_list:
        ii = equipped_idx[slot]
        remaining = list(item.get('augments') or ())
        for la, lc in sorted(
            locked_for_item.get(ii, ()),
            key=lambda t: (t[1], augments[t[0]]['name'], t[0]),
        ):
            assigned_by_slot[slot].append((la, lc))
            if lc in remaining:
                remaining.remove(lc)
        if granted_by_item and ii in granted_by_item:
            remaining.extend(granted_by_item[ii])
        remaining_by_slot[slot] = remaining
        if sup_vars and ii in sup_vars and _val(sup_vars[ii]) > 0.5:
            sup_slot_list.append((slot, item))

    # Assign Class 2 Raid Set Augments onto sup_vars items using generic slots
    if sup_aug_list and sup_slot_list:
        sup_adj = {}
        generic_set = set(_GENERIC_AUGMENT_COLORS)
        for s_idx, a_idx in enumerate(sup_aug_list):
            aug = augments[a_idx]
            aug_ml = int(aug.get('ml') or 0)
            atypes = aug.get('types') or aug['type']
            aname = aug['name']
            compat = []
            for j, (slot, item) in enumerate(sup_slot_list):
                item_ml = int(item.get('ml') or 0)
                if prevent_ml_bump and aug_ml > item_ml:
                    continue
                if any(
                    col in generic_set and augment_fits_slot(atypes, col, aname)
                    for col in remaining_by_slot[slot]
                ):
                    compat.append(j)
            compat.sort(key=lambda j: (
                int(sup_slot_list[j][1].get('ml') or 0) if prevent_ml_bump else 0,
                sup_slot_list[j][0],
            ))
            sup_adj[s_idx] = compat

        sup_sorted = sorted(
            range(len(sup_aug_list)),
            key=lambda s_idx: (
                -int(augments[sup_aug_list[s_idx]].get('ml') or 0) if prevent_ml_bump else 0,
                len(sup_adj[s_idx]),
                augments[sup_aug_list[s_idx]]['name'],
                sup_aug_list[s_idx],
            ),
        )
        sup_match = {}

        def _kuhn_sup(s_idx, seen):
            for j in sup_adj[s_idx]:
                if j in seen:
                    continue
                seen.add(j)
                if j not in sup_match or _kuhn_sup(sup_match[j], seen):
                    sup_match[j] = s_idx
                    return True
            return False

        for s_idx in sup_sorted:
            _kuhn_sup(s_idx, set())

        for j, s_idx in sorted(sup_match.items()):
            a_idx = sup_aug_list[s_idx]
            aug = augments[a_idx]
            atypes = aug.get('types') or aug['type']
            aname = aug['name']
            slot, _item = sup_slot_list[j]
            chosen_col = None
            for col in sorted(
                remaining_by_slot[slot],
                key=lambda c: (0 if c == 'Colorless' else 1, c),
            ):
                if col in generic_set and augment_fits_slot(atypes, col, aname):
                    chosen_col = col
                    break
            if chosen_col is not None:
                remaining_by_slot[slot].remove(chosen_col)
                assigned_by_slot[slot].append((a_idx, chosen_col))

    free_slots = []
    for slot, item in equipped_list:
        item_ml = int(item.get('ml') or 0)
        for col in remaining_by_slot[slot]:
            free_slots.append((slot, col, item_ml))

    if pool_aug_indices and free_slots:
        free_compat_count = []
        adj = {}
        for p_idx, a in enumerate(pool_aug_indices):
            aug = augments[a]
            atypes = aug.get('types') or aug['type']
            aname = aug['name']
            aug_ml = int(aug.get('ml') or 0)
            adj[p_idx] = [
                j for j, (_sl, col, item_ml) in enumerate(free_slots)
                if augment_fits_slot(atypes, col, aname)
                and (not prevent_ml_bump or aug_ml <= item_ml)
            ]
        for j in range(len(free_slots)):
            compat = sum(1 for p_idx in range(len(pool_aug_indices)) if j in adj[p_idx])
            free_compat_count.append(compat)

        # Prefer mono-colour / tightly constrained free slots first, deterministically.
        for p_idx in adj:
            adj[p_idx].sort(key=lambda j: (
                free_slots[j][2] if prevent_ml_bump else 0,
                free_compat_count[j],
                free_slots[j][0],
                free_slots[j][1],
                j,
            ))

        pool_sorted = sorted(
            range(len(pool_aug_indices)),
            key=lambda p_idx: (
                -int(augments[pool_aug_indices[p_idx]].get('ml') or 0) if prevent_ml_bump else 0,
                len(adj[p_idx]),
                augments[pool_aug_indices[p_idx]]['name'],
                pool_aug_indices[p_idx],
                p_idx,
            ),
        )
        match_slot = {}

        def _kuhn(p_idx, seen):
            for j in adj[p_idx]:
                if j in seen:
                    continue
                seen.add(j)
                if j not in match_slot or _kuhn(match_slot[j], seen):
                    match_slot[j] = p_idx
                    return True
            return False

        for p_idx in pool_sorted:
            _kuhn(p_idx, set())

        for j in sorted(match_slot.keys()):
            p_idx = match_slot[j]
            a_idx = pool_aug_indices[p_idx]
            slot, col, _ml = free_slots[j]
            assigned_by_slot[slot].append((a_idx, col))

    for slot in assigned_by_slot:
        assigned_by_slot[slot].sort(key=lambda t: (t[1], augments[t[0]]['name'], t[0]))
    return assigned_by_slot


def _reset_model_for_resolve(model, remove_cuts=False):
    """Clear per-solve lock constraints (and optional temporary cuts) + variable values."""
    to_del = [
        cname for cname in list(model.prob.constraints)
        if cname.startswith("tier_lock_")
        or cname.startswith("stage_lock_")
        or cname == "paradigm_excl"
        or (remove_cuts and cname.startswith("topk_div_"))
    ]
    for cname in to_del:
        del model.prob.constraints[cname]
    for v in model.prob.variables():
        v.varValue = None


def _extract_solution_payload(model, items, sets, augments, filigrees, entries,
                              required_slots, tier_report, out_file=None,
                              catalog_conn=None, log_details=True):
    """Extract equipped gear, assign pooled augments cleanly, evaluate display totals."""
    tier_scores = {str(t): round(_goal_value(model.goals[t]), 6) for t in sorted(model.goals)}
    if log_details and out_file:
        out_file.write(f"Status: {pulp.LpStatus[model.prob.status]}\n")

    x, y, fw, fm = model.x, model.y, model.fw, model.fm
    equipped = {}
    equipped_idx = {}
    ring_items = []
    for (i, s), var in x.items():
        if _val(var) > 0.5:
            if s == 'Ring':
                ring_items.append((i, items[i]))
            else:
                equipped[s] = items[i]
                equipped_idx[s] = i

    if ring_items:
        ring_items.sort(key=lambda pair: (pair[1]['name'], pair[0]))
        free_ring_slots = [
            rs for rs in ('Ring_1', 'Ring_2')
            if rs in required_slots and rs not in equipped
        ]
        for rs, (ri, rit) in zip(free_ring_slots, ring_items):
            equipped[rs] = rit
            equipped_idx[rs] = ri

    equipped_list = [(slot, equipped[slot]) for slot in required_slots if slot in equipped]
    slot_for_item_idx = {equipped_idx[slot]: slot for slot, _it in equipped_list}
    inline_by_slot = collections.defaultdict(list)
    granted_by_item = collections.defaultdict(list)
    for (ii, pos, _o_idx), meta in sorted(
        (getattr(model, "inline_choices", None) or {}).items(),
        key=lambda kv: (kv[0][0], kv[0][1], kv[0][2]),
    ):
        if _val(meta['var']) <= 0.5 or ii not in slot_for_item_idx:
            continue
        slot = slot_for_item_idx[ii]
        opt = meta['opt']
        inline_by_slot[slot].append({
            'name': opt['name'],
            'type': meta['slot_type'],
            'types': [meta['slot_type']],
            'buffs': opt.get('buffs') or [],
            'sets': opt.get('sets') or [],
            'grant_augments': opt.get('grant_augments') or [],
            'suppress_set_bonus': False,
            'is_inline': True,
            'ml': opt.get('ml') or 0,
        })
        for g_col in opt.get('grant_augments') or ():
            granted_by_item[ii].append(g_col)

    assigned_augs = _assign_pooled_augments(
        equipped_list, equipped_idx, augments, y,
        q_aug=getattr(model, "q_aug", None),
        sup_vars=getattr(model, "sup_vars", None),
        prevent_ml_bump=getattr(model, "prevent_augment_ml_bump", False),
        granted_by_item=granted_by_item,
    )

    if log_details and out_file:
        out_file.write("\n=== EQUIPPED ITEMS ===\n")
        for slot in required_slots:
            if slot in equipped:
                item = equipped[slot]
                if item['minor']:
                    out_file.write(f"{slot}: {item['name']} (Minor Artifact) (ML: {item['file']})\n")
                else:
                    out_file.write(f"{slot}: {item['name']} (ML: {item['file']})\n")
                for a, c in assigned_augs.get(slot, ()):
                    out_file.write(f"  + Augment [{c}]: {augments[a]['name']}\n")
                for ia in inline_by_slot.get(slot, ()):
                    out_file.write(f"  + Craftable [{ia['type']}]: {ia['name']}\n")

    w_fil, m_fil = [], []
    if filigrees:
        w_fil = [f for idx, f in enumerate(filigrees) if _val(fw[idx]) > 0.5]
        m_fil = [f for idx, f in enumerate(filigrees) if _val(fm[idx]) > 0.5]
        if log_details and out_file:
            if w_fil:
                out_file.write("\n=== WEAPON FILIGREES ===\n")
                for f in w_fil:
                    out_file.write(f"  + {f['name']}\n")
            if m_fil:
                out_file.write("\n=== MINOR ARTIFACT FILIGREES ===\n")
                for f in m_fil:
                    out_file.write(f"  + {f['name']}\n")

    if catalog_conn is not None and equipped_list:
        import catalog_source
        priority_names = [e.stat for e in entries]
        eq_resolved, _missing = catalog_source.resolve_equipped_items(
            catalog_conn, [it['name'] for _s, it in equipped_list], priority_names)
        enriched = []
        for slot, it in equipped_list:
            matched = eq_resolved.get(it['name'])
            if matched and matched.get('buff_raw') and len(matched['buffs']) == len(it['buffs']):
                enriched.append((slot, {**it, 'buff_raw': matched['buff_raw']}))
            else:
                enriched.append((slot, it))
        equipped_list = enriched

    augments_by_slot = {}
    for slot, _item in equipped_list:
        slot_augs = [{**augments[a], 'type': c} for a, c in assigned_augs.get(slot, ())]
        slot_augs.extend(inline_by_slot.get(slot, ()))
        if slot_augs:
            augments_by_slot[slot] = slot_augs

    baseline_bonuses = getattr(model, "baseline_bonuses", None) or None
    eval_result = evaluate_gearset(
        equipped_list, augments_by_slot, w_fil, m_fil, sets, entries,
        baseline_bonuses=baseline_bonuses,
    )

    if log_details and out_file:
        out_file.write("\n=== ACTIVE SET BONUSES ===\n")
        for label in eval_result["activeSets"]:
            out_file.write(f"{label}\n")
            if label.endswith("-piece)") and " (" in label:
                k = label[:label.rfind(" (")]
                try:
                    m = int(label[label.rfind(" (") + 2:label.rfind("-piece)")])
                except ValueError:
                    continue
                for stat, bonus, val in sets.get(k, {}).get(m, ()):
                    out_file.write(f"  + {val} {bonus} bonus to {stat}\n")
        out_file.write("\n=== REALIZED STATS ===\n")
        for p_base, total in eval_result["realizedStats"].items():
            details = eval_result["allEffects"].get(p_base, [])
            out_file.write(f"{p_base}: {total} ({', '.join(details)})\n")

    eval_result["unmetTier4"] = sorted([stat for stat, var in model.present.items() if _val(var) < 0.5])
    if getattr(model, "has_floors", False):
        unmet_floors = []
        seen_floor_stats = set()
        for e in entries:
            if e.min_floor is None or float(e.min_floor) <= 0 or e.stat in seen_floor_stats:
                continue
            seen_floor_stats.add(e.stat)
            target = float(e.min_floor)
            achieved = float(eval_result.get("realizedStats", {}).get(e.stat, 0.0))
            if achieved + 1e-4 < target:
                unmet_floors.append({
                    "stat": e.stat,
                    "tier": e.tier,
                    "floor": target,
                    "achieved": round(achieved, 4),
                    "shortfall": round(target - achieved, 4),
                })
        if unmet_floors:
            eval_result["unmetFloors"] = unmet_floors
            summary_str = ", ".join(f"{u['stat']}: {u['achieved']:g}/{u['floor']:g}" for u in unmet_floors)
            eval_result["warnings"].append(
                f"{len(unmet_floors)} stat floor(s) could not be fully satisfied ({summary_str})."
            )
    eval_result["tierReport"] = tier_report
    eval_result["tierScores"] = tier_scores
    eval_result["unmatchedPriorities"] = list(model.unmatched)

    unlocked_indices = {
        idx for idx in equipped_idx.values()
        if idx not in model.pre_equipped_indices
    }
    slot_names = {slot: item['name'] for slot, item in equipped_list}
    return eval_result, unlocked_indices, slot_names


def _variant_diff_fields(ev, slot_names, rank1_eval, rank1_slots, priority_stats, required_slots):
    stat_deltas = {
        s: round(ev.get("realizedStats", {}).get(s, 0.0) - rank1_eval.get("realizedStats", {}).get(s, 0.0), 6)
        for s in priority_stats
    }
    changed_slots = [
        s for s in required_slots
        if slot_names.get(s) != rank1_slots.get(s)
    ]
    return stat_deltas, changed_slots


def _derive_required_slots(items):
    available_slots = set()
    for item in items:
        for slot in item['slots']:
            if slot == 'Ring':
                available_slots.add('Ring_1')
                available_slots.add('Ring_2')
            else:
                available_slots.add(slot)
    base_required = [
        'Helmet', 'Necklace', 'Trinket', 'Cloak', 'Belt', 'Ring_1', 'Ring_2',
        'Gloves', 'Boots', 'Bracers', 'Armor', 'Goggles', 'Weapon1', 'Weapon2',
    ]
    return [s for s in base_required if s in available_slots]


def _extract_core_set_tiers(active_sets):
    max_tier = {}
    for label in active_sets or ():
        if label.endswith("-piece)") and " (" in label:
            k = label[:label.rfind(" (")]
            try:
                m = int(label[label.rfind(" (") + 2:label.rfind("-piece)")])
            except ValueError:
                continue
            if m > max_tier.get(k, 0):
                max_tier[k] = m
    return sorted(max_tier.items())


def run_optimization(items, sets, augments, filigrees, entries, out_file, cap, art_slots,
                     raid_item_limit=None, pre_equipped=None, pre_filled_augments=None,
                     pre_filled_filigrees=None, mode="optimize", max_search_time=DEFAULT_SEARCH_TIME,
                     weapon1_eligible_types=None, weapon2_eligible_types=None, require_weapon2=False,
                     maximize_colorless_first=False, gear_preference="balanced",
                     catalog_conn=None,
                     top_k=1, diversity_min_diff=TOP_K_DEFAULT_DIFF, compare_paradigms=False,
                     owned_names=None, owned_preference_mode="all",
                     unowned_item_penalty=0.0, raid_item_penalty=0.0,
                     enable_set_augments=False, enable_inline_augments=False,
                     max_asf=None, prevent_augment_ml_bump=False,
                     baseline_bonuses=None,
                     carry_forward_items=None,
                     prefer_carry_forward=False,
                     weapon_slots=None):
    required_slots = _derive_required_slots(items)

    top_k_n = int(_clamp(int(top_k or 1), 1, TOP_K_MAX))
    div_diff = int(_clamp(int(diversity_min_diff or TOP_K_DEFAULT_DIFF), 1, 6))
    do_compare = bool(compare_paradigms)

    model = create_model(items, sets, augments, filigrees, entries, art_slots, required_slots,
                         raid_item_limit, pre_equipped, pre_filled_augments,
                         pre_filled_filigrees,
                         weapon1_eligible_types=weapon1_eligible_types,
                         weapon2_eligible_types=weapon2_eligible_types,
                         require_weapon2=require_weapon2,
                         maximize_colorless_first=maximize_colorless_first,
                         gear_preference=gear_preference,
                         min_keep_k=top_k_n,
                         preserve_paradigms=do_compare,
                         baseline_bonuses=baseline_bonuses,
                         enable_set_augments=enable_set_augments,
                         enable_inline_augments=enable_inline_augments,
                         max_asf=max_asf,
                         prevent_augment_ml_bump=prevent_augment_ml_bump,
                         owned_names=owned_names,
                         owned_preference_mode=owned_preference_mode,
                         unowned_item_penalty=unowned_item_penalty,
                         raid_item_penalty=raid_item_penalty,
                         carry_forward_items=carry_forward_items,
                         prefer_carry_forward=prefer_carry_forward,
                         weapon_slots=weapon_slots)

    out_file.write(f"\n======================================\n")
    out_file.write(f"       RUNNING FOR MAX LEVEL {cap}\n")
    out_file.write(f"======================================\n\n")
    out_file.write(f"Mode: {mode}\n")
    out_file.write(f"Received max_search_time: {max_search_time}\n")
    if model.unmatched:
        out_file.write(f"Unmatched priorities (no source in the data files): "
                       f"{', '.join(model.unmatched)}\n")

    # EC-4 — every priority unmatched is a genuine failure.
    if entries and not model.weights:
        return {"success": False,
                "errorMessage": "None of the listed stat priorities matched any item, augment, "
                                "filigree, or set bonus in the data files."}

    result = solve_tiered(model, max_search_time, out_file)
    if result.get("failed"):
        out_file.write("Status: Infeasible\n")
        out_file.write("Could not find a feasible set of gear for this cap/priorities.\n")
        return {"success": False, "errorMessage": result["reason"]}

    rank1_eval, prev_unlocked, rank1_slots = _extract_solution_payload(
        model, items, sets, augments, filigrees, entries, required_slots,
        result, out_file=out_file, catalog_conn=catalog_conn, log_details=True,
    )
    priority_stats = [e.stat for e in entries]

    # Top-K diverse gearsets reusing the exact same Model.
    if top_k_n > 1:
        alt_gearsets = []
        for r in range(1, top_k_n):
            if not prev_unlocked:
                break
            _reset_model_for_resolve(model, remove_cuts=False)
            d = min(div_diff, len(prev_unlocked))
            cut_name = f"topk_div_{r}"
            expr_er = pulp.lpSum([model.item_equipped_expr[i] for i in sorted(prev_unlocked)])
            model.prob += (expr_er <= len(prev_unlocked) - d), cut_name
            out_file.write(f"\n--- SOLVING DIVERSE VARIANT RANK {r + 1} (min_diff={d}) ---\n")
            var_res = solve_tiered(model, max_search_time, out_file)
            if var_res.get("failed") and d > 1:
                del model.prob.constraints[cut_name]
                _reset_model_for_resolve(model, remove_cuts=False)
                model.prob += (expr_er <= len(prev_unlocked) - 1), cut_name
                var_res = solve_tiered(model, max_search_time, out_file)
            if var_res.get("failed"):
                break
            ev_r, unlocked_r, slots_r = _extract_solution_payload(
                model, items, sets, augments, filigrees, entries, required_slots,
                var_res, out_file=out_file, catalog_conn=catalog_conn, log_details=False,
            )
            stat_deltas, changed_slots = _variant_diff_fields(
                ev_r, slots_r, rank1_eval, rank1_slots, priority_stats, required_slots
            )
            alt_gearsets.append({
                "rank": r + 1,
                **ev_r,
                "statDeltas": stat_deltas,
                "changedSlots": changed_slots,
            })
            prev_unlocked = unlocked_r
        if alt_gearsets:
            rank1_eval["alternativeGearsets"] = alt_gearsets

    # Paradigm Comparison: Balanced vs Set Bonuses (no unlocked Sun/Moon) vs Sun/Moon (no unlocked item sets).
    if do_compare:
        _reset_model_for_resolve(model, remove_cuts=True)
        orig_pref_bonus = model.preference_bonus
        paradigms = {}

        if gear_preference == "balanced":
            bal_deltas, bal_changed = _variant_diff_fields(
                rank1_eval, rank1_slots, rank1_eval, rank1_slots, priority_stats, required_slots
            )
            paradigms["balanced"] = {
                "feasible": True,
                "label": "Balanced",
                **rank1_eval,
                "statDeltas": bal_deltas,
                "changedSlots": bal_changed,
            }
        else:
            model.preference_bonus = _compute_preference_bonus(
                items, model.item_equipped_expr, model.w_vars, "balanced"
            )
            bal_res = solve_tiered(model, max_search_time, out_file)
            if bal_res.get("failed"):
                paradigms["balanced"] = {
                    "feasible": False,
                    "label": "Balanced",
                    "reason": bal_res.get("reason", "Infeasible"),
                }
            else:
                ev_b, _u_b, slots_b = _extract_solution_payload(
                    model, items, sets, augments, filigrees, entries, required_slots,
                    bal_res, out_file=out_file, catalog_conn=catalog_conn, log_details=False,
                )
                sd_b, cs_b = _variant_diff_fields(
                    ev_b, slots_b, rank1_eval, rank1_slots, priority_stats, required_slots
                )
                paradigms["balanced"] = {
                    "feasible": True,
                    "label": "Balanced",
                    **ev_b,
                    "statDeltas": sd_b,
                    "changedSlots": cs_b,
                }
            _reset_model_for_resolve(model, remove_cuts=True)

        # Set Bonuses paradigm: exclude unlocked items with Sun or Moon augment slots.
        model.preference_bonus = _compute_preference_bonus(
            items, model.item_equipped_expr, model.w_vars, "set_bonuses"
        )
        sm_unlocked_vars = [
            v
            for i, eq_expr in model.item_equipped_expr.items()
            if i not in model.pre_equipped_indices
            and any(c in ('Sun', 'Moon') for c in (items[i].get('augments') or ()))
            for v in eq_expr.keys()
        ]
        if sm_unlocked_vars:
            model.prob += (pulp.LpAffineExpression([(v, 1) for v in sm_unlocked_vars]) == 0), "paradigm_excl"
        out_file.write("\n--- COMPARING PARADIGM: SET BONUSES (no Sun/Moon items) ---\n")
        sb_res = solve_tiered(model, max_search_time, out_file)
        if sb_res.get("failed"):
            paradigms["set_bonuses"] = {
                "feasible": False,
                "label": "Set Bonuses",
                "reason": sb_res.get("reason", "Infeasible"),
            }
        else:
            ev_sb, _u_sb, slots_sb = _extract_solution_payload(
                model, items, sets, augments, filigrees, entries, required_slots,
                sb_res, out_file=out_file, catalog_conn=catalog_conn, log_details=False,
            )
            sd_sb, cs_sb = _variant_diff_fields(
                ev_sb, slots_sb, rank1_eval, rank1_slots, priority_stats, required_slots
            )
            paradigms["set_bonuses"] = {
                "feasible": True,
                "label": "Set Bonuses",
                **ev_sb,
                "statDeltas": sd_sb,
                "changedSlots": cs_sb,
            }
        _reset_model_for_resolve(model, remove_cuts=True)

        # Sun/Moon Slots paradigm: exclude unlocked items carrying item set memberships (filigrees preserved).
        model.preference_bonus = _compute_preference_bonus(
            items, model.item_equipped_expr, model.w_vars, "sun_moon_slots"
        )
        set_item_unlocked_vars = [
            v
            for i, eq_expr in model.item_equipped_expr.items()
            if i not in model.pre_equipped_indices
            and bool(items[i].get('sets'))
            for v in eq_expr.keys()
        ]
        if set_item_unlocked_vars:
            model.prob += (pulp.LpAffineExpression([(v, 1) for v in set_item_unlocked_vars]) == 0), "paradigm_excl"
        out_file.write("\n--- COMPARING PARADIGM: SUN/MOON SLOTS (no item sets) ---\n")
        sm_res = solve_tiered(model, max_search_time, out_file)
        if sm_res.get("failed"):
            paradigms["sun_moon_slots"] = {
                "feasible": False,
                "label": "Sun/Moon Slots",
                "reason": sm_res.get("reason", "Infeasible"),
            }
        else:
            ev_sm, _u_sm, slots_sm = _extract_solution_payload(
                model, items, sets, augments, filigrees, entries, required_slots,
                sm_res, out_file=out_file, catalog_conn=catalog_conn, log_details=False,
            )
            sd_sm, cs_sm = _variant_diff_fields(
                ev_sm, slots_sm, rank1_eval, rank1_slots, priority_stats, required_slots
            )
            paradigms["sun_moon_slots"] = {
                "feasible": True,
                "label": "Sun/Moon Slots",
                **ev_sm,
                "statDeltas": sd_sm,
                "changedSlots": cs_sm,
            }
        _reset_model_for_resolve(model, remove_cuts=True)
        model.preference_bonus = orig_pref_bonus

        rank1_eval["paradigmComparison"] = paradigms

    return rank1_eval


def run_swap_set(items, sets, augments, filigrees, entries, out_file, cap, art_slots,
                 base_equipped, pre_filled_augments=None, pre_filled_filigrees=None,
                 swap_slots=None, max_swapped_slots=2, preserve_core_sets=True,
                 raid_item_limit=None, max_search_time=DEFAULT_SEARCH_TIME,
                 weapon1_eligible_types=None, weapon2_eligible_types=None,
                 require_weapon2=False, maximize_colorless_first=False,
                 gear_preference="balanced", catalog_conn=None,
                 owned_names=None, owned_preference_mode="all",
                 unowned_item_penalty=0.0, raid_item_penalty=0.0,
                 enable_set_augments=False, enable_inline_augments=False,
                 max_asf=None, prevent_augment_ml_bump=False,
                 baseline_bonuses=None,
                 weapon_slots=None):
    """Optimize at most `max_swapped_slots` slots starting from `base_equipped`."""
    required_slots = _derive_required_slots(items)
    base_eq = {
        s: n for s, n in (base_equipped or {}).items()
        if s in required_slots and (n or '').strip()
    }
    item_by_name = {it['name']: it for it in items}
    aug_by_name = {a['name']: a for a in augments}
    fil_by_name = {f['name']: f for f in filigrees}

    base_equipped_list = [
        (s, item_by_name[n]) for s, n in base_eq.items() if n in item_by_name
    ]
    base_augs_by_slot = {}
    for slot, it in base_equipped_list:
        aug_entry = (pre_filled_augments or {}).get(slot)
        if not aug_entry:
            continue
        pairs = []
        if isinstance(aug_entry, dict):
            for k, v in aug_entry.items():
                if isinstance(v, list):
                    pairs.extend((k, name) for name in v)
                else:
                    pairs.append((k, v))
        elif isinstance(aug_entry, list):
            pairs = [(None, name) for name in aug_entry]
        chosen = []
        for col, aname in pairs:
            if not (aname or '').strip():
                continue
            matched = aug_by_name.get(aname)
            if matched is not None:
                chosen.append({**matched, 'type': col or matched.get('type', '')})
                continue
            if enable_inline_augments and it.get('inline_slots'):
                an_l = aname.strip().lower()
                for sl in it['inline_slots']:
                    opt = next((o for o in sl.get('options') or () if o['name'].strip().lower() == an_l), None)
                    if opt is not None:
                        chosen.append({
                            'name': opt['name'],
                            'type': col or sl['type'],
                            'types': [col or sl['type']],
                            'buffs': opt.get('buffs') or [],
                            'sets': opt.get('sets') or [],
                            'suppress_set_bonus': False,
                            'is_inline': True,
                            'ml': opt.get('ml') or 0,
                        })
                        break
        if chosen:
            base_augs_by_slot[slot] = chosen

    base_w_fil = [
        fil_by_name[fn] for fn in (pre_filled_filigrees or {}).get('weapon', ())
        if fn and fn in fil_by_name
    ]
    base_m_fil = [
        fil_by_name[fn] for fn in (pre_filled_filigrees or {}).get('artifact', ())
        if fn and fn in fil_by_name
    ]
    base_eval = evaluate_gearset(
        base_equipped_list, base_augs_by_slot, base_w_fil, base_m_fil,
        sets, entries, baseline_bonuses=baseline_bonuses or None,
    )
    core_set_tiers = _extract_core_set_tiers(base_eval.get("activeSets")) if preserve_core_sets else []

    swap_config = {
        "base_equipped": base_eq,
        "allowed_swap_slots": list(swap_slots) if swap_slots else list(required_slots),
        "max_swapped_slots": int(max_swapped_slots or 2),
        "preserve_core_sets": bool(preserve_core_sets),
        "core_set_tiers": core_set_tiers,
        "base_filigrees": pre_filled_filigrees or {},
    }

    model = create_model(
        items, sets, augments, filigrees, entries, art_slots, required_slots,
        raid_item_limit, base_eq, pre_filled_augments, pre_filled_filigrees,
        weapon1_eligible_types=weapon1_eligible_types,
        weapon2_eligible_types=weapon2_eligible_types,
        require_weapon2=require_weapon2,
        maximize_colorless_first=maximize_colorless_first,
        gear_preference=gear_preference,
        baseline_bonuses=baseline_bonuses,
        enable_set_augments=enable_set_augments,
        enable_inline_augments=enable_inline_augments,
        max_asf=max_asf,
        prevent_augment_ml_bump=prevent_augment_ml_bump,
        owned_names=owned_names,
        owned_preference_mode=owned_preference_mode,
        unowned_item_penalty=unowned_item_penalty,
        raid_item_penalty=raid_item_penalty,
        swap_config=swap_config,
        weapon_slots=weapon_slots,
    )

    out_file.write(f"\n======================================\n")
    out_file.write(f"       RUNNING SWAP-SET OPTIMIZATION\n")
    out_file.write(f"======================================\n\n")
    if entries and not model.weights:
        return {
            "success": False,
            "errorMessage": "None of the listed stat priorities matched any item, augment, "
                            "filigree, or set bonus in the data files.",
        }

    result = solve_tiered(model, max_search_time, out_file)
    if result.get("failed"):
        return {"success": False, "errorMessage": result["reason"]}

    rank1_eval, _unlocked, sol_slots = _extract_solution_payload(
        model, items, sets, augments, filigrees, entries, required_slots,
        result, out_file=out_file, catalog_conn=catalog_conn, log_details=True,
    )
    changed_slots = [
        s for s in required_slots
        if (base_eq.get(s) or "") != (sol_slots.get(s) or "")
    ]
    rank1_eval["swapSummary"] = {
        "changedSlots": changed_slots,
        "swappedCount": len(changed_slots),
        "statDeltas": {
            e.stat: round(
                float(rank1_eval.get("realizedStats", {}).get(e.stat, 0.0))
                - float(base_eval.get("realizedStats", {}).get(e.stat, 0.0)),
                4,
            )
            for e in entries
        },
        "preservedSets": [f"{k} ({m}-piece)" for k, m in core_set_tiers],
        "keptBaseSlots": [
            s for s in required_slots
            if base_eq.get(s) and sol_slots.get(s) == base_eq.get(s)
        ],
    }
    return rank1_eval


DEFAULT_LADDER_BREAKPOINTS = (5, 10, 15, 20, 29, 36)


def _normalize_ladder_breakpoints(raw_breakpoints):
    cleaned = []
    seen = set()
    for val in raw_breakpoints or ():
        if isinstance(val, bool):
            continue
        try:
            lvl = int(val)
        except (TypeError, ValueError):
            continue
        lvl = max(1, min(36, lvl))
        if lvl not in seen:
            seen.add(lvl)
            cleaned.append(lvl)
    if not cleaned:
        return list(DEFAULT_LADDER_BREAKPOINTS)
    cleaned.sort()
    return cleaned[:6]


def run_leveling_ladder(
    catalog_conn, entries, priority_names, base_sets, breakpoints, out_file,
    *,
    armor_input='', armor_restrictions=None, max_asf=None, min_max_dex=None,
    require_centered=False, w1_list=None, w2_list=None, require_weapon2=False,
    weapon1_eligible_types=None, weapon2_eligible_types=None,
    allow_gomf=True, art_slot_input='', art_slots=4, weapon_slots=None,
    excluded_packs=None, excluded_items=None,
    owned_item_names=None, owned_preference_mode='all',
    unowned_item_penalty=0.0, raid_item_penalty=0.0, raid_item_limit=None,
    pre_equipped=None, pre_filled_augments=None, pre_filled_filigrees=None,
    max_search_time=DEFAULT_SEARCH_TIME, maximize_colorless_first=False,
    gear_preference='balanced', enable_set_augments=False,
    enable_inline_augments=False, prevent_augment_ml_bump=False,
    baseline_bonuses=None, prefer_carry_forward=True,
):
    """Solve a sequence of ascending ML breakpoints with optional carry-forward synergy."""
    import catalog_source

    bps = _normalize_ladder_breakpoints(breakpoints)
    pool_owned_names = owned_item_names if owned_preference_mode == 'only' else None

    total_budget = float(max_search_time or DEFAULT_SEARCH_TIME)
    total_budget = _clamp(total_budget, MIN_TOTAL_BUDGET, MAX_TOTAL_BUDGET)
    per_bp_budget = _clamp(total_budget / max(1, len(bps)), MIN_TOTAL_BUDGET, 180.0)

    # Resolve catalog MLs of pre-equipped items once so endgame locks are not
    # forced onto low-level breakpoints where they cannot legally be equipped.
    pre_eq_mls = {}
    pre_eq_raw = {s: n for s, n in (pre_equipped or {}).items() if s and (n or '').strip()}
    if pre_eq_raw:
        lower_names = sorted({n.strip().lower() for n in pre_eq_raw.values()})
        for i in range(0, len(lower_names), 400):
            chunk = lower_names[i:i + 400]
            ph = ",".join("?" * len(chunk))
            for nm_l, ml in catalog_conn.execute(
                f"SELECT lower(name), min_level FROM item WHERE lower(name) IN ({ph})",
                chunk,
            ):
                pre_eq_mls[nm_l] = int(ml or 0)

    pre_filled_augs_raw = pre_filled_augments or {}
    pre_filled_fils_raw = pre_filled_filigrees or {}

    prev_slot_items = {}
    milestones = []
    seen_farming = {}
    total_carried_transitions = 0

    for idx, bp in enumerate(bps):
        print(f"\n--- Leveling Ladder: Solving ML {bp} ({idx + 1}/{len(bps)}) ---")
        if out_file:
            out_file.write(f"\n=== LEVELING LADDER MILESTONE: ML {bp} ===\n")

        min_ml = max(0, bp - 10)
        bp_pre_eq = {
            s: n for s, n in pre_eq_raw.items()
            if pre_eq_mls.get(n.strip().lower(), 0) <= bp
        }
        bp_pre_augs = {s: v for s, v in pre_filled_augs_raw.items() if s in bp_pre_eq}
        bp_pre_fils = pre_filled_fils_raw if bp >= 20 else {}
        bp_pre_names = list(bp_pre_eq.values())
        bp_art_slot = art_slot_input.replace('(dino)', '').strip() if bp < 31 else art_slot_input
        cf_names = set(prev_slot_items.values()) if (prefer_carry_forward and prev_slot_items) else None

        items = catalog_source.parse_items(
            catalog_conn, bp, priority_names, armor_input, w1_list, w2_list,
            allow_gomf, bp_art_slot, excluded_packs, bp_pre_names,
            min_ml=min_ml, owned_names=pool_owned_names,
            excluded_items=excluded_items,
            allowed_armor_types=armor_restrictions,
            max_asf=max_asf,
            min_max_dex=min_max_dex,
            require_centered=require_centered,
            include_inline_augments=enable_inline_augments,
            extra_min_ml_exempt_names=cf_names,
        )
        if bp_pre_eq:
            for pe_slot, pe_name in bp_pre_eq.items():
                if pe_slot in ('Weapon1', 'Weapon2') and pe_name:
                    for it in items:
                        if it['name'] == pe_name and pe_slot not in it['slots']:
                            it['slots'].append(pe_slot)

        pf_aug_names = flatten_pre_filled_augment_names(bp_pre_augs)
        augments = catalog_source.parse_augments(
            catalog_conn, bp, priority_names, pf_aug_names,
            min_ml=min_ml, owned_names=pool_owned_names, max_level=bp,
            include_set_augments=enable_set_augments,
            include_ml=(enable_set_augments or prevent_augment_ml_bump),
        )

        sets_bp = {k: dict(v) for k, v in base_sets.items()}
        filigrees = []
        if bp >= 20:
            filigrees, fil_sets = catalog_source.parse_filigrees(catalog_conn, priority_names)
            for k, v in fil_sets.items():
                if k not in sets_bp:
                    sets_bp[k] = dict(v)
                else:
                    sets_bp[k].update(v)

        if bp < 20:
            bp_art_slots = 0
        elif bp < 29:
            bp_art_slots = min(int(art_slots), 1) if art_slots is not None else 1
        elif bp < 33:
            bp_art_slots = min(int(art_slots), 3) if art_slots is not None else 3
        else:
            bp_art_slots = art_slots

        res = run_optimization(
            items, sets_bp, augments, filigrees, entries, out_file, bp, bp_art_slots,
            raid_item_limit, bp_pre_eq, bp_pre_augs, bp_pre_fils,
            "optimize", per_bp_budget,
            weapon1_eligible_types=weapon1_eligible_types,
            weapon2_eligible_types=weapon2_eligible_types,
            require_weapon2=require_weapon2,
            maximize_colorless_first=maximize_colorless_first,
            gear_preference=gear_preference,
            catalog_conn=catalog_conn,
            top_k=1, diversity_min_diff=TOP_K_DEFAULT_DIFF, compare_paradigms=False,
            owned_names=owned_item_names,
            owned_preference_mode=owned_preference_mode,
            unowned_item_penalty=unowned_item_penalty,
            raid_item_penalty=raid_item_penalty,
            enable_set_augments=enable_set_augments,
            enable_inline_augments=enable_inline_augments,
            max_asf=max_asf,
            prevent_augment_ml_bump=prevent_augment_ml_bump,
            baseline_bonuses=baseline_bonuses,
            carry_forward_items=cf_names,
            prefer_carry_forward=prefer_carry_forward,
            weapon_slots=weapon_slots,
        )

        if not res or res.get('success') is False:
            milestones.append({
                "level": bp,
                "success": False,
                "errorMessage": (res or {}).get('errorMessage') or f"No feasible gearset found at ML {bp}.",
                "carryForwardSlots": [],
                "newSlots": [],
                "carriedCount": 0,
                "totalSlots": 0,
            })
            continue

        cur_slot_items = {}
        slots_detail = res.get("slots") or {}
        for slot, detail in slots_detail.items():
            item_info = (detail or {}).get("item") or {}
            nm = item_info.get("name")
            if nm:
                cur_slot_items[slot] = nm
        if not cur_slot_items:
            for slot, nm in (res.get("gearSet") or {}).items():
                if nm:
                    cur_slot_items[slot] = nm

        carry_forward_slots = sorted(
            s for s, nm in cur_slot_items.items()
            if prev_slot_items.get(s) == nm
        )
        new_slots = sorted(
            s for s, nm in cur_slot_items.items()
            if prev_slot_items.get(s) != nm
        )
        if idx > 0:
            total_carried_transitions += len(carry_forward_slots)

        for slot, nm in cur_slot_items.items():
            detail = slots_detail.get(slot) or {}
            item_info = detail.get("item") or {}
            ml = int(item_info.get("ml") or 0)
            pack = item_info.get("pack")
            is_raid = bool(item_info.get("is_raid"))
            existing = seen_farming.get(nm)
            if existing is None:
                seen_farming[nm] = {
                    "name": nm,
                    "slot": slot,
                    "ml": ml,
                    "pack": pack,
                    "isRaid": is_raid,
                    "firstLevel": bp,
                    "lastLevel": bp,
                    "levels": [bp],
                }
            else:
                existing["firstLevel"] = min(existing["firstLevel"], bp)
                existing["lastLevel"] = max(existing["lastLevel"], bp)
                if bp not in existing["levels"]:
                    existing["levels"].append(bp)

        milestones.append({
            "level": bp,
            "success": True,
            "result": res,
            "carryForwardSlots": carry_forward_slots,
            "newSlots": new_slots,
            "carriedCount": len(carry_forward_slots),
            "totalSlots": len(cur_slot_items),
        })
        prev_slot_items = cur_slot_items

    stat_progression = []
    for e in entries:
        vals = {}
        for m in milestones:
            if m.get("success") and m.get("result"):
                vals[str(m["level"])] = float(
                    (m["result"].get("realizedStats") or {}).get(e.stat, 0.0) or 0.0
                )
        stat_progression.append({
            "stat": e.stat,
            "tier": int(e.tier),
            "values": vals,
        })

    farming_items = sorted(
        seen_farming.values(),
        key=lambda it: (it["firstLevel"], it["ml"], it["name"]),
    )
    pack_buckets = {}
    for fi in farming_items:
        pk = fi.get("pack") or "Unattributed / Base Game"
        entry_pk = pack_buckets.setdefault(pk, {"pack": pk, "itemCount": 0, "raidCount": 0})
        entry_pk["itemCount"] += 1
        if fi.get("isRaid"):
            entry_pk["raidCount"] += 1
    farming_packs = sorted(
        pack_buckets.values(),
        key=lambda p: (-p["itemCount"], p["pack"]),
    )

    any_ok = any(m.get("success") for m in milestones)
    return {
        "success": any_ok,
        "errorMessage": "" if any_ok else "Solver could not find a feasible gearset at any requested level breakpoint.",
        "breakpoints": bps,
        "preferCarryForward": bool(prefer_carry_forward),
        "milestones": milestones,
        "statProgression": stat_progression,
        "farmingSummary": {
            "items": farming_items,
            "packs": farming_packs,
            "totalUniqueItems": len(farming_items),
            "totalRaidItems": sum(1 for fi in farming_items if fi.get("isRaid")),
            "totalCarriedTransitions": total_carried_transitions,
        },
    }
