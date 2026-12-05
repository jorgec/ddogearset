"""Stat naming — turning an XML effect into the name a user's priority uses.

Part of `python/rules/`: no pulp, no search restrictions.

**This module is the single most expensive thing in the project to get wrong.**
The 0.5.0 Go attempt dropped it, and the app's headline panel went to 0 for 13
of 14 priorities; restoring it meant porting ~250 lines in which *every guard is
a past bug*:

| Guard | Origin | Prevents |
|---|---|---|
| Hireling | 0.4.4 | `HirelingPRR` credited to the player (PRR read 67 vs a real 47) |
| School save | 0.4.2 | `IllusionSave` (defensive) inflating an Illusion **DC** (offensive) |
| Skill group | 0.4.3 | An `Intelligence` priority absorbing `Intelligence Skills` buffs |
| Weapon base stats | §15.2 | Exact-match stats going through the substring heuristic |
| Bonus-type prefixes | CASTER_BONUS_TYPE_STATS_SPEC | `sacred spell focus mastery` matching only Sacred sources |
| Direct-before-implied | — | An early school-DC priority starving an explicit SFM priority |

`normalize_stat_name` does two jobs, and they must not be confused again:

1. **Filter** — return None for a stat no priority claims.
2. **Name** — report a stat under the priority's own spelling
   (`SpellPower` + Item `Force` -> `force spellpower`).

The ETL's Transform stage (docs/0.5.0/00_ETL_START_HERE.md §2) moves the FIRST
job — classifying is_skill/is_hireling/is_save, which are pure functions of the
buff — into a build-time `stat` dimension. The naming/matching residue here
stays at runtime because it is a function of what the USER typed.
"""

import re

from .constants import (
    PROC_PRESENCE_FLAG_TYPES,
    WEAPON_BASE_STATS,
    WEAPON_STAT_COMPOSITE,
)

def _is_proc_presence_flag_type(b_type):
    """Shape A whitelist membership, tolerant of the real corpus's
    inconsistent spacing (e.g. 'AlchemicalFireAttunement' with no spaces at
    all on some items, vs the normal spaced form elsewhere) — compares both
    sides with whitespace stripped out entirely."""
    norm = re.sub(r'\s+', '', (b_type or '')).lower()
    return any(re.sub(r'\s+', '', n) in norm for n in PROC_PRESENCE_FLAG_TYPES)


def _proc_priority_match(candidate_text, priorities):
    """Plain substring match against user priorities for proc presence-flag
    buffs (Shapes A/B) — deliberately does NOT go through
    normalize_stat_name's bonus-type-prefix splitting
    (docs/CASTER_BONUS_TYPE_STATS_SPEC.md's BONUS_TYPE_PREFIXES). Several
    real proc names (Legendary Affirmation, Legendary Ash, Legendary
    Negation, ...) literally start with "Legendary", one of the recognized
    Spell DC/Focus Mastery bonus-type prefix words — routing them through the
    shared matcher would silently strip that word, require a matching
    bonus_type that a proc buff never carries, and never match at all.
    Whitespace-insensitive, same as _is_proc_presence_flag_type."""
    candidate = re.sub(r'\s+', '', (candidate_text or '')).lower()
    if not candidate:
        return None
    for p in priorities:
        p_base = re.sub(r'\[\d+\]', '', p).strip()
        p_norm = re.sub(r'\s+', '', p_base).lower()
        if p_norm and p_norm in candidate:
            return p_base
    return None



# The 21 real DDO skills, taken from the distinct <Item> values on the
# corpus's 992 SkillBonus buffs (docs/CASTER_BONUS_TYPE_STATS_SPEC.md's
# post-release corrections). Used to decide whether a user's priority is
# asking for a skill, so a skill buff is never absorbed by an unrelated
# priority — see is_skill_buff in normalize_stat_name.
SKILL_NAMES = frozenset({
    'balance', 'bluff', 'concentration', 'diplomacy', 'disable device',
    'haggle', 'heal', 'hide', 'intimidate', 'jump', 'listen',
    'move silently', 'open lock', 'perform', 'repair', 'search',
    'spellcraft', 'spot', 'swim', 'tumble', 'use magic device',
})


