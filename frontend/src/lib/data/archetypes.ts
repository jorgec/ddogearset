import {
  SPELL_ELEMENTS,
  SPELL_SCHOOLS,
} from '$lib/data/statTaxonomy';
import {
  canAddStat,
  emptyLanes,
  findTier,
  hydrateLanes,
  serializePriorities,
  type Tier,
} from '$lib/data/statPriorities';
import type { main } from '../../../wailsjs/go/models';

export interface ArchetypePreset {
  id: string;
  name: string;
  buildType: 'Melee' | 'Ranged' | 'Caster' | 'Tank';
  weaponStyle: string;
  weaponDamageType?: '' | 'Slashing' | 'Piercing' | 'Bludgeoning';
  weaponType?: string;
  requireCentered?: boolean;
  armorRestriction?: string;
  offhandStyle?: string;
  mainHandLabel?: string;
  offhandLabel?: string;
  swashbuckling?: boolean;
  runearmUse?: boolean;
  isCaster?: boolean;
  description: string;
  defaultMainStat: string;
  defaultElements?: string[];
  defaultSchools?: string[];
  priorities: { stat: string; tier: Tier; cap?: number }[];
}

export const ONE_HANDED_MELEE_WEAPONS = [
  'Bastard Sword',
  'Battle Axe',
  'Club',
  'Dagger',
  'Dwarven Axe',
  'Hand Axe',
  'Handwraps',
  'Heavy Mace',
  'Heavy Pick',
  'Kama',
  'Khopesh',
  'Kukri',
  'Light Hammer',
  'Light Mace',
  'Light Pick',
  'Longsword',
  'Morningstar',
  'Rapier',
  'Scimitar',
  'Shortsword',
  'Sickle',
  'Warhammer',
] as const;

export const TWO_HANDED_MELEE_WEAPONS = [
  'Falchion',
  'Great Axe',
  'Great Club',
  'Great Sword',
  'Maul',
  'Quarterstaff',
] as const;

export const SWASH_MELEE_WEAPONS = [
  'Dagger',
  'Dart',
  'Hand Axe',
  'Heavy Pick',
  'Kama',
  'Kukri',
  'Light Mace',
  'Light Pick',
  'Rapier',
  'Shortsword',
  'Sickle',
  'Throwing Axe',
  'Throwing Dagger',
] as const;

export function weaponTypesForMartialStyle(
  buildType: string,
  weaponStyle: string,
  swashbuckling = false
): string[] {
  if (buildType === 'Caster') return [];
  if (buildType === 'Tank') return [...ONE_HANDED_MELEE_WEAPONS];
  if (buildType === 'Ranged') {
    switch (weaponStyle) {
      case 'Bow':
        return ['Longbow', 'Shortbow'];
      case 'Repeating Crossbow':
        return ['Repeating Heavy Crossbow', 'Repeating Light Crossbow'];
      case 'Great Crossbow':
        return ['Great Crossbow'];
      case 'Dual Crossbow':
        return ['Heavy Crossbow', 'Light Crossbow'];
      case 'Thrown':
        return ['Dart', 'Throwing Axe', 'Throwing Dagger', 'Throwing Hammer'];
      case 'Shuriken':
        return ['Shuriken'];
      default:
        return [];
    }
  }
  if (weaponStyle === 'Two Handed Fighting') {
    return [...TWO_HANDED_MELEE_WEAPONS];
  }
  if (weaponStyle === 'Single Weapon Fighting' && swashbuckling) {
    return [...SWASH_MELEE_WEAPONS];
  }
  return [...ONE_HANDED_MELEE_WEAPONS];
}

export const MAIN_STAT_OPTIONS = [
  'Strength',
  'Dexterity',
  'Constitution',
  'Intelligence',
  'Wisdom',
  'Charisma',
] as const;

// Surface core combat/casting elements derived from the canonical taxonomy table.
const CORE_ELEMENT_KEYS = new Set([
  'fire',
  'electric',
  'cold',
  'acid',
  'sonic',
  'force',
  'poison',
  'positive',
  'negative',
  'light',
  'alignment',
  'repair',
  'physical',
  'all',
]);

export const ARCHETYPE_ELEMENTS: { label: string; key: string }[] = SPELL_ELEMENTS
  .filter(([, key]) => CORE_ELEMENT_KEYS.has(key))
  .map(([label, key]) => ({
    label: key === 'all' ? 'Universal' : label,
    key,
  }));

