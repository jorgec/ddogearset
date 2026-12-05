"""Item provenance and weapon classification: where an item comes from, whether
it is raid-sourced, and what family/damage type a weapon belongs to.

Part of `python/rules/`: no pulp, no search restrictions. Note the distinction
that keeps it here — this module answers *"what IS this item?"*. Deciding
whether a raid item may be USED (the raid cap) or whether its adventure pack is
excluded is candidacy, and stays in `optimizer.parse_items`.

Raid detection is transitive: an item counts as raid-sourced if its own
DropLocation names a raid, or if any upgrade/crafting ingredient traces back to
one. See docs/RAID_DETECTION_SPEC.md.

This module also feeds the ETL's Transform stage: RAID_UPGRADE_TIER_PREFIXES and
_RAID_VERSION_OF_RE are the entity-resolution rules that turn "Epic X" /
"Legendary X" pairs into item_family + item_upgrade edges
(docs/0.5.0/00_ETL_START_HERE.md §6, "clean derivation").
"""

import functools
import glob
import json
import os
import re
import xml.etree.ElementTree as ET


# ---------------------------------------------------------------------------
# §16 — hard-required Weapon1/Weapon2 slots (docs/HARD_REQUIRED_SLOTS_SPEC.md)
# ---------------------------------------------------------------------------

# Authoritative source: DDOBuilderV2/Output/DataFiles/WeaponGroupings.xml's
# Slashing/Bludgeoning/Piercing <WeaponGroup> entries, taken verbatim — NOT
# derived from <DRBypass> (that reflects what DR a weapon bypasses, which is
# not the same thing as its own damage type; many items grant bonus bypass
# types unrelated to their base) and NOT from <Description> text (only 5
# items in the whole corpus mention a damage type there — far too sparse).
# Throwing Axe/Dagger/Hammer are real melee-usable weapon types in the corpus
# but appear in none of the three WeaponGroupings.xml groups (DDOBuilderV2
# treats them as thrown/ranged only) — deliberately excluded here rather than
# guessed at, per explicit instruction during the spec review.
_SLASHING_WEAPONS = ('Bastard Sword', 'Battle Axe', 'Dwarven Axe', 'Falchion',
                     'Great Axe', 'Great Sword', 'Hand Axe', 'Kama', 'Khopesh',
                     'Kukri', 'Longsword', 'Scimitar', 'Shortsword', 'Shuriken', 'Sickle')


_BLUDGEONING_WEAPONS = ('Club', 'Great Club', 'Handwraps', 'Heavy Mace', 'Light Hammer',
                        'Light Mace', 'Maul', 'Morningstar', 'Quarterstaff', 'Unarmed',
                        'Warhammer')


_PIERCING_WEAPONS = ('Dagger', 'Dart', 'Heavy Pick', 'Light Pick', 'Rapier')


WEAPON_DAMAGE_TYPES = {
    **{w.lower(): 'Slashing' for w in _SLASHING_WEAPONS},
    **{w.lower(): 'Bludgeoning' for w in _BLUDGEONING_WEAPONS},
    **{w.lower(): 'Piercing' for w in _PIERCING_WEAPONS},
}



# Same authoritative source, "One Handed" <WeaponGroup> — used to identify a
# "caster stick" (any one-handed weapon; the term does NOT mean literally a
# Quarterstaff, which is two-handed and its own separate caster weapon_style
# option — see docs/HARD_REQUIRED_SLOTS_SPEC.md §4).
ONE_HANDED_WEAPON_TYPES = frozenset(w.lower() for w in (
    'Bastard Sword', 'Battle Axe', 'Club', 'Dagger', 'Dwarven Axe', 'Hand Axe',
    'Heavy Mace', 'Heavy Pick', 'Kama', 'Khopesh', 'Kukri', 'Light Hammer',
    'Light Mace', 'Light Pick', 'Longsword', 'Morningstar', 'Rapier',
    'Scimitar', 'Shortsword', 'Sickle', 'Warhammer',
))



