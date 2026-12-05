<script lang="ts">
  import {
    configStore,
    statSetUndoSnapshot,
    flashStats,
    showToast,
  } from '$lib/store';
  import {
    ARCHETYPE_PRESETS,
    ARCHETYPE_ELEMENTS,
    ARCHETYPE_SCHOOLS,
    MAIN_STAT_OPTIONS,
    weaponTypesForMartialStyle,
    composeArchetypePriorities,
    applyArchetypePriorities,
    type ArchetypePreset,
  } from '$lib/data/archetypes';
  import { labelForStat } from '$lib/data/statTaxonomy';
  import { hydrateLanes, cloneLanes, serializePriorities, type Tier } from '$lib/data/statPriorities';

  let selectedId: string = ARCHETYPE_PRESETS[0].id;
  let selectedElements: string[] = [];
  let selectedSchools: string[] = [];
  let selectedMainStat: string = ARCHETYPE_PRESETS[0].defaultMainStat;
  let selectedDamageType: string = ARCHETYPE_PRESETS[0].weaponDamageType ?? '';
  let selectedWeaponType: string = ARCHETYPE_PRESETS[0].weaponType ?? '';
  let selectedOffhandStyle: string = ARCHETYPE_PRESETS[0].offhandStyle ?? 'Empty';
  let selectedCasterWeaponStyle: string = 'Stick and Orb';
  let includeSpellLore = true;
  let includeSurvivability = true;
  let applyProfileDefaults = true;
  let lastSyncedBuildType = '';

  $: selectedPreset = ARCHETYPE_PRESETS.find((p) => p.id === selectedId) ?? ARCHETYPE_PRESETS[0];
  $: presetWeaponOptions = weaponTypesForMartialStyle(
    selectedPreset.buildType,
    selectedPreset.weaponStyle,
    Boolean(selectedPreset.swashbuckling)
  );

  // When the user switches top-level Build Type, default the visible archetype card to match.
  $: if ($configStore.build_type !== lastSyncedBuildType) {
    lastSyncedBuildType = $configStore.build_type;
    if (selectedPreset.buildType !== $configStore.build_type) {
      const match = ARCHETYPE_PRESETS.find((p) => p.buildType === $configStore.build_type);
      if (match) {
        selectPreset(match);
      }
    }
  }

  function selectPreset(preset: ArchetypePreset) {
    selectedId = preset.id;
    selectedMainStat = preset.defaultMainStat;
    selectedDamageType = preset.weaponDamageType ?? '';
    selectedWeaponType = preset.weaponType ?? '';
    selectedOffhandStyle = preset.offhandStyle ?? 'Empty';
    selectedCasterWeaponStyle = preset.buildType === 'Caster' ? preset.weaponStyle : 'Stick and Orb';
    selectedElements = [...(preset.defaultElements ?? [])];
    selectedSchools = [...(preset.defaultSchools ?? [])];
    includeSpellLore = Boolean(preset.isCaster || (preset.defaultElements?.length ?? 0) > 0);
  }

  function toggleItem(list: string[], value: string): string[] {
    return list.includes(value) ? list.filter((v) => v !== value) : [...list, value];
  }

  function syncBuildProfile(preset: ArchetypePreset) {
    $configStore.build_type = preset.buildType;
    $configStore.weapon_style =
      preset.buildType === 'Caster' ? selectedCasterWeaponStyle : preset.weaponStyle;
    $configStore.offhand_style =
      preset.weaponStyle === 'Single Weapon Fighting'
        ? selectedOffhandStyle
        : (preset.offhandStyle ?? ($configStore.offhand_style || 'Empty'));
    $configStore.swashbuckling = Boolean(preset.swashbuckling);
    $configStore.weapon_damage_type = preset.buildType === 'Melee' ? selectedDamageType : '';
    $configStore.weapon_type = preset.buildType !== 'Caster' ? selectedWeaponType : '';
    $configStore.require_centered = Boolean(preset.requireCentered);
    if (preset.armorRestriction) {
      $configStore.armor_restriction = preset.armorRestriction;
      const armorMap: Record<string, string[]> = {
        Cloth: ['Cloth'],
        Light: ['Light Armor'],
        Medium: ['Medium Armor'],
        Heavy: ['Heavy Armor'],
        Docent: ['Docent'],
      };
      $configStore.armor_restrictions = armorMap[preset.armorRestriction] ?? [];
    }
    $configStore.runearm_use =
      Boolean(preset.runearmUse) ||
      (preset.buildType === 'Caster' &&
        (selectedCasterWeaponStyle === 'Stick and Runearm' ||
          selectedCasterWeaponStyle === 'Crossbow and Runearm')) ||
      (preset.weaponStyle === 'Single Weapon Fighting' && selectedOffhandStyle === 'Runearm');
  }

  function runApply(mode: 'merge' | 'replace') {
    const previous = ($configStore.stat_priorities ?? []).map((e) => ({ ...e }));

    if (applyProfileDefaults) {
      syncBuildProfile(selectedPreset);
    }

    const desired = composeArchetypePriorities({
      archetype: selectedPreset,
      elements: selectedElements,
      schools: selectedSchools,
      mainStat: selectedMainStat,
      includeSpellLore,
      includeSurvivability,
    });

    const outcome = applyArchetypePriorities(previous, desired, mode);
    $configStore.stat_priorities = outcome.next;
    $statSetUndoSnapshot = previous;

    if (outcome.existingStats.length > 0) {
      flashStats(outcome.existingStats);
    }

    const summary =
      mode === 'replace'
        ? `Replaced priorities with ${selectedPreset.name} (${outcome.placed.length} stats).`
        : outcome.conflicts.length > 0
          ? `Added ${outcome.placed.length} stats from ${selectedPreset.name}; kept ${outcome.conflicts.map((c) => `${labelForStat(c.stat)} (T${c.existingTier})`).join(', ')} in existing tiers.`
          : `Applied ${selectedPreset.name} (+${outcome.placed.length} stats).`;

    showToast(summary, 'info', [
      {
        label: 'Undo',
        onClick: () => {
          if ($statSetUndoSnapshot) {
            $configStore.stat_priorities = $statSetUndoSnapshot;
            $statSetUndoSnapshot = null;
          }
        },
      },
      ...(mode === 'merge'
        ? [
            {
              label: 'Replace All',
              onClick: () => {
                const lanes = hydrateLanes(desired);
                $configStore.stat_priorities = serializePriorities(cloneLanes(lanes));
                $statSetUndoSnapshot = previous;
              },
            },
          ]
        : []),
    ]);
  }
