import { writable, get } from 'svelte/store';
import { appdb, main } from '../../wailsjs/go/models';
import type { models } from '../../wailsjs/go/models';
import { isWeapon2Locked } from './harness';

// defaultConfig is the ONE definition of a fresh build's parameters.
//
// A factory, not a shared constant: the New button assigns the result straight
// into the store, and a shared object would let one reset's edits leak into the
// next. Returning a new object each call also keeps the nested pre_* containers
// from being aliased across resets.
export function defaultConfig(): main.OptimizationPayload {
    return ({
    gearset_name: "",
    max_level: 36,
    build_type: "Melee",
    weapon_style: "Two Weapon Fighting",
    swashbuckling: false,
    offhand_style: "None",
    // docs/HARD_REQUIRED_SLOTS_SPEC.md — Melee-only; empty/absent for every
    // other build_type (Ranged/Tank don't have a heuristic defined yet).
    weapon_damage_type: "",
    weapon_type: "",
    // docs/CASTER_WEAPON_SELECTION_SPEC.md — default true (the new intended
    // default); Caster-only, ignored otherwise. Deliberately not left
    // undefined: the Go field has no `omitempty`, so an explicit boolean must
    // always be sent to distinguish "opted out" (false) from "old saved file,
    // field absent" (which solver.py separately defaults to true).
    caster_restrict_weapon_families: true,
    caster_spellpowers: [],
    caster_schools: [],
    stat_priorities: [],
    armor_restriction: "Light",
    armor_restrictions: [] as string[],
    max_asf: undefined as number | undefined,
    min_max_dex: undefined as number | undefined,
    require_centered: false,
    reserved_minor_artifact_slot: "Ring",
    minor_artifact_filigree_slots: 5,
    weapon_filigree_slots: 10,
    exclude_gem_of_many_facets: false,
    exclude_rare_items: false,
    runearm_use: false,
    excluded_packs: [],
    excluded_items: [] as string[],
    // docs/TROVE_INVENTORY_IMPORT_SPEC.md — empty means unrestricted (today's
    // full-catalog behavior); populated only after LoadTroveInventory runs.
    owned_item_names: [] as string[],
    owned_preference_mode: "all",
    unowned_item_penalty: 0,
    raid_item_penalty: 0,
    raid_item_limit: 2,
    rare_item_limit: undefined as number | undefined,
    raid_augment_policy: "auto",
    rare_augment_policy: "auto",
    maximize_colorless_first: false,
    gear_preference: "balanced",
    enable_set_augments: true,
    enable_inline_augments: true,
    prevent_augment_ml_bump: false,
    baseline_bonuses: [] as main.BaselineBonus[],
    bonus_equivalence_rules: [] as main.BonusEquivalenceRule[],
    tier_slacks: {} as Record<number, number>,
    reserved_augment_slots: {} as Record<string, number>,
    enable_cross_slot_aug_repack: true,
    max_search_time: 60,
    top_k: 1,
    diversity_min_diff: 2,
    compare_paradigms: false,
    raid_selections: {} as Record<string, main.RaidSelectionRule>,
    is_dino_artifact: false,
    output_filename: "",
    pre_equipped: {} as Record<string, string>,
    pre_filled_augments: {} as Record<string, Record<string, string>>,
    pre_filled_filigrees: { weapon: [], artifact: [] } as { weapon: string[], artifact: string[] },
    checklist_owned: {} as Record<string, boolean>,
    calculate_only: false
} as unknown as main.OptimizationPayload);
}

export const configStore = writable<main.OptimizationPayload>(defaultConfig());

export interface ResultPayload {
    success: boolean;
    error?: string;
    timeTaken?: number;
    gearSet?: Record<string, string>;
    realizedStats?: Record<string, number>;
    activeSets?: string[];
    filigrees?: Record<string, string[]>;
    allEffects?: Record<string, string[]>;
    slots?: Record<string, SlotDetail>;
}

export interface SlotBuff {
    stat: string;
    bonus: string;
    value: number;
    status?: 'counted' | 'superseded';
    rawType?: string;
    rawTarget?: string;
}

export interface SlotAugment {
    color: string;
    name: string;
    buffs: SlotBuff[];
    isInline?: boolean;
    sets?: string[];
    suppressSetBonus?: boolean;
}

export interface SlotFiligree {
    name: string;
    buffs: SlotBuff[];
}

export interface SlotSetBonusContribution {
    set: string;
    pieces: number;
    buffs: SlotBuff[];
}

