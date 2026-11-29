import { describe, it, expect, beforeEach } from 'vitest';
import { get } from 'svelte/store';
import {
  configStore,
  defaultConfig,
  hydratedSlots,
  hydrateConfigFromSlots,
  toggleSlotLock,
  excludeItem,
  isItemExcluded,
  computeExcludedPacks,
} from '../store';
import { appdb, main } from '../../../wailsjs/go/models';

describe('store', () => {
  beforeEach(() => {
    configStore.set(defaultConfig());
    hydratedSlots.set(new Set());
  });

  it('initializes Phase P2 and P3-1 fields in defaultConfig()', () => {
    const cfg = defaultConfig();
    expect(cfg.top_k).toBe(1);
    expect(cfg.diversity_min_diff).toBe(2);
    expect(cfg.compare_paradigms).toBe(false);
    expect(cfg.raid_selections).toEqual({});
    expect(cfg.enable_set_augments).toBe(true);
    expect(cfg.enable_inline_augments).toBe(true);
    expect(cfg.prevent_augment_ml_bump).toBe(false);
    expect(cfg.owned_preference_mode).toBe('all');
    expect(cfg.armor_restrictions).toEqual([]);
    expect(cfg.max_asf).toBeUndefined();
    expect(cfg.baseline_bonuses).toEqual([]);
  });

  it('hydrates slots without clobbering manual locks and handles Toggle Lock / Exclude', () => {
    configStore.update((c) => Object.assign(c, { pre_equipped: { Helmet: 'Locked Helm' } }));
    const hydrated = hydrateConfigFromSlots(get(configStore), {
      Helmet: {
        location: '',
        item: { name: 'Solved Helm', ml: 32, is_raid: false, pack: null, minor: false },
        augments: [],
        filigrees: [],
        set_bonus_contributions: [],
      },
      Belt: {
        location: '',
        item: { name: 'Solved Belt', ml: 32, is_raid: false, pack: null, minor: false },
        augments: [{ color: 'Blue', name: 'Sapphire of Defense', buffs: [] }],
        filigrees: [],
        set_bonus_contributions: [],
      },
    });
    expect(hydrated?.pre_equipped.Helmet).toBe('Locked Helm');
    expect(hydrated?.pre_equipped.Belt).toBe('Solved Belt');
    expect(hydrated?.pre_filled_augments.Belt.Blue).toBe('Sapphire of Defense');

    toggleSlotLock('Ring_1', 'Test Ring');
    expect(get(configStore).pre_equipped.Ring_1).toBe('Test Ring');
    toggleSlotLock('Ring_1', 'Test Ring');
    expect(get(configStore).pre_equipped.Ring_1).toBeUndefined();

    // Excluding a hydrated slot releases pre_equipped automatically.
    configStore.update((c) => Object.assign(c, { pre_equipped: { Cloak: 'Cloak A', Boots: 'Boots B' } }));
    hydratedSlots.set(new Set(['Cloak']));
    excludeItem('Cloak A');
    expect(isItemExcluded(get(configStore).excluded_items, 'cloak a')).toBe(true);
    expect(get(configStore).pre_equipped.Cloak).toBeUndefined();
    expect(get(configStore).pre_equipped.Boots).toBe('Boots B');
  });

  it('computes excluded packs consistently in all_except vs only_owned mode', () => {
    const packs = [
      main.CatalogPackInfo.createFrom({ name: 'Vecna Unleashed', itemCount: 50, isExpansion: true }),
      main.CatalogPackInfo.createFrom({ name: 'Isle of Dread', itemCount: 80, isExpansion: true }),
      main.CatalogPackInfo.createFrom({ name: 'Free Pack', itemCount: 10, isExpansion: false }),
    ];

    const allExcept = appdb.AccountContentPrefs.createFrom({
      mode: 'all_except',
      packOwned: { 'Vecna Unleashed': false, 'Isle of Dread': true },
    });
    expect(computeExcludedPacks(packs, allExcept)).toEqual(['Vecna Unleashed']);

    const onlyOwned = appdb.AccountContentPrefs.createFrom({
      mode: 'only_owned',
      packOwned: { 'Isle of Dread': true },
    });
    expect(computeExcludedPacks(packs, onlyOwned)).toEqual(['Vecna Unleashed', 'Free Pack']);
  });
});