def _priority_wants_skill(p_clean):
    """True when a priority is asking for a skill: it either names one of the
    real skills outright, or says "skill(s)" (covering the group buffs like
    "Alluring Skills Bonus" that have no per-skill <Item>)."""
    return 'skill' in p_clean or any(s in p_clean for s in SKILL_NAMES)


def strip_cap_suffix(name):
    """'Melee Power[50]' -> 'Melee Power'."""
    return re.sub(r'\[\d+\]', '', str(name)).strip()


def normalize_stat_key(name):
    """Duplicate-detection key (§2.6): strip [N], strip whitespace, casefold."""
    return strip_cap_suffix(name).casefold()



# docs/CASTER_BONUS_TYPE_STATS_SPEC.md — recognized bonus-type qualifier
# prefixes for Spell DC / Spell Focus Mastery priorities (e.g. "Sacred Spell
# Focus Mastery", "Profane Spell DC"). Deliberately excludes Reaper (a
# stacking bonus type, not a real gear-farming target) and the caster-
# irrelevant bonus types (Armor, Competence, Deflection, Luck, Resistance,
# etc.) — this is every bonus type actually observed on real SpellDC/
# SpellFocusMastery sources in DDOBuilderV2, minus Reaper.
BONUS_TYPE_PREFIXES = frozenset({
    'sacred', 'quality', 'profane', 'artifact', 'insightful', 'exceptional',
    'equipment', 'legendary', 'enhancement', 'fortune',
})


def _split_bonus_type_prefix(p_clean):
    """'sacred spell focus mastery' -> ('sacred', 'spell focus mastery').
    No recognized prefix -> (None, p_clean) unchanged, so every priority that
    isn't bonus-type-qualified keeps matching any bonus type, exactly as
    before this existed."""
    first, _, rest = p_clean.partition(' ')
    if first in BONUS_TYPE_PREFIXES and rest:
        return first, rest
    return None, p_clean