export interface SlotDetail {
    location: string;
    item: {
        name: string;
        file?: string;
        ml: number;
        is_raid: boolean;
        is_rare?: boolean;
        rare_source?: string;
        pack: string | null;
        minor: boolean;
        buffs?: SlotBuff[];
    };
    augments: SlotAugment[];
    filigrees: SlotFiligree[];
    set_bonus_contributions: SlotSetBonusContribution[];
}

export const resultStore = writable<main.ResultPayload | null>(null);

// Snapshot of stat_priorities taken immediately before the last stat-set apply,
// backing the single-step Undo offered in that apply's toast
// (docs/TIERED_SOLVER_FRONTEND_SPEC.md §6.4). It is overwritten by the next
// apply and cleared by any other priority-list mutation, so "Undo" always means
// "undo the last stat-set apply specifically" and never restores stale state.
export const statSetUndoSnapshot = writable<main.StatPriorityEntry[] | null>(null);

// Lowercased stat names to flash briefly in StatPriorityEditor after a stat-set
// apply, so the user can see at a glance which stats the set disagreed with
// without having to parse the toast text (§6.4).
export const highlightedStats = writable<string[]>([]);

export function flashStats(stats: string[], durationMs = 3000) {
    if (stats.length === 0) return;
    const lowered = stats.map(s => s.toLowerCase());
    highlightedStats.set(lowered);
    setTimeout(() => {
        highlightedStats.update(current =>
            current === lowered || current.join('|') === lowered.join('|') ? [] : current
        );
    }, durationMs);
}
// --- Trove inventory import state -------------------------------------------
// One shared store for both the solver-form accordion and the standalone
// Owned Items panel. This originally had two justifications; the dashboard
// redesign retired the first one:
//   1. (No longer applies) Both screens used to sit inside a
//      `{#if $currentTab === ...}` block, so each was destroyed and recreated
//      on every tab switch and component-local state could not survive it.
//      App.svelte now keeps every panel mounted and toggles visibility
//      instead (docs/DASHBOARD_REDESIGN_SPEC.md), so local state *would* now
//      survive — but reason 2 is the load-bearing one and is unchanged.
//   2. Loading a CSV from either screen must be visible from the other: the
//      accordion needs the owned-name set (items + augments, unfiltered
//      against the catalog — the solver itself does that matching) to
//      constrain RunOptimization, while the Owned Items screen needs the
//      catalog-matched item list to browse. A load in either place fetches
//      both shapes (see the two screens' loadTroveCSV functions) and writes
//      them here together, so whichever screen you check next already has
//      the same file loaded.
export interface TroveOwnedItem {
    name: string;
    minLevel: number;
    packId?: string;
    // Comma-joined when a name shows up under more than one character or
    // location in the CSV (see trove_inventory.go's troveNameInfo).
    character?: string;
    location?: string;
}

export interface TroveImportState {
    fileName: string;
    totalRows: number;
    // Item + augment names, unfiltered against DDOBuilderV2 — what the solver
    // constraint (configStore.owned_item_names) is built from.
    ownedNames: string[];
    // Catalog-matched items only — what the Owned Items screen browses.
    items: TroveOwnedItem[];
    // The actual on/off switch for the solver constraint. Defaults off;
    // loading a CSV turns it on (docs/TROVE_INVENTORY_IMPORT_SPEC.md).
    restrictToOwned: boolean;
}

export const troveImportStore = writable<TroveImportState>({
    fileName: '',
    totalRows: 0,
    ownedNames: [],
    items: [],
    restrictToOwned: false,
});

// True while a dropped CSV is being imported. Module-level, not component
// state, because both drop zones (the Owned Items panel and the configuration
// drawer's Trove section) show the same import and either one can start it.
export const troveImporting = writable<boolean>(false);

export const logsStore = writable<string[]>([]);
export const isParsing = writable(false);
export const isOptimizing = writable(false);
// docs/DASHBOARD_REDESIGN_SPEC.md — the old six-way `currentTab` is gone.
// Gear sockets, the vellum summary and the configuration drawer are now
// permanently on screen, so the only thing left to switch is which of the
// three right-column readouts is fronted. All three stay MOUNTED regardless
// (App.svelte toggles visibility rather than using `{#if}`), so none of them
// loses scroll position, in-flight fetches or local state when you look away.
export type RightPanel = 'console' | 'ownedItems' | 'itemSearch';
export const rightPanel = writable<RightPanel>('console');

