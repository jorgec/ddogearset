<script lang="ts">
  import { get } from 'svelte/store';
  import { fade } from 'svelte/transition';
  import {
    configStore,
    resultStore,
    hydratedSlots,
    hydratedFiligreeBuckets,
    pinnedVariantStore,
    showToast,
  } from '$lib/store';
  import { EncodeShareCode, DecodeShareCode } from '../../../../wailsjs/go/main/App';
  import type { main } from '../../../../wailsjs/go/models';
  import { prepareConfigForShareOrExport } from '$lib/data/ecosystem';
  import { recalculateCurrentGearset } from '$lib/services/recalculate';

  interface Props {
    open?: boolean;
    onclose?: () => void;
  }

  let { open = false, onclose }: Props = $props();

  let activeTab = $state<'export' | 'import'>('export');
  let encodedResult = $state<main.ShareCodeResult | null>(null);
  let pastedCode = $state('');
  let decoded = $state<main.DecodedShareCode | null>(null);
  let loading = $state(false);
  let errorMsg = $state('');

  $effect(() => {
    if (open && activeTab === 'export') {
      void refreshEncoded();
    }
  });

  async function refreshEncoded() {
    errorMsg = '';
    try {
      const cfg = prepareConfigForShareOrExport(get(configStore), get(resultStore));
      const res = await EncodeShareCode(cfg);
      encodedResult = res;
      if (!res.success && res.errorMessage) {
        errorMsg = res.errorMessage;
      }
    } catch (e) {
      errorMsg = 'Failed to encode share code: ' + e;
    }
  }

  async function copyCode() {
    if (!encodedResult?.code) return;
    try {
      await navigator.clipboard.writeText(encodedResult.code);
      showToast(`Copied share code (${encodedResult.byteLength} chars).`, 'success');
    } catch (e) {
      showToast('Clipboard copy failed: ' + e, 'error');
    }
  }

  async function decodePreview() {
    errorMsg = '';
    decoded = null;
    if (!pastedCode.trim()) return;
    loading = true;
    try {
      const res = await DecodeShareCode(pastedCode);
      if (!res.success) {
        errorMsg = res.errorMessage || 'Invalid share code.';
        return;
      }
      decoded = res;
    } catch (e) {
      errorMsg = 'Failed to decode share code: ' + e;
    } finally {
      loading = false;
    }
  }

  async function applyDecoded() {
    if (!decoded?.success || !decoded.payload) return;
    const current = get(configStore);
    const merged: Record<string, any> = {
      ...decoded.payload,
      // Keep the recipient's personal Trove inventory intact instead of clearing it.
      owned_item_names: current.owned_item_names ?? [],
    };
    configStore.set(merged as unknown as main.OptimizationPayload);
    hydratedSlots.set(new Set());
    hydratedFiligreeBuckets.set(new Set());
    pinnedVariantStore.set(null);
    resultStore.set(null);

    const hasPriorities = (decoded.payload.stat_priorities?.length ?? 0) > 0;
    const hasEquipped = Object.values(decoded.payload.pre_equipped ?? {}).some(Boolean);
    onclose?.();
    if (hasEquipped && hasPriorities) {
      await recalculateCurrentGearset({
        toastMessage: `Loaded shared build "${decoded.gearsetName || 'Untitled'}" and recalculated stats.`,
      });
    } else {
      showToast(`Loaded shared build "${decoded.gearsetName || 'Untitled'}".`, 'success');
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
    aria-label="Discord Share Code"
    tabindex="-1"
    onkeydown={(e) => e.key === 'Escape' && handleClose()}
    transition:fade|global={{ duration: 150 }}
  >
    <div class="panel w-full max-w-2xl max-h-[88vh] flex flex-col shadow-2xl border border-carved">
      <div class="flex items-center justify-between px-4 py-3 shrink-0">
        <div>
          <h3 class="panel-title text-sm text-gold">Compact Share Code (DDOGS1)</h3>
          <p class="text-[11px] text-steel">
            Share builds, priorities, augments, filigrees &amp; baselines in one Discord-ready string.
          </p>
        </div>
        <button
          type="button"
          onclick={handleClose}
          disabled={loading}
          class="p-1 rounded text-steel hover:text-vellum hover:bg-carved transition-colors"
          aria-label="Close Share Code modal"
        >&times;</button>
      </div>
      <div class="gold-rule mx-4 shrink-0"></div>

      <div class="flex items-center gap-2 px-4 pt-3 shrink-0">
        <button
          type="button"
          onclick={() => { activeTab = 'export'; errorMsg = ''; }}
          class="px-3 py-1.5 text-xs rounded border transition-colors {activeTab === 'export' ? 'border-gold bg-gold/20 text-gold font-medium' : 'border-carved text-steel hover:text-vellum'}"
        >Copy Share Code</button>
        <button
          type="button"
          onclick={() => { activeTab = 'import'; errorMsg = ''; }}
          class="px-3 py-1.5 text-xs rounded border transition-colors {activeTab === 'import' ? 'border-gold bg-gold/20 text-gold font-medium' : 'border-carved text-steel hover:text-vellum'}"
        >Import Share Code</button>
      </div>

      <div class="flex-1 min-h-0 overflow-y-auto p-4 space-y-3">
        {#if errorMsg}
          <div class="rounded border border-crimson/50 bg-blood/15 px-3 py-2 text-xs text-crimson">
            {errorMsg}
          </div>
        {/if}

        {#if activeTab === 'export'}
          {#if encodedResult?.success}
            <div class="flex items-center justify-between text-xs">
              <span class={encodedResult.discordFriendly ? 'text-vitality font-medium' : 'text-gold font-medium'}>
                {encodedResult.byteLength} characters · {encodedResult.discordFriendly ? 'Discord-ready (< 1,900 chars)' : 'Long code'}
              </span>
              <button
                type="button"
                onclick={copyCode}
                class="px-3 py-1 rounded bg-gold text-obsidian font-semibold hover:bg-gold/90"
              >Copy Code</button>
            </div>
            <textarea
              readonly
              rows="6"
              value={encodedResult.code}
              class="w-full rounded border border-carved bg-void/70 p-2.5 font-mono text-[11px] text-vellum break-all"
            ></textarea>
            <p class="text-[11px] text-steel">
              Personal Trove item lists and local file paths are automatically excluded for compactness and privacy.
            </p>
          {/if}
        {:else}
          <div class="space-y-2">
            <label class="text-xs font-medium text-vellum" for="share-code-input">
              Paste DDOGS1 Share Code
            </label>
            <textarea
              id="share-code-input"
              rows="5"
              bind:value={pastedCode}
              oninput={() => { if (pastedCode.trim().startsWith('DDOGS1:') || pastedCode.includes('DDOGS1:')) void decodePreview(); }}
              class="w-full rounded border border-carved bg-void p-2.5 font-mono text-[11px] text-vellum focus:outline-none focus:ring-1 focus:ring-gold"
              placeholder="DDOGS1:H4sI..."
            ></textarea>
            <div class="flex justify-end">
              <button
                type="button"
                onclick={decodePreview}
                disabled={loading || !pastedCode.trim()}
                class="px-3 py-1 text-xs rounded border border-carved bg-carved/60 text-vellum hover:bg-carved disabled:opacity-40"
              >Decode Preview</button>
            </div>
          </div>

          {#if decoded?.success}
            <div class="rounded border border-gold/40 bg-gold/10 p-3 space-y-1.5 text-xs">
              <div class="font-semibold text-gold">{decoded.gearsetName || 'Unnamed Build'}</div>
              <div class="text-vellum">
                ML {decoded.maxLevel} · {decoded.buildType}{decoded.weaponStyle ? ` · ${decoded.weaponStyle}` : ''}
              </div>
              <div class="text-[11px] text-steel">
                {decoded.priorityCount} stat priorities · {decoded.slotCount} equipped slots · {decoded.augmentCount} augments · {decoded.filigreeCount} filigrees · {decoded.baselineCount} baselines
              </div>
            </div>
          {/if}
        {/if}
      </div>

      <div class="gold-rule mx-4 shrink-0"></div>
      <div class="flex items-center justify-end gap-2 px-4 py-3 shrink-0">
        <button
          type="button"
          onclick={handleClose}
          disabled={loading}
          class="px-3 py-1.5 text-xs rounded border border-carved text-steel hover:text-vellum"
        >Close</button>
        {#if activeTab === 'import' && decoded?.success}
          <button
            type="button"
            onclick={applyDecoded}
            disabled={loading}
            class="px-3.5 py-1.5 text-xs rounded bg-arcane text-white font-medium hover:bg-arcane/85"
          >Load Shared Build</button>
        {/if}
      </div>
    </div>
  </div>
{/if}
