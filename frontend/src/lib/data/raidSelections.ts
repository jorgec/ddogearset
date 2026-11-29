import { main } from '../../../wailsjs/go/models';

export type RaidSelectionMode = 'all' | 'none' | 'choose';

export interface RaidRule {
  mode: RaidSelectionMode;
  items?: string[];
}

export function normalizeMode(raw: string | undefined): RaidSelectionMode {
  const m = (raw || '').trim().toLowerCase();
  if (m === 'none' || m === 'choose') return m;
  return 'all';
}

export function normalizeRaidSelections(
  selections: Record<string, main.RaidSelectionRule | RaidRule> | undefined
): Record<string, main.RaidSelectionRule> {
  const out: Record<string, main.RaidSelectionRule> = {};
  if (!selections) return out;
  for (const [raidName, rule] of Object.entries(selections)) {
    const mode = normalizeMode(rule?.mode);
    if (mode === 'all') continue;
    const items = mode === 'choose' ? Array.from(new Set(rule?.items ?? [])).sort() : [];
    out[raidName] = main.RaidSelectionRule.createFrom({ mode, items });
  }
  return out;
}

/**
 * Mirrors catalog_snapshot.go's expandRaidSelectionExclusions using union inclusion:
 * an item present in multiple raids is excluded ONLY if every raid containing it disallows it.
 */
export function computeRaidExcludedItems(
  raids: main.CatalogRaidGroup[],
  selections: Record<string, main.RaidSelectionRule | RaidRule> | undefined
): string[] {
  if (!selections || Object.keys(selections).length === 0 || raids.length === 0) {
    return [];
  }
  const seenInRaid = new Set<string>();
  const anyAllowed = new Set<string>();

  for (const raid of raids) {
    const rule = selections[raid.name];
    const mode = normalizeMode(rule?.mode);
    const chosen = mode === 'choose' ? new Set(rule?.items ?? []) : null;

    for (const item of raid.items ?? []) {
      seenInRaid.add(item.name);
      const allowed =
        mode === 'all' ||
        (mode === 'choose' && chosen !== null && chosen.has(item.name));
      if (allowed) {
        anyAllowed.add(item.name);
      }
    }
  }

  const excluded: string[] = [];
  for (const name of seenInRaid) {
    if (!anyAllowed.has(name)) {
      excluded.push(name);
    }
  }
  excluded.sort();
  return excluded;
}

export interface RaidSelectionSummary {
  totalRaids: number;
  allRaids: number;
  noneRaids: number;
  customRaids: number;
  allowedItems: number;
  totalItems: number;
  excludedItems: number;
  label: string;
}

export function summarizeRaidSelections(
  raids: main.CatalogRaidGroup[],
  selections: Record<string, main.RaidSelectionRule | RaidRule> | undefined,
  maxLevel?: number
): RaidSelectionSummary {
  const activeRaids =
    typeof maxLevel === 'number' && maxLevel > 0
      ? raids.filter((r) => (r.minLevel || 0) <= maxLevel)
      : raids;

  let allRaids = 0;
  let noneRaids = 0;
  let customRaids = 0;
  const seen = new Set<string>();
  const allowed = new Set<string>();

  for (const raid of activeRaids) {
    const rule = selections?.[raid.name];
    const mode = normalizeMode(rule?.mode);
    if (mode === 'none') noneRaids++;
    else if (mode === 'choose') customRaids++;
    else allRaids++;

    const chosen = mode === 'choose' ? new Set(rule?.items ?? []) : null;
    for (const it of raid.items ?? []) {
      if (typeof maxLevel === 'number' && maxLevel > 0 && it.minLevel > maxLevel) {
        continue;
      }
      seen.add(it.name);
      if (mode === 'all' || (mode === 'choose' && chosen?.has(it.name))) {
        allowed.add(it.name);
      }
    }
  }

  const totalRaids = activeRaids.length;
  const totalItems = seen.size;
  const allowedItems = allowed.size;
  const excludedItems = Math.max(0, totalItems - allowedItems);

  let label = 'All raids';
  if (totalRaids === 0 && selections && Object.keys(selections).length > 0) {
    const rules = Object.values(selections);
    const n = rules.filter((r) => normalizeMode(r.mode) === 'none').length;
    const c = rules.filter((r) => normalizeMode(r.mode) === 'choose').length;
    if (n > 0 || c > 0) {
      label = `${n} excluded · ${c} custom`;
    }
  } else if (noneRaids > 0 || customRaids > 0) {
    const parts: string[] = [];
    if (noneRaids === totalRaids && totalRaids > 0) {
      label = `0 items (${totalRaids} raids)`;
    } else {
      if (noneRaids > 0) parts.push(`${noneRaids} skipped`);
      if (customRaids > 0) parts.push(`${customRaids} custom`);
      label = `${parts.join(' · ')} (${allowedItems}/${totalItems} items)`;
    }
  }

  return {
    totalRaids,
    allRaids,
    noneRaids,
    customRaids,
    allowedItems,
    totalItems,
    excludedItems,
    label,
  };
}

export function buildTroveRaidSelections(
  raids: main.CatalogRaidGroup[],
  ownedNames: string[]
): Record<string, main.RaidSelectionRule> {
  const ownedSet = new Set(ownedNames.map((n) => n.trim().toLowerCase()).filter(Boolean));
  const next: Record<string, main.RaidSelectionRule> = {};
  for (const raid of raids) {
    const raidItems = raid.items ?? [];
    if (raidItems.length === 0) continue;
    const ownedInRaid = raidItems
      .filter((it) => ownedSet.has(it.name.trim().toLowerCase()))
      .map((it) => it.name);
    if (ownedInRaid.length === 0) {
      next[raid.name] = main.RaidSelectionRule.createFrom({ mode: 'none', items: [] });
    } else if (ownedInRaid.length < raidItems.length) {
      next[raid.name] = main.RaidSelectionRule.createFrom({ mode: 'choose', items: ownedInRaid });
    }
  }
  return next;
}