// --- Dynamic catalog, account owned content & pinned A/B comparison ---------
export const catalogPacksStore = writable<main.CatalogPackInfo[]>([]);
export const catalogRaidsStore = writable<main.CatalogRaidGroup[]>([]);
export const ownedPacksStore = writable<appdb.AccountContentPrefs>(
    appdb.AccountContentPrefs.createFrom({ mode: 'all', packOwned: {} })
);

export interface PinnedVariantSnapshot {
    label: string;
    result: main.ResultPayload;
}
export const pinnedVariantStore = writable<PinnedVariantSnapshot | null>(null);

export const pendingDDOBuildPath = writable<string | null>(null);
export const lastImportedDDOBuildPath = writable<string>('');

export function computeExcludedPacks(
    packs: main.CatalogPackInfo[],
    prefs: appdb.AccountContentPrefs | null | undefined
): string[] {
    if (!prefs) return [];
    const map = prefs.packOwned ?? {};
    if (prefs.mode === 'only_owned') {
        return packs.filter((p) => map[p.name] !== true).map((p) => p.name);
    }
    const excluded = new Set<string>();
    for (const p of packs) {
        if (map[p.name] === false) excluded.add(p.name);
    }
    for (const [name, owned] of Object.entries(map)) {
        if (owned === false) excluded.add(name);
    }
    return Array.from(excluded).sort();
}

// The bottom configuration drawer (§5). Persisted so the app reopens the way
// you left it; defaults to open, since configuration is the primary input on
// a first run.
const DRAWER_KEY = 'ddo.drawerOpen';
const drawerInitial = typeof localStorage !== 'undefined'
    ? localStorage.getItem(DRAWER_KEY) !== 'false'
    : true;
export const drawerOpen = writable<boolean>(drawerInitial);
drawerOpen.subscribe((v) => {
    if (typeof localStorage !== 'undefined') localStorage.setItem(DRAWER_KEY, String(v));
});

// Computes hydrated pre_equipped/pre_filled_augments/pre_filled_filigrees from
// the current config plus the last known solved/loaded gearset's per-slot
// detail, filling in any slot/bucket the config doesn't already have an
// explicit value for. Used before any `calculate_only` RunOptimization call
// (GearsetEditor's "Calculate Stats", Summary's post-load recompute) so the
// solver locks in the actual equipped gearset instead of treating anything
// not manually picked in the editor as unequipped — see docs/ENGINEERING.md
// "Known Issues" for the destructive-clear bug this fixes.
export function hydrateConfigFromSlots(
    config: Pick<main.OptimizationPayload, 'pre_equipped' | 'pre_filled_augments' | 'pre_filled_filigrees'>,
    slots: Record<string, SlotDetail> | undefined
): Pick<main.OptimizationPayload, 'pre_equipped' | 'pre_filled_augments' | 'pre_filled_filigrees'> | null {
    if (!slots) return null;

    const preEquipped: Record<string, string> = { ...config.pre_equipped };
    // Keyed by slot -> augment color/type -> augment name or array of names.
    // We allow arrays so that if an item has multiple slots of the exact same color,
    // they aren't overwritten.
    const preFilledAugments: Record<string, Record<string, string | string[]>> = { ...config.pre_filled_augments };
    const preFilledFiligrees = {
        weapon: [...(config.pre_filled_filigrees?.weapon ?? [])],
        artifact: [...(config.pre_filled_filigrees?.artifact ?? [])],
    };

    for (const [slot, detail] of Object.entries(slots)) {
        if (!(slot in preEquipped)) {
            preEquipped[slot] = detail.item?.name;
        }
        if (!(slot in preFilledAugments) && detail.augments?.length) {
            const byColor: Record<string, string | string[]> = {};
            for (const a of detail.augments) {
                if (byColor[a.color]) {
                    if (Array.isArray(byColor[a.color])) {
                        (byColor[a.color] as string[]).push(a.name);
                    } else {
                        byColor[a.color] = [byColor[a.color] as string, a.name];
                    }
                } else {
                    byColor[a.color] = a.name;
                }
            }
            preFilledAugments[slot] = byColor;
        }
        if (slot === 'Weapon1' || slot === 'Weapon2') {
            if (preFilledFiligrees.weapon.length === 0 && detail.filigrees?.length) {
                preFilledFiligrees.weapon = detail.filigrees.map(f => f.name);
            }
        } else if (detail.item?.minor) {
            if (preFilledFiligrees.artifact.length === 0 && detail.filigrees?.length) {
                preFilledFiligrees.artifact = detail.filigrees.map(f => f.name);
            }
        }
    }

    return { pre_equipped: preEquipped, pre_filled_augments: preFilledAugments, pre_filled_filigrees: preFilledFiligrees };
}

