import json
import sys
import os
import re
import catalog_source
import optimizer
from rules import evaluate
from optimizer import PriorityEntry

VALID_MODES = ("optimize", "recalculate", "alternatives", "stat_search", "swap_set", "leveling_ladder")

# Fields that shape a SEARCH: which items the solver is allowed to propose.
# `recalculate` evaluates gear the user already has, so none of them mean
# anything to it — and rather than accept-and-ignore them, it REFUSES a payload
# that carries one.
#
# That refusal is the point. "Passed but ignored" is precisely how a restriction
# creeps back into an evaluation: the field sits there looking honoured until
# someone edits a default. If it cannot be expressed, it cannot be silently
# reinstated (docs/0.5.0/00_ETL_START_HERE.md §7).
SEARCH_RESTRICTION_FIELDS = (
    "armor_restriction",
    "armor_restrictions",
    "max_asf",
    "min_max_dex",
    "require_centered",
    "excluded_packs",
    "excluded_items",
    "raid_selections",
    "owned_item_names",
    "owned_preference_mode",
    "unowned_item_penalty",
    "raid_item_penalty",
    "raid_item_limit",
    "weapon_style",
    "offhand_style",
    "weapon_damage_type",
    "weapon_type",
    "reserved_minor_artifact_slot",
    "caster_restrict_weapon_families",
    "exclude_gem_of_many_facets",
    "is_dino_artifact",
    "enable_set_augments",
    "enable_inline_augments",
    "prevent_augment_ml_bump",
    "max_swapped_slots",
    "swap_slots",
    "preserve_core_sets",
    "max_search_time",
    "top_k",
    "diversity_min_diff",
    "compare_paradigms",
    "ladder_breakpoints",
    "prefer_carry_forward",
)


def restrictions_present(parsed_data):
    """Search-restriction fields carrying a meaningful value.

    Absent, null, empty and the documented "no restriction" sentinels all count
    as unset — an old saved gearset legitimately carries `raid_item_limit: -1`
    and an empty `excluded_packs`, and refusing those would make recalculation
    unusable on exactly the files it exists to evaluate.
    """
    found = []
    for field in SEARCH_RESTRICTION_FIELDS:
        if field not in parsed_data:
            continue
        value = parsed_data[field]
        # Numerics where `0` is a real threshold (max_asf == 0, min_max_dex == 0).
        if field in ("max_asf", "min_max_dex"):
            if value is None:
                continue
            found.append(field)
            continue
        # Falsy covers absent, null, "", [], {} and False in one test — and
        # `in {…}` cannot be used here because a list is unhashable.
        if not value:
            continue
        if field == "raid_item_limit" and value == -1:
            continue
        if field == "top_k" and value == 1:
            continue
        if field == "diversity_min_diff" and value == 2:
            continue
        if field == "owned_preference_mode" and value == "all":
            continue
        found.append(field)
    return found

# §2.6 — every validation message starts with this literal prefix.
VALIDATION_PREFIX = "Stat priority validation failed: "

MIN_TIER = 1
MAX_TIER = 5


def parse_payload(payload):
    # Just returns the payload for now, any required normalization can happen here
    return payload


def fail(message):
    """Prints the failure payload on the existing JSON_RESULT channel, then
    exits 1. app.go returns the captured payload even on a non-zero exit."""
    print(f"JSON_RESULT:{json.dumps({'success': False, 'errorMessage': message})}")
    sys.exit(1)


def _legacy_tier(value):
    """§2.4 — legacy 1-100 `value` -> tier."""
    try:
        v = float(value)
    except (TypeError, ValueError):
        v = 0.0
    if v >= 100:
        return 1
    if v >= 75:
        return 2
    if v >= 50:
        return 3
    if v >= 25:
        return 4
    return 5


def _cap_from_suffix(raw_name):
    m = re.search(r'\[(\d+)\]', str(raw_name))
    return float(m.group(1)) if m else None


def parse_stat_priorities(raw, warnings=None):
    """Accepts Shape A / B / C (§2.4). Returns (entries, None) on success or
    ([], error_message) on validation failure. Runs BEFORE any XML parsing.

    `warnings` is an optional list that collects non-fatal notes (currently only
    the cap/`[N]`-suffix disagreement of EC-22), which main() writes to
    out_file once it is open.
    """
    if warnings is None:
        warnings = []

    if not raw:
        return [], VALIDATION_PREFIX + "no stat priorities were provided."

    # --- shape detection (§2.4) -------------------------------------------
    raw_entries = []
    if isinstance(raw, dict):
        # Shape A — legacy dict. Intra-tier order is JSON object insertion
        # order, guaranteed since Python 3.7.
        for name, value in raw.items():
            raw_entries.append({"stat": name, "tier": _legacy_tier(value), "cap": None})
    elif isinstance(raw, (list, tuple)):
        has_tier = any(isinstance(e, dict) and 'tier' in e for e in raw)
        for e in raw:
            if not isinstance(e, dict):
                continue
            name = e.get('stat')
            if not name:
                continue
            if has_tier:
                # Shape C — elements *without* tier are a validation error.
                if 'tier' not in e:
                    return [], (VALIDATION_PREFIX +
                                f"entry '{name}' is missing a tier.")
                tier = e.get('tier')
            else:
                # Shape B — Phase 9 ordered list with `value`.
                tier = _legacy_tier(e.get('value'))
            raw_entries.append({
                "stat": name,
                "tier": tier,
                "cap": e.get('cap'),
                "min_floor": e.get('min_floor'),
            })
    else:
        return [], VALIDATION_PREFIX + "no stat priorities were provided."

    if not raw_entries:
        return [], VALIDATION_PREFIX + "no stat priorities were provided."

    # --- validation (§2.6) -------------------------------------------------
    seen = {}          # normalized key -> (display name, tier)
    tier_counts = {}
    entries = []

    for e in raw_entries:
        raw_name = e['stat']
        base = optimizer.strip_cap_suffix(raw_name)
        key = optimizer.normalize_stat_key(raw_name)

        tier = e['tier']
        if not isinstance(tier, int) or isinstance(tier, bool):
            try:
                tier = int(tier)
            except (TypeError, ValueError):
                return [], (VALIDATION_PREFIX +
                            f"'{base}' has invalid tier {e['tier']!r} (must be 1-5).")
        if tier < MIN_TIER or tier > MAX_TIER:
            return [], (VALIDATION_PREFIX +
                        f"'{base}' has invalid tier {tier} (must be 1-5).")

        if key in seen:
            prev_name, prev_tier = seen[key]
            if prev_tier == tier:
                return [], (VALIDATION_PREFIX +
                            f"'{prev_name}' is listed more than once in tier {tier}.")
            return [], (VALIDATION_PREFIX +
                        f"'{prev_name}' appears in more than one tier "
                        f"(tiers {prev_tier} and {tier}). Each stat may be listed only once.")
        seen[key] = (base, tier)

        suffix_cap = _cap_from_suffix(raw_name)
        cap = e.get('cap')
        if cap is not None:
            if isinstance(cap, bool) or not isinstance(cap, (int, float)) or \
                    float(cap) != int(cap) or int(cap) <= 0:
                return [], (VALIDATION_PREFIX +
                            f"'{base}' has invalid cap {cap!r} (must be a positive integer).")
            cap = float(int(cap))
            # EC-22 — the `cap` field wins over a "[N]" suffix; warn on disagreement.
            if suffix_cap is not None and suffix_cap != cap:
                warnings.append(
                    f"Priority '{raw_name}' declares cap {int(cap)} and suffix cap "
                    f"{int(suffix_cap)}; using the cap field ({int(cap)}).")
        else:
            cap = suffix_cap

        min_floor = e.get('min_floor')
        if min_floor is not None:
            if isinstance(min_floor, bool) or not isinstance(min_floor, (int, float)) or \
                    float(min_floor) != int(min_floor) or int(min_floor) < 0:
                return [], (VALIDATION_PREFIX +
                            f"'{base}' has invalid min_floor {min_floor!r} (must be a non-negative integer).")
            min_floor = int(min_floor) if int(min_floor) > 0 else None

        order = tier_counts.get(tier, 0)
        tier_counts[tier] = order + 1
        entries.append(PriorityEntry(stat=base, tier=tier, cap=cap, order=order, min_floor=min_floor))

    return entries, None


