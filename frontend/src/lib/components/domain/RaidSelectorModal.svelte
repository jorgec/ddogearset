<script lang="ts">
  import { createEventDispatcher } from 'svelte';
  import type { main } from '../../../../wailsjs/go/models';
  import {
    buildTroveRaidSelections,
    computeRaidExcludedItems,
    normalizeMode,
    normalizeRaidSelections,
    summarizeRaidSelections,
    type RaidRule,
    type RaidSelectionMode,
  } from '$lib/data/raidSelections';

  export let open = false;
  export let raids: main.CatalogRaidGroup[] = [];
  export let selections: Record<string, main.RaidSelectionRule> = {};
  export let maxLevel = 34;
  export let ownedNames: string[] = [];

  const dispatch = createEventDispatcher<{
    close: void;
    apply: Record<string, main.RaidSelectionRule>;
  }>();

  interface DraftEntry {
    mode: RaidSelectionMode;
    items: Set<string>;
  }

  let draft: Record<string, DraftEntry> = {};
  let expandedRaids = new Set<string>();
  let searchQuery = '';
  let onlyEligibleLevel = true;
  let wasOpen = false;

  $: ownedLowerSet = new Set(ownedNames.map((n) => n.trim().toLowerCase()).filter(Boolean));

  $: if (open && !wasOpen) {
    wasOpen = true;
    hydrateDraft();
  } else if (!open && wasOpen) {
    wasOpen = false;
  }

  function hydrateDraft() {
    const nextDraft: Record<string, DraftEntry> = {};
    const nextExpanded = new Set<string>();
    for (const raid of raids) {
      const rule = selections?.[raid.name];
      const mode = normalizeMode(rule?.mode);
      if (mode !== 'all') {
        nextDraft[raid.name] = {
          mode,
          items: new Set(rule?.items ?? []),
        };
      }
      if (mode === 'choose') {
        nextExpanded.add(raid.name);
      }
    }
    draft = nextDraft;
    expandedRaids = nextExpanded;
    searchQuery = '';
    onlyEligibleLevel = maxLevel < 34;
  }

  function modeFor(raidName: string): RaidSelectionMode {
    return draft[raidName]?.mode ?? 'all';
  }

  function isItemSelected(raidName: string, itemName: string): boolean {
    const entry = draft[raidName];
    if (!entry || entry.mode === 'all') return true;
    if (entry.mode === 'none') return false;
    return entry.items.has(itemName);
  }

  function setRaidMode(raid: main.CatalogRaidGroup, targetMode: RaidSelectionMode) {
    const prevMode = modeFor(raid.name);
    const next = { ...draft };
    const exp = new Set(expandedRaids);

    if (targetMode === 'all') {
      delete next[raid.name];
      exp.delete(raid.name);
    } else if (targetMode === 'none') {
      next[raid.name] = { mode: 'none', items: new Set() };
      exp.delete(raid.name);
    } else {
      let initialItems: Set<string>;
      if (prevMode === 'choose' && draft[raid.name]) {
        initialItems = new Set(draft[raid.name].items);
      } else if (prevMode === 'none') {
        initialItems = new Set();
      } else {
        initialItems = new Set((raid.items ?? []).map((it) => it.name));
      }
      next[raid.name] = { mode: 'choose', items: initialItems };
      exp.add(raid.name);
    }

    draft = next;
    expandedRaids = exp;
  }

  function toggleExpand(raidName: string) {
    const exp = new Set(expandedRaids);
    if (exp.has(raidName)) {
      exp.delete(raidName);
    } else {
      exp.add(raidName);
    }
    expandedRaids = exp;
  }

  function toggleItem(raid: main.CatalogRaidGroup, itemName: string) {
    const cur = draft[raid.name] ?? {
      mode: 'choose' as RaidSelectionMode,
      items: new Set((raid.items ?? []).map((i) => i.name)),
    };
    const items = new Set(cur.items);
    if (items.has(itemName)) {
      items.delete(itemName);
    } else {
      items.add(itemName);
    }
    draft = {
      ...draft,
      [raid.name]: { mode: 'choose', items },
    };
  }

  function setChooseItems(raid: main.CatalogRaidGroup, names: string[]) {
    draft = {
      ...draft,
      [raid.name]: { mode: 'choose', items: new Set(names) },
    };
  }

  function setAllRaidsMode(targetMode: 'all' | 'none') {
    if (targetMode === 'all') {
      draft = {};
      expandedRaids = new Set();
      return;
    }
    const next: Record<string, DraftEntry> = {};
    for (const raid of raids) {
      next[raid.name] = { mode: 'none', items: new Set() };
    }
    draft = next;
    expandedRaids = new Set();
  }

  function applyTrovePreset() {
    const preset = buildTroveRaidSelections(raids, ownedNames);
    const nextDraft: Record<string, DraftEntry> = {};
    const exp = new Set<string>();
    for (const [raidName, rule] of Object.entries(preset)) {
      const mode = normalizeMode(rule.mode);
      nextDraft[raidName] = { mode, items: new Set(rule.items ?? []) };
      if (mode === 'choose') {
        exp.add(raidName);
      }
    }
    draft = nextDraft;
    expandedRaids = exp;
  }

  function toRawRules(d: Record<string, DraftEntry>): Record<string, RaidRule> {
    const out: Record<string, RaidRule> = {};
    for (const [k, v] of Object.entries(d)) {
      if (v.mode === 'all') continue;
      out[k] = {
        mode: v.mode,
        items: v.mode === 'choose' ? Array.from(v.items) : [],
      };
    }
    return out;
  }

  function selectedCountForRaid(raid: main.CatalogRaidGroup): number {
    const entry = draft[raid.name];
    if (!entry || entry.mode === 'all') return raid.items?.length ?? 0;
    if (entry.mode === 'none') return 0;
    return (raid.items ?? []).filter((it) => entry.items.has(it.name)).length;
  }

  function itemOwnedInTrove(name: string): boolean {
    return ownedLowerSet.has(name.trim().toLowerCase());
  }

  function formatSlots(slots: string[] | undefined): string {
    if (!slots || slots.length === 0) return '';
    return slots.slice(0, 2).join('/');
  }

  $: q = searchQuery.trim().toLowerCase();

  $: filteredRaids = raids.filter((raid) => {
    if (onlyEligibleLevel && maxLevel > 0 && (raid.minLevel || 0) > maxLevel) {
      return false;
    }
    if (!q) return true;
    if (raid.name.toLowerCase().includes(q)) return true;
    if ((raid.adventurePack || '').toLowerCase().includes(q)) return true;
    return (raid.items ?? []).some((it) => it.name.toLowerCase().includes(q));
  });

  $: rawPreview = toRawRules(draft);
  $: summary = summarizeRaidSelections(raids, rawPreview);
  $: excludedCount = computeRaidExcludedItems(raids, rawPreview).length;

  function handleKeydown(e: KeyboardEvent) {
    if (!open) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      dispatch('close');
    }
  }

  function handleApply() {
    dispatch('apply', normalizeRaidSelections(rawPreview));
  }
