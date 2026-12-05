<script lang="ts">
  import { get } from 'svelte/store';
  import {
    configStore,
    resultStore,
    showToast,
    hydratedSlots,
    troveImportStore,
  } from '$lib/store';
  import { GetSlotAlternatives } from '../../../../wailsjs/go/main/App';
  import type { main } from '../../../../wailsjs/go/models';
  import { fly, fade } from 'svelte/transition';
  import ItemDetail from './ItemDetail.svelte';
  import { labelForStat } from '$lib/data/statTaxonomy';
  import { rareSourceLabel } from '$lib/data/provenance';
  import { recalculateCurrentGearset } from '$lib/services/recalculate';

  export let targetSlot: string;
  export let onClose: () => void;

  type AltFilter = 'all' | 'trove' | 'no_raid';

  let loading = true;
  let error = '';
  let warnings: string[] = [];
  let baselineTierScores: Record<string, number> = {};
  let alternatives: main.AlternativeItem[] = [];
  let pendingEquip: main.AlternativeItem | null = null;
  let detailItemName: string | null = null;
  let filterMode: AltFilter = 'all';

  $: ownedLowerSet = new Set(
    ($troveImportStore.ownedNames ?? []).map((n) => n.trim().toLowerCase())
  );

  $: currentSlotDetail = $resultStore?.slots?.[targetSlot];
  $: currentBrokenSets = (currentSlotDetail?.set_bonus_contributions ?? []).map(
    (s: any) => `${s.set} (${s.pieces}pc)`
  );

  $: filteredAlternatives = alternatives.filter((alt) => {
    if (filterMode === 'trove') {
      return ownedLowerSet.has(alt.itemName.trim().toLowerCase());
    }
    if (filterMode === 'no_raid') {
      return !alt.isRaid;
    }
    return true;
  });

  let loadedSlot = '';

  async function load(slot: string) {
    loadedSlot = slot;
    loading = true;
    error = '';
    warnings = [];
    baselineTierScores = {};
    alternatives = [];
    pendingEquip = null;
    try {
      const cfg = get(configStore);
      const res = get(resultStore);
      const result = await GetSlotAlternatives({
        ...cfg,
        target_slot: slot,
        current_item: res?.gearSet?.[slot] ?? '',
        equipped_items: res?.gearSet ?? {},
        count: 10,
        mode: 'alternatives',
      } as unknown as main.AlternativesPayload);
      if (!result.success) {
        error = result.errorMessage || 'Failed to fetch alternatives.';
        return;
      }
      baselineTierScores = result.baselineTierScores ?? {};
      alternatives = result.alternatives ?? [];
      warnings = result.warnings ?? [];
    } catch (e) {
      error = 'Failed to fetch alternatives: ' + e;
    } finally {
      loading = false;
    }
  }

  $: if (targetSlot && targetSlot !== loadedSlot) load(targetSlot);

  function selectForEquip(alt: main.AlternativeItem) {
    pendingEquip = alt;
  }

  function cancelEquip() {
    pendingEquip = null;
  }

  function confirmEquip() {
    if (!pendingEquip) return;
    const alt = pendingEquip;

    if (!$resultStore) {
      $resultStore = { success: true, timeTaken: 0, gearSet: {} } as unknown as main.ResultPayload;
    }
    const previousItem = $resultStore.gearSet?.[targetSlot];
    const previousWasHydrated = $hydratedSlots.has(targetSlot);
    const previousAugments = $configStore.pre_filled_augments?.[targetSlot]
      ? { ...($configStore.pre_filled_augments[targetSlot] as Record<string, string>) }
      : undefined;
    const previousAllAugments: Record<string, Record<string, string>> = {};
    if (alt.relocatedAugments) {
      for (const rSlot of Object.keys(alt.relocatedAugments)) {
        if ($configStore.pre_filled_augments?.[rSlot]) {
          previousAllAugments[rSlot] = { ...($configStore.pre_filled_augments[rSlot] as Record<string, string>) };
        }
      }
    }
    const previousFiligreesWeapon = [...($configStore.pre_filled_filigrees?.weapon ?? [])];
    const previousFiligreesArtifact = [...($configStore.pre_filled_filigrees?.artifact ?? [])];

    $resultStore.gearSet = { ...($resultStore.gearSet ?? {}), [targetSlot]: alt.itemName };
    $configStore.pre_equipped[targetSlot] = alt.itemName;
    if ($hydratedSlots.has(targetSlot)) {
      const next = new Set($hydratedSlots);
      next.delete(targetSlot);
      $hydratedSlots = next;
    }

    const augMap: Record<string, string> = {};
    for (const a of alt.augments ?? []) augMap[a.color] = a.name;
    if (Object.keys(augMap).length > 0) {
      $configStore.pre_filled_augments[targetSlot] = augMap;
    } else {
      delete $configStore.pre_filled_augments[targetSlot];
    }
    if (alt.relocatedAugments) {
      for (const [rSlot, list] of Object.entries(alt.relocatedAugments)) {
        const rMap: Record<string, string> = {};
        for (const a of list) rMap[a.color] = a.name;
        if (Object.keys(rMap).length > 0) {
          $configStore.pre_filled_augments[rSlot] = rMap;
        }
      }
    }
    if (alt.filigrees?.weapon?.length) {
      $configStore.pre_filled_filigrees.weapon = alt.filigrees.weapon;
    }
    if (alt.filigrees?.artifact?.length) {
      $configStore.pre_filled_filigrees.artifact = alt.filigrees.artifact;
    }

    $resultStore = { ...$resultStore, gearSet: { ...$resultStore.gearSet } } as main.ResultPayload;
    $configStore.pre_equipped = { ...$configStore.pre_equipped };
    $configStore.pre_filled_augments = { ...$configStore.pre_filled_augments };
    $configStore.pre_filled_filigrees = { ...$configStore.pre_filled_filigrees };

    pendingEquip = null;

    showToast(`Equipped ${alt.itemName} in ${targetSlot.replace('_', ' ')}.`, 'success', [
      {
        label: 'Restore',
        onClick: () => {
          const curGear = { ...($resultStore?.gearSet ?? {}) };
          if (previousItem) {
            curGear[targetSlot] = previousItem;
            $configStore.pre_equipped[targetSlot] = previousItem;
          } else {
            delete curGear[targetSlot];
            delete $configStore.pre_equipped[targetSlot];
          }
          if (previousAugments) {
            $configStore.pre_filled_augments[targetSlot] = previousAugments;
          } else {
            delete $configStore.pre_filled_augments[targetSlot];
          }
          if (alt.relocatedAugments) {
            for (const rSlot of Object.keys(alt.relocatedAugments)) {
              if (previousAllAugments[rSlot]) {
                $configStore.pre_filled_augments[rSlot] = previousAllAugments[rSlot];
              } else {
                delete $configStore.pre_filled_augments[rSlot];
              }
            }
          }
          $configStore.pre_filled_filigrees.weapon = previousFiligreesWeapon;
          $configStore.pre_filled_filigrees.artifact = previousFiligreesArtifact;

          if ($resultStore) {
            $resultStore = { ...$resultStore, gearSet: curGear } as main.ResultPayload;
          }
          $configStore.pre_equipped = { ...$configStore.pre_equipped };
          $configStore.pre_filled_augments = { ...$configStore.pre_filled_augments };
          $configStore.pre_filled_filigrees = { ...$configStore.pre_filled_filigrees };
          hydratedSlots.update((prev) => {
            const next = new Set(prev);
            if (previousWasHydrated) next.add(targetSlot);
            else next.delete(targetSlot);
            return next;
          });
          void recalculateCurrentGearset({ silentToast: true });
        },
      },
    ]);

    onClose();
    void recalculateCurrentGearset({ silentToast: true });
  }

  function formatDelta(v: number): string {
    const rounded = Math.round(v * 100) / 100;
    return (rounded > 0 ? '+' : '') + rounded;
  }

  function tierDeltasFor(alt: main.AlternativeItem): { tier: string; delta: number }[] {
    const tiers = ['1', '2', '3', '4', '5'];
    const out: { tier: string; delta: number }[] = [];
    for (const t of tiers) {
      const altVal = Number(alt.tierScores?.[t] ?? 0);
      const baseVal = Number(baselineTierScores?.[t] ?? 0);
      const delta = Math.round((altVal - baseVal) * 100) / 100;
      if (delta !== 0) {
        out.push({ tier: `T${t}`, delta });
      }
    }
    return out;
  }

  $: minorArtifactElsewhere = Object.entries($resultStore?.slots ?? {}).some(
    ([slot, detail]) => slot !== targetSlot && detail?.item?.minor
  );
  $: raidCountElsewhere = Object.entries($resultStore?.slots ?? {}).filter(
    ([slot, detail]) => slot !== targetSlot && detail?.item?.is_raid
  ).length;
  $: raidLimitReached = raidCountElsewhere >= ($configStore.raid_item_limit ?? 2);

  function limitBorderClass(alt: main.AlternativeItem): string {
    if (alt.isMinor && minorArtifactElsewhere) return 'ring-2 ring-crimson';
    if (alt.isRaid && raidLimitReached) return 'ring-2 ring-gold';
    return '';
  }

  function limitTooltip(alt: main.AlternativeItem): string {
    if (alt.isMinor && minorArtifactElsewhere) return 'A Minor Artifact is already equipped in another slot';
    if (alt.isRaid && raidLimitReached) return `Raid item limit (${$configStore.raid_item_limit ?? 2}) already reached from other slots`;
    return '';
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if (e.key !== 'Escape') return;
    e.preventDefault();
    if (detailItemName) {
      detailItemName = null;
    } else {
      onClose();
    }
  }
