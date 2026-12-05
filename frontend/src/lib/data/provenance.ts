export function rareSourceLabel(source?: string | null): string {
  switch (source) {
    case 'rare_drop':
      return 'Rare Loot-Table Drop';
    case 'catalyst_crafting':
      return 'Catalyst Crafting (requires rare Abyssal/Deep Catalyst)';
    case 'nebula_fragment':
      return 'Nebula Fragment Upgrade (Lahar)';
    case 'rare_ingredient':
      return 'Requires Rare Base Item (e.g., Golden Age)';
    case 'raid_memento':
      return 'Lamordia Raid Memento (counts toward Max Raid Items)';
    case 'raid_augment':
      return 'Soulforge / Raid Set Augment (Threads of Fate)';
    case 'dino_raid':
      return 'Isle of Dread Raid Ingredient (Horn / Set Bonus)';
    case 'ritual_altar_raid':
      return 'Ritual Table / Augmentation Altar Unseal';
    case 'legacy_raid_craft':
      return 'Legacy Raid Crafting (Green Steel / Thunder-Forged / Alchemical)';
    case 'override':
      return 'Curated Rare Override';
    default:
      return 'Rare Drop / Rare-Crafted';
  }
}
