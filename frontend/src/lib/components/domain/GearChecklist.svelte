<script lang="ts">
  import { onDestroy } from 'svelte';
  import {
    configStore,
    resultStore,
    troveImportStore,
    alternativesSlotStore,
    showToast,
    type SlotDetail,
    type TroveOwnedItem,
  } from '$lib/store';
  import { fetchItem, fetchAugment, fetchFiligree } from '$lib/services/itemCatalog';
  import { rareSourceLabel } from '$lib/data/provenance';
  import { openWikiSearch } from '$lib/wiki';
  import { BuildIDForCurrentConfig, UpdateBuildChecklist } from '../../../../wailsjs/go/main/App';

  const SLOT_ORDER = [
    'Helmet', 'Goggles', 'Necklace', 'Trinket', 'Cloak', 'Belt',
    'Ring_1', 'Ring_2', 'Gloves', 'Boots', 'Bracers', 'Armor',
    'Weapon1', 'Weapon2',
  ];

  type EntryCategory = 'gear' | 'augment' | 'filigree';
  type CategoryFilter = 'all' | EntryCategory;
  const CATEGORY_FILTERS: [CategoryFilter, string][] = [
    ['all', 'All'],
    ['gear', 'Gear'],
    ['augment', 'Augments'],
    ['filigree', 'Filigrees'],
  ];

  interface ChecklistEntry {
    key: string;
    category: EntryCategory;
    slot: string;
    sublabel: string;
    name: string;
    dropLocations: string[];
    pack: string | null;
    isRaid: boolean;
    isRare?: boolean;
    rareSource?: string;
  }

  let entries: ChecklistEntry[] = [];
  let loadGen = 0;
  let categoryFilter: CategoryFilter = 'all';
  let saveTimer: ReturnType<typeof setTimeout> | null = null;

  $: slots = ($resultStore as any)?.slots as Record<string, SlotDetail> | undefined;
  $: gearSet = ($resultStore as any)?.gearSet as Record<string, string> | undefined;
  $: filigrees = ($resultStore as any)?.filigrees as { weapon?: string[]; artifact?: string[] } | undefined;

  $: troveNames = new Set(
    ($troveImportStore.ownedNames ?? []).map((n: string) => n.toLowerCase())
  );

  $: checklist = $configStore.checklist_owned ?? {};

  $: {
    const curGear = gearSet ?? {};
    const curSlots = slots ?? {};
    const curFiligrees = filigrees ?? {};
    const ordered = SLOT_ORDER.filter((s) => curGear[s]);
    void loadEntries(ordered, curGear, curSlots, curFiligrees);
  }

  async function loadEntries(
    orderedSlots: string[],
    items: Record<string, string>,
    slotDetails: Record<string, SlotDetail>,
    filigreeBuckets: { weapon?: string[]; artifact?: string[] },
  ) {
    const myGen = ++loadGen;
    const result: ChecklistEntry[] = [];
    const seenAugments = new Set<string>();

    for (const slot of orderedSlots) {
      const name = items[slot];
      if (!name) continue;
      const slotDetail = slotDetails?.[slot];
      const pack = slotDetail?.item?.pack ?? null;
      const isRaid = slotDetail?.item?.is_raid ?? false;
      const isRare = slotDetail?.item?.is_rare ?? false;
      const rareSource = slotDetail?.item?.rare_source;

      let dropLocations: string[] = [];
      try {
        const detail = await fetchItem(name);
        if (detail?.DropLocations?.length) {
          dropLocations = detail.DropLocations;
        }
      } catch {}

      if (myGen !== loadGen) return;

      result.push({
        key: `gear:${slot}:${name}`,
        category: 'gear',
        slot,
        sublabel: slot.replace('_', ' '),
        name,
        dropLocations,
        pack,
        isRaid,
        isRare,
        rareSource,
      });

      for (const aug of slotDetail?.augments ?? []) {
        if (!aug?.name) continue;
        const augKey = `augment:${slot}:${aug.color}:${aug.name}`;
        if (seenAugments.has(augKey)) continue;
        seenAugments.add(augKey);

        let desc: string[] = [];
        try {
          const detail = await fetchAugment(aug.name);
          if (detail?.Description) desc = [detail.Description];
        } catch {}

        if (myGen !== loadGen) return;

        const tags = [
          `${slot.replace('_', ' ')}`,
          `${aug.color} ${aug.isInline ? 'craftable' : 'augment'}`,
          ...(aug.sets?.length ? [`Set: ${aug.sets.join(', ')}`] : []),
          ...(aug.suppressSetBonus ? ['Suppresses Set'] : []),
        ];
        result.push({
          key: augKey,
          category: 'augment',
          slot,
          sublabel: tags.join(' · '),
          name: aug.name,
          dropLocations: desc,
          pack: null,
          isRaid: false,
        });
      }
    }

    const pushFiligrees = async (bucket: 'weapon' | 'artifact', names: string[] | undefined) => {
      for (const fname of names ?? []) {
        if (!fname) continue;
        let setTag: string | null = null;
        let notes: string[] = [];
        try {
          const f = await fetchFiligree(fname);
          if (f?.SetName) setTag = f.SetName;
          if (f?.Description) notes = [f.Description];
        } catch {}
        if (myGen !== loadGen) return;
        result.push({
          key: `filigree:${bucket}:${fname}`,
          category: 'filigree',
          slot: bucket === 'weapon' ? 'Weapon1' : 'Artifact',
          sublabel: bucket === 'weapon' ? 'Sentient Weapon Filigree' : 'Minor Artifact Filigree',
          name: fname,
          dropLocations: notes,
          pack: setTag,
          isRaid: false,
        });
      }
    };

    await pushFiligrees('weapon', filigreeBuckets.weapon);
    await pushFiligrees('artifact', filigreeBuckets.artifact);

    if (myGen !== loadGen) return;
    entries = result;
  }

  $: troveInfoByName = new Map<string, TroveOwnedItem>(
    ($troveImportStore.items ?? []).map((i: TroveOwnedItem) => [i.name.toLowerCase(), i])
  );

  $: ownedByKey = new Map(
    entries.map((e) => [
      e.key,
      e.name in checklist
        ? checklist[e.name]
        : troveNames.has(e.name.toLowerCase()),
    ])
  );

  $: inTroveByKey = new Map(
    entries.map((e) => [e.key, troveNames.has(e.name.toLowerCase())])
  );

  $: whereByKey = new Map(
    entries.map((e) => [e.key, troveWhere(troveInfoByName.get(e.name.toLowerCase()))])
  );

  function troveWhere(info: TroveOwnedItem | undefined): string | null {
    if (!info) return null;
    if (info.character && info.location) return `${info.character} — ${info.location}`;
    return info.character || info.location || null;
  }

  function isOwned(name: string): boolean {
    if (name in checklist) return checklist[name];
    return troveNames.has(name.toLowerCase());
  }

  function toggleOwned(name: string) {
    const current = isOwned(name);
    const next = { ...($configStore.checklist_owned ?? {}), [name]: !current };
    $configStore.checklist_owned = next;

    if (saveTimer) clearTimeout(saveTimer);
    saveTimer = setTimeout(async () => {
      try {
        const uuid = await BuildIDForCurrentConfig($configStore.gearset_name ?? '');
        if (uuid) {
          await UpdateBuildChecklist(uuid, next);
        }
      } catch {
        // Non-blocking if the build hasn't been saved to SQLite yet.
      }
    }, 400);
  }

  function questFromDrop(drop: string): string | null {
    const trimmed = drop.trim();
    if (!trimmed) return null;
    if (trimmed.toLowerCase().startsWith('turn in')) return null;
    if (trimmed.toLowerCase().startsWith('upgrade ')) return null;
    const commaIdx = trimmed.indexOf(',');
    return commaIdx > 0 ? trimmed.substring(0, commaIdx).trim() : trimmed;
  }

  $: visibleEntries = entries.filter((e) => categoryFilter === 'all' || e.category === categoryFilter);

  $: pullFromAlts = visibleEntries.filter(
    (e) => (inTroveByKey.get(e.key) ?? false) && !(e.name in checklist && !checklist[e.name])
  );
  $: farmNeeded = visibleEntries.filter((e) => !(ownedByKey.get(e.key) ?? false));
  $: manuallyReady = visibleEntries.filter(
    (e) => (ownedByKey.get(e.key) ?? false) && !(inTroveByKey.get(e.key) ?? false)
  );

  $: ownedCount = visibleEntries.filter((e) => ownedByKey.get(e.key) ?? false).length;

  async function copyPlan() {
    if (visibleEntries.length === 0) return;
    const lines: string[] = [];
    lines.push(`# Gear Checklist (${$configStore.gearset_name || 'Current Build'})`);
    lines.push('');
    if (pullFromAlts.length > 0) {
      lines.push(`## Pull from Alts / Bank (${pullFromAlts.length})`);
      for (const e of pullFromAlts) {
        const loc = whereByKey.get(e.key);
        lines.push(`- [ ] ${e.name} [${e.sublabel}]${loc ? ` — ${loc}` : ''}`);
      }
      lines.push('');
    }
    if (farmNeeded.length > 0) {
      lines.push(`## Farm / Craft Needed (${farmNeeded.length})`);
      for (const e of farmNeeded) {
        const drop = e.dropLocations?.[0];
        lines.push(`- [ ] ${e.name} [${e.sublabel}]${e.isRaid ? ' (Raid)' : ''}${e.isRare ? ' (Rare)' : ''}${drop ? ` — ${drop}` : ''}`);
      }
      lines.push('');
    }
    if (manuallyReady.length > 0) {
      lines.push(`## Ready / Checked (${manuallyReady.length})`);
      for (const e of manuallyReady) {
        lines.push(`- [x] ${e.name} [${e.sublabel}]`);
      }
    }
    try {
      await navigator.clipboard.writeText(lines.join('\n'));
      showToast('Copied gear acquisition plan to clipboard.', 'success');
    } catch {
      showToast('Could not copy checklist plan.', 'error');
    }
  }

  onDestroy(() => {
    if (saveTimer) clearTimeout(saveTimer);
  });
