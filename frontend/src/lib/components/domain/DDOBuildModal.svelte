<script lang="ts">
  import { get } from 'svelte/store';
  import { fade } from 'svelte/transition';
  import {
    configStore,
    resultStore,
    hydratedSlots,
    hydratedFiligreeBuckets,
    pinnedVariantStore,
    lastImportedDDOBuildPath,
    showToast,
  } from '$lib/store';
  import {
    PickDDOBuildFile,
    InspectDDOBuildFile,
    ExportDDOBuildClipboard,
    SaveDDOBuildXML,
  } from '../../../../wailsjs/go/main/App';
  import { main as mainModels } from '../../../../wailsjs/go/models';
  import type { main } from '../../../../wailsjs/go/models';
  import {
    applyDDOBuildEntryToConfig,
    prepareConfigForShareOrExport,
  } from '$lib/data/ecosystem';
  import { recalculateCurrentGearset } from '$lib/services/recalculate';

  interface Props {
    open?: boolean;
    initialFilePath?: string | null;
    onclose?: () => void;
  }

  let {
    open = false,
    initialFilePath = null,
    onclose,
  }: Props = $props();

  let activeTab = $state<'import' | 'export'>('import');
  let loading = $state(false);
  let inspection = $state<main.DDOBuildInspection | null>(null);
  let selectedBuildIdx = $state(0);
  let applyProfile = $state(true);
  let applyGear = $state(true);
  let includeBaselines = $state(true);
  let selectedBaselineKeys = $state<Record<string, boolean>>({});

  let exportGearsetName = $state('');
  let clipboardPreview = $state('');
  let exportStatusMsg = $state('');
  let exportWarnings = $state<string[]>([]);
  let errorMsg = $state('');

  let selectedEntry = $derived(
    inspection?.builds && inspection.builds[selectedBuildIdx]
      ? inspection.builds[selectedBuildIdx]
      : null,
  );

  let suggestedBaselines = $derived(inspection?.suggestedBaselines ?? []);
  let selectedBaselinesList = $derived(
    includeBaselines
      ? suggestedBaselines.filter((b) => selectedBaselineKeys[`${b.stat}|${b.bonus_type}`])
      : [],
  );

  $effect(() => {
    if (open && initialFilePath) {
      activeTab = 'import';
      void inspectPath(initialFilePath);
    }
  });

  $effect(() => {
    if (open && activeTab === 'export') {
      if (!exportGearsetName) {
        exportGearsetName = $configStore.gearset_name || 'goGearset Export';
      }
      void refreshClipboardPreview();
    }
  });

  function initBaselineSelection(res: main.DDOBuildInspection) {
    const next: Record<string, boolean> = {};
    for (const b of res.suggestedBaselines ?? []) {
      next[`${b.stat}|${b.bonus_type}`] = true;
    }
    selectedBaselineKeys = next;
  }

  function applyInspectionResult(res: main.DDOBuildInspection) {
    if (!res.success && !res.errorMessage) {
      return; // User cancelled native file picker
    }
    if (!res.success) {
      errorMsg = res.errorMessage || 'Failed to inspect .DDOBuild file.';
      return;
    }
    errorMsg = '';
    inspection = res;
    selectedBuildIdx = res.defaultIndex ?? 0;
    initBaselineSelection(res);
  }

  async function pickDDOBuild() {
    loading = true;
    errorMsg = '';
    try {
      const res = await PickDDOBuildFile();
      applyInspectionResult(res);
    } catch (e) {
      errorMsg = 'Could not open .DDOBuild file: ' + e;
    } finally {
      loading = false;
    }
  }

  async function inspectPath(path: string) {
    loading = true;
    errorMsg = '';
    try {
      const res = await InspectDDOBuildFile(path);
      applyInspectionResult(res);
    } catch (e) {
      errorMsg = 'Could not inspect .DDOBuild file: ' + e;
    } finally {
      loading = false;
    }
  }

  async function loadIntoWorkspace() {
    if (!selectedEntry) return;
    const updated = applyDDOBuildEntryToConfig(get(configStore), selectedEntry, {
      applyProfile,
      applyGear,
      baselines: selectedBaselinesList,
    });
    configStore.set(updated);
    hydratedSlots.set(new Set());
    hydratedFiligreeBuckets.set(new Set());
    pinnedVariantStore.set(null);
    resultStore.set(null);
    if (inspection?.filePath) {
      lastImportedDDOBuildPath.set(inspection.filePath);
    }

    const hasPriorities = (updated.stat_priorities?.length ?? 0) > 0;
    const hasEquipped = Object.values(updated.pre_equipped ?? {}).some(Boolean);
    onclose?.();
    if (applyGear && hasEquipped && hasPriorities) {
      await recalculateCurrentGearset({
        toastMessage: `Imported "${selectedEntry.gearsetName}" and recalculated stats.`,
      });
    } else {
      showToast(
        `Imported "${selectedEntry.gearsetName}" (${selectedEntry.slotCount} slots).`,
        'success',
      );
    }
  }

  async function refreshClipboardPreview() {
    errorMsg = '';
    const cfg = prepareConfigForShareOrExport(get(configStore), get(resultStore));
    const resPayload =
      get(resultStore) ??
      mainModels.ResultPayload.createFrom({ success: false, timeTaken: 0, gearSet: {} });
    try {
      clipboardPreview = await ExportDDOBuildClipboard(cfg, resPayload);
    } catch (e) {
      errorMsg = 'Failed to build clipboard export: ' + e;
    }
  }

  async function copyClipboardExport() {
    if (!clipboardPreview) {
      showToast('Nothing equipped to copy.', 'error');
      return;
    }
    try {
      await navigator.clipboard.writeText(clipboardPreview);
      showToast('Copied DDOBuilderV2 gearset text to clipboard.', 'success');
    } catch (e) {
      showToast('Clipboard write failed: ' + e, 'error');
    }
  }

  async function saveXML(patchSource: boolean) {
    let sourcePath = '';
    if (patchSource) {
      sourcePath = get(lastImportedDDOBuildPath);
      if (!sourcePath) {
        const picked = await PickDDOBuildFile();
        if (!picked?.success || !picked.filePath) {
          if (picked?.errorMessage) errorMsg = picked.errorMessage;
          return;
        }
        sourcePath = picked.filePath;
        lastImportedDDOBuildPath.set(sourcePath);
      }
    }

    loading = true;
    errorMsg = '';
    exportStatusMsg = '';
    exportWarnings = [];
    try {
      const cfg = prepareConfigForShareOrExport(get(configStore), get(resultStore));
      const resPayload =
        get(resultStore) ??
        mainModels.ResultPayload.createFrom({ success: false, timeTaken: 0, gearSet: {} });
      const res = await SaveDDOBuildXML(cfg, resPayload, exportGearsetName, sourcePath);
      if (!res.success) {
        if (res.errorMessage) errorMsg = res.errorMessage;
        return;
      }
      exportWarnings = res.warnings ?? [];
      exportStatusMsg = `Saved ${res.slotCount} slot(s) to ${res.filePath}`;
      showToast('Exported XML for DDOBuilderV2.', 'success');
    } catch (e) {
      errorMsg = 'Export failed: ' + e;
    } finally {
      loading = false;
    }
  }

  function handleClose() {
    if (loading) return;
    errorMsg = '';
    onclose?.();
  }