# The six weapon "families" known for carrying multiple worthwhile craftable
# augment slots (redefined during spec review — this is NOT about augment-
# slot-TYPE families like Cannith Prefix/Suffix/Extra, it's specific weapon
# sources). Dinosaur Bone / Undying Age / Legendary Green Steel / Defiled
# Reliquary are reliably name-substring-identifiable (verified against the
# real corpus — note it's "Green Steel", two words, not "Greensteel"; Defiled
# Reliquary's own DropLocation text says "Unholy Defiler of the Hidden Hand,
# defiled version of ...", NOT "Defiled Reliquary", so name is the only
# reliable signal for it too — added per docs/CASTER_WEAPON_SELECTION_SPEC.md
# after confirming "Calamitous" weapons, also proposed as a family, already
# ARE the Viktranium family below: Legendary Calamitous Warhammer's own
# DropLocation literally starts with "Viktranium Experiment crafting").
# Viktranium Experiment crafting and Den of Vipers have no reliable name
# pattern and are identified via DropLocation text instead.
CRAFTABLE_FAMILY_NAME_SUBSTRINGS = ('dinosaur bone', 'undying age', 'green steel', 'defiled reliquary')


CRAFTABLE_FAMILY_DROPLOCATION_SUBSTRINGS = ('viktranium', 'den of vipers')


def _is_craftable_family_weapon(name, drop_location):
    name_l = (name or '').lower()
    if any(s in name_l for s in CRAFTABLE_FAMILY_NAME_SUBSTRINGS):
        return True
    drop_l = (drop_location or '').lower()
    return any(s in drop_l for s in CRAFTABLE_FAMILY_DROPLOCATION_SUBSTRINGS)


def weapon_types_for_damage_type(damage_type):
    """The set of lowercase weapon_type strings classified under a given
    damage type (Slashing/Piercing/Bludgeoning) — solver.py's bridge from a
    user-facing damage-type choice to create_model's weapon1_eligible_types."""
    dt = (damage_type or '').strip().lower()
    return {w for w, d in WEAPON_DAMAGE_TYPES.items() if d.lower() == dt}



# --- Raid detection (docs/RAID_DETECTION_SPEC.md) --------------------------
#
# Confirmed real tier-quality prefixes that share a base item's exact name
# once stripped (verified against the corpus: 1702/1796 "Legendary "-prefixed
# items, 524/648 "Epic ", 14/28 "Perfected ", 7/8 "Mythic ", 1/1 "Elite " —
# "Ancient " was tested and dropped, 0/12 real matches, not a real
# tier-upgrade prefix in this data). Order doesn't matter — every prefix is
# tried independently.
RAID_UPGRADE_TIER_PREFIXES = ('Epic ', 'Legendary ', 'Mythic ', 'Perfected ', 'Elite ')



# "<Tier> version of <Name>[ and <Name2>][, ...]" — 605 confirmed real
# occurrences, always naming one or more ingredient items by their exact name
# (e.g. "Epic version of Torc of Prince Raiyum-de II", "Cauldron of Sora
# Katra, Upgraded version of Blade of Fury and Hooked Blade").
_RAID_VERSION_OF_RE = re.compile(r'(?:upgraded )?version of\s+(.+)', re.IGNORECASE)



# Scoping keywords for the looser ingredient-name cross-reference (needed for
# catalyst-crafted items like "Perfected Longsword of the Weapon Master",
# whose real ingredient — "Drow Longsword of the Weapon Master" — isn't
# reachable by tier-prefix stripping OR "version of" phrasing). Deliberately
# scoped to crafting-flavored DropLocation text rather than run on every
# item: bounds the O(items-with-keyword × corpus-size) cost (measured ~3s
# one-time for the full real corpus) and the false-positive surface from
# short/generic names appearing incidentally inside unrelated text.
_RAID_CRAFTING_KEYWORDS = ('turn in', 'catalyst', 'crafting')



# A candidate ingredient name shorter than this is more likely to
# false-positive-match as a substring of unrelated text than to be a genuine
# ingredient reference.
_RAID_MIN_INGREDIENT_NAME_LEN = 8


