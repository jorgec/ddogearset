<script lang="ts">
  import { createEventDispatcher } from 'svelte';
  import type { main } from '../../../../wailsjs/go/models';
  import {
    GetCatalogStatus,
    CheckCatalogUpdate,
    ApplyCatalogUpdate,
    PickDDOBuilderFolder,
    BuildLocalCatalog,
    UseOfficialCatalog,
  } from '../../../../wailsjs/go/main/App';
  import { showToast } from '$lib/store';

  export let open = false;

  const dispatch = createEventDispatcher<{
    close: void;
    updated: main.CatalogStatus;
  }>();

  let status: main.CatalogStatus | null = null;
  let updateCheck: main.CatalogUpdateCheck | null = null;
  let customFolder = '';
  let loadingStatus = false;
  let checking = false;
  let applyingUpdate = false;
  let buildingLocal = false;
  let reverting = false;
  let errorMsg = '';
  let wasOpen = false;

  $: busy = checking || applyingUpdate || buildingLocal || reverting;

  $: if (open && !wasOpen) {
    wasOpen = true;
    void loadStatus();
  } else if (!open && wasOpen) {
    wasOpen = false;
  }

  async function loadStatus() {
    loadingStatus = true;
    errorMsg = '';
    try {
      status = await GetCatalogStatus();
      if (status?.customSourceDir) {
        customFolder = status.customSourceDir;
      }
    } catch (e) {
      errorMsg = String(e);
    } finally {
      loadingStatus = false;
    }
  }

  async function handleCheckUpdates() {
    checking = true;
    errorMsg = '';
    try {
      updateCheck = await CheckCatalogUpdate();
    } catch (e) {
      errorMsg = 'Update check failed: ' + String(e);
      showToast(errorMsg, 'error');
    } finally {
      checking = false;
    }
  }

  async function handleApplyUpdate() {
    applyingUpdate = true;
    errorMsg = '';
    try {
      const next = await ApplyCatalogUpdate();
      status = next;
      updateCheck = null;
      showToast(`Updated catalog to v${next.catalogVersion} (${next.ddobuilderVersion}).`, 'success');
      dispatch('updated', next);
    } catch (e) {
      errorMsg = 'Update failed: ' + String(e);
      showToast(errorMsg, 'error');
    } finally {
      applyingUpdate = false;
    }
  }

  async function handleBrowseFolder() {
    errorMsg = '';
    try {
      const dir = await PickDDOBuilderFolder();
      if (dir) {
        customFolder = dir;
      }
    } catch (e) {
      errorMsg = 'Folder picker failed: ' + String(e);
    }
  }

  async function handleBuildLocal() {
    const dir = customFolder.trim();
    if (!dir) {
      errorMsg = 'Select a local DDOBuilderV2 folder first.';
      return;
    }
    buildingLocal = true;
    errorMsg = '';
    try {
      const next = await BuildLocalCatalog(dir);
      status = next;
      updateCheck = null;
      showToast(`Built local catalog (${next.itemCount} items).`, 'success');
      dispatch('updated', next);
    } catch (e) {
      errorMsg = 'Local catalog build failed: ' + String(e);
      showToast(errorMsg, 'error');
    } finally {
      buildingLocal = false;
    }
  }

  async function handleRevertOfficial() {
    reverting = true;
    errorMsg = '';
    try {
      const next = await UseOfficialCatalog();
      status = next;
      updateCheck = null;
      showToast(`Switched back to official catalog v${next.catalogVersion}.`, 'info');
      dispatch('updated', next);
    } catch (e) {
      errorMsg = 'Failed to revert catalog: ' + String(e);
      showToast(errorMsg, 'error');
    } finally {
      reverting = false;
    }
  }

  function handleKeydown(e: KeyboardEvent) {
    if (!open || busy) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      dispatch('close');
    }
  }

  function sourceLabel(src: string | undefined): string {
    if (src === 'custom') return 'Local Override';
    if (src === 'ota') return 'OTA Update';
    return 'Embedded';
  }
</script>

<svelte:window on:keydown={handleKeydown} />

