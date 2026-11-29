"""Evaluate a fixed gearset — recalculation, with no solver anywhere in it.

0.5.1 Phase 4 (docs/0.5.1/00_APP_DB_START_HERE.md). This is the module the whole
ETL direction existed to reach: `_collect_contributions` + `_resolve_totals`
already evaluated a fixed gearset by direct arithmetic and always did, so
answering *"what does the gear I have equipped total to"* never needed an ILP.
Until now it borrowed one anyway — `mode: "calculate"` built the full candidate
pool, declared every piece pinned, and solved a model whose answer was already
determined.

What that cost was not only time. A search heuristic reaching into an
evaluation could REFUSE to answer: `optimizer.py:1817` limits one filigree per
base name per bucket, which is a statement about what the solver may PROPOSE,
and it made a gearset a real user actually has unevaluatable
(python/tests/fixtures/known_deltas.yaml, `unevaluatable_today`). Nothing here
can do that. There is no candidate pool to restrict, no constraint to violate,
and no way to express a restriction — see `solver.py`'s recalculate branch,
which rejects a payload that carries one.

Part of `python/rules/`: no `pulp`, no search restrictions, no knowledge of how
the gear was chosen.
"""

import collections

from .constants import WEAPON_BASE_BONUS_TYPE, WEAPON_BASE_SLOT
from .naming import normalize_stat_key
from .stacking import _collect_contributions, _is_stacking, _norm_bonus, _resolve_totals

# Reported when a gearset is self-inconsistent in a way that is worth telling
# the user about but must never stop the numbers coming back. See
# validate_physical_rules.
WARN_DUPLICATE_FILIGREE = "duplicate-filigree"
WARN_EMPTY_FILIGREE = "empty-filigree-entry"
WARN_UNKNOWN_NAME = "unknown-name"
WARN_UNMET_FLOOR = "unmet-floor"


def validate_physical_rules(equipped, fil_weapon, fil_artifact, unresolved=None):
    """Report what is odd about a gearset. **Warns, never refuses.**

    That policy is the point, carried from the deprecated recalculation spec.
    Every rule here describes something the game itself would not allow or that
    indicates corrupted saved data — but a user looking at their own gearset is
    owed the numbers plus a note, not a refusal. The one rule deliberately NOT
    checked is `<= 1 filigree per base name per bucket`: two filigrees sharing a
    base name are two pieces of the same named set, which set bonuses need, and
    treating it as an error is what made a real gearset unevaluatable.
    """
    warnings = []

    for bucket, entries in (("weapon", fil_weapon), ("artifact", fil_artifact)):
        names = [f.get('name') for f in entries]
        blanks = sum(1 for n in names if not (n or '').strip())
        if blanks:
            warnings.append({
                "kind": WARN_EMPTY_FILIGREE, "slot": bucket,
                "message": f"{blanks} empty filigree slot(s) in the {bucket} bucket.",
            })
        seen = collections.Counter(n for n in names if (n or '').strip())
        for name, times in sorted(seen.items()):
            if times > 1:
                warnings.append({
                    "kind": WARN_DUPLICATE_FILIGREE, "slot": bucket,
                    "message": f"'{name}' is slotted {times} times in the {bucket} "
                               "bucket; the game allows each filigree once.",
                })

    for entry in unresolved or []:
        warnings.append({
            "kind": WARN_UNKNOWN_NAME, "slot": entry.get("slot"),
            "message": f"'{entry.get('name')}' is not in the catalog and "
                       "contributed nothing.",
        })

    return warnings


def _buff_dicts(buffs):
    return [{"stat": st, "bonus": bt, "value": v} for st, bt, v in buffs]


def _active_set_tiers(equipped, fil_weapon, fil_artifact, sets, augments_by_slot=None):
    """(set_name, piece_count) pairs the gearset actually activates.

    Deduplicated by construction: a set with three separate 2-piece rows in the
    data is ONE active tier, and reporting it three times is the defect
    `run_active_set`'s primary key exists to prevent (schema §5.4).
    """
    suppressed_slots = set()
    aug_list = []
    if augments_by_slot:
        for slot, slot_augs in augments_by_slot.items():
            for a in (slot_augs or []):
                aug_list.append(a)
                if a.get('suppress_set_bonus'):
                    suppressed_slots.add(slot)

    piece_counts = collections.Counter()
    for slot, item in equipped:
        if slot in suppressed_slots:
            continue
        for k in item.get('sets', []) or []:
            piece_counts[k] += 1
    for aug in aug_list:
        for s in aug.get('sets', []) or []:
            piece_counts[s] += 1
    for f in list(fil_weapon) + list(fil_artifact):
        sets_list = f.get('sets') or ([f['set']] if f.get('set') else [])
        for s in sets_list:
            piece_counts[s] += 1

    active = []
    for name, tiers in sets.items():
        pieces = piece_counts.get(name, 0)
        for count in sorted(tiers):
            if pieces >= count:
                active.append((name, count))
    return active


