import { get } from 'svelte/store';
import {
  configStore,
  resultStore,
  isOptimizing,
  hydrateConfigFromSlots,
  hydratedSlots,
  hydratedFiligreeBuckets,
  showToast,
} from '$lib/store';
import { RecalculateGearset } from '../../../wailsjs/go/main/App';
import { main as mainModels } from '../../../wailsjs/go/models';
import type { main } from '../../../wailsjs/go/models';
import { withTimeout, solveTimeoutMs } from '$lib/services/rpc';

export function buildRecalculationRequest(
  config: main.OptimizationPayload
): main.RecalculationRequest {
  return mainModels.RecalculationRequest.createFrom({
    gearset_name: config.gearset_name,
    max_level: config.max_level,
    build_type: config.build_type,
    stat_priorities: config.stat_priorities,
    pre_equipped: config.pre_equipped,
    pre_filled_augments: config.pre_filled_augments,
    pre_filled_filigrees: config.pre_filled_filigrees,
    baseline_bonuses: config.baseline_bonuses ?? [],
  });
}

export async function recalculateCurrentGearset(opts?: {
  silentToast?: boolean;
  toastMessage?: string;
}): Promise<main.ResultPayload | null> {
  isOptimizing.set(true);
  try {
    const curCfg = get(configStore);
    const curRes = get(resultStore);
    const before = new Set(Object.keys(curCfg.pre_equipped ?? {}));
    const beforeWeaponEmpty = !(curCfg.pre_filled_filigrees?.weapon || []).some(Boolean);
    const beforeArtifactEmpty = !(curCfg.pre_filled_filigrees?.artifact || []).some(Boolean);

    const hydrated = hydrateConfigFromSlots(curCfg, curRes?.slots);
    if (hydrated) {
      configStore.update((c) =>
        Object.assign(c, {
          pre_equipped: hydrated.pre_equipped,
          pre_filled_augments: hydrated.pre_filled_augments,
          pre_filled_filigrees: hydrated.pre_filled_filigrees,
        })
      );
      hydratedSlots.update((prev) => {
        const next = new Set(prev);
        for (const slot of Object.keys(hydrated.pre_equipped)) {
          if (!before.has(slot)) next.add(slot);
        }
        return next;
      });
      hydratedFiligreeBuckets.update((prev) => {
        const nextBuckets = new Set(prev);
        if (beforeWeaponEmpty && (hydrated.pre_filled_filigrees.weapon || []).some(Boolean)) {
          nextBuckets.add('weapon');
        }
        if (beforeArtifactEmpty && (hydrated.pre_filled_filigrees.artifact || []).some(Boolean)) {
          nextBuckets.add('artifact');
        }
        return nextBuckets;
      });
    }

    const updatedCfg = get(configStore);
    const res = await withTimeout(
      RecalculateGearset(buildRecalculationRequest(updatedCfg)),
      solveTimeoutMs(updatedCfg.max_search_time),
      'Recalculation'
    );
    if (res && res.success) {
      resultStore.set(res);
      if (!opts?.silentToast) {
        showToast(opts?.toastMessage || 'Stats recalculated.', 'success');
      }
      return res;
    }
    showToast(res?.errorMessage || 'Calculation failed.', 'error');
    return null;
  } catch (e) {
    console.error(e);
    showToast('Calculation failed: ' + e, 'error');
    return null;
  } finally {
    isOptimizing.set(false);
  }
}
