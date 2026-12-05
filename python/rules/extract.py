"""XML -> effects. "What does this node GRANT?"

Part of `python/rules/`: no pulp, and — the load-bearing property — **no search
restriction**. Nothing in this module knows about ML windows, armor or
weapon-style filters, excluded packs, owned-items lists or the raid cap. Those
live in `optimizer.parse_items` / `parse_augments` / `parse_filigrees`, which
decide CANDIDACY and then call in here for EXTRACTION.

That split is what lets two callers share one extraction:

    the search   candidacy = "is this a candidate for the model?"
    the ETL      candidacy = none — the catalog holds every item at every level

`keep_unmatched` is the ETL's one behavioural difference: report every stat the
gear grants, including ones no priority claims, instead of dropping them
(docs/0.5.0/00_ETL_START_HERE.md §7). It defaults to False so the search's
output is bit-for-bit unchanged.

Shapes in this data that a fresh parser gets wrong, all found the hard way:

* `<Item>` repeats — one effect can name several targets. findtext takes the
  FIRST, which is the established behaviour across 4261 effects. The ETL fixes
  this structurally with effect_target(effect_id, position, target) rows.
* `<SetBonus>` repeats on filigrees — see the note in `_filigree_from_node`.
* `<Rare/>` marks an ALTERNATE variant, not an addition; aggregation skips it.
* `<Type>` repeats inside one `<Effect>` — same amount, several stats.
"""

import os
import re
import xml.etree.ElementTree as ET

from .constants import (
    FIXED_NAMED_BUFF_EFFECTS,
    PROC_AUGMENT_ALIASES,
    PROC_BONUS_TYPE,
    PROC_ZERO_EFFECT_AUGMENT_NAMES,
    WEAPON_BASE_BONUS_TYPE,
    WEAPON_BASE_STATS,
    WEAPON_COMPOSITE_COMPONENTS,
    WEAPON_STAT_COMPOSITE,
    WEAPON_STAT_CRIT_MULT,
    WEAPON_STAT_CRIT_RANGE,
    WEAPON_STAT_DAMAGE,
    WEAPON_STAT_DICE,
)
from .naming import (
    _is_proc_presence_flag_type,
    _proc_priority_match,
    normalize_all_stat_names,
    normalize_stat_name,
    strip_cap_suffix,
)
from .provenance import (
    WEAPON_DAMAGE_TYPES,
    _is_craftable_family_weapon,
    _resolve_is_raid,
)


_BONUS_TYPE_CANONICAL = {
    'resistance': 'Resistance',
}


def _canonical_bonus_type(bonus_type):
    if not bonus_type:
        return bonus_type
    cleaned = bonus_type.strip()
    return _BONUS_TYPE_CANONICAL.get(cleaned.lower(), cleaned)


# Second-value buffs (<Value2>) where DDOBuilderV2 packs two distinct stats into
# one <Buff> node (Speed/Deception/Sneak Attack/Riposte).
VALUE2_BUFF_MAP = {
    'speed': ('Weapon_Alacrity', 'All'),
    'speedromannumeral': ('Weapon_Alacrity', 'All'),
    'deception': ('SneakAttackDamage', None),
    'sneak attack': ('SneakAttackDamage', None),
    'riposte': ('SaveBonus', 'All'),
}


STANDARD_SLOT_COMPAT = {
    'colorless': frozenset({'colorless', 'red', 'blue', 'yellow', 'green', 'orange', 'purple'}),
    'red': frozenset({'red', 'orange', 'purple'}),
    'blue': frozenset({'blue', 'green', 'purple'}),
    'yellow': frozenset({'yellow', 'green', 'orange'}),
}

ICONIC_LOW_ML_AUGMENTS = frozenset({
    "the master's gift",
    "globe of true imperial blood",
    "draconic soul gem",
    "ruby of adamantine",
    "ruby of byeshk",
    "ruby of cold iron",
    "ruby of good",
    "ruby of metalline",
    "ruby of silver",
})