@functools.lru_cache(maxsize=4)
def _all_item_name_drop_locations(base_dir):
    """Lightweight Name -> DropLocation index across every item in the
    corpus, completely unfiltered by ML/pack/armor/etc. Needed because an
    upgrade chain's *base* item (e.g. a Heroic-tier raid item) is often well
    under today's endgame ML search floor and would otherwise never appear
    in the filtered candidate pool `is_raid` resolution needs to walk back
    through. Cached per base_dir — this project only ever solves against one
    base_dir per process, so the cache is effectively "compute once per
    solver invocation," not a source of staleness risk."""
    out = {}
    for item_file in glob.glob(os.path.join(base_dir, 'Items', '*.item')):
        try:
            tree = ET.parse(item_file)
            for item_node in tree.findall('.//Item'):
                name = item_node.findtext('Name')
                if name:
                    out[name] = item_node.findtext('DropLocation') or ''
        except Exception:
            pass
    return out


def _raid_ingredient_names(name, drop_location, all_names):
    """The set of other item names this item's raid status should be
    inherited from, per docs/RAID_DETECTION_SPEC.md's two-signal design.
    `all_names` is the full corpus name set, for cross-referencing."""
    found = set()
    dl = drop_location or ''

    # Signal A — "<Tier> version of <Name>[ and <Name2>]" phrasing.
    m = _RAID_VERSION_OF_RE.search(dl)
    if m:
        tail = re.sub(r'\s*\([^)]*\)\s*$', '', m.group(1)).strip()
        for part in re.split(r'\s+and\s+|\s*\+\s*', tail):
            part = part.strip().rstrip('.')
            if part in all_names:
                found.add(part)

    # Signal A (cont.) — looser ingredient cross-reference for catalyst-
    # crafted items whose ingredient name doesn't follow "version of"
    # phrasing at all. Scoped to crafting-flavored DropLocation text only.
    dl_lower = dl.lower()
    if any(kw in dl_lower for kw in _RAID_CRAFTING_KEYWORDS):
        for candidate in all_names:
            if (candidate != name
                    and len(candidate) >= _RAID_MIN_INGREDIENT_NAME_LEN
                    and candidate in dl):
                found.add(candidate)

    # Signal B — tier-prefix name stripping (catches e.g. "Perfected X"
    # items whose DropLocation is a generic catalyst turn-in with no textual
    # link to "X" at all).
    for prefix in RAID_UPGRADE_TIER_PREFIXES:
        if name and name.startswith(prefix):
            remainder = name[len(prefix):]
            if remainder in all_names:
                found.add(remainder)

    found.discard(name)
    return found


# Raid-ingredient crafting stations/materials whose outputs are not directly
# tagged with a quest in Quests.xml (or whose DropLocation only names the
# crafting station rather than the raid quest itself).
_RAID_CRAFTING_STATION_RE = re.compile(
    r'ritual\s+table|barrier\s+fragments?|'
    r'altar\s+of\s+fecundity|green\s+steel|'
    r'magma\s+forge|thunder-forged|'
    r'schism\s+shard|'
    r'nebula\s+fragment|^lahar,',
    re.IGNORECASE,
)


def _resolve_is_raid(name, drop_location, raid_names, all_drop_locations, memo,
                     force_raid_names=None):
    """Memoized graph walk: True if `name` is sourced from a real raid
    (`drop_location` names a raid directly or a raid-ingredient crafting
    station) OR any of its upgrade/crafting ingredients (transitively) are.
    `memo` also doubles as a cycle guard — seeded False before recursing."""
    if name in memo:
        return memo[name]
    memo[name] = False

    if force_raid_names and name in force_raid_names:
        memo[name] = True
        return True

    dl = drop_location or ''
    if any(rn in dl for rn in raid_names) or _RAID_CRAFTING_STATION_RE.search(dl):
        memo[name] = True
        return True

    all_names = all_drop_locations.keys()
    for ingredient_name in _raid_ingredient_names(name, dl, all_names):
        ingredient_dl = all_drop_locations.get(ingredient_name, '')
        if _resolve_is_raid(ingredient_name, ingredient_dl, raid_names,
                            all_drop_locations, memo, force_raid_names):
            memo[name] = True
            return True

    return False


