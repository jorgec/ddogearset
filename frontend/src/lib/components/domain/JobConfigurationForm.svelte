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
    SaveGearset,
  } from '../../../../wailsjs/go/main/App';
  import { withTimeout, solveTimeoutMs } from '$lib/services/rpc';
  import { appdb, main } from '../../../../wailsjs/go/models';
  import { onMount } from 'svelte';
  import Accordion from '$lib/components/ui/Accordion.svelte';
  import StatPriorityEditor from './StatPriorityEditor.svelte';
  import ArchetypeBuilder from './ArchetypeBuilder.svelte';
  import RaidSelectorModal from './RaidSelectorModal.svelte';
  import BaselineBonusesEditor from './BaselineBonusesEditor.svelte';
  import AdvancedTuningModal from './AdvancedTuningModal.svelte';
  import { normalizeRaidSelections, summarizeRaidSelections } from '$lib/data/raidSelections';
  import { weaponTypesForMartialStyle } from '$lib/data/archetypes';

  const ARMOR_CLASS_OPTIONS = ['Cloth', 'Light Armor', 'Medium Armor', 'Heavy Armor', 'Docent'];
  let raidModalOpen = false;
  let advancedModalOpen = false;
  let packSearch = '';
  let showArmorDetails = false;
  let showTemplates = false;
  let accountTab: 'packs' | 'trove' | 'banned' = 'packs';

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

  async function handleSaveConfig() {
    try {
      const resultToSave = $resultStore ?? main.ResultPayload.createFrom({ success: false, timeTaken: 0, gearSet: {} });
      const path = await SaveGearset($configStore, resultToSave);
      showToast('Configuration saved. Exported a copy to ' + path, 'success');
    } catch (e) {
      console.error(e);
      showToast('Failed to save configuration: ' + e, 'error');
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

  $: characterLevel = $configStore.max_level || 36;
  function defaultArtifactSlotsForLevel(lvl: number): number {
    if (lvl >= 33) return 5;
    if (lvl >= 29) return 3;
    if (lvl >= 20) return 1;
    return 0;
  }
  function updateCharacterLevel(e: Event) {
    const target = e.target as HTMLInputElement;
    const prevLevel = $configStore.max_level || 36;
    const nextLevel = parseInt(target.value) || 36;
    const prevDefault = defaultArtifactSlotsForLevel(prevLevel);
    const nextCap = defaultArtifactSlotsForLevel(nextLevel);
    const curSlots = $configStore.minor_artifact_filigree_slots ?? prevDefault;
    $configStore.max_level = nextLevel;
    if (curSlots === prevDefault || curSlots > nextCap) {
      $configStore.minor_artifact_filigree_slots = nextCap;
    }
  }

  $: maxArtifactSlotsForLevel = defaultArtifactSlotsForLevel(characterLevel);
  $: if (characterLevel < 20 && ($configStore.minor_artifact_filigree_slots ?? 0) !== 0) {
    $configStore.minor_artifact_filigree_slots = 0;
  } else if (characterLevel >= 20 && characterLevel < 29 && ($configStore.minor_artifact_filigree_slots ?? 0) > 1) {
    $configStore.minor_artifact_filigree_slots = 1;
  }
  $: if (characterLevel < 20 && ($configStore.weapon_filigree_slots ?? 10) !== 0) {
    $configStore.weapon_filigree_slots = 0;
  } else if (characterLevel >= 20 && ($configStore.weapon_filigree_slots ?? 0) === 0 && prevCharLevel < 20) {
    $configStore.weapon_filigree_slots = 10;
  }
  let prevCharLevel = 36;
  $: prevCharLevel = characterLevel;

  const CASTER_WEAPON_STYLES = [
    'Dual Caster',
    'Stick and Orb',
    'Stick and Shield',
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

  $: martialWeaponOptions = weaponTypesForMartialStyle(
    $configStore.build_type,
    $configStore.weapon_style,
    Boolean($configStore.swashbuckling)
  );
  $: if ($configStore.weapon_type && !martialWeaponOptions.includes($configStore.weapon_type)) {
    $configStore.weapon_type = '';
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

  $: lootRulesSummary = [
    $configStore.raid_item_limit === 0 ? 'No Raid' : `Up to ${$configStore.raid_item_limit ?? 2} Raid`,
    $configStore.exclude_rare_items ? 'Skip Rare' : null,
    ($configStore.excluded_packs?.length ?? 0) > 0 ? `${$configStore.excluded_packs!.length} Packs Off` : 'All Packs',
    $troveImportStore.ownedNames.length > 0 && ownedPrefMode !== 'all'
      ? (ownedPrefMode === 'only' ? 'Only Trove' : 'Prefer Trove')
      : null,
  ].filter(Boolean).join(' · ');
  $: armorDetailsActive =
    $configStore.max_asf !== undefined ||
    $configStore.min_max_dex !== undefined ||
    Boolean($configStore.require_centered) ||
    Boolean($configStore.weapon_damage_type) ||
    ($configStore.build_type === 'Caster' && !$configStore.caster_restrict_weapon_families);
  $: priorityCount = $configStore.stat_priorities?.length ?? 0;
  $: baselineSummary = ($configStore.baseline_bonuses?.length ?? 0) > 0
    ? `${$configStore.baseline_bonuses!.length} added`
    : 'Trance, Past Lives, Reaper';

  $: lastRunSeconds = $resultStore?.tierReport?.totalElapsedSeconds;
  $: hasUnprovenStage = ($resultStore?.tierReport?.stages ?? []).some((s) => !s.proven);
  $: advancedTuningCount =
    ($configStore.bonus_equivalence_rules?.length ?? 0) +
    Object.values($configStore.tier_slacks ?? {}).filter((v) => Number(v) > 0).length +
    Object.values($configStore.reserved_augment_slots ?? {}).filter((v) => Number(v) > 0).length +
    ($configStore.stat_priorities ?? []).filter(
      (p) => (p.tolerance ?? 0) > 0 || p.parity === 'even' || p.weight_unit === 'per_point'
    ).length +
    (($configStore.raid_augment_policy ?? 'auto') !== 'auto' ? 1 : 0) +
    (($configStore.rare_augment_policy ?? 'auto') !== 'auto' ? 1 : 0) +
    ($configStore.rare_item_limit !== undefined && $configStore.rare_item_limit !== null ? 1 : 0) +
    (Number($configStore.raid_item_penalty ?? 0) > 0 ? 1 : 0) +
    (($configStore.top_k ?? 1) > 1 ? 1 : 0) +
    ($configStore.compare_paradigms ? 1 : 0);

  let advancedInitialTab: 'tradeoffs' | 'ranges' | 'parity' | 'augments' | 'procs' | 'exclusions' | 'search' = 'tradeoffs';
  function openAdvanced(tab: typeof advancedInitialTab = 'tradeoffs') {
    advancedInitialTab = tab;
    advancedModalOpen = true;
  }
</script>

<div class="space-y-1">
  <!-- 1. Your Character — always visible, clean core inputs -->
  <div class="rounded-lg border border-carved bg-card/10 p-3 space-y-3">
    <div class="grid grid-cols-2 md:grid-cols-4 gap-3">
      <div class="space-y-1.5">
        <label class="text-xs font-medium text-steel" for="char-level">Character Level</label>
        <input id="char-level" type="number" value={characterLevel} on:input={updateCharacterLevel} class="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1.5 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2" />
      </div>

      <div class="space-y-1.5">
        <label class="text-xs font-medium text-steel" for="build-type">Role</label>
        <select id="build-type" bind:value={$configStore.build_type} class="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1.5 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2">
          <option value="Melee" class="bg-background text-foreground">Melee</option>
          <option value="Ranged" class="bg-background text-foreground">Ranged</option>
          <option value="Caster" class="bg-background text-foreground">Caster</option>
          <option value="Tank" class="bg-background text-foreground">Tank</option>
        </select>
      </div>

      <div class="space-y-1.5 col-span-2">
        <label class="text-xs font-medium text-steel" for="weapon-style">Fighting Style</label>
        <select id="weapon-style" bind:value={$configStore.weapon_style} class="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1.5 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2">
          {#each weaponStyles as style}
            <option value={style} class="bg-background text-foreground">{style}</option>
          {/each}
        </select>
      </div>
    </div>

    {#if $configStore.build_type !== 'Caster' && martialWeaponOptions.length > 0}
      <div class="flex flex-wrap items-center gap-3 pt-1">
        <div class="flex items-center gap-2">
          <label class="text-xs font-medium text-steel" for="weapon-type">Main-Hand Weapon:</label>
          <select id="weapon-type" bind:value={$configStore.weapon_type} class="h-8 rounded border border-input bg-obsidian px-2 text-xs">
            <option value="" class="bg-background text-foreground">Any ({$configStore.weapon_style})</option>
            {#each martialWeaponOptions as wt}
              <option value={wt} class="bg-background text-foreground">{wt}</option>
            {/each}
          </select>
        </div>
      </div>
    {/if}

    {#if $configStore.weapon_style === 'Single Weapon Fighting'}
      <div class="flex flex-wrap items-center gap-3 pt-1">
        <div class="flex items-center gap-2">
          <label class="text-xs font-medium text-steel" for="offhand-style">Offhand:</label>
          <select id="offhand-style" bind:value={$configStore.offhand_style} class="h-8 rounded border border-input bg-obsidian px-2 text-xs">
            <option value="Empty" class="bg-background text-foreground">Empty Hand</option>
            <option value="Orb" class="bg-background text-foreground">Orb</option>
            <option value="Buckler" class="bg-background text-foreground">Buckler</option>
            <option value="Shield" class="bg-background text-foreground">Shield</option>
            <option value="Runearm" class="bg-background text-foreground">Rune Arm</option>
          </select>
        </div>
        <label class="flex items-center space-x-2 text-xs cursor-pointer">
          <input type="checkbox" bind:checked={$configStore.swashbuckling} class="h-3.5 w-3.5 rounded border-input bg-transparent text-primary" />
          <span class="text-vellum">Swashbuckling (Buckler/Orb offhand)</span>
        </label>
      </div>
    {/if}

    <div class="flex flex-wrap items-center justify-between gap-2 pt-1">
      <div class="flex flex-wrap items-center gap-1.5">
        <span class="text-xs font-medium text-steel mr-1">Armor:</span>
        {#each ARMOR_CLASS_OPTIONS as armorClass}
          {@const active = ($configStore.armor_restrictions ?? []).includes(armorClass)}
          <button
            type="button"
            on:click={() => toggleArmorClass(armorClass)}
            class="px-2 py-1 rounded border text-xs transition-colors {active ? 'border-gold bg-gold/15 text-gold font-medium' : 'border-carved text-steel hover:text-vellum'}"
          >{armorClass.replace(' Armor', '')}</button>
        {/each}
      </div>

      {#if showRunearmControl}
        <label class="flex items-center space-x-2 text-xs cursor-pointer">
          <input
            type="checkbox"
            disabled={RUNEARM_LOCKED_STYLES.includes($configStore.weapon_style)}
            bind:checked={$configStore.runearm_use}
            class="h-4 w-4 rounded border-input bg-transparent text-primary"
          />
          <span class="font-medium text-vellum">Equip Rune Arm</span>
        </label>
      {/if}
    </div>

    <!-- Compact opt-in disclosures -->
    <div class="flex flex-wrap items-center gap-4 pt-1 border-t border-carved/50 text-xs">
      <button
        type="button"
        on:click={() => (showTemplates = !showTemplates)}
        class="text-gold hover:underline font-medium"
      >{showTemplates ? '▾ Hide Build Templates' : '▸ Quick-Start from a Build Template'}</button>
      <button
        type="button"
        on:click={() => (showArmorDetails = !showArmorDetails)}
        class="text-steel hover:text-vellum"
      >{showArmorDetails ? '▾ Hide Armor & Weapon Details' : '▸ Armor & Weapon Details'}{#if armorDetailsActive} <span class="text-gold">●</span>{/if}</button>
    </div>

    {#if showArmorDetails}
      <div class="rounded border border-carved bg-void/40 p-3 space-y-2.5">
        <div class="grid grid-cols-2 sm:grid-cols-4 gap-2">
          <div>
            <label class="text-[11px] text-steel block" for="max-asf">Max Spell Failure %</label>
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
            <label class="text-[11px] text-steel block" for="min-max-dex">Min Max Dex Bonus</label>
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
            <label class="flex items-center gap-1.5 text-xs cursor-pointer" title="Cloth armor only, no shields (Monk)">
              <input type="checkbox" bind:checked={$configStore.require_centered} class="h-3.5 w-3.5 rounded border-input text-gold" />
              <span class="text-vellum">Monk Centered</span>
            </label>
          </div>
          {#if $configStore.build_type === 'Melee'}
            <div>
              <label class="text-[11px] text-steel block" for="weapon-damage-type">Damage Type</label>
              <select id="weapon-damage-type" bind:value={$configStore.weapon_damage_type} class="flex h-8 w-full rounded border border-input bg-obsidian px-2 text-xs">
                <option value="" class="bg-background text-foreground">Any</option>
                <option value="Slashing" class="bg-background text-foreground">Slashing</option>
                <option value="Piercing" class="bg-background text-foreground">Piercing</option>
                <option value="Bludgeoning" class="bg-background text-foreground">Bludgeoning</option>
              </select>
            </div>
          {/if}
        </div>
        {#if $configStore.build_type === 'Caster'}
          <label class="flex items-center space-x-2 text-xs cursor-pointer">
            <input type="checkbox" bind:checked={$configStore.caster_restrict_weapon_families} class="h-4 w-4 rounded border-input bg-transparent text-primary" />
            <span class="text-vellum">Prefer craftable caster weapons (Dino Bone, Undying Age, Green Steel, Calamitous, Den of Vipers, Reliquary)</span>
          </label>
        {/if}
      </div>
    {/if}

    {#if showTemplates}
      <div class="rounded border border-gold/30 bg-void/40 p-3">
        <ArchetypeBuilder />
      </div>
    {/if}
  </div>

  <!-- 2. Stats You Want -->
  <Accordion title="Stats You Want" open={true} summary={`${priorityCount} stats`}>
    <StatPriorityEditor />
  </Accordion>

  <!-- 3. Loot & Gear Rules -->
  <Accordion title="Loot &amp; Gear Rules" persistKey="equipment-constraints" summary={lootRulesSummary}>
    <div class="space-y-4">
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
              class="flex h-9 w-20 rounded-md border border-input bg-transparent px-3 py-1.5 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
            />
            <button
              type="button"
              on:click={() => (raidModalOpen = true)}
              class="h-9 px-3 rounded-md border border-gold/40 bg-carved/60 text-xs font-medium text-vellum hover:border-gold hover:text-gold transition-colors"
            >Choose Specific Raids…</button>
          </div>
          <p class="text-[11px] text-steel leading-snug">
            {#if ($configStore.raid_item_limit ?? 2) === 0}
              {#if ($configStore.raid_augment_policy ?? 'auto') === 'allow'}
                <span class="text-gold">Fine-Tune override:</span> raid-ingredient augments are allowed.
              {:else}
                Also skips raid-ingredient augments (Soulforge, Dino Horn/Set, Lamordia Woeful, Ritual/Altar).
              {/if}
            {:else}
              Counts raid drops, raid-crafted gear (Ritual Table, Green Steel, Thunder-Forged, Schism, Perfected), and raid-ingredient augments (Soulforge, Lamordia Mementos).
            {/if}
            <button type="button" on:click={() => openAdvanced('exclusions')} class="text-gold hover:underline ml-1">Details…</button>
          </p>
        </div>

        <div class="space-y-2 flex flex-col justify-center">
          <label class="flex items-center space-x-2 text-sm cursor-pointer">
            <input type="checkbox" bind:checked={$configStore.exclude_rare_items} class="h-4 w-4 rounded border-input bg-transparent text-primary" />
            <span class="font-medium leading-none text-foreground">Skip Rare Drops &amp; Rare-Crafted Gear</span>
          </label>
          <p class="text-[10px] text-muted-foreground leading-snug">
            Skips rare loot-table drops, Catalyst/Nebula crafts, and rare Sun/Moon gems. Wilderness rare encounters, Raid Mementos, and gear you own are still allowed.
          </p>
          <label class="flex items-center space-x-2 text-xs cursor-pointer pt-1">
            <input type="checkbox" bind:checked={$configStore.exclude_gem_of_many_facets} class="h-4 w-4 rounded border-input bg-transparent text-primary" />
            <span class="text-vellum">Skip Gem of Many Facets</span>
          </label>
        </div>
      </div>

      <!-- Build Focus & Minor Artifact -->
      <div class="grid grid-cols-1 md:grid-cols-2 gap-3 pt-3 border-t border-carved/60">
        <div class="space-y-1.5">
          <label class="text-xs font-medium text-steel" for="gear-preference">Gear Focus</label>
          <select id="gear-preference" bind:value={$configStore.gear_preference} class="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1.5 text-sm ring-offset-background focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2">
            <option value="balanced" class="bg-background text-foreground">Balanced (default)</option>
            <option value="set_bonuses" class="bg-background text-foreground">Favor Named Set Bonuses</option>
            <option value="sun_moon_slots" class="bg-background text-foreground">Favor Sun/Moon Augment Slots</option>
            <option value="augment_flexibility" class="bg-background text-foreground">Leave Extra Open Augment Sockets</option>
          </select>
        </div>

        <div class="space-y-1.5">
          <span class="text-xs font-medium text-steel block">Minor Artifact</span>
          <div class="flex flex-wrap items-center gap-2">
            <select id="reserved-minor-artifact" bind:value={$configStore.reserved_minor_artifact_slot} class="h-9 flex-1 min-w-[7rem] rounded-md border border-input bg-transparent px-2 text-xs">
              <option value="" class="bg-background text-foreground">Any Slot</option>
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
            <label class="flex items-center gap-1 text-xs text-steel" title={characterLevel < 20 ? 'Filigrees are only available starting at Level 20' : characterLevel < 29 ? 'Epic Voice of the Master (ML 20–28) has 1 filigree slot' : 'Sentient filigree slots on Minor Artifact'}>
              <span>Artifact Filigrees:</span>
              <input id="minor-artifact-slots" type="number" min="0" max={maxArtifactSlotsForLevel} disabled={characterLevel < 20} bind:value={$configStore.minor_artifact_filigree_slots} class="h-9 w-14 rounded-md border border-input bg-transparent px-2 text-xs text-vellum disabled:opacity-40" />
            </label>
            <label class="flex items-center gap-1 text-xs text-steel" title={characterLevel < 20 ? 'Sentient Weapons are only available starting at Level 20' : 'Sentient filigree slots on Weapon (max 10)'}>
              <span>Weapon Filigrees:</span>
              <input id="weapon-filigree-slots" type="number" min="0" max="10" disabled={characterLevel < 20} bind:value={$configStore.weapon_filigree_slots} class="h-9 w-14 rounded-md border border-input bg-transparent px-2 text-xs text-vellum disabled:opacity-40" />
            </label>
            <label class="flex items-center gap-1.5 text-xs cursor-pointer">
              <input type="checkbox" bind:checked={$configStore.is_dino_artifact} class="h-4 w-4 rounded border-input text-primary" />
              <span class="text-vellum">Dino Bone</span>
            </label>
          </div>
        </div>
      </div>

      <!-- My Account & Inventory sub-tabs -->
      <div class="pt-3 border-t border-carved/60 space-y-3">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="text-xs font-semibold text-vellum">My Account &amp; Inventory</span>
          <div class="inline-flex rounded border border-carved bg-void p-0.5 text-[11px]">
            <button
              type="button"
              on:click={() => (accountTab = 'packs')}
              class="px-2.5 py-1 rounded transition-colors {accountTab === 'packs' ? 'bg-carved text-gold font-medium' : 'text-steel hover:text-vellum'}"
            >Adventure Packs ({($configStore.excluded_packs?.length ?? 0) === 0 ? 'All' : `${$configStore.excluded_packs!.length} off`})</button>
            <button
              type="button"
              on:click={() => (accountTab = 'trove')}
              class="px-2.5 py-1 rounded transition-colors {accountTab === 'trove' ? 'bg-carved text-gold font-medium' : 'text-steel hover:text-vellum'}"
            >Trove Inventory ({$troveImportStore.ownedNames.length})</button>
            <button
              type="button"
              on:click={() => (accountTab = 'banned')}
              class="px-2.5 py-1 rounded transition-colors {accountTab === 'banned' ? 'bg-carved text-gold font-medium' : 'text-steel hover:text-vellum'}"
            >Banned Items ({$configStore.excluded_items?.length ?? 0})</button>
          </div>
        </div>

        {#if accountTab === 'packs'}
          <div class="space-y-2">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="inline-flex rounded border border-carved bg-void p-0.5 text-[11px]">
                <button
                  type="button"
                  on:click={() => setOwnershipMode('all_except')}
                  class="px-2.5 py-1 rounded transition-colors {$ownedPacksStore.mode !== 'only_owned' ? 'bg-carved text-gold font-medium' : 'text-steel hover:text-vellum'}"
                >Allow all (uncheck unowned)</button>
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
            <div class="max-h-48 overflow-y-auto grid grid-cols-1 md:grid-cols-2 gap-1.5 pr-1">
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
        {:else if accountTab === 'trove'}
          <div class="space-y-3">
            <p class="text-[11px] text-muted-foreground">
              Import a Trove CSV export to use only gear you already own (or prefer owned gear when stats are close).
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
              <div class="space-y-1.5" class:opacity-50={$troveImportStore.ownedNames.length === 0}>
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
                  <div class="flex items-center gap-2 text-[11px]">
                    <span class="text-steel">Preference strength:</span>
                    <div class="inline-flex rounded border border-carved bg-void p-0.5">
                      {#each [['Slight', 0.2], ['Moderate', 0.5], ['Strong', 0.9]] as [lbl, val]}
                        <button
                          type="button"
                          on:click={() => ($configStore.unowned_item_penalty = Number(val))}
                          class="px-2 py-0.5 rounded {Math.abs(($configStore.unowned_item_penalty ?? 0.5) - Number(val)) < 0.15 ? 'bg-carved text-gold font-medium' : 'text-steel'}"
                        >{lbl}</button>
                      {/each}
                    </div>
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
        {:else}
          <div class="space-y-2">
            <div class="flex items-center justify-between gap-2">
              <span class="text-[11px] text-muted-foreground">
                Use the exclude button (⊘) on any item in Gear Sockets, Search, or Item Details to ban it here.
              </span>
              {#if ($configStore.excluded_items?.length ?? 0) > 0}
                <button
                  type="button"
                  on:click={() => { $configStore.excluded_items = []; }}
                  class="text-[11px] text-steel hover:text-crimson transition-colors shrink-0"
                >Clear all</button>
              {/if}
            </div>
            {#if ($configStore.excluded_items?.length ?? 0) > 0}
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
        {/if}
      </div>
    </div>
  </Accordion>

  <!-- 4. Non-Gear Bonuses -->
  <Accordion title="Non-Gear Bonuses (Optional)" persistKey="baseline-bonuses" summary={baselineSummary}>
    <BaselineBonusesEditor
      bonuses={$configStore.baseline_bonuses ?? []}
      onchange={(next) => { $configStore.baseline_bonuses = next; }}
    />
  </Accordion>

  <!-- Actions -->
  <div class="sticky bottom-0 -mx-3 px-3 py-3 bg-obsidian/95 backdrop-blur border-t border-carved space-y-1.5">
    <div class="flex flex-wrap items-center gap-2">
      <button
        type="button"
        on:click={() => openAdvanced('tradeoffs')}
        class="inline-flex items-center justify-center rounded-md text-xs font-medium border px-3 h-9 transition-colors {advancedTuningCount > 0 ? 'border-gold text-gold bg-gold/10 hover:bg-gold/20' : 'border-carved text-steel hover:text-vellum hover:border-primary'}"
        title="Stat trade-offs, close-enough bonuses, even ability scores, crafting/augments, raid/rare rules, and search speed"
      >
        Fine-Tune &amp; Search…{#if advancedTuningCount > 0} ({advancedTuningCount}){/if}
      </button>
      <button
        type="button"
        on:click={handleSaveConfig}
        disabled={$isOptimizing}
        title="Save the current configuration (even without a solved gearset)"
        class="inline-flex items-center justify-center rounded-md text-xs font-medium border border-gold/40 bg-gold/10 text-gold hover:bg-gold/20 h-9 px-3 transition-colors disabled:opacity-50"
      >
        Save Config
      </button>
      <button
        on:click={handleOptimize}
        disabled={$isOptimizing}
        class="inline-flex items-center justify-center rounded-md text-sm font-medium transition-colors disabled:pointer-events-none disabled:opacity-50 bg-primary text-primary-foreground hover:bg-primary/90 h-9 px-6 py-2 flex-1 min-w-[12rem]"
      >
        {#if $isOptimizing}
          <span class="mr-2 h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent"></span>
          Finding Best Gearset...
        {:else}
          Find Best Gearset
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
    {#if lastRunSeconds !== undefined}
      <p class="text-[10px] {hasUnprovenStage ? 'text-gold' : 'text-steel'}">
        Last search: {lastRunSeconds.toFixed(1)}s of {$configStore.max_search_time}s budget{hasUnprovenStage ? ' — finished at time limit (results are still strong; increase search time in Fine-Tune if needed).' : '.'}
      </p>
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

<AdvancedTuningModal
  bind:open={advancedModalOpen}
  initialTab={advancedInitialTab}
  priorities={$configStore.stat_priorities ?? []}
  bonusEquivalenceRules={$configStore.bonus_equivalence_rules ?? []}
  tierSlacks={$configStore.tier_slacks ?? {}}
  reservedAugmentSlots={$configStore.reserved_augment_slots ?? {}}
  gearPreference={$configStore.gear_preference ?? 'balanced'}
  enableCrossSlotRepack={$configStore.enable_cross_slot_aug_repack ?? true}
  maximizeColorlessFirst={Boolean($configStore.maximize_colorless_first)}
  enableSetAugments={$configStore.enable_set_augments ?? true}
  enableInlineAugments={$configStore.enable_inline_augments ?? true}
  preventAugmentMLBump={Boolean($configStore.prevent_augment_ml_bump)}
  raidItemLimit={$configStore.raid_item_limit ?? 2}
  raidItemPenalty={Number($configStore.raid_item_penalty ?? 0)}
  excludeRareItems={Boolean($configStore.exclude_rare_items)}
  rareItemLimit={$configStore.rare_item_limit}
  raidAugmentPolicy={$configStore.raid_augment_policy ?? 'auto'}
  rareAugmentPolicy={$configStore.rare_augment_policy ?? 'auto'}
  maxSearchTime={$configStore.max_search_time || 60}
  topK={$configStore.top_k ?? 1}
  compareParadigms={Boolean($configStore.compare_paradigms)}
  on:close={() => (advancedModalOpen = false)}
  on:apply={(e) => {
    $configStore.stat_priorities = e.detail.priorities;
    $configStore.bonus_equivalence_rules = e.detail.bonusEquivalenceRules;
    $configStore.tier_slacks = e.detail.tierSlacks;
    $configStore.reserved_augment_slots = e.detail.reservedAugmentSlots;
    $configStore.gear_preference = e.detail.gearPreference;
    $configStore.enable_cross_slot_aug_repack = e.detail.enableCrossSlotRepack;
    $configStore.maximize_colorless_first = e.detail.maximizeColorlessFirst;
    $configStore.enable_set_augments = e.detail.enableSetAugments;
    $configStore.enable_inline_augments = e.detail.enableInlineAugments;
    $configStore.prevent_augment_ml_bump = e.detail.preventAugmentMLBump;
    $configStore.raid_item_penalty = e.detail.raidItemPenalty;
    $configStore.rare_item_limit = e.detail.rareItemLimit;
    $configStore.raid_augment_policy = e.detail.raidAugmentPolicy;
    $configStore.rare_augment_policy = e.detail.rareAugmentPolicy;
    $configStore.max_search_time = e.detail.maxSearchTime;
    $configStore.top_k = e.detail.topK;
    $configStore.compare_paradigms = e.detail.compareParadigms;
    advancedModalOpen = false;
  }}
/>
