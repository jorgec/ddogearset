<script lang="ts">
  import {
    troveImportStore,
    troveImporting,
    configStore,
    showToast,
    equipAndLockItem,
    toggleExcludedItem,
    isItemExcluded,
  } from '$lib/store';
  import { pickAndImportTroveCSV, clearPersistedTrove } from '$lib/services/troveImport';
  import { fetchItem } from '$lib/services/itemCatalog';
  import ItemDetail from './ItemDetail.svelte';
  import { fly, fade } from 'svelte/transition';

  let searchQuery = '';
  let selectedItemName: string | null = null;
  let equippingName: string | null = null;

  $: filteredItems = searchQuery.trim()
    ? $troveImportStore.items.filter(i => i.name.toLowerCase().includes(searchQuery.trim().toLowerCase()))
    : $troveImportStore.items;

  function openDrawer(name: string) {
    selectedItemName = name;
  }

  function closeDrawer() {
    selectedItemName = null;
  }

  async function handleEquipItem(name: string) {
    if (equippingName) return;
    equippingName = name;
    try {
      const fullItem = await fetchItem(name);
      if (!fullItem || !fullItem.Name) {
        showToast(`Could not load details for "${name}".`, 'error');
        return;
      }
      const chosenSlot = equipAndLockItem(fullItem);
      if (!chosenSlot) {
        showToast(`No matching gear slot found for "${name}".`, 'error');
        return;
      }
      showToast(`Equipped and locked ${name} in ${chosenSlot.replace('_', ' ')}.`, 'success');
    } catch (e) {
      showToast(`Could not equip "${name}": ${e}`, 'error');
    } finally {
      equippingName = null;
    }
  }
</script>