ELEMENT_SPELL_TERMS = {
    'cold': {
        'power': ['glaciation', 'ice spellpower', 'ice spell power', 'powerofthefrozenstorm', 'power of the frozen storm',
                  'powerofthecreepingdust', 'power of creeping dust', 'power of the frozen thunderstorm', 'powerofthefrozendepths'],
        'lore': ['icelore', 'ice lore', 'ice spelllore', 'ice spell lore', 'frozen storm lore',
                 'creepingdustlore', 'creeping dust lore', 'frozen thunderstorm lore', 'frozendepthslore'],
        'crit_dmg': ['iceintensity'],
    },
    'fire': {
        'power': ['combustion', 'fire spellpower', 'power of the firestorm', 'powerofthefirestorm',
                  'power of the flames of darkness', 'power of the flames of purity'],
        'lore': ['firelore', 'fire lore', 'firestorm lore', 'purifying flame lore'],
        'crit_dmg': ['fireintensity', 'fire intensity'],
    },
    'electric': {
        'power': ['magnetism', 'electric spellpower', 'electric spell power', 'powerofthefrozenstorm', 'power of the firestorm',
                  'power of the thunderstorm', 'power of the frozen thunderstorm'],
        'lore': ['lightninglore', 'lightning lore', 'electriclore', 'frozen storm lore',
                 'firestorm lore', 'thunderstorm lore', 'frozen thunderstorm lore'],
        'crit_dmg': ['lightningintensity'],
    },
    'acid': {
        'power': ['corrosion', 'acid spellpower', 'acid spell power', 'powerofthecreepingdust', 'poweroftheblight'],
        'lore': ['acidlore', 'acid lore', 'earthlore', 'creepingdustlore', 'blightedlore'],
        'crit_dmg': ['acid intensity'],
    },
    'poison': {
        'power': ['poison spellpower', 'poisonspellpower', 'poweroftheblight', 'power of the blight',
                  'power of the moonlit haunt', 'powerofthemoonlithaunt'],
        'lore': ['poisonlore', 'poison lore', 'blightedlore', 'blighted lore',
                 'moonlit haunt lore', 'moonlithauntlore'],
        'crit_dmg': ['poison spellcriticaldamage'],
    },
    'sonic': {
        'power': ['resonance', 'sonic spellpower', 'sonic spell power', 'power of the thunderstorm', 'power of the frozen thunderstorm'],
        'lore': ['soniclore', 'sonic lore', 'musiclore', 'music lore', 'thunderstorm lore', 'frozen thunderstorm lore'],
        'crit_dmg': ['sonicintensity'],
    },
    'positive': {
        'power': ['devotion', 'positive spellpower', 'positive spell power', 'power of the silver flame', 'powerofthedarkrestoration'],
        'lore': ['healinglore', 'healing lore', 'positivelore', 'positive lore', 'silver flame lore', 'darkrestorationlore', 'sacredgroundlore'],
        'crit_dmg': ['healingintensity'],
    },
    'negative': {
        'power': ['nullification', 'negative spellpower', 'negative spell power', 'powerofthefrozendepths',
                  'power of the flames of darkness', 'powerofthedarkrestoration',
                  'power of the moonlit haunt', 'powerofthemoonlithaunt',
                  'poweroftheblight', 'power of the blight'],
        'lore': ['voidlore', 'void lore', 'voidlorenumeral', 'nullificationlore', 'darkrestorationlore',
                 'moonlit haunt lore', 'moonlithauntlore', 'blightedlore', 'blighted lore'],
        'crit_dmg': ['voidintensity'],
    },
    'light': {
        'power': ['radiance', 'alignment spellpower', 'light/alignment spellpower', 'light spellpower',
                  'power of the silver flame', 'power of the flames of purity'],
        'lore': ['radiancelore', 'radiance lore', 'light/alignment spelllore', 'silver flame lore', 'sacredgroundlore'],
        'crit_dmg': ['light/alignment spellcriticaldamage', 'radianceintensity'],
    },
    'radiance': {
        'power': ['radiance', 'alignment spellpower', 'light/alignment spellpower', 'light spellpower',
                  'power of the silver flame', 'power of the flames of purity'],
        'lore': ['radiancelore', 'radiance lore', 'light/alignment spelllore', 'silver flame lore', 'sacredgroundlore'],
        'crit_dmg': ['light/alignment spellcriticaldamage', 'radianceintensity'],
    },
    'alignment': {
        'power': ['alignment spellpower', 'light/alignment spellpower', 'light spellpower', 'radiance',
                  'power of the silver flame', 'power of the flames of purity'],
        'lore': ['light/alignment spelllore', 'radiancelore', 'radiance lore', 'silver flame lore', 'sacredgroundlore'],
        'crit_dmg': ['light/alignment spellcriticaldamage', 'radianceintensity'],
    },
    'repair': {
        'power': ['reconstruction', 'rust spellpower', 'repair spellpower'],
        'lore': ['repairlore', 'repair lore', 'rustlore'],
        'crit_dmg': ['repairintensity'],
    },
    'reconstruction': {
        'power': ['reconstruction', 'rust spellpower', 'repair spellpower'],
        'lore': ['repairlore', 'repair lore', 'rustlore'],
        'crit_dmg': ['repairintensity'],
    },
    'rust': {
        'power': ['rust spellpower', 'reconstruction', 'repair spellpower'],
        'lore': ['rustlore', 'rust lore', 'repairlore'],
        'crit_dmg': ['rust spellcriticaldamage', 'repairintensity'],
    },
    'force': {
        'power': ['impulse', 'force spellpower', 'force spell power',
                  'power of the moonlit haunt', 'powerofthemoonlithaunt'],
        'lore': ['kineticlore', 'kinetic lore', 'forcelore',
                 'moonlit haunt lore', 'moonlithauntlore'],
        'crit_dmg': ['kineticintensity'],
    },
    'impulse': {
        'power': ['impulse', 'force spellpower', 'force spell power',
                  'power of the moonlit haunt', 'powerofthemoonlithaunt'],
        'lore': ['kineticlore', 'kinetic lore', 'forcelore',
                 'moonlit haunt lore', 'moonlithauntlore'],
        'crit_dmg': ['kineticintensity'],
    },
    'physical': {
        'power': ['physical spellpower', 'impulse',
                  'power of the moonlit haunt', 'powerofthemoonlithaunt'],
        'lore': ['physical spelllore', 'kineticlore',
                 'moonlit haunt lore', 'moonlithauntlore'],
        'crit_dmg': ['physical spellcriticaldamage', 'kineticintensity'],
    },
    'good': {
        'power': ['good spellpower'],
        'lore': ['good spelllore'],
        'crit_dmg': ['good spellcriticaldamage'],
    },
    'evil': {
        'power': ['evil spellpower', 'poweroftheblight', 'power of the blight'],
        'lore': ['evil spelllore', 'blightedlore', 'blighted lore'],
        'crit_dmg': ['evil spellcriticaldamage'],
    },
    'lawful': {
        'power': ['lawful spellpower'],
        'lore': ['lawful spelllore'],
        'crit_dmg': ['lawful spellcriticaldamage'],
    },
    'chaos': {
        'power': ['chaos spellpower'],
        'lore': ['chaos spelllore'],
        'crit_dmg': ['chaos spellcriticaldamage'],
    },
}

