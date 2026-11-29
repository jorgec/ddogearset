import { describe, it, expect } from 'vitest';
import { HARNESS_TILES, HARNESS_GEAR_SLOTS, isWeapon2Locked, rarityClass } from '../harness';

describe('harness', () => {
  it('defines 14 distinct gear slots across 15 layout tiles', () => {
    expect(HARNESS_TILES).toHaveLength(15);
    expect(HARNESS_GEAR_SLOTS).toHaveLength(14);
    expect(new Set(HARNESS_GEAR_SLOTS).size).toBe(14);
  });

  it('unlocks Weapon2 for SWF + Swashbuckling even with Empty/Orb offhand, and for Runearm styles', () => {
    expect(
      isWeapon2Locked({
        build_type: 'Melee',
        weapon_style: 'Two Handed Fighting',
        swashbuckling: false,
        offhand_style: 'Empty',
        runearm_use: false,
      })
    ).toBe(true);

    expect(
      isWeapon2Locked({
        build_type: 'Melee',
        weapon_style: 'Single Weapon Fighting',
        swashbuckling: false,
        offhand_style: 'Empty',
        runearm_use: false,
      })
    ).toBe(true);

    expect(
      isWeapon2Locked({
        build_type: 'Melee',
        weapon_style: 'Single Weapon Fighting',
        swashbuckling: true,
        offhand_style: 'Buckler',
        runearm_use: false,
      })
    ).toBe(false);

    expect(
      isWeapon2Locked({
        build_type: 'Ranged',
        weapon_style: 'Dual Crossbow',
        swashbuckling: false,
        offhand_style: '',
        runearm_use: false,
      })
    ).toBe(true);

    expect(
      isWeapon2Locked({
        build_type: 'Ranged',
        weapon_style: 'Dual Crossbow',
        swashbuckling: false,
        offhand_style: '',
        runearm_use: true,
      })
    ).toBe(false);

    expect(
      isWeapon2Locked({
        build_type: 'Tank',
        weapon_style: 'Two Handed Fighting',
        swashbuckling: false,
        offhand_style: '',
        runearm_use: false,
      })
    ).toBe(false);
  });

  it('classifies item rarity styling by prefix or minimum level', () => {
    expect(rarityClass('Legendary Belt of Might', 29)).toBe('text-gold');
    expect(rarityClass('Some Item', 32)).toBe('text-gold');
    expect(rarityClass('Epic Ring', 20)).toBe('text-[#A78BFA]');
    expect(rarityClass('Heroic Cloak', 15)).toBe('text-vellum');
  });
});
