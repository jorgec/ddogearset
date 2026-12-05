import { describe, it, expect } from 'vitest';
import { defaultConfig } from '../store';
import { main } from '../../../wailsjs/go/models';
import {
  isDDOBuildPath,
  parseCustomBreakpoints,
  applyDDOBuildEntryToConfig,
  prepareConfigForShareOrExport,
} from '../data/ecosystem';

describe('Phase P3-2 ecosystem helpers', () => {
  it('detects .DDOBuild file paths case-insensitively', () => {
    expect(isDDOBuildPath('/Users/test/Endgame Monk.DDOBuild')).toBe(true);
    expect(isDDOBuildPath('C:\\Builds\\wizard.ddobuild ')).toBe(true);
    expect(isDDOBuildPath('/tmp/trove_export.csv')).toBe(false);
    expect(isDDOBuildPath(null)).toBe(false);
  });

  it('parses, clamps, deduplicates, sorts, and caps ladder breakpoints', () => {
    expect(parseCustomBreakpoints('36, 5, 15, 5, 99, 0, abc, 10, 20, 29, 32')).toEqual([
      1, 5, 10, 15, 20, 29,
    ]);
    expect(parseCustomBreakpoints('29; 15 36')).toEqual([15, 29, 36]);
    expect(parseCustomBreakpoints('99')).toEqual([36]);
    expect(parseCustomBreakpoints('')).toEqual([]);
  });

  it('applies imported DDOBuild profile, gear, and baselines without dropping existing Trove inventory', () => {
    const base = defaultConfig();
    base.owned_item_names = ['Owned Item A', 'Owned Item B'];

    const entry = main.DDOBuildGearEntry.createFrom({
      lifeName: 'Yings Monk',
      gearsetName: 'Standard',
      clampedLevel: 34,
      inferredBuildType: 'Melee',
      inferredWeaponStyle: 'Two Weapon Fighting',
      inferredOffhandStyle: 'None',
      inferredArmorRestrictions: ['Cloth'],
      inferredRequireCentered: true,
      inferredRunearmUse: false,
      minorArtifactSlot: 'Ring',
      minorArtifactFiligreeSlots: 4,
      equipped: {
        Helmet: "Legendary Dread Stalker's Skullcap",
        Weapon1: 'Legendary Handwraps of the Flame',
      },
      augments: {
        Helmet: { Green: 'Sapphire of Greater Heroism' },
      },
      filigrees: {
        weapon: ['Dreadbringer: +3 Melee Power'],
        artifact: ['Treachery: +3 Melee Power'],
      },
    });

    const baselines = [
      main.BaselineBonus.createFrom({
        stat: 'hit points',
        bonus_type: 'Past Life',
        value: 30,
        source: 'Past Life: Barbarian (x3)',
      }),
    ];

    const applied = applyDDOBuildEntryToConfig(base, entry, {
      applyProfile: true,
      applyGear: true,
      baselines,
    });

    expect(applied.gearset_name).toBe('Yings Monk - Standard');
    expect(applied.require_centered).toBe(true);
    expect(applied.armor_restrictions).toEqual(['Cloth']);
    expect(applied.pre_equipped?.Helmet).toBe("Legendary Dread Stalker's Skullcap");
    expect(applied.pre_filled_filigrees?.weapon).toEqual(['Dreadbringer: +3 Melee Power']);
    expect(applied.baseline_bonuses).toHaveLength(1);
    expect(applied.owned_item_names).toEqual(['Owned Item A', 'Owned Item B']);
  });

  it('hydrates solved slots into share/export payload without mutating original config', () => {
    const cfg = defaultConfig();
    const solved = main.ResultPayload.createFrom({
      success: true,
      timeTaken: 1,
      gearSet: { Helmet: 'Solved Helm' },
      slots: {
        Helmet: {
          location: 'Quest',
          item: { name: 'Solved Helm', ml: 32, is_raid: false, pack: 'Saltmarsh', minor: false },
          augments: [{ color: 'Green', name: 'Sapphire of Heavy Fortification', buffs: [] }],
          filigrees: [],
          set_bonus_contributions: [],
        },
      },
    });

    const hydrated = prepareConfigForShareOrExport(cfg, solved);
    expect(hydrated.pre_equipped?.Helmet).toBe('Solved Helm');
    expect(cfg.pre_equipped?.Helmet).toBeUndefined();
  });
});
