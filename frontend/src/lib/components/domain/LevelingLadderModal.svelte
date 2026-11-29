<script lang="ts">
  import { get } from 'svelte/store';
  import { fade } from 'svelte/transition';
  import {
    configStore,
    resultStore,
    hydrateConfigFromSlots,
    hydratedSlots,
    hydratedFiligreeBuckets,
    pinnedVariantStore,
    showToast,
    type SlotDetail,
  } from '$lib/store';
  import { RunLevelingLadder, CancelOptimization } from '../../../../wailsjs/go/main/App';
  import { main as mainModels } from '../../../../wailsjs/go/models';
  import type { main } from '../../../../wailsjs/go/models';
  import { normalizeRaidSelections } from '$lib/data/raidSelections';
  import { LADDER_PRESETS, parseCustomBreakpoints } from '$lib/data/ecosystem';
  import { labelForStat } from '$lib/data/statTaxonomy';
  import { withTimeout, solveTimeoutMs } from '$lib/services/rpc';

  interface Props {
    open?: boolean;
    onclose?: () => void;
  }

  let { open = false, onclose }: Props = $props();

  let breakpointsText = $state('5, 10, 15, 20, 29, 34');
  let preferCarryForward = $state(true);
  let running = $state(false);
  let errorMsg = $state('');
  let ladderResult = $state<main.LevelingLadderResult | null>(null);
  let activeView = $state<'milestones' | 'progression' | 'farming'>('milestones');
  let selectedMilestoneLevel = $state<number>(0);

  let parsedBreakpoints = $derived(parseCustomBreakpoints(breakpointsText));
  let selectedMilestone = $derived(
    ladderResult?.milestones?.find((m) => m.level === selectedMilestoneLevel) ??
      ladderResult?.milestones?.[0] ??
      null,
  );

  function selectPreset(levels: number[]) {
    breakpointsText = levels.join(', ');
  }

  async function runLadder() {
    const cfg = get(configStore);
    if ((cfg.stat_priorities?.length ?? 0) === 0) {
      errorMsg = 'Add at least one stat priority before running a Leveling Ladder.';
      return;
    }
    if (parsedBreakpoints.length === 0) {
      errorMsg = 'Enter at least one valid breakpoint level between 1 and 34.';
      return;
    }

    running = true;
    errorMsg = '';
    ladderResult = null;
    try {
      const payload = mainModels.LevelingLadderPayload.createFrom({
        ...cfg,
        excluded_items: cfg.excluded_items ?? [],
        raid_selections: normalizeRaidSelections(cfg.raid_selections),
        ladder_breakpoints: parsedBreakpoints,
        prefer_carry_forward: preferCarryForward,
      });
      const res = await withTimeout(
        RunLevelingLadder(payload),
        solveTimeoutMs((cfg.max_search_time ?? 60) * 2),
        'Leveling Ladder Solve',
      );
      if (!res?.success) {
        errorMsg = res?.errorMessage || 'Leveling ladder solve failed.';
        return;
      }
      ladderResult = res;
      const firstOk = res.milestones?.find((m) => m.success);
      selectedMilestoneLevel = firstOk?.level ?? res.breakpoints?.[0] ?? 0;
      activeView = 'milestones';
    } catch (e) {
      errorMsg = 'Leveling ladder failed: ' + e;
    } finally {
      running = false;
    }
  }

  async function cancelLadder() {
    try {
      await CancelOptimization();
    } catch {
      // Best-effort cancellation
    }
  }

  function loadMilestoneIntoWorkspace(m: main.LadderMilestone) {
    if (!m.success || !m.result) return;
    const cfg = get(configStore);
    const hydrated = hydrateConfigFromSlots(
      { pre_equipped: {}, pre_filled_augments: {}, pre_filled_filigrees: { weapon: [], artifact: [] } },
      m.result.slots as Record<string, SlotDetail> | undefined,
    );
    const nextCfg: Record<string, any> = {
      ...cfg,
      max_level: m.level,
    };
    if (hydrated) {
      nextCfg.pre_equipped = hydrated.pre_equipped;
      nextCfg.pre_filled_augments = hydrated.pre_filled_augments;
      nextCfg.pre_filled_filigrees = hydrated.pre_filled_filigrees;
      hydratedSlots.set(new Set(Object.keys(hydrated.pre_equipped)));
      const buckets = new Set<'weapon' | 'artifact'>();
      if ((hydrated.pre_filled_filigrees.weapon ?? []).some(Boolean)) buckets.add('weapon');
      if ((hydrated.pre_filled_filigrees.artifact ?? []).some(Boolean)) buckets.add('artifact');
      hydratedFiligreeBuckets.set(buckets);
    }
    configStore.set(nextCfg as unknown as main.OptimizationPayload);
    pinnedVariantStore.set(null);
    resultStore.set(m.result);
    showToast(`Loaded ML ${m.level} milestone (${m.totalSlots} slots) into workspace.`, 'success');
    onclose?.();
  }

  function handleClose() {
    if (running) return;
    errorMsg = '';
    onclose?.();
  }
