import { describe, it, expect } from 'vitest';
import { main } from '../../../wailsjs/go/models';
import {
  computeRaidExcludedItems,
  normalizeRaidSelections,
  summarizeRaidSelections,
  buildTroveRaidSelections,
} from '../data/raidSelections';

function makeRaids(): main.CatalogRaidGroup[] {
  return [
    main.CatalogRaidGroup.createFrom({
      name: 'The Curse of Strahd',
      adventurePack: 'Ravenloft',
      minLevel: 29,
      maxLevel: 29,
      items: [
        { name: 'Shared Raid Sword', minLevel: 29, slots: ['Weapon1'], isMinor: false },
        { name: 'Strahd Trinket', minLevel: 29, slots: ['Trinket'], isMinor: true },
      ],
    }),
    main.CatalogRaidGroup.createFrom({
      name: 'Old Baba\'s Hut',
      adventurePack: 'Ravenloft',
      minLevel: 29,
      maxLevel: 29,
      items: [
        { name: 'Shared Raid Sword', minLevel: 29, slots: ['Weapon1'], isMinor: false },
        { name: 'Baba Ring', minLevel: 29, slots: ['Ring'], isMinor: false },
      ],
    }),
  ];
}

describe('raidSelections', () => {
  it('excludes nothing when selections are empty or mode is all', () => {
    const raids = makeRaids();
    expect(computeRaidExcludedItems(raids, {})).toEqual([]);
    const normalized = normalizeRaidSelections({
      'The Curse of Strahd': { mode: 'all', items: [] },
    });
    expect(normalized).toEqual({});
    expect(computeRaidExcludedItems(raids, normalized)).toEqual([]);
  });

  it('uses union inclusion for items appearing in multiple raids (Go parity)', () => {
    const raids = makeRaids();
    // Strahd is set to 'none' (excludes Shared Raid Sword & Strahd Trinket),
    // but Old Baba's Hut is omitted ('all'), so Shared Raid Sword stays allowed.
    const ex1 = computeRaidExcludedItems(raids, {
      'The Curse of Strahd': { mode: 'none', items: [] },
    });
    expect(ex1).toEqual(['Strahd Trinket']);

    // When BOTH raids disallow Shared Raid Sword, it becomes excluded.
    const ex2 = computeRaidExcludedItems(raids, {
      'The Curse of Strahd': { mode: 'none', items: [] },
      'Old Baba\'s Hut': { mode: 'choose', items: ['Baba Ring'] },
    });
    expect(ex2).toEqual(['Shared Raid Sword', 'Strahd Trinket']);
  });

  it('builds Trove-owned raid rules and accurate summaries', () => {
    const raids = makeRaids();
    const rules = buildTroveRaidSelections(raids, ['Strahd Trinket']);
    expect(rules['The Curse of Strahd'].mode).toBe('choose');
    expect(rules['The Curse of Strahd'].items).toEqual(['Strahd Trinket']);
    expect(rules['Old Baba\'s Hut'].mode).toBe('none');

    const summary = summarizeRaidSelections(raids, rules, 34);
    expect(summary.customRaids).toBe(1);
    expect(summary.noneRaids).toBe(1);
    expect(summary.allowedItems).toBe(1);
    expect(summary.totalItems).toBe(3);
    expect(summary.excludedItems).toBe(2);
  });
});
