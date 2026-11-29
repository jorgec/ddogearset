<script lang="ts">
  import { onMount, onDestroy, tick } from 'svelte';
  import { logsStore, rightPanel, isOptimizing, showToast } from '$lib/store';
  import { GetSystemLogs } from '../../../../wailsjs/go/main/App';
  import { EventsOn } from '../../../../wailsjs/runtime/runtime';

  export let visible = true;

  const MAX_CONSOLE_LINES = 2000;

  let scroller: HTMLElement | null = null;
  let autoScroll = true;
  let unsubscribeLog: (() => void) | null = null;
  let wasVisible = false;

  $: isVisible = visible && $rightPanel === 'console';

  function capLines(lines: string[]): string[] {
    if (lines.length <= MAX_CONSOLE_LINES) return lines;
    return lines.slice(lines.length - MAX_CONSOLE_LINES);
  }

  function appendLogLine(line: unknown) {
    if (typeof line !== 'string') return;
    logsStore.update((current) => capLines([...current, line]));
  }

  async function scrollToBottom() {
    await tick();
    if (!scroller || !isVisible) return;
    scroller.scrollTop = scroller.scrollHeight;
  }

  function handleScroll() {
    if (!isVisible || !scroller) return;
    if (scroller.scrollHeight <= 0 || scroller.clientHeight <= 0) return;
    const distanceFromBottom = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight;
    autoScroll = distanceFromBottom <= 24;
  }

  function jumpToBottom() {
    autoScroll = true;
    void scrollToBottom();
  }

  function clearLogs() {
    logsStore.set([]);
    autoScroll = true;
  }

  async function copyLogs() {
    const text = $logsStore.join('\n');
    if (!text) return;
    try {
      await navigator.clipboard.writeText(text);
      showToast('Copied console output to clipboard.', 'info');
    } catch {
      showToast('Could not copy console output.', 'error');
    }
  }

  $: if ($logsStore.length > 0 && autoScroll && isVisible) {
    void scrollToBottom();
  }

  $: if (isVisible && !wasVisible) {
    wasVisible = true;
    if (autoScroll) {
      void scrollToBottom();
    }
  } else if (!isVisible) {
    wasVisible = false;
  }

  onMount(async () => {
    unsubscribeLog = EventsOn('solver:log', appendLogLine);
    try {
      const initial = await GetSystemLogs();
      if (Array.isArray(initial)) {
        logsStore.set(capLines(initial));
      }
    } catch {
      // Initial log fetch failed (e.g. non-Wails preview); stream still works if connected.
    }
    if (autoScroll && isVisible) {
      await scrollToBottom();
    }
  });

  onDestroy(() => {
    if (unsubscribeLog) {
      unsubscribeLog();
      unsubscribeLog = null;
    }
  });
</script>

<div class="relative flex flex-col h-full min-h-0">
  <div class="flex items-center justify-between gap-2 pb-2 mb-2 border-b border-carved shrink-0">
    <div class="flex items-center gap-2">
      <span class="text-[11px] uppercase tracking-wider text-steel">Live Engine Output</span>
      {#if $isOptimizing}
        <span class="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px] font-medium bg-arcane/20 text-arcane border border-arcane/40">
          <span class="h-1.5 w-1.5 rounded-full bg-arcane animate-pulse"></span>
          Streaming
        </span>
      {/if}
    </div>
    <div class="flex items-center gap-1.5">
      <button
        type="button"
        on:click={copyLogs}
        disabled={$logsStore.length === 0}
        class="px-2 py-0.5 text-[11px] rounded border border-carved text-steel hover:text-vellum hover:bg-carved/60 transition-colors disabled:opacity-40"
      >Copy</button>
      <button
        type="button"
        on:click={clearLogs}
        disabled={$logsStore.length === 0}
        class="px-2 py-0.5 text-[11px] rounded border border-carved text-steel hover:text-crimson hover:bg-carved/60 transition-colors disabled:opacity-40"
      >Clear</button>
    </div>
  </div>

  <div
    bind:this={scroller}
    on:scroll={handleScroll}
    class="flex-1 min-h-0 overflow-y-auto rounded border border-carved bg-void/70 p-2.5 font-mono text-[11px] leading-relaxed text-steel space-y-0.5"
  >
    {#if $logsStore.length === 0}
      <p class="text-steel/50 italic">No log lines recorded yet.</p>
    {:else}
      {#each $logsStore as line, idx (idx)}
        <div
          class="whitespace-pre-wrap break-words {line.includes('ERROR') || line.includes('FAIL') || line.includes('stderr') ? 'text-crimson' : line.includes('Finished') || line.includes('Complete') ? 'text-vitality' : 'text-steel'}"
        >{line}</div>
      {/each}
    {/if}
  </div>

  {#if !autoScroll && $logsStore.length > 0}
    <button
      type="button"
      on:click={jumpToBottom}
      class="absolute bottom-3 right-3 rounded-full border border-gold/50 bg-obsidian/95 px-3 py-1 text-[11px] font-medium text-gold shadow-lg hover:bg-carved transition-colors"
    >↓ Jump to bottom</button>
  {/if}
</div>