export const ARCHETYPE_SCHOOLS: { label: string; stat: string }[] = [
  ...SPELL_SCHOOLS.map((s) => ({
    label: s,
    stat: `${s.toLowerCase()} spelldc`,
  })),
  { label: 'All Schools (Universal)', stat: 'all spelldc' },
];

export const ARCHETYPE_PRESETS: ArchetypePreset[] = [
  {
    id: 'melee-dps',
    name: 'Melee DPS (TWF)',
    buildType: 'Melee',
    weaponStyle: 'Two Weapon Fighting',
    weaponDamageType: 'Slashing',
    mainHandLabel: '1H Slashing',
    offhandLabel: 'Offhand 1H Weapon',
    description: 'Two-weapon melee DPS (Main Hand + Offhand Weapon): Doublestrike & Melee Power, Deadly, Deception/Sneak, Fort Bypass, 310% Fortification, Alacrity, Earth/Magma/Dust, and defenses.',
    defaultMainStat: 'Strength',
    priorities: [
      { stat: 'doublestrike', tier: 1 },
      { stat: 'melee power', tier: 1 },
      { stat: 'constitution', tier: 2 },
      { stat: 'deadly', tier: 2 },
      { stat: 'deception', tier: 2 },
      { stat: 'sneak attack damage', tier: 2 },
      { stat: 'armor piercing', tier: 2 },
      { stat: 'accuracy', tier: 2 },
      { stat: 'melee alacrity', tier: 2 },
      { stat: 'fortification', tier: 2, cap: 310 },
      { stat: 'prr', tier: 3 },
      { stat: 'mrr', tier: 3 },
      { stat: 'imbue dice', tier: 3 },
      { stat: 'alchemical earth attunement', tier: 3 },
      { stat: 'legendary dust', tier: 3 },
      { stat: 'dripping with magma', tier: 3 },
      { stat: 'seeker', tier: 3 },
      { stat: 'helpless damage', tier: 4 },
      { stat: 'dodge', tier: 4 },
      { stat: 'fire absorption', tier: 4 },
      { stat: 'false life', tier: 4 },
      { stat: 'hit points', tier: 4 },
      { stat: 'all saves', tier: 5 },
    ],
  },
  {
    id: 'melee-weapon-focused',
    name: 'Melee DPS (THF / 2H)',
    buildType: 'Melee',
    weaponStyle: 'Two Handed Fighting',
    weaponDamageType: 'Slashing',
    offhandStyle: 'Empty',
    mainHandLabel: '2H Slashing',
    offhandLabel: 'None (2H)',
    description: 'Two-handed melee DPS (e.g. Falchion / Greatsword, no offhand): scores Weapon 1 base dice & crit profile alongside Doublestrike, Melee Power, Deception, Fort Bypass, 310% Fortification, Dust, and defenses.',
    defaultMainStat: 'Strength',
    priorities: [
      { stat: 'doublestrike', tier: 1 },
      { stat: 'melee power', tier: 1 },
      { stat: 'weapon base damage', tier: 2 },
      { stat: 'constitution', tier: 2 },
      { stat: 'deadly', tier: 2 },
      { stat: 'deception', tier: 2 },
      { stat: 'sneak attack damage', tier: 2 },
      { stat: 'armor piercing', tier: 2 },
      { stat: 'accuracy', tier: 2 },
      { stat: 'melee alacrity', tier: 2 },
      { stat: 'fortification', tier: 2, cap: 310 },
      { stat: 'critical multiplier', tier: 3 },
      { stat: 'critical threat range', tier: 3 },
      { stat: 'prr', tier: 3 },
      { stat: 'mrr', tier: 3 },
      { stat: 'legendary dust', tier: 3 },
      { stat: 'seeker', tier: 3 },
      { stat: 'dodge', tier: 4 },
      { stat: 'fire absorption', tier: 4 },
      { stat: 'false life', tier: 4 },
    ],
  },
  {
    id: 'swashbuckler-swf',
    name: 'Swashbuckler / Bard (SWF + Buckler)',
    buildType: 'Melee',
    weaponStyle: 'Single Weapon Fighting',
    weaponDamageType: 'Piercing',
    offhandStyle: 'Buckler',
    mainHandLabel: '1H Swash Weapon',
    offhandLabel: 'Buckler',
    swashbuckling: true,
    armorRestriction: 'Light',
    description: 'Single-weapon speed with Buckler offhand (Shortsword/Rapier/Kukri/Handaxe), Deception/Sneak, Fort Bypass, 310% Fortification, Tactics DC, and Charisma support.',
    defaultMainStat: 'Charisma',
    defaultElements: ['sonic'],
    defaultSchools: ['enchantment spelldc'],
    priorities: [
      { stat: 'doublestrike', tier: 1 },
      { stat: 'melee power', tier: 1 },
      { stat: 'constitution', tier: 2 },
      { stat: 'deadly', tier: 2 },
      { stat: 'deception', tier: 2 },
      { stat: 'sneak attack damage', tier: 2 },
      { stat: 'armor piercing', tier: 2 },
      { stat: 'accuracy', tier: 2 },
      { stat: 'melee alacrity', tier: 2 },
      { stat: 'fortification', tier: 2, cap: 310 },
      { stat: 'combat mastery', tier: 3 },
      { stat: 'dodge', tier: 3 },
      { stat: 'prr', tier: 3 },
      { stat: 'mrr', tier: 3 },
      { stat: 'seeker', tier: 3 },
      { stat: 'fire absorption', tier: 4 },
    ],
  },
  {
    id: 'swf-runearm',
    name: 'Melee (SWF + Rune Arm)',
    buildType: 'Melee',
    weaponStyle: 'Single Weapon Fighting',
    weaponDamageType: 'Slashing',
    offhandStyle: 'Runearm',
    mainHandLabel: '1H Melee Weapon',
    offhandLabel: 'Rune Arm',
    runearmUse: true,
    armorRestriction: 'Light',
    description: 'Single Weapon Fighting with a 1H melee weapon and Rune Arm offhand: Doublestrike & Melee Power, Deadly, Deception/Sneak, Fort Bypass, 310% Fortification, Imbue, and defenses.',
    defaultMainStat: 'Intelligence',
    priorities: [
      { stat: 'doublestrike', tier: 1 },
      { stat: 'melee power', tier: 1 },
      { stat: 'constitution', tier: 2 },
      { stat: 'deadly', tier: 2 },
      { stat: 'deception', tier: 2 },
      { stat: 'sneak attack damage', tier: 2 },
      { stat: 'armor piercing', tier: 2 },
      { stat: 'accuracy', tier: 2 },
      { stat: 'melee alacrity', tier: 2 },
      { stat: 'fortification', tier: 2, cap: 310 },
      { stat: 'imbue dice', tier: 3 },
      { stat: 'prr', tier: 3 },
      { stat: 'mrr', tier: 3 },
      { stat: 'alchemical earth attunement', tier: 3 },
      { stat: 'legendary dust', tier: 3 },
      { stat: 'dripping with magma', tier: 3 },
      { stat: 'seeker', tier: 3 },
      { stat: 'dodge', tier: 4 },
      { stat: 'fire absorption', tier: 4 },
      { stat: 'false life', tier: 4 },
      { stat: 'all saves', tier: 5 },
    ],
  },
  {
    id: 'swf-shield',
    name: 'Melee (SWF + Shield)',
    buildType: 'Melee',
    weaponStyle: 'Single Weapon Fighting',
    weaponDamageType: 'Slashing',
    offhandStyle: 'Shield',
    mainHandLabel: '1H Melee Weapon',
    offhandLabel: 'Shield',
    armorRestriction: 'Heavy',
    description: 'Single Weapon Fighting with a 1H weapon and Shield offhand (Vanguard / Paladin / Fighter): Doublestrike & Melee Power, Deadly, Deception/Sneak, Fort Bypass, 310% Fortification, Tactics, and Heavy defenses.',
    defaultMainStat: 'Strength',
    priorities: [
      { stat: 'doublestrike', tier: 1 },
      { stat: 'melee power', tier: 1 },
      { stat: 'constitution', tier: 2 },
      { stat: 'deadly', tier: 2 },
      { stat: 'deception', tier: 2 },
      { stat: 'sneak attack damage', tier: 2 },
      { stat: 'armor piercing', tier: 2 },
      { stat: 'accuracy', tier: 2 },
      { stat: 'melee alacrity', tier: 2 },
      { stat: 'fortification', tier: 2, cap: 310 },
      { stat: 'stunning', tier: 3 },
      { stat: 'prr', tier: 3 },
      { stat: 'mrr', tier: 3 },
      { stat: 'legendary dust', tier: 3 },
      { stat: 'seeker', tier: 3 },
      { stat: 'healing amplification', tier: 4 },
      { stat: 'fire absorption', tier: 4 },
      { stat: 'false life', tier: 4 },
      { stat: 'all saves', tier: 5 },
    ],
  },
  {
    id: 'unarmed-monk',
    name: 'Unarmed Monk (Handwraps)',
    buildType: 'Melee',
    weaponStyle: 'Two Weapon Fighting',
    weaponDamageType: 'Bludgeoning',
    weaponType: 'Handwraps',
    requireCentered: true,
    armorRestriction: 'Cloth',
    mainHandLabel: 'Handwraps (Bludgeoning)',
    offhandLabel: 'None (Handwraps)',
    description: 'Centered Handwraps physical damage: Doublestrike, Melee Power, Deception/Sneak, 310% Fortification, high Dodge/Cap, Stunning tactics, and Elemental Absorbs for cloth MRR.',
    defaultMainStat: 'Wisdom',
    priorities: [
      { stat: 'doublestrike', tier: 1 },
      { stat: 'melee power', tier: 1 },
      { stat: 'constitution', tier: 2 },
      { stat: 'deadly', tier: 2 },
      { stat: 'deception', tier: 2 },
      { stat: 'sneak attack damage', tier: 2 },
      { stat: 'armor piercing', tier: 2 },
      { stat: 'accuracy', tier: 2 },
      { stat: 'melee alacrity', tier: 2 },
      { stat: 'fortification', tier: 2, cap: 310 },
      { stat: 'stunning', tier: 3 },
      { stat: 'dodge', tier: 3 },
      { stat: 'dodge cap', tier: 3 },
      { stat: 'prr', tier: 3 },
      { stat: 'seeker', tier: 3 },
      { stat: 'fire absorption', tier: 4 },
      { stat: 'false life', tier: 4 },
    ],
  },
  {
    id: 'tank-vanguard',
    name: 'Raid Tank (Longsword + Shield)',
    buildType: 'Tank',
    weaponStyle: 'Sword and Board',
    weaponType: 'Longsword',
    armorRestriction: 'Heavy',
    mainHandLabel: 'Longsword',
    offhandLabel: 'Large Shield',
    description: 'Endgame raid tank (Longsword + Large Shield): HP > Constitution > PRR > MRR > Elemental Absorbs, plus 310% Fortification, Healing Amp, AC, and Intimidate.',
    defaultMainStat: 'Constitution',
    priorities: [
      { stat: 'hit points', tier: 1 },
      { stat: 'prr', tier: 1 },
      { stat: 'mrr', tier: 1 },
      { stat: 'fire absorption', tier: 2 },
      { stat: 'fortification', tier: 2, cap: 310 },
      { stat: 'healing amplification', tier: 2 },
      { stat: 'mrr cap', tier: 2 },
      { stat: 'armor class', tier: 2 },
      { stat: 'false life', tier: 3 },
      { stat: 'vitality', tier: 3 },
      { stat: 'profane lifeforce', tier: 3 },
      { stat: 'intimidate skill', tier: 3 },
      { stat: 'all saves', tier: 3 },
      { stat: 'dodge', tier: 3 },
    ],
  },
  {
    id: 'ranged-bow',
    name: 'Ranged Archer (Bow)',
    buildType: 'Ranged',
    weaponStyle: 'Bow',
    armorRestriction: 'Light',
    description: 'Longbow/shortbow DPS: Doubleshot & Ranged Power, Deadly, Deception/Sneak, Fort Bypass, 220% Fortification, Elasticity/Dust/Earth/Magma, and defenses.',
    defaultMainStat: 'Dexterity',
    priorities: [
      { stat: 'doubleshot', tier: 1 },
      { stat: 'ranged power', tier: 1 },
      { stat: 'constitution', tier: 2 },
      { stat: 'deadly', tier: 2 },
      { stat: 'deception', tier: 2 },
      { stat: 'sneak attack damage', tier: 2 },
      { stat: 'armor piercing', tier: 2 },
      { stat: 'accuracy', tier: 2 },
      { stat: 'ranged alacrity', tier: 2 },
      { stat: 'fortification', tier: 2, cap: 220 },
      { stat: 'prr', tier: 3 },
      { stat: 'mrr', tier: 3 },
      { stat: 'imbue dice', tier: 3 },
      { stat: 'critical multiplier', tier: 3 },
      { stat: 'legendary dust', tier: 3 },
      { stat: 'alchemical earth attunement', tier: 3 },
      { stat: 'dripping with magma', tier: 3 },
      { stat: 'seeker', tier: 3 },
      { stat: 'helpless damage', tier: 4 },
      { stat: 'dodge', tier: 4 },
      { stat: 'dodge cap', tier: 4 },
      { stat: 'fire absorption', tier: 4 },
      { stat: 'false life', tier: 4 },
      { stat: 'all saves', tier: 5 },
    ],
  },
  {
    id: 'ranged-inquisitive-artificer',
    name: 'Inquisitive / Repeater + Runearm',
    buildType: 'Ranged',
    weaponStyle: 'Dual Crossbow',
    runearmUse: true,
    armorRestriction: 'Light',
    description: 'Crossbow DPS + Runearm: Doubleshot & Ranged Power, Deadly, Deception/Sneak, Fort Bypass, 220% Fortification, Imbue, Dust/Earth/Magma, and defenses.',
    defaultMainStat: 'Intelligence',
    priorities: [
      { stat: 'doubleshot', tier: 1 },
      { stat: 'ranged power', tier: 1 },
      { stat: 'constitution', tier: 2 },
      { stat: 'deadly', tier: 2 },
      { stat: 'deception', tier: 2 },
      { stat: 'sneak attack damage', tier: 2 },
      { stat: 'armor piercing', tier: 2 },
      { stat: 'accuracy', tier: 2 },
      { stat: 'ranged alacrity', tier: 2 },
      { stat: 'fortification', tier: 2, cap: 220 },
      { stat: 'prr', tier: 3 },
      { stat: 'mrr', tier: 3 },
      { stat: 'imbue dice', tier: 3 },
      { stat: 'legendary dust', tier: 3 },
      { stat: 'alchemical earth attunement', tier: 3 },
      { stat: 'dripping with magma', tier: 3 },
      { stat: 'seeker', tier: 3 },
      { stat: 'helpless damage', tier: 4 },
      { stat: 'dodge', tier: 4 },
      { stat: 'fire absorption', tier: 4 },
      { stat: 'false life', tier: 4 },
      { stat: 'all saves', tier: 5 },
    ],
  },
  {
    id: 'caster-nuker',
    name: 'Elemental Nuker Caster',
    buildType: 'Caster',
    weaponStyle: 'Stick and Orb',
    isCaster: true,
    description: 'Spell Crit Chance (Lore) & Spellpower first, then Spell DC, casting stat, Spell Crit Damage, and defenses.',
    defaultMainStat: 'Charisma',
    defaultElements: ['fire'],
    defaultSchools: ['evocation spelldc'],
    priorities: [
      { stat: 'spell points', tier: 4 },
      { stat: 'mrr cap', tier: 4 },
      { stat: 'fire absorption', tier: 4 },
      { stat: 'fortification', tier: 4, cap: 220 },
    ],
  },
  {
    id: 'caster-dc',
    name: 'Crowd-Control / Instakill DC Caster',
    buildType: 'Caster',
    weaponStyle: 'Stick and Orb',
    isCaster: true,
    description: 'Prioritizes Spell DCs, All-Schools Universal DC, casting stat, Spell Penetration, and MRR/survivability.',
    defaultMainStat: 'Intelligence',
    defaultElements: ['negative'],
    defaultSchools: ['necromancy spelldc', 'enchantment spelldc', 'all spelldc'],
    priorities: [
      { stat: 'spell penetration', tier: 2 },
      { stat: 'spell focus mastery', tier: 2 },
      { stat: 'mrr cap', tier: 3 },
      { stat: 'spell points', tier: 4 },
      { stat: 'fortification', tier: 4, cap: 220 },
      { stat: 'fire absorption', tier: 4 },
    ],
  },
  {
    id: 'warlock-eb',
    name: 'Warlock (Eldritch Blast / Pact)',
    buildType: 'Caster',
    weaponStyle: 'Stick and Orb',
    isCaster: true,
    description: 'Eldritch Blast / Pact dice scaling plus secondary pact element lore and spell criticals.',
    defaultMainStat: 'Charisma',
    defaultElements: ['fire'],
    defaultSchools: [],
    priorities: [
      { stat: 'power in pact', tier: 1 },
      { stat: 'eldritch blast', tier: 1 },
      { stat: 'spell points', tier: 4 },
    ],
  },
  {
    id: 'healer-support',
    name: 'Positive / Aura Healer',
    buildType: 'Caster',
    weaponStyle: 'Stick and Orb',
    isCaster: true,
    description: 'Raid/R10 healer: Positive Spell Crit Chance & Spellpower first, then MRR/Absorbs > PRR, Constitution, Positive Crit Damage, Heal Skill, and Healing Amp.',
    defaultMainStat: 'Wisdom',
    defaultElements: ['positive'],
    defaultSchools: [],
    priorities: [
      { stat: 'constitution', tier: 2 },
      { stat: 'mrr', tier: 2 },
      { stat: 'mrr cap', tier: 2 },
      { stat: 'fire absorption', tier: 2 },
      { stat: 'prr', tier: 3 },
      { stat: 'healing amplification', tier: 3 },
      { stat: 'fortification', tier: 3, cap: 220 },
      { stat: 'heal skill', tier: 3 },
      { stat: 'spell points', tier: 3 },
      { stat: 'hit points', tier: 3 },
      { stat: 'false life', tier: 4 },
    ],
  },
  {
    id: 'caster-shield',
    name: 'Shielded Caster (Stick + Shield)',
    buildType: 'Caster',
    weaponStyle: 'Stick and Shield',
    isCaster: true,
    armorRestriction: 'Medium',
    description: 'Armored / shielded caster (Favored Soul, Cleric, Bard, Eldritch Knight, Feydark/Shield builds): Spell Crit Chance & Spellpower with a Shield offhand for PRR/MRR and survivability.',
    defaultMainStat: 'Charisma',
    defaultElements: ['fire'],
    defaultSchools: ['evocation spelldc'],
    priorities: [
      { stat: 'prr', tier: 2 },
      { stat: 'mrr', tier: 2 },
      { stat: 'constitution', tier: 2 },
      { stat: 'fortification', tier: 3, cap: 220 },
      { stat: 'spell points', tier: 4 },
      { stat: 'fire absorption', tier: 4 },
    ],
  },
  {
    id: 'hybrid-spellsword',
    name: 'Hybrid Spellsword / EK (SWF + Orb)',
    buildType: 'Melee',
    weaponStyle: 'Single Weapon Fighting',
    weaponDamageType: 'Slashing',
    offhandStyle: 'Orb',
    armorRestriction: 'Light',
    mainHandLabel: '1H Melee Weapon',
    offhandLabel: 'Orb',
    isCaster: true,
    description: 'Eldritch Knight / Spellsword (1H Weapon + Orb): blends Melee Power and Doublestrike with Deception, Fort Bypass, 310% Fortification, and imbue element spellpower.',
    defaultMainStat: 'Intelligence',
    defaultElements: ['electric'],
    defaultSchools: [],
    priorities: [
      { stat: 'doublestrike', tier: 1 },
      { stat: 'melee power', tier: 1 },
      { stat: 'constitution', tier: 2 },
      { stat: 'deadly', tier: 2 },
      { stat: 'deception', tier: 2 },
      { stat: 'sneak attack damage', tier: 2 },
      { stat: 'armor piercing', tier: 2 },
      { stat: 'melee alacrity', tier: 2 },
      { stat: 'fortification', tier: 2, cap: 310 },
      { stat: 'imbue dice', tier: 3 },
      { stat: 'seeker', tier: 3 },
      { stat: 'prr', tier: 3 },
      { stat: 'mrr', tier: 3 },
    ],
  },
];

