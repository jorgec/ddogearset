<script lang="ts">
  import { get } from 'svelte/store';
  import { fade } from 'svelte/transition';
  import { configStore, showToast } from '$lib/store';
  import { normalizeRaidSelections } from '$lib/data/raidSelections';
  import { labelForStat } from '$lib/data/statTaxonomy';
  import { OptimizeSwapSet } from '../../../../wailsjs/go/main/App';
  import { main as mainModels } from '../../../../wailsjs/go/models';
  import type { main } from '../../../../wailsjs/go/models';
  import { withTimeout, solveTimeoutMs } from '$lib/services/rpc';

  interface Props {
    open?: boolean;
    baseEquipped?: Record<string, string>;
    activeSets?: string[];
    onclose?: () => void;
    onapply?: (res: main.ResultPayload) => void;
  }

  let {
    open = false,
    baseEquipped = {},
    activeSets = [],
    onclose,
    onapply,
  }: Props = $props();

  const ALL_SLOTS = [
    'Helmet', 'Necklace', 'Trinket', 'Cloak', 'Belt',
    'Ring_1', 'Ring_2', 'Gloves', 'Boots', 'Bracers',
    'Armor', 'Goggles', 'Weapon1', 'Weapon2',
  ];

  let maxSwappedSlots = $state(2);
  let preserveCoreSets = $state(true);
  let restrictSwapSlots = $state(false);
  let selectedSlots = $state<Record<string, boolean>>({});
  let running = $state(false);
  let previewResult = $state<main.ResultPayload | null>(null);
  let errorMsg = $state('');

  let equippedCount = $derived(Object.values(baseEquipped).filter(Boolean).length);
  let swapSummary = $derived((previewResult?.swapSummary ?? null) as Record<string, any> | null);

  function toggleSlot(slot: string) {
    selectedSlots = { ...selectedSlots, [slot]: !selectedSlots[slot] };
  }

  function handleClose() {
    if (running) return;
    previewResult = null;
    errorMsg = '';
    onclose?.();
  }

  async function runSwapSolve() {
    if (equippedCount === 0) {
      errorMsg = 'Equip or solve a gearset first before running a partial Swap-Set upgrade.';
      return;
    }
    running = true;
    errorMsg = '';
    previewResult = null;
    try {
      const cfg = get(configStore);
      const chosenSlots = restrictSwapSlots
        ? ALL_SLOTS.filter((s) => selectedSlots[s])
        : [];
      const payload = mainModels.SwapSetPayload.createFrom({
        ...cfg,
        excluded_items: cfg.excluded_items ?? [],
        raid_selections: normalizeRaidSelections(cfg.raid_selections),
        pre_equipped: { ...baseEquipped },
        base_equipped: { ...baseEquipped },
        swap_slots: chosenSlots,
        max_swapped_slots: maxSwappedSlots,
        preserve_core_sets: preserveCoreSets,
      });
      const res = await withTimeout(
        OptimizeSwapSet(payload),
        solveTimeoutMs(cfg.max_search_time),
        'Swap-Set Optimization',
      );
      if (!res?.success) {
        errorMsg = res?.errorMessage || 'No feasible swap found within those bounds.';
        return;
      }
      previewResult = res;
    } catch (e) {
      errorMsg = 'Swap-Set optimization failed: ' + e;
    } finally {
      running = false;
    }
  }

  function handleApply() {
    if (!previewResult) return;
    onapply?.(previewResult);
    showToast('Applied Swap-Set upgrade to the gearset view.', 'success');
    previewResult = null;
    onclose?.();
  }
</script>

