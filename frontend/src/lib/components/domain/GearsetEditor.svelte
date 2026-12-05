<script lang="ts">
  import { resultStore, configStore, isOptimizing, hydrateConfigFromSlots, showToast,
           troveImportStore, defaultConfig, pickerSlot, alternativesSlotStore,
           hydratedSlots, hydratedFiligreeBuckets,
           isSlotExplicitlyLocked, toggleSlotLock, toggleExcludedItem, isItemExcluded,
           catalogPacksStore, ownedPacksStore, computeExcludedPacks } from '$lib/store';
  import { GetAvailableItems, GetItemDetails, RecalculateGearset } from '../../../../wailsjs/go/main/App';
  import { buildRecalculationRequest } from '$lib/services/recalculate';
  import type { models, main } from '../../../../wailsjs/go/models';
  import ItemDetail from './ItemDetail.svelte';
  import SlotAlternatives from './SlotAlternatives.svelte';
  import FiligreeEditor from './FiligreeEditor.svelte';
  import { rarityClass, isWeapon2Locked } from '$lib/harness';

  let editorTab: 'gear' | 'filigrees' = 'gear';

  const baseSlots = ['Helmet', 'Necklace', 'Trinket', 'Cloak', 'Belt', 'Ring_1', 'Ring_2', 'Gloves', 'Boots', 'Bracers', 'Armor', 'Goggles', 'Weapon1', 'Weapon2'];

  $: alternativesSlot = $alternativesSlotStore;

  let selectedSlot: string | null = null;
  let availableItems: models.XMLItem[] = [];
  let isFetchingItems = false;
  let searchQuery = "";
  let searchTimeout: any;

  let selectedItemDetails: models.XMLItem | null = null;
  
  $: if (!$resultStore) {
      $resultStore = { success: true, timeTaken: 0, gearSet: {}, realizedStats: {}, activeSets: [], filigrees: {} } as unknown as main.ResultPayload;
  }
  $: if ($resultStore && !$resultStore.gearSet) {
      $resultStore.gearSet = {};
  }

  // Auto-hydrate pre_equipped/pre_filled_augments/pre_filled_filigrees whenever a new
  // solved/loaded gearset's per-slot detail becomes available (Auto Solver run or
  // .ddogearset file load), so items placed here show their augments/filigrees
  // immediately instead of only after clicking "Calculate Stats". Only fills gaps —
  // never overwrites anything already manually edited (see hydrateConfigFromSlots).
  let hydratedSlotsRef: Record<string, any> | undefined = undefined;
  $: if ($resultStore?.slots && $resultStore.slots !== hydratedSlotsRef) {
      hydratedSlotsRef = $resultStore.slots;
      const before = new Set(Object.keys($configStore.pre_equipped));
      const beforeWeaponEmpty = !($configStore.pre_filled_filigrees?.weapon || []).some(Boolean);
      const beforeArtifactEmpty = !($configStore.pre_filled_filigrees?.artifact || []).some(Boolean);
      const hydrated = hydrateConfigFromSlots($configStore, $resultStore.slots);
      if (hydrated) {
          $configStore.pre_equipped = hydrated.pre_equipped;
          $configStore.pre_filled_augments = hydrated.pre_filled_augments;
          $configStore.pre_filled_filigrees = hydrated.pre_filled_filigrees;
          const next = new Set($hydratedSlots);
          for (const slot of Object.keys(hydrated.pre_equipped)) {
              if (!before.has(slot)) next.add(slot);
          }
          $hydratedSlots = next;
          const nextBuckets = new Set($hydratedFiligreeBuckets);
          if (beforeWeaponEmpty && (hydrated.pre_filled_filigrees.weapon || []).some(Boolean)) {
              nextBuckets.add('weapon');
          }
          if (beforeArtifactEmpty && (hydrated.pre_filled_filigrees.artifact || []).some(Boolean)) {
              nextBuckets.add('artifact');
          }
          $hydratedFiligreeBuckets = nextBuckets;
      }
  }

  async function handleSlotClick(slot: string) {
      selectedSlot = slot;
      searchQuery = ""; // reset search on new slot click
      await fetchItems(slot, "");
  }

  // Phase 12 — respond to the shared pickerSlot store so the HarnessBoard can
  // open this component's picker modal.
  $: if ($pickerSlot) {
      const slot = $pickerSlot;
      $pickerSlot = null;
      const itemName = $resultStore?.gearSet?.[slot];
      if (itemName) {
          handleItemClick(slot, itemName as string);
      } else {
          handleSlotClick(slot);
      }
  }
  
  async function fetchItems(slot: string, query: string) {
      isFetchingItems = true;
      const maxLvl = $configStore.max_level || 36;
      
      try {
          const res = await GetAvailableItems(slot, maxLvl, query);
          // Minor artifact enforcement
          const currentArtifacts = Object.values($resultStore?.gearSet ?? {}).filter(iName => {
              // we don't have isMinor readily available without fetching details, but assuming we can check if it's already an artifact.
              // For simplicity, we just show all items and enforce on select.
              return false; // To fully enforce, we'd need item details of all equipped.
          });
          availableItems = res || [];
      } catch(e) {
          console.error(e);
      } finally {
          isFetchingItems = false;
      }
  }

  function handleSearchInput() {
      clearTimeout(searchTimeout);
      searchTimeout = setTimeout(() => {
          if (selectedSlot) {
              fetchItems(selectedSlot, searchQuery);
          }
      }, 300);
  }

  async function handleItemClick(slot: string, itemName: string) {
      selectedSlot = slot;
      availableItems = [];
      try {
          selectedItemDetails = await GetItemDetails(itemName);
      } catch(e) {
          console.error(e);
      }
  }

  async function assignMinorArtifact(item: models.XMLItem) {
      if (!selectedSlot) return;
      const baseSlot = selectedSlot.replace('_1', '').replace('_2', '');
      $configStore.reserved_minor_artifact_slot = baseSlot;
      $configStore.is_dino_artifact = item.Name.toLowerCase().includes('dinosaur');
      
      for (const [slot, name] of Object.entries($resultStore?.gearSet ?? {})) {
          if (slot !== selectedSlot && name) {
              try {
                  const details = await GetItemDetails(name as string);
                  if (details && details.MinorArtifact !== undefined && details.MinorArtifact !== null) {
                      clearSlot(slot);
                  }
              } catch (e) {
                  console.error(e);
              }
          }
      }
  }

  async function handleMinorArtifactToggle(checked: boolean) {
      if (!selectedItemDetails || !selectedSlot) return;
      if (checked) {
          selectedItemDetails.MinorArtifact = "";
          await assignMinorArtifact(selectedItemDetails);
      } else {
          selectedItemDetails.MinorArtifact = undefined as any;
          const baseSlot = selectedSlot.replace('_1', '').replace('_2', '');
          if ($configStore.reserved_minor_artifact_slot === baseSlot) {
              $configStore.reserved_minor_artifact_slot = "";
          }
      }
  }

  async function selectItem(item: models.XMLItem) {
      if (!selectedSlot) return;
      
      const isMinor = item.MinorArtifact !== undefined && item.MinorArtifact !== null;
      if (isMinor) {
          await assignMinorArtifact(item);
      }

      if (!$resultStore) {
          $resultStore = { success: true, timeTaken: 0, gearSet: {} } as any;
      }
      const nextGear = { ...($resultStore?.gearSet ?? {}), [selectedSlot]: item.Name };
      $configStore.pre_equipped[selectedSlot] = item.Name;
      // Also clear existing augments for this slot if item changes
      if ($configStore.pre_filled_augments[selectedSlot]) {
          delete $configStore.pre_filled_augments[selectedSlot];
      }
      if ($hydratedSlots.has(selectedSlot)) {
          const next = new Set($hydratedSlots);
          next.delete(selectedSlot);
          $hydratedSlots = next;
      }
      $resultStore = { ...$resultStore!, gearSet: nextGear } as any;
      $configStore.pre_equipped = {...$configStore.pre_equipped};
      $configStore.pre_filled_augments = {...$configStore.pre_filled_augments};
      selectedItemDetails = item;
      availableItems = []; // Close dropdown
  }

  function clearSlot(slot: string) {
      if ($resultStore?.gearSet) {
          const nextGear = { ...$resultStore.gearSet };
          delete nextGear[slot];
          $resultStore = { ...$resultStore, gearSet: nextGear } as any;
      }
      delete $configStore.pre_equipped[slot];
      if ($configStore.pre_filled_augments[slot]) {
          delete $configStore.pre_filled_augments[slot];
      }
      if ($hydratedSlots.has(slot)) {
          const next = new Set($hydratedSlots);
          next.delete(slot);
          $hydratedSlots = next;
      }
      $configStore.pre_equipped = {...$configStore.pre_equipped};
      $configStore.pre_filled_augments = {...$configStore.pre_filled_augments};
      if (selectedSlot === slot) {
          selectedItemDetails = null;
      }
  }
  
  // --- Check Inventory ------------------------------------------------------
  // Matches owned items case-insensitively to align with Python & Go.
  $: inventoryLoaded = ($troveImportStore.ownedNames?.length ?? 0) > 0;

  $: ownedNameSet = new Set(($troveImportStore.ownedNames ?? []).map(n => n.trim().toLowerCase()));
  $: ownedItemsMap = new Map(($troveImportStore.items ?? []).map(i => [i.name.trim().toLowerCase(), i]));

  $: ownership = buildOwnership(baseSlots, $resultStore?.gearSet, ownedNameSet, inventoryLoaded);

  function buildOwnership(
      slots: string[],
      gearSet: Record<string, string> | undefined,
      owned: Set<string>,
      loaded: boolean,
  ): Map<string, 'owned' | 'missing'> {
      const map = new Map<string, 'owned' | 'missing'>();
      if (!loaded) return map;
      for (const slot of slots) {
          const name = gearSet?.[slot];
          if (!name) continue;
          map.set(slot, owned.has(name.trim().toLowerCase()) ? 'owned' : 'missing');
      }
      return map;
  }

  function checkInventory() {
      if (!inventoryLoaded) return;
      const equipped = baseSlots
          .map((slot) => $resultStore?.gearSet?.[slot])
          .filter((n): n is string => !!n);
      const owned = equipped.filter((n) => ownedNameSet.has(n.trim().toLowerCase())).length;
      showToast(
          `${owned} of ${equipped.length} equipped item(s) are in ${$troveImportStore.fileName || 'your inventory'}.`,
          owned === equipped.length ? 'success' : 'info'
      );
  }

  // --- New ------------------------------------------------------------------
  //
  // Resets the BUILD: parameters, gear, and the last result. Deliberately does
  // NOT unload the Trove inventory — that is a file the user loaded, not part
  // of the build, and making them re-import it to start a second gearset would
  // be its own annoyance.
  //
  // Confirmed first, because it discards work that is only recoverable if it
  // happened to be saved.
  // Asks with an action toast, not window.confirm — Wails' webview never shows
  // the latter and returns false, which would make this button silently do
  // nothing (exactly what happened to Delete).
  function startNew() {
      const hasWork = Object.keys($configStore.pre_equipped ?? {}).length > 0 ||
                      ($configStore.stat_priorities?.length ?? 0) > 0;
      if (!hasWork) {
          resetToNewBuild();
          return;
      }
      showToast(
          'Start a new build? This clears your priorities, settings and equipped ' +
          'gear. Anything you have saved stays in the database.',
          'info',
          [{ label: 'Start New', onClick: resetToNewBuild }]
      );
  }

  function resetToNewBuild() {
      const nextCfg = defaultConfig();
      nextCfg.excluded_packs = computeExcludedPacks($catalogPacksStore, $ownedPacksStore);
      $configStore = nextCfg;
      $resultStore = null as unknown as main.ResultPayload;
      $hydratedSlots = new Set();
      $hydratedFiligreeBuckets = new Set();
      selectedItemDetails = null;
      selectedSlot = null;
      availableItems = [];
      $alternativesSlotStore = null;
      showToast('Started a new build.', 'success');
  }

  // Clears the GEARSET only — never the parameters.
  //
  // Priorities, build type, level cap, armour restriction and the rest survive,
  // because the common use is "keep what I am solving for, let the solver fill
  // the slots again". Wiping those too is what New is for, and conflating the
  // two would make the safer button the destructive one.
  // Clears the gearset (solved + equipped slots/augments/filigrees) — keeps build configuration intact.
  function clearAll() {
      $resultStore = null;
      $configStore.pre_equipped = {};
      $configStore.pre_filled_augments = {};
      $configStore.pre_filled_filigrees = { weapon: [], artifact: [] };
      $hydratedSlots = new Set();
      $hydratedFiligreeBuckets = new Set();
      selectedItemDetails = null;
      selectedSlot = null;
      availableItems = [];
  }

  async function calculateGearSet() {
      $isOptimizing = true;
      try {
          // Non-destructive/read-only recompute: fill in pre_equipped/
          // pre_filled_augments/pre_filled_filigrees from the last known
          // solved/loaded gearset for anything not already manually edited
          // this session. See docs/ENGINEERING.md "Known Issues".
          const before = new Set(Object.keys($configStore.pre_equipped));
          const beforeWeaponEmpty = !($configStore.pre_filled_filigrees?.weapon || []).some(Boolean);
          const beforeArtifactEmpty = !($configStore.pre_filled_filigrees?.artifact || []).some(Boolean);
          const hydrated = hydrateConfigFromSlots($configStore, $resultStore?.slots);
          if (hydrated) {
              $configStore.pre_equipped = hydrated.pre_equipped;
              $configStore.pre_filled_augments = hydrated.pre_filled_augments;
              $configStore.pre_filled_filigrees = hydrated.pre_filled_filigrees;
              const next = new Set($hydratedSlots);
              for (const slot of Object.keys(hydrated.pre_equipped)) {
                  if (!before.has(slot)) next.add(slot);
              }
              $hydratedSlots = next;
              const nextBuckets = new Set($hydratedFiligreeBuckets);
              if (beforeWeaponEmpty && (hydrated.pre_filled_filigrees.weapon || []).some(Boolean)) {
                  nextBuckets.add('weapon');
              }
              if (beforeArtifactEmpty && (hydrated.pre_filled_filigrees.artifact || []).some(Boolean)) {
                  nextBuckets.add('artifact');
              }
              $hydratedFiligreeBuckets = nextBuckets;
          }
          const res = await RecalculateGearset(buildRecalculationRequest($configStore));
          if (res && res.success) {
              $resultStore = res;
              showToast('Stats recalculated.', 'success');
          } else {
              showToast(res?.errorMessage || 'Calculation failed.', 'error');
          }
      } catch (e) {
          console.error(e);
          showToast('Calculation failed: ' + e, 'error');
      } finally {
          $isOptimizing = false;
      }
  }

  // --- Redesign helpers (docs/DASHBOARD_REDESIGN_SPEC.md) ------------------

  // §6 — the picker/detail is a focus-stealing modal now rather than a side
  // pane: this panel lives in a 25%-wide column that cannot host both. Gated
  // on there actually being something to show, so clearing a slot (which
  // leaves `selectedSlot` set) can't pop an empty dialog.
  $: modalOpen = selectedSlot !== null
      && (selectedItemDetails !== null || availableItems.length > 0 || searchQuery !== "" || isFetchingItems);

  function closeModal() {
      selectedSlot = null;
      availableItems = [];
      searchQuery = "";
      selectedItemDetails = null;
  }

  $: weapon2Locked = isWeapon2Locked($configStore);

  const SLOT_ICON: Record<string, string> = {
      Helmet: 'M4 13a8 8 0 0116 0v4H4z',
      Necklace: 'M7 4a5 5 0 0010 0M12 9v3m0 0a2.5 2.5 0 100 5 2.5 2.5 0 000-5z',
      Trinket: 'M12 3l2.4 5.6L20 11l-5.6 2.4L12 19l-2.4-5.6L4 11l5.6-2.4z',
      Cloak: 'M8 3l4 4 4-4 4 6-3 12H7L4 9z',
      Belt: 'M3 10h18v4H3zM10 9v6h4V9z',
      Ring_1: 'M12 9a4.5 4.5 0 100 9 4.5 4.5 0 000-9zM10 6.5L12 3l2 3.5',
      Ring_2: 'M12 9a4.5 4.5 0 100 9 4.5 4.5 0 000-9zM10 6.5L12 3l2 3.5',
      Gloves: 'M7 12V6.5a1.5 1.5 0 013 0V11m0-4.5a1.5 1.5 0 013 0V11m0-3a1.5 1.5 0 013 0v6a5 5 0 01-5 5h-2a4 4 0 01-4-4v-3',
      Boots: 'M8 3v9c0 3 1 5 4 5h6v-3l-4-2V3z',
      Bracers: 'M6 5h12l-2 6 2 8H8l2-8z',
      Armor: 'M12 3l8 3v6c0 5-4 8-8 9-4-1-8-4-8-9V6z',
      Goggles: 'M3 10h18v3a3 3 0 01-3 3h-1a3 3 0 01-3-3h-4a3 3 0 01-3 3H6a3 3 0 01-3-3z',
      Weapon1: 'M14 3l7 7-9 9-3-3 2-2-2-2 2-2-2-2z',
      Weapon2: 'M14 3l7 7-9 9-3-3 2-2-2-2 2-2-2-2z',
  };