export interface ArchetypeBuildOptions {
  archetype: ArchetypePreset;
  elements: string[];
  schools: string[];
  mainStat: string;
  includeSpellLore?: boolean;
  includeSurvivability?: boolean;
}

export function composeArchetypePriorities(
  opts: ArchetypeBuildOptions
): main.StatPriorityEntry[] {
  const lanes = emptyLanes();
  const seen = new Set<string>();

  const pushUnique = (tier: Tier, stat: string, cap?: number) => {
    const key = stat.trim().toLowerCase();
    if (!key || seen.has(key)) return;
    seen.add(key);
    lanes[tier].push(cap !== undefined ? { stat: key, cap } : { stat: key });
  };

  // Place selected element spellpower + DC schools at Tier 1 (or Tier 2 for hybrid)
  const elemTier: Tier = opts.archetype.id === 'hybrid-spellsword' ? 2 : 1;
  for (const el of opts.elements) {
    const clean = el.trim().toLowerCase();
    if (!clean) continue;
    pushUnique(
      opts.archetype.id === 'warlock-eb' ? 3 : elemTier,
      `${clean} spellpower`
    );
  }
  for (const sc of opts.schools) {
    pushUnique(1, sc.trim().toLowerCase());
  }

  // Main stat
  if (opts.mainStat.trim()) {
    pushUnique(
      opts.archetype.id === 'tank-vanguard' ? 1 : 2,
      opts.mainStat.trim().toLowerCase()
    );
  }

  // Archetype core stats
  for (const p of opts.archetype.priorities) {
    pushUnique(p.tier, p.stat, p.cap);
  }

  // Optional Spell Lore & Spell Crit Damage for selected elements.
  // Nukers and Healers prioritize Spell Crit Chance (Lore) in Tier 1 so
  // sentient filigrees and gear focus on crit chance alongside spellpower.
  if (opts.includeSpellLore !== false && opts.elements.length > 0) {
    const loreTier: Tier =
      opts.archetype.id === 'hybrid-spellsword'
        ? 3
        : opts.archetype.id === 'caster-nuker' || opts.archetype.id === 'healer-support'
          ? 1
          : 2;
    const critDmgTier: Tier = opts.archetype.id === 'hybrid-spellsword' ? 3 : 2;
    for (const el of opts.elements) {
      const clean = el.trim().toLowerCase();
      if (!clean) continue;
      pushUnique(loreTier, `${clean} spelllore`);
      pushUnique(critDmgTier, `${clean} spellcriticaldamage`);
    }
  }

  // Baseline survivability baseline in lower tiers (avoiding overriding core choices)
  if (opts.includeSurvivability !== false) {
    const isRepair = opts.elements.includes('repair') && opts.elements.length === 1;
    pushUnique(3, 'constitution');
    pushUnique(4, 'prr');
    pushUnique(4, 'mrr');
    pushUnique(4, isRepair ? 'repair amplification' : 'healing amplification');
    pushUnique(5, 'fortification');
    pushUnique(5, 'all saves');
  }

  return serializePriorities(lanes);
}