{#if open}
  <div
    class="fixed inset-0 z-50 flex items-center justify-center p-4 bg-void/75 backdrop-blur-md"
    role="dialog"
    aria-modal="true"
    aria-label="Swap-Set Optimization"
    tabindex="-1"
    onkeydown={(e) => e.key === 'Escape' && handleClose()}
    transition:fade|global={{ duration: 150 }}
  >
    <div class="panel w-full max-w-2xl max-h-[88vh] flex flex-col shadow-2xl border border-carved">
      <div class="flex items-center justify-between px-4 py-3 shrink-0">
        <div>
          <h3 class="panel-title text-sm text-gold">Partial Swap-Set Upgrade</h3>
          <p class="text-[11px] text-steel">
            Improve your current {equippedCount}-slot gearset by replacing at most {maxSwappedSlots} slot(s).
          </p>
        </div>
        <button
          type="button"
          onclick={handleClose}
          disabled={running}
          class="p-1 rounded text-steel hover:text-vellum hover:bg-carved transition-colors"
          aria-label="Close Swap-Set modal"
        >&times;</button>
      </div>
      <div class="gold-rule mx-4 shrink-0"></div>

      <div class="flex-1 min-h-0 overflow-y-auto p-4 space-y-4">
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
          <div class="space-y-1.5">
            <label class="text-xs font-medium text-vellum" for="swap-max-slots">
              Max Slots to Replace: <span class="text-gold">{maxSwappedSlots}</span>
            </label>
            <input
              id="swap-max-slots"
              type="range"
              min="1"
              max="6"
              step="1"
              bind:value={maxSwappedSlots}
              class="w-full accent-primary"
            />
          </div>

          <div class="flex flex-col justify-center space-y-1">
            <label class="flex items-center gap-2 text-xs cursor-pointer">
              <input
                type="checkbox"
                bind:checked={preserveCoreSets}
                class="h-4 w-4 rounded border-input text-gold"
              />
              <span class="font-medium text-vellum">Preserve active core set bonuses ({activeSets.length})</span>
            </label>
            {#if activeSets.length > 0 && preserveCoreSets}
              <p class="text-[10px] text-steel pl-6 truncate" title={activeSets.join(', ')}>
                {activeSets.join(' · ')}
              </p>
            {/if}
          </div>
        </div>

        <div class="space-y-2 border-t border-carved/60 pt-3">
          <label class="flex items-center gap-2 text-xs cursor-pointer">
            <input
              type="checkbox"
              bind:checked={restrictSwapSlots}
              class="h-4 w-4 rounded border-input text-primary"
            />
            <span class="text-vellum">Restrict swaps to specific slots</span>
          </label>
          {#if restrictSwapSlots}
            <div class="grid grid-cols-3 sm:grid-cols-5 gap-1.5">
              {#each ALL_SLOTS as slot}
                <label class="flex items-center gap-1.5 rounded border border-carved px-2 py-1 text-[11px] cursor-pointer hover:border-gold/50">
                  <input
                    type="checkbox"
                    checked={Boolean(selectedSlots[slot])}
                    onchange={() => toggleSlot(slot)}
                    class="h-3.5 w-3.5 rounded border-input"
                  />
                  <span class="truncate">{slot.replace('_', ' ')}</span>
                </label>
              {/each}
            </div>
          {/if}
        </div>

        {#if errorMsg}
          <div class="rounded border border-crimson/50 bg-blood/15 px-3 py-2 text-xs text-crimson">
            {errorMsg}
          </div>
        {/if}

        {#if swapSummary}
          <div class="rounded border border-gold/40 bg-gold/10 p-3 space-y-2 text-xs">
            <div class="flex items-center justify-between">
              <span class="font-semibold text-gold uppercase tracking-wider text-[11px]">
                Swap Preview ({swapSummary.swappedCount ?? 0} slot(s) changed)
              </span>
              {#if (swapSummary.preservedSets ?? []).length > 0}
                <span class="text-[10px] text-vitality">
                  Preserved: {(swapSummary.preservedSets ?? []).join(', ')}
                </span>
              {/if}
            </div>
            {#if (swapSummary.changedSlots ?? []).length > 0}
              <ul class="space-y-1 text-[11px]">
                {#each swapSummary.changedSlots as s}
                  <li class="flex items-center gap-2">
                    <span class="font-medium text-gold w-20 shrink-0">{String(s).replace('_', ' ')}:</span>
                    <span class="text-steel line-through truncate">{baseEquipped[s] || '(empty)'}</span>
                    <span class="text-steel">&rarr;</span>
                    <span class="text-vellum font-medium truncate">{previewResult?.gearSet?.[s] || '(empty)'}</span>
                  </li>
                {/each}
              </ul>
            {:else}
              <p class="text-[11px] text-steel">Existing gearset is already optimal within these constraints.</p>
            {/if}

            {#if swapSummary.statDeltas}
              <div class="flex flex-wrap gap-1.5 pt-1 border-t border-gold/20">
                {#each Object.entries(swapSummary.statDeltas) as [stat, delta]}
                  {#if Number(delta) !== 0}
                    <span class="rounded px-1.5 py-0.5 text-[10px] font-medium {Number(delta) > 0 ? 'bg-vitality/15 text-vitality' : 'bg-blood/20 text-crimson'}">
                      {labelForStat(stat)}: {Number(delta) > 0 ? `+${delta}` : delta}
                    </span>
                  {/if}
                {/each}
              </div>
            {/if}
          </div>
        {/if}
      </div>

      <div class="flex items-center justify-end gap-2 px-4 py-3 border-t border-carved shrink-0">
        <button
          type="button"
          onclick={handleClose}
          disabled={running}
          class="px-3 py-1.5 rounded border border-carved text-xs text-steel hover:text-vellum transition-colors"
        >Cancel</button>
        <button
          type="button"
          onclick={runSwapSolve}
          disabled={running || equippedCount === 0}
          class="px-3 py-1.5 rounded border border-gold/50 bg-gold/15 text-gold text-xs font-medium hover:bg-gold/25 transition-colors disabled:opacity-50"
        >{running ? 'Solving Swap…' : 'Find Best Swap'}</button>
        {#if previewResult}
          <button
            type="button"
            onclick={handleApply}
            class="px-3 py-1.5 rounded bg-arcane text-white text-xs font-medium hover:bg-arcane/85 transition-colors"
          >Apply Swap</button>
        {/if}
      </div>
    </div>
  </div>
{/if}