UNIVERSAL_POWER_TERMS = [
    'potency', 'universalspellpower', 'universal spell power', 'universal spellpower',
    'all spellpower', 'all spell power', 'spellpower all', 'spellcastingimplement',
]
UNIVERSAL_LORE_TERMS = [
    'universalspelllore', 'universal spell lore', 'universal spell crit',
    'all spelllore', 'all spell lore', 'spelllore all', 'spell lore weapon',
    'spelllorenumeral',
]
UNIVERSAL_CRIT_DMG_TERMS = [
    'universalspellcriticaldamage', 'universal spell critical damage',
    'all spellcriticaldamage', 'all spell critical damage', 'spellcriticaldamage all',
    'all spell critical damage', 'spell critical damage all',
]

TACTICAL_PRIORITY_MARKERS = ('tactical', 'stun', 'trip', 'sunder', 'assassinate', 'combat mastery')


def match_terms(p_clean):
    """(direct, implied) match strings for one priority."""
    direct = [p_clean, p_clean.replace(' ', '')]
    implied = []
    if p_clean == 'prr':
        direct.extend(['physical resistance', 'physicalresistancerating',
                       'physicalsheltering', 'physical sheltering'])
    elif p_clean == 'mrr':
        direct.extend(['magical resistance', 'magicalresistancerating',
                       'magicalsheltering', 'magical sheltering'])
    elif p_clean in ('hamp', 'healing amp', 'healing amplification'):
        direct.extend(['healingamplification', 'healing amplification'])
    elif p_clean in ('negative healing amp', 'negative healing amplification', 'negative amplification'):
        direct.extend(['negativehealingamplification', 'negativeamplification'])
    elif p_clean in ('hp', 'hit points', 'hitpoints'):
        direct.extend(['hitpoints', 'hit points'])
    elif p_clean in ('all saves', 'saves'):
        direct.extend(['all savebonus', 'parryingnumber'])
    elif p_clean in ('armor piercing', 'fortification bypass'):
        direct.extend(['armorpiercing', 'armor piercing', 'fortificationbypass', 'fortification bypass'])
    elif p_clean == 'melee alacrity':
        direct.extend(['weapon_alacrity', 'melee weaponalacrityclass'])
    elif p_clean == 'ranged alacrity':
        direct.extend(['weapon_alacrity', 'ranged weaponalacrityclass'])
    elif p_clean == 'spell points':
        direct.extend(['wizardrynumber', 'wizardry'])
    elif p_clean in ('stun', 'stunning'):
        direct.extend(['stunning', 'stun tacticaldc'])
        implied.extend(['combatmastery', 'combat mastery'])
    elif p_clean in ('trip', 'vertigo'):
        direct.extend(['vertigo', 'trip tacticaldc'])
        implied.extend(['combatmastery', 'combat mastery'])
    elif p_clean in ('sunder', 'shatter'):
        direct.extend(['shatter', 'sunder tacticaldc'])
        implied.extend(['combatmastery', 'combat mastery'])
    elif p_clean == 'tactical dc':
        direct.extend(['combatmastery', 'combat mastery', 'all tacticaldc'])
    elif p_clean == 'sneak attack attack':
        direct.extend(['sneakattackattack', 'deception', 'sneak attack'])
    elif p_clean == 'sneak attack damage':
        direct.extend(['sneakattackdamage', 'sneak attack damage'])
    elif p_clean == 'sneak attack dice':
        direct.extend(['sneakattackdice', 'sneak attack dice'])
    elif p_clean == 'deception':
        direct.extend(['deception', 'improved deception', 'sneakattackdamage'])
    elif p_clean in ('imbue dice', 'bonus imbue dice'):
        direct.extend(['imbuedice', 'imbue dice', 'bonus imbue dice'])
    elif p_clean in ('helpless damage', 'damage vs helpless'):
        direct.extend(['helplessdamage', 'helpless damage', 'damage vs helpless'])

    if p_clean.endswith(' absorption'):
        ele = p_clean[:-len(' absorption')].strip()
        if ele:
            direct.extend([f'{ele} energyabsorbance', f'{ele}energyabsorbance', f'{ele} absorption'])

    if 'spell power' in p_clean or 'spellpower' in p_clean:
        direct.append(p_clean.replace('spell power', 'spellpower'))
        ele = p_clean.replace('spell power', '').replace('spellpower', '').strip()
        if ele in ELEMENT_SPELL_TERMS and 'power' in ELEMENT_SPELL_TERMS[ele]:
            direct.extend(ELEMENT_SPELL_TERMS[ele]['power'])
        if ele in ('all', 'universal', 'universal spell'):
            direct.extend(UNIVERSAL_POWER_TERMS)
        else:
            implied.extend(UNIVERSAL_POWER_TERMS)
    if 'spell crit chance' in p_clean or 'spell lore' in p_clean or 'spelllore' in p_clean:
        ele = p_clean.replace('spell crit chance', '').replace('spell lore', '').replace('spelllore', '').strip()
        direct.append(f"{ele} spelllore")
        direct.append(f"{ele} spell lore")
        if ele in ELEMENT_SPELL_TERMS and 'lore' in ELEMENT_SPELL_TERMS[ele]:
            direct.extend(ELEMENT_SPELL_TERMS[ele]['lore'])
        if ele in ('all', 'universal', 'universal spell'):
            direct.extend(UNIVERSAL_LORE_TERMS)
        else:
            implied.extend(UNIVERSAL_LORE_TERMS)
    if 'spell crit damage' in p_clean or 'spell critical damage' in p_clean or 'spellcriticaldamage' in p_clean:
        ele = p_clean.replace('spell crit damage', '').replace('spell critical damage', '').replace('spellcriticaldamage', '').strip()
        direct.append(f"{ele} spellcriticaldamage")
        direct.append(f"{ele} spell critical damage")
        if ele in ELEMENT_SPELL_TERMS and 'crit_dmg' in ELEMENT_SPELL_TERMS[ele]:
            direct.extend(ELEMENT_SPELL_TERMS[ele]['crit_dmg'])
        if ele in ('all', 'universal', 'universal spell'):
            direct.extend(UNIVERSAL_CRIT_DMG_TERMS)
        else:
            implied.extend(UNIVERSAL_CRIT_DMG_TERMS)

    wants_tactical = any(m in p_clean for m in TACTICAL_PRIORITY_MARKERS)
    if not wants_tactical and ('dc' in p_clean or 'focus' in p_clean):
        school = p_clean.replace('dc', '').replace('focus', '').replace('spell', '').strip()
        if school and school not in ('mastery', 'all', 'universal'):
            direct.extend([
                f"{school} spellfocus",
                f"{school} spell focus",
                f"{school} schoolfocusnumber",
                f"{school} spelldc",
            ])
        universal_dc = ['spell focus mastery', 'spellfocusmastery', 'all spelldc', 'spellfocus', 'spellfocusnumber']
        if p_clean in ('spell focus mastery', 'spellfocusmastery', 'all spelldc', 'universal spelldc'):
            direct.extend(universal_dc)
        else:
            implied.extend(universal_dc)
    return direct, implied