// --- Toast notifications ---------------------------------------------------
// Lightweight in-app toast system used to confirm completion of user-triggered
// operations (save, load, calculate, hydrate, auto-solve, data update) since
// these run silently otherwise. Rendered by Toast.svelte, mounted once in App.svelte.
export interface ToastAction {
    label: string;
    onClick: () => void;
}

export interface ToastMessage {
    id: number;
    text: string;
    kind: 'success' | 'error' | 'info';
    // Actions turn a toast into a decision point (the Undo / Replace-instead
    // pair after applying a stat set). A toast carrying actions must not vanish
    // on the standard timer — see TOAST_ACTION_DURATION_MS below.
    actions?: ToastAction[];
}

export const toastStore = writable<ToastMessage[]>([]);

let toastCounter = 0;
const TOAST_DURATION_MS = 3500;
// Long enough to read and decide, short enough that abandoned action toasts
// don't accumulate on screen indefinitely.
const TOAST_ACTION_DURATION_MS = 8000;

export function dismissToast(id: number) {
    toastStore.update(list => list.filter(t => t.id !== id));
}

export function showToast(
    text: string,
    kind: ToastMessage['kind'] = 'success',
    actions?: ToastAction[]
) {
    const id = ++toastCounter;
    toastStore.update(list => [...list, { id, text, kind, actions }]);
    setTimeout(() => {
        dismissToast(id);
    }, actions && actions.length > 0 ? TOAST_ACTION_DURATION_MS : TOAST_DURATION_MS);
    return id;
}

// --- Hydrated-slot tracking --------------------------------------------------
// Tracks slot names whose pre_equipped/pre_filled entries were added
// automatically by hydrateConfigFromSlots (as opposed to being explicitly
// chosen by the user). The optimize handler clears only these slots from
// the payload, preserving the user's manual locks.
export const hydratedSlots = writable<Set<string>>(new Set());
export const hydratedFiligreeBuckets = writable<Set<'weapon' | 'artifact'>>(new Set());

// --- Shared picker / alternatives slot (Phase 12) ---------------------------
// Both GearsetEditor and HarnessBoard open the same item-picker modal and
// alternatives drawer. These stores let either surface set the target and a
// single SlotAlternatives / picker modal instance (mounted in App.svelte or
// GearsetEditor) respond.
export const pickerSlot = writable<string | null>(null);
export const alternativesSlotStore = writable<string | null>(null);

// --- Slot lock / Exclude / Quick-Equip actions -----------------------------

export function isItemExcluded(excluded: string[] | undefined, name: string): boolean {
    const target = (name || '').trim().toLowerCase();
    if (!target || !excluded?.length) return false;
    return excluded.some(n => n.trim().toLowerCase() === target);
}

export function isSlotExplicitlyLocked(
    slot: string,
    preEquipped: Record<string, string> | undefined,
    hydrated: Set<string>,
    gearSet: Record<string, string> | undefined
): boolean {
    const pinned = preEquipped?.[slot];
    const shown = gearSet?.[slot];
    return !!pinned && pinned === shown && !hydrated.has(slot);
}

export function toggleSlotLock(slot: string, itemName: string): boolean {
    if (!slot || !itemName) return false;
    const cfg = get(configStore);
    const hydrated = get(hydratedSlots);
    const currentlyLocked = !!cfg.pre_equipped?.[slot] && !hydrated.has(slot);

    if (currentlyLocked) {
        const nextPE = { ...(cfg.pre_equipped ?? {}) };
        delete nextPE[slot];
        configStore.update(c => Object.assign(c, { pre_equipped: nextPE }));
        const nextHyd = new Set(hydrated);
        nextHyd.delete(slot);
        hydratedSlots.set(nextHyd);
        showToast(`Unlocked ${slot.replace('_', ' ')} (${itemName}).`, 'info');
        return false;
    }

    configStore.update(c => Object.assign(c, {
        pre_equipped: { ...(c.pre_equipped ?? {}), [slot]: itemName },
    }));
    if (hydrated.has(slot)) {
        const nextHyd = new Set(hydrated);
        nextHyd.delete(slot);
        hydratedSlots.set(nextHyd);
    }
    showToast(`Locked ${itemName} in ${slot.replace('_', ' ')}.`, 'success');
    return true;
}