</script>

<div class="space-y-4">
  <div class="flex flex-wrap items-center justify-between gap-2">
    <p class="text-[11px] text-steel">
      Pick a DDO build template, set your main stat or spell element, and load a ready-made priority list into Tiers 1–5.
    </p>
    <label class="flex items-center gap-1.5 text-[11px] text-steel cursor-pointer select-none">
      <input
        type="checkbox"
        bind:checked={applyProfileDefaults}
        class="h-3.5 w-3.5 rounded border-carved text-gold focus:ring-gold"
      />
      <span>Sync weapon &amp; armor defaults</span>
    </label>
  </div>

  <!-- Archetype Cards -->
  <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-2">
    {#each ARCHETYPE_PRESETS as preset (preset.id)}
      {@const active = preset.id === selectedPreset.id}
      <button
        type="button"
        on:click={() => selectPreset(preset)}
        class="text-left rounded-md border p-2.5 transition-colors {active ? 'border-gold bg-gold/10 ring-1 ring-gold/40' : 'border-carved bg-void/40 hover:border-gold/50'}"
      >
        <div class="flex items-center justify-between gap-1.5">
          <span class="text-xs font-semibold text-vellum truncate">{preset.name}</span>
          <span class="shrink-0 rounded px-1.5 py-0.5 text-[9px] uppercase tracking-wider bg-carved/70 text-steel">{preset.buildType}</span>
        </div>
        {#if preset.mainHandLabel || preset.offhandLabel}
          <p class="mt-0.5 text-[10px] text-gold/85 truncate">
            {[preset.mainHandLabel ? `MH: ${preset.mainHandLabel}` : null, preset.offhandLabel ? `OH: ${preset.offhandLabel}` : null].filter(Boolean).join(' · ')}
          </p>
        {/if}
        <p class="mt-1 text-[10px] text-steel/85 leading-snug line-clamp-2">{preset.description}</p>
      </button>
    {/each}
  </div>

  <!-- Customization Drawer for the active archetype -->
  <div class="rounded-md border border-carved bg-void/50 p-3 space-y-3">
    <div class="grid grid-cols-1 md:grid-cols-2 gap-3 items-end">
      <div class="space-y-1">
        <label class="text-xs font-medium text-vellum" for="archetype-main-stat">Primary Ability Stat</label>
        <select
          id="archetype-main-stat"
          bind:value={selectedMainStat}
          class="flex h-9 w-full rounded-md border border-input bg-obsidian px-2.5 text-xs text-vellum focus:outline-none focus:border-gold"
        >
          <option value="">None</option>
          {#each MAIN_STAT_OPTIONS as stat}
            <option value={stat}>{stat}</option>
          {/each}
        </select>
      </div>

      <div class="flex flex-wrap items-center gap-4 text-xs text-steel">
        <label class="flex items-center gap-1.5 cursor-pointer select-none">
          <input
            type="checkbox"
            bind:checked={includeSurvivability}
            class="h-3.5 w-3.5 rounded border-carved text-gold focus:ring-gold"
          />
          <span>Add PRR/MRR/HP/Amp baseline</span>
        </label>
        {#if selectedPreset.isCaster || selectedElements.length > 0}
          <label class="flex items-center gap-1.5 cursor-pointer select-none">
            <input
              type="checkbox"
              bind:checked={includeSpellLore}
              class="h-3.5 w-3.5 rounded border-carved text-gold focus:ring-gold"
            />
            <span>Add Spell Lore &amp; Crit Damage</span>
          </label>
        {/if}
      </div>
    </div>

    {#if selectedPreset.buildType === 'Caster'}
      <div class="grid grid-cols-1 md:grid-cols-2 gap-3 pt-1 border-t border-carved/60">
        <div class="space-y-1">
          <label class="text-xs font-medium text-vellum" for="archetype-caster-style">Weapon &amp; Offhand Style</label>
          <select
            id="archetype-caster-style"
            bind:value={selectedCasterWeaponStyle}
            class="flex h-9 w-full rounded-md border border-input bg-obsidian px-2.5 text-xs text-vellum focus:outline-none focus:border-gold"
          >
            <option value="Stick and Orb">Stick and Orb</option>
            <option value="Stick and Shield">Stick and Shield (Buckler / Small / Large / Tower)</option>
            <option value="Dual Caster">Dual Caster (Two 1H Sticks)</option>
            <option value="Stick and Runearm">Stick and Runearm</option>
            <option value="Crossbow and Runearm">Crossbow and Runearm</option>
            <option value="Quarterstaff">Quarterstaff</option>
            <option value="Two-Handed Weapon">Two-Handed Weapon</option>
            <option value="Any">Any</option>
          </select>
        </div>
      </div>
    {:else if presetWeaponOptions.length > 0}
      <div class="grid grid-cols-1 md:grid-cols-2 gap-3 pt-1 border-t border-carved/60">
        <div class="space-y-1">
          <label class="text-xs font-medium text-vellum" for="archetype-weapon-type">Main-Hand Weapon (Exact)</label>
          <select
            id="archetype-weapon-type"
            bind:value={selectedWeaponType}
            class="flex h-9 w-full rounded-md border border-input bg-obsidian px-2.5 text-xs text-vellum focus:outline-none focus:border-gold"
          >
            <option value="">Any ({selectedPreset.weaponStyle})</option>
            {#each presetWeaponOptions as wt}
              <option value={wt}>{wt}</option>
            {/each}
          </select>
        </div>

        {#if selectedPreset.buildType === 'Melee'}
          <div class="space-y-1">
            <label class="text-xs font-medium text-vellum" for="archetype-damage-type">Main-Hand Weapon Damage Type</label>
            <select
              id="archetype-damage-type"
              bind:value={selectedDamageType}
              class="flex h-9 w-full rounded-md border border-input bg-obsidian px-2.5 text-xs text-vellum focus:outline-none focus:border-gold"
            >
              <option value="">Any</option>
              <option value="Slashing">Slashing (Longsword / Kukri / Falchion / Axe)</option>
              <option value="Piercing">Piercing (Dagger / Rapier / Shortsword / Pick)</option>
              <option value="Bludgeoning">Bludgeoning (Handwraps / Warhammer / Maul)</option>
            </select>
          </div>
        {/if}

        {#if selectedPreset.weaponStyle === 'Single Weapon Fighting'}
          <div class="space-y-1">
            <label class="text-xs font-medium text-vellum" for="archetype-offhand-style">Offhand Equipment</label>
            <select
              id="archetype-offhand-style"
              bind:value={selectedOffhandStyle}
              class="flex h-9 w-full rounded-md border border-input bg-obsidian px-2.5 text-xs text-vellum focus:outline-none focus:border-gold"
            >
              <option value="Empty">Empty Hand</option>
              <option value="Orb">Orb</option>
              <option value="Buckler">Buckler</option>
              <option value="Shield">Shield (Small / Large / Tower)</option>
              <option value="Runearm">Rune Arm</option>
            </select>
          </div>
        {:else if selectedPreset.buildType === 'Melee'}
          <div class="space-y-1">
            <span class="text-xs font-medium text-vellum block">Offhand Equipment</span>
            <p class="flex h-9 items-center rounded-md border border-carved/60 bg-obsidian/40 px-2.5 text-xs text-steel">
              {selectedPreset.offhandLabel ?? (selectedPreset.weaponStyle === 'Two Weapon Fighting' ? 'Offhand 1H Weapon' : 'None')}
            </p>
          </div>
        {/if}
      </div>
    {/if}

    {#if selectedPreset.isCaster || selectedElements.length > 0 || selectedSchools.length > 0}
      <div class="space-y-1.5">
        <span class="text-xs font-medium text-vellum">Elemental Damage / Healing Type</span>
        <div class="grid grid-cols-2 sm:grid-cols-4 md:grid-cols-7 gap-1.5">
          {#each ARCHETYPE_ELEMENTS as elem (elem.key)}
            {@const checked = selectedElements.includes(elem.key)}
            <label class="flex items-center gap-1.5 rounded border px-2 py-1 text-[11px] cursor-pointer transition-colors {checked ? 'border-gold/50 bg-gold/10 text-vellum' : 'border-carved/70 bg-obsidian/40 text-steel hover:border-carved'}">
              <input
                type="checkbox"
                {checked}
                on:change={() => (selectedElements = toggleItem(selectedElements, elem.key))}
                class="h-3 w-3 rounded border-carved text-gold"
              />
              <span class="truncate">{elem.label}</span>
            </label>
          {/each}
        </div>
      </div>

      <div class="space-y-1.5">
        <span class="text-xs font-medium text-vellum">Spell School DC(s)</span>
        <div class="grid grid-cols-2 sm:grid-cols-3 md:grid-cols-5 gap-1.5">
          {#each ARCHETYPE_SCHOOLS as sc (sc.stat)}
            {@const checked = selectedSchools.includes(sc.stat)}
            <label class="flex items-center gap-1.5 rounded border px-2 py-1 text-[11px] cursor-pointer transition-colors {checked ? 'border-gold/50 bg-gold/10 text-vellum' : 'border-carved/70 bg-obsidian/40 text-steel hover:border-carved'}">
              <input
                type="checkbox"
                {checked}
                on:change={() => (selectedSchools = toggleItem(selectedSchools, sc.stat))}
                class="h-3 w-3 rounded border-carved text-gold"
              />
              <span class="truncate">{sc.label}</span>
            </label>
          {/each}
        </div>
      </div>
    {/if}

    {#if selectedPreset.buildType === 'Caster'}
      <div class="pt-1 border-t border-carved/60">
        <label class="flex items-center gap-2 text-xs cursor-pointer">
          <input
            type="checkbox"
            bind:checked={$configStore.caster_restrict_weapon_families}
            class="h-3.5 w-3.5 rounded border-carved text-gold focus:ring-gold"
          />
          <span class="text-steel">Restrict caster weapons to craftable families (Dino Bone, Undying Age, Green Steel, Calamitous, Den of Vipers, Defiled Reliquary)</span>
        </label>
      </div>
    {/if}

    <div class="flex flex-wrap items-center gap-2 pt-1">
      <button
        type="button"
        on:click={() => runApply('merge')}
        class="px-3 py-1.5 text-xs font-medium rounded bg-arcane text-white hover:bg-arcane/90 transition-colors"
      >Add Missing Stats</button>
      <button
        type="button"
        on:click={() => runApply('replace')}
        class="px-3 py-1.5 text-xs font-medium rounded border border-gold/50 bg-gold/15 text-gold hover:bg-gold/25 transition-colors"
      >Apply &amp; Replace All</button>
    </div>
  </div>
</div>
