<script lang="ts">
  import {
    configStore,
    isOptimizing,
    resultStore,
    drawerOpen,
    showToast,
    troveImportStore,
    troveImporting,
    hydratedSlots,
    hydratedFiligreeBuckets,
    hydrateConfigFromSlots,
    unexcludeItem,
    catalogPacksStore,
    catalogRaidsStore,
    ownedPacksStore,
    computeExcludedPacks,
  } from '$lib/store';
  import { pickAndImportTroveCSV, clearPersistedTrove } from '$lib/services/troveImport';
  import {
    RunOptimization,
    CancelOptimization,
    SetAccountOwnedPacks,
    GetCatalogPacks,
    GetCatalogRaids,
    GetAccountOwnedPacks,
  } from '../../../../wailsjs/go/main/App';
  import { withTimeout, solveTimeoutMs } from '$lib/services/rpc';
  import { appdb, main } from '../../../../wailsjs/go/models';
  import { onMount } from 'svelte';
  import Accordion from '$lib/components/ui/Accordion.svelte';
  import StatPriorityEditor from './StatPriorityEditor.svelte';
  import ArchetypeBuilder from './ArchetypeBuilder.svelte';
  import RaidSelectorModal from './RaidSelectorModal.svelte';
  import BaselineBonusesEditor from './BaselineBonusesEditor.svelte';
  import { normalizeRaidSelections, summarizeRaidSelections } from '$lib/data/raidSelections';

  const ARMOR_CLASS_OPTIONS = ['Cloth', 'Light Armor', 'Medium Armor', 'Heavy Armor', 'Docent'];
  let raidModalOpen = false;
  let packSearch = '';

  $: ownedPrefMode = ($configStore.owned_preference_mode || 'all') as 'all' | 'prefer' | 'only';
  $: $troveImportStore.restrictToOwned = ownedPrefMode !== 'all';
  $: $configStore.owned_item_names =
    ownedPrefMode !== 'all' && $troveImportStore.ownedNames.length > 0
      ? $troveImportStore.ownedNames
      : [];
  $: troveSummary =
    $troveImportStore.ownedNames.length > 0
      ? `${ownedPrefMode === 'all' ? 'All Items' : ownedPrefMode === 'prefer' ? 'Prefer Owned' : 'Only Owned'} — ${$troveImportStore.ownedNames.length} names from ${$troveImportStore.fileName}`
      : 'Not loaded';

  function toggleArmorClass(label: string) {
    const cur = [...($configStore.armor_restrictions ?? [])];
    const next = cur.includes(label) ? cur.filter((a) => a !== label) : [...cur, label];
    $configStore.armor_restrictions = next;
    if (next.length === 0) {
      $configStore.armor_restriction = 'Any';
    } else if (next.length === 1) {
      $configStore.armor_restriction = next[0].replace(' Armor', '');
    } else {
      $configStore.armor_restriction = 'Any';
    }
  }

  function handleNumericLimitChange(field: 'max_asf' | 'min_max_dex', e: Event) {
    const raw = (e.target as HTMLInputElement).value.trim();
    if (raw === '') {
      ($configStore as any)[field] = undefined;
    } else {
      const parsed = Math.max(0, Math.floor(Number(raw)));
      ($configStore as any)[field] = Number.isFinite(parsed) ? parsed : undefined;
    }
  }

  function setOwnedPreferenceMode(mode: 'all' | 'prefer' | 'only') {
    $configStore.owned_preference_mode = mode;
    if (mode === 'prefer' && (!$configStore.unowned_item_penalty || $configStore.unowned_item_penalty <= 0)) {
      $configStore.unowned_item_penalty = 0.5;
    }
  }

  onMount(async () => {
    try {
      if ($catalogPacksStore.length === 0) {
        const packs = await GetCatalogPacks();
        if (Array.isArray(packs)) $catalogPacksStore = packs;
      }
      if ($catalogRaidsStore.length === 0) {
        const raids = await GetCatalogRaids();
        if (Array.isArray(raids)) $catalogRaidsStore = raids;
      }
      const prefs = await GetAccountOwnedPacks();
      if (prefs) {
        $ownedPacksStore = prefs;
        if (($configStore.excluded_packs?.length ?? 0) === 0) {
          $configStore.excluded_packs = computeExcludedPacks($catalogPacksStore, prefs);
        }
      }
    } catch {
      // Initial metadata load may be deferred or mocked in tests.
    }
  });

  function isPackAllowed(packName: string, prefs: appdb.AccountContentPrefs): boolean {
    const ownedMap = prefs?.packOwned ?? {};
    if (prefs?.mode === 'only_owned') {
      return ownedMap[packName] === true;
    }
    return ownedMap[packName] !== false;
  }

  async function commitAccountPrefs(nextPrefs: appdb.AccountContentPrefs) {
    $ownedPacksStore = nextPrefs;
    $configStore.excluded_packs = computeExcludedPacks($catalogPacksStore, nextPrefs);
    try {
      await SetAccountOwnedPacks(nextPrefs);
    } catch (e) {
      showToast('Failed to persist pack ownership: ' + e, 'error');
    }
  }

  function togglePack(packName: string) {
    const cur = $ownedPacksStore;
    const nextMap = { ...(cur.packOwned ?? {}) };
    const currentlyAllowed = isPackAllowed(packName, cur);
    nextMap[packName] = !currentlyAllowed;
    const nextPrefs = appdb.AccountContentPrefs.createFrom({
      mode: cur.mode || 'all_except',
      packOwned: nextMap,
    });
    void commitAccountPrefs(nextPrefs);
  }

  function setOwnershipMode(mode: 'all_except' | 'only_owned') {
    const cur = $ownedPacksStore;
    const nextPrefs = appdb.AccountContentPrefs.createFrom({
      mode,
      packOwned: { ...(cur.packOwned ?? {}) },
    });
    void commitAccountPrefs(nextPrefs);
  }

  function bulkSetPacks(kind: 'all' | 'expansions' | 'none') {
    const nextMap: Record<string, boolean> = {};
    for (const p of $catalogPacksStore) {
      if (kind === 'all') nextMap[p.name] = true;
      else if (kind === 'none') nextMap[p.name] = false;
      else nextMap[p.name] = p.isExpansion;
    }
    const mode = kind === 'none' ? 'only_owned' : ($ownedPacksStore.mode || 'all_except');
    const nextPrefs = appdb.AccountContentPrefs.createFrom({
      mode,
      packOwned: nextMap,
    });
    void commitAccountPrefs(nextPrefs);
  }

  async function handleOptimize() {
    $isOptimizing = true;
    try {
      const manualPE: Record<string, string> = {};
      const manualAug: Record<string, Record<string, string>> = {};
      for (const [slot, name] of Object.entries($configStore.pre_equipped)) {
        if (name && !$hydratedSlots.has(slot)) {
          manualPE[slot] = name;
          const aug = $configStore.pre_filled_augments?.[slot];
          if (aug) manualAug[slot] = aug as Record<string, string>;
        }
      }
      const manualFiligrees = {
        weapon: $hydratedFiligreeBuckets.has('weapon')
          ? ([] as string[])
          : ($configStore.pre_filled_filigrees?.weapon || []).filter(Boolean),
        artifact: $hydratedFiligreeBuckets.has('artifact')
          ? ([] as string[])
          : ($configStore.pre_filled_filigrees?.artifact || []).filter(Boolean),
      };
      const payload = {
        ...$configStore,
        excluded_items: $configStore.excluded_items ?? [],
        raid_selections: normalizeRaidSelections($configStore.raid_selections),
        top_k: $configStore.top_k ?? 1,
        diversity_min_diff: $configStore.diversity_min_diff ?? 2,
        compare_paradigms: Boolean($configStore.compare_paradigms),
        mode: 'optimize',
        pre_equipped: manualPE,
        pre_filled_augments: manualAug,
        pre_filled_filigrees: manualFiligrees,
      };
      const result = await withTimeout(
        RunOptimization(payload as unknown as main.OptimizationPayload),
        solveTimeoutMs($configStore.max_search_time),
        'Optimization',
      );
      if (result.success) {
        $resultStore = result;
        const baseConfig = {
          ...$configStore,
          pre_equipped: manualPE,
          pre_filled_augments: manualAug,
          pre_filled_filigrees: manualFiligrees,
        };
        const hydrated = hydrateConfigFromSlots(baseConfig, result.slots);
        if (hydrated) {
          $configStore.pre_equipped = hydrated.pre_equipped;
          $configStore.pre_filled_augments = hydrated.pre_filled_augments;
          $configStore.pre_filled_filigrees = hydrated.pre_filled_filigrees;
          $hydratedSlots = new Set(
            Object.keys(hydrated.pre_equipped).filter((s) => !(s in manualPE)),
          );
          const nextBuckets = new Set<'weapon' | 'artifact'>();
          if (manualFiligrees.weapon.length === 0 && (hydrated.pre_filled_filigrees.weapon || []).some(Boolean)) {
            nextBuckets.add('weapon');
          }
          if (manualFiligrees.artifact.length === 0 && (hydrated.pre_filled_filigrees.artifact || []).some(Boolean)) {
            nextBuckets.add('artifact');
          }
          $hydratedFiligreeBuckets = nextBuckets;
        }
        showToast('Optimization complete.', 'success');
        $drawerOpen = false;
      } else if (result.errorMessage?.toLowerCase().includes('cancel')) {
        showToast('Optimization canceled.', 'info');
      } else {
        showToast(result.errorMessage || 'Optimization failed.', 'error');
      }
    } catch (err) {
      console.error(err);
      showToast('Optimization failed: ' + err, 'error');
    } finally {
      $isOptimizing = false;
    }
  }

  async function handleCancel() {
    try {
      const ok = await CancelOptimization();
      if (ok) {
        showToast('Canceling optimization…', 'info');
      }
    } catch (e) {
      showToast('Failed to cancel: ' + e, 'error');
    }
  }

  $: characterLevel = $configStore.max_level || 34;
  function defaultArtifactSlotsForLevel(lvl: number): number {
    if (lvl >= 33) return 5;
    if (lvl >= 29) return 3;
    if (lvl >= 20) return 1;
    return 0;
  }
  function updateCharacterLevel(e: Event) {
    const target = e.target as HTMLInputElement;
    const prevLevel = $configStore.max_level || 34;
    const nextLevel = parseInt(target.value) || 34;
    const prevDefault = defaultArtifactSlotsForLevel(prevLevel);
    const nextCap = defaultArtifactSlotsForLevel(nextLevel);
    const curSlots = $configStore.minor_artifact_filigree_slots ?? prevDefault;
    $configStore.max_level = nextLevel;
    if (curSlots === prevDefault || curSlots > nextCap) {
      $configStore.minor_artifact_filigree_slots = nextCap;
    }
  }

  const CASTER_WEAPON_STYLES = [
    'Dual Caster',
    'Stick and Orb',
    'Stick and Runearm',
    'Crossbow and Runearm',
    'Quarterstaff',
    'Two-Handed Weapon',
    'Any',
  ];
  const MELEE_WEAPON_STYLES = [
    'Two Weapon Fighting',
    'Two Handed Fighting',
    'Single Weapon Fighting',
    'Sword and Board',
    'Single Handed Weapon and Runearm',
  ];
  const RUNEARM_LOCKED_STYLES = [
    'Stick and Runearm',
    'Crossbow and Runearm',
    'Single Handed Weapon and Runearm',
  ];
  const OPTIONAL_RUNEARM_STYLES = [
    'Repeating Crossbow',
    'Great Crossbow',
    'Dual Crossbow',
  ];

  $: if (RUNEARM_LOCKED_STYLES.includes($configStore.weapon_style) && !$configStore.runearm_use) {
    $configStore.runearm_use = true;
  }
  $: showRunearmControl =
    RUNEARM_LOCKED_STYLES.includes($configStore.weapon_style) ||
    OPTIONAL_RUNEARM_STYLES.includes($configStore.weapon_style) ||
    ($configStore.weapon_style === 'Single Weapon Fighting' && $configStore.offhand_style === 'Runearm');

  $: {
    if ($configStore.build_type === 'Melee' || $configStore.build_type === 'Tank') {
      if (!MELEE_WEAPON_STYLES.includes($configStore.weapon_style)) {
        $configStore.weapon_style = 'Two Weapon Fighting';
      }
    } else if ($configStore.build_type === 'Ranged') {
      if (!['Bow', 'Repeating Crossbow', 'Great Crossbow', 'Dual Crossbow', 'Thrown', 'Shuriken'].includes($configStore.weapon_style)) {
        $configStore.weapon_style = 'Bow';
      }
    } else if ($configStore.build_type === 'Caster') {
      if (!CASTER_WEAPON_STYLES.includes($configStore.weapon_style)) {
        $configStore.weapon_style = 'Dual Caster';
      }
    }
  }

  $: if ($configStore.build_type !== 'Melee' && $configStore.weapon_damage_type) {
    $configStore.weapon_damage_type = '';
  }

  $: weaponStyles =
    $configStore.build_type === 'Ranged'
      ? ['Bow', 'Repeating Crossbow', 'Great Crossbow', 'Dual Crossbow', 'Thrown', 'Shuriken']
      : $configStore.build_type === 'Caster'
        ? CASTER_WEAPON_STYLES
        : MELEE_WEAPON_STYLES;

  $: filteredPacks = $catalogPacksStore.filter((p) => {
    const q = packSearch.trim().toLowerCase();
    return !q || p.name.toLowerCase().includes(q);
  });

  $: raidSummary = summarizeRaidSelections(
    $catalogRaidsStore,
    $configStore.raid_selections,
    characterLevel,
  );
  $: artifactSummary = `Reserved: ${$configStore.reserved_minor_artifact_slot || 'Any'} · ${$configStore.minor_artifact_filigree_slots ?? 0} filigree slots`;
  $: excludedSummary = `${$configStore.excluded_packs?.length ?? 0} packs excluded · ${$configStore.excluded_items?.length ?? 0} items`;
  $: priorityCount = $configStore.stat_priorities?.length ?? 0;
  $: baselineSummary = ($configStore.baseline_bonuses?.length ?? 0) > 0
    ? `${$configStore.baseline_bonuses!.length} bonus(es)`
    : 'None';
  $: solverSummary = `${$configStore.max_search_time}s${($configStore.top_k ?? 1) > 1 ? ` · Top ${$configStore.top_k}` : ''}${$configStore.compare_paradigms ? ' · A/B' : ''}`;

  $: lastRunSeconds = $resultStore?.tierReport?.totalElapsedSeconds;
  $: hasUnprovenStage = ($resultStore?.tierReport?.stages ?? []).some((s) => !s.proven);
