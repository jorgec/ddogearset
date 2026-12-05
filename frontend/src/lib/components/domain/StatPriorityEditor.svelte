<script lang="ts">
  // Five tier lanes (docs/TIERED_SOLVER_FRONTEND_SPEC.md §3).
  //
  // Lanes rather than a tier dropdown per row because the model has two
  // orthogonal dimensions — tier, and intra-tier rank via array order — and a
  // flat list with a <select> renders only one of them visibly. Which lane a
  // chip is in = its tier; its position in the lane = its rank. This is also
  // what delivers INV-1 structurally: a chip is one node with one parent, so it
  // cannot exist in two tiers at once and the duplicate-across-tiers payload
  // the solver rejects is simply unconstructable here.

  import { tick } from 'svelte';
  import { configStore, resultStore, showToast, statSetUndoSnapshot, highlightedStats } from '$lib/store';
  import StatPicker from './StatPicker.svelte';
  import {
      TIERS,
      TIER_META,
      canAddStat,
      cloneLanes,
      emptyLanes,
      findTier,
      hydrateLanes,
      isValidCap,
      moveStatWithinTier,
      moveStatToTier,
      serializePriorities,
      CAP_ERROR,
  } from '$lib/data/statPriorities';
  import type { Lanes, StatChip, Tier } from '$lib/data/statPriorities';
  import { labelForStat, noteForStat } from '$lib/data/statTaxonomy';
  import { dndzone } from 'svelte-dnd-action';
  import { flip } from 'svelte/animate';

  interface DndChip extends StatChip {
      id: string;
  }

  const FLIP_MS = 200;
  const DND_DROP_STYLE = {
      outline: '2px dashed hsl(var(--primary) / 0.4)',
      outlineOffset: '2px',
  };

  $: lanes = hydrateLanes($configStore.stat_priorities);

  let dndItems: Record<Tier, DndChip[]> = { 1: [], 2: [], 3: [], 4: [], 5: [] };
  let dragging = false;

  // Sync dndItems from the store when not mid-drag. During drag, dndItems
  // diverges from lanes (consider events update visual state only); finalize
  // commits back to the store, which re-triggers this sync.
  $: if (!dragging) {
      dndItems = Object.fromEntries(
          TIERS.map(t => [t, lanes[t].map(c => ({ ...c, id: c.stat }))])
      ) as Record<Tier, DndChip[]>;
  }

  let openPickerTier: Tier | null = null;
  let editingCapKey: string | null = null;
  let capDraft = '';
  let editingFloorKey: string | null = null;
  let floorDraft = '';
  let openSubSelKey: string | null = null;

  const WILDCARD_SUB_OPTIONS: Record<string, { label: string; stat: string }[]> = {
      'any debuff': [
          { label: 'Legendary Salt (Slow)', stat: 'legendary salt' },
          { label: 'Legendary Dust (PRR / Hamp)', stat: 'legendary dust' },
          { label: 'Vulnerability (All)', stat: 'vulnerability' },
          { label: 'Legendary Ash (MRR / SP)', stat: 'legendary ash' },
          { label: 'Legendary Ooze (PRR / MRR)', stat: 'legendary ooze' },
          { label: 'Destruction (AC / Fort)', stat: 'destruction' },
          { label: 'Shattermantle (SR)', stat: 'shattermantle' },
          { label: 'Freezing Ice / Legendary Ice', stat: 'freezing ice' },
      ],
      'any weapon proc': [
          { label: 'Dripping with Magma', stat: 'dripping with magma' },
          { label: 'Bitter Frostbite', stat: 'bitter frostbite' },
          { label: 'Lightning Lash', stat: 'lightning lash' },
          { label: 'Lingering Acidic Burn', stat: 'lingering acidic burn' },
          { label: 'Rippling Energy', stat: 'rippling energy' },
          { label: 'Rupturing Echo', stat: 'rupturing echo' },
          { label: 'Alchemical Fire Attunement', stat: 'alchemical fire attunement' },
          { label: 'Alchemical Water Attunement', stat: 'alchemical water attunement' },
          { label: 'Alchemical Air Attunement', stat: 'alchemical air attunement' },
          { label: 'Alchemical Earth Attunement', stat: 'alchemical earth attunement' },
          { label: 'Legendary Salt', stat: 'legendary salt' },
          { label: 'Legendary Dust', stat: 'legendary dust' },
          { label: 'Vulnerability', stat: 'vulnerability' },
      ],
      'any damage proc': [
          { label: 'Dripping with Magma (Fire)', stat: 'dripping with magma' },
          { label: 'Bitter Frostbite (Cold)', stat: 'bitter frostbite' },
          { label: 'Lightning Lash (Electric)', stat: 'lightning lash' },
          { label: 'Lingering Acidic Burn (Acid)', stat: 'lingering acidic burn' },
          { label: 'Rippling Energy (Force)', stat: 'rippling energy' },
          { label: 'Rupturing Echo (Sonic)', stat: 'rupturing echo' },
          { label: 'Grip of Venom (Poison)', stat: 'grip of venom' },
          { label: 'Revel in Blood (Bleed)', stat: 'revel in blood' },
      ],
      'any elemental attunement': [
          { label: 'Alchemical Fire Attunement', stat: 'alchemical fire attunement' },
          { label: 'Alchemical Water Attunement', stat: 'alchemical water attunement' },
          { label: 'Alchemical Air Attunement', stat: 'alchemical air attunement' },
          { label: 'Alchemical Earth Attunement', stat: 'alchemical earth attunement' },
      ],
  };

  function subOptionsFor(stat: string) {
      return WILDCARD_SUB_OPTIONS[stat.trim().toLowerCase()] ?? null;
  }

  function toggleSubSelection(tier: Tier, stat: string, subStat: string) {
      const next = cloneLanes(lanes);
      const idx = next[tier].findIndex((c) => c.stat === stat);
      if (idx < 0) return;
      const cur = new Set(next[tier][idx].sub_selections ?? []);
      if (cur.has(subStat)) cur.delete(subStat);
      else cur.add(subStat);
      if (cur.size === 0) {
          delete next[tier][idx].sub_selections;
      } else {
          next[tier][idx].sub_selections = [...cur];
      }
      commit(next);
  }

  function clearSubSelections(tier: Tier, stat: string) {
      const next = cloneLanes(lanes);
      const idx = next[tier].findIndex((c) => c.stat === stat);
      if (idx < 0) return;
      delete next[tier][idx].sub_selections;
      commit(next);
  }

  function splitSubSelections(tier: Tier, stat: string) {
      const chip = lanes[tier].find((c) => c.stat === stat);
      const subs = chip?.sub_selections ?? [];
      if (subs.length === 0) return;
      const next = cloneLanes(lanes);
      const idx = next[tier].findIndex((c) => c.stat === stat);
      if (idx >= 0) next[tier].splice(idx, 1);
      for (const s of subs) {
          if (!findTier(next, s)) {
              next[tier].push({ stat: s });
          }
      }
      commit(next);
      openSubSelKey = null;
  }

  $: unmatched = new Set(
      ($resultStore?.unmatchedPriorities ?? []).map((s: string) => s.toLowerCase())
  );

  function commit(next: Lanes, { fromStatSet = false } = {}) {
      $configStore.stat_priorities = serializePriorities(next);
      if (!fromStatSet) $statSetUndoSnapshot = null;
  }

  function handleConsider(tier: Tier, e: CustomEvent<{items: DndChip[]}>) {
      dragging = true;
      dndItems[tier] = e.detail.items;
      dndItems = dndItems;
  }

  function handleFinalize(tier: Tier, e: CustomEvent<{items: DndChip[]}>) {
      dndItems[tier] = e.detail.items;
      dndItems = dndItems;
      const next = emptyLanes();
      for (const t of TIERS) {
          next[t] = dndItems[t].map(({ id, ...rest }) => rest);
      }
      commit(next);
      dragging = false;
  }

  function addStat(tier: Tier, stat: string) {
      const trimmed = stat.trim();
      if (!trimmed) return;

      const existing = findTier(lanes, trimmed);
      if (existing) {
          showToast(
              `"${labelForStat(trimmed)}" is already in Tier ${existing}. Drag it to change its tier.`,
              'info'
          );
          return;
      }

      const verdict = canAddStat(lanes, trimmed);
      if (!verdict.ok) {
          showToast(verdict.reason ?? 'That stat cannot be added.', 'error');
          return;
      }

      const next = cloneLanes(lanes);
      next[tier].push({ stat: trimmed });
      commit(next);
      openPickerTier = null;
  }

  function removeStat(tier: Tier, stat: string) {
      const next = cloneLanes(lanes);
      const idx = next[tier].findIndex(c => c.stat === stat);
      if (idx >= 0) next[tier].splice(idx, 1);
      commit(next);
  }

  function capKey(tier: Tier, stat: string) {
      return `${tier}:${stat}`;
  }

  function startCapEdit(tier: Tier, chip: DndChip) {
      cancelFloorEdit();
      editingCapKey = capKey(tier, chip.id);
      capDraft = chip.cap ? String(chip.cap) : '';
  }

  function startFloorEdit(tier: Tier, chip: DndChip) {
      cancelCapEdit();
      editingFloorKey = capKey(tier, chip.id);
      floorDraft = chip.min_floor ? String(chip.min_floor) : '';
  }

  function cancelFloorEdit() {
      editingFloorKey = null;
      floorDraft = '';
  }

  function commitFloorEdit(tier: Tier, stat: string) {
      const raw = floorDraft.trim();
      const next = cloneLanes(lanes);
      const idx = next[tier].findIndex(c => c.stat === stat);
      if (idx < 0) { cancelFloorEdit(); return; }
      if (raw === '') {
          delete next[tier][idx].min_floor;
          commit(next);
          cancelFloorEdit();
          return;
      }
      if (!isValidCap(raw)) {
          showToast('Min floor must be a positive integer.', 'error');
          return;
      }
      next[tier][idx].min_floor = parseInt(raw, 10);
      commit(next);
      cancelFloorEdit();
  }

  function handleFloorKeydown(e: KeyboardEvent, tier: Tier, stat: string) {
      if (e.key === 'Enter') {
          e.preventDefault();
          commitFloorEdit(tier, stat);
      } else if (e.key === 'Escape') {
          e.preventDefault();
          cancelFloorEdit();
      }
  }

  function cancelCapEdit() {
      editingCapKey = null;
      capDraft = '';
  }

  function commitCapEdit(tier: Tier, stat: string) {
      const raw = capDraft.trim();
      const next = cloneLanes(lanes);
      const idx = next[tier].findIndex(c => c.stat === stat);
      if (idx < 0) { cancelCapEdit(); return; }

      if (raw === '') {
          delete next[tier][idx].cap;
          commit(next);
          cancelCapEdit();
          return;
      }

      if (!isValidCap(raw)) {
          showToast(CAP_ERROR, 'error');
          return;
      }

      next[tier][idx].cap = parseInt(raw, 10);
      commit(next);
      cancelCapEdit();
  }

  function handleCapKeydown(e: KeyboardEvent, tier: Tier, stat: string) {
      if (e.key === 'Enter') {
          e.preventDefault();
          commitCapEdit(tier, stat);
      } else if (e.key === 'Escape') {
          e.preventDefault();
          cancelCapEdit();
      }
  }

  function togglePicker(tier: Tier) {
      openPickerTier = openPickerTier === tier ? null : tier;
  }

  let chipNodes = new Map<string, HTMLElement>();
  function registerChipNode(node: HTMLElement, stat: string) {
      let currentStat = stat;
      chipNodes.set(currentStat, node);
      return {
          update(nextStat: string) {
              if (nextStat !== currentStat) {
                  chipNodes.delete(currentStat);
                  currentStat = nextStat;
                  chipNodes.set(currentStat, node);
              }
          },
          destroy() {
              if (chipNodes.get(currentStat) === node) {
                  chipNodes.delete(currentStat);
              }
          },
      };
  }

  async function focusStatChip(stat: string) {
      await tick();
      chipNodes.get(stat)?.focus();
  }

  async function moveChipWithin(tier: Tier, stat: string, delta: -1 | 1) {
      const next = moveStatWithinTier(lanes, tier, stat, delta);
      commit(next);
      await focusStatChip(stat);
  }

  async function changeChipTier(fromTier: Tier, stat: string, toTier: Tier) {
      const next = moveStatToTier(lanes, fromTier, stat, toTier);
      commit(next);
      await focusStatChip(stat);
  }

  function handleTierSelectChange(fromTier: Tier, stat: string, e: Event) {
      const target = e.currentTarget as HTMLSelectElement;
      const toTier = Number(target.value) as Tier;
      void changeChipTier(fromTier, stat, toTier);
  }

  function handleChipKeydown(e: KeyboardEvent, tier: Tier, stat: string) {
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === 'INPUT' || target.tagName === 'SELECT' || target.tagName === 'TEXTAREA')) {
          return;
      }
      if (e.key === 'ArrowUp') {
          e.preventDefault();
          void moveChipWithin(tier, stat, -1);
      } else if (e.key === 'ArrowDown') {
          e.preventDefault();
          void moveChipWithin(tier, stat, 1);
      } else if (e.key >= '1' && e.key <= '5') {
          e.preventDefault();
          const targetTier = Number(e.key) as Tier;
          void changeChipTier(tier, stat, targetTier);
      } else if (e.key === 'Delete' || e.key === 'Backspace') {
          e.preventDefault();
          removeStat(tier, stat);
      }
  }