export function excludeItem(name: string) {
    const trimmed = (name || '').trim();
    if (!trimmed) return;
    const target = trimmed.toLowerCase();
    const cfg = get(configStore);
    const cur = cfg.excluded_items ?? [];
    if (!cur.some(n => n.trim().toLowerCase() === target)) {
        configStore.update(c => Object.assign(c, { excluded_items: [...cur, trimmed] }));
    }

    // If any hydrated (unlocked) slot currently holds this item, release it so
    // the next solve can replace it cleanly.
    const hydrated = get(hydratedSlots);
    const nextPE = { ...(cfg.pre_equipped ?? {}) };
    const nextHyd = new Set(hydrated);
    let changed = false;
    for (const [slot, equippedName] of Object.entries(nextPE)) {
        if (equippedName && equippedName.trim().toLowerCase() === target && nextHyd.has(slot)) {
            delete nextPE[slot];
            nextHyd.delete(slot);
            changed = true;
        }
    }
    if (changed) {
        configStore.update(c => Object.assign(c, { pre_equipped: nextPE }));
        hydratedSlots.set(nextHyd);
    }
}

export function unexcludeItem(name: string) {
    const target = (name || '').trim().toLowerCase();
    if (!target) return;
    configStore.update(c => Object.assign(c, {
        excluded_items: (c.excluded_items ?? []).filter(n => n.trim().toLowerCase() !== target),
    }));
}

export function toggleExcludedItem(name: string): boolean {
    const cfg = get(configStore);
    if (isItemExcluded(cfg.excluded_items, name)) {
        unexcludeItem(name);
        showToast(`Removed ${name} from excluded items.`, 'info');
        return false;
    }
    excludeItem(name);
    showToast(`Excluded ${name} from future solves.`, 'info');
    return true;
}

const GEAR_SLOTS = [
    'Helmet', 'Necklace', 'Trinket', 'Cloak', 'Belt', 'Ring_1', 'Ring_2',
    'Gloves', 'Boots', 'Bracers', 'Armor', 'Goggles', 'Weapon1', 'Weapon2',
];

export function resolveTargetSlotForItem(item: models.XMLItem, preferredSlot?: string): string | null {
    const rawSlots = ((item.EquipmentSlot?.Slots ?? []) as any[])
        .map(s => (typeof s === 'string' ? s : s?.Local))
        .filter((s): s is string => typeof s === 'string' && s.length > 0);
    if (preferredSlot && GEAR_SLOTS.includes(preferredSlot)) {
        return preferredSlot;
    }

    const cfg = get(configStore);
    const res = get(resultStore);
    const currentGear = { ...(res?.gearSet ?? {}), ...(cfg.pre_equipped ?? {}) };

    for (const s of rawSlots) {
        if (s === 'Ring') {
            if (!currentGear['Ring_1']) return 'Ring_1';
            if (!currentGear['Ring_2']) return 'Ring_2';
            return 'Ring_1';
        }
        if (s === 'Weapon') {
            if (!currentGear['Weapon1']) return 'Weapon1';
            if (!isWeapon2Locked(cfg) && !currentGear['Weapon2']) return 'Weapon2';
            return 'Weapon1';
        }
        if (s === 'Weapon2' && isWeapon2Locked(cfg)) {
            continue;
        }
        if (GEAR_SLOTS.includes(s)) {
            return s;
        }
    }
    if (rawSlots.includes('Weapon2')) return 'Weapon2';
    return null;
}

export function equipAndLockItem(item: models.XMLItem, preferredSlot?: string): string | null {
    const targetSlot = resolveTargetSlotForItem(item, preferredSlot);
    if (!targetSlot) return null;

    configStore.update(c => {
        const nextAugs = { ...(c.pre_filled_augments ?? {}) };
        delete nextAugs[targetSlot];
        return Object.assign(c, {
            pre_equipped: { ...(c.pre_equipped ?? {}), [targetSlot]: item.Name },
            pre_filled_augments: nextAugs,
        });
    });

    hydratedSlots.update(prev => {
        if (!prev.has(targetSlot)) return prev;
        const next = new Set(prev);
        next.delete(targetSlot);
        return next;
    });

    resultStore.update(r => {
        const base = r ?? ({ success: true, timeTaken: 0, gearSet: {}, realizedStats: {}, activeSets: [], filigrees: {} } as unknown as main.ResultPayload);
        return {
            ...base,
            gearSet: { ...(base.gearSet ?? {}), [targetSlot]: item.Name },
        } as unknown as main.ResultPayload;
    });

    // If the user explicitly equips an excluded item, lift its exclusion so the
    // configuration stays self-consistent.
    unexcludeItem(item.Name);
    return targetSlot;
}