</script>

<svelte:window on:keydown={handleKeydown} />

{#if open}
  <div
    class="fixed inset-0 z-50 flex items-center justify-center bg-void/80 backdrop-blur-sm p-4"
    role="dialog"
    aria-modal="true"
    aria-labelledby="raid-selector-title"
  >
    <button
      type="button"
      class="fixed inset-0 cursor-default"
      aria-label="Close raid item selector"
      on:click={() => dispatch('close')}
    ></button>

    <div class="relative z-10 flex flex-col w-full max-w-4xl max-h-[86vh] rounded-lg border border-gold/40 bg-obsidian text-vellum shadow-2xl overflow-hidden">
      <!-- Header -->
      <div class="flex items-start justify-between gap-4 px-5 py-3.5 border-b border-carved bg-void/40 shrink-0">
        <div>
          <h2 id="raid-selector-title" class="text-sm font-display uppercase tracking-wider text-gold">
            Raid Item Pool Selector
          </h2>
          <p class="text-[11px] text-steel mt-0.5">
            Choose <span class="text-vellum font-medium">0 items</span>, <span class="text-vellum font-medium">All items</span>, or specific items per raid. Multi-raid items remain allowed if any raid includes them.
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

      <!-- Toolbar -->
      <div class="px-5 py-3 border-b border-carved bg-obsidian space-y-2.5 shrink-0">
        <div class="flex flex-wrap items-center gap-2">
          <input
            type="text"
            bind:value={searchQuery}
            placeholder="Filter raids, packs, or item names..."
            class="flex-1 min-w-[220px] h-8 rounded border border-carved bg-void px-3 text-xs text-vellum placeholder:text-steel/50 focus:outline-none focus:border-gold/60"
          />
          <label class="flex items-center gap-1.5 text-xs text-steel cursor-pointer select-none px-2 py-1 rounded border border-carved bg-void/50">
            <input
              type="checkbox"
              bind:checked={onlyEligibleLevel}
              class="h-3.5 w-3.5 rounded border-carved text-gold focus:ring-gold"
            />
            <span>Raids ≤ ML {maxLevel}</span>
          </label>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-2 text-[11px]">
          <div class="flex flex-wrap items-center gap-1.5">
            <span class="text-steel uppercase tracking-wider text-[10px] mr-1">Bulk:</span>
            <button
              type="button"
              on:click={() => setAllRaidsMode('all')}
              class="px-2.5 py-1 rounded border border-carved bg-void/60 text-vellum hover:border-gold/60 hover:text-gold transition-colors"
            >All Raids: All</button>
            <button
              type="button"
              on:click={() => setAllRaidsMode('none')}
              class="px-2.5 py-1 rounded border border-carved bg-void/60 text-vellum hover:border-crimson/60 hover:text-crimson transition-colors"
            >All Raids: 0 items</button>
            {#if ownedNames.length > 0}
              <button
                type="button"
                on:click={applyTrovePreset}
                class="px-2.5 py-1 rounded border border-vitality/40 bg-vitality/10 text-vitality hover:bg-vitality/20 transition-colors"
              >Owned in Trove only</button>
            {/if}
          </div>
          <div class="text-steel">
            <span class="text-vellum font-medium">{summary.allowedItems}</span> / {summary.totalItems} unique raid items allowed
            {#if excludedCount > 0}
              <span class="text-crimson ml-1">({excludedCount} excluded)</span>
            {/if}
          </div>
        </div>
      </div>

      <!-- Raid list -->
      <div class="flex-1 min-h-0 overflow-y-auto px-5 py-3 space-y-2">
        {#if raids.length === 0}
          <div class="py-10 text-center text-xs text-steel">
            Raid catalog is still loading or unavailable.
          </div>
        {:else if filteredRaids.length === 0}
          <div class="py-10 text-center text-xs text-steel">
            No raids match the current filter.
          </div>
        {:else}
          {#each filteredRaids as raid (raid.name)}
            {@const currentMode = modeFor(raid.name)}
            {@const chosenCount = selectedCountForRaid(raid)}
            {@const totalInRaid = raid.items?.length ?? 0}
            {@const isExpanded = currentMode === 'choose' && expandedRaids.has(raid.name)}
            {@const troveInRaid = (raid.items ?? []).filter((it) => itemOwnedInTrove(it.name)).map((it) => it.name)}

            <div class="rounded border transition-colors {currentMode === 'none' ? 'border-carved bg-void/30 opacity-85' : currentMode === 'choose' ? 'border-gold/40 bg-void/60' : 'border-carved bg-carved/25'}">
              <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
                <div class="min-w-0 flex-1 flex items-center gap-2">
                  {#if currentMode === 'choose'}
                    <button
                      type="button"
                      on:click={() => toggleExpand(raid.name)}
                      class="p-0.5 rounded text-gold hover:bg-carved transition-colors shrink-0"
                      aria-label={isExpanded ? `Collapse ${raid.name} items` : `Expand ${raid.name} items`}
                    >
                      <svg class="h-3.5 w-3.5 transition-transform {isExpanded ? 'rotate-90' : ''}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                        <path d="m9 18 6-6-6-6" />
                      </svg>
                    </button>
                  {/if}
                  <div class="min-w-0">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <span class="text-xs font-medium text-vellum">{raid.name}</span>
                      <span class="rounded px-1.5 py-0.5 text-[10px] bg-void/80 border border-carved text-steel font-mono">
                        {raid.minLevel === raid.maxLevel ? `ML ${raid.maxLevel}` : `ML ${raid.minLevel}–${raid.maxLevel}`}
                      </span>
                      {#if raid.adventurePack}
                        <span class="text-[10px] text-steel/80 italic">{raid.adventurePack}</span>
                      {/if}
                    </div>
                  </div>
                </div>

                <div class="flex items-center gap-2.5 shrink-0">
                  <span class="text-[11px] font-mono {currentMode === 'none' ? 'text-crimson' : currentMode === 'choose' ? 'text-gold' : 'text-steel'}">
                    {chosenCount}/{totalInRaid}
                  </span>

                  <div class="inline-flex rounded border border-carved bg-void p-0.5 text-[11px]" role="group" aria-label="{raid.name} item selection">
                    <button
                      type="button"
                      on:click={() => setRaidMode(raid, 'none')}
                      class="px-2 py-0.5 rounded transition-colors {currentMode === 'none' ? 'bg-blood text-vellum font-medium' : 'text-steel hover:text-vellum'}"
                    >0 items</button>
                    <button
                      type="button"
                      on:click={() => setRaidMode(raid, 'all')}
                      class="px-2 py-0.5 rounded transition-colors {currentMode === 'all' ? 'bg-vitality/25 text-vitality font-medium' : 'text-steel hover:text-vellum'}"
                    >All items</button>
                    <button
                      type="button"
                      on:click={() => setRaidMode(raid, 'choose')}
                      class="px-2 py-0.5 rounded transition-colors {currentMode === 'choose' ? 'bg-gold/25 text-gold font-medium' : 'text-steel hover:text-vellum'}"
                    >Choose{currentMode === 'choose' ? (isExpanded ? ' ▾' : ' ▸') : ''}</button>
                  </div>
                </div>
              </div>

              {#if isExpanded}
                <div class="border-t border-carved/80 px-3 py-2.5 bg-void/50 space-y-2">
                  <div class="flex flex-wrap items-center justify-between gap-2 text-[11px]">
                    <div class="flex items-center gap-1.5">
                      <button
                        type="button"
                        on:click={() => setChooseItems(raid, (raid.items ?? []).map((i) => i.name))}
                        class="px-2 py-0.5 rounded border border-carved text-steel hover:text-vellum hover:border-gold/50 transition-colors"
                      >All</button>
                      <button
                        type="button"
                        on:click={() => setChooseItems(raid, [])}
                        class="px-2 py-0.5 rounded border border-carved text-steel hover:text-crimson hover:border-crimson/50 transition-colors"
                      >None</button>
                      {#if troveInRaid.length > 0}
                        <button
                          type="button"
                          on:click={() => setChooseItems(raid, troveInRaid)}
                          class="px-2 py-0.5 rounded border border-vitality/40 text-vitality hover:bg-vitality/15 transition-colors"
                        >In Trove ({troveInRaid.length})</button>
                      {/if}
                    </div>
                    <span class="text-[10px] text-steel">{chosenCount} of {totalInRaid} selected</span>
                  </div>

                  <div class="grid grid-cols-1 sm:grid-cols-2 gap-1.5 max-h-64 overflow-y-auto pr-1">
                    {#each raid.items ?? [] as item (item.name)}
                      {@const checked = isItemSelected(raid.name, item.name)}
                      {@const owned = itemOwnedInTrove(item.name)}
                      {@const highlighted = q.length > 0 && item.name.toLowerCase().includes(q)}
                      <label class="flex items-start gap-2 rounded border px-2 py-1.5 text-xs cursor-pointer transition-colors {checked ? 'border-gold/35 bg-carved/40 text-vellum' : 'border-carved/60 bg-void/40 text-steel/80 hover:border-carved'} {highlighted ? 'ring-1 ring-arcane/60' : ''}">
                        <input
                          type="checkbox"
                          {checked}
                          on:change={() => toggleItem(raid, item.name)}
                          class="mt-0.5 h-3.5 w-3.5 rounded border-carved text-gold focus:ring-gold shrink-0"
                        />
                        <div class="min-w-0 flex-1">
                          <div class="font-medium leading-snug truncate" title={item.name}>{item.name}</div>
                          <div class="flex flex-wrap items-center gap-1.5 mt-0.5 text-[10px] text-steel">
                            <span class="font-mono">ML {item.minLevel}</span>
                            {#if formatSlots(item.slots)}
                              <span>· {formatSlots(item.slots)}</span>
                            {/if}
                            {#if item.isMinor}
                              <span class="rounded px-1 bg-gold/15 text-gold border border-gold/30">Minor</span>
                            {/if}
                            {#if owned}
                              <span class="rounded px-1 bg-vitality/15 text-vitality border border-vitality/30">Trove</span>
                            {/if}
                          </div>
                        </div>
                      </label>
                    {/each}
                  </div>
                </div>
              {/if}
            </div>
          {/each}
        {/if}
      </div>

      <!-- Footer -->
      <div class="flex items-center justify-between gap-3 px-5 py-3 border-t border-carved bg-void/60 shrink-0">
        <button
          type="button"
          on:click={() => setAllRaidsMode('all')}
          class="px-3 py-1.5 text-xs rounded border border-carved text-steel hover:text-vellum hover:bg-carved/40 transition-colors"
        >Reset All</button>

        <div class="flex items-center gap-2">
          <button
            type="button"
            on:click={() => dispatch('close')}
            class="px-3.5 py-1.5 text-xs rounded border border-carved text-steel hover:text-vellum hover:bg-carved/40 transition-colors"
          >Cancel</button>
          <button
            type="button"
            on:click={handleApply}
            class="px-4 py-1.5 text-xs font-medium rounded bg-arcane text-white hover:bg-arcane/90 transition-colors"
          >Apply Raid Selection</button>
        </div>
      </div>
    </div>
  </div>
{/if}
