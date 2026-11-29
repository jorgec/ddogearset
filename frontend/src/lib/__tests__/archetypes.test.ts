import { describe, it, expect } from 'vitest';
import {
  ARCHETYPE_PRESETS,
  composeArchetypePriorities,
  applyArchetypePriorities,
} from '../data/archetypes';

describe('archetypes', () => {
  it('provides archetypes covering all four build types', () => {
    const buildTypes = new Set(ARCHETYPE_PRESETS.map((p) => p.buildType));
    expect(buildTypes.has('Melee')).toBe(true);
    expect(buildTypes.has('Ranged')).toBe(true);
    expect(buildTypes.has('Caster')).toBe(true);
    expect(buildTypes.has('Tank')).toBe(true);
    expect(ARCHETYPE_PRESETS.length).toBeGreaterThanOrEqual(9);
  });

  it('composes canonical caster priorities with element spellpower, lore, crit dmg, DC, and main stat', () => {
    const nuker = ARCHETYPE_PRESETS.find((p) => p.id === 'caster-nuker')!;
    const out = composeArchetypePriorities({
      archetype: nuker,
      elements: ['fire', 'light'],
      schools: ['evocation spelldc'],
      mainStat: 'Charisma',
      includeSpellLore: true,
      includeSurvivability: true,
    });
    const stats = out.map((p) => p.stat);
    expect(stats).toContain('fire spellpower');
    expect(stats).toContain('light spellpower');
    expect(stats).toContain('fire spelllore');
    expect(stats).toContain('fire spellcriticaldamage');
    expect(stats).toContain('evocation spelldc');
    expect(stats).toContain('charisma');
    expect(stats).toContain('constitution');
    // Unique across all tiers
    expect(new Set(stats).size).toBe(stats.length);
  });

  it('preserves existing tier assignments and reports conflicts in merge mode', () => {
    const current = [{ stat: 'melee power', tier: 3 }] as any;
    const desired = [
      { stat: 'melee power', tier: 1 },
      { stat: 'doublestrike', tier: 1 },
    ] as any;
    const mergeOutcome = applyArchetypePriorities(current, desired, 'merge');
    expect(mergeOutcome.conflicts).toEqual([{ stat: 'melee power', existingTier: 3 }]);
    expect(mergeOutcome.placed).toEqual(['doublestrike']);
    expect(mergeOutcome.next.find((p) => p.stat === 'melee power')?.tier).toBe(3);

    const replaceOutcome = applyArchetypePriorities(current, desired, 'replace');
    expect(replaceOutcome.conflicts).toEqual([]);
    expect(replaceOutcome.next.find((p) => p.stat === 'melee power')?.tier).toBe(1);
  });
});