{#if open}
  <div
    class="fixed inset-0 z-50 flex items-center justify-center bg-void/80 backdrop-blur-sm p-4"
    role="dialog"
    aria-modal="true"
    aria-labelledby="catalog-manager-title"
  >
    <button
      type="button"
      class="fixed inset-0 cursor-default"
      aria-label="Close catalog manager"
      on:click={() => { if (!busy) dispatch('close'); }}
    ></button>

    <div class="relative z-10 w-full max-w-2xl rounded-lg border border-gold/40 bg-obsidian text-vellum shadow-2xl overflow-hidden flex flex-col max-h-[85vh]">
      <div class="flex items-center justify-between px-5 py-3.5 border-b border-carved bg-void/40 shrink-0">
        <div>
          <h2 id="catalog-manager-title" class="text-sm font-display uppercase tracking-wider text-gold">
            Catalog &amp; Data Manager
          </h2>
          <p class="text-[11px] text-steel mt-0.5">
            Inspect active item data, fetch signed updates, or build from a local DDOBuilderV2 checkout.
          </p>
        </div>
        <button
          type="button"
          disabled={busy}
          on:click={() => dispatch('close')}
          class="p-1.5 rounded text-steel hover:text-vellum hover:bg-carved transition-colors disabled:opacity-40"
          aria-label="Close"
        >
          <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <path d="M18 6 6 18" /><path d="m6 6 12 12" />
          </svg>
        </button>
      </div>

      <div class="flex-1 min-h-0 overflow-y-auto p-5 space-y-5">
        {#if errorMsg}
          <div class="rounded border border-crimson/50 bg-blood/15 px-3 py-2 text-xs text-crimson">
            {errorMsg}
          </div>
        {/if}

        <!-- Current Catalog Info -->
        <div class="rounded-md border border-carved bg-void/50 p-4 space-y-3">
          <div class="flex items-center justify-between gap-2">
            <h3 class="text-xs font-semibold uppercase tracking-wider text-steel">Active Catalog</h3>
            {#if status}
              <span class="rounded px-2 py-0.5 text-[10px] font-semibold uppercase border {status.source === 'custom' ? 'border-gold/50 bg-gold/15 text-gold' : 'border-vitality/40 bg-vitality/15 text-vitality'}">
                {sourceLabel(status.source)}
              </span>
            {/if}
          </div>

          {#if loadingStatus}
            <p class="text-xs text-steel animate-pulse">Loading catalog metadata…</p>
          {:else if status}
            <dl class="grid grid-cols-2 sm:grid-cols-3 gap-x-4 gap-y-2 text-xs">
              <div>
                <dt class="text-[10px] text-steel uppercase">Catalog Version</dt>
                <dd class="font-mono text-vellum">v{status.catalogVersion}</dd>
              </div>
              <div>
                <dt class="text-[10px] text-steel uppercase">DDOBuilder Version</dt>
                <dd class="font-mono text-vellum">{status.ddobuilderVersion || '—'}</dd>
              </div>
              <div>
                <dt class="text-[10px] text-steel uppercase">Build Date</dt>
                <dd class="font-mono text-vellum truncate" title={status.builtAt}>{status.builtAt ? status.builtAt.slice(0, 10) : '—'}</dd>
              </div>
              <div>
                <dt class="text-[10px] text-steel uppercase">Items / Augments</dt>
                <dd class="font-mono text-vellum">{status.itemCount} / {status.augmentCount}</dd>
              </div>
              <div>
                <dt class="text-[10px] text-steel uppercase">Filigrees / Sets</dt>
                <dd class="font-mono text-vellum">{status.filigreeCount} / {status.setCount}</dd>
              </div>
              <div>
                <dt class="text-[10px] text-steel uppercase">Packs / Raids</dt>
                <dd class="font-mono text-vellum">{status.packCount} / {status.raidCount}</dd>
              </div>
            </dl>
            {#if status.customSourceDir}
              <p class="text-[11px] text-gold font-mono truncate" title={status.customSourceDir}>
                Local source: {status.customSourceDir}
              </p>
            {/if}
          {/if}
        </div>

        <!-- OTA Updates -->
        <div class="rounded-md border border-carved bg-void/50 p-4 space-y-3">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div>
              <h3 class="text-xs font-semibold uppercase tracking-wider text-steel">Signed Over-the-Air Updates</h3>
              <p class="text-[11px] text-steel/80 mt-0.5">Verify and apply signed item catalog releases without rebuilding the app.</p>
            </div>
            <button
              type="button"
              disabled={busy}
              on:click={handleCheckUpdates}
              class="px-3 py-1.5 text-xs font-medium rounded border border-carved bg-carved/70 text-vellum hover:bg-carved hover:border-gold/50 transition-colors disabled:opacity-50"
            >{checking ? 'Checking…' : 'Check for Updates'}</button>
          </div>

          {#if updateCheck}
            <div class="rounded border border-carved bg-obsidian/70 p-3 text-xs space-y-2">
              {#if !updateCheck.available}
                <p class="text-vitality">
                  Catalog v{updateCheck.currentVersion} is up to date{updateCheck.reason ? ` (${updateCheck.reason})` : '.'}
                </p>
              {:else if !updateCheck.compatible}
                <p class="text-gold">
                  Catalog v{updateCheck.latestVersion} is available, but requires an app update{updateCheck.reason ? `: ${updateCheck.reason}` : '.'}
                </p>
              {:else}
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <p class="text-vellum font-medium">
                      Update available: Catalog v{updateCheck.latestVersion} (DDOBuilder {updateCheck.latestDdoVersion})
                    </p>
                    <p class="text-[11px] text-steel">Replaces active dataset immediately after signature &amp; integrity verification.</p>
                  </div>
                  <button
                    type="button"
                    disabled={busy}
                    on:click={handleApplyUpdate}
                    class="px-3 py-1.5 text-xs font-medium rounded bg-arcane text-white hover:bg-arcane/90 transition-colors disabled:opacity-50"
                  >{applyingUpdate ? 'Applying…' : 'Download & Apply'}</button>
                </div>
              {/if}
            </div>
          {/if}
        </div>

        <!-- Local DDOBuilderV2 Override -->
        <div class="rounded-md border border-carved bg-void/50 p-4 space-y-3">
          <div>
            <h3 class="text-xs font-semibold uppercase tracking-wider text-steel">Local DDOBuilderV2 Folder Override</h3>
            <p class="text-[11px] text-steel/80 mt-0.5">Point directly at a local DDOBuilderV2 data directory to compile a custom SQLite catalog.</p>
          </div>

          <div class="flex flex-wrap gap-2">
            <input
              type="text"
              bind:value={customFolder}
              placeholder="/path/to/DDOBuilderV2"
              disabled={busy}
              class="flex-1 min-w-[200px] h-8 rounded border border-carved bg-obsidian px-2.5 text-xs font-mono text-vellum placeholder:text-steel/40 focus:outline-none focus:border-gold/60"
            />
            <button
              type="button"
              disabled={busy}
              on:click={handleBrowseFolder}
              class="px-3 py-1.5 text-xs rounded border border-carved bg-carved/70 text-vellum hover:bg-carved transition-colors disabled:opacity-50"
            >Browse…</button>
            <button
              type="button"
              disabled={busy || !customFolder.trim()}
              on:click={handleBuildLocal}
              class="px-3 py-1.5 text-xs font-medium rounded border border-gold/50 bg-gold/15 text-gold hover:bg-gold/25 transition-colors disabled:opacity-50"
            >{buildingLocal ? 'Building…' : 'Build Local Catalog'}</button>
          </div>

          {#if status?.source === 'custom'}
            <div class="pt-1">
              <button
                type="button"
                disabled={busy}
                on:click={handleRevertOfficial}
                class="px-3 py-1.5 text-xs rounded border border-crimson/40 bg-blood/15 text-crimson hover:bg-blood/25 transition-colors disabled:opacity-50"
              >{reverting ? 'Reverting…' : 'Revert to Official Catalog'}</button>
            </div>
          {/if}
        </div>
      </div>

      <div class="flex justify-end px-5 py-3 border-t border-carved bg-void/60 shrink-0">
        <button
          type="button"
          disabled={busy}
          on:click={() => dispatch('close')}
          class="px-4 py-1.5 text-xs rounded border border-carved text-steel hover:text-vellum hover:bg-carved/40 transition-colors disabled:opacity-40"
        >Close</button>
      </div>
    </div>
  </div>
{/if}