<div class="panel flex flex-col h-full space-y-3 p-3">
  <div class="space-y-2 shrink-0">
    <div class="flex items-start justify-between gap-2">
      <div>
        <h2 class="panel-title text-sm">Owned Items</h2>
        <p class="text-[11px] text-steel mt-1">
          Browse a Trove inventory export, equip items into your build, or exclude items.
        </p>
      </div>
      <div class="flex items-center gap-1.5 shrink-0">
        <button
          type="button"
          disabled={$troveImporting}
          on:click={() => pickAndImportTroveCSV()}
          class="px-2 py-1 text-[11px] rounded border border-carved bg-carved/70 text-vellum hover:bg-carved transition-colors disabled:opacity-50"
        >Choose CSV…</button>
        {#if $troveImportStore.ownedNames.length > 0}
          <button
            type="button"
            disabled={$troveImporting}
            on:click={() => clearPersistedTrove()}
            class="px-2 py-1 text-[11px] rounded border border-carved text-steel hover:text-crimson hover:bg-carved/40 transition-colors disabled:opacity-50"
          >Clear</button>
        {/if}
      </div>
    </div>

    <div
      style="--wails-drop-target: drop"
      class="drop-zone w-full rounded border border-dashed border-carved px-3 py-3 text-center transition-colors"
    >
      {#if $troveImporting}
        <p class="text-xs text-gold">Importing…</p>
      {:else}
        <p class="text-xs text-vellum">Drag a Trove CSV export here</p>
        <p class="text-[10px] text-steel mt-1">
          {$troveImportStore.items.length > 0 ? 'Drop another to replace it' : 'Your inventory export from Trove (.csv)'}
        </p>
      {/if}
    </div>
  </div>

  {#if $troveImportStore.items.length > 0}
    <div class="space-y-2 shrink-0">
      <p class="text-[11px] text-steel italic">
        {$troveImportStore.fileName} — {$troveImportStore.totalRows} rows, {$troveImportStore.items.length} usable items
      </p>
      <input
        type="text"
        bind:value={searchQuery}
        placeholder="Filter by name..."
        class="trove-filter w-full flex h-9 rounded-md border border-input bg-void px-3 py-1 text-sm placeholder:text-steel/50 focus:outline-none"
      />
    </div>

    <div class="flex-1 min-h-0 overflow-y-auto -mx-1 px-1">
      <ul class="divide-y divide-carved">
        {#each filteredItems as item (item.name)}
          {@const excluded = isItemExcluded($configStore.excluded_items, item.name)}
          <li class="flex items-center gap-1.5 py-1.5 px-1.5 rounded hover:bg-carved/50 transition-colors group">
            <button
              type="button"
              on:click={() => openDrawer(item.name)}
              class="flex-1 min-w-0 text-left"
            >
              <div class="flex items-baseline gap-2">
                <span class="flex-1 text-xs font-medium text-vellum truncate group-hover:text-gold transition-colors" title={item.name}>
                  {item.name}
                </span>
                <span class="text-[10px] text-steel shrink-0">ML {item.minLevel}</span>
              </div>
              <div class="text-[10px] text-steel/70 truncate">
                {[item.character, item.location, item.packId].filter(Boolean).join(' · ') || '—'}
              </div>
            </button>
            <div class="flex items-center gap-1 shrink-0">
              <button
                type="button"
                disabled={equippingName === item.name}
                on:click={() => handleEquipItem(item.name)}
                class="px-1.5 py-0.5 text-[10px] rounded border border-carved bg-void/70 text-steel hover:text-gold hover:border-gold/40 transition-colors disabled:opacity-50"
                title="Equip and lock into the next solve"
              >Equip</button>
              <button
                type="button"
                on:click={() => toggleExcludedItem(item.name)}
                class="p-1 rounded border border-transparent transition-colors
                       {excluded ? 'text-crimson bg-carved/70 border-crimson/40' : 'text-steel hover:text-crimson hover:bg-carved'}"
                title={excluded ? 'Excluded from future solves — click to allow again' : 'Exclude item from future solves'}
                aria-label="Exclude {item.name}"
              >
                <svg class="h-3 w-3" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
                     stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="m4.9 4.9 14.2 14.2"/></svg>
              </button>
            </div>
          </li>
        {/each}
      </ul>
      {#if filteredItems.length === 0}
        <p class="text-steel text-xs py-6 text-center">No items match "{searchQuery}".</p>
      {/if}
    </div>
  {:else if !$troveImporting}
    <div class="flex-1 flex flex-col items-center justify-center text-center text-muted-foreground p-12">
      <svg xmlns="http://www.w3.org/2000/svg" width="48" height="48" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1" stroke-linecap="round" stroke-linejoin="round" class="mb-4 opacity-50"><rect width="18" height="18" x="3" y="3" rx="2"/><path d="M7 7h.01"/><path d="M17 7h.01"/><path d="M7 17h.01"/><path d="M17 17h.01"/></svg>
      <p>Drag a Trove CSV export onto the panel above or click Choose CSV… to inspect your owned items.</p>
    </div>
  {/if}
</div>

{#if selectedItemName}
  <button
    class="fixed inset-0 z-40 bg-void/70 backdrop-blur-md"
    on:click={closeDrawer}
    aria-label="Close item details"
    transition:fade={{ duration: 150 }}
  ></button>
  <div
    class="fixed top-0 right-0 z-50 h-full w-full max-w-xl bg-background border-l border-border shadow-2xl overflow-y-auto"
    transition:fly={{ x: 400, duration: 200 }}
  >
    <div class="sticky top-0 z-10 flex items-center justify-between px-6 py-4 bg-background/95 backdrop-blur border-b border-border">
      <h3 class="font-semibold text-lg truncate pr-4">{selectedItemName}</h3>
      <button
        type="button"
        on:click={closeDrawer}
        class="text-muted-foreground hover:text-foreground p-1 shrink-0"
        aria-label="Close"
      >
        <svg xmlns="http://www.w3.org/2000/svg" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>
      </button>
    </div>
    <div class="p-6">
      <ItemDetail itemName={selectedItemName} mode="view" />
    </div>
  </div>
{/if}
