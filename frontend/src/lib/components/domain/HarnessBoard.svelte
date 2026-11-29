<script lang="ts">
  import { HARNESS_TILES, rarityClass, isWeapon2Locked } from '$lib/harness';
  import {
      resultStore,
      configStore,
      pickerSlot,
      alternativesSlotStore,
      hydratedSlots,
      isSlotExplicitlyLocked,
      toggleSlotLock,
      toggleExcludedItem,
      isItemExcluded,
  } from '$lib/store';
  import harnessActive from '../../../assets/images/harness/harness.jpg';
  import harnessDisabled from '../../../assets/images/harness/harness-disabled.jpg';

  export let onSwitchToSummary: () => void;

  $: gearSet = $resultStore?.gearSet ?? {};
  $: slots = $resultStore?.slots ?? {};
  $: weapon2Locked = isWeapon2Locked($configStore);

  function slotLabel(slot: string): string {
      return slot.replace('_1', ' 1').replace('_2', ' 2');
  }
</script>

<div class="h-full flex items-start justify-center overflow-hidden">
  <div
    class="relative bg-no-repeat"
    style="
      background-image: url({harnessDisabled});
      background-size: 100% 100%;
      aspect-ratio: 412 / 731;
      height: 100%;
    "
  >
    {#each HARNESS_TILES as tile}
      {#if tile.slot === null}
        <button
          type="button"
          class="absolute bg-no-repeat cursor-pointer hover:ring-2 hover:ring-gold/50 rounded-sm transition-all"
          style="{tile.positionStyle};{tile.bgStyle};background-image:url({harnessActive})"
          on:click={onSwitchToSummary}
          aria-label="Switch to Summary view"
          title="Switch to Summary view"
        ></button>
      {:else}
        {@const itemName = gearSet[tile.slot]}
        {@const detail = slots[tile.slot]}
        {@const ml = detail?.item?.ml ?? 0}
        {@const styleLocked = tile.slot === 'Weapon2' && weapon2Locked}
        {@const pinnedLocked = !!itemName && !styleLocked && isSlotExplicitlyLocked(tile.slot, $configStore.pre_equipped, $hydratedSlots, $resultStore?.gearSet)}
        {@const excluded = !!itemName && isItemExcluded($configStore.excluded_items, itemName)}
        <div
          class="absolute rounded-sm group"
          style={tile.positionStyle}
        >
          <button
            type="button"
            class="w-full h-full bg-no-repeat rounded-sm transition-all relative
                   {itemName ? 'hover:ring-2 hover:ring-gold/60 cursor-pointer' : 'hover:ring-2 hover:ring-arcane/40 cursor-pointer'}
                   {styleLocked ? 'opacity-40 cursor-not-allowed' : ''}"
            style="{itemName ? `${tile.bgStyle};background-image:url(${harnessActive})` : ''}"
            on:click={() => {
                if (styleLocked) return;
                $pickerSlot = tile.slot;
            }}
            aria-label="{slotLabel(tile.slot)}{itemName ? ': ' + itemName : ': empty'}"
            title={styleLocked ? 'Weapon2 is locked by the current weapon style' : (itemName ? `${itemName} (ML ${ml})` : `${slotLabel(tile.slot)} — empty`)}
          >
            {#if itemName}
              <span
                class="absolute bottom-0 left-0 right-0 px-1 py-0.5 text-[9px] leading-tight font-medium truncate
                       bg-void/70 backdrop-blur-sm rounded-b-sm {rarityClass(itemName, ml)}"
              >{itemName}</span>
            {/if}
            {#if styleLocked}
              <span class="absolute inset-0 flex items-center justify-center text-steel/60">
                <svg class="h-5 w-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
                     stroke-linecap="round" stroke-linejoin="round">
                  <rect x="3" y="11" width="18" height="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0110 0v4"/>
                </svg>
              </span>
            {/if}
          </button>

          {#if itemName && !styleLocked}
            <button
              type="button"
              class="absolute top-0.5 left-0.5 p-0.5 rounded bg-void/75 transition-all
                     {pinnedLocked ? 'text-gold opacity-100' : 'text-steel opacity-0 group-hover:opacity-100 hover:text-gold'}"
              on:click={() => { if (tile.slot) toggleSlotLock(tile.slot, itemName); }}
              title={pinnedLocked ? 'Locked for next solve — click to unlock' : 'Suggested — click to lock into next solve'}
              aria-label={pinnedLocked ? `Unlock ${slotLabel(tile.slot)}` : `Lock ${slotLabel(tile.slot)}`}
            >
              <svg class="h-3 w-3" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
                   stroke-linecap="round" stroke-linejoin="round">
                {#if pinnedLocked}
                  <rect x="3" y="11" width="18" height="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0110 0v4"/>
                {:else}
                  <rect x="3" y="11" width="18" height="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 019.9-1"/>
                {/if}
              </svg>
            </button>

            <div class="absolute top-0.5 right-0.5 flex items-center gap-0.5 opacity-0 group-hover:opacity-100 focus-within:opacity-100 transition-all">
              <button
                type="button"
                class="p-0.5 rounded bg-void/75 {excluded ? 'text-crimson' : 'text-steel hover:text-crimson'} transition-colors"
                on:click={() => toggleExcludedItem(itemName)}
                title={excluded ? 'Excluded from future solves — click to allow' : 'Exclude item from future solves'}
                aria-label="Exclude {itemName}"
              >
                <svg class="h-3 w-3" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
                     stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="m4.9 4.9 14.2 14.2"/></svg>
              </button>
              <button
                type="button"
                class="p-0.5 rounded bg-void/75 text-steel hover:text-gold transition-colors"
                on:click={() => { $alternativesSlotStore = tile.slot; }}
                title="Find alternatives"
                aria-label="Find alternatives for {slotLabel(tile.slot)}"
              >
                <svg class="h-3 w-3" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"
                     stroke-linecap="round" stroke-linejoin="round">
                  <path d="m16 3 4 4-4 4"/><path d="M20 7H4"/><path d="m8 21-4-4 4-4"/><path d="M4 17h16"/>
                </svg>
              </button>
            </div>
          {/if}
        </div>
      {/if}
    {/each}
  </div>
</div>