EXEMPT_AUGMENT_TYPE_PREFIXES = (
    'greensteel',
    'deck curse',
    'equipment tier',
    'accessory ',
    'slavelords',
    'sovereign rune',
)

EXEMPT_AUGMENT_BONUS_TYPES = frozenset({
    'festive',
    'exceptional',
    'vitality',
    'luck',
    'morale',
    'alchemical',
    'proc',
    'stacking',
})


def is_min_ml_exempt_augment(name, aug_types, buffs=None):
    """Exempt iconic utility/unique-bonus/crafting augments from min_ml = max_ml - 10."""
    if (name or '').strip().lower() in ICONIC_LOW_ML_AUGMENTS:
        return True
    if isinstance(aug_types, str):
        types_iter = (aug_types,)
    else:
        types_iter = aug_types or ()
    for t in types_iter:
        tl = (t or '').strip().lower()
        if any(tl.startswith(prefix) for prefix in EXEMPT_AUGMENT_TYPE_PREFIXES):
            return True
    for b in buffs or ():
        bt = (b[1] if len(b) > 1 else '') or ''
        if bt.strip().lower() in EXEMPT_AUGMENT_BONUS_TYPES:
            return True
    return False


# CORRECTION (confirmed by a real DDO player, superseding an earlier wrong
# assumption in this same file): a 'Colorless' augment slot does NOT accept
# the 8 standard elemental/celestial colors (Red/Orange/Yellow/Green/Blue/
# Purple/Sun/Moon) — that was the actual bug behind GitHub issue
# jorgec/ddogearset#2 ("Lunar/Solar gems in colorless slots"), not a fix for
# anything. Colorless slots only accept augments that are THEMSELVES
# colorless-compatible — DDO calls these "Diamond" augments.
#
# DDOBuilderV2 does NOT reliably encode this via <Type> at all: confirmed by
# enumerating every one of the 168 distinct real augment <Type> values in the
# corpus, zero are "Colorless" or "Diamond" or anything colorless-adjacent —
# e.g. "Diamond of Charisma" is typed "Blue" in the data, not "Colorless".
# The only reliable signal is the augment's NAME, matched against this
# pattern (confirmed against the real corpus: 46 matches, every one
# independently confirmed typed "Blue" — i.e. the <Type> field would have
# silently misidentified all 46 as Blue-slot-only without this override).
COLORLESS_AUGMENT_NAME_PATTERN = re.compile(
    r"^(Diamond of .+|Set Augment: .+|Globe of .+|Clearwater Diamond|"
    r"Essence of the Epic Litany of the Dead|"
    r"\+\d+ Festive .+|"
    r"Ravil's Book of (?:Legendary )?Recipes|The Master's Gift)$"
)


def augment_fits_slot(aug_type, slot_color, aug_name=None):
    """DDO augment slot compatibility across single/multi-<Type> augments and standard colors."""
    slot_lower = (slot_color or '').strip().lower()
    if isinstance(aug_type, (list, tuple, set, frozenset)):
        types_lower = {str(t).strip().lower() for t in aug_type if t and str(t).strip()}
    else:
        t = (aug_type or '').strip().lower()
        types_lower = {t} if t else set()

    if slot_lower == 'colorless':
        if 'colorless' in types_lower:
            return True
        return bool(aug_name) and bool(COLORLESS_AUGMENT_NAME_PATTERN.match(aug_name.strip()))

    if slot_lower in types_lower:
        return True
    for t in types_lower:
        if slot_lower in STANDARD_SLOT_COMPAT.get(t, ()):
            return True
    return False


def _float_text(text):
    if text is None:
        return None
    try:
        return float(str(text).strip())
    except (ValueError, TypeError):
        return None