def normalize_mode(parsed_data):
    """(mode, error_message). §2.5.

    `calculate_only` is still accepted and now normalizes to **recalculate**.
    Every .ddogearset saved before 0.5.1 carries it, and mapping it to the mode
    that replaced `calculate` is what keeps those files loadable — the flag was
    always asking "evaluate this gearset", and that is exactly what recalculate
    does, only without an ILP.
    """
    mode = parsed_data.get('mode')
    if mode:
        mode = str(mode).strip().lower()
        if mode not in VALID_MODES:
            return None, VALIDATION_PREFIX + f"unknown mode '{parsed_data.get('mode')}'."
        return mode, None
    if parsed_data.get('calculate_only'):
        return "recalculate", None
    return "optimize", None


def resolve_weapon_lists(parsed_data):
    """Weapon-style filtering. Extracted so the alternatives path uses exactly
    the same pool the main solve would.

    Returns (w1_list, w2_list, require_weapon2, weapon1_eligible_types,
    weapon2_eligible_types). `require_weapon2` is True for the cases scoped in
    docs/HARD_REQUIRED_SLOTS_SPEC.md: Single Weapon Fighting with
    offhand_style == 'Runearm', the caster 'Stick and Runearm'/'Dual
    Caster'/'Stick and Orb' styles, any crossbow style with runearm_use
    checked, Thrown/Shuriken (off-hand Kama), and Tank (shield). Everywhere
    else, runearm_use is ignored outright — it no longer blends a runearm
    into TWF/Sword and Board's Weapon2 pool as an optional extra, per
    explicit instruction: those styles keep their normal offhand/second-
    weapon and never touch a runearm.

    `weapon1_eligible_types`/`weapon2_eligible_types` (each a set of
    lowercase weapon_type strings, or None) feed create_model's craftable-
    family + highest-ML restriction — see docs/HARD_REQUIRED_SLOTS_SPEC.md's
    Ranged/Tank addendum. They narrow WITHIN whatever w1_list/w2_list already
    allows; they don't by themselves grant a slot that w1_list/w2_list denies."""
    build_type = parsed_data.get('build_type', 'Melee')
    weapon_style = parsed_data.get('weapon_style', 'Two Weapon Fighting')
    runearm_use = parsed_data.get('runearm_use', False)

    exact_wt = str(parsed_data.get('weapon_type') or '').strip().lower()
    weapon1_eligible_types = None
    weapon2_eligible_types = None

    # Tank: fixed Longsword + Large Shield, both from the craftable families,
    # REGARDLESS of whatever weapon_style is selected — this is a blanket
    # override, not one more weapon_style branch, per explicit instruction.
    if build_type == 'Tank':
        if exact_wt:
            return ([exact_wt], ['large shield'], True, {exact_wt}, {'large shield'})
        return (['longsword'], ['large shield'], True, {'longsword'}, {'large shield'})

    twf_weapons = ['dagger', 'kukri', 'rapier', 'scimitar', 'longsword', 'khopesh', 'handwraps', 'shortsword', 'kama', 'sickle', 'battle axe', 'hand axe', 'dwarven waraxe', 'bastard sword', 'heavy mace', 'light mace', 'morningstar', 'club', 'light pick', 'heavy pick', 'warhammer']
    thf_weapons = ['great sword', 'falchion', 'great axe', 'maul', 'quarterstaff', 'great club']
    swash_weapons = ['dagger', 'kukri', 'rapier', 'shortsword', 'hand axe', 'kama', 'sickle', 'light mace', 'light pick', 'heavy pick', 'throwing dagger', 'throwing axe', 'dart']
    shields = ['buckler', 'small shield', 'large shield', 'tower shield']
    # "Caster stick" = any one-handed weapon (docs/HARD_REQUIRED_SLOTS_SPEC.md
    # §4) — the authoritative "One Handed" WeaponGroupings.xml group, same
    # source as optimizer.WEAPON_DAMAGE_TYPES. The old hardcoded caster_1h
    # list (club/dagger/sickle/heavy mace/light mace/morningstar/scepter/
    # shortsword) was both too narrow (missing e.g. longsword, rapier, kukri,
    # scimitar) and included "scepter", which isn't a real DDO weapon type at
    # all and never matched anything.
    caster_1h = sorted(optimizer.ONE_HANDED_WEAPON_TYPES)
    runearm_offhand = ['rune arm', 'runearm']

    require_weapon2 = False

    if weapon_style == 'Two Handed Fighting':
        w1_list = thf_weapons
        w2_list = ['none']
    elif weapon_style == 'Two Weapon Fighting':
        w1_list = twf_weapons
        w2_list = twf_weapons
    elif weapon_style == 'Single Weapon Fighting':
        swashbuckling = parsed_data.get('swashbuckling', False)
        w1_list = swash_weapons if swashbuckling else twf_weapons
        if swashbuckling:
            w2_list = ['none', 'buckler', 'orb'] + runearm_offhand
        else:
            offhand_style = parsed_data.get('offhand_style', 'Empty')
            if offhand_style == 'Buckler':
                w2_list = ['buckler']
            elif offhand_style == 'Shield':
                w2_list = shields
            elif offhand_style == 'Orb':
                w2_list = ['orb']
            elif offhand_style == 'Runearm':
                w2_list = runearm_offhand
                require_weapon2 = True
            else:
                w2_list = ['none']
    elif weapon_style == 'Sword and Board':
        w1_list = twf_weapons
        w2_list = shields
    elif weapon_style == 'Bow':
        # Bows always lock out Weapon2 entirely (explicit instruction) — and
        # always specifically a Longbow, never a Shortbow.
        w1_list = ['longbow', 'shortbow']
        w2_list = ['none']
        weapon1_eligible_types = {'longbow'}
    elif weapon_style == 'Repeating Crossbow':
        w1_list = ['repeating light crossbow', 'repeating heavy crossbow']
        w2_list = runearm_offhand if runearm_use else ['none']
        require_weapon2 = runearm_use
        weapon1_eligible_types = {'repeating heavy crossbow'}
    elif weapon_style == 'Great Crossbow':
        w1_list = ['great crossbow']
        w2_list = runearm_offhand if runearm_use else ['none']
        require_weapon2 = runearm_use
        weapon1_eligible_types = {'great crossbow'}
    elif weapon_style == 'Dual Crossbow':
        # "Other crossbows" — always Heavy Crossbow, never Light Crossbow.
        w1_list = ['light crossbow', 'heavy crossbow']
        w2_list = runearm_offhand if runearm_use else ['none']
        require_weapon2 = runearm_use
        weapon1_eligible_types = {'heavy crossbow'}
    elif weapon_style == 'Thrown':
        # Throwers: Weapon1 stays whichever of the style's own ranged types
        # scores best (no further narrowing beyond craftable-family/ML, since
        # none of throwing dagger/axe/dart carry a DDOBuilderV2 damage-type
        # classification anyway); Weapon2 is always specifically a Kama.
        w1_list = ['throwing dagger', 'throwing axe', 'dart']
        w2_list = ['kama']
        require_weapon2 = True
        weapon1_eligible_types = set(w1_list)
        weapon2_eligible_types = {'kama'}
    elif weapon_style == 'Shuriken':
        w1_list = ['shuriken']
        w2_list = ['kama']
        require_weapon2 = True
        weapon1_eligible_types = {'shuriken'}
        weapon2_eligible_types = {'kama'}
    elif weapon_style == 'Dual Caster':
        # "Dual caster sticks" — both Weapon1 and Weapon2 required, both any
        # one-handed weapon (docs/HARD_REQUIRED_SLOTS_SPEC.md §4).
        w1_list = caster_1h
        w2_list = caster_1h
        require_weapon2 = True
    elif weapon_style == 'Stick and Orb':
        w1_list = caster_1h
        w2_list = ['orb']
        require_weapon2 = True
    elif weapon_style == 'Stick and Shield':
        w1_list = caster_1h
        w2_list = shield_types
        require_weapon2 = True
    elif weapon_style == 'Stick and Runearm':
        w1_list = caster_1h
        w2_list = runearm_offhand
        require_weapon2 = True
    elif weapon_style == 'Crossbow and Runearm':
        # Same mechanism as Stick and Runearm — Weapon1 required, Weapon2
        # required and exclusively a runearm — just with Weapon1 being any
        # crossbow type instead of a one-handed "caster stick". No further
        # narrowing to one specific crossbow type (unlike the Ranged crossbow
        # styles below): explicit instruction, matches how Dual Caster/Stick
        # and Orb already allow their full respective type sets rather than
        # one specific weapon.
        w1_list = ['light crossbow', 'heavy crossbow', 'repeating light crossbow',
                   'repeating heavy crossbow', 'great crossbow']
        w2_list = runearm_offhand
        require_weapon2 = True
    elif weapon_style == 'Single Handed Weapon and Runearm':
        # Melee equivalent of Stick and Runearm — Weapon1 uses the same
        # selection criteria as every other melee style (the
        # weapon_damage_type + craftable-family + fallback override below
        # still applies, since it's gated on build_type == 'Melee', not on
        # weapon_style), restricted to one-handed weapon types; Weapon2 is
        # required and exclusively a runearm.
        w1_list = caster_1h  # == sorted(optimizer.ONE_HANDED_WEAPON_TYPES)
        w2_list = runearm_offhand
        require_weapon2 = True
    elif weapon_style == 'Quarterstaff':
        w1_list = ['quarterstaff']
        w2_list = ['none']
    elif weapon_style == 'Two-Handed Weapon':
        # Caster-only broader two-handed pool, separate from 'Quarterstaff'
        # (which stays locked to literal quarterstaff for players who want
        # that specifically). Covers weapons like Arctica, the Mystic Cold
        # (great axe) and Caustica, the Volley of Pain (crossbow, usable
        # two-handed without a runearm) that carry real caster stats but were
        # previously unreachable by any caster style. Includes crossbow types
        # by explicit instruction — caster-only, does not touch the Ranged
        # crossbow styles (Repeating Crossbow/Great Crossbow/Dual Crossbow)
        # or Melee's Two Handed Fighting, which keep their own separate
        # w1_list definitions above untouched.
        w1_list = thf_weapons + ['light crossbow', 'heavy crossbow',
                                  'repeating light crossbow',
                                  'repeating heavy crossbow', 'great crossbow']
        w2_list = ['none']
    elif weapon_style == 'Any':
        # Caster-only, fully unrestricted: no weapon_style-based type
        # narrowing on Weapon1 or Weapon2 at all — the solver picks whichever
        # weapon/offhand combination (any style, any type) scores best.
        # `None` here (not a list) is parse_items' own "no restriction"
        # signal (see allowed_w1_list/allowed_w2_list — a falsy value skips
        # the type filter entirely), so this reaches every weapon type across
        # every other caster style at once, including ones no named style
        # covers on its own. Weapon2 is left optional, not required: `None`
        # doesn't force one, so the solver is free to equip nothing there too
        # if that scores best. The caster craftable-family toggle below is a
        # no-op for this style specifically (guarded on w1_list not being
        # None) since there's no already-narrowed type set left to restrict
        # within — "Any" means genuinely unrestricted.
        w1_list = None
        w2_list = None
    else:
        w1_list = twf_weapons
        w2_list = twf_weapons

    # Melee damage-type restriction (docs/HARD_REQUIRED_SLOTS_SPEC.md §1) —
    # applies on top of whatever weapon_style already narrowed w1_list to
    # (e.g. Two Handed Fighting's list spans both Slashing and Bludgeoning
    # types; picking a damage type here correctly narrows within it).
    if build_type == 'Melee':
        weapon_damage_type = parsed_data.get('weapon_damage_type')
        if weapon_damage_type and not exact_wt:
            weapon1_eligible_types = optimizer.weapon_types_for_damage_type(weapon_damage_type)

    if build_type != 'Caster' and exact_wt:
        w1_list = [exact_wt]
        if build_type == 'Ranged':
            weapon1_eligible_types = {exact_wt}
        else:
            weapon1_eligible_types = None

    # Caster craftable-family restriction (docs/CASTER_WEAPON_SELECTION_SPEC.md)
    # — opt-out toggle, default True (even for old saved files predating this
    # field, per .get's own default: that's the new intended default, not a
    # preserved-old-behavior fallback). Reuses create_model's existing
    # type-match-AND-craftable-family (with fallback to type-match-only)
    # mechanism by simply passing the full w1_list/w2_list as the eligible-
    # types set — no new restriction code needed, same function Melee/Ranged/
    # Tank already use. Applies to Weapon1 for every caster style; Weapon2
    # only for Dual Caster (also a "caster stick") — Orb/Runearm slots are
    # deliberately left unrestricted (see spec §3).
    if build_type == 'Caster' and parsed_data.get('caster_restrict_weapon_families', True):
        # 'Any' leaves w1_list/w2_list as None (genuinely unrestricted) —
        # there's no already-narrowed type set left to restrict within, so
        # the family gate is a no-op for this style specifically regardless
        # of the toggle.
        if w1_list is not None:
            weapon1_eligible_types = set(w1_list)
        if weapon_style == 'Dual Caster' and w2_list is not None:
            weapon2_eligible_types = set(w2_list)

    return w1_list, w2_list, require_weapon2, weapon1_eligible_types, weapon2_eligible_types