</script>

<svelte:window on:keydown={handleWindowKeydown} />

<button
  class="fixed inset-0 z-40 bg-void/70 backdrop-blur-md"
  on:click={onClose}
  aria-label="Close alternatives"
  transition:fade|global={{ duration: 150 }}
></button>
<div
  class="fixed top-0 right-0 z-50 h-full w-full max-w-xl bg-background border-l border-border shadow-2xl overflow-y-auto flex flex-col"
  role="dialog"
  aria-modal="true"
  aria-label="Slot alternatives for {targetSlot}"
  transition:fly|global={{ x: 400, duration: 200 }}
>
  <div class="sticky top-0 z-10 px-6 py-4 bg-background/95 backdrop-blur border-b border-border space-y-2.5">
    <div class="flex items-center justify-between">
      <div>
        <h3 class="font-semibold text-lg">Alternatives — {targetSlot.replace('_1', ' 1').replace('_2', ' 2')}</h3>
        {#if $resultStore?.gearSet?.[targetSlot]}
          <p class="text-xs text-muted-foreground">Currently: {$resultStore.gearSet[targetSlot]}</p>
        {:else}
          <p class="text-xs text-muted-foreground italic">Currently empty</p>
        {/if}
      </div>
      <button type="button" on:click={onClose} class="text-muted-foreground hover:text-foreground p-1 shrink-0" aria-label="Close">
        <svg xmlns="http://www.w3.org/2000/svg" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>
      </button>
    </div>

    {#if currentBrokenSets.length > 0}
      <p class="text-[11px] rounded border border-gold/40 bg-gold/10 px-2.5 py-1 text-gold">
        Replacing the current item will remove its set contribution: {currentBrokenSets.join(', ')}.
      </p>
    {/if}

    <div class="flex items-center gap-1.5 text-xs">
      <button
        type="button"
        on:click={() => (filterMode = 'all')}
        class="px-2.5 py-1 rounded border transition-colors {filterMode === 'all' ? 'border-gold bg-gold/15 text-gold font-medium' : 'border-carved text-steel hover:text-vellum'}"
      >All ({alternatives.length})</button>
      {#if $troveImportStore.ownedNames.length > 0}
        <button
          type="button"
          on:click={() => (filterMode = 'trove')}
          class="px-2.5 py-1 rounded border transition-colors {filterMode === 'trove' ? 'border-vitality bg-vitality/15 text-vitality font-medium' : 'border-carved text-steel hover:text-vellum'}"
        >In Trove</button>
      {/if}
      <button
        type="button"
        on:click={() => (filterMode = 'no_raid')}
        class="px-2.5 py-1 rounded border transition-colors {filterMode === 'no_raid' ? 'border-arcane bg-arcane/15 text-arcane font-medium' : 'border-carved text-steel hover:text-vellum'}"
      >No Raid</button>
    </div>
  </div>

  <div class="flex-1 p-6 space-y-3">
    {#if loading}
      <p class="text-muted-foreground animate-pulse">Finding alternatives…</p>
    {:else if error}
      <p class="text-crimson text-sm">{error}</p>
    {:else}
      {#each warnings as w}
        <p class="text-sm text-gold italic">{w}</p>
      {/each}
      {#if filteredAlternatives.length === 0}
        <p class="text-muted-foreground text-sm italic">No alternatives match the current filter.</p>
      {:else}
        {#each filteredAlternatives as alt (alt.rank)}
          {@const inTrove = ownedLowerSet.has(alt.itemName.trim().toLowerCase())}
          {@const tierDeltas = tierDeltasFor(alt)}
          <div
            class="rounded-md border {pendingEquip === alt ? 'border-primary' : 'border-border'} {limitBorderClass(alt)} bg-card/40 p-3 space-y-2"
            title={limitTooltip(alt)}
          >
            <div class="flex items-start gap-2">
              <button type="button" class="flex-1 text-left" on:click={() => selectForEquip(alt)}>
                <div class="flex items-center justify-between gap-2 flex-wrap">
                  <div class="flex items-center gap-1.5 flex-wrap">
                    <span class="font-medium">#{alt.rank} {alt.itemName}</span>
                    {#if inTrove}
                      <span class="rounded px-1.5 py-0.5 text-[9px] font-semibold bg-vitality/15 text-vitality border border-vitality/30">In Trove</span>
                    {/if}
                  </div>
                  <span class="text-xs text-muted-foreground shrink-0">
                    ML {alt.ml}{alt.isRaid ? ' · Raid' : ''}{alt.isRare ? ' · Rare' : ''}{alt.isMinor ? ' · Minor Artifact' : ''}
                  </span>
                </div>

                {#if tierDeltas.length > 0}
                  <div class="flex flex-wrap gap-1.5 mt-1">
                    {#each tierDeltas as td}
                      <span class="rounded px-1.5 py-0.5 text-[10px] font-mono {td.delta > 0 ? 'bg-vitality/15 text-vitality' : 'bg-blood/20 text-crimson'}">
                        {td.tier}: {formatDelta(td.delta)}
                      </span>
                    {/each}
                  </div>
                {/if}

                {#if alt.statDeltas && Object.keys(alt.statDeltas).length > 0}
                  <div class="flex flex-wrap gap-x-3 gap-y-1 mt-1">
                    {#each Object.entries(alt.statDeltas) as [stat, delta]}
                      <span class="text-xs {delta > 0 ? 'text-primary' : delta < 0 ? 'text-crimson' : 'text-muted-foreground'}">
                        {labelForStat(stat)}: {formatDelta(delta)}
                      </span>
                    {/each}
                  </div>
                {/if}

                {#if alt.augments && alt.augments.length > 0}
                  <div class="flex flex-wrap gap-1.5 mt-1.5 text-[10px] text-steel">
                    <span class="uppercase tracking-wider text-steel/70">Augments:</span>
                    {#each alt.augments as a}
                      <span class="rounded border border-carved bg-void/60 px-1.5 py-0.5">{a.color}: {a.name}</span>
                    {/each}
                  </div>
                {/if}
              </button>
              <button
                type="button"
                class="shrink-0 mt-0.5 p-1 rounded text-muted-foreground hover:text-foreground hover:bg-muted/60 transition-colors"
                title="View item details"
                on:click|stopPropagation={() => (detailItemName = alt.itemName)}
              >
                <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/></svg>
              </button>
            </div>

            {#if pendingEquip === alt}
              <div class="flex items-center justify-between gap-2 pt-2 border-t border-border/50">
                <span class="text-xs text-muted-foreground">Equip {alt.itemName}?</span>
                <div class="flex gap-2">
                  <button type="button" on:click={cancelEquip} class="px-2 py-1 text-xs rounded bg-muted text-muted-foreground hover:bg-muted/80 transition-colors">Cancel</button>
                  <button type="button" on:click={confirmEquip} class="px-2 py-1 text-xs rounded bg-primary text-primary-foreground hover:bg-primary/90 transition-colors">Confirm</button>
                </div>
              </div>
            {/if}
          </div>
        {/each}
      {/if}
    {/if}
  </div>
</div>

{#if detailItemName}
  <div
    class="fixed inset-0 z-[60] flex items-center justify-center p-6 bg-void/70 backdrop-blur-md"
    role="button"
    tabindex="-1"
    on:click|self={() => (detailItemName = null)}
    on:keydown={(e) => e.key === 'Escape' && (detailItemName = null)}
    transition:fade|global={{ duration: 150 }}
  >
    <div class="panel w-full max-w-3xl max-h-[85vh] flex flex-col shadow-2xl">
      <div class="flex items-center justify-between px-4 py-3 shrink-0">
        <h3 class="panel-title text-sm">{detailItemName}</h3>
        <button on:click={() => (detailItemName = null)} class="p-1 rounded text-steel hover:text-vellum hover:bg-carved transition-colors" title="Close">
          <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
               stroke-linecap="round" stroke-linejoin="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>
        </button>
      </div>
      <div class="gold-rule mx-4 shrink-0"></div>
      <div class="flex-1 min-h-0 overflow-y-auto p-4">
        <ItemDetail itemName={detailItemName} slot={null} slotDetail={null} mode="view" />
      </div>
    </div>
  </div>
{/if}