</script>

<div class="space-y-4">
  <p class="text-xs text-muted-foreground">
    Drag stats or use ▲/▼ and Tier selectors (or keyboard ArrowUp/ArrowDown, 1–5, Delete on a focused chip).
  </p>

  {#each TIERS as tier (tier)}
    <div class="rounded-lg border border-border bg-card/20 p-3 space-y-2">
      <div class="flex items-baseline justify-between gap-2">
        <div class="min-w-0">
          <h4 class="text-sm font-semibold">
            <span class="text-muted-foreground mr-1">Tier {tier}</span>{TIER_META[tier].header}
          </h4>
          <p class="text-[11px] text-muted-foreground">{TIER_META[tier].sub}</p>
          {#if tier === 1}
            <p class="text-[11px] text-primary/80 mt-0.5">
              Filigrees are only counted toward Tier 1. Tiers 2–5 are optimized from items,
              augments and set bonuses only.
            </p>
          {/if}
        </div>

        <div class="shrink-0">
          <button
            type="button"
            class="rounded-md border border-border bg-secondary text-secondary-foreground px-2 py-1 text-xs hover:bg-secondary/80 transition-colors"
            on:click={() => togglePicker(tier)}
          >Add stat ▾</button>
        </div>
      </div>

      <div
        use:dndzone={{items: dndItems[tier], type: 'stat-chip', flipDurationMs: FLIP_MS, dropTargetStyle: DND_DROP_STYLE}}
        on:consider={(e) => handleConsider(tier, e)}
        on:finalize={(e) => handleFinalize(tier, e)}
        class="min-h-[2.5rem] space-y-1.5 rounded-md"
      >
        {#each dndItems[tier] as chip, idx (chip.id)}
          <!-- svelte-ignore a11y-no-noninteractive-tabindex -->
          <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
          <div
            use:registerChipNode={chip.stat}
            animate:flip={{duration: FLIP_MS}}
            tabindex="0"
            role="listitem"
            on:keydown={(e) => handleChipKeydown(e, tier, chip.stat)}
            class="rounded-md border bg-card px-2 py-1.5 text-sm transition-colors touch-none focus:outline-none focus:ring-1 focus:ring-gold
              {$highlightedStats.includes(chip.stat.toLowerCase()) ? 'border-primary ring-1 ring-primary' : 'border-border'}"
          >
            <div class="flex items-center gap-2">
              <span
                class="cursor-grab text-muted-foreground/50 hover:text-muted-foreground select-none text-xs leading-none"
                aria-label="Drag to reorder"
              >⠿</span>

              <span class="font-medium truncate" title={chip.stat}>{labelForStat(chip.stat)}</span>

              {#if unmatched.has(chip.stat.toLowerCase())}
                <span
                  class="shrink-0 rounded bg-destructive/20 text-crimson px-1.5 py-0.5 text-[10px] font-semibold"
                  title="The last solve found no sources for this stat in the data files."
                >no matches</span>
              {/if}
              {#if chip.weight_unit === 'per_point' && chip.weight}
                <span class="shrink-0 rounded bg-gold/15 border border-gold/40 text-gold px-1.5 py-0.5 text-[10px]">{chip.weight}/pt</span>
              {/if}
              {#if chip.tolerance}
                <span class="shrink-0 rounded bg-arcane/15 border border-arcane/40 text-arcane px-1.5 py-0.5 text-[10px]">±{chip.tolerance}</span>
              {/if}
              {#if chip.parity === 'even'}
                <span class="shrink-0 rounded bg-gold/15 border border-gold/40 text-gold px-1.5 py-0.5 text-[10px]">even</span>
              {/if}

              <div class="ml-auto flex items-center gap-1.5 shrink-0">
                <div class="inline-flex items-center gap-0.5">
                  <button
                    type="button"
                    disabled={idx === 0}
                    on:click={() => moveChipWithin(tier, chip.stat, -1)}
                    class="px-1 py-0.5 text-[10px] rounded border border-border text-muted-foreground hover:text-foreground disabled:opacity-30"
                    title="Move up within tier (ArrowUp)"
                    aria-label="Move {labelForStat(chip.stat)} up"
                  >▲</button>
                  <button
                    type="button"
                    disabled={idx === dndItems[tier].length - 1}
                    on:click={() => moveChipWithin(tier, chip.stat, 1)}
                    class="px-1 py-0.5 text-[10px] rounded border border-border text-muted-foreground hover:text-foreground disabled:opacity-30"
                    title="Move down within tier (ArrowDown)"
                    aria-label="Move {labelForStat(chip.stat)} down"
                  >▼</button>
                </div>

                <select
                  value={String(tier)}
                  on:change={(e) => handleTierSelectChange(tier, chip.stat, e)}
                  class="h-6 rounded border border-border bg-obsidian px-1 text-[10px] text-steel focus:outline-none focus:border-gold"
                  aria-label="Tier for {labelForStat(chip.stat)}"
                  title="Move to another tier (keys 1–5)"
                >
                  {#each TIERS as t}
                    <option value={String(t)}>T{t}</option>
                  {/each}
                </select>

                {#if subOptionsFor(chip.stat)}
                  <button
                    type="button"
                    class="rounded border px-1.5 py-0.5 text-[10px] transition-colors {chip.sub_selections?.length ? 'border-gold/60 bg-gold/15 text-gold' : 'border-border text-muted-foreground hover:text-foreground hover:border-primary'}"
                    on:click={() => {
                      const k = capKey(tier, chip.id);
                      openSubSelKey = openSubSelKey === k ? null : k;
                    }}
                    title="Filter which procs/debuffs satisfy this wildcard (OR semantics)"
                  >{chip.sub_selections?.length ? `filter (${chip.sub_selections.length})` : 'filter: all'}</button>
                {/if}

                {#if editingFloorKey === capKey(tier, chip.id)}
                  <input
                    type="text"
                    bind:value={floorDraft}
                    on:keydown={(e) => handleFloorKeydown(e, tier, chip.id)}
                    on:blur={cancelFloorEdit}
                    placeholder="Min"
                    title="Soft Stage-0 minimum target across all sources"
                    class="h-6 w-16 rounded border border-input bg-transparent px-1 text-xs focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
                  />
                {:else}
                  <button
                    type="button"
                    class="rounded border px-1.5 py-0.5 text-[10px] transition-colors {chip.min_floor ? 'border-arcane/60 bg-arcane/15 text-arcane' : 'border-border text-muted-foreground hover:text-foreground hover:border-primary'}"
                    on:click={() => startFloorEdit(tier, chip)}
                    title="Soft minimum target solved in Stage 0 before maximizing tiers"
                  >{chip.min_floor ? `min ${chip.min_floor}` : '+ min'}</button>
                {/if}

                {#if editingCapKey === capKey(tier, chip.id)}
                  <input
                    type="text"
                    bind:value={capDraft}
                    on:keydown={(e) => handleCapKeydown(e, tier, chip.id)}
                    on:blur={cancelCapEdit}
                    placeholder="Gear cap"
                    title="Gear Cap (items, augments & sets only)"
                    class="h-6 w-20 rounded border border-input bg-transparent px-1 text-xs focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
                  />
                {:else}
                  <button
                    type="button"
                    class="rounded border border-border px-1.5 py-0.5 text-[10px] text-muted-foreground hover:text-foreground hover:border-primary transition-colors"
                    on:click={() => startCapEdit(tier, chip)}
                    title="Gear Cap (items, augments & sets only) — stops rewarding above this value"
                  >{chip.cap ? `gear cap ${chip.cap}` : '+ gear cap'}</button>
                {/if}

                <button
                  type="button"
                  class="text-crimson hover:text-crimson/80 font-bold"
                  on:click={() => removeStat(tier, chip.id)}
                  aria-label="Remove">&times;</button>
              </div>
            </div>

            {#if noteForStat(chip.stat)}
              <p class="mt-1 pl-6 text-[10px] text-muted-foreground italic">{noteForStat(chip.stat)}</p>
            {/if}

            {#if openSubSelKey === capKey(tier, chip.id)}
              {@const opts = subOptionsFor(chip.stat) ?? []}
              <div class="mt-2 ml-6 rounded border border-carved bg-void/70 p-2 space-y-2">
                <div class="flex items-center justify-between text-[10px] text-steel">
                  <span>Match any checked (leave all unchecked for any):</span>
                  <div class="flex items-center gap-2">
                    {#if chip.sub_selections?.length}
                      <button
                        type="button"
                        on:click={() => clearSubSelections(tier, chip.stat)}
                        class="text-steel hover:text-vellum underline"
                      >All</button>
                      <button
                        type="button"
                        on:click={() => splitSubSelections(tier, chip.stat)}
                        class="text-gold hover:underline"
                        title="Replace this wildcard with individual priorities so all checked ones are sought simultaneously"
                      >Split as individual</button>
                    {/if}
                    <button
                      type="button"
                      on:click={() => (openSubSelKey = null)}
                      class="text-steel hover:text-vellum"
                    >Done</button>
                  </div>
                </div>
                <div class="grid grid-cols-1 sm:grid-cols-2 gap-1">
                  {#each opts as opt (opt.stat)}
                    {@const checked = (chip.sub_selections ?? []).includes(opt.stat)}
                    <label class="flex items-center gap-1.5 text-[11px] text-vellum cursor-pointer">
                      <input
                        type="checkbox"
                        {checked}
                        on:change={() => toggleSubSelection(tier, chip.stat, opt.stat)}
                        class="h-3 w-3 rounded border-input text-gold"
                      />
                      <span class="truncate">{opt.label}</span>
                    </label>
                  {/each}
                </div>
              </div>
            {/if}
          </div>
        {/each}
      </div>

      {#if dndItems[tier]?.length === 0 && !dragging}
        <div class="rounded border border-dashed border-border/70 px-3 py-2 text-[11px] text-muted-foreground">
          No solve stage runs for an empty tier
        </div>
      {/if}
    </div>
  {/each}
</div>

{#if openPickerTier !== null}
  <StatPicker
    buildType={$configStore.build_type}
    on:select={(e) => { if (openPickerTier !== null) addStat(openPickerTier, e.detail); }}
    on:close={() => (openPickerTier = null)}
  />
{/if}