def derive_required_slots(items):
    available_slots = set()
    for item in items:
        for slot in item['slots']:
            if slot == 'Ring':
                available_slots.add('Ring_1')
                available_slots.add('Ring_2')
            else:
                available_slots.add(slot)
    base_required = ['Helmet', 'Necklace', 'Trinket', 'Cloak', 'Belt', 'Ring_1', 'Ring_2',
                     'Gloves', 'Boots', 'Bracers', 'Armor', 'Goggles', 'Weapon1', 'Weapon2']
    return [s for s in base_required if s in available_slots]


def run_alternatives(parsed_data, entries, items, sets, augments, filigrees,
                     required_slots, out_file):
    """mode == 'alternatives' branch (§7). Cold-callable: no prior optimization
    run is required."""
    target_slot = parsed_data.get('target_slot') or ''
    current_item = parsed_data.get('current_item') or ''
    equipped_items = parsed_data.get('equipped_items') or {}
    count = parsed_data.get('count', 5)
    pre_filled_augments = parsed_data.get('pre_filled_augments', {})
    pre_filled_filigrees = parsed_data.get('pre_filled_filigrees', {})

    if not target_slot:
        return {"success": False, "slot": "", "baselineTierScores": {},
                "alternatives": [], "errorMessage": "No target slot was supplied."}

    caps = {e.stat: float(e.cap) for e in entries if e.cap is not None}

    # §7.3 — UB_s comes from the FULL parsed pool (the same
    # compute_stat_upper_bounds call the main solve would make), not from the
    # candidate set, so TierScores stay comparable to a main-solve G_t and
    # comparable across candidates.
    ub_sources = optimizer.build_ub_sources(items, sets, augments, filigrees, required_slots)
    ub_all = optimizer.compute_stat_upper_bounds(ub_sources, items, required_slots, caps, True)
    ub_nofil = optimizer.compute_stat_upper_bounds(ub_sources, items, required_slots, caps, False)

    usable = [e for e in entries if e.stat in ub_all]
    weights = optimizer.compute_tier_weights(usable)

    out_file.write(f"\n=== SLOT ALTERNATIVES: {target_slot} ===\n")
    out_file.write(f"Current item: {current_item or '(empty)'}\n")

    result = optimizer.find_slot_alternatives(
        items, sets, augments, filigrees, entries, required_slots,
        equipped_items, pre_filled_augments, pre_filled_filigrees,
        target_slot, current_item, count, ub_all, ub_nofil, weights)

    for alt in result.get('alternatives', []):
        out_file.write(f"  {alt['rank']}. {alt['itemName']} "
                       f"(objective {alt['objectiveScore']})\n")
    for w in result.get('warnings', []):
        out_file.write(f"  ! {w}\n")

    return result