def _weapon_base_buffs(item_node, wanted):
    """§15.2 — extract weapon combat properties as ordinary `buffs` entries.

    `wanted` maps canonical lowercase stat name -> the user's own spelling (so
    the emitted stat key matches the PriorityEntry exactly). Values are emitted
    only when the source element is present and parses; Rune Arms (which have
    no crit profile) correctly emit nothing rather than a fabricated default.
    """
    out = []
    if not wanted:
        return out

    wd = _float_text(item_node.findtext('WeaponDamage'))

    dice_ev = None
    dice_node = item_node.find('BaseDice')
    if dice_node is not None:
        number = _float_text(dice_node.findtext('Number'))
        sides = _float_text(dice_node.findtext('Sides'))
        if number is not None and sides is not None:
            # §15.3 — collapse the dice to expected value. Number and Sides are
            # individually meaningless as priorities (1d12 EV 6.5 would beat
            # 2d6 EV 7.0 on "sides" alone).
            dice_ev = number * (sides + 1.0) / 2.0

    crit_mult = _float_text(item_node.findtext('CriticalMultiplier'))
    crit_range = _float_text(item_node.findtext('CriticalThreatRange'))

    emitted = [
        (WEAPON_STAT_DAMAGE, wd),
        (WEAPON_STAT_DICE, dice_ev),
        (WEAPON_STAT_CRIT_MULT, crit_mult),
        (WEAPON_STAT_CRIT_RANGE, crit_range),
        # Composite: the two factors multiply, so neither ranks weapons alone.
        (WEAPON_STAT_COMPOSITE, (wd * dice_ev) if (wd is not None and dice_ev is not None) else None),
    ]

    for canonical, value in emitted:
        if value is None:
            continue
        user_name = wanted.get(canonical)
        if not user_name:
            continue
        out.append((user_name, WEAPON_BASE_BONUS_TYPE, float(value)))
    return out


ITEM_SLOT_TAGS = ['Helmet', 'Necklace', 'Trinket', 'Cloak', 'Belt', 'Ring',
                  'Gloves', 'Boots', 'Bracers', 'Armor', 'Goggles',
                  'Weapon1', 'Weapon2']


def wanted_weapon_stats_for(priorities):
    """§15.2 — only emit weapon-property buffs the user actually asked for;
    unused weapon-property stats add zero variables to the model."""
    wanted = {}
    for p in priorities or []:
        base = strip_cap_suffix(p)
        low = base.lower()
        if low in WEAPON_BASE_STATS:
            wanted[low] = base
    return wanted


def _raw_stat_name(b_type, b_item):
    """Catalog name for a buff `normalize_stat_name` did not match to a priority.

    `"<Item> <Type>"`, lowercased — so `<Item>Force</Item><Type>SpellPower</Type>`
    becomes "force spellpower", which is how a priority spells it.

    It is NOT universally the priority spelling, and must not be sold as such:
    `<Item>Intelligence</Item><Type>AbilityBonus</Type>` yields "intelligence
    abilitybonus" where a priority says "Intelligence". Acceptable because these
    names key the CATALOG's stat dimension, where the natural key is
    (raw_type, raw_target) anyway — priority spelling stays the job of
    normalize_stat_name at query time.

    Only reachable via keep_unmatched=True.
    """
    parts = [(b_item or '').strip(), (b_type or '').strip()]
    return ' '.join(p for p in parts if p).lower() or None


def _item_slots_from_node(item_node):
    """The slots this item can occupy, straight from the XML."""
    slots = []
    slots_node = item_node.find('EquipmentSlot') or item_node.find('Slots')
    if slots_node is not None:
        for child in slots_node:
            if child.tag in ITEM_SLOT_TAGS:
                slots.append(child.tag)
    return slots


