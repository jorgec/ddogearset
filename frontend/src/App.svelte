<script lang="ts">
  // Single-page dashboard: Left 25% Gear Sockets, Centre 45% (Configure /
  // Summary / Harness / Checklist), Right 30% (Console / Owned Items / Search).
  import { onMount, onDestroy } from 'svelte';
  import JobConfigurationForm from '$lib/components/domain/JobConfigurationForm.svelte';
  import GearsetEditor from '$lib/components/domain/GearsetEditor.svelte';
  import Summary from '$lib/components/domain/Summary.svelte';
  import HarnessBoard from '$lib/components/domain/HarnessBoard.svelte';
  import GearChecklist from '$lib/components/domain/GearChecklist.svelte';
  import ItemSearch from '$lib/components/domain/ItemSearch.svelte';
  import OwnedItems from '$lib/components/domain/OwnedItems.svelte';
  import StatusConsole from '$lib/components/domain/StatusConsole.svelte';
  import CatalogManagerModal from '$lib/components/domain/CatalogManagerModal.svelte';
  import Toast from '$lib/components/domain/Toast.svelte';
  import {
    ParseMetadata,
    GetAppVersion,
    GetDatasetVersion,
    GetCatalogPacks,
    GetCatalogRaids,
    GetAccountOwnedPacks,
  } from '../wailsjs/go/main/App';
  import { EventsOn, OnFileDrop, OnFileDropOff } from '../wailsjs/runtime/runtime';
  import { clearItemCatalogCache } from '$lib/services/itemCatalog';
  import { importTroveFromPath, isCsvPath, hydratePersistedTrove } from '$lib/services/troveImport';
  import { isDDOBuildPath } from '$lib/data/ecosystem';
  import {
    isParsing,
    isOptimizing,
    rightPanel,
    drawerOpen,
    showToast,
    catalogPacksStore,
    catalogRaidsStore,
    ownedPacksStore,
    configStore,
    computeExcludedPacks,
    pendingDDOBuildPath,
    type RightPanel,
  } from '$lib/store';
  import logoUrl from './assets/images/logo.jpg';

  let buildVersion = '';
  let datasetVersion = '';
  let catalogModalOpen = false;
  let unsubscribeCatalog: (() => void) | null = null;

  async function refreshCatalogMetadata() {
    try {
      const [ver, packs, raids, prefs] = await Promise.all([
        GetDatasetVersion().catch(() => ''),
        GetCatalogPacks().catch(() => []),
        GetCatalogRaids().catch(() => []),
        GetAccountOwnedPacks().catch(() => null),
      ]);
      if (ver) datasetVersion = ver;
      if (Array.isArray(packs)) $catalogPacksStore = packs;
      if (Array.isArray(raids)) $catalogRaidsStore = raids;
      if (prefs) {
        $ownedPacksStore = prefs;
        if (($configStore.excluded_packs?.length ?? 0) === 0) {
          $configStore.excluded_packs = computeExcludedPacks($catalogPacksStore, prefs);
        }
      }
    } catch {
      // Non-blocking on initial mount.
    }
  }

  const RIGHT_PANELS: { id: RightPanel; label: string; icon: string }[] = [
    { id: 'console', label: 'Console', icon: 'M4 17l6-6-6-6M12 19h8' },
    { id: 'ownedItems', label: 'Owned Items', icon: 'M3 8h18v11a1 1 0 01-1 1H4a1 1 0 01-1-1V8zM2 4h20v4H2zM10 12h4' },
    { id: 'itemSearch', label: 'Search', icon: 'M11 19a8 8 0 100-16 8 8 0 000 16zM21 21l-4.35-4.35' },
  ];

  onMount(async () => {
    $isParsing = true;
    try {
      await ParseMetadata('data/metadata.xml');
    } catch (e) {
      console.error(e);
    } finally {
      $isParsing = false;
    }
    GetAppVersion().then(v => buildVersion = v).catch(() => {});
    void refreshCatalogMetadata();
    void hydratePersistedTrove();
    unsubscribeCatalog = EventsOn('catalog:updated', async () => {
      clearItemCatalogCache();
      await refreshCatalogMetadata();
      await hydratePersistedTrove();
      showToast('Catalog updated and caches refreshed.', 'info');
    });
  });

  // ONE global Wails OnFileDrop registration for the whole app.
  onMount(() => {
    OnFileDrop((_x, _y, paths) => {
      const ddoBuild = (paths ?? []).find(isDDOBuildPath);
      if (ddoBuild) {
        $pendingDDOBuildPath = ddoBuild;
        setCentreView('summary');
        return;
      }
      const csv = (paths ?? []).find(isCsvPath);
      if (!csv) {
        showToast('Drop a Trove inventory export (.csv) or a DDOBuilder file (.DDOBuild).', 'error');
        return;
      }
      importTroveFromPath(csv);
    }, true);
  });

  onDestroy(() => {
    OnFileDropOff();
    if (unsubscribeCatalog) {
      unsubscribeCatalog();
      unsubscribeCatalog = null;
    }
  });

  $: busy = $isParsing || $isOptimizing;

  type CentreView = 'configure' | 'summary' | 'harness' | 'checklist';
  let centreView: CentreView = $drawerOpen ? 'configure' : 'summary';
  let lastDrawerOpen = $drawerOpen;

  // Keep external updates to $drawerOpen (e.g. closing after Optimize Gear)
  // synchronized with the Configure / Summary centre tabs.
  $: if ($drawerOpen !== lastDrawerOpen) {
    lastDrawerOpen = $drawerOpen;
    if ($drawerOpen) {
      centreView = 'configure';
    } else if (centreView === 'configure') {
      centreView = 'summary';
    }
  }

  function setCentreView(view: CentreView) {
    centreView = view;
    const nextOpen = view === 'configure';
    lastDrawerOpen = nextOpen;
    $drawerOpen = nextOpen;
  }
