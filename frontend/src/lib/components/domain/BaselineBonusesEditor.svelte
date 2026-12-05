<script lang="ts">
  import { get } from 'svelte/store';
  import { configStore, showToast } from '$lib/store';
  import { FLAT_STATS, labelForStat } from '$lib/data/statTaxonomy';
  import { main as mainModels } from '../../../../wailsjs/go/models';
  import type { main } from '../../../../wailsjs/go/models';

  interface Props {
    bonuses?: main.BaselineBonus[];
    onchange?: (next: main.BaselineBonus[]) => void;
  }

  let { bonuses = [], onchange }: Props = $props();

  const BONUS_TYPES = [
    'Equipment',
    'Enhancement',
    'Insightful',
    'Quality',
    'Artifact',
    'Profane',
    'Festive',
    'Exceptional',
    'Competence',
    'Sacred',
    'Stacking',
    'Luck',
    'Morale',
    'Alchemical',
    'Circumstance',
  ];

  let draftStat = $state('');
  let draftBonusType = $state('Enhancement');
  let draftValue = $state('');
  let draftSource = $state('');

  let knownStats = $derived.by(() => {
    const seen = new Set<string>();
    const out: { stat: string; label: string }[] = [];
    for (const p of $configStore.stat_priorities ?? []) {
      const k = (p.stat || '').trim();
      if (k && !seen.has(k.toLowerCase())) {
        seen.add(k.toLowerCase());
        out.push({ stat: k, label: labelForStat(k) });
      }
    }
    for (const entry of FLAT_STATS) {
      const k = entry.stat;
      if (!seen.has(k.toLowerCase())) {
        seen.add(k.toLowerCase());
        out.push({ stat: k, label: entry.label });
      }
    }
    return out;
  });

  function emitUpdate(next: main.BaselineBonus[]) {
    if (onchange) {
      onchange(next);
    } else {
      const cur = get(configStore);
      configStore.set({ ...cur, baseline_bonuses: next } as main.OptimizationPayload);
    }
  }

  function addBonus() {
    const stat = draftStat.trim();
    const val = Number(draftValue);
    if (!stat) {
      showToast('Enter a stat name for the baseline bonus.', 'error');
      return;
    }
    if (!Number.isFinite(val) || val <= 0) {
      showToast('Baseline bonus value must be a positive number.', 'error');
      return;
    }
    const entry = mainModels.BaselineBonus.createFrom({
      stat,
      bonus_type: draftBonusType || 'Stacking',
      value: val,
      source: draftSource.trim() || undefined,
    });
    emitUpdate([...bonuses, entry]);
    draftStat = '';
    draftValue = '';
    draftSource = '';
  }

  function removeBonus(idx: number) {
    emitUpdate(bonuses.filter((_, i) => i !== idx));
  }

  function addQuickExample(stat: string, bonus_type: string, value: number, source: string) {
    const entry = mainModels.BaselineBonus.createFrom({ stat, bonus_type, value, source });
    emitUpdate([...bonuses, entry]);
  }
</script>