</script>

<div class="panel flex flex-col h-full overflow-hidden">
  <div class="px-4 pt-3 pb-2.5 shrink-0 border-b border-border/50 space-y-2">
    <div class="flex items-center justify-between gap-2">
      <div>
        <h2 class="panel-title text-sm">Gear Checklist</h2>
        {#if visibleEntries.length > 0}
          <p class="text-[11px] text-steel mt-0.5">
            {ownedCount} / {visibleEntries.length} ready · {pullFromAlts.length} in Trove · {farmNeeded.length} to farm
          </p>
        {:else}
          <p class="text-[11px] text-steel mt-0.5">Run a solve to populate the checklist.</p>
        {/if}
      </div>

      {#if visibleEntries.length > 0}
        <button
          type="button"
          on:click={copyPlan}
          class="px-2.5 py-1 text-[11px] rounded border border-carved bg-carved/60 text-vellum hover:border-gold/50 hover:text-gold transition-colors"
        >Copy Plan</button>
      {/if}
    </div>

    <div class="flex flex-wrap items-center gap-1.5 text-[11px]">
      {#each CATEGORY_FILTERS as [key, label]}
        <button
          type="button"
          on:click={() => (categoryFilter = key)}
          class="px-2 py-0.5 rounded border transition-colors {categoryFilter === key ? 'border-gold bg-gold/15 text-gold font-medium' : 'border-carved text-steel hover:text-vellum'}"
        >{label}</button>
      {/each}
    </div>
  </div>

  <div class="flex-1 min-h-0 overflow-y-auto">
    {#if visibleEntries.length === 0}
      <div class="flex items-center justify-center h-full text-sm text-muted-foreground">
        No checklist items match this view.
      </div>
    {:else}
      {#each [
        { title: 'Farm / Craft Needed', items: farmNeeded, accent: 'text-gold' },
        { title: 'Pull from Alts / Bank (Trove)', items: pullFromAlts, accent: 'text-vitality' },
        { title: 'Ready / Checked Off', items: manuallyReady, accent: 'text-steel' },
      ] as section (section.title)}
        {#if section.items.length > 0}
          <div class="border-b border-carved/60 last:border-b-0">
            <div class="px-4 py-1.5 bg-void/50 text-[10px] font-semibold uppercase tracking-wider {section.accent}">
              {section.title} ({section.items.length})
            </div>
            <div class="divide-y divide-border/30">
              {#each section.items as entry (entry.key)}
                {@const owned = ownedByKey.get(entry.key) ?? false}
                {@const inTrove = inTroveByKey.get(entry.key) ?? false}
                {@const where = inTrove ? whereByKey.get(entry.key) : null}
                <div class="px-4 py-2.5 hover:bg-muted/20 transition-colors">
                  <div class="flex items-start gap-3">
                    <label class="flex items-center shrink-0 mt-0.5 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={owned}
                        on:change={() => toggleOwned(entry.name)}
                        class="h-4 w-4 rounded border-border accent-primary cursor-pointer"
                      />
                    </label>

                    <div class="flex-1 min-w-0">
                      <div class="flex items-center justify-between gap-2">
                        <div class="flex items-baseline gap-2 min-w-0">
                          <span class="text-sm font-medium truncate {owned ? 'text-vitality' : 'text-foreground'}" title={entry.name}>
                            {entry.name}
                          </span>
                          {#if entry.isRaid}
                            <span class="shrink-0 rounded px-1 py-0.5 text-[9px] font-semibold bg-gold/20 text-gold border border-gold/30">Raid</span>
                          {/if}
                          {#if entry.isRare}
                            <span
                              class="shrink-0 rounded px-1 py-0.5 text-[9px] font-semibold bg-amber-500/15 text-amber-300 border border-amber-500/30"
                              title={rareSourceLabel(entry.rareSource)}
                            >Rare</span>
                          {/if}
                        </div>

                        {#if entry.category === 'gear'}
                          <button
                            type="button"
                            on:click={() => { $alternativesSlotStore = entry.slot; }}
                            class="shrink-0 px-1.5 py-0.5 text-[10px] rounded border border-carved text-steel hover:text-gold hover:border-gold/50 transition-colors"
                            title="Find alternatives for {entry.slot.replace('_', ' ')}"
                          >⇄ Swap</button>
                        {/if}
                      </div>

                      <div class="text-[11px] text-muted-foreground mt-0.5">
                        <span class="text-steel/80">{entry.sublabel}</span>
                        {#if entry.pack}
                          <span class="mx-1 text-border">·</span>
                          <span class="italic text-primary/70">{entry.pack}</span>
                        {/if}
                      </div>

                      {#if inTrove}
                        <div class="mt-0.5 flex items-baseline gap-1.5 text-[11px]">
                          <span class="shrink-0 rounded px-1 py-0.5 text-[9px] font-semibold bg-vitality/15 text-vitality border border-vitality/30">In Trove</span>
                          {#if where}
                            <span class="truncate text-steel/80" title={where}>{where}</span>
                          {/if}
                        </div>
                      {/if}

                      {#if entry.dropLocations.length > 0}
                        <div class="mt-1 space-y-0.5">
                          {#each entry.dropLocations as drop}
                            {@const quest = entry.category === 'gear' ? questFromDrop(drop) : null}
                            <div class="text-[11px] text-muted-foreground flex items-start gap-1">
                              <span class="shrink-0 text-steel/50 mt-px">↳</span>
                              <span class="break-words">
                                {#if quest}
                                  <button
                                    type="button"
                                    on:click={() => openWikiSearch(quest)}
                                    title="Look up {quest} on ddowiki"
                                    class="text-left underline decoration-dotted decoration-primary/40 underline-offset-2 hover:text-primary hover:decoration-primary transition-colors"
                                  >{quest}</button>{#if drop.length > quest.length}<span class="text-steel/50">{drop.substring(quest.length)}</span>{/if}
                                {:else}
                                  {drop}
                                {/if}
                              </span>
                            </div>
                          {/each}
                        </div>
                      {/if}
                    </div>
                  </div>
                </div>
              {/each}
            </div>
          </div>
        {/if}
      {/each}
    {/if}
  </div>
</div>