def _item_provenance(item_node, name, quests_lookup, raid_names,
                     raid_all_drop_locations, raid_memo, force_raid_names=None):
    """(drop_location, pack, is_raid). Needed by BOTH the pack-exclusion
    candidacy check and the emitted item, so it is computed once and shared."""
    drop_location = item_node.findtext('DropLocation') or ""
    item_is_raid = False
    item_pack = None

    if quests_lookup:
        for quest_name, quest_info in quests_lookup.items():
            if quest_name in drop_location:
                item_pack = quest_info.get('AdventurePack')
                break
        # docs/RAID_DETECTION_SPEC.md — direct match (quest name in this
        # item's own DropLocation) OR any upgrade/crafting ingredient
        # (transitively) traces back to a raid. Replaces the old
        # direct-match-only check; a direct match is still the common case and
        # resolves immediately inside _resolve_is_raid.
        item_is_raid = _resolve_is_raid(
            name, drop_location, raid_names, raid_all_drop_locations, raid_memo,
            force_raid_names=force_raid_names)
    elif "raid" in drop_location.lower():
        # No Quests.xml-derived raid list available at all (e.g. a caller that
        # doesn't pass quests_lookup) — fall back to the old crude substring
        # heuristic rather than reporting every item as non-raid.
        item_is_raid = True

    return drop_location, item_pack, item_is_raid


def _item_buffs_from_node(item_node, priorities, wanted_weapon_stats,
                          keep_unmatched=False, with_raw=False):
    """Every buff this item grants. No candidacy, no restrictions.

    `keep_unmatched` is what the ETL needs: report every stat the item provides,
    including ones no priority claims, instead of dropping them. It defaults to
    False so the search's output — and therefore the Phase 1 purity snapshot —
    is bit-for-bit what it always was.

    `with_raw`, independently: when True, each tuple gains a 4th element
    `(raw_type, raw_target)` — the untouched `<Type>`/`<Item>` pair, before
    normalize_stat_name or _raw_stat_name ever see it. This is what the ETL's
    stat dimension keys on (docs/0.5.0/01_CATALOG_AND_APP_SCHEMA.md §5.1's
    `stat` table is built from the true pair, not from a display string).
    Defaults to False so every existing 3-tuple caller — the search and the
    Phase 1 snapshot — is completely unaffected; this only ever widens a tuple
    that keep_unmatched=True already changed the meaning of.
    """
    buffs = []
    for buff_node in item_node.findall('Buff'):
        b_type = buff_node.findtext('Type')
        b_item = buff_node.findtext('Item')
        b_desc = buff_node.findtext('Description1')
        b_val = buff_node.findtext('Value1')
        b_val2 = buff_node.findtext('Value2')
        b_bonus = buff_node.findtext('BonusType')
        if not b_bonus and b_type and ('lore' in b_type.lower() or 'power of' in b_type.lower() or 'powerofthe' in b_type.lower()):
            b_bonus = 'Equipment'

        canon_bonus = _canonical_bonus_type(b_bonus)
        if b_val and canon_bonus:
            try:
                val = float(b_val)
                if keep_unmatched:
                    stat = normalize_stat_name(b_type, b_item, b_desc, priorities, bonus_type=canon_bonus)
                    if not stat:
                        stat = _raw_stat_name(b_type, b_item)
                    if stat:
                        entry = (stat, canon_bonus, val)
                        buffs.append(entry + ((b_type, b_item),) if with_raw else entry)
                else:
                    for stat in normalize_all_stat_names(b_type, b_item, b_desc, priorities, bonus_type=canon_bonus):
                        entry = (stat, canon_bonus, val)
                        buffs.append(entry + ((b_type, b_item),) if with_raw else entry)
            except ValueError:
                pass

        if b_val2 and canon_bonus and b_type:
            v2_spec = VALUE2_BUFF_MAP.get(b_type.strip().lower())
            if v2_spec:
                v2_type, v2_item = v2_spec
                try:
                    val2 = float(b_val2)
                    if keep_unmatched:
                        stat2 = normalize_stat_name(v2_type, v2_item, '', priorities, bonus_type=canon_bonus) or _raw_stat_name(v2_type, v2_item)
                        if stat2:
                            entry2 = (stat2, canon_bonus, val2)
                            buffs.append(entry2 + ((v2_type, v2_item),) if with_raw else entry2)
                    else:
                        for stat2 in normalize_all_stat_names(v2_type, v2_item, '', priorities, bonus_type=canon_bonus):
                            entry2 = (stat2, canon_bonus, val2)
                            buffs.append(entry2 + ((v2_type, v2_item),) if with_raw else entry2)
                except ValueError:
                    pass

        if not b_val and b_type:
            fixed_defs = FIXED_NAMED_BUFF_EFFECTS.get(b_type.strip().lower())
            if fixed_defs:
                for f_type, f_item, f_bonus, f_val in fixed_defs:
                    canon_f_bonus = _canonical_bonus_type(f_bonus)
                    if keep_unmatched:
                        stat = normalize_stat_name(f_type, f_item, b_desc, priorities, bonus_type=canon_f_bonus) or _raw_stat_name(f_type, f_item)
                        if stat:
                            entry = (stat, canon_f_bonus, f_val)
                            buffs.append(entry + ((f_type, f_item),) if with_raw else entry)
                    else:
                        for stat in normalize_all_stat_names(f_type, f_item, b_desc, priorities, bonus_type=canon_f_bonus):
                            entry = (stat, canon_f_bonus, f_val)
                            buffs.append(entry + ((f_type, f_item),) if with_raw else entry)
                continue

        if (not b_val or not b_bonus) and not b_bonus and _is_proc_presence_flag_type(b_type):
            # Shape A (docs/PROC_EFFECTS_EXPANSION_SPEC.md) — a whitelisted
            # proc buff missing BonusType (most have no Value1 either; a few
            # like Tendon Slice carry one that isn't a comparable magnitude).
            # Matched via _proc_priority_match, not the `stat` computed above —
            # several real proc names ("Legendary Affirmation", "Legendary
            # Negation", ...) start with a word normalize_stat_name's
            # bonus-type-prefix splitting would otherwise misinterpret.
            # Presence-only: see PROC_BONUS_TYPE.
            proc_stat = _proc_priority_match(b_type, priorities)
            if proc_stat:
                entry = (proc_stat, PROC_BONUS_TYPE, 1.0)
                buffs.append(entry + ((b_type, None),) if with_raw else entry)
            elif keep_unmatched:
                entry = (b_type, PROC_BONUS_TYPE, 1.0)
                buffs.append(entry + ((b_type, None),) if with_raw else entry)

    # §15.2 — weapon combat properties are direct children of <Item>, not
    # <Buff> elements, but they land in the same `buffs` list so sources / z /
    # UB_s / n_s / goals / reconciliation are unchanged.
    #
    # Deliberately NOT widened by keep_unmatched: `wanted_weapon_stats` is a
    # priority-driven projection of a fixed vocabulary, not a match/no-match
    # filter over catalog data. The ETL passes the full vocabulary instead.
    try:
        weapon_buffs = _weapon_base_buffs(item_node, wanted_weapon_stats)
        if with_raw:
            # Weapon base stats have no <Type>/<Item> pair of their own — the
            # stat name IS the raw identity here (WEAPON_STAT_* constants).
            weapon_buffs = [(s, bt, v, (s, None)) for (s, bt, v) in weapon_buffs]
        buffs.extend(weapon_buffs)
    except ValueError:
        pass

    return buffs