def run_recalculate(parsed_data, entries, priority_names, sets, catalog_conn,
                    pre_equipped, pre_filled_augments, pre_filled_filigrees):
    """`mode: "recalculate"` — evaluate the gearset the user already has.

    No candidate pool, no ILP, no glpsol. Resolve each equipped name against the
    catalog, then hand the gear to rules.evaluate, which is pure arithmetic over
    `_collect_contributions` + `_resolve_totals` — the two functions that could
    always have answered this question directly.

    Names that resolve to nothing are reported as warnings and contribute
    nothing. Refusing the whole gearset over one removed trinket is what the
    outgoing implementation effectively did, and is the reason a real saved
    gearset could not be evaluated at all.
    """
    offending = restrictions_present(parsed_data)
    if offending:
        return {
            "success": False,
            "errorMessage": VALIDATION_PREFIX + (
                "recalculate evaluates gear you already have, so it cannot accept "
                "search restrictions. Remove: " + ", ".join(sorted(offending)) + "."),
        }

    equipped_names = [n for n in (pre_equipped or {}).values() if (n or '').strip()]
    if not equipped_names:
        return {
            "success": False,
            "errorMessage": VALIDATION_PREFIX + "there is no equipped gear to recalculate.",
        }

    unresolved = []

    items_by_name, missing_items = catalog_source.resolve_equipped_items(
        catalog_conn, equipped_names, priority_names)
    for name in missing_items:
        unresolved.append({"kind": "item", "name": name, "slot": None})

    equipped = []
    for slot, name in sorted((pre_equipped or {}).items()):
        item = items_by_name.get(name)
        if item is not None:
            equipped.append((slot, item))

    # slot -> [augment], carrying the colour a saved gearset recorded so an
    # ambiguous name (the catalog has two "Deathblock") resolves to the one
    # actually slotted rather than whichever loaded first.
    wanted_augments = optimizer.flatten_pre_filled_augment_names(pre_filled_augments)
    augments_by_name, missing_augments = catalog_source.resolve_equipped_augments(
        catalog_conn, wanted_augments, priority_names)

    augments_by_slot = {}
    unresolved_inline_candidates = set()
    max_level = int(parsed_data.get('max_level') or 36)
    equipped_by_slot = {s: it for s, it in equipped}
    for slot, entry in (pre_filled_augments or {}).items():
        pairs = []
        if isinstance(entry, dict):
            for colour, val in entry.items():
                if isinstance(val, list):
                    pairs.extend((colour, n) for n in val)
                else:
                    pairs.append((colour, val))
        elif isinstance(entry, list):
            pairs = [(None, name) for name in entry]
        chosen = []
        missing_for_slot = []
        for colour, name in pairs:
            if not (name or '').strip():
                continue
            matches = augments_by_name.get(name) or []
            if not matches:
                missing_for_slot.append((colour or '', name))
                continue
            pick = matches[0]
            if colour:
                c_low = colour.strip().lower()
                for m in matches:
                    m_types = {str(t).strip().lower() for t in (m.get('types') or [m.get('type') or '']) if t}
                    if c_low in m_types:
                        pick = m
                        break
            chosen.append(pick)
        if missing_for_slot and slot in equipped_by_slot:
            eq_item = equipped_by_slot[slot]
            resolved_inl, direct_sets = catalog_source.resolve_inline_augments_for_equipped(
                catalog_conn, eq_item['name'], missing_for_slot, priority_names,
                max_level=max_level,
            )
            if resolved_inl:
                chosen.extend(resolved_inl)
                unresolved_inline_candidates.update(r['name'] for r in resolved_inl)
            if direct_sets is not None:
                eq_item['sets'] = direct_sets
        if chosen:
            augments_by_slot[slot] = chosen

    for name in missing_augments:
        if name not in unresolved_inline_candidates:
            unresolved.append({"kind": "augment", "name": name, "slot": None})

    filigree_names = []
    for bucket in ("weapon", "artifact"):
        filigree_names.extend((pre_filled_filigrees or {}).get(bucket) or [])
    fil_by_name, filigree_sets, missing_filigrees = catalog_source.resolve_equipped_filigrees(
        catalog_conn, filigree_names, priority_names)
    for name in missing_filigrees:
        unresolved.append({"kind": "filigree", "name": name, "slot": None})

    # Filigree set tiers merge into the top-level ones exactly as the solve
    # path merges them, so a filigree set contributes the same bonus either way.
    merged_sets = dict(sets)
    for name, tiers in filigree_sets.items():
        if name not in merged_sets:
            merged_sets[name] = tiers
        else:
            merged = dict(merged_sets[name])
            merged.update(tiers)
            merged_sets[name] = merged

    def bucket_filigrees(bucket):
        # Every slotted entry, INCLUDING repeats. A filigree slotted twice is
        # invalid and is warned about, but dropping the duplicate here would
        # change the numbers to hide the problem.
        out = []
        for name in (pre_filled_filigrees or {}).get(bucket) or []:
            if not (name or '').strip():
                out.append({'name': name or '', 'buffs': [], 'set': None})
                continue
            f = fil_by_name.get(name)
            if f is not None:
                out.append(f)
        return out

    fil_weapon = bucket_filigrees("weapon")
    fil_artifact = bucket_filigrees("artifact")

    print(f"Recalculating {len(equipped)} equipped item(s), "
          f"{sum(len(v) for v in augments_by_slot.values())} augment(s), "
          f"{len(fil_weapon) + len(fil_artifact)} filigree(s)...")

    baseline_bonuses = parsed_data.get('baseline_bonuses') or None
    result = evaluate.evaluate_gearset(
        equipped, augments_by_slot, fil_weapon, fil_artifact, merged_sets,
        entries, unresolved=unresolved, baseline_bonuses=baseline_bonuses)
    result["unmatchedPriorities"] = catalog_source.priorities_with_no_source(
        catalog_conn, priority_names)
    return result


