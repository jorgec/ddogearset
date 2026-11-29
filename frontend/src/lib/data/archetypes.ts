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
  armorRestriction?: string;
  offhandStyle?: string;
  swashbuckling?: boolean;
  runearmUse?: boolean;
  isCaster?: boolean;
  description: string;
  defaultMainStat: string;
  defaultElements?: string[];
  defaultSchools?: string[];
  priorities: { stat: string; tier: Tier; cap?: number }[];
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
    name: 'Melee DPS (TWF / THF)',
    buildType: 'Melee',
    weaponStyle: 'Two Weapon Fighting',
    description: 'High physical damage, doublestrike, critical accuracy, and melee speed.',
    defaultMainStat: 'Strength',
    priorities: [
      { stat: 'melee power', tier: 1 },
      { stat: 'doublestrike', tier: 1 },
      { stat: 'seeker', tier: 2 },
      { stat: 'armor piercing', tier: 2 },
      { stat: 'deadly', tier: 3 },
      { stat: 'accuracy', tier: 3 },
      { stat: 'melee alacrity', tier: 3 },
      { stat: 'deception', tier: 4 },
    ],
  },
  {
    id: 'melee-weapon-focused',
    name: 'Melee (Weapon Profile)',
    buildType: 'Melee',
    weaponStyle: 'Two Handed Fighting',
    description: 'Scores Weapon 1 base dice, threat range, and critical multiplier alongside melee power.',
    defaultMainStat: 'Strength',
    priorities: [
      { stat: 'melee power', tier: 1 },
      { stat: 'doublestrike', tier: 1 },
      { stat: 'weapon base damage', tier: 2 },
      { stat: 'critical multiplier', tier: 3 },
      { stat: 'critical threat range', tier: 3 },
      { stat: 'seeker', tier: 4 },
      { stat: 'armor piercing', tier: 4 },
    ],
  },
  {
    id: 'swashbuckler-swf',
    name: 'Swashbuckler / Bard SWF',
    buildType: 'Melee',
    weaponStyle: 'Single Weapon Fighting',
    offhandStyle: 'Buckler',
    swashbuckling: true,
    armorRestriction: 'Light',
    description: 'Single-weapon speed with buckler offhand, critical damage, and Charisma/DC support.',
    defaultMainStat: 'Charisma',
    defaultElements: ['sonic'],
    defaultSchools: ['enchantment spelldc'],
    priorities: [
      { stat: 'melee power', tier: 1 },
      { stat: 'doublestrike', tier: 1 },
      { stat: 'seeker', tier: 2 },
      { stat: 'armor piercing', tier: 2 },
      { stat: 'melee alacrity', tier: 3 },
      { stat: 'dodge', tier: 3 },
      { stat: 'deadly', tier: 4 },
    ],
  },
  {
    id: 'unarmed-monk',
    name: 'Unarmed Monk',
    buildType: 'Melee',
    weaponStyle: 'Two Weapon Fighting',
    armorRestriction: 'Cloth',
    description: 'Cloth/centered physical damage, high dodge cap, and stunning tactics.',
    defaultMainStat: 'Wisdom',
    priorities: [
      { stat: 'melee power', tier: 1 },
      { stat: 'doublestrike', tier: 1 },
      { stat: 'stunning', tier: 2 },
      { stat: 'seeker', tier: 2 },
      { stat: 'dodge', tier: 3 },
      { stat: 'melee alacrity', tier: 3 },
      { stat: 'armor piercing', tier: 4 },
    ],
  },
  {
    id: 'tank-vanguard',
    name: 'Raid Tank (Heavy / Shield)',
    buildType: 'Tank',
    weaponStyle: 'Sword and Board',
    armorRestriction: 'Heavy',
    description: 'Maximizes effective HP, PRR/MRR, fortification, saves, and healing amplification.',
    defaultMainStat: 'Constitution',
    priorities: [
      { stat: 'hit points', tier: 1 },
      { stat: 'prr', tier: 1 },
      { stat: 'mrr', tier: 1 },
      { stat: 'armor class', tier: 2 },
      { stat: 'fortification', tier: 2 },
      { stat: 'healing amplification', tier: 2 },
      { stat: 'all saves', tier: 3 },
      { stat: 'mrr cap', tier: 3 },
    ],
  },
  {
    id: 'ranged-bow',
    name: 'Ranged Archer (Bow)',
    buildType: 'Ranged',
    weaponStyle: 'Bow',
    armorRestriction: 'Light',
    description: 'Longbow/shortbow DPS focusing on ranged power, doubleshot, and critical precision.',
    defaultMainStat: 'Dexterity',
    priorities: [
      { stat: 'ranged power', tier: 1 },
      { stat: 'doubleshot', tier: 1 },
      { stat: 'seeker', tier: 2 },
      { stat: 'armor piercing', tier: 2 },
      { stat: 'ranged alacrity', tier: 3 },
      { stat: 'deadly', tier: 3 },
      { stat: 'accuracy', tier: 4 },
      { stat: 'dodge', tier: 4 },
    ],
  },
  {
    id: 'ranged-inquisitive-artificer',
    name: 'Inquisitive / Repeater + Runearm',
    buildType: 'Ranged',
    weaponStyle: 'Dual Crossbow',
    runearmUse: true,
    armorRestriction: 'Light',
    description: 'Crossbow DPS paired with Runearm utility, doubleshot, and seeker.',
    defaultMainStat: 'Intelligence',
    priorities: [
      { stat: 'ranged power', tier: 1 },
      { stat: 'doubleshot', tier: 1 },
      { stat: 'seeker', tier: 2 },
      { stat: 'armor piercing', tier: 2 },
      { stat: 'ranged alacrity', tier: 3 },
      { stat: 'deadly', tier: 3 },
      { stat: 'accuracy', tier: 4 },
    ],
  },
  {
    id: 'caster-nuker',
    name: 'Elemental Nuker Caster',
    buildType: 'Caster',
    weaponStyle: 'Stick and Orb',
    isCaster: true,
    description: 'Single- or dual-element spellpower, lore, critical damage, and primary DC.',
    defaultMainStat: 'Charisma',
    defaultElements: ['fire'],
    defaultSchools: ['evocation spelldc'],
    priorities: [
      { stat: 'spell points', tier: 4 },
      { stat: 'mrr cap', tier: 4 },
    ],
  },
  {
    id: 'caster-dc',
    name: 'Crowd-Control / Instakill DC Caster',
    buildType: 'Caster',
    weaponStyle: 'Stick and Orb',
    isCaster: true,
    description: 'Prioritizes Spell DCs, All-Schools Universal DC, Spell Penetration, and casting stat.',
    defaultMainStat: 'Intelligence',
    defaultElements: ['negative'],
    defaultSchools: ['necromancy spelldc', 'enchantment spelldc', 'all spelldc'],
    priorities: [
      { stat: 'spell penetration', tier: 2 },
      { stat: 'spell focus mastery', tier: 2 },
      { stat: 'spell points', tier: 4 },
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
    description: 'Positive spellpower, Healing Lore, Positive Spell Crit, MRR/PRR, and Healing Amp.',
    defaultMainStat: 'Wisdom',
    defaultElements: ['positive', 'light'],
    defaultSchools: ['evocation spelldc'],
    priorities: [
      { stat: 'healing amplification', tier: 2 },
      { stat: 'spell points', tier: 3 },
      { stat: 'hit points', tier: 3 },
    ],
  },
  {
    id: 'hybrid-spellsword',
    name: 'Hybrid Spellsword / Eldritch Knight',
    buildType: 'Melee',
    weaponStyle: 'Two Weapon Fighting',
    isCaster: true,
    description: 'Blends melee power and doublestrike with imbue element spellpower and survivable defenses.',
    defaultMainStat: 'Intelligence',
    defaultElements: ['electric'],
    defaultSchools: [],
    priorities: [
      { stat: 'melee power', tier: 1 },
      { stat: 'doublestrike', tier: 1 },
      { stat: 'seeker', tier: 2 },
      { stat: 'armor piercing', tier: 3 },
      { stat: 'melee alacrity', tier: 3 },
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

  // Optional Spell Lore & Spell Crit Damage for selected elements
  if (opts.includeSpellLore !== false && opts.elements.length > 0) {
    const loreTier: Tier = opts.archetype.id === 'hybrid-spellsword' ? 3 : 2;
    for (const el of opts.elements) {
      const clean = el.trim().toLowerCase();
      if (!clean) continue;
      pushUnique(loreTier, `${clean} spelllore`);
      pushUnique(loreTier, `${clean} spellcriticaldamage`);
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