</script>

<main class="h-screen flex flex-col overflow-hidden">
  <!-- ==================== Title bar ==================== -->
  <header class="flex items-center justify-between px-5 py-2.5 bg-obsidian border-b border-carved shrink-0">
    <div class="flex items-center gap-3 min-w-0">
      <img src={logoUrl} alt="" class="h-9 w-9 rounded shadow-gold shrink-0" />
      <div class="min-w-0">
        <h1 class="panel-title text-lg md:text-xl truncate">DDO Gear Optimizer</h1>
        {#if buildVersion || datasetVersion}
          <p class="text-[12px] text-muted truncate leading-tight text-white flex items-center gap-1.5">
            {#if buildVersion}<span>Build: {buildVersion}</span>{/if}{#if buildVersion && datasetVersion}<span class="text-steel/60">|</span>{/if}{#if datasetVersion}
              <button
                type="button"
                on:click={() => (catalogModalOpen = true)}
                class="underline decoration-dotted decoration-gold/60 underline-offset-2 text-vellum hover:text-gold transition-colors"
                title="Manage catalog updates &amp; local DDOBuilderV2 override"
              >Dataset {datasetVersion}</button>
            {:else}
              <button
                type="button"
                on:click={() => (catalogModalOpen = true)}
                class="underline decoration-dotted decoration-gold/60 underline-offset-2 text-steel hover:text-gold transition-colors"
                title="Manage catalog updates &amp; local DDOBuilderV2 override"
              >Manage Catalog</button>
            {/if}
          </p>
        {/if}
      </div>
      <span class="flex items-center gap-2 shrink-0 ml-2" title={busy ? 'Working…' : 'System ready'}>
        <span class="crystal {busy ? 'crystal-busy' : 'crystal-ready'}"></span>
        <span class="text-[11px] uppercase tracking-widest {busy ? 'text-gold' : 'text-vitality'} hidden sm:inline">
          {$isOptimizing ? 'Solving' : $isParsing ? 'Parsing' : 'Ready'}
        </span>
      </span>
    </div>

    <!-- ==================== The Belt ==================== -->
    <nav class="belt flex items-center gap-1 px-2 py-1 rounded-lg" aria-label="Readout panels">
      {#each RIGHT_PANELS as p}
        <button
          type="button"
          on:click={() => ($rightPanel = p.id)}
          aria-pressed={$rightPanel === p.id}
          class="belt-stud flex items-center gap-1.5 px-3 py-1.5 text-xs font-medium
                 {$rightPanel === p.id ? 'belt-stud-active' : ''}"
        >
          <svg class="h-3.5 w-3.5 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor"
               stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d={p.icon} />
          </svg>
          <span class="hidden md:inline">{p.label}</span>
        </button>
      {/each}
    </nav>
  </header>

  <!-- ==================== Dashboard ==================== -->
  <!-- Full-height 3-column layout (25% / 45% / 30%): Gear Sockets stays full
       height on the left while Configuration lives in the centre tab strip
       alongside Summary, Harness, and Checklist. -->
  <div
    class="flex-1 min-h-0 grid grid-cols-1 gap-3 p-3 overflow-y-auto lg:overflow-hidden
           lg:grid-cols-[5fr_9fr_6fr] lg:grid-rows-[minmax(0,1fr)]"
  >
    <!-- Left 25% — Gear Sockets -->
    <section class="min-h-0 lg:col-start-1 lg:row-start-1 lg:overflow-hidden" aria-label="Gear sockets">
      <GearsetEditor />
    </section>

    <!-- Center 45% — Configure / Summary / Harness / Checklist -->
    <section class="min-h-0 lg:col-start-2 lg:row-start-1 lg:overflow-hidden flex flex-col" aria-label="Centre panel">
      <div class="flex items-center gap-1 px-2 pb-1 shrink-0">
        <button
          type="button"
          on:click={() => setCentreView('configure')}
          class="belt-stud px-2.5 py-1 text-xs {centreView === 'configure' ? 'belt-stud-active' : ''}"
        >Configure</button>
        <button
          type="button"
          on:click={() => setCentreView('summary')}
          class="belt-stud px-2.5 py-1 text-xs {centreView === 'summary' ? 'belt-stud-active' : ''}"
        >Summary</button>
        <button
          type="button"
          on:click={() => setCentreView('harness')}
          class="belt-stud px-2.5 py-1 text-xs {centreView === 'harness' ? 'belt-stud-active' : ''}"
        >Harness</button>
        <button
          type="button"
          on:click={() => setCentreView('checklist')}
          class="belt-stud px-2.5 py-1 text-xs {centreView === 'checklist' ? 'belt-stud-active' : ''}"
        >Checklist</button>
      </div>
      <div class:hidden={centreView !== 'configure'} class="flex-1 min-h-0 overflow-hidden">
        <div class="panel h-full overflow-y-auto p-3">
          <JobConfigurationForm />
        </div>
      </div>
      <div class:hidden={centreView !== 'summary'} class="flex-1 min-h-0 overflow-hidden">
        <Summary />
      </div>
      <div class:hidden={centreView !== 'harness'} class="flex-1 min-h-0 overflow-hidden">
        <HarnessBoard onSwitchToSummary={() => setCentreView('summary')} />
      </div>
      <div class:hidden={centreView !== 'checklist'} class="flex-1 min-h-0 overflow-hidden">
        <GearChecklist />
      </div>
    </section>

    <!-- Right 30% — Console / Owned Items / Search -->
    <section class="min-h-0 lg:col-start-3 lg:row-start-1 lg:overflow-hidden" aria-label="Readouts">
      <div class:hidden={$rightPanel !== 'console'} class="h-full"><StatusConsole visible={$rightPanel === 'console'} /></div>
      <div class:hidden={$rightPanel !== 'ownedItems'} class="h-full"><OwnedItems /></div>
      <div class:hidden={$rightPanel !== 'itemSearch'} class="h-full"><ItemSearch /></div>
    </section>
  </div>
</main>

<CatalogManagerModal
  bind:open={catalogModalOpen}
  on:close={() => (catalogModalOpen = false)}
  on:updated={() => void refreshCatalogMetadata()}
/>

<Toast />

<style>
  :global(body) {
    overflow-x: hidden;
  }
</style>