# --- Pack closure (transitive pack requirements) ---------------------------
#
# Same ingredient signals as raid detection, same graph walk — the only
# difference is what we're collecting: packs instead of raid-ness.
#
# One refinement over raid detection: tier-prefix edges ("Legendary X" → "X")
# are only accepted when the item's own DropLocation contains crafting/upgrade
# wording. Without that guard, items that drop directly from an end chest
# (e.g. "Legendary Lucid Dreams" from Legendary Lord of Blades) would
# incorrectly inherit a pack requirement from their heroic namesake. This is
# the only known false-positive pattern — see the inference report.

_TIER_PREFIX_CORROBORATION_KW = ('turn in', 'catalyst', 'crafting', 'version of', 'upgrade')


def _corroborated_ingredient_names(name, drop_location, all_names):
    """Like _raid_ingredient_names, but tier-prefix edges require
    corroborating crafting wording in the drop location."""
    found = set()
    dl = drop_location or ''

    m = _RAID_VERSION_OF_RE.search(dl)
    if m:
        tail = re.sub(r'\s*\([^)]*\)\s*$', '', m.group(1)).strip()
        for part in re.split(r'\s+and\s+|\s*\+\s*', tail):
            part = part.strip().rstrip('.')
            if part in all_names:
                found.add(part)

    dl_lower = dl.lower()
    if any(kw in dl_lower for kw in _RAID_CRAFTING_KEYWORDS):
        for candidate in all_names:
            if (candidate != name
                    and len(candidate) >= _RAID_MIN_INGREDIENT_NAME_LEN
                    and candidate in dl):
                found.add(candidate)

    has_crafting_wording = any(kw in dl_lower for kw in _TIER_PREFIX_CORROBORATION_KW)
    if has_crafting_wording:
        for prefix in RAID_UPGRADE_TIER_PREFIXES:
            if name and name.startswith(prefix):
                remainder = name[len(prefix):]
                if remainder in all_names:
                    found.add(remainder)

    found.discard(name)
    return found


def _resolve_pack_closure(name, drop_location, all_drop_locations, pack_lookup, memo):
    """The set of adventure-pack names this item transitively requires.

    `pack_lookup` maps item name → pack name (or None). `all_drop_locations`
    maps item name → drop location text. `memo` caches results and guards
    against cycles."""
    if name in memo:
        return memo[name]
    memo[name] = set()

    packs = set()
    own_pack = pack_lookup.get(name)
    if own_pack:
        packs.add(own_pack)

    all_names = all_drop_locations.keys()
    dl = drop_location or ''
    for ingredient in _corroborated_ingredient_names(name, dl, all_names):
        ingredient_dl = all_drop_locations.get(ingredient, '')
        packs |= _resolve_pack_closure(
            ingredient, ingredient_dl, all_drop_locations, pack_lookup, memo)

    memo[name] = packs
    return packs


# --- Rare drops & raid/rare augment provenance ------------------------------

_WILDERNESS_RARE_RE = re.compile(
    r'rare\s+encounters?|any\s+of\s+the\s+rares|red-?named\s+rare|'
    r'rare\s+monsters?|rare\s+mobs?|rare\s+spawns?',
    re.IGNORECASE,
)

_TRUE_RARE_DROP_RE = re.compile(
    r'\(\s*rare\s*\)|rare\s+drop|rare\s+loot|rarely\s+drops?',
    re.IGNORECASE,
)

_CATALYST_CRAFTING_RE = re.compile(
    r'catalyst\s+crafting|strange\s+catalyst\s+forge',
    re.IGNORECASE,
)

_NEBULA_FRAGMENT_RE = re.compile(
    r'nebula\s+fragment|^lahar,',
    re.IGNORECASE,
)

_SUN_MOON_TIER_SUFFIX_RE = re.compile(r'\s*\((?:Heroic|Epic|Legendary)\)\s*$', re.IGNORECASE)

_DINO_RAID_AUG_COLOURS = frozenset({
    'IoD: Weapon: Horn Slot',
    'IoD: Accessory: Horn Slot',
    'IoD: Accessory: Artifact Horn Slot',
    'IoD: Set Bonus Slot',
})