def normalize_all_stat_names(typ, item, desc, priorities, bonus_type=None):
    """All priorities claimed by this buff.

    For combo buffs or universal stats, an item buff can legitimately benefit
    multiple priorities simultaneously. Direct matches always take precedence
    over implied matches.
    """
    typ = (typ or '').lower()
    item = (item or '').lower()
    desc = (desc or '').lower()
    bonus_type = (bonus_type or '').strip().lower()

    is_skill_buff = 'skill' in typ or 'skill' in item
    is_hireling_buff = 'hireling' in typ or 'hireling' in item
    is_save_buff = 'save' in typ or 'save' in item
    is_lore_buff = 'lore' in typ
    is_crit_dmg_buff = (
        'criticaldamage' in typ
        or 'critical damage' in typ
        or 'intensity' in typ
    )
    is_amp_buff = 'amplification' in typ
    is_defense_buff = 'resistance' in typ or 'absorption' in typ
    is_attunement_buff = 'attunement' in typ
    is_mrr_cap = 'mrrcap' in typ
    is_fort_bypass = 'fortificationbypass' in typ or 'armorpiercing' in typ
    is_dodge_cap = 'dodgecap' in typ
    is_dodge_bypass = 'dodgebypass' in typ
    is_neg_amp = 'negativehealingamplification' in typ or 'negativeamplification' in typ
    is_hp_pct = 'hitpointspercent' in typ or typ == 'legendary conditioning'
    is_all_abilities_buff = (typ == 'profane well rounded' or (typ == 'abilitybonus' and item == 'all'))
    is_universal_spell_lore = (typ == 'spelllore' and item in ('', 'iii', 'vi'))

    combined = f"{item} {typ} {desc}".lower()

    direct_matches = []
    implied_matches = []

    for p in priorities:
        p_base = re.sub(r'\[\d+\]', '', p).strip()
        required_bonus, p_clean = _split_bonus_type_prefix(p_base.lower())
        if required_bonus and required_bonus != bonus_type:
            continue
        if p_clean in WEAPON_BASE_STATS:
            continue
        if is_save_buff and 'save' not in p_clean and 'resist' not in p_clean:
            continue
        if is_skill_buff and not _priority_wants_skill(p_clean):
            continue
        if is_hireling_buff and 'hireling' not in p_clean:
            continue
        if is_mrr_cap and 'cap' not in p_clean:
            continue
        if is_fort_bypass and 'bypass' not in p_clean and 'piercing' not in p_clean:
            continue
        if is_dodge_cap and 'cap' not in p_clean:
            continue
        if is_dodge_bypass and 'bypass' not in p_clean:
            continue
        if is_neg_amp and 'negative' not in p_clean:
            continue
        if is_hp_pct and 'percent' not in p_clean and '%' not in p_clean:
            continue

        wants_spellpower = ('spell power' in p_clean or 'spellpower' in p_clean)
        wants_lore = (
            'spell crit chance' in p_clean
            or 'spell lore' in p_clean
            or 'spelllore' in p_clean
        )
        wants_crit_dmg = (
            'spell crit damage' in p_clean
            or 'spell critical damage' in p_clean
            or 'spellcriticaldamage' in p_clean
        )
        if wants_spellpower and (
            is_lore_buff or is_crit_dmg_buff or is_amp_buff
            or is_defense_buff or is_attunement_buff
            or typ in ('elemental resonance', 'spell resonance')
        ):
            continue
        if wants_lore and (is_crit_dmg_buff or is_amp_buff or is_defense_buff or is_attunement_buff):
            continue
        if wants_crit_dmg and (is_lore_buff or is_amp_buff or is_defense_buff or is_attunement_buff):
            continue

        if wants_lore and is_universal_spell_lore:
            if p_clean in ('all spelllore', 'all spell lore', 'universal spelllore', 'universal spell lore'):
                direct_matches.append(p_base)
            else:
                implied_matches.append(p_base)
            continue

        if p_clean in ('prr', 'mrr') and typ == 'sheltering':
            direct_matches.append(p_base)
            continue

        if p_clean in ('all saves', 'saves') and typ == 'resistance' and not item:
            direct_matches.append(p_base)
            continue

        if is_all_abilities_buff and p_clean in (
            'strength', 'dexterity', 'constitution', 'intelligence', 'wisdom', 'charisma',
            'all abilities', 'ability scores',
        ):
            direct_matches.append(p_base)
            continue

        if typ == 'legendary conditioning' and p_clean in (
            'hit points %', 'hp %', 'hit points percent', 'hp percent',
            'hitpointspercent', 'hitpoints percent',
        ):
            direct_matches.append(p_base)
            continue

        direct, implied = match_terms(p_clean)
        if any(m in combined for m in direct):
            direct_matches.append(p_base)
        elif any(m in combined for m in implied):
            implied_matches.append(p_base)

    if direct_matches:
        seen = set()
        return [x for x in direct_matches if not (x in seen or seen.add(x))]
    if implied_matches:
        seen = set()
        return [x for x in implied_matches if not (x in seen or seen.add(x))]
    return []


def normalize_stat_name(typ, item, desc, priorities, bonus_type=None):
    matches = normalize_all_stat_names(typ, item, desc, priorities, bonus_type=bonus_type)
    return matches[0] if matches else None