def _item_from_node(item_node, item_file, slots, priorities, wanted_weapon_stats,
                    provenance, keep_unmatched=False, with_raw=False):
    """What does this item GRANT? No filtering, no restrictions.

    `slots` is supplied by the caller because candidacy does not merely accept
    or reject an item — the search NARROWS an item's slot list (a khopesh whose
    type is disallowed in Weapon2 keeps Weapon1). The ETL passes the raw list
    from _item_slots_from_node.
    """
    name = item_node.findtext('Name') or 'Unknown'
    ml_node = item_node.find('MinLevel')
    ml = int(ml_node.text) if ml_node is not None and ml_node.text else 0
    weapon_type = item_node.findtext('Weapon')
    drop_location, item_pack, item_is_raid = provenance

    sets = []
    for set_node in item_node.findall('.//SetBonus'):
        if set_node.text:
            sets.append(set_node.text.strip())

    augments = []
    for aug_node in item_node.findall('.//ItemAugment'):
        a_type = aug_node.findtext('Type')
        if a_type:
            augments.append(a_type.strip())

    # docs/HARD_REQUIRED_SLOTS_SPEC.md §1 — only meaningful for weapons;
    # None/False for everything else, which is exactly what an unclassified
    # weapon_type (e.g. Throwing Axe) also gets, so callers don't need to
    # special-case "not a weapon" vs "a weapon type we deliberately don't
    # classify".
    damage_type = WEAPON_DAMAGE_TYPES.get((weapon_type or '').lower())
    craftable_family = bool(weapon_type) and _is_craftable_family_weapon(
        name, drop_location)

    return {
        'name': name,
        'file': os.path.basename(item_file),
        'slots': slots,
        'buffs': _item_buffs_from_node(item_node, priorities, wanted_weapon_stats,
                                       keep_unmatched=keep_unmatched,
                                       with_raw=with_raw),
        'sets': sets,
        'augments': augments,
        'minor': item_node.find('MinorArtifact') is not None,
        'is_raid': item_is_raid,
        'pack': item_pack,
        'ml': ml,
        'weapon_type': weapon_type,
        'damage_type': damage_type,
        'craftable_family': craftable_family,
    }


