import { describe, it, expect } from 'vitest';
import {
  hydrateLanes,
  serializePriorities,
  findTier,
  canAddStat,
  isValidCap,
  moveStatWithinTier,
  moveStatToTier,
  migrateLegacyCasterFields,
} from '../data/statPriorities';

describe('statPriorities', () => {
  it('hydrates and serializes tiers cleanly while rejecting duplicate across tiers', () => {
    const input = [
      { stat: 'melee power', tier: 1, min_floor: 200 },
      { stat: 'seeker', tier: 2, cap: 20 },
      { stat: 'melee power', tier: 3 }, // duplicate lowercase should be deduplicated
    ];
    const lanes = hydrateLanes(input as any);
    expect(lanes[1].map((c) => c.stat)).toEqual(['melee power']);
    expect(lanes[1][0].min_floor).toBe(200);
    expect(lanes[2].map((c) => c.stat)).toEqual(['seeker']);
    expect(lanes[3]).toEqual([]);

    const serialized = serializePriorities(lanes);
    expect(serialized).toHaveLength(2);
    expect(serialized[0]).toEqual({ stat: 'melee power', tier: 1, min_floor: 200 });
    expect(serialized[1]).toEqual({ stat: 'seeker', tier: 2, cap: 20 });
  });

  it('enforces canAddStat constraints for empty names and weapon damage mutual exclusion', () => {
    const lanes = hydrateLanes([{ stat: 'weapon base damage', tier: 1 }] as any);
    expect(findTier(lanes, 'weapon base damage')).toBe(1);
    expect(canAddStat(lanes, '').ok).toBe(false);
    expect(canAddStat(lanes, 'weapon damage').ok).toBe(false);
    expect(canAddStat(lanes, 'base damage dice').ok).toBe(false);
    expect(canAddStat(lanes, 'doublestrike').ok).toBe(true);
  });

  it('validates positive integer caps', () => {
    expect(isValidCap('15')).toBe(true);
    expect(isValidCap('0')).toBe(false);
    expect(isValidCap('-3')).toBe(false);
    expect(isValidCap('abc')).toBe(false);
    expect(isValidCap('')).toBe(false);
  });

  it('moves stats within a tier and across tiers cleanly', () => {
    let lanes = hydrateLanes([
      { stat: 'melee power', tier: 1 },
      { stat: 'doublestrike', tier: 1 },
      { stat: 'seeker', tier: 2 },
    ] as any);

    lanes = moveStatWithinTier(lanes, 1, 'doublestrike', -1);
    expect(lanes[1].map((c) => c.stat)).toEqual(['doublestrike', 'melee power']);

    // Out-of-bounds move is a safe no-op.
    lanes = moveStatWithinTier(lanes, 1, 'doublestrike', -1);
    expect(lanes[1].map((c) => c.stat)).toEqual(['doublestrike', 'melee power']);

    lanes = moveStatToTier(lanes, 1, 'doublestrike', 3);
    expect(lanes[1].map((c) => c.stat)).toEqual(['melee power']);
    expect(lanes[3].map((c) => c.stat)).toEqual(['doublestrike']);
  });

  it('migrates legacy caster fields into Tier 1 once without duplicating existing stats', () => {
    const res = migrateLegacyCasterFields(
      [{ stat: 'fire spellpower', tier: 2 }] as any,
      ['fire spellpower', 'cold spellpower'],
      ['evocation spelldc']
    );
    expect(res.migrated).toBe(2);
    expect(res.priorities.some((p) => p.stat === 'cold spellpower' && p.tier === 1)).toBe(true);
    expect(res.priorities.some((p) => p.stat === 'evocation spelldc' && p.tier === 1)).toBe(true);
  });
});