export interface ArchetypeApplyResult {
  next: main.StatPriorityEntry[];
  placed: string[];
  conflicts: { stat: string; existingTier: Tier }[];
  existingStats: string[];
  mode: 'merge' | 'replace';
}

export function applyArchetypePriorities(
  current: main.StatPriorityEntry[] | undefined,
  desired: main.StatPriorityEntry[],
  mode: 'merge' | 'replace'
): ArchetypeApplyResult {
  if (mode === 'replace') {
    const lanes = emptyLanes();
    const placed: string[] = [];
    for (const entry of desired) {
      const tier = Math.min(5, Math.max(1, entry.tier ?? 1)) as Tier;
      if (findTier(lanes, entry.stat)) continue;
      if (!canAddStat(lanes, entry.stat).ok) continue;
      lanes[tier].push(
        entry.cap && entry.cap > 0 ? { stat: entry.stat, cap: entry.cap } : { stat: entry.stat }
      );
      placed.push(entry.stat);
    }
    return {
      next: serializePriorities(lanes),
      placed,
      conflicts: [],
      existingStats: [],
      mode,
    };
  }

  const lanes = hydrateLanes(current);
  const placed: string[] = [];
  const conflicts: { stat: string; existingTier: Tier }[] = [];
  const existingStats: string[] = [];

  for (const entry of desired) {
    const stat = entry.stat.trim().toLowerCase();
    const desiredTier = Math.min(5, Math.max(1, entry.tier ?? 1)) as Tier;
    const existingTier = findTier(lanes, stat);
    if (existingTier) {
      if (existingTier !== desiredTier) {
        conflicts.push({ stat, existingTier });
        existingStats.push(stat);
      }
      continue;
    }
    if (!canAddStat(lanes, stat).ok) continue;
    lanes[desiredTier].push(entry.cap && entry.cap > 0 ? { stat, cap: entry.cap } : { stat });
    placed.push(stat);
  }

  return {
    next: serializePriorities(lanes),
    placed,
    conflicts,
    existingStats,
    mode,
  };
}