</script>

<div class="space-y-1">
  <!-- 1. Build Profile — always visible, never collapsible -->
  <div class="grid grid-cols-2 md:grid-cols-3 xl:grid-cols-4 gap-3">
    <div class="space-y-2">
      <label class="text-sm font-medium leading-none" for="build-type">Build Type</label>
      <select id="build-type" bind:value={$configStore.build_type} class="flex h-10 w-full rounded-md border border-input bg-transparent px-3 py-2 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2">
        <option value="Melee" class="bg-background text-foreground">Melee</option>
        <option value="Ranged" class="bg-background text-foreground">Ranged</option>
        <option value="Caster" class="bg-background text-foreground">Caster</option>
        <option value="Tank" class="bg-background text-foreground">Tank</option>
      </select>
    </div>

    <div class="space-y-2">
      <label class="text-sm font-medium leading-none" for="weapon-style">Weapon Style</label>
      <select id="weapon-style" bind:value={$configStore.weapon_style} class="flex h-10 w-full rounded-md border border-input bg-transparent px-3 py-2 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2">
        {#each weaponStyles as style}
          <option value={style} class="bg-background text-foreground">{style}</option>
        {/each}
      </select>
    </div>

    {#if $configStore.weapon_style === 'Single Weapon Fighting'}
      <div class="space-y-2">
        <label class="text-sm font-medium leading-none" for="offhand-style">Offhand Style</label>
        <select id="offhand-style" bind:value={$configStore.offhand_style} class="flex h-10 w-full rounded-md border border-input bg-transparent px-3 py-2 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2">
          <option value="Empty" class="bg-background text-foreground">Empty Hand (no offhand)</option>
          <option value="Orb" class="bg-background text-foreground">Orb</option>
          <option value="Buckler" class="bg-background text-foreground">Buckler</option>
          <option value="Runearm" class="bg-background text-foreground">Runearm</option>
        </select>
        <label class="flex items-center space-x-2 text-xs cursor-pointer pt-1">
          <input type="checkbox" bind:checked={$configStore.swashbuckling} class="h-3.5 w-3.5 rounded border-input bg-transparent text-primary" />
          <span class="text-steel">Swashbuckling (allows Buckler/Orb in Weapon 2)</span>
        </label>
      </div>
    {/if}

    {#if $configStore.build_type === 'Melee'}
      <div class="space-y-2">
        <label class="text-sm font-medium leading-none" for="weapon-damage-type">Weapon Damage Type</label>
        <select id="weapon-damage-type" bind:value={$configStore.weapon_damage_type} class="flex h-10 w-full rounded-md border border-input bg-transparent px-3 py-2 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2">
          <option value="" class="bg-background text-foreground">Any (no restriction)</option>
          <option value="Slashing" class="bg-background text-foreground">Slashing</option>
          <option value="Piercing" class="bg-background text-foreground">Piercing</option>
          <option value="Bludgeoning" class="bg-background text-foreground">Bludgeoning</option>
        </select>
        <p class="text-[10px] text-muted-foreground">
          Prioritizes matching craftable weapon families (Dino Bone, Undying Age, LGS, Viktranium, Den of Vipers), falling back to any matching weapon if needed.
        </p>
      </div>
    {/if}

    <div class="space-y-2">
      <label class="text-sm font-medium leading-none" for="char-level">Character Level</label>
      <input id="char-level" type="number" value={characterLevel} on:input={updateCharacterLevel} class="flex h-10 w-full rounded-md border border-input bg-transparent px-3 py-2 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2" />
    </div>

    <div class="space-y-2 col-span-2 md:col-span-3 xl:col-span-2">
      <span class="text-sm font-medium leading-none block">Allowed Armor &amp; Shield Constraints</span>
      <div class="flex flex-wrap gap-1.5">
        {#each ARMOR_CLASS_OPTIONS as armorClass}
          {@const active = ($configStore.armor_restrictions ?? []).includes(armorClass)}
          <button
            type="button"
            on:click={() => toggleArmorClass(armorClass)}
            class="px-2 py-1 rounded border text-xs transition-colors {active ? 'border-gold bg-gold/15 text-gold font-medium' : 'border-carved text-steel hover:text-vellum'}"
          >{armorClass}</button>
        {/each}
      </div>
      <div class="grid grid-cols-3 gap-2 pt-1">
        <div>
          <label class="text-[11px] text-steel block" for="max-asf">Max ASF %</label>
          <input
            id="max-asf"
            type="number"
            min="0"
            max="100"
            placeholder="Any"
            value={$configStore.max_asf ?? ''}
            on:input={(e) => handleNumericLimitChange('max_asf', e)}
            class="flex h-8 w-full rounded border border-input bg-transparent px-2 text-xs text-vellum"
          />
        </div>
        <div>
          <label class="text-[11px] text-steel block" for="min-max-dex">Min Max Dex</label>
          <input
            id="min-max-dex"
            type="number"
            min="0"
            max="100"
            placeholder="Any"
            value={$configStore.min_max_dex ?? ''}
            on:input={(e) => handleNumericLimitChange('min_max_dex', e)}
            class="flex h-8 w-full rounded border border-input bg-transparent px-2 text-xs text-vellum"
          />
        </div>
        <div class="flex items-end pb-1">
          <label class="flex items-center gap-1.5 text-xs cursor-pointer">
            <input type="checkbox" bind:checked={$configStore.require_centered} class="h-3.5 w-3.5 rounded border-input text-gold" />
            <span class="text-vellum">Centered</span>
          </label>
        </div>
      </div>
    </div>

    {#if showRunearmControl}
      <div class="space-y-2 flex flex-col justify-center">
        <label class="flex items-center space-x-2 text-sm cursor-pointer">
          <input
            type="checkbox"
            disabled={RUNEARM_LOCKED_STYLES.includes($configStore.weapon_style)}
            bind:checked={$configStore.runearm_use}
            class="h-4 w-4 rounded border-input bg-transparent text-primary"
          />
          <span class="font-medium leading-none text-foreground">Equip Runearm (Weapon 2)</span>
        </label>
      </div>
    {/if}

    {#if $configStore.build_type === 'Caster'}
      <div class="space-y-2 flex flex-col justify-center col-span-2">
        <label class="flex items-center space-x-2 text-xs cursor-pointer">
          <input type="checkbox" bind:checked={$configStore.caster_restrict_weapon_families} class="h-4 w-4 rounded border-input bg-transparent text-primary" />
          <span class="text-foreground">Restrict caster weapons to craftable families (Dino Bone, Undying Age, Green Steel, Calamitous, Den of Vipers, Defiled Reliquary)</span>
        </label>
      </div>
    {/if}
  </div>

  <!-- 2. Build Archetype & Presets (unified role/caster/preset selector) -->
  <Accordion title="Build Archetype & Presets" persistKey="stat-sets" summary="Roles, element &amp; schools">
    <ArchetypeBuilder />
  </Accordion>

  <!-- 3. Stat Priorities -->
  <Accordion title="Stat Priorities" open={true} summary={`${priorityCount} stats`}>
    <StatPriorityEditor />
  </Accordion>

  <!-- 3b. Character Baseline Bonuses -->
  <Accordion title="Character Baseline Bonuses" persistKey="baseline-bonuses" summary={baselineSummary}>
    <BaselineBonusesEditor
      bonuses={$configStore.baseline_bonuses ?? []}
      onchange={(next) => { $configStore.baseline_bonuses = next; }}
    />
  </Accordion>

  <!-- 4. Equipment Constraints -->
  <Accordion title="Equipment Constraints" persistKey="equipment-constraints" summary={raidSummary.label}>
    <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
      <div class="space-y-2">
        <label class="text-sm font-medium leading-none" for="raid-limit">Max Raid Items</label>
        <div class="flex items-center gap-2">
          <input
            id="raid-limit"
            type="number"
            min="0"
            max="14"
            bind:value={$configStore.raid_item_limit}
            class="flex h-10 w-24 rounded-md border border-input bg-transparent px-3 py-2 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
          />
          <button
            type="button"
            on:click={() => (raidModalOpen = true)}
            class="h-10 px-3 rounded-md border border-gold/40 bg-carved/60 text-xs font-medium text-vellum hover:border-gold hover:text-gold transition-colors"
          >Select Raid Items…</button>
        </div>
        <p class="text-[11px] text-steel">
          Pool: <span class={raidSummary.excludedItems > 0 ? 'text-gold font-medium' : 'text-vellum'}>{raidSummary.label}</span>
        </p>
      </div>

      <div class="space-y-2 flex flex-col justify-center">
        <label class="flex items-center space-x-2 text-sm cursor-pointer">
          <input type="checkbox" bind:checked={$configStore.exclude_gem_of_many_facets} class="h-4 w-4 rounded border-input bg-transparent text-primary" />
          <span class="font-medium leading-none text-foreground">Exclude Gem of Many Facets</span>
        </label>
      </div>

      <div class="space-y-2 flex flex-col justify-center md:col-span-2">
        <label class="flex items-center space-x-2 text-sm cursor-pointer">
          <input type="checkbox" bind:checked={$configStore.maximize_colorless_first} class="h-4 w-4 rounded border-input bg-transparent text-primary" />
          <span class="font-medium leading-none text-foreground">Maximize Colorless Slots First</span>
        </label>
        <p class="text-[10px] text-muted-foreground">
          For tier 3+ stats (Maximize If Free and below), prefer diamond/festive augments in
          colorless slots over items when the augment value is within 1 of the best item value.
        </p>
      </div>

      <div class="space-y-2 md:col-span-2">
        <label class="text-sm font-medium leading-none" for="gear-preference">Gear Preference</label>
        <select id="gear-preference" bind:value={$configStore.gear_preference} class="flex h-10 w-full rounded-md border border-input bg-transparent px-3 py-2 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2">
          <option value="balanced" class="bg-background text-foreground">Balanced (default)</option>
          <option value="set_bonuses" class="bg-background text-foreground">Favor Set Bonuses</option>
          <option value="sun_moon_slots" class="bg-background text-foreground">Favor Sun/Moon Augment Slots</option>
        </select>
      </div>

      <div class="space-y-2 md:col-span-2 border-t border-carved/60 pt-3">
        <span class="text-xs font-medium uppercase tracking-wider text-steel">Deep Itemization &amp; Acquisition</span>
        <div class="grid grid-cols-1 sm:grid-cols-3 gap-2 pt-1">
          <label class="flex items-center space-x-2 text-xs cursor-pointer">
            <input type="checkbox" bind:checked={$configStore.enable_set_augments} class="h-4 w-4 rounded border-input text-gold" />
            <span class="text-vellum">Set &amp; Raid Set Augments</span>
          </label>
          <label class="flex items-center space-x-2 text-xs cursor-pointer">
            <input type="checkbox" bind:checked={$configStore.enable_inline_augments} class="h-4 w-4 rounded border-input text-gold" />
            <span class="text-vellum">Inline Craftable Slots</span>
          </label>
          <label class="flex items-center space-x-2 text-xs cursor-pointer">
            <input type="checkbox" bind:checked={$configStore.prevent_augment_ml_bump} class="h-4 w-4 rounded border-input text-gold" />
            <span class="text-vellum">Prevent Augment ML Bump</span>
          </label>
        </div>
        <div class="space-y-1 pt-2">
          <div class="flex items-center justify-between text-xs">
            <label
              for="raid-penalty"
              class="text-steel"
              title="Adds a soft solver penalty per unlocked raid item so non-raid alternatives win ties or near-ties, without hard-blocking raid items needed for your top priorities."
            >
              Raid Item Penalty (soft preference against raid gear)
            </label>
            <span class="font-medium text-vellum">{Number($configStore.raid_item_penalty ?? 0).toFixed(2)}</span>
          </div>
          <input
            id="raid-penalty"
            type="range"
            min="0"
            max="1"
            step="0.05"
            bind:value={$configStore.raid_item_penalty}
            class="w-full accent-primary"
          />
          <p class="text-[11px] text-steel/80 leading-snug">
            Penalizes each unlocked raid item (0 = neutral, 1 = strongest avoidance) so the solver prefers non-raid gear when stats are tied or nearly equal, without hard-blocking essential raid pieces (unlike Max Raid Items).
          </p>
        </div>
      </div>
    </div>
  </Accordion>

  <!-- 5. Artifact Configuration -->
  <Accordion title="Artifact Configuration" persistKey="artifact-config" summary={artifactSummary}>
    <div class="grid grid-cols-1 md:grid-cols-3 gap-4 p-4 border border-border rounded-lg bg-card/20">
      <div class="space-y-2">
        <label class="text-sm font-medium leading-none" for="reserved-minor-artifact">Reserved Slot</label>
        <select id="reserved-minor-artifact" bind:value={$configStore.reserved_minor_artifact_slot} class="flex h-10 w-full rounded-md border border-input bg-transparent px-3 py-2 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2">
          <option value="" class="bg-background text-foreground">Any</option>
          <option value="Helmet" class="bg-background text-foreground">Helmet</option>
          <option value="Necklace" class="bg-background text-foreground">Necklace</option>
          <option value="Trinket" class="bg-background text-foreground">Trinket</option>
          <option value="Cloak" class="bg-background text-foreground">Cloak</option>
          <option value="Belt" class="bg-background text-foreground">Belt</option>
          <option value="Ring" class="bg-background text-foreground">Ring</option>
          <option value="Gloves" class="bg-background text-foreground">Gloves</option>
          <option value="Boots" class="bg-background text-foreground">Boots</option>
          <option value="Bracers" class="bg-background text-foreground">Bracers</option>
          <option value="Goggles" class="bg-background text-foreground">Goggles</option>
          <option value="Armor" class="bg-background text-foreground">Armor</option>
        </select>
      </div>
      <div class="space-y-2">
        <label class="text-sm font-medium leading-none" for="minor-artifact-slots">Filigree Slots</label>
        <input id="minor-artifact-slots" type="number" min="0" max="5" bind:value={$configStore.minor_artifact_filigree_slots} class="flex h-10 w-full rounded-md border border-input bg-transparent px-3 py-2 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2" />
      </div>
      <div class="flex items-center pt-6">
        <label class="flex items-center space-x-2 text-sm cursor-pointer">
          <input type="checkbox" bind:checked={$configStore.is_dino_artifact} class="h-4 w-4 rounded border-input bg-transparent text-primary" />
          <span class="font-medium leading-none text-foreground">Dinosaur Bone Artifact</span>
        </label>
      </div>
    </div>
  </Accordion>

  <!-- 6. Account Owned Packs & Excluded Items -->
  <Accordion title="Owned Packs &amp; Excluded Items" persistKey="content-filters" summary={excludedSummary}>
    <div class="space-y-4">
      <div class="space-y-2">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="inline-flex rounded border border-carved bg-void p-0.5 text-[11px]">
            <button
              type="button"
              on:click={() => setOwnershipMode('all_except')}
              class="px-2.5 py-1 rounded transition-colors {$ownedPacksStore.mode !== 'only_owned' ? 'bg-carved text-gold font-medium' : 'text-steel hover:text-vellum'}"
            >Allow all (exclude unchecked)</button>
            <button
              type="button"
              on:click={() => setOwnershipMode('only_owned')}
              class="px-2.5 py-1 rounded transition-colors {$ownedPacksStore.mode === 'only_owned' ? 'bg-carved text-gold font-medium' : 'text-steel hover:text-vellum'}"
            >Only checked packs</button>
          </div>

          <div class="flex items-center gap-1.5 text-[11px]">
            <button type="button" on:click={() => bulkSetPacks('all')} class="px-2 py-0.5 rounded border border-carved text-steel hover:text-vellum">All</button>
            <button type="button" on:click={() => bulkSetPacks('expansions')} class="px-2 py-0.5 rounded border border-carved text-steel hover:text-vellum">Expansions</button>
            <button type="button" on:click={() => bulkSetPacks('none')} class="px-2 py-0.5 rounded border border-carved text-steel hover:text-crimson">None</button>
          </div>
        </div>

        <input
          type="text"
          bind:value={packSearch}
          placeholder="Filter adventure packs & expansions…"
          class="flex h-8 w-full rounded border border-carved bg-void px-2.5 text-xs text-vellum placeholder:text-steel/50 focus:outline-none focus:border-gold/60"
        />

        <div class="max-h-52 overflow-y-auto grid grid-cols-1 md:grid-cols-2 gap-1.5 pr-1">
          {#each filteredPacks as pack (pack.name)}
            {@const allowed = isPackAllowed(pack.name, $ownedPacksStore)}
            <label class="flex items-center justify-between gap-2 rounded border px-2 py-1 text-xs cursor-pointer transition-colors {allowed ? 'border-carved bg-void/40 text-vellum' : 'border-crimson/30 bg-blood/10 text-steel/80'}">
              <span class="flex items-center gap-2 min-w-0">
                <input
                  type="checkbox"
                  checked={allowed}
                  on:change={() => togglePack(pack.name)}
                  class="h-3.5 w-3.5 rounded border-input text-gold shrink-0"
                />
                <span class="truncate" title={pack.name}>{pack.name}</span>
              </span>
              <span class="text-[10px] text-steel shrink-0">
                {pack.isExpansion ? 'Exp · ' : ''}{pack.itemCount}
              </span>
            </label>
          {/each}
        </div>
      </div>

      <div class="border-t border-carved pt-3 space-y-2">
        <div class="flex items-center justify-between gap-2">
          <span class="text-xs font-medium uppercase tracking-wider text-steel">Excluded Items</span>
          {#if ($configStore.excluded_items?.length ?? 0) > 0}
            <button
              type="button"
              on:click={() => { $configStore.excluded_items = []; }}
              class="text-[11px] text-steel hover:text-crimson transition-colors"
            >Clear all</button>
          {/if}
        </div>
        {#if ($configStore.excluded_items?.length ?? 0) === 0}
          <p class="text-[11px] text-muted-foreground">
            None excluded. Use the exclude button (⊘) on any item in Gear Sockets, Owned Items, Search, or Item Details.
          </p>
        {:else}
          <div class="flex flex-wrap gap-1.5">
            {#each $configStore.excluded_items as itemName (itemName)}
              <span class="inline-flex items-center gap-1 rounded border border-crimson/40 bg-blood/10 px-2 py-0.5 text-xs text-vellum">
                <span>{itemName}</span>
                <button
                  type="button"
                  on:click={() => unexcludeItem(itemName)}
                  class="text-steel hover:text-vellum leading-none"
                  aria-label="Remove {itemName} from excluded items"
                  title="Allow this item again"
                >&times;</button>
              </span>
            {/each}
          </div>
        {/if}
      </div>
    </div>
  </Accordion>

  <!-- 6b. Owned Items (Trove Import) -->
  <Accordion title="Owned Items (Trove Import)" persistKey="trove-inventory" summary={troveSummary}>
    <div class="space-y-3">
      <p class="text-[10px] text-muted-foreground">
        Import a Trove CSV inventory export to restrict item and augment selection to BtA/BtC gear you own outside Shared Crafting.
      </p>
      <div
        style="--wails-drop-target: drop"
        class="drop-zone rounded border border-dashed border-carved px-3 py-3 text-center transition-colors"
      >
        {#if $troveImporting}
          <p class="text-sm text-gold">Importing…</p>
        {:else}
          <p class="text-sm text-foreground">Drag a Trove CSV export here</p>
          <p class="text-[10px] text-muted-foreground mt-1">
            {$troveImportStore.ownedNames.length > 0 ? 'Drop another to replace it' : 'Your inventory export from Trove (.csv)'}
          </p>
        {/if}
      </div>
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2">
          <button
            type="button"
            disabled={$troveImporting}
            on:click={() => pickAndImportTroveCSV()}
            class="px-2.5 py-1 text-xs rounded border border-carved bg-carved/70 text-vellum hover:bg-carved transition-colors disabled:opacity-50"
          >Choose CSV…</button>
          {#if $troveImportStore.ownedNames.length > 0}
            <button
              type="button"
              disabled={$troveImporting}
              on:click={() => clearPersistedTrove()}
              class="px-2.5 py-1 text-xs rounded border border-carved text-steel hover:text-crimson hover:bg-carved/40 transition-colors disabled:opacity-50"
            >Clear</button>
          {/if}
        </div>
        <div class="space-y-2" class:opacity-50={$troveImportStore.ownedNames.length === 0}>
          <div class="inline-flex rounded border border-carved bg-void p-0.5 text-xs">
            {#each [['all', 'All Items'], ['prefer', 'Prefer Owned'], ['only', 'Only Owned']] as [modeKey, modeLabel]}
              <button
                type="button"
                disabled={$troveImportStore.ownedNames.length === 0 && modeKey !== 'all'}
                on:click={() => setOwnedPreferenceMode(modeKey as 'all' | 'prefer' | 'only')}
                class="px-2.5 py-1 rounded transition-colors disabled:cursor-not-allowed {ownedPrefMode === modeKey ? 'bg-carved text-gold font-medium' : 'text-steel hover:text-vellum'}"
              >{modeLabel}</button>
            {/each}
          </div>
          {#if ownedPrefMode === 'prefer' && $troveImportStore.ownedNames.length > 0}
            <div class="space-y-1 pt-1">
              <div class="flex items-center justify-between text-[11px]">
                <span class="text-steel">Unowned Item Penalty</span>
                <span class="text-vellum font-medium">{Number($configStore.unowned_item_penalty ?? 0).toFixed(2)}</span>
              </div>
              <input
                type="range"
                min="0"
                max="1"
                step="0.05"
                bind:value={$configStore.unowned_item_penalty}
                class="w-full accent-primary"
              />
            </div>
          {/if}
        </div>
      </div>
      {#if $troveImportStore.ownedNames.length > 0}
        <p class="text-[10px] text-muted-foreground">
          {$troveImportStore.fileName} — {$troveImportStore.totalRows} rows, {$troveImportStore.ownedNames.length} owned names
        </p>
      {/if}
    </div>
  </Accordion>

  <!-- 7. Solver Settings -->
  <Accordion title="Solver Settings" persistKey="solver-settings" summary={solverSummary}>
    <div class="space-y-4">
      <div class="space-y-2">
        <label class="text-sm font-medium leading-none" for="search-time">
          Total Search Time (seconds — across all solve stages)
        </label>
        <div class="flex items-center space-x-3">
          <input
            id="search-time"
            type="range"
            min="10"
            max="600"
            step="5"
            bind:value={$configStore.max_search_time}
            class="w-full accent-primary"
          />
          <span class="text-sm font-medium w-10 text-right">{$configStore.max_search_time}</span>
        </div>
        {#if lastRunSeconds !== undefined}
          <p class="text-[10px] {hasUnprovenStage ? 'text-gold' : 'text-muted-foreground'}">
            Last run: {lastRunSeconds.toFixed(1)}s of {$configStore.max_search_time}s budget{hasUnprovenStage ? ' — a stage hit its time limit before proving optimality.' : '.'}
          </p>
        {/if}
      </div>

      <div class="grid grid-cols-1 md:grid-cols-2 gap-3 pt-2 border-t border-carved/60">
        <div class="space-y-1.5">
          <span class="text-xs font-medium text-vellum">Alternative Gearsets (Top-K)</span>
          <div class="inline-flex rounded border border-carved bg-void p-0.5 text-xs">
            {#each [1, 2, 3] as k}
              <button
                type="button"
                on:click={() => { $configStore.top_k = k; }}
                class="px-3 py-1 rounded transition-colors {($configStore.top_k ?? 1) === k ? 'bg-arcane text-white font-medium' : 'text-steel hover:text-vellum'}"
              >{k === 1 ? '1 (Fastest)' : `Top ${k}`}</button>
            {/each}
          </div>
          <p class="text-[10px] text-steel">Finds diverse alternative layouts differing by at least {$configStore.diversity_min_diff ?? 2} items.</p>
        </div>

        <div class="space-y-1.5 flex flex-col justify-center">
          <label class="flex items-center space-x-2 text-xs cursor-pointer">
            <input
              type="checkbox"
              bind:checked={$configStore.compare_paradigms}
              class="h-4 w-4 rounded border-input text-gold"
            />
            <span class="font-medium text-vellum">Compare Set vs Sun/Moon</span>
          </label>
          <p class="text-[10px] text-steel">Solves both Set-Bonus and Sun/Moon strategies side by side for instant comparison.</p>
        </div>
      </div>
    </div>
  </Accordion>

  <!-- Actions -->
  <div class="sticky bottom-0 -mx-3 px-3 py-3 bg-obsidian/95 backdrop-blur border-t border-carved flex flex-wrap gap-2">
    <button
      on:click={handleOptimize}
      disabled={$isOptimizing}
      class="inline-flex items-center justify-center rounded-md text-sm font-medium transition-colors disabled:pointer-events-none disabled:opacity-50 bg-primary text-primary-foreground hover:bg-primary/90 h-9 px-6 py-2 flex-1 min-w-[12rem]"
    >
      {#if $isOptimizing}
        <span class="mr-2 h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent"></span>
        Running Optimization...
      {:else}
        Optimize Gear
      {/if}
    </button>
    {#if $isOptimizing}
      <button
        type="button"
        on:click={handleCancel}
        class="inline-flex items-center justify-center rounded-md text-sm font-medium bg-blood text-vellum hover:bg-blood/90 h-9 px-4 transition-colors"
      >Cancel</button>
    {/if}
  </div>
</div>

<RaidSelectorModal
  bind:open={raidModalOpen}
  raids={$catalogRaidsStore}
  selections={$configStore.raid_selections ?? {}}
  maxLevel={characterLevel}
  ownedNames={$troveImportStore.ownedNames}
  on:close={() => (raidModalOpen = false)}
  on:apply={(e) => {
    $configStore.raid_selections = e.detail;
    raidModalOpen = false;
  }}
/>