<div class="space-y-3">
  <p class="text-[11px] text-muted-foreground">
    List bonuses your character already gets outside of gear (e.g. Insightful Deadly from Battle Trance,
    Reaper Dodge, or Past Lives) so the builder won't waste gear slots duplicating bonuses that don't stack.
  </p>

  <div class="flex flex-wrap items-center gap-1.5 text-[10px]">
    <span class="text-steel">Quick examples:</span>
    <button
      type="button"
      onclick={() => addQuickExample('deadly', 'Insightful', 15, 'Battle Trance')}
      class="px-2 py-0.5 rounded border border-carved text-vellum/90 hover:border-gold hover:text-gold transition-colors"
    >+15 Insightful Deadly (Trance)</button>
    <button
      type="button"
      onclick={() => addQuickExample('dodge', 'Enhancement', 3, 'Reaper Tree')}
      class="px-2 py-0.5 rounded border border-carved text-vellum/90 hover:border-gold hover:text-gold transition-colors"
    >+3 Dodge (Reaper)</button>
    <button
      type="button"
      onclick={() => addQuickExample('prr', 'Stacking', 36, 'Past Lives')}
      class="px-2 py-0.5 rounded border border-carved text-vellum/90 hover:border-gold hover:text-gold transition-colors"
    >+36 PRR (Past Lives)</button>
  </div>

  <div class="grid grid-cols-1 sm:grid-cols-12 gap-2 items-end">
    <div class="sm:col-span-4 space-y-1">
      <label class="text-[11px] text-steel" for="baseline-stat">Stat</label>
      <input
        id="baseline-stat"
        type="text"
        list="baseline-stat-options"
        bind:value={draftStat}
        placeholder="e.g. Intelligence, PRR"
        class="flex h-8 w-full rounded border border-input bg-transparent px-2 text-xs text-vellum focus:outline-none focus:border-gold"
      />
      <datalist id="baseline-stat-options">
        {#each knownStats as opt}
          <option value={opt.stat}>{opt.label}</option>
        {/each}
      </datalist>
    </div>

    <div class="sm:col-span-3 space-y-1">
      <label class="text-[11px] text-steel" for="baseline-bonus-type">Bonus Type</label>
      <select
        id="baseline-bonus-type"
        bind:value={draftBonusType}
        class="flex h-8 w-full rounded border border-input bg-obsidian px-2 text-xs text-vellum focus:outline-none focus:border-gold"
      >
        {#each BONUS_TYPES as bt}
          <option value={bt}>{bt}</option>
        {/each}
      </select>
    </div>

    <div class="sm:col-span-2 space-y-1">
      <label class="text-[11px] text-steel" for="baseline-value">Value</label>
      <input
        id="baseline-value"
        type="number"
        min="1"
        step="1"
        bind:value={draftValue}
        placeholder="+val"
        class="flex h-8 w-full rounded border border-input bg-transparent px-2 text-xs text-vellum focus:outline-none focus:border-gold"
      />
    </div>

    <div class="sm:col-span-2 space-y-1">
      <label class="text-[11px] text-steel" for="baseline-source">Source (opt.)</label>
      <input
        id="baseline-source"
        type="text"
        bind:value={draftSource}
        placeholder="Past Life"
        class="flex h-8 w-full rounded border border-input bg-transparent px-2 text-xs text-vellum focus:outline-none focus:border-gold"
      />
    </div>

    <div class="sm:col-span-1">
      <button
        type="button"
        onclick={addBonus}
        class="h-8 w-full rounded border border-gold/50 bg-gold/15 text-gold text-xs font-medium hover:bg-gold/25 transition-colors"
      >Add</button>
    </div>
  </div>

  {#if bonuses.length > 0}
    <div class="space-y-1.5">
      {#each bonuses as b, idx}
        <div class="flex items-center justify-between gap-2 rounded border border-carved bg-void/40 px-2.5 py-1.5 text-xs">
          <div class="flex flex-wrap items-center gap-1.5 min-w-0">
            <span class="font-medium text-vellum">{labelForStat(b.stat)}</span>
            <span class="rounded bg-arcane/20 border border-arcane/40 px-1.5 py-0.5 text-[10px] text-arcane">
              +{b.value} {b.bonus_type}
            </span>
            {#if b.source}
              <span class="text-[10px] text-steel truncate">({b.source})</span>
            {/if}
          </div>
          <button
            type="button"
            onclick={() => removeBonus(idx)}
            class="text-steel hover:text-crimson text-xs px-1"
            aria-label="Remove baseline bonus"
          >&times;</button>
        </div>
      {/each}
    </div>
  {:else}
    <p class="text-[11px] text-muted-foreground italic">No baseline character bonuses configured.</p>
  {/if}
</div>