_LEGACY_RAID_AUG_COLOURS = frozenset({
    'Accessory Subjugation',
    'Accessory Invasion',
    'Accessory Devastation',
    'Accessory Aspect I',
    'Accessory Aspect II',
    'Weapon Subjugation',
    'Weapon Invasion',
    'Weapon Devastation',
    'Weapon Aspect',
})

_LEGACY_RAID_AUG_PREFIXES = (
    'Greensteel ',
    'Thunderforged ',
    'Alchemical ',
    'Legendary Alchemical ',
)


def load_rarity_overrides(path=None):
    """Load `etl/rarity_overrides.json` if present, returning normalized sets."""
    if path is None:
        default = os.path.join(
            os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))),
            'etl', 'rarity_overrides.json',
        )
        path = default
    empty = {
        'items': {'force_rare': set(), 'force_not_rare': set(), 'force_raid': set()},
        'augments': {'force_rare': [], 'force_not_rare': [], 'force_raid': [], 'force_memento': []},
    }
    if not path or not os.path.exists(path):
        return empty
    with open(path, 'r', encoding='utf-8') as f:
        raw = json.load(f) or {}
    it_raw = raw.get('items') or {}
    aug_raw = raw.get('augments') or {}

    def _item_names(entries):
        return {e['name'] if isinstance(e, dict) else str(e) for e in (entries or []) if e}

    return {
        'items': {
            'force_rare': _item_names(it_raw.get('force_rare')),
            'force_not_rare': _item_names(it_raw.get('force_not_rare')),
            'force_raid': _item_names(it_raw.get('force_raid')),
        },
        'augments': {
            'force_rare': list(aug_raw.get('force_rare') or []),
            'force_not_rare': list(aug_raw.get('force_not_rare') or []),
            'force_raid': list(aug_raw.get('force_raid') or []),
            'force_memento': list(aug_raw.get('force_memento') or []),
        },
    }


def resolve_item_rarity(name, drop_location, all_drop_locations, memo, overrides=None):
    """Return `(is_rare, rare_source)` for an item.

    Excludes ordinary wilderness rare-encounter chests and raid mementos.
    Propagates `is_rare` transitively from rare crafting base items
    (e.g. Undying Age -> Golden Age).
    """
    if name in memo:
        return memo[name]
    memo[name] = (False, None)

    it_ov = (overrides or {}).get('items') or {}
    if name in (it_ov.get('force_not_rare') or ()):
        return (False, None)
    if name in (it_ov.get('force_rare') or ()):
        memo[name] = (True, 'override')
        return memo[name]

    dl = drop_location or ''
    if not _WILDERNESS_RARE_RE.search(dl) and _TRUE_RARE_DROP_RE.search(dl):
        memo[name] = (True, 'rare_drop')
        return memo[name]

    if _CATALYST_CRAFTING_RE.search(dl):
        memo[name] = (True, 'catalyst_crafting')
        return memo[name]

    if _NEBULA_FRAGMENT_RE.search(dl):
        memo[name] = (True, 'nebula_fragment')
        return memo[name]

    all_names = all_drop_locations.keys()
    for ingredient_name in _corroborated_ingredient_names(name, dl, all_names):
        ingredient_dl = all_drop_locations.get(ingredient_name, '')
        ing_rare, _ = resolve_item_rarity(
            ingredient_name, ingredient_dl, all_drop_locations, memo, overrides)
        if ing_rare:
            memo[name] = (True, 'rare_ingredient')
            return memo[name]

    return (False, None)


def _augment_override_matches(entry, name, colour):
    if isinstance(entry, str):
        return entry == name
    if not isinstance(entry, dict):
        return False
    if entry.get('name') != name:
        return False
    c = entry.get('colour')
    return c is None or c == colour