def parse_sets(base_dir, priorities):
    set_bonuses = {}
    try:
        tree = ET.parse(os.path.join(base_dir, 'SetBonuses.xml'))
        for set_node in tree.findall('.//SetBonus'):
            name = set_node.findtext('Type')
            if not name: continue

            if name not in set_bonuses:
                set_bonuses[name] = {}

            for buff_node in set_node.findall('Buff'):
                count = buff_node.findtext('EquippedCount')
                if not count: continue
                count = int(count)

                if count not in set_bonuses[name]:
                    set_bonuses[name][count] = []

                for effect_node in buff_node.findall('Effect'):
                    b_types = [t.text for t in effect_node.findall('Type') if t.text]
                    b_bonus = effect_node.findtext('Bonus')
                    b_items = [it.text for it in effect_node.findall('Item') if it.text] or [None]
                    amt_node = effect_node.find('Amount')
                    b_val = amt_node.text if amt_node is not None else None

                    if b_val and b_bonus:
                        canon_bonus = _canonical_bonus_type(b_bonus)
                        try:
                            val = float(b_val)
                            for t in b_types:
                                for b_item in b_items:
                                    for stat in normalize_all_stat_names(t, b_item, "", priorities, bonus_type=canon_bonus):
                                        set_bonuses[name][count].append((stat, canon_bonus, val))
                        except ValueError:
                            pass
    except Exception:
        pass
    return set_bonuses


def _effect_buffs_from_node(effect_node, priorities, keep_unmatched=False,
                            with_raw=False):
    """Buffs from one `<Effect>`. Shared by augments, filigrees and filigree set
    tiers — all three read the same shape (`<Type>+ <Bonus> <Item> <Amount>`),
    and before the Phase 1 split each carried its own copy of this loop.

    `<Type>` repeats: one effect can grant the same amount to several stats.

    `with_raw` — see `_item_buffs_from_node`'s docstring; same contract, same
    default. Each `<Type>` repeat gets its own `(raw_type, raw_target)` pair,
    since each is genuinely a distinct stat identity sharing one amount.
    """
    b_types = [t.text for t in effect_node.findall('Type') if t.text]
    b_bonus = effect_node.findtext('Bonus')
    b_items = [it.text for it in effect_node.findall('Item') if it.text] or [None]
    amt_node = effect_node.find('Amount')
    b_val = amt_node.text if amt_node is not None else None

    out = []
    if b_val and b_bonus:
        canon_bonus = _canonical_bonus_type(b_bonus)
        try:
            val = float(b_val)
        except ValueError:
            return out
        for t in b_types:
            for b_item in b_items:
                if keep_unmatched:
                    stat = normalize_stat_name(t, b_item, "", priorities, bonus_type=canon_bonus) or _raw_stat_name(t, b_item)
                    if stat:
                        entry = (stat, canon_bonus, val)
                        out.append(entry + ((t, b_item),) if with_raw else entry)
                else:
                    for stat in normalize_all_stat_names(t, b_item, "", priorities, bonus_type=canon_bonus):
                        entry = (stat, canon_bonus, val)
                        out.append(entry + ((t, b_item),) if with_raw else entry)
    return out