</script>

{#if open}
  <div
    class="fixed inset-0 z-50 flex items-center justify-center p-4 bg-void/75 backdrop-blur-md"
    role="dialog"
    aria-modal="true"
    aria-label="DDOBuilderV2 Integration"
    tabindex="-1"
    onkeydown={(e) => e.key === 'Escape' && handleClose()}
    transition:fade|global={{ duration: 150 }}
  >
    <div class="panel w-full max-w-3xl max-h-[90vh] flex flex-col shadow-2xl border border-carved">
      <div class="flex items-center justify-between px-4 py-3 shrink-0">
        <div>
          <h3 class="panel-title text-sm text-gold">DDOBuilderV2 (.DDOBuild) Two-Way Sync</h3>
          <p class="text-[11px] text-steel">
            Import lives, gearsets &amp; past-life baselines from DDOBuilderV2, or export your build back cleanly.
          </p>
        </div>
        <button
          type="button"
          onclick={handleClose}
          disabled={loading}
          class="p-1 rounded text-steel hover:text-vellum hover:bg-carved transition-colors"
          aria-label="Close DDOBuild modal"
        >&times;</button>
      </div>
      <div class="gold-rule mx-4 shrink-0"></div>

      <div class="flex items-center gap-2 px-4 pt-3 shrink-0">
        <button
          type="button"
          onclick={() => { activeTab = 'import'; errorMsg = ''; }}
          class="px-3 py-1.5 text-xs rounded border transition-colors {activeTab === 'import' ? 'border-gold bg-gold/20 text-gold font-medium' : 'border-carved text-steel hover:text-vellum'}"
        >Import .DDOBuild</button>
        <button
          type="button"
          onclick={() => { activeTab = 'export'; errorMsg = ''; }}
          class="px-3 py-1.5 text-xs rounded border transition-colors {activeTab === 'export' ? 'border-gold bg-gold/20 text-gold font-medium' : 'border-carved text-steel hover:text-vellum'}"
        >Export to DDOBuilderV2</button>
      </div>

      <div class="flex-1 min-h-0 overflow-y-auto p-4 space-y-4">
        {#if errorMsg}
          <div class="rounded border border-crimson/50 bg-blood/15 px-3 py-2 text-xs text-crimson">
            {errorMsg}
          </div>
        {/if}

        {#if activeTab === 'import'}
          <div class="flex items-center justify-between gap-3 rounded border border-carved bg-void/40 px-3 py-2.5">
            <div class="text-xs min-w-0">
              {#if inspection}
                <div class="font-medium text-vellum truncate">{inspection.fileName}</div>
                <div class="text-[11px] text-steel">
                  {inspection.builds.length} gearset snapshot(s) detected
                </div>
              {:else}
                <div class="text-steel">Select a Maetrim .DDOBuild file or drag &amp; drop one anywhere on the window.</div>
              {/if}
            </div>
            <button
              type="button"
              onclick={pickDDOBuild}
              disabled={loading}
              class="px-3 py-1.5 text-xs rounded bg-arcane text-white hover:bg-arcane/85 shrink-0 disabled:opacity-50"
            >{loading ? 'Reading…' : 'Browse .DDOBuild…'}</button>
          </div>

          {#if inspection}
            {#if (inspection.warnings?.length ?? 0) > 0}
              <div class="rounded border border-gold/40 bg-gold/10 px-3 py-2 text-[11px] text-vellum space-y-0.5">
                {#each inspection.warnings ?? [] as w}
                  <div>&#9888; {w}</div>
                {/each}
              </div>
            {/if}

            <div class="space-y-1.5">
              <label class="text-[11px] uppercase tracking-wider text-steel font-medium" for="ddobuild-snapshot-select">
                Snapshot &amp; Gearset
              </label>
              <select
                id="ddobuild-snapshot-select"
                bind:value={selectedBuildIdx}
                class="w-full rounded border border-carved bg-void px-2.5 py-1.5 text-xs text-vellum focus:outline-none focus:ring-1 focus:ring-gold"
              >
                {#each inspection.builds as b, idx}
                  <option value={idx}>
                    ML {b.clampedLevel}{b.level > 34 ? ` (raw ${b.level})` : ''} · {b.gearsetName}{b.isActiveGear ? ' [Active]' : ''} — {b.classSummary || 'Unknown'} ({b.slotCount} slots)
                  </option>
                {/each}
              </select>
            </div>

            {#if selectedEntry}
              <div class="rounded border border-carved bg-obsidian/50 p-3 space-y-2 text-xs">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="px-2 py-0.5 rounded bg-carved text-vellum">{selectedEntry.inferredBuildType}</span>
                  <span class="px-2 py-0.5 rounded bg-carved text-vellum">{selectedEntry.inferredWeaponStyle}</span>
                  {#if selectedEntry.inferredArmorRestrictions?.length}
                    <span class="px-2 py-0.5 rounded bg-carved text-vellum">Armor: {selectedEntry.inferredArmorRestrictions.join('/')}</span>
                  {/if}
                  {#if selectedEntry.inferredRequireCentered}
                    <span class="px-2 py-0.5 rounded bg-vitality/20 text-vitality">Centered</span>
                  {/if}
                  {#if selectedEntry.inferredMaxAsf !== undefined && selectedEntry.inferredMaxAsf !== null}
                    <span class="px-2 py-0.5 rounded bg-arcane/20 text-arcane">Max ASF {selectedEntry.inferredMaxAsf}%</span>
                  {/if}
                  {#if selectedEntry.inferredRunearmUse}
                    <span class="px-2 py-0.5 rounded bg-gold/20 text-gold">Runearm</span>
                  {/if}
                </div>
                <div class="text-[11px] text-steel">
                  Catalog matches: <span class="text-vellum font-medium">{selectedEntry.matchedCatalogCount}/{selectedEntry.slotCount}</span> items
                  · Weapon filigrees: <span class="text-vellum">{selectedEntry.filigrees?.weapon?.length ?? 0}</span>
                  · Artifact filigrees: <span class="text-vellum">{selectedEntry.filigrees?.artifact?.length ?? 0}</span>
                </div>
                {#if (selectedEntry.unmatchedItems?.length ?? 0) > 0}
                  <div class="text-[11px] text-crimson">
                    Unmatched items: {selectedEntry.unmatchedItems?.join(', ')}
                  </div>
                {/if}
              </div>

              <div class="space-y-2 text-xs">
                <label class="flex items-center gap-2 cursor-pointer">
                  <input type="checkbox" bind:checked={applyProfile} class="h-4 w-4 rounded border-input" />
                  <span class="text-vellum">Apply inferred build profile (target level {selectedEntry.clampedLevel}, classes, armor/weapon rules)</span>
                </label>
                <label class="flex items-center gap-2 cursor-pointer">
                  <input type="checkbox" bind:checked={applyGear} class="h-4 w-4 rounded border-input" />
                  <span class="text-vellum">Import equipped items, augments &amp; filigrees ({selectedEntry.slotCount} slots)</span>
                </label>

                {#if suggestedBaselines.length > 0}
                  <div class="rounded border border-carved/80 bg-void/40 p-2.5 space-y-1.5">
                    <label class="flex items-center gap-2 cursor-pointer font-medium text-gold">
                      <input type="checkbox" bind:checked={includeBaselines} class="h-4 w-4 rounded border-input" />
                      <span>Include inferred Past-Life &amp; Inherent Baselines ({suggestedBaselines.length})</span>
                    </label>
                    {#if includeBaselines}
                      <div class="grid grid-cols-1 sm:grid-cols-2 gap-1 pl-6 max-h-36 overflow-y-auto">
                        {#each suggestedBaselines as b}
                          {@const key = `${b.stat}|${b.bonus_type}`}
                          <label class="flex items-center gap-1.5 text-[11px] text-vellum cursor-pointer">
                            <input
                              type="checkbox"
                              checked={Boolean(selectedBaselineKeys[key])}
                              onchange={() => {
                                selectedBaselineKeys = {
                                  ...selectedBaselineKeys,
                                  [key]: !selectedBaselineKeys[key],
                                };
                              }}
                              class="h-3.5 w-3.5 rounded border-input"
                            />
                            <span class="truncate" title={b.source}>{b.stat}: +{b.value} ({b.bonus_type})</span>
                          </label>
                        {/each}
                      </div>
                    {/if}
                  </div>
                {/if}
              </div>
            {/if}
          {/if}
        {:else}
          <div class="space-y-2">
            <label class="text-xs font-medium text-vellum" for="ddobuild-export-name">
              Exported Gearset Name
            </label>
            <input
              id="ddobuild-export-name"
              type="text"
              bind:value={exportGearsetName}
              class="w-full rounded border border-carved bg-void px-2.5 py-1.5 text-xs text-vellum focus:outline-none focus:ring-1 focus:ring-gold"
              placeholder="goGearset Export"
            />
          </div>

          <div class="space-y-2">
            <div class="flex items-center justify-between">
              <span class="text-xs font-medium text-vellum">Mode A — Clipboard Gearset (DDOBuilderV2 Import from Clipboard)</span>
              <button
                type="button"
                onclick={copyClipboardExport}
                disabled={!clipboardPreview}
                class="px-2.5 py-1 text-xs rounded border border-gold/50 bg-gold/15 text-gold hover:bg-gold/25 disabled:opacity-40"
              >Copy to Clipboard</button>
            </div>
            <textarea
              readonly
              rows="8"
              value={clipboardPreview}
              class="w-full rounded border border-carved bg-void/70 p-2.5 font-mono text-[11px] text-vellum"
              placeholder="Equip or solve a gearset first to generate clipboard lines."
            ></textarea>
          </div>

          <div class="rounded border border-carved bg-void/40 p-3 space-y-2">
            <div class="text-xs font-medium text-vellum">Mode B — .DDOBuild XML File (Includes Filigrees &amp; Full Item XML)</div>
            <p class="text-[11px] text-steel">
              Never overwrites your original file: patching a .DDOBuild always prompts to save a new copy.
            </p>
            <div class="flex flex-wrap gap-2">
              <button
                type="button"
                onclick={() => saveXML(false)}
                disabled={loading || !clipboardPreview}
                class="px-3 py-1.5 text-xs rounded border border-carved bg-carved/60 text-vellum hover:bg-carved disabled:opacity-40"
              >Save Standalone Gearset XML…</button>
              <button
                type="button"
                onclick={() => saveXML(true)}
                disabled={loading || !clipboardPreview}
                class="px-3 py-1.5 text-xs rounded bg-arcane text-white hover:bg-arcane/85 disabled:opacity-40"
              >Patch Copy of {$lastImportedDDOBuildPath ? 'Imported .DDOBuild' : '.DDOBuild File…'}</button>
            </div>
            {#if exportStatusMsg}
              <div class="text-[11px] text-vitality">{exportStatusMsg}</div>
            {/if}
            {#if exportWarnings.length > 0}
              <div class="text-[11px] text-gold space-y-0.5">
                {#each exportWarnings as w}
                  <div>&#9888; {w}</div>
                {/each}
              </div>
            {/if}
          </div>
        {/if}
      </div>

      <div class="gold-rule mx-4 shrink-0"></div>
      <div class="flex items-center justify-end gap-2 px-4 py-3 shrink-0">
        <button
          type="button"
          onclick={handleClose}
          disabled={loading}
          class="px-3 py-1.5 text-xs rounded border border-carved text-steel hover:text-vellum disabled:opacity-50"
        >Close</button>
        {#if activeTab === 'import' && selectedEntry}
          <button
            type="button"
            onclick={loadIntoWorkspace}
            disabled={loading}
            class="px-3.5 py-1.5 text-xs rounded bg-gold text-obsidian font-semibold hover:bg-gold/90 disabled:opacity-50"
          >Load into Workspace</button>
        {/if}
      </div>
    </div>
  </div>
{/if}