</script>

<div class="panel h-full flex flex-col min-h-0">
  <!-- Panel header -->
  <div class="px-3 pt-3 pb-2 shrink-0">
    <div class="flex items-baseline justify-between gap-2">
      <div class="flex items-center gap-1">
        <button
          type="button"
          on:click={() => (editorTab = 'gear')}
          class="belt-stud px-2.5 py-1 text-xs {editorTab === 'gear' ? 'belt-stud-active' : ''}"
        >Gear</button>
        <button
          type="button"
          on:click={() => (editorTab = 'filigrees')}
          class="belt-stud px-2.5 py-1 text-xs {editorTab === 'filigrees' ? 'belt-stud-active' : ''}"
        >Filigrees</button>
      </div>
      <div class="flex items-center gap-1.5">
        <button
          on:click={calculateGearSet}
          disabled={$isOptimizing}
          class="px-2 py-1 text-[11px] rounded bg-carved text-vellum hover:bg-carved/70 hover:shadow-press border border-carved transition-all disabled:opacity-50 flex items-center gap-1"
          title="Recalculate stats from the currently socketed gear"
        >
          {#if $isOptimizing}
            <span class="h-2.5 w-2.5 animate-spin rounded-full border-2 border-current border-t-transparent"></span>
          {/if}
          Calculate
        </button>
        <button
          on:click={checkInventory}
          disabled={$isOptimizing || !inventoryLoaded}
          class="px-2 py-1 text-[11px] rounded bg-carved text-vellum hover:bg-carved/70 hover:shadow-press border border-carved transition-all disabled:opacity-40"
          title={inventoryLoaded
            ? 'Count how many socketed items are in your loaded Trove inventory'
            : 'Load a Trove inventory CSV first'}
        >Check Inventory</button>
        <button
          on:click={clearAll}
          disabled={$isOptimizing}
          class="px-2 py-1 text-[11px] rounded text-steel hover:text-crimson hover:bg-carved transition-colors border border-transparent hover:border-carved disabled:opacity-50"
          title="Clear solved gearset — your configuration and manually locked items are kept"
        >Clear</button>
        <button
          on:click={startNew}
          disabled={$isOptimizing}
          class="px-2 py-1 text-[11px] rounded text-steel hover:text-vellum hover:bg-carved transition-colors border border-transparent hover:border-carved disabled:opacity-50"
          title="Start a new build — clears priorities, settings and gear"
        >New</button>
      </div>
    </div>
    <div class="gold-rule mt-2"></div>
  </div>

  <!-- §4.2 — slots presented as physical sockets waiting to be filled.
       Both tabs stay mounted; only visibility toggles, matching the
       drawer/readout convention elsewhere so switching tabs never discards
       an in-flight filigree search or the socket list's scroll position. -->
  <div class:hidden={editorTab !== 'gear'} class="flex-1 min-h-0 overflow-y-auto px-2 pb-3 space-y-1.5">
    {#each baseSlots as slot}
      {@const itemName = $resultStore?.gearSet?.[slot]}
      {@const detail = $resultStore?.slots?.[slot]}
      {@const ml = detail?.item?.ml ?? 0}
      {@const owned = ownership.get(slot) ?? null}
      <div class="group relative flex items-center gap-2 px-2 py-1.5 transition-colors
                  {itemName ? 'socket-filled' : 'socket'}
                  {selectedSlot === slot ? 'ring-1 ring-gold/60' : ''}">
        <!-- item-type glyph -->
        <svg class="h-4 w-4 shrink-0 {itemName ? 'text-gold/80' : 'text-carved'}"
             viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5"
             stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d={SLOT_ICON[slot] ?? 'M12 3l9 9-9 9-9-9z'} />
        </svg>

        <div class="min-w-0 flex-1">
          <div class="text-[10px] uppercase tracking-wider text-steel/70 leading-none flex items-center gap-1.5">
            {#if owned}
              <span class="h-2 w-2 rounded-full shrink-0 {owned === 'owned' ? 'bg-emerald-400' : 'bg-blood'}"
                    title={owned === 'owned'
                      ? 'In your loaded Trove inventory'
                      : 'NOT in your loaded Trove inventory'}></span>
            {/if}
            <span>{slot.replace('_1', ' 1').replace('_2', ' 2')}</span>
          </div>
          {#if itemName}
            <button
              class="mt-0.5 block w-full text-left text-xs font-medium truncate hover:underline {rarityClass(itemName, ml)}"
              on:click={() => handleItemClick(slot, itemName)}
              title={itemName}
            >{itemName}</button>
            {#if owned === 'owned' && ownedItemsMap.has(itemName.trim().toLowerCase())}
              {@const troveInfo = ownedItemsMap.get(itemName.trim().toLowerCase())}
              {#if troveInfo?.character || troveInfo?.location}
                <div class="mt-0.5 text-[10px] text-steel/60 truncate" title={troveInfo.character ? `${troveInfo.character} (${troveInfo.location})` : troveInfo.location}>
                  {troveInfo.character ? `${troveInfo.character} (${troveInfo.location})` : troveInfo.location}
                </div>
              {/if}
            {/if}
          {:else}
            <button
              class="mt-0.5 block w-full text-left text-xs italic text-steel/50 hover:text-gold transition-colors"
              on:click={() => handleSlotClick(slot)}
            >{slot.startsWith('Weapon') ? 'Engrave Relic' : 'Socket Empty'}</button>
          {/if}
        </div>

        <!-- actions: lock/unlock, alternatives, exclude, clear -->
        <div class="flex items-center gap-0.5 shrink-0">
          {#if itemName}
            {@const pinnedLocked = isSlotExplicitlyLocked(slot, $configStore.pre_equipped, $hydratedSlots, $resultStore?.gearSet)}
            <button
              type="button"
              on:click={() => toggleSlotLock(slot, itemName)}
              class="p-1 rounded transition-colors
                     {pinnedLocked
                       ? 'text-gold hover:bg-carved'
                       : 'text-steel/60 opacity-0 group-hover:opacity-100 focus-within:opacity-100 hover:text-gold hover:bg-carved'}"
              title={pinnedLocked ? 'Locked for next solve — click to unlock' : 'Suggested — click to lock into next solve'}
              aria-label={pinnedLocked ? `Unlock ${slot}` : `Lock ${slot}`}
            >
              {#if pinnedLocked}
                <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
                     stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="11" width="18" height="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></svg>
              {:else}
                <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
                     stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="11" width="18" height="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 9.9-1"/></svg>
              {/if}
            </button>
          {/if}
          <div class="flex items-center gap-0.5 opacity-0 group-hover:opacity-100 focus-within:opacity-100 transition-opacity">
            <button on:click={() => $alternativesSlotStore = slot}
                    disabled={slot === 'Weapon2' && weapon2Locked}
                    class="p-1 rounded text-steel hover:text-gold hover:bg-carved transition-colors disabled:opacity-30 disabled:cursor-not-allowed"
                    title={slot === 'Weapon2' && weapon2Locked ? 'Weapon2 is locked by the current weapon style' : 'Find alternatives for this slot'}>
              <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
                   stroke-linecap="round" stroke-linejoin="round"><path d="m16 3 4 4-4 4"/><path d="M20 7H4"/><path d="m8 21-4-4 4-4"/><path d="M4 17h16"/></svg>
            </button>
            {#if itemName}
              {@const excluded = isItemExcluded($configStore.excluded_items, itemName)}
              <button
                type="button"
                on:click={() => {
                  const nowExcluded = toggleExcludedItem(itemName);
                  if (nowExcluded && $hydratedSlots.has(slot)) {
                    clearSlot(slot);
                  }
                }}
                class="p-1 rounded transition-colors {excluded ? 'text-crimson bg-carved/60' : 'text-steel hover:text-crimson hover:bg-carved'}"
                title={excluded ? 'Excluded from future solves — click to allow again' : 'Exclude this item from future solves'}
                aria-label="Exclude {itemName}"
              >
                <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
                     stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="m4.9 4.9 14.2 14.2"/></svg>
              </button>
              <button on:click={() => clearSlot(slot)}
                      class="p-1 rounded text-steel hover:text-crimson hover:bg-carved transition-colors"
                      title="Clear this socket">
                <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
                     stroke-linecap="round" stroke-linejoin="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>
              </button>
            {/if}
          </div>
        </div>
      </div>
    {/each}
  </div>

  <div class:hidden={editorTab !== 'filigrees'} class="flex-1 min-h-0 overflow-y-auto px-3 pb-3">
    <FiligreeEditor />
  </div>
</div>

<!-- §6 — item selection/detail modal: blurred backdrop, Obsidian body. -->
{#if modalOpen}
  <div
    class="fixed inset-0 z-50 flex items-center justify-center p-6 bg-void/70 backdrop-blur-md"
    role="button"
    tabindex="-1"
    on:click|self={closeModal}
    on:keydown={(e) => e.key === 'Escape' && closeModal()}
  >
    <div class="panel w-full max-w-3xl max-h-[85vh] flex flex-col shadow-2xl">
      <div class="flex items-center justify-between px-4 py-3 shrink-0">
        <h3 class="panel-title text-sm">
          {selectedItemDetails ? selectedItemDetails.Name : `Select ${(selectedSlot ?? '').replace('_1', ' 1').replace('_2', ' 2')}`}
        </h3>
        <button on:click={closeModal} class="p-1 rounded text-steel hover:text-vellum hover:bg-carved transition-colors" title="Close">
          <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
               stroke-linecap="round" stroke-linejoin="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>
        </button>
      </div>
      <div class="gold-rule mx-4 shrink-0"></div>

      <div class="flex-1 min-h-0 overflow-y-auto p-4">
        {#if selectedItemDetails}
          <ItemDetail
              itemName={selectedItemDetails.Name}
              slot={selectedSlot}
              slotDetail={selectedSlot && $resultStore?.slots?.[selectedSlot]?.item?.name === selectedItemDetails?.Name
                ? $resultStore.slots[selectedSlot]
                : null}
              mode="edit"
              on:minorArtifactToggle={(e) => handleMinorArtifactToggle(e.detail.checked)}
          />
        {:else}
          <input
            type="text"
            bind:value={searchQuery}
            on:input={handleSearchInput}
            placeholder="Search names or raw XML data..."
            class="w-full h-10 rounded-md border border-input bg-void px-3 py-2 text-sm placeholder:text-steel/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring mb-3"
          />
          {#if isFetchingItems}
            <p class="text-steel animate-pulse text-sm">Consulting the archives…</p>
          {:else if availableItems.length === 0}
            <p class="text-steel text-sm">No items found for this slot and level range.</p>
          {:else}
            <div class="space-y-1.5">
              {#each availableItems as item}
                <button
                  on:click={async () => { await selectItem(item); closeModal(); }}
                  class="w-full text-left px-3 py-2 rounded bg-void/60 border border-carved hover:border-gold/40 hover:bg-carved/40 transition-colors"
                >
                  <div class="text-sm font-medium {rarityClass(item.Name, item.MinLevel)}">{item.Name}</div>
                  <div class="text-[11px] text-steel">ML {item.MinLevel}</div>
                </button>
              {/each}
            </div>
          {/if}
        {/if}
      </div>
    </div>
  </div>
{/if}

{#if alternativesSlot}
  {@const currentAlternativesSlot = alternativesSlot}
  <SlotAlternatives targetSlot={currentAlternativesSlot} onClose={() => $alternativesSlotStore = null} />
{/if}