def main():
    if len(sys.argv) > 1 and sys.argv[1] == "--build-catalog":
        from etl.cli import main as etl_main
        sys.exit(etl_main(sys.argv[2:]))

    if len(sys.argv) > 1:
        with open(sys.argv[1], 'r') as f:
            payload = json.load(f)
    elif not sys.stdin.isatty():
        payload = json.load(sys.stdin)
    else:
        print("Error: No JSON payload provided via file or stdin.")
        sys.exit(1)

    parsed_data = parse_payload(payload)

    cap = parsed_data.get('max_level', 36)
    b_type = parsed_data.get('build_type', 'Melee')

    mode, err = normalize_mode(parsed_data)
    if err:
        fail(err)

    # Fail loud and early only when optimizing: recalculate, alternatives, and
    # stat_search never invoke the MILP solver.
    if mode in ("optimize", "swap_set", "leveling_ladder") and optimizer.resolve_solver_backend() is None:
        fail("No MIP solver backend could be found (highspy unavailable and glpsol not found). "
             "Install highspy, set GLPSOL_PATH, or install GLPK so 'glpsol' is on PATH.")

    priority_warnings = []
    if mode == "stat_search":
        search_stat = parsed_data.get('stat', '')
        if not search_stat:
            fail("No stat provided for stat_search mode.")
        priority_names = [search_stat]
        entries = []
    else:
        # --- validation runs BEFORE any XML parsing (§2.6) ---------------------
        entries, err = parse_stat_priorities(parsed_data.get('stat_priorities'), priority_warnings)
        if err:
            fail(err)

        # INV-2: priority_names must contain stats from ALL FIVE tiers. Dropping
        # tier-5 stats would make matching XML data invisible to normalize_stat_name
        # and therefore to the entire model.
        priority_names = [e.stat for e in entries]

    armor_input = parsed_data.get('armor_restriction', '')
    armor_restrictions_raw = parsed_data.get('armor_restrictions')
    armor_restrictions = (
        [str(a).strip() for a in armor_restrictions_raw if str(a).strip()]
        if isinstance(armor_restrictions_raw, (list, tuple)) and armor_restrictions_raw else None
    )
    raw_max_asf = parsed_data.get('max_asf')
    max_asf = (
        int(raw_max_asf)
        if raw_max_asf is not None and not isinstance(raw_max_asf, bool) else None
    )
    raw_min_mdb = parsed_data.get('min_max_dex')
    min_max_dex = (
        int(raw_min_mdb)
        if raw_min_mdb is not None and not isinstance(raw_min_mdb, bool) else None
    )
    require_centered = bool(parsed_data.get('require_centered', False))

    # docs/HARD_REQUIRED_SLOTS_SPEC.md — weapon1_eligible_types/
    # weapon2_eligible_types are computed inside resolve_weapon_lists per
    # build_type/weapon_style (melee damage-type selection, fixed per-style
    # types for Ranged, a fixed Longsword/Large-Shield override for Tank).
    w1_list, w2_list, require_weapon2, weapon1_eligible_types, weapon2_eligible_types = \
        resolve_weapon_lists(parsed_data)

    allow_gomf = not parsed_data.get('exclude_gem_of_many_facets', False)
    raw_art_slot = (parsed_data.get('reserved_minor_artifact_slot') or '').strip()
    if raw_art_slot.lower() == 'any':
        raw_art_slot = ''
    pre_equipped = parsed_data.get('pre_equipped', {})
    base_equipped = parsed_data.get('base_equipped') or {}
    if raw_art_slot and pre_equipped:
        if raw_art_slot.lower() == 'ring':
            if pre_equipped.get('Ring_1') and pre_equipped.get('Ring_2'):
                raw_art_slot = ''
        elif pre_equipped.get(raw_art_slot):
            raw_art_slot = ''
    art_slot_input = raw_art_slot
    if parsed_data.get('is_dino_artifact', False):
        art_slot_input = (art_slot_input + ' (dino)').strip()
    art_slots = parsed_data.get('minor_artifact_filigree_slots', 4)
    weapon_slots = parsed_data.get('weapon_filigree_slots', None)
    excluded_packs = parsed_data.get('excluded_packs', [])
    excluded_items_raw = parsed_data.get('excluded_items') or []
    excluded_items = [s.strip() for s in excluded_items_raw if s and s.strip()]
    owned_item_names_raw = parsed_data.get('owned_item_names')
    owned_item_names = set(owned_item_names_raw) if owned_item_names_raw else None
    raw_owned_mode = parsed_data.get('owned_preference_mode')
    if raw_owned_mode:
        owned_preference_mode = str(raw_owned_mode).strip().lower()
        if owned_preference_mode not in ('all', 'prefer', 'only'):
            owned_preference_mode = 'only' if owned_item_names is not None else 'all'
    else:
        owned_preference_mode = 'only' if owned_item_names is not None else 'all'
    unowned_item_penalty = float(parsed_data.get('unowned_item_penalty') or 0.0)
    raid_item_penalty = float(parsed_data.get('raid_item_penalty') or 0.0)
    enable_set_augments = bool(parsed_data.get('enable_set_augments', False))
    enable_inline_augments = bool(parsed_data.get('enable_inline_augments', False))
    prevent_augment_ml_bump = bool(parsed_data.get('prevent_augment_ml_bump', False))
    baseline_bonuses = parsed_data.get('baseline_bonuses') or None
    raid_item_limit = parsed_data.get('raid_item_limit', None)
    pre_filled_augments = parsed_data.get('pre_filled_augments', {})
    pre_filled_filigrees = parsed_data.get('pre_filled_filigrees', {})
    max_search_time = parsed_data.get('max_search_time', optimizer.DEFAULT_SEARCH_TIME)
    maximize_colorless_first = parsed_data.get('maximize_colorless_first', False)
    gear_preference = parsed_data.get('gear_preference', 'balanced')

    catalog_db_path = catalog_source.resolve_catalog_file(
        ("catalog.db", "bundled/darwin-arm64/catalog.db", "bundled/windows-amd64/catalog.db")
    )
    if not catalog_db_path or not os.path.exists(catalog_db_path):
        fail(f"Catalog not found at '{catalog_db_path or 'catalog.db'}'. Set DDO_CATALOG_DB, "
             f"or build one with `python -m etl` and run from the project root "
             f"(see docs/0.5.0/00_ETL_START_HERE.md).")
    catalog_conn = catalog_source.connect(catalog_db_path)

    print(f"\nParsing Sets from {catalog_db_path}...")
    sets = catalog_source.parse_sets(catalog_conn, priority_names)
    print(f"Loaded {len(sets)} sets.")

    if mode == "recalculate":
        # Returns before ANY candidate pool exists. That ordering is the
        # feature: recalculation never builds one, so no restriction can reach
        # it even by accident, and the work is a handful of name lookups
        # instead of an ILP.
        result = run_recalculate(parsed_data, entries, priority_names, sets,
                                 catalog_conn, pre_equipped, pre_filled_augments,
                                 pre_filled_filigrees)
        print(f"JSON_RESULT:{json.dumps(result)}")
        return

    filename = parsed_data.get('output_filename', 'gearset_output.json')
    if not filename.endswith('.json'):
        filename += '.json'

    log_filename = "gearset_output.txt"
    final_gearset = {}
    with open(log_filename, 'w') as out_file:
        out_file.write("======================================\n")
        out_file.write("           USER INPUTS\n")
        out_file.write("======================================\n")
        out_file.write(f"Build Type: {b_type}\n")
        out_file.write(f"Mode: {mode}\n")
        out_file.write(f"Max Search Time: {max_search_time}\n")
        out_file.write(f"Final Priorities: {', '.join(priority_names)}\n")
        out_file.write("Priority Tiers: " + ', '.join(
            f"{e.stat} (T{e.tier}" + (f", cap {int(e.cap)}" if e.cap else "") + ")"
            for e in entries) + "\n")
        out_file.write(f"Armor Restriction: {armor_input or 'None'}\n")
        out_file.write(f"Reserved Minor Artifact Slot: {art_slot_input or 'Any'}\n")
        out_file.write(f"Minor Artifact Filigree Slots: {art_slots}\n")
        out_file.write(f"Allow Gem of Many Facets: {allow_gomf}\n")
        out_file.write(f"Excluded Packs: {', '.join(excluded_packs) if excluded_packs else 'None'}\n")
        out_file.write(f"Excluded Items: {', '.join(excluded_items) if excluded_items else 'None'}\n")
        out_file.write(f"Raid Item Limit: {raid_item_limit}\n")
        if gear_preference != 'balanced':
            out_file.write(f"Gear Preference: {gear_preference}\n")
        solve_warnings = []
        for w in priority_warnings:
            out_file.write(f"WARNING: {w}\n")
            solve_warnings.append({"kind": "priority", "slot": "", "message": w})
        if excluded_packs:
            real_packs = catalog_source.known_adventure_pack_names(catalog_conn)
            for p in excluded_packs:
                if p not in real_packs:
                    msg = (f"excluded pack '{p}' does not exactly match any known "
                           f"AdventurePack name — it will exclude nothing. Check for typos "
                           f"or a missing/extra 'The' prefix.")
                    out_file.write("WARNING: " + msg + "\n")
                    print("WARNING: " + msg)
                    solve_warnings.append({"kind": "excluded-pack", "slot": "", "message": msg})
        out_file.write("\n")

        if mode == "leveling_ladder":
            bps = parsed_data.get('ladder_breakpoints')
            prefer_cf = bool(parsed_data.get('prefer_carry_forward', True))
            ladder_result = optimizer.run_leveling_ladder(
                catalog_conn, entries, priority_names, sets, bps, out_file,
                armor_input=armor_input,
                armor_restrictions=armor_restrictions,
                max_asf=max_asf,
                min_max_dex=min_max_dex,
                require_centered=require_centered,
                w1_list=w1_list,
                w2_list=w2_list,
                require_weapon2=require_weapon2,
                weapon1_eligible_types=weapon1_eligible_types,
                weapon2_eligible_types=weapon2_eligible_types,
                allow_gomf=allow_gomf,
                art_slot_input=art_slot_input,
                art_slots=art_slots,
                weapon_slots=weapon_slots,
                excluded_packs=excluded_packs,
                excluded_items=excluded_items,
                owned_item_names=owned_item_names,
                owned_preference_mode=owned_preference_mode,
                unowned_item_penalty=unowned_item_penalty,
                raid_item_penalty=raid_item_penalty,
                raid_item_limit=raid_item_limit,
                pre_equipped=pre_equipped,
                pre_filled_augments=pre_filled_augments,
                pre_filled_filigrees=pre_filled_filigrees,
                max_search_time=max_search_time,
                maximize_colorless_first=maximize_colorless_first,
                gear_preference=gear_preference,
                enable_set_augments=enable_set_augments,
                enable_inline_augments=enable_inline_augments,
                prevent_augment_ml_bump=prevent_augment_ml_bump,
                baseline_bonuses=baseline_bonuses,
                prefer_carry_forward=prefer_cf,
            )
            if solve_warnings:
                ladder_result["warnings"] = solve_warnings + list(ladder_result.get("warnings") or [])
            print(f"JSON_RESULT:{json.dumps(ladder_result)}")
            if not ladder_result.get('success'):
                sys.exit(1)
            return

        requested_min_ml = parsed_data.get('min_level')
        if mode == "stat_search" and isinstance(requested_min_ml, int) and requested_min_ml > 0:
            min_ml = min(requested_min_ml, cap)
        else:
            min_ml = max(0, cap - 6 if mode == "stat_search" else cap - 10)
        pool_owned_names = (
            owned_item_names
            if (mode != "stat_search" and owned_preference_mode == "only") else None
        )
        pool_excluded_items = excluded_items if mode != "stat_search" else None
        if owned_item_names is not None and owned_preference_mode != "all":
            out_file.write(f"Owned-items mode={owned_preference_mode}: {len(owned_item_names)} names loaded from Trove export\n")
        print(f"\nParsing Items (ML {min_ml}-{cap})...")
        pre_equipped_names = list(pre_equipped.values()) if pre_equipped else []
        if mode == "alternatives":
            pre_equipped_names = list((parsed_data.get('equipped_items') or {}).values())
        elif mode == "swap_set":
            pre_equipped_names = list((base_equipped or pre_equipped or {}).values())
        items = catalog_source.parse_items(
            catalog_conn, cap, priority_names, armor_input, w1_list, w2_list,
            allow_gomf, art_slot_input, excluded_packs, pre_equipped_names,
            min_ml=min_ml, owned_names=pool_owned_names,
            excluded_items=pool_excluded_items,
            allowed_armor_types=armor_restrictions,
            max_asf=max_asf,
            min_max_dex=min_max_dex,
            require_centered=require_centered,
            include_inline_augments=enable_inline_augments)
        eq_for_weapon_slots = (base_equipped or pre_equipped) if mode == "swap_set" else pre_equipped
        if eq_for_weapon_slots:
            for pe_slot, pe_name in eq_for_weapon_slots.items():
                if pe_slot in ('Weapon1', 'Weapon2') and pe_name:
                    for it in items:
                        if it['name'] == pe_name and pe_slot not in it['slots']:
                            it['slots'].append(pe_slot)
        print(f"Loaded {len(items)} items")

        print(f"Parsing Augments (ML {min_ml}-{cap})...")
        pre_filled_augment_names = optimizer.flatten_pre_filled_augment_names(pre_filled_augments)
        augments = catalog_source.parse_augments(
            catalog_conn, cap, priority_names, pre_filled_augment_names,
            min_ml=min_ml, owned_names=pool_owned_names, max_level=cap,
            include_set_augments=enable_set_augments,
            include_ml=(enable_set_augments or prevent_augment_ml_bump))
        print(f"Loaded {len(augments)} augments")

        filigrees = []
        if cap >= 20 or mode == "stat_search":
            print(f"Parsing Filigrees...")
            filigrees, filigree_sets = catalog_source.parse_filigrees(catalog_conn, priority_names)
            print(f"Loaded {len(filigrees)} filigrees")
            for k, v in filigree_sets.items():
                if k not in sets:
                    sets[k] = v
                else:
                    for count, buffs in v.items():
                        sets[k][count] = buffs

        if mode == "stat_search":
            results = []
            target_stat = optimizer.normalize_stat_key(priority_names[0])
            
            def add_matches(collection, source_type):
                for item in collection:
                    for buff in item.get('buffs', []):
                        if optimizer.normalize_stat_key(buff[0]) == target_stat:
                            results.append({
                                "sourceType": source_type,
                                "sourceName": item.get('name'),
                                "bonusType": buff[1],
                                "value": buff[2],
                                "ml": item.get('ml', 0),
                                "slots": item.get('slots', []),
                                "pack": item.get('pack')
                            })

            add_matches(items, "item")
            add_matches(augments, "augment")
            add_matches(filigrees, "filigree")

            results.sort(key=lambda x: x['value'], reverse=True)
            print(f"JSON_RESULT:{json.dumps({'stat': priority_names[0], 'results': results})}")
            return

        if mode == "alternatives":
            print("Enumerating slot alternatives...")
            result = run_alternatives(parsed_data, entries, items, sets, augments, filigrees,
                                      derive_required_slots(items), out_file)
            print(f"JSON_RESULT:{json.dumps(result)}")
            if not result.get('success'):
                sys.exit(1)
            return

        top_k = parsed_data.get('top_k', 1)
        diversity_min_diff = parsed_data.get('diversity_min_diff', 2)
        compare_paradigms = bool(parsed_data.get('compare_paradigms', False))

        if mode == "swap_set":
            print(f"Solving Swap-Set ILP for max level {cap}...")
            result = optimizer.run_swap_set(
                items, sets, augments, filigrees, entries, out_file, cap, art_slots,
                base_equipped=(base_equipped or pre_equipped or {}),
                pre_filled_augments=pre_filled_augments,
                pre_filled_filigrees=pre_filled_filigrees,
                swap_slots=parsed_data.get('swap_slots'),
                max_swapped_slots=parsed_data.get('max_swapped_slots', 2),
                preserve_core_sets=bool(parsed_data.get('preserve_core_sets', True)),
                raid_item_limit=raid_item_limit,
                max_search_time=max_search_time,
                weapon1_eligible_types=weapon1_eligible_types,
                weapon2_eligible_types=weapon2_eligible_types,
                require_weapon2=require_weapon2,
                maximize_colorless_first=maximize_colorless_first,
                gear_preference=gear_preference,
                catalog_conn=catalog_conn,
                owned_names=owned_item_names,
                owned_preference_mode=owned_preference_mode,
                unowned_item_penalty=unowned_item_penalty,
                raid_item_penalty=raid_item_penalty,
                enable_set_augments=enable_set_augments,
                enable_inline_augments=enable_inline_augments,
                max_asf=max_asf,
                prevent_augment_ml_bump=prevent_augment_ml_bump,
                baseline_bonuses=baseline_bonuses,
                weapon_slots=weapon_slots)
        else:
            print(f"Solving ILP for max level {cap} (this may take a minute)...")
            result = optimizer.run_optimization(
                items, sets, augments, filigrees, entries, out_file, cap, art_slots,
                raid_item_limit, pre_equipped, pre_filled_augments, pre_filled_filigrees,
                mode, max_search_time,
                weapon1_eligible_types=weapon1_eligible_types,
                weapon2_eligible_types=weapon2_eligible_types,
                require_weapon2=require_weapon2,
                maximize_colorless_first=maximize_colorless_first,
                gear_preference=gear_preference,
                catalog_conn=catalog_conn,
                top_k=top_k,
                diversity_min_diff=diversity_min_diff,
                compare_paradigms=compare_paradigms,
                owned_names=owned_item_names,
                owned_preference_mode=owned_preference_mode,
                unowned_item_penalty=unowned_item_penalty,
                raid_item_penalty=raid_item_penalty,
                enable_set_augments=enable_set_augments,
                enable_inline_augments=enable_inline_augments,
                max_asf=max_asf,
                prevent_augment_ml_bump=prevent_augment_ml_bump,
                baseline_bonuses=baseline_bonuses,
                weapon_slots=weapon_slots)

        if result and result.get('success') is not False:
            final_gearset = result
            if solve_warnings:
                final_gearset["warnings"] = solve_warnings + list(final_gearset.get("warnings") or [])
            print(f"JSON_RESULT:{json.dumps(final_gearset)}")
            print(f"\nSuccess! Results written to {filename}")
        else:
            # Output an explicit failure JSON payload so the Go app knows to abort
            message = (result or {}).get('errorMessage') or (
                'Solver could not find a valid combination of gear that satisfies all of your '
                'constraints. Try clearing some locked items or reducing requirements.')
            print(f"JSON_RESULT:{json.dumps({'success': False, 'errorMessage': message})}")
            print("\nSolver failed to find a feasible solution.")
            sys.exit(1)


if __name__ == "__main__":
    main()
