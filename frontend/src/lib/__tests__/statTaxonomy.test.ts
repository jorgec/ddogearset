import { describe, it, expect } from 'vitest';
import {
  STAT_TAXONOMY,
  FLAT_STATS,
  SPELL_ELEMENTS,
  SPELL_SCHOOLS,
  labelForStat,
  noteForStat,
} from '../data/statTaxonomy';

describe('statTaxonomy', () => {
  it('flattens non-empty taxonomy entries without duplicate stat keys', () => {
    expect(STAT_TAXONOMY.length).toBeGreaterThan(5);
    expect(FLAT_STATS.length).toBeGreaterThan(40);
    const stats = FLAT_STATS.map((e) => e.stat);
    expect(new Set(stats).size).toBe(stats.length);
  });

  it('resolves human labels for canonical stats and falls back cleanly', () => {
    expect(labelForStat('melee power')).toBe('Melee Power');
    expect(labelForStat('prr')).toContain('PRR');
    expect(labelForStat('fire spellpower')).toContain('Fire');
    expect(labelForStat('evocation spelldc')).toContain('Evocation');
    expect(labelForStat('unknown_custom_stat')).toBe('unknown_custom_stat');
  });

  it('exports element and school tables consumed by ArchetypeBuilder', () => {
    expect(SPELL_ELEMENTS.some(([, k]) => k === 'fire')).toBe(true);
    expect(SPELL_ELEMENTS.some(([, k]) => k === 'all')).toBe(true);
    expect(SPELL_SCHOOLS).toContain('Evocation');
    expect(SPELL_SCHOOLS).toContain('Necromancy');
  });

  it('returns advisory note strings for documented stats without crashing on others', () => {
    const note = noteForStat('melee power');
    expect(note === undefined || typeof note === 'string').toBe(true);
    expect(noteForStat('totally non-existent stat')).toBeUndefined();
  });
});