def _augment_from_node(aug_node, priorities, keep_unmatched=False, with_raw=False):
    """What does this augment GRANT? No candidacy, no restrictions.

    Returns None when the node is not a usable augment at all (no `<Type>`) —
    a data-shape check, not a search restriction.
    """
    types = [t.text.strip() for t in aug_node.findall('Type') if t.text and t.text.strip()]
    if not types:
        return None
    a_type = types[0]

    name = aug_node.findtext('Name') or 'Unknown'

    buffs = []
    for effect_node in aug_node.findall('Effect'):
        buffs.extend(_effect_buffs_from_node(effect_node, priorities,
                                             keep_unmatched=keep_unmatched,
                                             with_raw=with_raw))

    # Shape B (docs/PROC_EFFECTS_EXPANSION_SPEC.md) — a small, confirmed-real
    # whitelist of augments whose own effect data is entirely empty
    # (DDOBuilderV2 marks these "(Undocumented: Grants <Name>)"); the augment's
    # Name is the only signal. Only fires when the loop above found zero buffs —
    # an augment with both real effects AND a whitelisted name (shouldn't
    # happen, but stay conservative) keeps its real buffs untouched. Matched via
    # _proc_priority_match, not normalize_stat_name — several whitelisted names
    # ("Legendary Affirmation", "Legendary Ash", ...) start with a word
    # normalize_stat_name's bonus-type-prefix splitting would otherwise
    # misinterpret (see that helper's docstring).
    name_lower = name.strip().lower()
    if not buffs and name_lower in PROC_ZERO_EFFECT_AUGMENT_NAMES:
        proc_stat = _proc_priority_match(name, priorities)
        if proc_stat:
            entry = (proc_stat, PROC_BONUS_TYPE, 1.0)
            buffs.append(entry + ((name, None),) if with_raw else entry)
        elif keep_unmatched:
            entry = (name, PROC_BONUS_TYPE, 1.0)
            buffs.append(entry + ((name, None),) if with_raw else entry)

    # Aliased augments: the augment's name differs from the proc it grants
    # (e.g. Meltfang -> Alchemical Earth Attunement). Match the alias's proc
    # name against priorities, not the augment's own name.
    alias_proc = PROC_AUGMENT_ALIASES.get(name_lower)
    if alias_proc:
        proc_stat = _proc_priority_match(alias_proc, priorities)
        if proc_stat:
            entry = (proc_stat, PROC_BONUS_TYPE, 1.0)
            buffs.append(entry + ((alias_proc, None),) if with_raw else entry)
        elif keep_unmatched:
            entry = (alias_proc, PROC_BONUS_TYPE, 1.0)
            buffs.append(entry + ((alias_proc, None),) if with_raw else entry)

    return {'name': name, 'type': a_type, 'types': types, 'buffs': buffs}


def _filigree_from_node(f_node, priorities, keep_unmatched=False, with_raw=False, include_rare=True):
    """What does this filigree GRANT? No candidacy, no restrictions."""
    name = f_node.findtext('Name') or 'Unknown'

    buffs = []
    for effect_node in f_node.findall('Effect'):
        is_rare = effect_node.find('Rare') is not None
        if is_rare and not include_rare:
            continue
        extracted = _effect_buffs_from_node(
            effect_node, priorities, keep_unmatched=keep_unmatched, with_raw=with_raw)
        if with_raw:
            buffs.extend(entry + (is_rare,) for entry in extracted)
        else:
            buffs.extend(extracted)

    all_sets = [s.text.strip() for s in f_node.findall('SetBonus') if s.text and s.text.strip()]
    return {
        'name': name,
        'base_name': name.split(':')[0].strip() if ':' in name else name,
        'set': all_sets[0] if all_sets else None,
        'sets': all_sets,
        'buffs': buffs,
    }