def evaluate_gearset(equipped, augments_by_slot, fil_weapon, fil_artifact, sets,
                     entries, unresolved=None, baseline_bonuses=None):
    """Total up a gearset and describe where every number came from.

    Arguments mirror what the gearset IS, not how it was found:
      equipped          [(slot, item)] — the items, in slot order
      augments_by_slot  {slot: [augment]}
      fil_weapon        [filigree] in the weapon bucket
      fil_artifact      [filigree] in the minor-artifact bucket
      sets              {set_name: {piece_count: [(stat, bonus, value)]}}
      entries           the user's parsed priorities (for realizedStats/tiers)
      unresolved        names that matched nothing, reported as warnings
      baseline_bonuses  optional character-level non-gear bonuses
    """
    aug_list = [a for slot_augs in augments_by_slot.values() for a in slot_augs]
    contrib = _collect_contributions(
        equipped, aug_list, fil_weapon, fil_artifact, sets,
        baseline_bonuses=baseline_bonuses,
        augments_by_slot=augments_by_slot,
    )
    totals = _resolve_totals(contrib)

    # --- realizedStats / otherStats -------------------------------------
    #
    # Split per the deprecated spec's decision 2, carried into 0.5.1:
    # realizedStats holds the stats the user ASKED for, spelled the way they
    # spelled them; otherStats holds everything else the gear happens to grant.
    # One dictionary conflating the two is why a priority that matched nothing
    # used to be indistinguishable from one the gear simply did not provide.
    realized = {}
    claimed_keys = set()
    for entry in entries:
        base = entry.stat
        if base in realized:
            continue
        total = 0.0
        for stat, value in totals.items():
            if stat.lower() == base.lower():
                total += value
                claimed_keys.add(stat)
        if total > 0:
            realized[base] = total

    other = {stat: value for stat, value in totals.items()
             if stat not in claimed_keys and value}

    # --- allEffects: the contributions that actually reach the total ------
    #
    # Filtered the same way `_resolve_totals` aggregates: stacking bonus types
    # add, so every source of one counts; every other type takes the MAX, so a
    # smaller source of that type contributes exactly nothing.
    #
    # Listing the losers would read as additive and inflate what the user
    # believes their gear is doing — "Legendary Inevitable Balance (2 Piece)"
    # grants both a Stacking and an Artifact bonus to Doublestrike, and the
    # Artifact one is entirely overridden by a larger Artifact source. The solve
    # path reported it this way too (its `sources_tracking` only surfaced the
    # source whose variable won), so this is the established meaning of the
    # field, not a new one.
    all_effects = {}
    # A FLAT list carrying its own stat, not a map of lists. Wails' binding
    # generator emits invalid TypeScript for map[string][]Struct — it writes
    # the type where a value belongs — and a shape the frontend cannot
    # compile is not a shape worth having. Grouped emission order is
    # preserved, so filtering by stat gives the same order as
    # allEffects[stat].
    all_effects_detail = []
    for (stat, b_type), rows in contrib.items():
        if _is_stacking(b_type):
            reaching = rows
        else:
            best = max(value for value, _o, _n in rows)
            reaching = [r for r in rows if r[0] == best]
        for value, origin, source_name in reaching:
            all_effects.setdefault(stat, []).append(
                f"{value} {b_type} ({source_name})")
            # The same information, already parsed. The frontend used to pull
            # the value, bonus type and source back OUT of the string above with
            # a regex (`parseEffectSource`), which is a parser for a format this
            # side had in structured form all along and flattened on the way
            # out. `allEffects` stays exactly as it was so the oracle
            # differential keeps comparing it.
            all_effects_detail.append({
                "stat": stat, "value": value, "bonusType": b_type,
                "sourceName": source_name, "sourceKind": origin,
            })

    # --- active sets ------------------------------------------------------
    active_tiers = _active_set_tiers(equipped, fil_weapon, fil_artifact, sets, augments_by_slot=augments_by_slot)
    active_sets = [f"{name} ({count}-piece)" for name, count in active_tiers]

    # --- per-slot detail --------------------------------------------------
    equipped_simple = {slot: item['name'] for slot, item in equipped}
    active_lookup = collections.defaultdict(list)
    for name, count in active_tiers:
        active_lookup[name].append(count)

    best_non_stack = {}
    for (stat, b_type), rows in contrib.items():
        if not _is_stacking(b_type):
            best_non_stack[(stat, b_type)] = max((value for value, _o, _n in rows), default=0.0)

    slots_out = {}
    for slot, item in equipped:
        slot_augs = augments_by_slot.get(slot, [])
        slot_suppressed = any(a.get('suppress_set_bonus') for a in slot_augs)
        slot_sets = []
        set_sources = []
        if not slot_suppressed:
            set_sources.extend(item.get('sets', []) or [])
        for a in slot_augs:
            set_sources.extend(a.get('sets', []) or [])
        for name in dict.fromkeys(set_sources):
            for count in active_lookup.get(name, []):
                slot_sets.append({
                    "set": name, "pieces": count,
                    "buffs": _buff_dicts(sets.get(name, {}).get(count, [])),
                })

        # Filigrees do not belong to a literal slot — they belong to the
        # Sentient Weapon as a whole, or to the Minor Artifact item (see
        # docs/USAGE.md). Attached to whichever slots carry that concept, which
        # is what the solve path does too.
        slot_filigrees = []
        if slot in ('Weapon1', 'Weapon2'):
            slot_filigrees = [{"name": f['name'], "buffs": _buff_dicts(f['buffs'])}
                              for f in fil_weapon]
        elif item.get('minor'):
            slot_filigrees = [{"name": f['name'], "buffs": _buff_dicts(f['buffs'])}
                              for f in fil_artifact]

        item_buffs_out = []
        raw_pairs = item.get('buff_raw')
        for b_idx, (st, bt, val) in enumerate(item.get('buffs', []) or []):
            nb = _norm_bonus(bt)
            if bt == WEAPON_BASE_BONUS_TYPE and slot != WEAPON_BASE_SLOT:
                status = "superseded"
            elif _is_stacking(nb):
                status = "counted"
            else:
                best_val = best_non_stack.get((st, nb), 0.0)
                status = "counted" if (best_val > 0 and abs(val - best_val) < 1e-9) else "superseded"
            b_entry = {"stat": st, "bonus": bt, "value": val, "status": status}
            if raw_pairs and b_idx < len(raw_pairs):
                rt, rtarget = raw_pairs[b_idx]
                if rt is not None:
                    b_entry["rawType"] = rt
                if rtarget is not None:
                    b_entry["rawTarget"] = rtarget
            item_buffs_out.append(b_entry)

        aug_details_out = []
        for a in slot_augs:
            a_entry = {"color": a.get('type'), "name": a['name'], "buffs": _buff_dicts(a['buffs'])}
            if a.get('is_inline'):
                a_entry["isInline"] = True
            if a.get('sets'):
                a_entry["sets"] = list(a['sets'])
            if a.get('suppress_set_bonus'):
                a_entry["suppressSetBonus"] = True
            aug_details_out.append(a_entry)

        slots_out[slot] = {
            "location": slot,
            "item": {
                "name": item['name'],
                "file": item.get('file'),
                "ml": item.get('ml', 0),
                "is_raid": item.get('is_raid', False),
                "pack": item.get('pack'),
                "minor": item.get('minor', False),
                "buffs": item_buffs_out,
            },
            "augments": aug_details_out,
            "filigrees": slot_filigrees,
            "set_bonus_contributions": slot_sets,
        }

    unmet_tier4 = sorted({
        entry.stat for entry in entries
        if entry.tier == 4 and entry.stat not in realized
    })

    warnings_out = validate_physical_rules(equipped, fil_weapon, fil_artifact, unresolved)
    unmet_floors = []
    for entry in entries:
        floor = getattr(entry, 'min_floor', None)
        if floor is None or floor <= 0:
            continue
        achieved = float(realized.get(entry.stat, 0.0) or 0.0)
        if achieved + 1e-6 < float(floor):
            shortfall = round(float(floor) - achieved, 4)
            unmet_floors.append({
                "stat": entry.stat,
                "required": float(floor),
                "achieved": achieved,
                "shortfall": shortfall,
            })
            warnings_out.append({
                "kind": WARN_UNMET_FLOOR,
                "slot": "",
                "message": f"Priority '{entry.stat}' achieved {achieved:g}, below requested min floor {float(floor):g} (short by {shortfall:g}).",
            })

    out_payload = {
        "success": True,
        "gearSet": equipped_simple,
        "realizedStats": realized,
        "otherStats": other,
        "activeSets": active_sets,
        "filigrees": {
            "weapon": [f['name'] for f in fil_weapon],
            "artifact": [f['name'] for f in fil_artifact],
        },
        "allEffects": all_effects,
        "allEffectsDetail": all_effects_detail,
        "slots": slots_out,
        "priorityTiers": {e.stat: e.tier for e in entries},
        "unmetTier4": unmet_tier4,
        "warnings": warnings_out,
        "tierReport": {
            "stages": [], "consolidation": None, "reconciliation": {"status": "optimal"},
            "degraded": False, "notes": [],
        },
        "tierScores": {},
    }
    if unmet_floors:
        out_payload["unmetFloors"] = unmet_floors
    return out_payload


def normalized_priority_names(entries):
    """The priority stats, normalized — for callers that need to ask the
    catalog whether a stat exists at all."""
    return {normalize_stat_key(e.stat) for e in entries}
