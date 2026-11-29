import type { main } from '../../../wailsjs/go/models';
import { main as mainModels } from '../../../wailsjs/go/models';
import { hydrateConfigFromSlots, type SlotDetail } from '$lib/store';

export interface LadderPreset {
    id: string;
    label: string;
    levels: number[];
}

export const LADDER_PRESETS: LadderPreset[] = [
    { id: 'full', label: 'Full Life (5 -> 34)', levels: [5, 10, 15, 20, 29, 34] },
    { id: 'heroic', label: 'Heroic TR (5 / 10 / 15)', levels: [5, 10, 15] },
    { id: 'epic_cap', label: 'Epic & Cap (20 / 29 / 34)', levels: [20, 29, 34] },
    { id: 'legendary', label: 'Legendary Push (29 / 34)', levels: [29, 34] },
];

export function isDDOBuildPath(path: string | null | undefined): boolean {
    return typeof path === 'string' && /\.ddobuild$/i.test(path.trim());
}

export function parseCustomBreakpoints(raw: string): number[] {
    const tokens = String(raw || '')
        .split(/[\s,;]+/)
        .map((s) => s.trim())
        .filter(Boolean);
    const seen = new Set<number>();
    const out: number[] = [];
    for (const tok of tokens) {
        if (!/^-?\d+$/.test(tok)) continue;
        const parsed = Number.parseInt(tok, 10);
        if (!Number.isFinite(parsed)) continue;
        const clamped = Math.max(1, Math.min(34, parsed));
        if (!seen.has(clamped)) {
            seen.add(clamped);
            out.push(clamped);
        }
    }
    out.sort((a, b) => a - b);
    return out.slice(0, 6);
}

export interface DDOBuildApplyOptions {
    applyProfile: boolean;
    applyGear: boolean;
    baselines: main.BaselineBonus[];
}

export function applyDDOBuildEntryToConfig(
    current: main.OptimizationPayload,
    entry: main.DDOBuildGearEntry,
    opts: DDOBuildApplyOptions,
): main.OptimizationPayload {
    const next: Record<string, any> = {
        ...current,
        gearset_name: entry.lifeName
            ? `${entry.lifeName} - ${entry.gearsetName}`
            : (entry.gearsetName || current.gearset_name || 'Imported Build'),
    };

    if (opts.applyProfile) {
        next.max_level = entry.clampedLevel > 0 ? entry.clampedLevel : 34;
        next.build_type = entry.inferredBuildType || current.build_type;
        next.weapon_style = entry.inferredWeaponStyle || current.weapon_style;
        next.offhand_style = entry.inferredOffhandStyle || 'None';
        next.require_centered = Boolean(entry.inferredRequireCentered);
        next.runearm_use = Boolean(entry.inferredRunearmUse);
        next.max_asf = entry.inferredMaxAsf;
        const armorList = [...(entry.inferredArmorRestrictions ?? [])];
        next.armor_restrictions = armorList;
        next.armor_restriction = armorList.length > 0 ? armorList[0] : (current.armor_restriction || '');
        if (entry.minorArtifactSlot) {
            next.reserved_minor_artifact_slot = entry.minorArtifactSlot;
        }
        if (entry.minorArtifactFiligreeSlots > 0) {
            next.minor_artifact_filigree_slots = entry.minorArtifactFiligreeSlots;
        }
    }

    if (opts.applyGear) {
        next.pre_equipped = { ...(entry.equipped ?? {}) };
        next.pre_filled_augments = structuredCloneSafe(entry.augments ?? {});
        next.pre_filled_filigrees = {
            weapon: [...(entry.filigrees?.weapon ?? [])],
            artifact: [...(entry.filigrees?.artifact ?? [])],
        };
    }

    if (opts.baselines.length > 0) {
        next.baseline_bonuses = opts.baselines.map((b) =>
            mainModels.BaselineBonus.createFrom({
                stat: b.stat,
                bonus_type: b.bonus_type,
                value: b.value,
                source: b.source,
            })
        );
    }

    return next as unknown as main.OptimizationPayload;
}

export function prepareConfigForShareOrExport(
    cfg: main.OptimizationPayload,
    res: main.ResultPayload | null | undefined,
): main.OptimizationPayload {
    const hydrated = hydrateConfigFromSlots(cfg, res?.slots as Record<string, SlotDetail> | undefined);
    if (!hydrated) return cfg;
    return {
        ...cfg,
        pre_equipped: hydrated.pre_equipped,
        pre_filled_augments: hydrated.pre_filled_augments,
        pre_filled_filigrees: hydrated.pre_filled_filigrees,
    } as unknown as main.OptimizationPayload;
}

function structuredCloneSafe<T>(val: T): T {
    try {
        return JSON.parse(JSON.stringify(val));
    } catch {
        return val;
    }
}