def resolve_all_augment_provenance(augments, overrides=None):
    """Compute `(is_rare, is_raid, rare_source)` keyed by `(name, colour)`.

    `augments` is an iterable of objects/dicts with `name`, `type` (or `colour`),
    `min_level`, and `description` (or `raw_xml`).
    """
    results = {}
    rare_sun_moon_bases = set()
    parsed = []

    for aug in augments:
        if isinstance(aug, dict):
            name = aug.get('name') or ''
            colour = aug.get('colour') or aug.get('type') or ''
            ml = int(aug.get('min_level') or 0)
            desc = aug.get('description')
            raw_xml = aug.get('raw_xml') or ''
        else:
            name = getattr(aug, 'name', '') or ''
            colour = getattr(aug, 'colour', None) or getattr(aug, 'type', '') or ''
            ml = int(getattr(aug, 'min_level', 0) or 0)
            desc = getattr(aug, 'description', None)
            raw_xml = getattr(aug, 'raw_xml', '') or ''

        if desc is None:
            m = re.search(r'<Description>(.*?)</Description>', raw_xml, re.DOTALL)
            desc = m.group(1) if m else ''

        is_rare = False
        is_raid = False
        rare_source = None

        # 1. Raid-ingredient & Raid-memento augments (never flagged as is_rare)
        if colour in ('Woeful Slot (Weapon)', 'Woeful Slot (Accessory)') and ml >= 30:
            is_raid = True
            rare_source = 'raid_memento'
        elif 'threads of fate' in desc.lower() or 'empty soul vessel' in desc.lower():
            is_raid = True
            rare_source = 'raid_augment'
        elif colour in _DINO_RAID_AUG_COLOURS:
            is_raid = True
            rare_source = 'dino_raid'
        elif colour.startswith('Sealed in '):
            is_raid = True
            rare_source = 'ritual_altar_raid'
        elif colour in _LEGACY_RAID_AUG_COLOURS or colour.startswith(_LEGACY_RAID_AUG_PREFIXES):
            is_raid = True
            rare_source = 'legacy_raid_craft'

        # 2. Rare-drop / Catalyst augments
        if '(catalyst crafting)' in name.lower():
            is_rare = True
            if rare_source is None:
                rare_source = 'catalyst_crafting'
        elif ('drops in:' in desc.lower() or colour in ('Sun', 'Moon')) \
                and not _WILDERNESS_RARE_RE.search(desc) \
                and _TRUE_RARE_DROP_RE.search(desc):
            is_rare = True
            if rare_source is None:
                rare_source = 'rare_drop'
            if colour in ('Sun', 'Moon'):
                rare_sun_moon_bases.add(
                    (colour, _SUN_MOON_TIER_SUFFIX_RE.sub('', name).strip().lower())
                )

        key = (name, colour)
        results[key] = [is_rare, is_raid, rare_source]
        parsed.append((name, colour, desc))

    # Pass 2: Sun/Moon Epic siblings missing 'Drops in:' inherit from Heroic/Legendary siblings
    for name, colour, desc in parsed:
        if colour not in ('Sun', 'Moon'):
            continue
        if 'drops in:' in desc.lower():
            continue
        base = (colour, _SUN_MOON_TIER_SUFFIX_RE.sub('', name).strip().lower())
        if base in rare_sun_moon_bases:
            entry = results[(name, colour)]
            entry[0] = True
            if entry[2] is None:
                entry[2] = 'rare_drop'

    # Pass 3: Curated overrides
    aug_ov = (overrides or {}).get('augments') or {}
    for name, colour, _ in parsed:
        entry = results[(name, colour)]
        if any(_augment_override_matches(e, name, colour) for e in (aug_ov.get('force_not_rare') or ())):
            entry[0] = False
            if entry[2] in ('rare_drop', 'catalyst_crafting', 'override'):
                entry[2] = None
        if any(_augment_override_matches(e, name, colour) for e in (aug_ov.get('force_rare') or ())):
            entry[0] = True
            if entry[2] is None:
                entry[2] = 'override'
        if any(_augment_override_matches(e, name, colour) for e in (aug_ov.get('force_raid') or ())):
            entry[1] = True
            if entry[2] is None:
                entry[2] = 'raid_augment'
        if any(_augment_override_matches(e, name, colour) for e in (aug_ov.get('force_memento') or ())):
            entry[0] = False
            entry[1] = True
            entry[2] = 'raid_memento'

    return {k: (v[0], v[1], v[2]) for k, v in results.items()}
