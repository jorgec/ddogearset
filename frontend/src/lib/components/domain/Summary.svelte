<script lang="ts">
  import { get } from 'svelte/store';
  import {
    resultStore,
    configStore,
    isOptimizing,
    hydrateConfigFromSlots,
    showToast,
    hydratedSlots,
    hydratedFiligreeBuckets,
    pinnedVariantStore,
    pendingDDOBuildPath,
    type SlotDetail,
  } from '$lib/store';
  import { pickFile, readTextFile } from '$lib/services/filePicker';
  import { withTimeout, solveTimeoutMs } from '$lib/services/rpc';
  import { buildRecalculationRequest } from '$lib/services/recalculate';
  import {
    SaveGearset,
    GetAppVersion,
    VerifyGearsetChecksum,
    GetSetBonus,
    ListBuilds,
    LoadBuild,
    DeleteBuild,
    ImportGearsetContent,
    AcceptAll,
    BuildIDForCurrentConfig,
    ListRuns,
    GetRunOutcome,
    RecalculateGearset,
  } from '../../../../wailsjs/go/main/App';
  import { onMount } from 'svelte';
  import type { appdb } from '../../../../wailsjs/go/models';
  import { main as mainModels } from '../../../../wailsjs/go/models';
  import type { main } from '../../../../wailsjs/go/models';
  import TierReport from './TierReport.svelte';
  import VariantCompare from './VariantCompare.svelte';
  import SwapSetModal from './SwapSetModal.svelte';
  import DDOBuildModal from './DDOBuildModal.svelte';
  import ShareCodeModal from './ShareCodeModal.svelte';
  import LevelingLadderModal from './LevelingLadderModal.svelte';
  import Accordion from '../ui/Accordion.svelte';
  import { migrateLegacyCasterFields } from '$lib/data/statPriorities';
  import { labelForStat } from '$lib/data/statTaxonomy';
  import { computeLiveStats } from '$lib/services/liveStats';
  import type { LiveStatEntry } from '$lib/services/liveStats';

  let swapModalOpen = false;
  let ddoBuildModalOpen = false;
  let ddoBuildInitialPath: string | null = null;
  let shareModalOpen = false;
  let ladderModalOpen = false;

  $: if ($pendingDDOBuildPath) {
    ddoBuildInitialPath = $pendingDDOBuildPath;
    ddoBuildModalOpen = true;
    $pendingDDOBuildPath = null;
  }

  $: sortedPriorities = ($configStore.stat_priorities ?? [])
    .map((p, i) => ({ stat: p.stat, tier: p.tier ?? 1, cap: p.cap, min_floor: p.min_floor, i }))
    .sort((a, b) => a.tier - b.tier || a.i - b.i);

  $: capByStat = new Map(
    sortedPriorities
      .filter((p) => (p.cap ?? 0) > 0)
      .map((p) => [p.stat.toLowerCase(), p.cap as number])
  );

  function formatAugmentsPart(augs: Record<string, any> | undefined): string {
    if (!augs) return '';
    return Object.entries(augs)
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([slot, byColor]) => {
        if (!byColor || typeof byColor !== 'object') return '';
        const pairs = Object.entries(byColor as Record<string, string | string[]>)
          .flatMap(([c, val]) => {
            const names = Array.isArray(val) ? val : [val];
            return names.filter(Boolean).map((n) => `${c}:${n}`);
          })
          .sort();
        return pairs.length ? `${slot}[${pairs.join(',')}]` : '';
      })
      .filter(Boolean)
      .join(';');
  }

  function formatFiligreesPart(fils: { weapon?: string[]; artifact?: string[] } | undefined): string {
    if (!fils) return '';
    const w = [...(fils.weapon ?? [])].filter(Boolean).sort().join(',');
    const a = [...(fils.artifact ?? [])].filter(Boolean).sort().join(',');
    return `w:[${w}];a:[${a}]`;
  }

  function gearsetFingerprint(
    pe: Record<string, string> | undefined,
    augs: Record<string, any> | undefined,
    fils: { weapon?: string[]; artifact?: string[] } | undefined,
  ): string {
    const itemsPart = Object.entries(pe ?? {})
      .filter(([, v]) => !!v)
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([k, v]) => `${k}=${v}`)
      .join('|');
    if (!itemsPart) return '';
    return `${itemsPart}##${formatAugmentsPart(augs)}##${formatFiligreesPart(fils)}`;
  }

  function resultFingerprint(res: main.ResultPayload | null | undefined): string {
    if (!res) return '';
    const pe: Record<string, string> = {};
    const augs: Record<string, Record<string, string | string[]>> = {};
    if (res.slots) {
      for (const [slot, rawDetail] of Object.entries(res.slots)) {
        const detail = rawDetail as SlotDetail;
        if (detail?.item?.name) pe[slot] = detail.item.name;
        if (detail?.augments?.length) {
          const byColor: Record<string, string | string[]> = {};
          for (const a of detail.augments) {
            if (!a?.name) continue;
            if (byColor[a.color]) {
              if (Array.isArray(byColor[a.color])) (byColor[a.color] as string[]).push(a.name);
              else byColor[a.color] = [byColor[a.color] as string, a.name];
            } else {
              byColor[a.color] = a.name;
            }
          }
          if (Object.keys(byColor).length > 0) augs[slot] = byColor;
        }
      }
    } else if (res.gearSet) {
      for (const [slot, itemName] of Object.entries(res.gearSet)) {
        if (typeof itemName === 'string' && itemName) pe[slot] = itemName;
      }
    }
    const fils = res.filigrees as { weapon?: string[]; artifact?: string[] } | undefined;
    return gearsetFingerprint(pe, augs, fils);
  }

  let solvedStatsRef: Record<string, number> | null | undefined;
  let solvedGearHash = '';
  let liveStats: LiveStatEntry[] = [];
  let liveStatsGen = 0;

  // Preserve Rank #1 and sibling Top-K / paradigm variants when switching active view.
  let baseSolveResult: main.ResultPayload | null = null;
  let activeVariantKey = 'rank:1';
  let switchingVariant = false;

  $: {
    const cur = $resultStore;
    if (!switchingVariant) {
      if (
        cur &&
        ((cur.alternativeGearsets?.length ?? 0) > 0 ||
          (cur.paradigmComparison && Object.keys(cur.paradigmComparison).length > 0))
      ) {
        baseSolveResult = cur;
        activeVariantKey = 'rank:1';
      } else {
        baseSolveResult = null;
        activeVariantKey = 'rank:1';
      }
    }
  }

  $: {
    const rs = $resultStore?.realizedStats;
    const hasStats = rs && Object.keys(rs).length > 0;
    if (hasStats && rs !== solvedStatsRef) {
      solvedStatsRef = rs;
      solvedGearHash = resultFingerprint($resultStore);
    } else if (!hasStats) {
      solvedStatsRef = undefined;
      solvedGearHash = '';
    }
  }

  $: currentGearHash = gearsetFingerprint(
    $configStore.pre_equipped,
    $configStore.pre_filled_augments,
    $configStore.pre_filled_filigrees,
  );
  $: hasEquippedGear = Object.values($configStore.pre_equipped ?? {}).some(Boolean);
  $: resultFresh = !!solvedStatsRef && currentGearHash === solvedGearHash;

  async function refreshLiveStats(equipped: Record<string, string>) {
    const gen = ++liveStatsGen;
    try {
      const stats = await computeLiveStats(equipped);
      if (gen === liveStatsGen) liveStats = stats;
    } catch {
      if (gen === liveStatsGen) liveStats = [];
    }
  }

  $: if (hasEquippedGear && !resultFresh) {
    void refreshLiveStats($configStore.pre_equipped);
  }
  $: if (!hasEquippedGear) liveStats = [];

  const LEGACY_PACK_RENAMES: Record<string, string> = {
    'The Chill of Ravenloft': 'Chill of Ravenloft',
  };

  function migrateLegacyConfig(config: main.OptimizationPayload): main.OptimizationPayload {
    const { priorities, migrated } = migrateLegacyCasterFields(
      config.stat_priorities,
      config.caster_spellpowers,
      config.caster_schools
    );
    if (migrated > 0) {
      showToast(`Imported ${migrated} caster stat(s) from a saved gearset into Tier 1.`, 'info');
    }

    let renamedPacks = 0;
    const excludedPacks = (config.excluded_packs ?? []).map((p) => {
      if (LEGACY_PACK_RENAMES[p]) {
        renamedPacks++;
        return LEGACY_PACK_RENAMES[p];
      }
      return p;
    });
    if (renamedPacks > 0) {
      showToast(
        `Corrected ${renamedPacks} excluded-pack name(s) from this saved gearset ` +
        `that didn't match the real pack name and were excluding nothing.`,
        'info'
      );
    }

    return {
      ...config,
      stat_priorities: priorities,
      caster_spellpowers: [],
      caster_schools: [],
      excluded_packs: excludedPacks,
      owned_preference_mode: config.owned_preference_mode || 'all',
      armor_restrictions: config.armor_restrictions ?? [],
      baseline_bonuses: config.baseline_bonuses ?? [],
      enable_set_augments: config.enable_set_augments ?? true,
      enable_inline_augments: config.enable_inline_augments ?? true,
      prevent_augment_ml_bump: Boolean(config.prevent_augment_ml_bump),
    } as unknown as main.OptimizationPayload;
  }

  function applySwapResult(nextRes: main.ResultPayload) {
    $resultStore = nextRes;
    const hydrated = hydrateConfigFromSlots($configStore, nextRes.slots);
    if (hydrated) {
      $configStore.pre_equipped = hydrated.pre_equipped;
      $configStore.pre_filled_augments = hydrated.pre_filled_augments;
      $configStore.pre_filled_filigrees = hydrated.pre_filled_filigrees;
    }
  }

  function buildPayloadFromVariant(
    variant: any,
    root: main.ResultPayload
  ): main.ResultPayload {
    return {
      ...root,
      success: true,
      gearSet: variant.gearSet ?? root.gearSet,
      realizedStats: variant.realizedStats ?? root.realizedStats,
      activeSets: variant.activeSets ?? [],
      equivalentSetMembers: variant.equivalentSetMembers ?? root.equivalentSetMembers,
      freeAugmentSlots: variant.freeAugmentSlots ?? root.freeAugmentSlots,
      filigrees: variant.filigrees ?? {},
      allEffects: variant.allEffects ?? {},
      otherStats: variant.otherStats ?? {},
      allEffectsDetail: variant.allEffectsDetail ?? [],
      warnings: variant.warnings ?? root.warnings,
      slots: variant.slots ?? {},
      tierScores: variant.tierScores ?? root.tierScores,
      priorityTiers: variant.priorityTiers ?? root.priorityTiers,
      unmetTier4: variant.unmetTier4 ?? root.unmetTier4,
      alternativeGearsets: root.alternativeGearsets,
      paradigmComparison: root.paradigmComparison,
    } as unknown as main.ResultPayload;
  }

  function applyVariant(key: string, variant: any) {
    if (!baseSolveResult) return;
    const targetPayload =
      key === 'rank:1'
        ? baseSolveResult
        : buildPayloadFromVariant(variant, baseSolveResult);

    // Preserve manual locks, release previous hydrated slots, then re-hydrate from chosen variant.
    const manualPE: Record<string, string> = {};
    const manualAug: Record<string, Record<string, string | string[]>> = {};
    for (const [slot, itemName] of Object.entries($configStore.pre_equipped ?? {})) {
      if (itemName && !$hydratedSlots.has(slot)) {
        manualPE[slot] = itemName;
        if ($configStore.pre_filled_augments?.[slot]) {
          manualAug[slot] = $configStore.pre_filled_augments[slot];
        }
      }
    }
    const manualFil = {
      weapon: $hydratedFiligreeBuckets.has('weapon')
        ? []
        : [...($configStore.pre_filled_filigrees?.weapon ?? [])],
      artifact: $hydratedFiligreeBuckets.has('artifact')
        ? []
        : [...($configStore.pre_filled_filigrees?.artifact ?? [])],
    };

    const hydrated = hydrateConfigFromSlots(
      {
        pre_equipped: manualPE,
        pre_filled_augments: manualAug,
        pre_filled_filigrees: manualFil,
      },
      targetPayload.slots
    );

    switchingVariant = true;
    try {
      activeVariantKey = key;
      $resultStore = targetPayload;
      if (hydrated) {
        $configStore.pre_equipped = hydrated.pre_equipped;
        $configStore.pre_filled_augments = hydrated.pre_filled_augments;
        $configStore.pre_filled_filigrees = hydrated.pre_filled_filigrees;
        $hydratedSlots = new Set(
          Object.keys(hydrated.pre_equipped).filter((s) => !(s in manualPE))
        );
        const nextBuckets = new Set<'weapon' | 'artifact'>();
        if (manualFil.weapon.length === 0 && (hydrated.pre_filled_filigrees.weapon || []).some(Boolean)) {
          nextBuckets.add('weapon');
        }
        if (manualFil.artifact.length === 0 && (hydrated.pre_filled_filigrees.artifact || []).some(Boolean)) {
          nextBuckets.add('artifact');
        }
        $hydratedFiligreeBuckets = nextBuckets;
      }
    } finally {
      switchingVariant = false;
    }
  }

  // Variant comparison modal state
  let compareOpen = false;
  let compareLabelA = 'Pinned A';
  let compareResultA: main.ResultPayload | null = null;
  let compareLabelB = 'Current';
  let compareResultB: main.ResultPayload | null = null;

  function openCompare(labelA: string, resA: main.ResultPayload, labelB: string, resB: main.ResultPayload) {
    compareLabelA = labelA;
    compareResultA = resA;
    compareLabelB = labelB;
    compareResultB = resB;
    compareOpen = true;
  }

  function pinCurrentBuild() {
    if (!$resultStore) return;
    const baseName = ($configStore.gearset_name || '').trim() || 'Build';
    const label = activeVariantKey === 'rank:1' ? baseName : `${baseName} (${activeVariantKey})`;
    $pinnedVariantStore = {
      label,
      result: JSON.parse(JSON.stringify($resultStore)) as main.ResultPayload,
    };
    showToast(`Pinned "${label}" as Variant A for comparison.`, 'info');
  }

  function compareAgainstPinned() {
    if (!$pinnedVariantStore || !$resultStore) return;
    const baseName = ($configStore.gearset_name || '').trim() || 'Current';
    const labelB = activeVariantKey === 'rank:1' ? baseName : `${baseName} (${activeVariantKey})`;
    openCompare($pinnedVariantStore.label, $pinnedVariantStore.result, labelB, $resultStore);
  }

  // Grouped effects & bonus-type breakdowns
  $: groupedEffects = $resultStore?.allEffects
    ? Object.entries($resultStore.allEffects).sort(([statA], [statB]) => statA.localeCompare(statB))
    : [];

  let expandedSourceKey: string | null = null;
  let expandedPriorityStat: string | null = null;

  function effectDetails(stat: string): main.EffectDetail[] {
    return ($resultStore?.allEffectsDetail ?? []).filter((e) => e.stat === stat);
  }

  interface DuplicatedEntry {
    stat: string;
    label: string;
    overlapReasons: string[];
    sources: {
      value: number;
      bonusType: string;
      sourceName: string | null;
      slot: string;
      raw: string;
    }[];
  }

  $: ({ wastedOverlaps, complementarySources } = (() => {
    const wasted: DuplicatedEntry[] = [];
    const complementary: DuplicatedEntry[] = [];

    for (const [stat, rawList] of Object.entries($resultStore?.allEffects || {})) {
      if (!Array.isArray(rawList) || rawList.length <= 1) continue;
      const details = effectDetails(stat);
      const sources = (rawList as string[]).map((raw, i) => {
        const d = details[i];
        return {
          value: d?.value ?? 0,
          bonusType: d?.bonusType ?? '',
          sourceName: d?.sourceName ?? null,
          slot: locateSource(d?.sourceName ?? null),
          raw,
        };
      });

      const btCounts = new Map<string, number>();
      const rawBtLabel = new Map<string, string>();
      for (const s of sources) {
        const key = (s.bonusType || '').trim().toLowerCase();
        if (!key || key === 'stacking') continue;
        btCounts.set(key, (btCounts.get(key) ?? 0) + 1);
        if (!rawBtLabel.has(key)) rawBtLabel.set(key, s.bonusType.trim());
      }

      const reasons: string[] = [];
      for (const [k, cnt] of btCounts.entries()) {
        if (cnt > 1) {
          reasons.push(`Duplicate ${rawBtLabel.get(k) || k} (${cnt}x)`);
        }
      }
      const cap = capByStat.get(stat.toLowerCase());
      const realized = Number($resultStore?.realizedStats?.[stat] ?? 0);
      if (cap && realized > cap) {
        reasons.push(`Exceeds gear cap (${realized} > ${cap})`);
      }

      const entry: DuplicatedEntry = {
        stat,
        label: labelForStat(stat),
        overlapReasons: reasons,
        sources,
      };
      if (reasons.length > 0) wasted.push(entry);
      else complementary.push(entry);
    }

    wasted.sort((a, b) => b.sources.length - a.sources.length);
    complementary.sort((a, b) => b.sources.length - a.sources.length);
    return { wastedOverlaps: wasted, complementarySources: complementary };
  })());

  function locateSource(sourceName: string | null): string {
    if (!sourceName || !$resultStore) return 'Location unavailable';
    const slots = $resultStore.slots;

    if (slots) {
      for (const [slot, detail] of Object.entries(slots)) {
        if (detail.item?.name === sourceName) return `Equipped item — ${slot}`;
        const aug = detail.augments?.find((a: any) => a.name === sourceName);
        if (aug) return `Augment on ${detail.item?.name} — ${slot}`;
        const fil = detail.filigrees?.find((f: any) => f.name === sourceName);
        if (fil) {
          return slot === 'Weapon1' || slot === 'Weapon2'
            ? `Sentient Weapon Filigree — ${slot}`
            : `Minor Artifact Filigree — ${slot}`;
        }
        const setBonus = detail.set_bonus_contributions?.find((sb: any) => sourceName.startsWith(sb.set));
        if (setBonus) {
          return `Active Set Bonus — ${setBonus.set} (${setBonus.pieces} Piece) via ${detail.item?.name} — ${slot}`;
        }
      }
    }

    const gearSet = $resultStore.gearSet || {};
    for (const [slot, itemName] of Object.entries(gearSet)) {
      if (itemName === sourceName) return `Equipped item — ${slot}`;
    }

    const preAugments = $configStore.pre_filled_augments || {};
    for (const [slot, augs] of Object.entries(preAugments)) {
      const names = Array.isArray(augs) ? augs : Object.values(augs || {});
      if ((names || []).includes(sourceName)) {
        const itemName = gearSet[slot];
        return itemName ? `Augment on ${itemName} — ${slot}` : `Augment — ${slot}`;
      }
    }

    const weaponFiligrees = $resultStore.filigrees?.weapon || [];
    if (weaponFiligrees.some((f) => f === sourceName || f.includes(sourceName))) {
      return 'Sentient Weapon Filigree';
    }

    const artifactFiligrees = $resultStore.filigrees?.artifact || [];
    if (artifactFiligrees.some((f) => f === sourceName || f.includes(sourceName))) {
      return 'Minor Artifact Filigree';
    }

    const setMatch = sourceName.match(/^(.*) \(\d+ Piece\)$/i);
    if (setMatch) return `Active Set Bonus — ${setMatch[1]}`;

    return 'Location unavailable';
  }

  function toggleSourceDetail(key: string) {
    expandedSourceKey = expandedSourceKey === key ? null : key;
  }

  let setTierMax: Record<string, number> = {};
  const requestedSetTierMax = new Set<string>();

  function parseActiveSet(s: string): { name: string; active: number } {
    const m = (s || '').match(/^(.*?)\s*\((\d+)[-\s]?piece\)$/i);
    return m ? { name: m[1].trim(), active: parseInt(m[2], 10) } : { name: s, active: 0 };
  }

  async function loadSetTierMax(names: string[]) {
    for (const n of names) {
      if (!n || requestedSetTierMax.has(n)) continue;
      requestedSetTierMax.add(n);
      try {
        const sb: any = await GetSetBonus(n);
        const counts = (sb?.Tiers ?? [])
          .map((t: any) => parseInt(t.EquippedCount, 10))
          .filter((v: number) => !isNaN(v));
        setTierMax = {
          ...setTierMax,
          [n]: counts.length ? Math.max(...counts) : 0,
        };
      } catch {}
    }
  }

  let expandedSetAltName: string | null = null;

  $: activeSetRows = (() => {
    const byName = new Map<string, number>();
    for (const s of $resultStore?.activeSets ?? []) {
      const { name, active } = parseActiveSet(s);
      byName.set(name, Math.max(byName.get(name) ?? 0, active));
    }
    return [...byName.entries()].map(([name, active]) => ({ name, active }));
  })();
  $: loadSetTierMax(activeSetRows.map((r) => r.name));

  // Saved builds & Run History
  let builds: appdb.BuildSummary[] = [];
  let showBuildBrowser = false;
  let runHistory: appdb.RunRecord[] = [];
  let runHistoryLoading = false;
  let selectedRunUuid: string | null = null;
  let selectedRunDetail: appdb.RunDetail | null = null;
  let loadingRunDetail = false;

  $: hasSuggestion = !!$resultStore?.gearSet && Object.keys($resultStore.gearSet).length > 0;

  async function acceptAll() {
    $isOptimizing = true;
    try {
      const uuid = await BuildIDForCurrentConfig($configStore.gearset_name ?? '');
      const updated = await AcceptAll(uuid);
      $configStore = migrateLegacyConfig(
        mainModels.OptimizationPayload.createFrom({
          ...$configStore,
          ...updated.config,
          calculate_only: false,
        })
      );
      $hydratedSlots = new Set();
      $hydratedFiligreeBuckets = new Set();
      await refreshBuilds();
      showToast('Equipped the suggested gearset.', 'success');
    } catch (e) {
      console.error(e);
      showToast('Could not equip the suggestion: ' + e, 'error');
    } finally {
      $isOptimizing = false;
    }
  }

  async function refreshBuilds() {
    try {
      builds = await ListBuilds();
    } catch (e) {
      console.error('Failed to list saved builds', e);
      builds = [];
    }
  }

  async function refreshRunHistory() {
    runHistoryLoading = true;
    try {
      const uuid = await BuildIDForCurrentConfig(get(configStore).gearset_name ?? '');
      if (uuid) {
        runHistory = await ListRuns(uuid);
      } else {
        runHistory = [];
      }
    } catch {
      runHistory = [];
    } finally {
      runHistoryLoading = false;
    }
  }

  async function inspectRun(run: appdb.RunRecord) {
    if (selectedRunUuid === run.uuid) {
      selectedRunUuid = null;
      selectedRunDetail = null;
      return;
    }
    selectedRunUuid = run.uuid;
    loadingRunDetail = true;
    selectedRunDetail = null;
    try {
      selectedRunDetail = await GetRunOutcome(run.uuid);
    } catch (e) {
      showToast('Could not load run details: ' + e, 'error');
    } finally {
      loadingRunDetail = false;
    }
  }

  onMount(() => {
    void refreshBuilds();
    void refreshRunHistory();
  });

  // Refresh run history whenever a fresh solve lands.
  $: if ($resultStore?.realizedStats && !$isOptimizing) {
    void refreshRunHistory();
  }

  async function toggleBuildBrowser() {
    showBuildBrowser = !showBuildBrowser;
    if (showBuildBrowser) await refreshBuilds();
  }

  function formatWhen(iso: string): string {
    if (!iso) return '—';
    const d = new Date(iso);
    if (isNaN(d.getTime())) return iso;
    return d.toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' });
  }

  async function deleteBuild(b: appdb.BuildSummary) {
    showToast(
      `Delete "${b.name}"? This removes the build, its gearset and its run history, and cannot be undone.`,
      'error',
      [{ label: 'Delete', onClick: () => confirmDeleteBuild(b) }]
    );
  }

  async function confirmDeleteBuild(b: appdb.BuildSummary) {
    try {
      await DeleteBuild(b.uuid);
      await refreshBuilds();
      showToast(`Deleted "${b.name}".`, 'info');
    } catch (e) {
      console.error(e);
      showToast('Could not delete that build: ' + e, 'error');
    }
  }

  async function openBuild(uuid: string) {
    if (!uuid) return;
    $isOptimizing = true;
    try {
      const loaded = await LoadBuild(uuid);
      $configStore = migrateLegacyConfig(
        mainModels.OptimizationPayload.createFrom({
          ...$configStore,
          ...loaded.config,
          calculate_only: false,
        })
      );
      if (loaded.orphans?.length) {
        const names = loaded.orphans.map((o) => o.name).join(', ');
        showToast(
          `This build references ${loaded.orphans.length} item(s) that are no longer in the catalog: ${names}. Everything else loaded normally.`,
          'info'
        );
      }
    } catch (e) {
      console.error(e);
      showToast('Failed to load build: ' + e, 'error');
      $isOptimizing = false;
      return;
    }
    $resultStore = null as any;
    $hydratedSlots = new Set();
    $hydratedFiligreeBuckets = new Set();
    $isOptimizing = false;
    showBuildBrowser = false;
    await calculateStats();
    await refreshBuilds();
    await refreshRunHistory();
  }

  async function loadGearset() {
    const file = await pickFile('.ddogearset,.json');
    if (!file) return;
    try {
      const rawText = await readTextFile(file);
      try {
        const checksumResult = await VerifyGearsetChecksum(rawText);
        if (checksumResult.hasChecksum && !checksumResult.valid) {
          showToast(
            "This gearset file's content does not match its saved checksum — " +
              'it may have been modified outside the app since it was saved. ' +
              'Loaded anyway, but double-check it before trusting it.',
            'error'
          );
        }
      } catch (e) {
        console.error('Failed to verify gearset checksum', e);
      }

      try {
        const outcome = await ImportGearsetContent(file.name, rawText);
        if (outcome.status === 'imported') {
          await refreshBuilds();
        }
      } catch (e) {
        console.error('Failed to import gearset into storage', e);
        showToast('Loaded, but could not save this to your builds: ' + e, 'error');
      }

      const data = JSON.parse(rawText);
      $hydratedSlots = new Set();
      $hydratedFiligreeBuckets = new Set();
      if (data.config && data.result) {
        const loadedConfig = { ...$configStore, ...data.config, calculate_only: false };
        $configStore = migrateLegacyConfig(loadedConfig);
        $resultStore = data.result;

        try {
          const currentVersion = await GetAppVersion();
          const savedVersion = data.app_version as string | undefined;
          if (savedVersion !== currentVersion) {
            const desc = savedVersion
              ? `saved with version ${savedVersion}`
              : 'saved before version tracking existed';
            showToast(
              `This gearset was ${desc} — you're running ${currentVersion}. Fixes since then may not be reflected.`,
              'info',
              [{ label: 'Update Saved File', onClick: () => saveGearset() }]
            );
          }
        } catch (e) {
          console.error('Failed to check app version', e);
        }
      } else if (data.gearSet) {
        $resultStore = data;
        $configStore.pre_equipped = { ...data.gearSet };
      } else {
        $resultStore = {
          success: true,
          timeTaken: 0,
          gearSet: data,
          realizedStats: {},
          activeSets: [],
          filigrees: {},
        } as unknown as main.ResultPayload;
        $configStore.pre_equipped = { ...data };
      }

      await calculateStats();
    } catch (e) {
      console.error('Failed to parse gearset file');
      showToast('Failed to load gearset file: ' + e, 'error');
    }
  }

  async function calculateStats() {
    $isOptimizing = true;
    try {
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
      const res = await withTimeout(
        RecalculateGearset(buildRecalculationRequest($configStore)),
        solveTimeoutMs($configStore.max_search_time),
        'Recalculation'
      );
      if (res && res.success) {
        $resultStore = res;
        showToast('Gearset loaded and stats recalculated.', 'success');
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

  async function saveGearset() {
    try {
      const resultToSave = $resultStore ?? mainModels.ResultPayload.createFrom({ success: false, timeTaken: 0, gearSet: {} });
      const path = await SaveGearset($configStore, resultToSave);
      await refreshBuilds();
      await refreshRunHistory();
      showToast('Saved. Exported a copy to ' + path, 'success');
    } catch (e) {
      console.error(e);
      showToast('Failed to save gearset: ' + e, 'error');
    }
  }

  function formatDelta(v: number): string {
    const rounded = Math.round(v * 100) / 100;
    return rounded > 0 ? `+${rounded}` : String(rounded);
  }

  $: paradigmEntries = baseSolveResult?.paradigmComparison
    ? Object.entries(baseSolveResult.paradigmComparison)
    : [];
</script>

<div class="vellum h-full flex flex-col overflow-y-auto p-4 space-y-4">
  <div class="shrink-0">
    <div class="flex items-center justify-between gap-3 flex-wrap">
      <h2 class="panel-title text-sm">Vellum Summary Scroll</h2>
      <div class="flex items-center flex-wrap gap-1.5">
        <input
          id="gearset-name-input"
          type="text"
          bind:value={$configStore.gearset_name}
          class="w-32 rounded border border-carved bg-void/50 px-2 py-1 text-xs text-vellum placeholder:text-steel/50 focus:outline-none focus:ring-1 focus:ring-ring"
          placeholder="Gearset name"
        />
        <button
          on:click={toggleBuildBrowser}
          disabled={$isOptimizing}
          title="Browse the builds saved in your database"
          class="px-2 py-1 text-[11px] rounded border border-carved transition-all disabled:opacity-50
                 {showBuildBrowser ? 'bg-gold/20 text-gold' : 'bg-carved/60 text-vellum hover:bg-carved hover:shadow-press'}"
        >{showBuildBrowser ? 'Close DB' : 'Open DB'}</button>
        <button
          on:click={loadGearset}
          disabled={$isOptimizing}
          class="px-2 py-1 text-[11px] rounded border border-carved bg-carved/60 text-vellum hover:bg-carved hover:shadow-press transition-all disabled:opacity-50 flex items-center gap-1"
        >
          {#if $isOptimizing}
            <span class="h-2.5 w-2.5 animate-spin rounded-full border-2 border-current border-t-transparent"></span>
          {/if}
          Load
        </button>
        {#if hasSuggestion}
          <button
            on:click={acceptAll}
            disabled={$isOptimizing}
            title="Replace your equipped gear with what the solver proposed"
            class="px-2 py-1 text-[11px] rounded border border-carved bg-carved/60 text-vellum hover:bg-carved hover:shadow-press transition-all disabled:opacity-50"
          >Accept All</button>
        {/if}
        {#if $resultStore && hasSuggestion}
          <button
            type="button"
            on:click={() => (swapModalOpen = true)}
            disabled={$isOptimizing}
            class="px-2 py-1 text-[11px] rounded border border-vitality/50 bg-vitality/15 text-vitality hover:bg-vitality/25 transition-colors disabled:opacity-50"
            title="Find the best 1–6 slot upgrade starting from the current gearset"
          >Swap Set…</button>
          <button
            type="button"
            on:click={pinCurrentBuild}
            class="px-2 py-1 text-[11px] rounded border border-gold/40 bg-gold/10 text-gold hover:bg-gold/20 transition-colors"
            title="Pin the current build as Variant A to compare against other solutions"
          >Pin A</button>
        {/if}
        {#if $pinnedVariantStore && $resultStore && hasSuggestion}
          <button
            type="button"
            on:click={compareAgainstPinned}
            class="px-2 py-1 text-[11px] rounded border border-arcane/50 bg-arcane/15 text-arcane hover:bg-arcane/25 transition-colors"
          >Compare vs {$pinnedVariantStore.label}</button>
          <button
            type="button"
            on:click={() => ($pinnedVariantStore = null)}
            class="px-1.5 py-1 text-[11px] rounded border border-carved text-steel hover:text-crimson"
            title="Clear pinned comparison snapshot"
          >&times;</button>
        {/if}
        <button
          type="button"
          on:click={() => (ddoBuildModalOpen = true)}
          disabled={$isOptimizing}
          title="Import from or export to DDOBuilderV2 (.DDOBuild / clipboard)"
          class="px-2 py-1 text-[11px] rounded border border-carved bg-carved/60 text-vellum hover:bg-carved hover:shadow-press transition-all disabled:opacity-50"
        >DDOBuild…</button>
        <button
          type="button"
          on:click={() => (shareModalOpen = true)}
          disabled={$isOptimizing}
          title="Copy or import a compact Discord Share Code (DDOGS1)"
          class="px-2 py-1 text-[11px] rounded border border-carved bg-carved/60 text-vellum hover:bg-carved hover:shadow-press transition-all disabled:opacity-50"
        >Share…</button>
        <button
          type="button"
          on:click={() => (ladderModalOpen = true)}
          disabled={$isOptimizing}
          title="Solve Heroic -> Epic -> Cap leveling milestones in one pass"
          class="px-2 py-1 text-[11px] rounded border border-gold/40 bg-gold/10 text-gold hover:bg-gold/20 transition-colors disabled:opacity-50"
        >Ladder…</button>
        <button
          on:click={saveGearset}
          disabled={$isOptimizing}
          class="px-2 py-1 text-[11px] rounded bg-arcane text-white hover:bg-arcane/85 transition-colors disabled:opacity-50"
        >Save</button>
      </div>
    </div>
    <p class="text-[11px] text-steel mt-1">A complete overview of all prioritized and granted effects.</p>
    <div class="gold-rule my-3"></div>
  </div>

  {#if showBuildBrowser}
    <div class="flex-1 min-h-0">
      {#if builds.length === 0}
        <div class="flex flex-col items-center justify-center h-64 text-center">
          <h3 class="text-lg font-medium text-foreground">No saved builds</h3>
          <p class="text-sm text-muted-foreground max-w-sm mt-1">
            Press Save to store the current build, or Load to import a .ddogearset file.
          </p>
        </div>
      {:else}
        <table class="w-full text-left text-xs">
          <thead class="text-[10px] uppercase tracking-wider text-steel/70">
            <tr class="border-b border-carved">
              <th class="py-1.5 pr-2 font-medium">Name</th>
              <th class="py-1.5 pr-2 font-medium">Created</th>
              <th class="py-1.5 pr-2 font-medium">Build</th>
              <th class="py-1.5 pr-2 font-medium text-right">Slots</th>
              <th class="py-1.5 font-medium text-right">Actions</th>
            </tr>
          </thead>
          <tbody>
            {#each builds as b (b.uuid)}
              <tr class="border-b border-carved/40 hover:bg-carved/30">
                <td class="py-1.5 pr-2 text-vellum">
                  {b.name}
                  {#if b.orphanCount}
                    <span class="ml-1 text-crimson" title="{b.orphanCount} item(s) are no longer in the catalog">(!)</span>
                  {/if}
                </td>
                <td class="py-1.5 pr-2 text-steel">{formatWhen(b.createdAt)}</td>
                <td class="py-1.5 pr-2 text-steel">{b.buildType}{b.weaponStyle ? ` · ${b.weaponStyle}` : ''}</td>
                <td class="py-1.5 pr-2 text-steel text-right">{b.slotCount}</td>
                <td class="py-1.5 text-right whitespace-nowrap">
                  <button
                    on:click={() => openBuild(b.uuid)}
                    disabled={$isOptimizing}
                    class="px-2 py-0.5 rounded border border-carved bg-carved/60 text-vellum hover:bg-carved transition-all disabled:opacity-50"
                  >Load</button>
                  <button
                    on:click={() => deleteBuild(b)}
                    disabled={$isOptimizing}
                    class="ml-1 px-2 py-0.5 rounded border border-transparent text-steel hover:text-crimson hover:border-carved transition-colors disabled:opacity-50"
                  >Delete</button>
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      {/if}
    </div>
  {:else if resultFresh}
    {#if baseSolveResult && ((baseSolveResult.alternativeGearsets?.length ?? 0) > 0 || paradigmEntries.length > 0)}
      <div class="rounded border border-gold/30 bg-void/50 p-3 space-y-2.5">
        <div class="text-[10px] font-semibold uppercase tracking-wider text-gold">
          Solved Variants &amp; Build Strategies
        </div>

        {#if (baseSolveResult.alternativeGearsets?.length ?? 0) > 0}
          <div class="flex flex-wrap items-center gap-2">
            <button
              type="button"
              on:click={() => applyVariant('rank:1', baseSolveResult)}
              class="px-2.5 py-1 text-xs rounded border transition-colors {activeVariantKey === 'rank:1' ? 'border-gold bg-gold/20 text-gold font-medium' : 'border-carved text-steel hover:text-vellum'}"
            >Rank #1 (Primary)</button>

            {#each baseSolveResult.alternativeGearsets ?? [] as alt (alt.rank)}
              {@const key = `rank:${alt.rank}`}
              <div class="inline-flex items-center rounded border overflow-hidden {activeVariantKey === key ? 'border-gold bg-gold/15' : 'border-carved bg-obsidian/40'}">
                <button
                  type="button"
                  on:click={() => applyVariant(key, alt)}
                  class="px-2.5 py-1 text-xs transition-colors {activeVariantKey === key ? 'text-gold font-medium' : 'text-steel hover:text-vellum'}"
                >Rank #{alt.rank} ({alt.changedSlots ?? 0} diff)</button>
                <button
                  type="button"
                  on:click={() => {
                    if (baseSolveResult) {
                      openCompare(
                        'Rank #1',
                        baseSolveResult,
                        `Rank #${alt.rank}`,
                        buildPayloadFromVariant(alt, baseSolveResult)
                      );
                    }
                  }}
                  class="px-2 py-1 text-[10px] border-l border-carved text-arcane hover:bg-arcane/15 transition-colors"
                  title="Compare Rank #1 against Rank #{alt.rank}"
                >Compare</button>
              </div>
            {/each}
          </div>
        {/if}

        {#if paradigmEntries.length > 0}
          <div class="grid grid-cols-1 sm:grid-cols-3 gap-2">
            {#each paradigmEntries as [pkey, pval] (pkey)}
              {@const key = `paradigm:${pkey}`}
              <div class="rounded border p-2 text-xs space-y-1 {activeVariantKey === key ? 'border-gold bg-gold/10' : 'border-carved bg-void/40'}">
                <div class="flex items-center justify-between gap-1">
                  <span class="font-medium text-vellum">{pval.label || pkey}</span>
                  {#if !pval.feasible}
                    <span class="text-[10px] text-crimson">Infeasible</span>
                  {:else}
                    <span class="text-[10px] text-steel">{(pval.activeSets ?? []).length} sets</span>
                  {/if}
                </div>
                {#if pval.feasible}
                  {#if pval.statDeltas && Object.keys(pval.statDeltas).length > 0}
                    <div class="flex flex-wrap gap-x-2 gap-y-0.5 text-[10px]">
                      {#each Object.entries(pval.statDeltas).slice(0, 4) as [s, d]}
                        <span class={Number(d) > 0 ? 'text-vitality' : Number(d) < 0 ? 'text-crimson' : 'text-steel'}>
                          {labelForStat(s)}: {formatDelta(Number(d))}
                        </span>
                      {/each}
                    </div>
                  {/if}
                  <div class="flex items-center gap-1.5 pt-1">
                    <button
                      type="button"
                      on:click={() => applyVariant(key, pval)}
                      class="px-2 py-0.5 text-[10px] rounded border border-carved text-vellum hover:border-gold hover:text-gold transition-colors"
                    >{activeVariantKey === key ? 'Active' : 'Inspect'}</button>
                    <button
                      type="button"
                      on:click={() => {
                        if (baseSolveResult) {
                          openCompare(
                            'Primary (#1)',
                            baseSolveResult,
                            pval.label || pkey,
                            buildPayloadFromVariant(pval, baseSolveResult)
                          );
                        }
                      }}
                      class="px-2 py-0.5 text-[10px] rounded border border-arcane/40 text-arcane hover:bg-arcane/15 transition-colors"
                    >Compare</button>
                  </div>
                {/if}
              </div>
            {/each}
          </div>
        {/if}
      </div>
    {/if}

    {#if $resultStore?.swapSummary}
      {@const ss = $resultStore.swapSummary}
      <div class="rounded border border-vitality/40 bg-vitality/10 px-3 py-2 text-xs text-vellum space-y-1">
        <div class="font-semibold text-vitality uppercase tracking-wider text-[10px]">
          Swap-Set Result — {ss.swappedCount ?? 0} slot(s) changed
        </div>
        {#if (ss.changedSlots ?? []).length > 0}
          <p class="text-[11px]">
            Changed: <span class="text-gold font-medium">{(ss.changedSlots ?? []).join(', ')}</span>
          </p>
        {/if}
        {#if (ss.preservedSets ?? []).length > 0}
          <p class="text-[10px] text-steel">Preserved sets: {(ss.preservedSets ?? []).join(', ')}</p>
        {/if}
      </div>
    {/if}

    {#if $resultStore?.warnings && $resultStore.warnings.length > 0}
      <div class="rounded border border-gold/40 bg-gold/10 px-3 py-2 text-xs text-vellum space-y-1">
        <div class="font-semibold text-gold uppercase tracking-wider text-[10px]">Solver Notices</div>
        <ul class="list-disc pl-4 space-y-0.5 text-[11px] text-vellum/90">
          {#each $resultStore.warnings as w}
            <li>{#if w.slot}<span class="font-medium text-gold">{w.slot}:</span> {/if}{w.message}</li>
          {/each}
        </ul>
      </div>
    {/if}

    <!-- Active Sets and Filigrees Summary -->
    <div class="grid grid-cols-1 xl:grid-cols-2 gap-4">
      {#if activeSetRows.length > 0}
        <div>
          <h4 class="panel-title text-xs mb-2">Active Set Bonuses</h4>
          <ul class="space-y-1">
            {#each activeSetRows as row}
              {@const total = setTierMax[row.name] || row.active}
              {@const equivItems = $resultStore?.equivalentSetMembers?.[row.name] ?? []}
              <li class="space-y-1">
                <div class="flex items-start gap-2">
                  <span class="flex gap-[3px] pt-[5px] shrink-0" aria-hidden="true">
                    {#each Array(total) as _, i}
                      <span class="pip {i < row.active ? 'pip-lit' : 'pip-dim'}"></span>
                    {/each}
                  </span>
                  <span class="text-xs text-vellum leading-snug">
                    {row.name}
                    <span class="text-steel">({row.active}/{total})</span>
                    {#if equivItems.length > 0}
                      <button
                        type="button"
                        on:click={() => (expandedSetAltName = expandedSetAltName === row.name ? null : row.name)}
                        class="ml-1.5 text-[10px] text-gold/80 hover:text-gold underline"
                        title="Other eligible items that also belong to this set"
                      >{expandedSetAltName === row.name ? 'hide pieces' : `${equivItems.length} other piece${equivItems.length === 1 ? '' : 's'}`}</button>
                    {/if}
                  </span>
                </div>
                {#if expandedSetAltName === row.name && equivItems.length > 0}
                  <ul class="ml-5 pl-2 border-l border-carved text-[10px] text-steel space-y-0.5">
                    {#each equivItems as altItem}
                      <li>{altItem}</li>
                    {/each}
                  </ul>
                {/if}
              </li>
            {/each}
          </ul>
        </div>
      {/if}

      {#if $resultStore?.filigrees && (($resultStore.filigrees.weapon && $resultStore.filigrees.weapon.length > 0) || ($resultStore.filigrees.artifact && $resultStore.filigrees.artifact.length > 0))}
        <div>
          <h4 class="panel-title text-xs mb-2">Granted Filigrees</h4>
          {#if $resultStore.filigrees.weapon && $resultStore.filigrees.weapon.length > 0}
            <div class="mb-2">
              <span class="text-[10px] font-semibold text-steel uppercase tracking-wider">Weapon</span>
              <ul class="text-[11px] leading-snug text-vellum/90">
                {#each $resultStore.filigrees.weapon as f}
                  <li class="truncate" title={f}>{f}</li>
                {/each}
              </ul>
            </div>
          {/if}
          {#if $resultStore.filigrees.artifact && $resultStore.filigrees.artifact.length > 0}
            <div>
              <span class="text-[10px] font-semibold text-steel uppercase tracking-wider">Minor Artifact</span>
              <ul class="text-[11px] leading-snug text-vellum/90">
                {#each $resultStore.filigrees.artifact as f}
                  <li class="truncate" title={f}>{f}</li>
                {/each}
              </ul>
            </div>
          {/if}
        </div>
      {/if}

      {#if $resultStore?.freeAugmentSlots && Object.keys($resultStore.freeAugmentSlots).length > 0}
        <div>
          <h4 class="panel-title text-xs mb-2">Open Augment Sockets</h4>
          <div class="flex flex-wrap gap-1.5">
            {#each Object.entries($resultStore.freeAugmentSlots).sort(([a], [b]) => a.localeCompare(b)) as [color, count]}
              <span class="rounded border border-carved bg-void/60 px-2 py-0.5 text-[11px] text-vellum">
                {color}: <strong class="text-gold">{count}</strong>
              </span>
            {/each}
          </div>
        </div>
      {/if}
    </div>

    <div class="h-px bg-border/50 w-full my-4"></div>

    <TierReport />

    <!-- Optimized Priority Targets -->
    <section class="space-y-4">
      <h3 class="text-lg font-semibold flex items-center text-primary">
        <svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="mr-2"><path d="m12 14 4-4"/><path d="M3.34 19a10 10 0 1 1 17.32 0"/></svg>
        Optimized Priority Targets
      </h3>
      <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
        {#each sortedPriorities as { stat, tier, cap, min_floor }, i}
          {@const val = Number($resultStore?.realizedStats?.[stat] ?? 0)}
          {@const pct = cap ? Math.min(100, Math.round((val / cap) * 100)) : 0}
          {@const details = effectDetails(stat)}
          {@const expanded = expandedPriorityStat === stat}
          <div class="p-4 rounded-lg bg-card border border-border relative overflow-hidden group hover:border-primary/50 transition-colors">
            <div class="text-xs text-muted-foreground font-medium mb-1 uppercase tracking-wider flex justify-between">
              <span>Priority #{i + 1}</span>
              <span class="text-primary/80">Tier {tier}{cap ? ` · cap ${cap}` : ''}{min_floor ? ` · min ${min_floor}` : ''}</span>
            </div>
            <div class="text-base font-semibold leading-tight mb-1 text-foreground pr-4 truncate" title={stat}>
              {labelForStat(stat)}
            </div>
            <div class="flex items-baseline justify-between gap-2">
              <div class="text-2xl font-bold text-primary">
                {val}{#if cap}<span class="text-xs font-normal text-steel"> / {cap}</span>{/if}
              </div>
              {#if details.length > 0}
                <button
                  type="button"
                  on:click={() => (expandedPriorityStat = expanded ? null : stat)}
                  class="text-[10px] text-steel hover:text-gold underline"
                >{expanded ? 'Hide sources' : `${details.length} source${details.length === 1 ? '' : 's'}`}</button>
              {/if}
            </div>

            {#if cap && cap > 0}
              <div class="mt-2 h-1.5 w-full rounded-full bg-carved overflow-hidden">
                <div
                  class="h-full transition-all {val >= cap ? 'bg-vitality' : 'bg-gold'}"
                  style="width: {pct}%"
                ></div>
              </div>
            {/if}

            {#if expanded && details.length > 0}
              <ul class="mt-2.5 pt-2 border-t border-carved/70 space-y-1 text-[11px]">
                {#each details as d}
                  <li class="flex justify-between gap-2 text-steel">
                    <span class="truncate">
                      <span class="text-vellum font-mono">{d.value}</span>
                      <span class="text-gold/90 ml-1">{d.bonusType || 'Untyped'}</span>
                      {#if d.sourceName}<span class="ml-1">— {d.sourceName}</span>{/if}
                    </span>
                    <span class="shrink-0 text-[10px] italic text-steel/70">{locateSource(d.sourceName ?? null).split(' — ')[0]}</span>
                  </li>
                {/each}
              </ul>
            {/if}
          </div>
        {/each}
      </div>
    </section>

    <div class="h-px bg-border/50 w-full my-4"></div>

    <!-- Split Duplicated Stat Sources: Wasted Overlaps vs Complementary -->
    {#if wastedOverlaps.length > 0}
      <section class="space-y-3">
        <h3 class="text-lg font-semibold flex items-center text-crimson">
          <svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="mr-2"><path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z"/><line x1="12" y1="9" x2="12" y2="13"/><line x1="12" y1="17" x2="12.01" y2="17"/></svg>
          Wasted Bonus Overlaps ({wastedOverlaps.length})
        </h3>
        <p class="text-xs text-muted-foreground">
          Non-stacking bonus types appearing more than once on the same stat, or totals exceeding a configured gear cap.
        </p>
        <div class="space-y-1">
          {#each wastedOverlaps as item (item.stat)}
            <Accordion title="{item.label} — {item.overlapReasons.join(', ')}">
              <ul class="space-y-2 px-1 pb-2">
                {#each item.sources as src}
                  <li class="text-sm flex flex-col space-y-0.5 border-l-2 border-crimson/50 pl-3">
                    <div class="text-foreground font-medium flex items-baseline space-x-1.5">
                      <span class="text-crimson">{src.value}</span>
                      <span class="text-muted-foreground">{src.bonusType}</span>
                      {#if src.sourceName}
                        <span class="text-muted-foreground opacity-50">—</span>
                        <span>{src.sourceName}</span>
                      {/if}
                    </div>
                    <div class="text-xs text-muted-foreground italic">{src.slot}</div>
                  </li>
                {/each}
              </ul>
            </Accordion>
          {/each}
        </div>
      </section>
      <div class="h-px bg-border/50 w-full my-4"></div>
    {/if}

    {#if complementarySources.length > 0}
      <section class="space-y-3">
        <Accordion title="Complementary / Stacking Sources ({complementarySources.length})" persistKey="summary-complementary">
          <div class="space-y-1 pt-1">
            {#each complementarySources as item (item.stat)}
              <Accordion title="{item.label} ({item.sources.length})">
                <ul class="space-y-2 px-1 pb-2">
                  {#each item.sources as src}
                    <li class="text-sm flex flex-col space-y-0.5 border-l-2 border-primary/20 pl-3">
                      <div class="text-foreground font-medium flex items-baseline space-x-1.5">
                        <span class="text-primary">{src.value}</span>
                        <span class="text-muted-foreground">{src.bonusType}</span>
                        {#if src.sourceName}
                          <span class="text-muted-foreground opacity-50">—</span>
                          <span>{src.sourceName}</span>
                        {/if}
                      </div>
                      <div class="text-xs text-muted-foreground italic">{src.slot}</div>
                    </li>
                  {/each}
                </ul>
              </Accordion>
            {/each}
          </div>
        </Accordion>
      </section>
      <div class="h-px bg-border/50 w-full my-4"></div>
    {/if}

    <!-- Run History -->
    <section class="space-y-2">
      <Accordion title="Run History ({runHistory.length})" persistKey="summary-run-history">
        {#if runHistoryLoading}
          <p class="text-xs text-steel animate-pulse">Loading run history…</p>
        {:else if runHistory.length === 0}
          <p class="text-xs text-steel italic">No recorded solves for this gearset yet.</p>
        {:else}
          <div class="space-y-1.5">
            {#each runHistory as run (run.uuid)}
              <div class="rounded border border-carved bg-void/40">
                <button
                  type="button"
                  on:click={() => inspectRun(run)}
                  class="w-full px-3 py-2 flex items-center justify-between gap-2 text-xs hover:bg-carved/30 transition-colors"
                >
                  <span class="flex items-center gap-2">
                    <span class="rounded px-1.5 py-0.5 text-[10px] font-medium {run.succeeded ? 'bg-vitality/15 text-vitality' : 'bg-blood/20 text-crimson'}">
                      {run.succeeded ? 'OK' : 'Failed'}
                    </span>
                    <span class="text-vellum capitalize">{run.mode}</span>
                    <span class="text-steel font-mono">{run.seconds.toFixed(1)}s</span>
                  </span>
                  <span class="text-[11px] text-steel">{formatWhen(run.ranAt)}{run.catalogCommit ? ` · ${run.catalogCommit.slice(0, 7)}` : ''}</span>
                </button>
                {#if selectedRunUuid === run.uuid}
                  <div class="px-3 pb-2.5 pt-1 border-t border-carved/70 text-[11px] space-y-1.5">
                    {#if loadingRunDetail}
                      <p class="text-steel animate-pulse">Loading run outcome…</p>
                    {:else if selectedRunDetail}
                      {#if selectedRunDetail.activeSets?.length}
                        <p class="text-steel"><span class="text-vellum font-medium">Sets:</span> {selectedRunDetail.activeSets.join(', ')}</p>
                      {/if}
                      {#if selectedRunDetail.realizedStats && Object.keys(selectedRunDetail.realizedStats).length > 0}
                        <div class="flex flex-wrap gap-2">
                          {#each Object.entries(selectedRunDetail.realizedStats) as [stat, val]}
                            <span class="rounded border border-carved bg-obsidian/60 px-1.5 py-0.5 text-vellum">
                              {labelForStat(stat)}: <span class="text-gold font-mono">{val}</span>
                            </span>
                          {/each}
                        </div>
                      {:else if run.errorMessage}
                        <p class="text-crimson">{run.errorMessage}</p>
                      {/if}
                    {/if}
                  </div>
                {/if}
              </div>
            {/each}
          </div>
        {/if}
      </Accordion>
    </section>

    <div class="h-px bg-border/50 w-full my-4"></div>

    <!-- All Effects Section -->
    <section class="space-y-4 flex-1">
      <h3 class="text-lg font-semibold flex items-center">
        <svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="mr-2"><polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"/></svg>
        All Granted Effects
      </h3>

      {#if groupedEffects.length === 0}
        <p class="text-sm text-muted-foreground italic">No effects data available. Did you run the optimizer?</p>
      {:else}
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-x-4 gap-y-5">
          {#each groupedEffects as [statName, sources]}
            <div class="flex flex-col space-y-2">
              <h4 class="font-medium text-foreground text-sm border-b border-border/40 pb-1">{statName}</h4>
              <ul class="space-y-1">
                {#each sources as source, idx}
                  {@const key = `${statName}::${idx}`}
                  <li class="text-xs">
                    <button
                      type="button"
                      class="w-full text-left text-muted-foreground flex items-baseline hover:text-foreground transition-colors"
                      on:click={() => toggleSourceDetail(key)}
                      aria-expanded={expandedSourceKey === key}
                    >
                      <span class="w-2 h-2 rounded-full bg-primary/40 mr-2 flex-shrink-0"></span>
                      {source}
                    </button>
                    {#if expandedSourceKey === key}
                      <div class="ml-4 mt-0.5 text-[11px] text-primary/80 italic">
                        {locateSource(effectDetails(statName)[idx]?.sourceName ?? null)}
                      </div>
                    {/if}
                  </li>
                {/each}
              </ul>
            </div>
          {/each}
        </div>
      {/if}
    </section>
  {:else if hasEquippedGear}
    <section class="space-y-4">
      <h3 class="text-lg font-semibold flex items-center text-primary">
        <svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="mr-2"><path d="m12 14 4-4"/><path d="M3.34 19a10 10 0 1 1 17.32 0"/></svg>
        Running Stat Totals
      </h3>
      <p class="text-xs text-steel italic">
        Estimated from equipped items (bonus-type stacking applied). Click Calculate for exact values including set bonuses and augments.
      </p>
      {#if liveStats.length > 0}
        <div class="grid grid-cols-2 gap-1.5">
          {#each liveStats as { stat, total } (stat)}
            <div class="flex justify-between items-baseline px-3 py-1.5 rounded bg-card/40 border border-border/50 text-sm">
              <span class="text-foreground truncate mr-2">{stat}</span>
              <span class="font-semibold text-primary tabular-nums shrink-0">{total}</span>
            </div>
          {/each}
        </div>
      {:else}
        <p class="text-sm text-muted-foreground animate-pulse">Loading stats…</p>
      {/if}
    </section>
  {:else}
    <div class="flex flex-col items-center justify-center h-64 text-center">
      <svg xmlns="http://www.w3.org/2000/svg" width="48" height="48" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1" stroke-linecap="round" stroke-linejoin="round" class="text-muted-foreground mb-4 opacity-50"><rect width="18" height="18" x="3" y="3" rx="2"/><path d="M3 9h18"/><path d="M9 21V9"/></svg>
      <h3 class="text-lg font-medium text-foreground">No Gearset Computed</h3>
      <p class="text-sm text-muted-foreground max-w-sm mt-1">Run the auto-solver or load a layout in the Gearset Editor to view the breakdown.</p>
    </div>
  {/if}
</div>

<VariantCompare
  bind:open={compareOpen}
  labelA={compareLabelA}
  resultA={compareResultA}
  labelB={compareLabelB}
  resultB={compareResultB}
  on:close={() => (compareOpen = false)}
/>

<SwapSetModal
  open={swapModalOpen}
  baseEquipped={$resultStore?.gearSet ?? $configStore.pre_equipped ?? {}}
  activeSets={$resultStore?.activeSets ?? []}
  onclose={() => (swapModalOpen = false)}
  onapply={applySwapResult}
/>

<DDOBuildModal
  open={ddoBuildModalOpen}
  initialFilePath={ddoBuildInitialPath}
  onclose={() => {
    ddoBuildModalOpen = false;
    ddoBuildInitialPath = null;
  }}
/>

<ShareCodeModal
  open={shareModalOpen}
  onclose={() => (shareModalOpen = false)}
/>

<LevelingLadderModal
  open={ladderModalOpen}
  onclose={() => (ladderModalOpen = false)}
/>
