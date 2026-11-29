<script lang="ts">
  import { createEventDispatcher } from 'svelte';
  import type { main } from '../../../../wailsjs/go/models';
  import { configStore, troveImportStore, type SlotDetail } from '$lib/store';
  import { labelForStat } from '$lib/data/statTaxonomy';

  export let open = false;
  export let labelA = 'Pinned A';
  export let resultA: main.ResultPayload | null = null;
  export let labelB = 'Current B';
  export let resultB: main.ResultPayload | null = null;

  const dispatch = createEventDispatcher<{ close: void }>();

  const SLOT_ORDER = [
    'Helmet', 'Goggles', 'Necklace', 'Trinket', 'Cloak', 'Belt',
    'Ring_1', 'Ring_2', 'Gloves', 'Boots', 'Bracers', 'Armor',
    'Weapon1', 'Weapon2',
  ];

  let showAllSlots = false;

  $: ownedLower = new Set(($troveImportStore.ownedNames ?? []).map((n) => n.trim().toLowerCase()));

  $: slotRows = SLOT_ORDER.map((slot) => {
    const nameA = resultA?.gearSet?.[slot] || '';
    const nameB = resultB?.gearSet?.[slot] || '';
    const detailA = resultA?.slots?.[slot] as SlotDetail | undefined;
    const detailB = resultB?.slots?.[slot] as SlotDetail | undefined;
    return {
      slot,
      nameA,
      nameB,
      changed: nameA !== nameB,
      raidA: Boolean(detailA?.item?.is_raid),
      raidB: Boolean(detailB?.item?.is_raid),
      minorA: Boolean(detailA?.item?.minor),
      minorB: Boolean(detailB?.item?.minor),
      ownedA: Boolean(nameA && ownedLower.has(nameA.trim().toLowerCase())),
      ownedB: Boolean(nameB && ownedLower.has(nameB.trim().toLowerCase())),
    };
  });

  $: visibleSlots = showAllSlots ? slotRows : slotRows.filter((r) => r.changed);

  $: statRows = (() => {
    const keys: string[] = [];
    const seen = new Set<string>();
    for (const p of $configStore.stat_priorities ?? []) {
      if (!seen.has(p.stat)) {
        seen.add(p.stat);
        keys.push(p.stat);
      }
    }
    for (const k of [
      ...Object.keys(resultA?.realizedStats ?? {}),
      ...Object.keys(resultB?.realizedStats ?? {}),
    ]) {
      if (!seen.has(k)) {
        seen.add(k);
        keys.push(k);
      }
    }
    return keys.map((stat) => {
      const a = Number(resultA?.realizedStats?.[stat] ?? 0);
      const b = Number(resultB?.realizedStats?.[stat] ?? 0);
      return { stat, label: labelForStat(stat), a, b, delta: b - a };
    });
  })();

  $: setsA = new Set(resultA?.activeSets ?? []);
  $: setsB = new Set(resultB?.activeSets ?? []);
  $: sharedSets = [...setsA].filter((s) => setsB.has(s)).sort();
  $: onlyASets = [...setsA].filter((s) => !setsB.has(s)).sort();
  $: onlyBSets = [...setsB].filter((s) => !setsA.has(s)).sort();

  $: raidCountA = slotRows.filter((r) => r.raidA).length;
  $: raidCountB = slotRows.filter((r) => r.raidB).length;
  $: minorSlotA = slotRows.find((r) => r.minorA)?.slot ?? 'None';
  $: minorSlotB = slotRows.find((r) => r.minorB)?.slot ?? 'None';

  function formatDelta(d: number): string {
    const rounded = Math.round(d * 100) / 100;
    if (rounded > 0) return `+${rounded}`;
    return String(rounded);
  }

  function handleKeydown(e: KeyboardEvent) {
    if (!open) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      dispatch('close');
    }
  }
</script>

<svelte:window on:keydown={handleKeydown} />