</script>

{#if open}
  <div
    class="fixed inset-0 z-50 flex items-center justify-center p-4 bg-void/75 backdrop-blur-md"
    role="dialog"
    aria-modal="true"
    aria-label="Leveling Ladder Solver"
    tabindex="-1"
    onkeydown={(e) => e.key === 'Escape' && handleClose()}
    transition:fade|global={{ duration: 150 }}
  >
    <div class="panel w-full max-w-4xl max-h-[90vh] flex flex-col shadow-2xl border border-carved">
      <div class="flex items-center justify-between px-4 py-3 shrink-0">
        <div>
          <h3 class="panel-title text-sm text-gold">Multi-Breakpoint Leveling Ladder</h3>
          <p class="text-[11px] text-steel">
            Solve Heroic → Epic → Endgame milestones cleanly with carry-forward synergy and a unified farming list.
          </p>
        </div>
        <button
          type="button"
          onclick={handleClose}
          disabled={running}
          class="p-1 rounded text-steel hover:text-vellum hover:bg-carved transition-colors"
          aria-label="Close Leveling Ladder modal"
        >&times;</button>
      </div>
      <div class="gold-rule mx-4 shrink-0"></div>

      <div class="flex-1 min-h-0 overflow-y-auto p-4 space-y-4">
        <div class="rounded border border-carved bg-void/40 p-3 space-y-3">
          <div class="flex flex-wrap items-center gap-1.5">
            <span class="text-[11px] text-steel mr-1">Presets:</span>
            {#each LADDER_PRESETS as preset (preset.id)}
              <button
                type="button"
                onclick={() => selectPreset(preset.levels)}
                disabled={running}
                class="px-2 py-0.5 text-[11px] rounded border border-carved bg-obsidian/60 text-vellum hover:border-gold/60 hover:text-gold disabled:opacity-40"
              >{preset.label}</button>
            {/each}
          </div>

          <div class="grid grid-cols-1 sm:grid-cols-2 gap-3 items-end">
            <div class="space-y-1">
              <label class="text-xs font-medium text-vellum" for="ladder-breakpoints-input">
                Breakpoints (up to 6 levels, 1–34)
              </label>
              <input
                id="ladder-breakpoints-input"
                type="text"
                bind:value={breakpointsText}
                disabled={running}
                class="w-full rounded border border-carved bg-void px-2.5 py-1.5 text-xs text-vellum focus:outline-none focus:ring-1 focus:ring-gold"
                placeholder="5, 10, 15, 20, 29, 34"
              />
              <div class="text-[10px] text-steel">
                Parsed: {parsedBreakpoints.length ? parsedBreakpoints.map((l) => `ML ${l}`).join(' → ') : 'None'}
              </div>
            </div>

            <div class="flex items-center justify-between gap-2 pb-1">
              <label class="flex items-center gap-2 text-xs cursor-pointer">
                <input
                  type="checkbox"
                  bind:checked={preferCarryForward}
                  disabled={running}
                  class="h-4 w-4 rounded border-input text-gold"
                />
                <span class="text-vellum">Prefer Carry-Forward Gear (on stat ties)</span>
              </label>
            </div>
          </div>
        </div>

        {#if errorMsg}
          <div class="rounded border border-crimson/50 bg-blood/15 px-3 py-2 text-xs text-crimson">
            {errorMsg}
          </div>
        {/if}

        {#if ladderResult?.success}
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-2">
              <button
                type="button"
                onclick={() => (activeView = 'milestones')}
                class="px-2.5 py-1 text-xs rounded border {activeView === 'milestones' ? 'border-gold bg-gold/20 text-gold font-medium' : 'border-carved text-steel hover:text-vellum'}"
              >Milestones ({ladderResult.milestones.length})</button>
              <button
                type="button"
                onclick={() => (activeView = 'progression')}
                class="px-2.5 py-1 text-xs rounded border {activeView === 'progression' ? 'border-gold bg-gold/20 text-gold font-medium' : 'border-carved text-steel hover:text-vellum'}"
              >Stat Progression</button>
              <button
                type="button"
                onclick={() => (activeView = 'farming')}
                class="px-2.5 py-1 text-xs rounded border {activeView === 'farming' ? 'border-gold bg-gold/20 text-gold font-medium' : 'border-carved text-steel hover:text-vellum'}"
              >Farming List ({ladderResult.farmingSummary?.totalUniqueItems ?? 0})</button>
            </div>
            {#if ladderResult.farmingSummary}
              <div class="text-[11px] text-steel flex items-center gap-3">
                <span>Unique items: <strong class="text-vellum">{ladderResult.farmingSummary.totalUniqueItems}</strong></span>
                <span>Raid items: <strong class="text-gold">{ladderResult.farmingSummary.totalRaidItems}</strong></span>
                <span>Carried transitions: <strong class="text-vitality">{ladderResult.farmingSummary.totalCarriedTransitions}</strong></span>
              </div>
            {/if}
          </div>

          {#if activeView === 'milestones'}
            <div class="flex flex-wrap gap-1.5">
              {#each ladderResult.milestones as m (m.level)}
                <button
                  type="button"
                  onclick={() => (selectedMilestoneLevel = m.level)}
                  class="px-2.5 py-1 text-xs rounded border transition-colors {selectedMilestone?.level === m.level ? 'border-gold bg-gold/15 text-gold font-semibold' : 'border-carved bg-void/50 text-vellum hover:border-gold/50'}"
                >
                  ML {m.level}
                  {#if !m.success}
                    <span class="ml-1 text-crimson">(Infeasible)</span>
                  {:else if m.carriedCount > 0}
                    <span class="ml-1 text-[10px] text-vitality">({m.carriedCount} carried)</span>
                  {/if}
                </button>
              {/each}
            </div>

            {#if selectedMilestone}
              {#if !selectedMilestone.success}
                <div class="rounded border border-crimson/50 bg-blood/15 px-3 py-2 text-xs text-crimson">
                  ML {selectedMilestone.level}: {selectedMilestone.errorMessage || 'Infeasible'}
                </div>
              {:else if selectedMilestone.result}
                {@const cfSet = new Set(selectedMilestone.carryForwardSlots ?? [])}
                {@const slotEntries = Object.entries(selectedMilestone.result.slots ?? {})}
                <div class="rounded border border-carved bg-void/40 p-3 space-y-2.5">
                  <div class="flex items-center justify-between gap-2 flex-wrap">
                    <div class="text-xs text-vellum">
                      <span class="font-semibold text-gold">ML {selectedMilestone.level}</span>
                      · {selectedMilestone.totalSlots} equipped
                      · {(selectedMilestone.result.activeSets ?? []).length} active sets
                    </div>
                    <button
                      type="button"
                      onclick={() => loadMilestoneIntoWorkspace(selectedMilestone)}
                      class="px-3 py-1 text-xs rounded bg-arcane text-white hover:bg-arcane/85"
                    >Load ML {selectedMilestone.level} into Workspace</button>
                  </div>

                  {#if (selectedMilestone.result.activeSets?.length ?? 0) > 0}
                    <div class="text-[11px] text-steel">
                      Sets: {(selectedMilestone.result.activeSets ?? []).join(' · ')}
                    </div>
                  {/if}

                  <div class="grid grid-cols-1 sm:grid-cols-2 gap-1.5 text-xs">
                    {#each slotEntries as [slot, rawDetail]}
                      {@const detail = rawDetail as SlotDetail}
                      {@const carried = cfSet.has(slot)}
                      <div class="flex items-center justify-between gap-2 rounded border border-carved/60 bg-obsidian/50 px-2.5 py-1.5">
                        <div class="min-w-0">
                          <span class="text-[10px] uppercase text-steel mr-1.5">{slot.replace('_', ' ')}</span>
                          <span class="text-vellum font-medium truncate">{detail?.item?.name ?? '—'}</span>
                        </div>
                        <div class="flex items-center gap-1 shrink-0 text-[10px]">
                          {#if detail?.item?.is_raid}
                            <span class="px-1.5 py-0.5 rounded bg-gold/20 text-gold">Raid</span>
                          {/if}
                          {#if carried}
                            <span class="px-1.5 py-0.5 rounded bg-vitality/20 text-vitality">Carried</span>
                          {:else}
                            <span class="px-1.5 py-0.5 rounded bg-arcane/20 text-arcane">New</span>
                          {/if}
                        </div>
                      </div>
                    {/each}
                  </div>
                </div>
              {/if}
            {/if}
          {:else if activeView === 'progression'}
            <div class="overflow-x-auto rounded border border-carved">
              <table class="w-full text-left text-xs">
                <thead class="bg-void/70 text-[10px] uppercase tracking-wider text-steel">
                  <tr>
                    <th class="px-3 py-2">Stat</th>
                    <th class="px-2 py-2 text-center">Tier</th>
                    {#each ladderResult.breakpoints as bp}
                      <th class="px-3 py-2 text-right">ML {bp}</th>
                    {/each}
                  </tr>
                </thead>
                <tbody>
                  {#each ladderResult.statProgression as row (row.stat)}
                    <tr class="border-t border-carved/50">
                      <td class="px-3 py-1.5 text-vellum font-medium">{labelForStat(row.stat)}</td>
                      <td class="px-2 py-1.5 text-center text-steel">T{row.tier}</td>
                      {#each ladderResult.breakpoints as bp}
                        {@const val = row.values?.[String(bp)]}
                        <td class="px-3 py-1.5 text-right tabular-nums text-vellum">
                          {val !== undefined ? Math.round(val * 10) / 10 : '—'}
                        </td>
                      {/each}
                    </tr>
                  {/each}
                </tbody>
              </table>
            </div>
          {:else if activeView === 'farming' && ladderResult.farmingSummary}
            <div class="space-y-3">
              {#if (ladderResult.farmingSummary.packs?.length ?? 0) > 0}
                <div class="flex flex-wrap gap-1.5 text-[11px]">
                  {#each ladderResult.farmingSummary.packs as pk (pk.pack)}
                    <span class="px-2 py-0.5 rounded border border-carved bg-void/50 text-vellum">
                      {pk.pack}: <strong>{pk.itemCount}</strong>{pk.raidCount > 0 ? ` (${pk.raidCount} raid)` : ''}
                    </span>
                  {/each}
                </div>
              {/if}
              <div class="overflow-x-auto rounded border border-carved max-h-80 overflow-y-auto">
                <table class="w-full text-left text-xs">
                  <thead class="bg-void/70 text-[10px] uppercase tracking-wider text-steel sticky top-0">
                    <tr>
                      <th class="px-3 py-2">Item</th>
                      <th class="px-2 py-2">Slot</th>
                      <th class="px-2 py-2 text-right">ML</th>
                      <th class="px-3 py-2">Source Pack</th>
                      <th class="px-2 py-2 text-right">Span</th>
                    </tr>
                  </thead>
                  <tbody>
                    {#each ladderResult.farmingSummary.items as fi (fi.name)}
                      <tr class="border-t border-carved/50">
                        <td class="px-3 py-1.5 text-vellum font-medium">
                          {fi.name}
                          {#if fi.isRaid}
                            <span class="ml-1 px-1 py-0.5 text-[10px] rounded bg-gold/20 text-gold">Raid</span>
                          {/if}
                        </td>
                        <td class="px-2 py-1.5 text-steel">{fi.slot.replace('_', ' ')}</td>
                        <td class="px-2 py-1.5 text-right tabular-nums text-steel">{fi.ml}</td>
                        <td class="px-3 py-1.5 text-steel">{fi.pack || 'Unattributed / Base Game'}</td>
                        <td class="px-2 py-1.5 text-right text-vitality whitespace-nowrap">
                          {fi.firstLevel === fi.lastLevel ? `ML ${fi.firstLevel}` : `ML ${fi.firstLevel}→${fi.lastLevel}`}
                        </td>
                      </tr>
                    {/each}
                  </tbody>
                </table>
              </div>
            </div>
          {/if}
        {/if}
      </div>

      <div class="gold-rule mx-4 shrink-0"></div>
      <div class="flex items-center justify-end gap-2 px-4 py-3 shrink-0">
        {#if running}
          <button
            type="button"
            onclick={cancelLadder}
            class="px-3 py-1.5 text-xs rounded border border-crimson/50 bg-blood/20 text-crimson hover:bg-blood/35"
          >Cancel</button>
        {/if}
        <button
          type="button"
          onclick={handleClose}
          disabled={running}
          class="px-3 py-1.5 text-xs rounded border border-carved text-steel hover:text-vellum disabled:opacity-50"
        >Close</button>
        <button
          type="button"
          onclick={runLadder}
          disabled={running || parsedBreakpoints.length === 0}
          class="px-3.5 py-1.5 text-xs rounded bg-arcane text-white font-medium hover:bg-arcane/85 disabled:opacity-50 flex items-center gap-1.5"
        >
          {#if running}
            <span class="h-3 w-3 animate-spin rounded-full border-2 border-current border-t-transparent"></span>
          {/if}
          {running ? 'Solving Ladder…' : 'Run Leveling Ladder'}
        </button>
      </div>
    </div>
  </div>
{/if}
