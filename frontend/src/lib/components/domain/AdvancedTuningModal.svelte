<script lang="ts">
  import { createEventDispatcher } from 'svelte';
  import { main } from '../../../../wailsjs/go/models';
  import { labelForStat } from '$lib/data/statTaxonomy';
  import { TIERS, type Tier } from '$lib/data/statPriorities';

  export let open = false;
  export let initialTab: 'tradeoffs' | 'ranges' | 'parity' | 'augments' | 'procs' | 'exclusions' | 'search' = 'tradeoffs';
  export let priorities: main.StatPriorityEntry[] = [];
  export let bonusEquivalenceRules: main.BonusEquivalenceRule[] = [];
  export let tierSlacks: Record<number, number> = {};
  export let reservedAugmentSlots: Record<string, number> = {};
  export let gearPreference = 'balanced';
  export let enableCrossSlotRepack = true;
  export let maximizeColorlessFirst = false;
  export let enableSetAugments = true;
  export let enableInlineAugments = true;
  export let preventAugmentMLBump = false;
  export let raidItemLimit = 2;
  export let raidItemPenalty = 0;
  export let excludeRareItems = false;
  export let rareItemLimit: number | undefined = undefined;
  export let raidAugmentPolicy = 'auto';
  export let rareAugmentPolicy = 'auto';
  export let maxSearchTime = 60;
  export let topK = 1;
  export let compareParadigms = false;

  const dispatch = createEventDispatcher<{
    close: void;
    apply: {
      priorities: main.StatPriorityEntry[];
      bonusEquivalenceRules: main.BonusEquivalenceRule[];
      tierSlacks: Record<number, number>;
      reservedAugmentSlots: Record<string, number>;
      gearPreference: string;
      enableCrossSlotRepack: boolean;
      maximizeColorlessFirst: boolean;
      enableSetAugments: boolean;
      enableInlineAugments: boolean;
      preventAugmentMLBump: boolean;
      raidItemPenalty: number;
      rareItemLimit: number | undefined;
      raidAugmentPolicy: string;
      rareAugmentPolicy: string;
      maxSearchTime: number;
      topK: number;
      compareParadigms: boolean;
    };
  }>();

  type TabKey = 'tradeoffs' | 'ranges' | 'parity' | 'augments' | 'procs' | 'exclusions' | 'search';
  let activeTab: TabKey = 'tradeoffs';
  let wasOpen = false;

  let draftPriorities: main.StatPriorityEntry[] = [];
  let draftRanges: main.BonusEquivalenceRule[] = [];
  let draftSlacks: Record<number, number> = {};
  let draftReserved: Record<string, number> = {};
  let draftGearPref = 'balanced';
  let draftCrossRepack = true;
  let draftMaxColorlessFirst = false;
  let draftEnableSetAugments = true;
  let draftEnableInlineAugments = true;
  let draftPreventMLBump = false;
  let draftRaidPenalty = 0;
  let draftRareLimit: number | '' = '';
  let draftRaidAugPolicy = 'auto';
  let draftRareAugPolicy = 'auto';
  let draftSearchTime = 60;
  let draftTopK = 1;
  let draftCompareParadigms = false;

  // Value Relationship Helper state
  let relStatA = '';
  let relAmtA = 2;
  let relStatB = '';
  let relAmtB = 50;
  let relAppliedMsg = '';

  // New Bonus Range form state
  let newRangeStat = '';
  let newRangeBonus = 'Insightful';
  let newRangeMin = 5;
  let newRangeMax = 7;

  const ABILITY_STATS = new Set([
    'strength',
    'dexterity',
    'constitution',
    'intelligence',
    'wisdom',
    'charisma',
  ]);

  const BONUS_TYPES = [
    'Enhancement',
    'Insightful',
    'Quality',
    'Profane',
    'Sacred',
    'Artifact',
    'Exceptional',
    'Equipment',
    'Competence',
    'Fortune',
  ];

  const RESERVE_COLORS = ['Colorless', 'Green', 'Yellow', 'Blue', 'Red', 'Sun', 'Moon'];

  const WILDCARD_OPTIONS: Record<string, { label: string; stat: string }[]> = {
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

  $: if (open && !wasOpen) {
    wasOpen = true;
    activeTab = initialTab;
    hydrateDraft();
  } else if (!open && wasOpen) {
    wasOpen = false;
  }

  function hydrateDraft() {
    draftPriorities = (priorities ?? []).map((p) =>
      main.StatPriorityEntry.createFrom({
        ...p,
        sub_selections: p.sub_selections ? [...p.sub_selections] : undefined,
      })
    );
    draftRanges = (bonusEquivalenceRules ?? []).map((r) =>
      main.BonusEquivalenceRule.createFrom(r)
    );
    draftSlacks = { ...(tierSlacks ?? {}) };
    draftReserved = { ...(reservedAugmentSlots ?? {}) };
    draftGearPref = gearPreference || 'balanced';
    draftCrossRepack = enableCrossSlotRepack ?? true;
    draftMaxColorlessFirst = maximizeColorlessFirst ?? false;
    draftEnableSetAugments = enableSetAugments ?? true;
    draftEnableInlineAugments = enableInlineAugments ?? true;
    draftPreventMLBump = preventAugmentMLBump ?? false;
    draftRaidPenalty = Number(raidItemPenalty ?? 0);
    draftRareLimit = rareItemLimit !== undefined && rareItemLimit !== null ? rareItemLimit : '';
    draftRaidAugPolicy = raidAugmentPolicy || 'auto';
    draftRareAugPolicy = rareAugmentPolicy || 'auto';
    draftSearchTime = maxSearchTime || 60;
    draftTopK = topK || 1;
    draftCompareParadigms = Boolean(compareParadigms);

    if (draftPriorities.length > 0) {
      newRangeStat = draftPriorities[0].stat;
      relStatA = draftPriorities[0].stat;
      relStatB = draftPriorities[1]?.stat ?? draftPriorities[0].stat;
    }
  }

  $: abilityEntries = draftPriorities.filter((p) =>
    ABILITY_STATS.has(p.stat.trim().toLowerCase())
  );
  $: wildcardEntries = draftPriorities.filter(
    (p) => WILDCARD_OPTIONS[p.stat.trim().toLowerCase()] !== undefined
  );

  function tierEntries(t: Tier): main.StatPriorityEntry[] {
    return draftPriorities.filter((p) => (p.tier ?? 1) === t);
  }

  function isTierPerPoint(t: Tier): boolean {
    return tierEntries(t).some((p) => p.weight_unit === 'per_point');
  }

  function toggleTierMode(t: Tier, mode: 'auto' | 'per_point') {
    draftPriorities = draftPriorities.map((p) => {
      if ((p.tier ?? 1) !== t) return p;
      const copy = main.StatPriorityEntry.createFrom(p);
      if (mode === 'per_point') {
        copy.weight_unit = 'per_point';
        if (!copy.weight || copy.weight <= 0) copy.weight = 1;
      } else {
        delete copy.weight_unit;
        delete copy.weight;
      }
      return copy;
    });
  }

  function setTierSlack(t: Tier, pct: number) {
    if (pct <= 0) {
      const next = { ...draftSlacks };
      delete next[t];
      draftSlacks = next;
    } else {
      draftSlacks = { ...draftSlacks, [t]: Math.round(pct) / 100 };
    }
  }

  function applyPairwiseRelation() {
    if (!relStatA || !relStatB || relStatA === relStatB || relAmtA <= 0 || relAmtB <= 0) return;
    const wB = 1;
    const wA = Math.ceil((relAmtB / relAmtA) * 10) / 10 + 0.1;
    const entryA = draftPriorities.find((p) => p.stat === relStatA);
    const targetTier = (entryA?.tier ?? 1) as Tier;
    draftPriorities = draftPriorities.map((p) => {
      if ((p.tier ?? 1) !== targetTier) return p;
      const copy = main.StatPriorityEntry.createFrom(p);
      copy.weight_unit = 'per_point';
      if (copy.stat === relStatA) copy.weight = Number(wA.toFixed(1));
      else if (copy.stat === relStatB) copy.weight = wB;
      else if (!copy.weight || copy.weight <= 0) copy.weight = 1;
      return copy;
    });
    relAppliedMsg = `Applied to Tier ${targetTier}: ${relAmtA} × ${labelForStat(relStatA)} (${wA.toFixed(1)}/pt) > ${relAmtB} × ${labelForStat(relStatB)} (${wB.toFixed(1)}/pt)`;
  }

  function addBonusRange() {
    const st = newRangeStat.trim();
    if (!st || newRangeMax <= newRangeMin) return;
    draftRanges = [
      ...draftRanges,
      main.BonusEquivalenceRule.createFrom({
        stat: st,
        bonus_type: newRangeBonus,
        min_val: Number(newRangeMin),
        max_val: Number(newRangeMax),
      }),
    ];
  }

  function removeBonusRange(idx: number) {
    draftRanges = draftRanges.filter((_, i) => i !== idx);
  }

  function toggleParity(stat: string, enabled: boolean) {
    draftPriorities = draftPriorities.map((p) => {
      if (p.stat !== stat) return p;
      const copy = main.StatPriorityEntry.createFrom(p);
      if (enabled) {
        copy.parity = 'even';
        if (copy.base_score === undefined) copy.base_score = 0;
      } else {
        delete copy.parity;
        delete copy.base_score;
      }
      return copy;
    });
  }

  function adjustReserve(color: string, delta: number) {
    const cur = draftReserved[color] ?? 0;
    const nextVal = Math.max(0, Math.min(10, cur + delta));
    const next = { ...draftReserved };
    if (nextVal === 0) delete next[color];
    else next[color] = nextVal;
    draftReserved = next;
  }

  function toggleWildcardSub(stat: string, subStat: string) {
    draftPriorities = draftPriorities.map((p) => {
      if (p.stat !== stat) return p;
      const copy = main.StatPriorityEntry.createFrom(p);
      const set = new Set(copy.sub_selections ?? []);
      if (set.has(subStat)) set.delete(subStat);
      else set.add(subStat);
      copy.sub_selections = set.size > 0 ? [...set] : undefined;
      return copy;
    });
  }

  function splitWildcard(stat: string) {
    const entry = draftPriorities.find((p) => p.stat === stat);
    const subs = entry?.sub_selections ?? [];
    if (!entry || subs.length === 0) return;
    const existing = new Set(draftPriorities.map((p) => p.stat.toLowerCase()));
    const next: main.StatPriorityEntry[] = [];
    for (const p of draftPriorities) {
      if (p.stat === stat) {
        for (const s of subs) {
          if (!existing.has(s.toLowerCase())) {
            next.push(main.StatPriorityEntry.createFrom({ stat: s, tier: entry.tier ?? 1 }));
            existing.add(s.toLowerCase());
          }
        }
      } else {
        next.push(p);
      }
    }
    draftPriorities = next;
  }

  function resetAll() {
    draftPriorities = draftPriorities.map((p) =>
      main.StatPriorityEntry.createFrom({
        stat: p.stat,
        tier: p.tier,
        cap: p.cap,
        min_floor: p.min_floor,
      })
    );
    draftRanges = [];
    draftSlacks = {};
    draftReserved = {};
    if (draftGearPref === 'augment_flexibility') draftGearPref = 'balanced';
    draftCrossRepack = true;
    draftMaxColorlessFirst = false;
    draftEnableSetAugments = true;
    draftEnableInlineAugments = true;
    draftPreventMLBump = false;
    draftRaidPenalty = 0;
    draftRareLimit = '';
    draftRaidAugPolicy = 'auto';
    draftRareAugPolicy = 'auto';
    draftSearchTime = 60;
    draftTopK = 1;
    draftCompareParadigms = false;
  }

  function handleApply() {
    const parsedRareLimit =
      draftRareLimit === '' || draftRareLimit === null || Number.isNaN(Number(draftRareLimit))
        ? undefined
        : Math.max(0, Math.floor(Number(draftRareLimit)));
    dispatch('apply', {
      priorities: draftPriorities,
      bonusEquivalenceRules: draftRanges,
      tierSlacks: draftSlacks,
      reservedAugmentSlots: draftReserved,
      gearPreference: draftGearPref,
      enableCrossSlotRepack: draftCrossRepack,
      maximizeColorlessFirst: draftMaxColorlessFirst,
      enableSetAugments: draftEnableSetAugments,
      enableInlineAugments: draftEnableInlineAugments,
      preventAugmentMLBump: draftPreventMLBump,
      raidItemPenalty: draftRaidPenalty,
      rareItemLimit: parsedRareLimit,
      raidAugmentPolicy: draftRaidAugPolicy,
      rareAugmentPolicy: draftRareAugPolicy,
      maxSearchTime: Math.max(10, Math.min(600, Number(draftSearchTime) || 60)),
      topK: draftTopK,
      compareParadigms: draftCompareParadigms,
    });
  }

  function handleKeydown(e: KeyboardEvent) {
    if (open && e.key === 'Escape') {
      e.preventDefault();
      dispatch('close');
    }
  }
</script>

<svelte:window on:keydown={handleKeydown} />

{#if open}
  <!-- svelte-ignore a11y-click-events-have-key-events -->
  <!-- svelte-ignore a11y-no-static-element-interactions -->
  <div
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4"
    role="dialog"
    tabindex="-1"
    aria-modal="true"
    aria-label="Advanced Solver Tuning"
    on:click|self={() => dispatch('close')}
  >
    <div class="w-full max-w-3xl rounded-lg border border-gold/40 bg-obsidian text-vellum shadow-2xl flex flex-col max-h-[88vh]">
      <!-- Header -->
      <div class="flex items-center justify-between px-5 py-3.5 border-b border-carved">
        <div>
          <h3 class="text-base font-semibold text-gold tracking-wide">Fine-Tune &amp; Search Options</h3>
          <p class="text-[11px] text-steel">
            Optional controls for stat trade-offs, close-enough bonuses, even ability scores, crafting/augments, raid/rare rules, and search depth.
          </p>
        </div>
        <button
          type="button"
          on:click={() => dispatch('close')}
          class="text-steel hover:text-vellum text-xl leading-none px-1"
          aria-label="Close"
        >&times;</button>
      </div>

      <!-- Tabs -->
      <div class="flex flex-wrap gap-1 px-5 pt-2.5 border-b border-carved bg-void/40 text-xs">
        {#each [
          ['tradeoffs', 'Stat Trade-Offs'],
          ['ranges', `Close-Enough (${draftRanges.length})`],
          ['parity', `Even Scores (${abilityEntries.filter((p) => p.parity === 'even').length})`],
          ['augments', `Augments & Crafting`],
          ['procs', `Procs & Debuffs (${wildcardEntries.length})`],
          ['exclusions', 'Raid & Rare Rules'],
          ['search', 'Search & Compare'],
        ] as [key, label]}
          <button
            type="button"
            on:click={() => (activeTab = key as TabKey)}
            class="px-3 py-2 rounded-t border-b-2 transition-colors {activeTab === key
              ? 'border-gold text-gold font-semibold bg-obsidian'
              : 'border-transparent text-steel hover:text-vellum'}"
          >{label}</button>
        {/each}
      </div>

      <!-- Body -->
      <div class="p-5 overflow-y-auto space-y-4 flex-1 min-h-0">
        {#if activeTab === 'tradeoffs'}
          <div class="rounded border border-carved bg-void/50 p-3 space-y-2.5">
            <div class="text-xs font-semibold text-gold">Compare Two Stats</div>
            <p class="text-[11px] text-steel">
              Tell the builder which stat is worth more point-for-point inside the same tier (e.g. "2 Doubleshot is worth more than 2 Ranged Power"):
            </p>
            <div class="flex flex-wrap items-center gap-2 text-xs">
              <span>Make</span>
              <input type="number" min="1" bind:value={relAmtA} class="w-16 h-8 rounded border border-input bg-transparent px-2 text-xs" />
              <select bind:value={relStatA} class="h-8 rounded border border-input bg-obsidian px-2 text-xs">
                {#each draftPriorities as p}
                  <option value={p.stat}>{labelForStat(p.stat)}</option>
                {/each}
              </select>
              <span>worth more than</span>
              <input type="number" min="1" bind:value={relAmtB} class="w-16 h-8 rounded border border-input bg-transparent px-2 text-xs" />
              <select bind:value={relStatB} class="h-8 rounded border border-input bg-obsidian px-2 text-xs">
                {#each draftPriorities as p}
                  <option value={p.stat}>{labelForStat(p.stat)}</option>
                {/each}
              </select>
              <button
                type="button"
                on:click={applyPairwiseRelation}
                disabled={!relStatA || !relStatB || relStatA === relStatB}
                class="h-8 px-3 rounded border border-gold/50 bg-gold/15 text-gold hover:bg-gold/25 disabled:opacity-40"
              >Apply Ratio</button>
            </div>
            {#if relStatA && relStatB && relStatA !== relStatB && relAmtA > 0 && relAmtB > 0}
              {@const previewWA = Math.ceil((relAmtB / relAmtA) * 10) / 10 + 0.1}
              {@const tierA = draftPriorities.find((p) => p.stat === relStatA)?.tier ?? 1}
              {@const tierB = draftPriorities.find((p) => p.stat === relStatB)?.tier ?? 1}
              <div class="text-[11px] text-steel">
                Preview (Tier {tierA}): <span class="text-vellum font-medium">{relAmtA} × {labelForStat(relStatA)}</span> at <span class="text-gold">{previewWA.toFixed(1)}/pt</span>
                &gt; <span class="text-vellum font-medium">{relAmtB} × {labelForStat(relStatB)}</span> at <span class="text-gold">1.0/pt</span>.
                {#if tierA !== tierB}
                  <span class="text-amber-300 ml-1">(Note: {labelForStat(relStatB)} is in Tier {tierB}, so Tier {tierA} always wins regardless of weight.)</span>
                {/if}
              </div>
            {/if}
            {#if relAppliedMsg}
              <div class="text-[11px] text-vitality font-medium">{relAppliedMsg}</div>
            {/if}
          </div>

          {#each TIERS as t}
            {@const list = tierEntries(t)}
            {#if list.length > 0}
              {@const perPt = isTierPerPoint(t)}
              {@const slackPct = Math.round((draftSlacks[t] ?? 0) * 100)}
              <div class="rounded border border-carved p-3 space-y-2.5 bg-card/10">
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <div class="text-xs font-semibold text-vellum">Tier {t}</div>
                  <div class="flex flex-wrap items-center gap-3">
                    {#if t < 5}
                      <label class="flex items-center gap-2 text-[11px] text-steel" title="Let the builder give up a small % of this tier if doing so unlocks a much bigger upgrade in lower tiers">
                        <span>Allow Slight Give: <strong class="text-vellum">{slackPct}%</strong></span>
                        <input
                          type="range"
                          min="0"
                          max="25"
                          step="1"
                          value={slackPct}
                          on:input={(e) => setTierSlack(t, Number((e.currentTarget as HTMLInputElement).value))}
                          class="w-24 accent-primary"
                        />
                      </label>
                    {/if}
                    <div class="inline-flex rounded border border-carved bg-void p-0.5 text-[11px]">
                      <button
                        type="button"
                        on:click={() => toggleTierMode(t, 'auto')}
                        class="px-2 py-0.5 rounded {!perPt ? 'bg-carved text-gold font-medium' : 'text-steel'}"
                      >Left-to-Right</button>
                      <button
                        type="button"
                        on:click={() => toggleTierMode(t, 'per_point')}
                        class="px-2 py-0.5 rounded {perPt ? 'bg-carved text-gold font-medium' : 'text-steel'}"
                      >Point Weights</button>
                    </div>
                  </div>
                </div>

                <div class="space-y-1.5">
                  {#each list as p}
                    <div class="flex flex-wrap items-center justify-between gap-2 text-xs py-1 border-t border-carved/40">
                      <span class="font-medium text-vellum">{labelForStat(p.stat)}</span>
                      <div class="flex items-center gap-3">
                        {#if perPt}
                          <label class="flex items-center gap-1.5 text-[11px] text-steel">
                            <span>Weight/pt:</span>
                            <input
                              type="number"
                              min="0.1"
                              step="0.5"
                              value={p.weight ?? 1}
                              on:input={(e) => {
                                const v = Number((e.currentTarget as HTMLInputElement).value);
                                p.weight = Number.isFinite(v) && v > 0 ? v : 1;
                                draftPriorities = draftPriorities;
                              }}
                              class="w-16 h-7 rounded border border-input bg-transparent px-1.5 text-xs text-vellum"
                            />
                          </label>
                        {/if}
                        <label class="flex items-center gap-1.5 text-[11px] text-steel" title="How many points of this stat you're willing to give up to improve lower-priority stats">
                          <span>OK to lose up to:</span>
                          <input
                            type="number"
                            min="0"
                            step="1"
                            placeholder="0"
                            value={p.tolerance ?? ''}
                            on:input={(e) => {
                              const raw = (e.currentTarget as HTMLInputElement).value.trim();
                              if (!raw || Number(raw) <= 0) delete p.tolerance;
                              else p.tolerance = Number(raw);
                              draftPriorities = draftPriorities;
                            }}
                            class="w-14 h-7 rounded border border-input bg-transparent px-1.5 text-xs text-vellum"
                          />
                        </label>
                      </div>
                    </div>
                  {/each}
                </div>
              </div>
            {/if}
          {/each}
        {:else if activeTab === 'ranges'}
          <p class="text-xs text-steel">
            Mark a non-stacking bonus range (e.g. +5 to +7 Insightful Strength) as equally optimal so the solver can trade down slightly for set or slot flexibility. If higher is free, it still prefers higher.
          </p>
          <div class="grid grid-cols-2 sm:grid-cols-5 gap-2 items-end rounded border border-carved bg-void/40 p-3">
            <div class="col-span-2 sm:col-span-1 space-y-1">
              <label class="text-[10px] text-steel block" for="range-stat">Stat</label>
              <select id="range-stat" bind:value={newRangeStat} class="w-full h-8 rounded border border-input bg-obsidian px-2 text-xs">
                {#each draftPriorities as p}
                  <option value={p.stat}>{labelForStat(p.stat)}</option>
                {/each}
              </select>
            </div>
            <div class="space-y-1">
              <label class="text-[10px] text-steel block" for="range-bt">Bonus Type</label>
              <select id="range-bt" bind:value={newRangeBonus} class="w-full h-8 rounded border border-input bg-obsidian px-2 text-xs">
                {#each BONUS_TYPES as bt}
                  <option value={bt}>{bt}</option>
                {/each}
              </select>
            </div>
            <div class="space-y-1">
              <label class="text-[10px] text-steel block" for="range-min">Min</label>
              <input id="range-min" type="number" bind:value={newRangeMin} class="w-full h-8 rounded border border-input bg-transparent px-2 text-xs" />
            </div>
            <div class="space-y-1">
              <label class="text-[10px] text-steel block" for="range-max">Max</label>
              <input id="range-max" type="number" bind:value={newRangeMax} class="w-full h-8 rounded border border-input bg-transparent px-2 text-xs" />
            </div>
            <button
              type="button"
              on:click={addBonusRange}
              disabled={!newRangeStat || newRangeMax <= newRangeMin}
              class="h-8 px-3 rounded border border-gold/50 bg-gold/15 text-gold text-xs hover:bg-gold/25 disabled:opacity-40"
            >Add Range</button>
          </div>

          {#if draftRanges.length === 0}
            <p class="text-xs text-muted-foreground italic">No equivalence ranges configured.</p>
          {:else}
            <div class="space-y-1.5">
              {#each draftRanges as r, idx}
                <div class="flex items-center justify-between rounded border border-carved px-3 py-2 text-xs bg-card/15">
                  <span>
                    <strong class="text-vellum">{labelForStat(r.stat)}</strong>
                    <span class="text-steel"> · {r.bonus_type} </span>
                    <span class="text-gold font-medium">+{r.min_val} to +{r.max_val} equally optimal</span>
                  </span>
                  <button type="button" on:click={() => removeBonusRange(idx)} class="text-crimson hover:underline text-xs">Remove</button>
                </div>
              {/each}
            </div>
          {/if}
        {:else if activeTab === 'parity'}
          <p class="text-xs text-steel">
            Only reward complete +2 ability score steps (modifier breakpoints) from your un-geared base score, avoiding wasted slots on odd totals.
          </p>
          {#if abilityEntries.length === 0}
            <p class="text-xs text-muted-foreground italic">Add an Ability Score (Strength, Constitution, etc.) to your priorities first.</p>
          {:else}
            <div class="space-y-2">
              {#each abilityEntries as p}
                {@const isEven = p.parity === 'even'}
                <div class="flex flex-wrap items-center justify-between gap-3 rounded border border-carved p-3 text-xs bg-card/15">
                  <label class="flex items-center gap-2 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={isEven}
                      on:change={(e) => toggleParity(p.stat, (e.currentTarget as HTMLInputElement).checked)}
                      class="h-4 w-4 rounded border-input text-gold"
                    />
                    <span class="font-medium text-vellum">{labelForStat(p.stat)}</span>
                  </label>
                  {#if isEven}
                    <div class="flex items-center gap-2">
                      <span class="text-[11px] text-steel">Un-geared Base:</span>
                      <input
                        type="number"
                        min="0"
                        value={p.base_score ?? 0}
                        on:input={(e) => {
                          p.base_score = Math.max(0, Math.floor(Number((e.currentTarget as HTMLInputElement).value) || 0));
                          draftPriorities = draftPriorities;
                        }}
                        class="w-16 h-7 rounded border border-input bg-transparent px-2 text-xs"
                      />
                      <button
                        type="button"
                        on:click={() => { p.base_score = 0; draftPriorities = draftPriorities; }}
                        class="px-2 py-0.5 rounded border text-[10px] {(p.base_score ?? 0) % 2 === 0 ? 'border-gold text-gold' : 'border-carved text-steel'}"
                      >Even</button>
                      <button
                        type="button"
                        on:click={() => { p.base_score = 1; draftPriorities = draftPriorities; }}
                        class="px-2 py-0.5 rounded border text-[10px] {(p.base_score ?? 0) % 2 === 1 ? 'border-gold text-gold' : 'border-carved text-steel'}"
                      >Odd</button>
                    </div>
                  {/if}
                </div>
              {/each}
            </div>
          {/if}
        {:else if activeTab === 'augments'}
          <div class="space-y-3">
            <p class="text-xs text-steel">
              Reserve empty augment sockets on the final gearset for utility augments not listed in your priorities (Master's Gift, Deathblock, Good Luck, etc.).
            </p>
            <div class="grid grid-cols-2 sm:grid-cols-4 gap-2">
              {#each RESERVE_COLORS as color}
                {@const val = draftReserved[color] ?? 0}
                <div class="flex items-center justify-between rounded border border-carved px-2.5 py-2 text-xs bg-card/15">
                  <span class="font-medium text-vellum">{color}</span>
                  <div class="flex items-center gap-1.5">
                    <button type="button" on:click={() => adjustReserve(color, -1)} class="w-5 h-5 rounded border border-carved text-steel hover:text-vellum">-</button>
                    <span class="w-4 text-center font-semibold {val > 0 ? 'text-gold' : 'text-steel'}">{val}</span>
                    <button type="button" on:click={() => adjustReserve(color, 1)} class="w-5 h-5 rounded border border-carved text-steel hover:text-vellum">+</button>
                  </div>
                </div>
              {/each}
            </div>

            <div class="pt-3 border-t border-carved space-y-2.5">
              <div class="text-xs font-semibold text-vellum">Crafting &amp; Augment Options</div>
              <div class="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <label class="flex items-start gap-2 text-xs cursor-pointer">
                  <input type="checkbox" bind:checked={draftEnableSetAugments} class="mt-0.5 h-4 w-4 rounded border-input text-gold" />
                  <span>
                    <span class="text-vellum font-medium block">Set &amp; Raid Set Augments</span>
                    <span class="text-[10px] text-steel">Allow 3-piece Set Augments like Quickblade, Dusk Raider, and Cruel Cut.</span>
                  </span>
                </label>
                <label class="flex items-start gap-2 text-xs cursor-pointer">
                  <input type="checkbox" bind:checked={draftEnableInlineAugments} class="mt-0.5 h-4 w-4 rounded border-input text-gold" />
                  <span>
                    <span class="text-vellum font-medium block">Craftable Gear Effects</span>
                    <span class="text-[10px] text-steel">Allow built-in crafting slots (Dino Bone, Lamordia Viktranium, Nearly Complete, Sealed in Fire/Undeath).</span>
                  </span>
                </label>
                <label class="flex items-start gap-2 text-xs cursor-pointer">
                  <input type="checkbox" bind:checked={draftPreventMLBump} class="mt-0.5 h-4 w-4 rounded border-input text-gold" />
                  <span>
                    <span class="text-vellum font-medium block">Don't Raise Item Min Level</span>
                    <span class="text-[10px] text-steel">Only slot augments whose ML won't push an item above its base level.</span>
                  </span>
                </label>
                <label class="flex items-start gap-2 text-xs cursor-pointer">
                  <input type="checkbox" bind:checked={draftMaxColorlessFirst} class="mt-0.5 h-4 w-4 rounded border-input text-gold" />
                  <span>
                    <span class="text-vellum font-medium block">Use Colorless Augments for Lower Tiers</span>
                    <span class="text-[10px] text-steel">For Tier 3–5 stats, prefer Diamond/Festive augments when within 1 point of a gear piece.</span>
                  </span>
                </label>
              </div>
              <label class="flex items-center gap-2 text-xs cursor-pointer pt-1">
                <input
                  type="checkbox"
                  checked={draftGearPref === 'augment_flexibility'}
                  on:change={(e) => (draftGearPref = (e.currentTarget as HTMLInputElement).checked ? 'augment_flexibility' : 'balanced')}
                  class="h-4 w-4 rounded border-input text-gold"
                />
                <span class="text-vellum">Prefer leaving extra open augment sockets on ties</span>
              </label>
              <label class="flex items-center gap-2 text-xs cursor-pointer">
                <input
                  type="checkbox"
                  bind:checked={draftCrossRepack}
                  class="h-4 w-4 rounded border-input text-gold"
                />
                <span class="text-vellum">Auto-shuffle unlocked augments across slots when browsing Slot Alternatives</span>
              </label>
            </div>
          </div>
        {:else if activeTab === 'procs'}
          {#if wildcardEntries.length === 0}
            <p class="text-xs text-muted-foreground italic">
              Add a general proc or debuff priority (e.g. "Any Debuff", "Any Weapon Proc", "Any Damage Proc") to customize its allowed sub-selections here.
            </p>
          {:else}
            <div class="space-y-3">
              {#each wildcardEntries as entry}
                {@const opts = WILDCARD_OPTIONS[entry.stat.trim().toLowerCase()] ?? []}
                <div class="rounded border border-carved p-3 space-y-2 bg-card/15">
                  <div class="flex items-center justify-between">
                    <span class="text-xs font-semibold text-vellum">{labelForStat(entry.stat)} (Tier {entry.tier ?? 1})</span>
                    {#if entry.sub_selections?.length}
                      <button
                        type="button"
                        on:click={() => splitWildcard(entry.stat)}
                        class="text-[11px] text-gold hover:underline"
                      >Split into {entry.sub_selections.length} separate priorities</button>
                    {/if}
                  </div>
                  <div class="grid grid-cols-1 sm:grid-cols-2 gap-1.5">
                    {#each opts as opt}
                      {@const checked = (entry.sub_selections ?? []).includes(opt.stat)}
                      <label class="flex items-center gap-1.5 text-xs cursor-pointer">
                        <input
                          type="checkbox"
                          {checked}
                          on:change={() => toggleWildcardSub(entry.stat, opt.stat)}
                          class="h-3.5 w-3.5 rounded border-input text-gold"
                        />
                        <span>{opt.label}</span>
                      </label>
                    {/each}
                  </div>
                </div>
              {/each}
            </div>
          {/if}
        {:else if activeTab === 'exclusions'}
          {@const effectiveRaidAugsExcluded =
            draftRaidAugPolicy === 'exclude' ||
            (draftRaidAugPolicy === 'auto' && raidItemLimit === 0)}
          {@const effectiveRareAugsExcluded =
            draftRareAugPolicy === 'exclude' ||
            (draftRareAugPolicy === 'auto' && excludeRareItems)}
          <div class="space-y-4">
            <!-- Effective Summary Banner -->
            <div class="rounded border border-gold/40 bg-gold/10 p-3 space-y-1 text-xs">
              <div class="font-semibold text-gold">Effective Exclusion Summary</div>
              <div class="text-vellum/90 space-y-0.5 text-[11px]">
                <div>
                  • <strong>Max Raid Items:</strong> {raidItemLimit}
                  {#if draftRaidAugPolicy === 'allow'}
                    (Raid Memento augments <em>bypass</em> this cap via Advanced override)
                  {:else}
                    (includes raid-crafted gear &amp; Lamordia Raid Memento augments)
                  {/if}
                </div>
                <div>
                  • <strong>Raid-Ingredient Augments:</strong>
                  <span class={effectiveRaidAugsExcluded ? 'text-gold font-medium' : 'text-vellum'}>
                    {effectiveRaidAugsExcluded ? 'Excluded' : 'Allowed'}
                  </span>
                  ({draftRaidAugPolicy === 'auto'
                    ? (raidItemLimit === 0 ? 'Auto-excluded because Max Raid Items = 0' : 'Auto-allowed because Max Raid Items > 0')
                    : draftRaidAugPolicy === 'allow'
                      ? 'Forced Allowed (override)'
                      : 'Forced Excluded'})
                </div>
                <div>
                  • <strong>Rare Drops &amp; Rare-Crafted Gear:</strong>
                  {excludeRareItems ? 'Excluded' : 'Allowed'}
                  {#if !excludeRareItems && draftRareLimit !== ''}
                    (capped at <strong>{draftRareLimit}</strong> rare item(s))
                  {/if}
                  · <strong>Rare Sun/Moon Augments:</strong> {effectiveRareAugsExcluded ? 'Excluded' : 'Allowed'}
                </div>
              </div>
            </div>

            <!-- Controls -->
            <div class="grid grid-cols-1 md:grid-cols-2 gap-3">
              <div class="rounded border border-carved p-3 space-y-2 bg-card/15">
                <label class="text-xs font-semibold text-vellum block" for="raid-aug-policy">
                  Raid-Ingredient Augment Policy
                </label>
                <select
                  id="raid-aug-policy"
                  bind:value={draftRaidAugPolicy}
                  class="w-full h-9 rounded border border-input bg-obsidian px-2 text-xs text-vellum"
                >
                  <option value="auto">Auto — Exclude when Max Raid Items = 0 (default)</option>
                  <option value="allow">Allow — Override even if Max Raid Items = 0</option>
                  <option value="exclude">Exclude — Always exclude raid-ingredient augments</option>
                </select>
                <p class="text-[11px] text-steel">
                  Applies to Soulforge / Raid Set Augments, Lamordia Legendary Woeful (Mementos), Dino Horn &amp; Set Bonus slots, Ritual/Altar unseals, and legacy raid crafts.
                </p>
              </div>

              <div class="rounded border border-carved p-3 space-y-2 bg-card/15">
                <label class="text-xs font-semibold text-vellum block" for="rare-aug-policy">
                  Rare Augment Policy (Sun/Moon &amp; Catalyst)
                </label>
                <select
                  id="rare-aug-policy"
                  bind:value={draftRareAugPolicy}
                  class="w-full h-9 rounded border border-input bg-obsidian px-2 text-xs text-vellum"
                >
                  <option value="auto">Auto — Follow "Exclude Rare Drops" checkbox (default)</option>
                  <option value="allow">Allow — Allow rare augments even if rare gear is excluded</option>
                  <option value="exclude">Exclude — Always exclude rare augments</option>
                </select>
                <div class="pt-1 flex items-center gap-2">
                  <label class="text-[11px] text-steel" for="rare-item-limit">Max Rare Items Cap (optional):</label>
                  <input
                    id="rare-item-limit"
                    type="number"
                    min="0"
                    max="14"
                    placeholder="None"
                    bind:value={draftRareLimit}
                    class="w-20 h-7 rounded border border-input bg-transparent px-2 text-xs text-vellum"
                  />
                </div>
              </div>
            </div>

            <!-- Avoid Raid Gear on Ties -->
            <div class="rounded border border-carved p-3 space-y-2 bg-card/15">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span class="text-xs font-semibold text-vellum">Avoid Raid Gear on Ties</span>
                <div class="inline-flex rounded border border-carved bg-void p-0.5 text-[11px]">
                  {#each [['Off', 0], ['Slight', 0.2], ['Moderate', 0.5], ['Strong', 0.9]] as [lbl, val]}
                    <button
                      type="button"
                      on:click={() => (draftRaidPenalty = Number(val))}
                      class="px-2.5 py-0.5 rounded transition-colors {Math.abs(draftRaidPenalty - Number(val)) < 0.08 ? 'bg-carved text-gold font-medium' : 'text-steel hover:text-vellum'}"
                    >{lbl}</button>
                  {/each}
                </div>
              </div>
              <p class="text-[11px] text-steel">
                Prefer non-raid gear when stats are tied or very close, without hard-blocking raid pieces you really need.
              </p>
            </div>

            <!-- Explicit Criteria Reference -->
            <div class="rounded border border-carved bg-void/50 p-3.5 space-y-2.5 text-[11px] text-steel">
              <div class="text-xs font-semibold text-vellum">How Raid &amp; Rare Criteria Work</div>
              <div class="space-y-1.5 leading-relaxed">
                <p>
                  <strong class="text-gold">Counted as Raid Items (Max Raid Items):</strong>
                  Direct raid drops, raid-crafted gear (<em>Cataclysmic</em>, <em>Ritual Table / Undying Age</em>, <em>Augmentation Altar</em>, <em>Green Steel</em>, <em>Thunder-Forged</em>, <em>Schism Shard</em>, <em>Perfected / Nebula Fragment</em>), and <strong>Lamordia Raid Memento augments</strong> (<em>Legendary Woeful</em>).
                </p>
                <p>
                  <strong class="text-amber-300">Flagged as Rare:</strong>
                  Low-rate rare loot-table drops (<code>(rare)</code> / <code>rare drop</code>), <em>Catalyst Crafting</em> outputs, <em>Nebula Fragment</em> upgrades, items requiring a rare base weapon (<em>Undying Age</em>), and rare-table <em>Solar/Lunar</em> gems.
                </p>
                <p>
                  <strong class="text-emerald-400">Explicitly NOT Flagged as Rare:</strong>
                  Ordinary <strong>wilderness rare-encounter chests</strong> (e.g., Borderlands, Feywild, IoD/Lamordia explorer rares) and <strong>Raid Mementos</strong> (which are treated as Raid instead of Rare).
                </p>
                <p class="italic text-steel/90">
                  Note: Items and augments you already <strong>Own</strong> (via Trove import) or manually <strong>Pre-Equip / Lock</strong> always bypass these exclusions.
                </p>
              </div>
            </div>
          </div>
        {:else if activeTab === 'search'}
          <div class="space-y-4">
            <div class="rounded border border-carved p-3.5 space-y-2.5 bg-card/15">
              <div class="flex items-center justify-between">
                <span class="text-xs font-semibold text-vellum">Search Speed &amp; Depth</span>
                <span class="text-xs text-gold font-medium">{draftSearchTime}s max</span>
              </div>
              <div class="flex flex-wrap gap-1.5 text-xs">
                {#each [['Quick (30s)', 30], ['Standard (60s)', 60], ['Thorough (180s)', 180]] as [lbl, secs]}
                  <button
                    type="button"
                    on:click={() => (draftSearchTime = Number(secs))}
                    class="px-3 py-1.5 rounded border transition-colors {draftSearchTime === Number(secs) ? 'border-gold bg-gold/15 text-gold font-medium' : 'border-carved text-steel hover:text-vellum'}"
                  >{lbl}</button>
                {/each}
              </div>
              <div class="flex items-center gap-3 pt-1">
                <input
                  type="range"
                  min="10"
                  max="600"
                  step="5"
                  bind:value={draftSearchTime}
                  class="w-full accent-primary"
                />
                <input
                  type="number"
                  min="10"
                  max="600"
                  bind:value={draftSearchTime}
                  class="w-16 h-7 rounded border border-input bg-transparent px-2 text-xs text-vellum"
                />
              </div>
              <p class="text-[11px] text-steel">
                Total time budget across all priority tiers. More time lets the builder check trickier set/augment combinations.
              </p>
            </div>

            <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div class="rounded border border-carved p-3.5 space-y-2 bg-card/15">
                <div class="text-xs font-semibold text-vellum">Generate Alternate Layouts</div>
                <div class="inline-flex rounded border border-carved bg-void p-0.5 text-xs">
                  {#each [1, 2, 3] as k}
                    <button
                      type="button"
                      on:click={() => (draftTopK = k)}
                      class="px-3 py-1 rounded transition-colors {draftTopK === k ? 'bg-arcane text-white font-medium' : 'text-steel hover:text-vellum'}"
                    >{k === 1 ? '1 (Fastest)' : `${k} Layouts`}</button>
                  {/each}
                </div>
                <p class="text-[11px] text-steel">
                  Show extra gearset options that swap at least a couple of items so you can pick what's easiest to farm.
                </p>
              </div>

              <div class="rounded border border-carved p-3.5 space-y-2 bg-card/15 flex flex-col justify-center">
                <label class="flex items-start gap-2 text-xs cursor-pointer">
                  <input type="checkbox" bind:checked={draftCompareParadigms} class="mt-0.5 h-4 w-4 rounded border-input text-gold" />
                  <span>
                    <span class="text-vellum font-semibold block">Compare Set Bonuses vs. Sun/Moon Gems</span>
                    <span class="text-[11px] text-steel">Build both a traditional Set-Bonus layout and a Myth Drannor Sun/Moon layout side by side.</span>
                  </span>
                </label>
              </div>
            </div>
          </div>
        {/if}
      </div>

      <!-- Footer -->
      <div class="flex items-center justify-between px-5 py-3 border-t border-carved bg-void/40">
        <button
          type="button"
          on:click={resetAll}
          class="px-3 py-1.5 rounded border border-carved text-xs text-steel hover:text-crimson transition-colors"
        >Reset All Tuning</button>
        <div class="flex items-center gap-2">
          <button
            type="button"
            on:click={() => dispatch('close')}
            class="px-3 py-1.5 rounded border border-carved text-xs text-steel hover:text-vellum"
          >Cancel</button>
          <button
            type="button"
            on:click={handleApply}
            class="px-4 py-1.5 rounded bg-primary text-primary-foreground text-xs font-semibold hover:bg-primary/90"
          >Apply Tuning</button>
        </div>
      </div>
    </div>
  </div>
{/if}