{#if open && resultA && resultB}
  <div
    class="fixed inset-0 z-50 flex items-center justify-center bg-void/80 backdrop-blur-sm p-4"
    role="dialog"
    aria-modal="true"
    aria-labelledby="variant-compare-title"
  >
    <button
      type="button"
      class="fixed inset-0 cursor-default"
      aria-label="Close comparison"
      on:click={() => dispatch('close')}
    ></button>

    <div class="relative z-10 flex flex-col w-full max-w-5xl max-h-[88vh] rounded-lg border border-gold/40 bg-obsidian text-vellum shadow-2xl overflow-hidden">
      <div class="flex items-center justify-between px-5 py-3.5 border-b border-carved bg-void/40 shrink-0">
        <div>
          <h2 id="variant-compare-title" class="text-sm font-display uppercase tracking-wider text-gold">
            Build Comparison — {labelA} vs {labelB}
          </h2>
          <p class="text-[11px] text-steel mt-0.5">
            {slotRows.filter((r) => r.changed).length} differing gear slot(s) · Raid items: {raidCountA} vs {raidCountB} · Minor Artifact: {minorSlotA.replace('_', ' ')} vs {minorSlotB.replace('_', ' ')}
          </p>
        </div>
        <button
          type="button"
          on:click={() => dispatch('close')}
          class="p-1.5 rounded text-steel hover:text-vellum hover:bg-carved transition-colors"
          aria-label="Close"
        >
          <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <path d="M18 6 6 18" /><path d="m6 6 12 12" />
          </svg>
        </button>
      </div>

      <div class="flex-1 min-h-0 overflow-y-auto p-5 space-y-6">
        <!-- Stat Deltas -->
        <section class="space-y-2">
          <h3 class="text-xs font-semibold uppercase tracking-wider text-steel">Realized Priority &amp; Combat Stats</h3>
          <div class="overflow-x-auto rounded border border-carved bg-void/40">
            <table class="w-full text-xs">
              <thead class="text-[10px] uppercase text-steel border-b border-carved bg-void/60">
                <tr>
                  <th class="px-3 py-2 text-left">Stat</th>
                  <th class="px-3 py-2 text-right">{labelA}</th>
                  <th class="px-3 py-2 text-right">{labelB}</th>
                  <th class="px-3 py-2 text-right">Delta (B − A)</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-carved/60">
                {#each statRows as row (row.stat)}
                  <tr class="hover:bg-carved/25">
                    <td class="px-3 py-1.5 font-medium text-vellum">{row.label}</td>
                    <td class="px-3 py-1.5 text-right font-mono text-steel">{row.a}</td>
                    <td class="px-3 py-1.5 text-right font-mono text-vellum">{row.b}</td>
                    <td class="px-3 py-1.5 text-right font-mono font-semibold {row.delta > 0 ? 'text-vitality' : row.delta < 0 ? 'text-crimson' : 'text-steel/60'}">
                      {row.delta === 0 ? '0' : formatDelta(row.delta)}
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        </section>

        <!-- Slot-by-Slot Comparison -->
        <section class="space-y-2">
          <div class="flex items-center justify-between gap-2">
            <h3 class="text-xs font-semibold uppercase tracking-wider text-steel">Gear Slot Differences</h3>
            <label class="flex items-center gap-1.5 text-xs text-steel cursor-pointer select-none">
              <input type="checkbox" bind:checked={showAllSlots} class="h-3.5 w-3.5 rounded border-carved text-gold" />
              <span>Show all 14 slots</span>
            </label>
          </div>
          {#if visibleSlots.length === 0}
            <p class="text-xs text-steel italic">Both builds equip identical items in every slot.</p>
          {:else}
            <div class="overflow-x-auto rounded border border-carved bg-void/40">
              <table class="w-full text-xs">
                <thead class="text-[10px] uppercase text-steel border-b border-carved bg-void/60">
                  <tr>
                    <th class="px-3 py-2 text-left">Slot</th>
                    <th class="px-3 py-2 text-left">{labelA}</th>
                    <th class="px-3 py-2 text-left">{labelB}</th>
                  </tr>
                </thead>
                <tbody class="divide-y divide-carved/60">
                  {#each visibleSlots as row (row.slot)}
                    <tr class="{row.changed ? 'bg-gold/5' : ''}">
                      <td class="px-3 py-1.5 font-medium text-steel whitespace-nowrap">{row.slot.replace('_', ' ')}</td>
                      <td class="px-3 py-1.5">
                        <span class={row.changed ? 'text-vellum' : 'text-steel'}>{row.nameA || '—'}</span>
                        {#if row.raidA}<span class="ml-1 rounded px-1 text-[9px] bg-gold/15 text-gold border border-gold/30">Raid</span>{/if}
                        {#if row.ownedA}<span class="ml-1 rounded px-1 text-[9px] bg-vitality/15 text-vitality border border-vitality/30">Trove</span>{/if}
                      </td>
                      <td class="px-3 py-1.5">
                        <span class={row.changed ? 'text-gold font-medium' : 'text-steel'}>{row.nameB || '—'}</span>
                        {#if row.raidB}<span class="ml-1 rounded px-1 text-[9px] bg-gold/15 text-gold border border-gold/30">Raid</span>{/if}
                        {#if row.ownedB}<span class="ml-1 rounded px-1 text-[9px] bg-vitality/15 text-vitality border border-vitality/30">Trove</span>{/if}
                      </td>
                    </tr>
                  {/each}
                </tbody>
              </table>
            </div>
          {/if}
        </section>

        <!-- Active Set Bonuses -->
        <section class="grid grid-cols-1 md:grid-cols-3 gap-3">
          <div class="rounded border border-carved bg-void/40 p-3 space-y-1.5">
            <h4 class="text-[11px] font-semibold uppercase tracking-wider text-crimson">Only in {labelA} ({onlyASets.length})</h4>
            {#each onlyASets as s}
              <p class="text-xs text-steel">{s}</p>
            {:else}
              <p class="text-xs text-steel/50 italic">None</p>
            {/each}
          </div>
          <div class="rounded border border-carved bg-void/40 p-3 space-y-1.5">
            <h4 class="text-[11px] font-semibold uppercase tracking-wider text-vitality">Only in {labelB} ({onlyBSets.length})</h4>
            {#each onlyBSets as s}
              <p class="text-xs text-vellum">{s}</p>
            {:else}
              <p class="text-xs text-steel/50 italic">None</p>
            {/each}
          </div>
          <div class="rounded border border-carved bg-void/40 p-3 space-y-1.5">
            <h4 class="text-[11px] font-semibold uppercase tracking-wider text-steel">Shared Sets ({sharedSets.length})</h4>
            {#each sharedSets as s}
              <p class="text-xs text-steel">{s}</p>
            {:else}
              <p class="text-xs text-steel/50 italic">None</p>
            {/each}
          </div>
        </section>
      </div>

      <div class="flex justify-end px-5 py-3 border-t border-carved bg-void/60 shrink-0">
        <button
          type="button"
          on:click={() => dispatch('close')}
          class="px-4 py-1.5 text-xs rounded border border-carved text-steel hover:text-vellum hover:bg-carved/40 transition-colors"
        >Close</button>
      </div>
    </div>
  </div>
{/if}
