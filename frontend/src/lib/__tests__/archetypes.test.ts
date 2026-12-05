import { describe, it, expect } from 'vitest';
import {
  ARCHETYPE_PRESETS,
  composeArchetypePriorities,
  applyArchetypePriorities,
  weaponTypesForMartialStyle,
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

  it('reflects endgame gearing-at-cap & filigree priorities across templates', () => {
    const melee = ARCHETYPE_PRESETS.find((p) => p.id === 'melee-dps')!;
    const meleeOut = composeArchetypePriorities({
      archetype: melee,
      elements: [],
      schools: [],
      mainStat: 'Strength',
    });
    expect(meleeOut.find((p) => p.stat === 'deception')?.tier).toBe(2);
    expect(meleeOut.find((p) => p.stat === 'fortification')).toEqual({
      stat: 'fortification',
      tier: 2,
      cap: 310,
    });
    expect(meleeOut.find((p) => p.stat === 'seeker')?.tier).toBeGreaterThanOrEqual(3);

    const ranged = ARCHETYPE_PRESETS.find((p) => p.id === 'ranged-bow')!;
    const rangedOut = composeArchetypePriorities({
      archetype: ranged,
      elements: [],
      schools: [],
      mainStat: 'Dexterity',
    });
    expect(rangedOut.find((p) => p.stat === 'fortification')).toEqual({
      stat: 'fortification',
      tier: 2,
      cap: 220,
    });
    expect(rangedOut.find((p) => p.stat === 'deception')?.tier).toBe(2);

    const healer = ARCHETYPE_PRESETS.find((p) => p.id === 'healer-support')!;
    const healerOut = composeArchetypePriorities({
      archetype: healer,
      elements: ['positive'],
      schools: [],
      mainStat: 'Wisdom',
      includeSpellLore: true,
    });
    expect(healerOut.find((p) => p.stat === 'positive spelllore')?.tier).toBe(1);
    expect(healerOut.find((p) => p.stat === 'positive spellpower')?.tier).toBe(1);
    expect(healerOut.find((p) => p.stat === 'mrr')?.tier).toBe(2);

    const nuker = ARCHETYPE_PRESETS.find((p) => p.id === 'caster-nuker')!;
    const nukerOut = composeArchetypePriorities({
      archetype: nuker,
      elements: ['fire'],
      schools: ['evocation spelldc'],
      mainStat: 'Charisma',
      includeSpellLore: true,
    });
    expect(nukerOut.find((p) => p.stat === 'fire spelllore')?.tier).toBe(1);
  });

  it('includes SWF + Rune Arm and SWF + Shield templates and specifies melee main-hand/offhand details', () => {
    const swfRunearm = ARCHETYPE_PRESETS.find((p) => p.id === 'swf-runearm');
    expect(swfRunearm).toBeDefined();
    expect(swfRunearm?.weaponStyle).toBe('Single Weapon Fighting');
    expect(swfRunearm?.offhandStyle).toBe('Runearm');
    expect(swfRunearm?.runearmUse).toBe(true);

    const swfShield = ARCHETYPE_PRESETS.find((p) => p.id === 'swf-shield');
    expect(swfShield).toBeDefined();
    expect(swfShield?.weaponStyle).toBe('Single Weapon Fighting');
    expect(swfShield?.offhandStyle).toBe('Shield');

    const meleePresets = ARCHETYPE_PRESETS.filter((p) => p.buildType === 'Melee');
    for (const preset of meleePresets) {
      expect(preset.weaponDamageType).toBeTruthy();
      expect(preset.mainHandLabel).toBeTruthy();
      expect(preset.offhandLabel).toBeTruthy();
      if (preset.weaponStyle === 'Single Weapon Fighting') {
        expect(preset.offhandStyle).toBeTruthy();
      }
    }
  });

  it('returns exact weapon-type options for martial fighting styles and empty for casters', () => {
    expect(weaponTypesForMartialStyle('Melee', 'Two Handed Fighting')).toContain('Falchion');
    expect(weaponTypesForMartialStyle('Melee', 'Two Weapon Fighting')).toContain('Kukri');
    expect(weaponTypesForMartialStyle('Melee', 'Single Weapon Fighting', true)).not.toContain('Longsword');
    expect(weaponTypesForMartialStyle('Ranged', 'Bow')).toEqual(['Longbow', 'Shortbow']);
    expect(weaponTypesForMartialStyle('Caster', 'Stick and Orb')).toEqual([]);
  });

  it('includes a Shielded Caster (Stick + Shield) template', () => {
    const casterShield = ARCHETYPE_PRESETS.find((p) => p.id === 'caster-shield');
    expect(casterShield).toBeDefined();
    expect(casterShield?.buildType).toBe('Caster');
    expect(casterShield?.weaponStyle).toBe('Stick and Shield');
    expect(casterShield?.isCaster).toBe(true);
  });
});
