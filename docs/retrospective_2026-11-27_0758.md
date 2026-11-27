# CTO & Principal Architect Retrospective — DDO Gearset Optimizer (`goGearset`)

- **Timestamp:** `2026-11-27T07:58:20+08:00`
- **Repository Baseline:** `main` @ `61f95ef` (`AppVersion = "0.6.1"`) + 18 unstaged modified files in working tree
- **Dataset Baseline:** `catalog.db` (`catalog_version = 8`, `schema_version = 1`, `DDOBuilderV2` commit `dfd96c44`, version `2.0.0.87`)
- **Codebase Footprint:** ~25,490 LOC across Go (Wails v2), Python (PuLP/GLPK), ETL (stdlib Python), and Svelte 3/TypeScript (`app.go`: 1,931 LOC; `python/optimizer.py`: 2,709 LOC; `Summary.svelte`: 849 LOC; `ItemDetail.svelte`: 831 LOC)

---

## Executive Verdict

`goGearset` has already cleared the hardest conceptual hurdle in DDO tooling: it proved that **exact constrained optimization (MILP)** over a **deterministic, normalized SQLite catalog** produces genuinely optimal, non-obvious gearsets without trying to simulate every class and enhancement tree in DDO. The engineering rigor introduced in `0.5.0` and `0.5.1`—a dev-only ETL, a UUIDv5 identity registry with strict drift gates, a two-node `equipped` vs `suggested` storage model in `app.db`, a pure-arithmetic `recalculate` path, and parser-snapshot / oracle-differential regression gates—puts the codebase well ahead of typical community hobby tools.

**However, as of v0.6.1, the architecture has hit a clear structural ceiling across all four layers:**

1. **Efficiency:** The runtime is spending **10×–50× more CPU, RAM, disk, and binary weight** than the problem requires. Single-threaded GLPK 5.0 via file-based `.lp`/`.sol` I/O, an 88%-bloated MILP (34,947 variables where ~3,000 suffice), O(N²) Python model construction (2.5–5.6 s before GLPK starts), a 62 MB `catalog.db` that is **44.1% dead overflow slack**, and a startup path that writes 62 MB to `/tmp` on every launch just to read one integer all compound into slow solves, heavy binaries (95 MiB), and a 532 MiB `.git` directory.
2. **DDO Gearing Quality:** Several silent domain bugs are actively crippling gearsets *today*—most notably a filigree constraint that makes **all 155 filigree set tiers requiring 3–6 pieces unreachable**, stripping all **429 Rare filigree stacking bonuses**, locking standard/Colorless augments out of **3,625 dual-colour slots**, and stat-matching blindspots that miss **82% of PRR gear** (`PhysicalSheltering`/`Sheltering`) and **92% of school DC items** (`SchoolFocusNumber`).
3. **UI/UX/CX:** The interface still speaks *MILP solver internals* rather than *DDO player intent*. The stat picker omits **all 6 Ability Scores and all R10 defensive stats**, caster setup is split across three competing controls, opening Configuration crushes the Gear Sockets pane to **104 px**, slot locks are invisible, and players cannot compare variants (e.g., Set Bonuses vs Sun/Moon) side-by-side.
4. **DDOBuilderV2 Dependency:** The `0.5.0` decision to eliminate runtime XML parsing was the right architectural pivot, **but** statically `//go:embed`-ing a 62 MB SQLite file into every platform binary couples game-data refreshes to full native rebuilds. Worse, `LoadBuild` currently ignores the `*_uuid` columns in `app.db`, meaning the 5 MB `identity_registry.json` does not yet protect saved builds on rename. A **signed, versioned OTA `catalog.db.zst` channel (~4.2 MiB download)** paired with an **isolated local DDOBuilderV2 folder override** solves this cleanly without ever rebuilding the app for routine DDO updates.

---

## 0. Immediate P0 Red Alerts (Current Working Tree & Shipped Data-Loss Bugs)

Before investing in new features, six live defects discovered during this audit require immediate triage:

| # | Severity | Location | Finding & Impact |
|---|---|---|---|
| **1** | **CRITICAL (Data Loss)** | `internal/appdb/build.go:112`, `internal/appdb/migrations.go:44` | `saveBuildAs()` executes `DELETE FROM build WHERE uuid = ?` with `foreign_keys = ON`, while `run.build_uuid` has `ON DELETE CASCADE`. **Every Save of an existing build permanently wipes its entire `run` / `run_stat` / `run_effect` / `run_active_set` / `run_warning` history.** |
| **2** | **CRITICAL (Silent Data Loss)** | `internal/appdb/appdb.go:67-95,143`, `internal/appdb/import.go:484-528` | `app.db` has no columns for `ChecklistOwned`, `MaximizeColorlessFirst`, or `GearPreference` (silently dropped on DB save/load). Additionally, `gearset_augment`'s `PRIMARY KEY (build_uuid, origin, slot, colour)` silently drops multi-same-colour augments (`[]interface{}` arrays produced by `hydrateConfigFromSlots`). |
| **3** | **CRITICAL (Broken Identity Contract)** | `internal/appdb/build.go:325-387` | `loadGearsetOrigin()` queries `item_name`, `augment_name`, `filigree_name` and **never resolves `*_uuid` against `catalog.db`**. The entire 5 MB UUID identity registry currently does nothing to heal renamed items on `LoadBuild`. |
| **4** | **CRITICAL (Uncommitted Regressions)** | `python/rules/naming.py:126-172`, `python/optimizer.py:792-814` | Uncommitted `ELEMENT_SPELL_TERMS` absorbs **590+ non-spellpower buffs** (239 `HealingAmplification`, 41 `NegativeHealingAmplification`, 297+ Lore buffs) as Spell Power, breaking **8 of 14 oracle differential tests** (`pytest`: 8 failed, 238 passed, 604 PuLP 4.0 warnings). Uncommitted `build_sources()` also injects `+15.0`/`-25.0` magic offsets directly into display-truth `z`, corrupting `realizedStats` and breaking `optimize` vs `recalculate` parity. |
| **5** | **HIGH (Build / Versioning Breakage)** | `etl/load.py:29`, `etl/cli.py:142`, `package_release.sh:107,132` | `etl/load.py` leaves `catalog.db` in WAL mode (`write_ver=2`), causing `mode=ro` opens without `immutable=1` to fail: `etl/cli.py:142` silently catches it and **resets `catalog_version` to `1`** (preventing existing installs from reseeding), and `package_release.sh:107` fails outright. Furthermore, `package_release.sh:132` runs plain `zip -qr` over `dist/darwin-arm64/` (which holds both `.app` and `.zip`), producing a **53.2 MiB double-packaged archive** that corrupts macOS symlinks and ad-hoc signatures. |
| **6** | **HIGH (Frontend Compile & Lock Bugs)** | `frontend/src/lib/components/domain/JobConfigurationForm.svelte:93,108`, `StatPriorityEditor.svelte:201`, `GearsetEditor.svelte:408` | `npx svelte-check` is currently **red (2 errors, 19 hints)**: `JobConfigurationForm.svelte:108` omits Wails' `convertValues` on `baseConfig`, and `StatPriorityEditor.svelte:201` fails TS checks on `on:consider`/`on:finalize`. Meanwhile `JobConfigurationForm.svelte:93` unconditionally wipes manually-locked filigrees on every Optimize, and `GearsetEditor.svelte:408` (`calculateGearSet`) forgets to update `$hydratedSlots`. |

*(Verification note: `go test -count=1 ./...` passed all four `internal/*` packages; only `TestSolverRunsOutsideTheWorkingDirectory` failed under sandboxed `~/Library/Application Support` write isolation—which also exposed that `app.go:973-977` silently swallows `os.MkdirAll` failure and leaves `cmd.Dir = ""`.)*

---

## 1. Is This Doing What It's Supposed to Be Doing in the Most Efficient Manner?

**Short answer: No.** The core product idea (exact MILP over pre-compiled SQLite) is sound, but the current implementation pays steep, avoidable taxes at every layer of the stack.

### 1.1 Measured Bottlenecks Across the Stack

| Layer | Current Behavior (Measured) | Why It Hurts | Target State |
|---|---|---|---|
| **MIP Solver** | Single-threaded **GLPK 5.0 (`glpsol`)** via `pulp.GLPK_CMD`, writing `.lp` + reading `.sol` on disk up to **7× per solve**, `--mipgap 0.0`, zero warm-start (`optimizer.py:1601-1982`). | 25-year-old solver; weak presolve/cuts; burns full time budget proving last 0.01%; GPLv3 copyleft bundling risk. | **HiGHS** (`highspy` / `libhighs`, MIT) or **OR-Tools CP-SAT** (Apache-2.0): multi-threaded, in-memory C++ API, warm-started across tiers, **10×–50× faster**. |
| **MILP Size** | ML 34 Caster Dual-Stick: **34,947 vars (34,840 binaries), 25,373 constraints, 119,594 nnz** (`y=13,091`, `d=17,505`). Caster `Any`: **49,401 vars / 167,800 nnz**. | **~88% self-inflicted variable bloat** (per-item generic augments, binary `d_vars`, duplicate items, dead fixed-0 weapons, empty set tiers, ring/weapon symmetry). | **~2,500–4,000 vars**: colour-pool generic augments, continuous value-bucketed `d` (or CP-SAT `AddMaxEquality`), item dominance pruning, Ring collapse. |
| **Model Construction** | `create_model()` takes **1.69 s (Melee) → 2.54 s (Caster) → 5.61 s (Caster Any)** in pure Python *before* GLPK starts. | O(N²) linear scans over `x.keys()` and `y.keys()` inside nested loops (`optimizer.py:1090,1093,1207-1213,1222-1223`) executing **60M–140M tuple comparisons**. | Pre-indexed adjacency dicts (`x_by_item`, `y_by_item_color`, etc.) → **<150 ms**. |
| **Post-Solve Reconciliation** | 7th GLPK subprocess (`reconcile_solution`, `optimizer.py:1998-2058`) writes full 28k–51k var LP to disk just to compute display `z`. | Uses an ILP solver to compute `max()` over ≤14 equipped items. | Replace with `rules/evaluate.py:evaluate_gearset` (**<1 ms**, guaranteed 100% parity with `recalculate`). |
| **`catalog.db` Storage** | **62.16 MB (59.29 MiB)**, of which **26.16 MiB (44.1%) is unused overflow slack** (`item` table alone = 36.76 MiB for 12.80 MiB of `raw_xml`). | `WITHOUT ROWID` on 4 XML-bearing tables (`etl/load.py:58-131`) caps inline payload at ~995 B, forcing **8,025 of 8,594 items** onto dedicated 4 KB overflow pages. | Drop `WITHOUT ROWID` on those 4 tables + `journal_mode=DELETE; VACUUM;` → **38.00 MiB** immediately (**4.21 MiB `zstd -19`**). |
| **Catalog Read Paths** | Go unmarshals **11,616 `raw_xml` blobs (14.67 MiB)** on launch, scans `strings.ToLower(RawXML)` on every search keystroke (~13 MiB allocs/keystroke), and re-opens `catalog.db` **3× per solve** (`nameResolver()` full-table scans). Python scans all 8,594 items + 46,175 effects even for `RecalculateGearset` (`catalog_source.py:497`). | Redundant full-corpus scans, GC pressure, and ~600 ms subprocess latency for operations that are pure SQL or `<5 ms` arithmetic. | Immutable Go `atomic.Pointer[CatalogSnapshot]` + SQLite `WHERE` pushdown; run `RecalculateGearset` and `SearchItems("stat")` in-process in Go (**<5 ms**) or a persistent worker. |
| **Startup I/O & Binary Weight** | Every launch allocates **62 MB** in RAM and writes **62 MB** to `/tmp/ddo-catalog-cmp-*` just to compare one integer (`catalog_seed.go:81-174`), leaks a `*sql.DB` handle (`:99`), and synchronously SHA-256 hashes 21 MB (`app.go:439`). Binary is **95 MiB**; install footprint **~176 MiB**. | Uncompressed `//go:embed` of `catalog.db` + no embedded version metadata + synchronous startup hashing. | Embed `catalog.db.zst` (**4.2 MiB**) + 200 B `catalog.meta.json` → **~39 MiB binary**, **0 bytes `/tmp` I/O** on warm launch. |
| **IPC & Process Lifecycle** | Fresh PyInstaller subprocess per RPC; 1 s polling of up to 2,000 log lines (`StatusConsole.svelte:16-40`); **no `exec.CommandContext`**, **no `CancelOptimization`**, **no `OnShutdown` hook** (`main.go:19-48`). | Timed-out solves orphan `solver` + `glpsol` burning 100% CPU for up to 30 min; concurrent solves clobber shared `gearset_output.txt` (`solver.py:747`) and `solver_progress.log` (`optimizer.py:1618`). | Context-bound process group cancellation, `OnShutdown` cleanup, Wails `EventsEmit` log streaming, unique/eliminated scratch files. |

### 1.2 Anatomy of the 88% MILP Variable Bloat (Verified on ML 34 Caster Dual-Stick)

```
Total MILP Variables = 34,947 (34,840 Binaries)
├── d_vars (non-stacking selectors):  17,505 (50.1%)  → Continuous [0,1] + value-bucketing collapses 16,872 → 295 (57.2× smaller!)
├── y_vars (per-item augments):       13,091 (37.5%)  → 86% are generic colours; colour-pool aggregation collapses 11,276 → ~400
├── x_vars (item × slot):              3,115  (8.9%)  → 722 dead fixed-0 items + 1,278 exact profile duplicates (61%) + Ring symmetry
├── fw / fm (filigrees):                 592  (1.7%)
├── w_vars (set tiers):                  534  (1.5%)  → 348 of 534 (65%) have ZERO matching buffs!
└── z / z_nofil / n / present:           110  (0.3%)
```

Two mathematical points deserve special attention:
- **Continuous `d_vars` are exact:** For fixed binary source indicators $v_k \in \{0,1\}$, the polytope $\{d_k \ge 0 : d_k \le v_k, \sum_k d_k \le 1\}$ is totally unimodular (a simplex). Declaring 17,505–25,416 `d_vars` as `cat="Binary"` (`optimizer.py:1375-1415`) adds zero modeling power while massively inflating branch-and-bound overhead. Grouping identical `(stat, bonus_type, value)` triples into a single bucket variable reduces 16,872 constraints/vars to **295**.
- **`M_FOLD = 4.0` causes priority inversion (`optimizer.py:127, 1723-1731`):** Tier 4's objective $G_4 = 2\sum \text{present}_s + \sum w_s n_s$ reaches $\max(G_4) \ge 2|T_4| + 1$. Whenever a build has $\ge 2$ Tier-4 stats (nearly every real build), $\max(G_4) \ge 5.0 > M_{\text{FOLD}} (4.0)$. If Tier 3 fails to produce an incumbent and folds with Tier 4 ($4.0 G_3 + G_4$), **Tier 4 strictly outweighs Tier 3**, violating the lexicographic tier contract. `M_FOLD` must be derived dynamically from the upper bound of the lower stage's objective (`ub_lower + 1.0`).

---

## 2. Can the Engine Be Tweaked Further to Provide Better Options for DDO Gearing?

**Short answer: Yes—dramatically.** Improvements split cleanly into (A) fixing active DDO rule bugs that suppress valid endgame builds today, (B) filling missing DDO crafting/itemization systems, and (C) upgrading from "one rigid linear optimum" to rich, player-centric gearing options.

### 2.1 Critical DDO Domain Bugs Actively Crippling Gearsets Today

1. **Filigree Set-Bonus Cap Bug (`optimizer.py:1226-1234`, `rules/extract.py:523`):**
   - `base_name` parses `name.split(':')[0]`, which is the **Filigree Set Name** (e.g., `Otto's Irrevocable Power` has 8 distinct filigrees sharing that prefix). Enforcing `sum(fw[idx]) <= 1` and `sum(fm[idx]) <= 1` per `base_name` forbids equipping >1 filigree from the same set in the Sentient Weapon and >1 in the Minor Artifact.
   - **Impact:** All **155 filigree set tiers requiring 3–6 pieces** (65 3pc, 58 4pc, 30 5pc, 2 6pc—including 5pc Prowess, 4pc Otto's, 4pc Eye of the Beholder) are structurally unreachable! DDO's actual rule is `<= 1` copy of each *individual named filigree* per bucket, which `fw[idx] ∈ {0,1}` already enforces. *(Notably, `rules/evaluate.py:43-46` documented this bug for `recalculate`, but `optimizer.py` still enforces it.)*
2. **All 429 Rare Filigree Stacking Bonuses Stripped (`rules/extract.py:512-516`):**
   - `if effect_node.find('Rare') is not None: continue` discards every Rare filigree bonus (+2/+4 PRR/MRR/MP/RP, +4/+8 USP—worth +30 to +60 stacking stats across 15 slots) based on a mistaken comment that Rare replaces the base effect. In DDO, Rare filigrees grant **both** base and Rare effects simultaneously.
3. **Dual-Colour & Colorless Augment Slot Compatibility Broken (`rules/extract.py:83-112`, `etl/walk.py:189`):**
   - `augment.colour` stores only the first `<Type>` tag, truncating **547 multi-type augments** (235 standard colour). Exact equality `aug_type == slot_color` locks ALL Red/Blue/Yellow/Colorless augments out of **3,625 dual-colour item slots** (1,635 Green, 999 Orange, 991 Purple) and locks Colorless diamonds out of Red/Blue/Yellow slots.
   - Additionally, `_assign_augments_greedy` (`optimizer.py:2161-2162`) uses substring matching (`color.lower() in a_type`) instead of `augment_fits_slot`, diverging from `create_model` and `_local_search_augments`.
4. **Massive Stat-Matching Blindspots (`rules/naming.py`):**
   - `prr` misses **593** `PhysicalSheltering`/`Sheltering` buffs (**82% of all PRR gear**).
   - `mrr` misses **480** `MagicalSheltering`/`Sheltering` buffs and **falsely credits 25 `MRRCap` buffs as MRR**.
   - `<school> spelldc` misses **553 `SchoolFocusNumber` buffs** (**92% of school DC items**, e.g., ML 35 *Orcus' Reign*).
   - `SpellcastingImplement` (**767 buffs**, #5 most common effect in DDO), `WizardryNumber` (**260**), `Speed` (**124**), `SpellLoreNumeral` (**73**), `FortificationBypass` (**39**), and `<Value2>` (**355 items**, e.g. `Deception` Sneak Attack Damage) are completely unmapped.
   - Bonus-type strings aren't case-normalized (`Resistance` vs `resistance`), and requesting both `"evocation spelldc"` and `"spell focus mastery"` double-credits non-stacking Equipment bonuses.
5. **Filigrees Disabled Below Cap 34 & Hardcoded Wrong Artifact Slot Counts (`solver.py:827`, `optimizer.py:1237-1256`):**
   - `if cap >= 34` turns off Sentient Weapon and Minor Artifact filigrees for **every Epic/Legendary build at ML 20–33** (even though Sentient Weapons unlock at ML 20 and 87 Minor Artifacts exist at ML 29–33).
   - `create_model()` ignores the user's `minor_artifact_filigree_slots` parameter and hardcodes ML 31→4, ML 33→5 (DDO's actual values are ML 29–32 → **3** slots, ML 33+ → **4** slots). Sentient Weapon slots are hardcoded to `10` with no Sentient XP slot setting.
6. **Level-Relative `min_ml = max_ml - 10` Wipes Iconic Low-ML Augments & LGS:**
   - At cap 34 (`min_ml = 24`), all six **`+2 Festive` ability augments** (ML 22), **`The Master's Gift`** (ML 1), and all **177 Legendary Green Steel augments** (ML 1) are silently filtered out! At cap 36, `Globe of True Imperial Blood` / `Draconic Soul Gem` (ML 25) will break too. Augments should have an allowlist / ML exemption separate from base gear.
7. **Multi-Target `<Item>` XML Loss & Weapon/Pack Defects:**
   - `effect_target WHERE position > 0` has **0 rows** (`catalog_source.py` filters `et.position = 0`), truncating 2nd/3rd targets on **3,554 items**, **374 augments**, and **146 sets** (e.g. multi-element rubies/sets).
   - `solver.py:252` checks `'dwarven waraxe'` (0 items; catalog uses `'Dwarven Axe'`) and omits `'light hammer'`/`'throwing hammer'`; `optimizer.py:1093` forbids dual-wielding two identical craftable weapons (e.g. dual Dino Bone or Lamordia daggers with distinct augments); `_resolve_level_value` (`catalog_source.py:260-287`) misapplies `LevelValue` (30% Movement Speed) to `Weapon_Alacrity` on `Topaz of Swiftness` instead of `LevelValue2` (15%); and `catalog.db` splits Isle of Dread into `'The Isle of Dread'` (154 items) and `'Isle of Dread'` (66 items).

### 2.2 Missing DDO Systems Worth Modeling Next

| DDO System | Current State in `catalog.db` | What Unlocking It Gives Players |
|---|---|---|
| **Raid Set Augments & Set-Granting Augments** | 140 augments carry `<SetBonus>` + 21 carry `<SuppressSetBonus/>` in `raw_xml` (unextracted). | Unlocks *Esoterica*, *Cruel Cut*, *Touch of Power*, *IoD: Set Bonus Slot*, *Lost Purpose*, and *Slave Lords* set completion via augments. |
| **Inline Craftable Choices (`<ItemAugment><Augment>`)** | **1,090 items** (44 at ML≥29, 3,710 options) covering *Nearly Finished*, *Almost There*, *Finishing Touch*, *Variant*, *Tier 1/2/3*. | Exposes huge endgame staples (Sharn/IoD/Vecna/Myth Drannor/Lamordia crafted suffixes) that are currently 100% invisible to the solver. |
| **Armor Legality & Defensive Mechanics** | `ArmorBonus` (896), `ArcaneSpellFailure` (984), `MaxDexBonus` exist in XML. | Multi-select armor proficiency (e.g. Cloth + Light), Fleshie vs Docent exclusion, Centered/Swashbuckling legality, Dodge Cap / ASF ceilings. |
| **Baseline "Already-Have" Build Bonus Vector** | Not modeled. | Preserves the app's *"no class simulation"* philosophy while letting players declare e.g. `+25% Artifact Doublestrike (Destiny)` or `+15% Competence HP (Tree)` so the solver stops wasting gear slots duplicating bonuses the character already gets from enhancements! |
| **Augment ML Contagion (Phase 11 §7)** | Explicitly deferred. | Prevents slotting an ML 32 augment into an ML 28 item on an ML 30 build without counting the bumped effective ML. |
| **Dual-Wield / Offhand Weapon Profiles & Quivers** | `Weapon1` only; `Quiver` omitted from `ITEM_SLOT_TAGS`. | Models offhand crit/base damage where relevant and includes Quivers (*Quiver of Alacrity*, *Dynamistic Quiver*). |

### 2.3 Beyond a Single Linear Optimum: Better *Options* for Gearing

Once the solver moves from GLPK to **HiGHS / OR-Tools CP-SAT** with the 10× formulation cleanup (bringing solves down to **<1–3 seconds**), the engine can offer fundamentally better DDO gearing workflows:

1. **Top-K Diverse Gearsets & Pareto Frontiers (Integer No-Good Cuts):**
   - Instead of returning one opaque solution, run 3–5 rapid iterations with diversity cuts ($\sum_{i \in S_k} x_i \le |S_k| - D$, requiring e.g. $\ge 3$ different core items or a different primary set) or compare distinct configurations automatically (*"Best Pure Set Bonuses"* vs *"Best Sun/Moon"* vs *"0-Raid"* vs *"Trove Owned-Heavy"*).
2. **Minimum Thresholds ("Floors") & Breakpoints:**
   - DDO gearing is full of hard floors (*"at least 200% Fortification"*, *"hit 100% Doublestrike"*, *"even Ability Score breakpoint"*) and diminishing returns (*PRR/MRR mitigation* $100/(100+\text{PRR})$, *Spell Power vs Crit Chance × Crit Damage*). Adding optional **Min Target** constraints (hard or high-penalty soft slack) and 2–3 segment piecewise-linear curves lets players stop over-investing in capped/low-marginal-return stats.
3. **Soft Acquisition Costs ("Prefer Owned / Prefer Low-Raid"):**
   - Replace all-or-nothing binary `restrict_to_owned` / `raid_item_limit` with optional small soft penalties per unowned Trove item, per Raid item, or per Dino/Lamordia crafting slot—letting the optimizer trade 1 point of a Tier-3 stat to save 20 hours of raid farming!
4. **Swap-Set Optimization:**
   - Lock the 11–13 core slots of a solved gearset and solve an optimal 1–3 slot swap (DC stick, Boss Beater, Trap/Skill swap, Buff swap) that preserves core set bonuses or maximizes swap-stat deltas.

---

## 3. How Can the Codebase Be Further Improved? (Architecture, Reliability, DevEx)

### 3.1 Decompose God Objects & Unify Duplicated Logic
- **Break up `app.go` (1,931 LOC, 10 mixed responsibilities):** Split into focused internal packages: `internal/catalogsvc` (atomic snapshot, search, enrichment), `internal/solver` (subprocess/worker lifecycle, context cancellation, streaming), `internal/buildsvc` (`app.db` orchestration + export), and `internal/trove` (persistent inventory), leaving `app.go` as a thin Wails RPC adapter.
- **Break up `python/optimizer.py` (2,709 LOC):** Split into `candidate_prep.py`, `model_builder.py`, `tiered_driver.py`, and `alternatives.py`. Delete the dead ~270-line legacy XML parsers (`optimizer.py:277-546`) that have already drifted from `catalog_source.py`, and delete the duplicated output assembler (`optimizer.py:2549-2709`) in favor of `rules/evaluate.py:evaluate_gearset`.
- **Single source of truth for `isWeapon2Locked` and `recalculationRequest`:** Currently `isWeapon2Locked` is duplicated 3× (`GearsetEditor.svelte`, `HarnessBoard.svelte`, `app.go:1298`) and **drifted** from `python/solver.py:303-386` (missing Caster Quarterstaff, Caster Two-Handed, and Ranged Crossbows without Runearm). Derive slot-lock rules in one place (Go RPC or shared contract).
- **Consolidate pack attribution:** `catalog.db`'s `item.adventure_pack` already computes accurate pack attribution from `Quests.xml` (plus transitive crafting), yet `internal/services/enrichment.go` still overlays a stale 8-pack keyword table (`data/PackMappings.json`, which even misattributes `"Fall of the Truth"` to `"iod"`). Retire `PackMappings.json` in favor of `catalog.db`.

### 3.2 Harden Concurrency, Persistence & Process Lifecycle
- **`app.db` transactional safety:** Call `db.SetMaxOpenConns(1)` in `internal/appdb/appdb.go:178` and use `BEGIN IMMEDIATE` for write transactions so concurrent `recordRun`/`SaveGearset` calls honor `busy_timeout` instead of throwing immediate `SQLITE_BUSY`.
- **Fix `SaveBuild` cascade & schema gaps:** Replace `DELETE FROM build` (`build.go:112`) with an `UPSERT` on `build` plus targeted deletes on `build_*` / `gearset_*` child tables (leaving `run` history intact!). Add schema v3 migration for `checklist_owned`, `maximize_colorless_first`, `gear_preference`, and `gearset_augment(..., position)`.
- **Unify Build UUID identity & wire `owned_item`:** Stop deriving different UUIDs for imported `.ddogearset` files (`BuildUUIDForFile`) vs saved builds (`BuildUUIDForName`), which currently creates duplicate builds on Load → Save. Persist Trove inventory in the already-created `owned_item` table (`appdb.go:121-125`) so users don't re-import every launch.
- **Process cancellation & graceful shutdown:** Pass `exec.CommandContext` into `solverCommand()`, expose `CancelOptimization()`, register Wails `OnShutdown` in `main.go` to kill active solver process groups and call `a.appDB.Close()`, and guard `a.catalogDBPath` / `a.solverPath` initialization against startup races (and ensure `ensureCatalogSeeded()` failure still closes `cacheReadyCh` so `GetDatasetVersion()` cannot deadlock forever!).
- **Push logs via Wails events:** Replace `StatusConsole.svelte`'s 1-second `GetSystemLogs()` full-array polling with `runtime.EventsEmit(a.ctx, "solver:log", line)` and stop forcing `scrollTop = scrollHeight` when the user has scrolled up.
- **Move non-MILP queries out of Python:** `SearchItems("stat")` (`app.go:1754`) and `RecalculateGearset` (`app_db.go:349`) currently spawn a full PyInstaller binary just to query SQLite or sum 14 items. Serving `stat_search` directly via SQL in Go (and either porting the 275-line `evaluate.py` to Go or using a persistent worker) makes both sub-10 ms.

### 3.3 Build, Release, Security & Testing Hygiene
- **Eliminate binary bloat in Git (`.git` is 532 MiB):** Stop committing `bundled/*/catalog.db` (152 MiB in `bundled/`) and `releases/` (141 MiB) into Git. Build platform bundles and release zips in GitHub Actions and publish them exclusively as GitHub Release assets.
- **Add GitHub Actions CI/CD:** Automate `go test -race ./...`, `pytest`, `scripts/parser_snapshot.py`, `scripts/check_oracle.sh`, `npx svelte-check`, and frontend `vitest` on every PR—plus native matrix builds (macOS arm64/amd64, Windows amd64, Linux amd64) so `bundled/windows-amd64/` never drifts to a stale `--onefile` solver again.
- **Fix packaging bugs:**
  - Replace hardcoded `$HOME/dev/ddo/venv/bin/pyinstaller` in `build-mac.sh:34` / `build-linux.sh:33` with `python/.venv/bin/pyinstaller`.
  - Fix invalid macOS `CFBundleIdentifier` (`build/darwin/Info.plist:11` emits `com.wails.DDO Gearset Optimizer` with spaces—blocks Apple notarization).
  - Fix `package_release.sh:132` double-zipping `dist/darwin-arm64/` and corrupting macOS symlinks/signatures with plain `zip`.
  - Stop invoking `wails build` twice in `build-windows.ps1:306,321`; inject `AppVersion` via `-ldflags` instead of manual sync between `app.go:65` and `wails.json`.
  - Update or remove stale `.github/Dockerfile.*` (still pinned to Go 1.23 vs `go.mod`'s 1.25).
- **Security & hygiene cleanup:** Replace unsanitized `{@html item.Description}` (`ItemDetail.svelte:826`) with plain-text or sanitized rendering; delete dead code/artifacts (`DDOBuilderV2/` 480 MiB duplicate clone, root `goGearset` 14 MiB binary, `test-pulp.lp`, `ParseMetadata` mock, 90 lines of dead filigree code in `GearsetEditor.svelte`, `catalog_smoketest.go`, outdated `docs/ENGINEERING.md`); add tests for `catalog_seed.go`, `gearset_checksum.go`, and `SaveBuild` preserving `run` history.
- **Upgrade Frontend Toolchain:** Migrate off EOL **Svelte 3.49 / Vite 3.0 / TypeScript 4.6** (2022) to **Svelte 5 / Vite 6 / TypeScript 5** + add `vitest` unit tests (currently **0 frontend tests** exist). This also eliminates Svelte 3's hidden-dependency reactivity traps and unlocks accessible UI primitives (`bits-ui`).

---

## 4. Can the UI/UX/CX Be Improved—Specifically in Setting Up What Gear Players Want?

**Short answer: Yes—this is arguably the highest-leverage product improvement alongside fixing the engine bugs.**

Walk through what a realistic DDO player wants to say:
> *"I'm a level 34 Fire Sorcerer running R10s. I own Vecna, Myth Drannor, and Sharn. I already have my Dino stick and Esoterica. Maximize Fire DC, Spell Power, and Lore; fit CHA, CON, PRR, MRR, and HP; and let me compare keeping Set Bonuses vs going Sun/Moon."*

Today, achieving that in the UI hits **seven distinct UX friction walls**:

### 4.1 Setting Up What Gear You Want (Intent Capture Redesign)

1. **Complete `StatPicker` (`frontend/src/lib/data/statTaxonomy.ts`):**
   - **Today:** All **6 Ability Scores** (STR/DEX/CON/INT/WIS/CHA), all **R10 Defensive stats** (PRR, MRR, MRR Cap, HP/False Life, Healing Amp, Fortification, Dodge, Saves, AC), **Accuracy/Deadly/Deception/Tactics**, and **Light/Alignment/Repair/Radiance/Reconstruction/Impulse Lore & Crit Damage** are **completely absent** from `STAT_TAXONOMY`! Players must guess raw wire strings in the custom text box at the bottom.
   - **Redesign:** Add top-level categories (`Abilities`, `Defenses & Survivability`, `Offense & Tactics`, complete `Spellcasting`) plus a `synonyms?: string[]` lookup (`"fort bypass"` → Armor Piercing, `"hamp"` → Healing Amplification, `"sheltering"` → PRR/MRR, `"con"`, `"dc"`) so players search in DDO vocabulary, never internal XML names.
2. **Replace Split-Brain `Stat Sets` + `CasterConfig` with One Unified "Build Intent" Builder:**
   - **Today:** A caster confronts three overlapping controls (`StatSetPicker`, collapsed `CasterConfig`, and `StatPriorityEditor`). `CasterConfig` dumps everything flat into Tier 1, omits Spell Lore & Crit Damage, forgets Light/Alignment, loses its checkboxes on close, and mixes a live persistent flag (`caster_restrict_weapon_families`) inside a one-shot `"Apply to Tier 1"` card. Tank builds have **zero** defensive presets (they're tagged onto `"Melee Physical"` DPS!).
   - **Redesign:** Merge `StatSetPicker` + `CasterConfig` into a **Parameterized Archetype Builder**: pick an archetype (*Elemental Nuker*, *DC Caster*, *Warlock*, *Melee DPS*, *Ranged/Inquisitive*, *Tank*, *Healer*, *Hybrid*) → configure inline chips (**Elements**, **Schools**, **Main Stat**, **Survivability Tier**: `Glass Cannon / Standard (CON+PRR+MRR+HP) / R10 (+Hamp+Saves)`) → see a **live Tier 1–4 preview** → click **Replace** or **Merge**. Move `caster_restrict_weapon_families` and a new **Swashbuckling** toggle into Build Profile alongside Weapon Style; show **Runearm Use** contextually only for Crossbows; add an explicit **Min–Max ML** range control; auto-default Artifact Filigree slots accurately by ML.
3. **Humanize `StatPriorityEditor` & Remove Internal Jargon:**
   - Add keyboard/click **▲/▼** and **Tier 1–5 pill** controls alongside drag-and-drop (currently drag-only, inaccessible by keyboard).
   - Label `+ cap` explicitly as **"Gear Cap (items/augments/sets only)"** and add an optional **"+ Min Floor"** target.
   - Render `labelForStat(stat)` consistently in both `StatPriorityEditor` and `Summary` (no raw `fire spellcriticaldamage`), and strip internal doc filenames (`docs/HARD_REQUIRED_SLOTS_SPEC.md`, `docs/PHASE10_PLAN.md §15.4`) from player tooltips.
4. **Flip "Excluded Expansions" into an Account-Level "Owned Content & Inventory" Profile:**
   - **Today:** Inverted checklist of only 11 static Expansion Packs (`public/expansions.json`, missing all Adventure Packs), stored per-build so clicking `New` wipes what packs you own; Trove CSV is drag-and-drop only (no file button) and lost on every restart; Trove matching is case-sensitive in `GearsetEditor` but case-insensitive in `GearChecklist`.
   - **Redesign:** Persist **Owned Content** (Expansions + Adventure Packs dynamically sourced from `catalog.db`, with `All / None / Expansions Only` toggles) and **Trove Inventory** (with both drag-and-drop AND a `Choose CSV…` button, backed by `app.db`'s `owned_item` table) at the account level. Offer a 3-way inventory mode: `Full Catalog` | `Prefer Owned` | `Owned Only`.

### 4.2 Workspace Ergonomics, Locking & Pre-Equipping
- **Stop crushing Gear Sockets (`App.svelte:137`):** Opening Configuration currently collapses `GearsetEditor` and `Summary` into a **104 px strip**, making it impossible to lock items you already own while setting up the solve. Switch the center pane into clean full-height views (`Configure` | `Summary` | `Harness` | `Checklist`) so the left **Gear Sockets** column stays 100% full-height and lockable during setup.
- **Make Slot Locks Explicit & Add Per-Item Blacklist:** Replace invisible `$hydratedSlots` with a clear **Lock/Unlock padlock (`🔒`/`🔓`)** on every slot in `GearsetEditor` and `HarnessBoard`, plus a 1-click **Exclude Item (`⊘`)** button (`excluded_items: string[]`) for *"Re-solve without this raid drop."*
- **Make `OwnedItems` & `ItemSearch` Actionable:** Add **"Equip & Lock"** buttons directly inside `OwnedItems`, `ItemSearch`, and `ItemDetail` instead of forcing users to re-search items inside `GearsetEditor`'s bare Name+ML modal. Enrich the slot picker modal rows with Pack, Trove dot, Raid badge, and key buffs.

### 4.3 Post-Solve Explainability, Variant Comparison & In-Game Execution
- **Non-Destructive Recalculation:** Include augments and filigrees in `gearsetFingerprint` (currently `Summary.svelte:34-40` only hashes `pre_equipped`, leaving totals silently stale after augment/filigree edits!). When gear changes, **keep the Vellum Summary intact** with a `"Modified — Recalculating…"` banner (or instant `<10 ms` auto-recalc) instead of replacing the whole Summary with `liveStats.ts` (which currently under-counts Mythic/Reaper and ignores augments, filigrees, and sets).
- **Show *Why* Numbers Are What They Are:**
  - Upgrade Priority Cards with cap progress bars and expandable **Bonus-Type Breakdowns** (`Equipment | Insightful | Quality | Artifact | Profane | Sacred | Stacking`) from `allEffectsDetail` so missing bonus channels jump off the screen.
  - Wire `SlotDetail.item.buffs` so `ItemDetail`'s existing `counted / superseded / not-priority` badges actually render.
  - Replace noisy `"Duplicated Stat Sources"` (which flags legitimately stacking distinct bonus types) with **"Wasted Overlaps"** (same stat + same non-stacking bonus type).
  - Render `ResultPayload.warnings` and clarify/collapse the confusing `Accept All` vs `Save` flow.
- **Pin & Compare Variants (A vs B):** Wire up the already-built `ListRuns` RPC + a **"Pin for Compare"** snapshot to show side-by-side stat deltas, active set diffs, and swapped slots—plus a 1-click **"Compare Set Bonuses vs Sun/Moon"** button.
- **Upgrade `SlotAlternatives` & `GearChecklist`:**
  - Replace the confusing Settings cog (`⚙`) with `⇄ Swap`; display the already-returned `tierScores` deltas, **Set Bonus break/gain warnings**, Pack/Raid tags, and Trove alt location; auto-recalculate on confirm.
  - Evolve `GearChecklist` into a **Pull & Farm Plan**: include **Augments + Filigrees**, split into **"Pull from Alts"** (grouped by Trove Character → Bank) vs **"Farm Needed"** (grouped by Pack → Quest/Raid), clickable into `ItemDetail` / `SlotAlternatives`, and auto-saved.
- **Accessibility & Contrast Pass:** Fix WCAG AA contrast failure on `#8E2B2B` (~2.9:1 on `#1E1E24`), fix the invalid nested `<button>` in `HarnessBoard.svelte:56-102`, and build one reusable accessible `Modal`/`Drawer` with `role="dialog"`, Escape handling, and focus management.

---

## 5. Are There Ways to Make the Whole Thing Better? (Strategic CTO Multipliers)

Stepping back from incremental fixes, four strategic moves would elevate `goGearset` from a strong solo tool into the definitive DDO gearing platform:

1. **Retire the PyInstaller + GLPK Packaging Tax (Medium-Term Architecture):**
   - Today, 100% of cross-compilation pain, macOS notarization friction (extracting 61 unsigned Mach-O files into `~/Library/Caches`), 21 MiB bundle bloat, symlink manifest workarounds, and subprocess startup latency exist solely to host Python + PuLP + GLPK.
   - *Near-term:* Swap GLPK for **HiGHS** (`highspy`) or **OR-Tools CP-SAT** inside Python (immediate 10×–50× speedup, MIT/Apache-2.0 license) and move `recalculate` + `stat_search` to Go.
   - *Strategic option:* Link **HiGHS (`libhighs`, MIT)** directly into Go via CGo (or a single tiny native `highs` helper binary) and port the cleaned-up ~800-line MILP builder + rules engine to Go. Result: **one ~25–30 MiB static binary**, zero PyInstaller, zero runtime extraction into `~/Library/Caches`, trivial Apple/Windows code signing & notarization, millisecond UI responsiveness, and full cancellation/streaming natively in Go.
2. **Two-Way `.DDOBuild` Ecosystem Integration:**
   - Most target users already maintain characters in Maetrim's `DDOBuilderV2`. Importing a `.DDOBuild` file can automatically populate Character Level, Armor/Weapon legality, currently equipped gear, and—most powerfully—the **non-gear bonus vector** (what Artifact/Profane/Competence/Insightful bonuses their enhancements & destinies already supply). Exporting back a DDOBuilderV2 gearset closes the community workflow loop.
3. **Shareable Compact Build Strings:**
   - Replace emailing/attaching `.ddogearset` files with a 1-click **"Copy Share Code"** (compressed JSON/UUID payload) that players can paste straight into Discord, Reddit, or DDO Forums—and import via paste.
4. **Multi-Breakpoint Leveling Ladders (Heroic → Epic → Cap):**
   - Once solves drop under 2 seconds, players can define one Build Intent and generate a synchronized gear progression across DDO's natural gearing tiers (**ML 5 Feywild → ML 10 Ravenloft → ML 15 Sharn → ML 20 Epic → ML 29/30 Legendary → ML 34 Cap**), highlighting which pieces carry forward.

---

## 6. Resolving the `DDOBuilderV2` Dependency — Dynamic Updates Without Rebuilding the App

### 6.1 Why Updating `DDOBuilderV2` Currently Forces a Full App Rebuild

Seven concrete coupling points lock game-data updates to binary releases today:

1. **`//go:embed all:bundled/<platform>`** (`embed_*.go`) compiles the entire 62 MB `catalog.db` directly into the Go executable, and `package_release.sh:88-102` gates releases on it.
2. **No runtime transport or manifest verifier:** `ddobuilder_fetch.go` was deleted in `0.5.0`; Go imports no `net/http` client.
3. **No thread-safe catalog hot-reload:** Go stores caches across 8 unsynchronized slices/maps + `datasetVersion` + `catalogDBPath` guarded only by a one-shot `cacheReadyCh` (`app.go:101-169, 306-389`), while frontend `itemCatalog.ts:22-72` caches RPC items in 4 JS `Map`s (`clearItemCatalogCache()` is currently unwired).
4. **Windows file-lock hazard on overwrite:** `os.Rename` over `catalog.db` (`catalog_seed.go:127`) fails with `ERROR_SHARING_VIOLATION` on Windows if any Go reader or in-flight `solver.exe` holds the file open.
5. **Metadata compatibility & lineage guards aren't wired—and `identity_registry_hash` is broken:** `catalog_meta` stores `schema_version` and `min_app_version`, yet nothing checks them before loading. Worse, `etl/identity.py:153` stamps `last_seen_commit` on **all 19,705 entities** on every upstream bump (creating ~40,000-line diffs on `identity_registry.json`), so `identity_registry_hash` changes on *every* build and cannot serve as a lineage check.
6. **Hardcoded out-of-catalog metadata:** `data/PackMappings.json` (`//go:embed`-ed with only 8 packs), `WEAPON_DAMAGE_TYPES` (`rules/provenance.py:40-70` hand-copied from `WeaponGroupings.xml`), and `etl/aliases.yaml` (human-curated rename resolution—e.g., 98 augment renames in `27b87a15`).
7. **`LoadBuild` doesn't use `*_uuid` yet:** Until `internal/appdb/build.go:325-387` resolves `item_uuid` / `augment_uuid` / `filigree_uuid` against the active catalog, dynamic catalog updates that include upstream renames would break saved gearsets despite UUID preservation.

*(Crucial good news: `python/solver.spec` does **not** bundle `catalog.db`—Go already passes `DDO_CATALOG_DB` via env var, and `catalog_seed.go:89-91` already refuses to overwrite a newer installed `catalog.db` with an older bundled one. The foundation for decoupling is halfway built!)*

### 6.2 Architecture Comparison: Three Ways to Make Updates Dynamic

Out of Maetrim's **241 MiB** repo (**79 MiB** GitHub zip, 20,521 files), the ETL actually reads only **9,000 XML files (15.12 MiB raw / 1.62 MiB `tar.gz`)**. After fixing the `WITHOUT ROWID` pathology and running `VACUUM`, the compiled `catalog.db` is **38.00 MiB uncompressed** and just **4.21 MiB compressed with `zstd -19`**.

| Criterion | Option A: Signed Hosted OTA Catalog (`catalog.db.zst` + `manifest.json`) | Option B: Client-Side XML Fetch + In-App Local ETL | Option C (Recommended): Hybrid — Signed OTA Default + Local Folder Override |
|---|---|---|---|
| **Download Size** | **~4.2 MiB** (`zstd -19`) | **79 MiB** GitHub zip (20,521 files; ~200 MiB unpacked) | **~4.2 MiB** default; **0 bytes** for local DDOBuilderV2 folder |
| **Update Speed & Reliability** | **~1–2 s** download + decompress; 100% deterministic | **15–60 s** on Windows AV scanning 20k extracted files; fragile on upstream XML drift | **~1–2 s** default; ~7 s for power-user local rebuild |
| **Identity (`app.db`) Stability** | **Guaranteed**: CI runs `--strict` + maintainer resolves `aliases.yaml` before publishing; all users share identical UUIDs | **Broken**: End users cannot curate `aliases.yaml` → permissive mode mints new UUIDs and **orphans saved builds** | **Guaranteed** on official channel; local override isolated to `catalog-custom.db` seeded from canonical registry |
| **Quality Gate Before Users See It** | **Full CI gate**: `etl --strict` + `parser_snapshot` + `check_oracle` + `pytest` | **None** — broken upstream XML silently drops items on user machines | **Full CI gate** on official channel; explicit warning banner on custom local override |
| **Lamannia / Custom XML Support** | No (waits on official channel) | Yes | **Yes** (1-click Settings → "Local DDOBuilderV2 Folder") |
| **App Rebuild Needed on DDO Patch?** | **No** (unless `schema_version` bumps) | **No** (unless XML schema breaks parser) | **No** |

### 6.3 Recommended Blueprint: Option C (Hybrid Signed OTA + Local Override)

```mermaid
flowchart TD
    Upstream["Maetrim/DDOBuilderV2 (main)"] -->|"Daily GitHub Actions check"| CI["CI ETL Gate: etl --strict + parser_snapshot + check_oracle + pytest"]
    CI -->|"Exit code 2 (rename drift)"| DriftPR["Auto-open GitHub PR with etl/drift/*.md for aliases.yaml review"]
    DriftPR -->|"Maintainer merges aliases.yaml"| CI
    CI -->|"Green build"| Publish["Compress catalog-vN.db.zst (4.2 MiB) + Ed25519 sign manifest.json"]
    Publish -->|"GitHub Releases / Pages CDN"| Manifest["manifest.json + manifest.json.sig"]

    App["goGearset Desktop App (offline baseline: embedded 4.2 MiB catalog.db.zst)"] -->|"Check Updates (manual or startup)"| Manifest
    App -->|"Verify Ed25519 + SHA-256 + schema_version + min_app_version"| Stage["Write userDataDir/catalog-vN.db + atomic active_catalog.json"]
    LocalDir["Power User: Local DDOBuilderV2 Folder"] -->|"solver --build-catalog (~80 KB stdlib etl/)"| CustomDB["Isolated userDataDir/catalog-custom.db (canonical registry seed)"]

    Stage --> Swap["Atomic Swap: atomic.Pointer[CatalogSnapshot] + Wails event catalog:updated"]
    CustomDB --> Swap
    Swap --> GoUI["Go RPCs + Frontend clearItemCatalogCache()"]
    Swap --> UUIDHeal["app.db LoadBuild resolves *_uuid via CatalogSnapshot.ByUUID"]
```

#### Six Concrete Implementation Steps for Option C

1. **Fix `catalog.db` Storage & Lineage First (Zero Runtime Changes):**
   - Drop `WITHOUT ROWID` from `item`, `augment`, `filigree`, `gear_set` (`etl/load.py:58-131`) and finalize with `PRAGMA journal_mode = DELETE; VACUUM;` → shrinks `catalog.db` **59.29 MiB → 38.00 MiB** and fixes the live `mode=ro` WAL bug in `etl/cli.py:142` and `package_release.sh:107`.
   - Add a fixed `registry_lineage_id` (genesis UUID) to `catalog_meta` and stop updating `last_seen_commit` on unchanged entities in `etl/identity.py:153` (eliminates 40,000-line diffs on `identity_registry.json`).
   - Fold pack mapping into `catalog.db` so new DDO expansions/adventure packs flow dynamically into the UI without editing `data/PackMappings.json` or `frontend/public/expansions.json`.
2. **Shrink the Embedded Baseline (`95 MiB → ~39 MiB`):**
   - Embed `catalog.db.zst` (**4.2 MiB**) plus a tiny `catalog.meta.json` (`catalog_version`, `schema_version`, `ddobuilder_version`, `content_hash`) instead of uncompressed 62 MB `catalog.db`.
   - `catalog_seed.go` compares the 200-byte embedded `catalog.meta.json` against the installed catalog's metadata (**0 bytes written to `/tmp`**, fixing the 62 MB every-launch copy and `*sql.DB` leak), decompressing only on first run or when the bundled baseline is newer.
3. **Automate Catalog Publishing in GitHub Actions:**
   - Schedule a daily workflow watching `Maetrim/DDOBuilderV2` `main`. On new commits: run `python3 -m etl --strict`, `scripts/parser_snapshot.py`, `scripts/check_oracle.sh`, and `pytest`.
   - If exit code `2` (unresolved rename drift), auto-open a PR containing `etl/drift/<commit>.md` and the paste-ready `aliases.yaml` stub.
   - When green, publish `catalog-v<N>.db.zst` (~4.2 MiB), `identity_registry.json.gz` (~750 KiB), and an **Ed25519-signed `manifest.json`** (public key embedded in Go via stdlib `crypto/ed25519`) keyed by `schema_version` (so older app versions stay safely on `schema_1` while newer app versions pull `schema_2`).
4. **Safe, Cross-Platform Atomic Hot-Swap in Go:**
   - Group `catalogDBPath`, `meta`, all 4 caches, all 4 `*ByName` maps, and 3 new `*ByUUID` maps into one immutable `type CatalogSnapshot struct` stored behind `a.catalog atomic.Pointer[CatalogSnapshot]`. Every Wails RPC loads the snapshot lock-free with point-in-time consistency.
   - Write downloaded catalogs to **versioned filenames** (`userDataDir()/catalog-v<N>.db`) and update a small `active_catalog.json` via atomic temp+rename—completely avoiding Windows `ERROR_SHARING_VIOLATION` if a solver subprocess is still reading `catalog-v<N-1>.db`! Prune stale `catalog-v*.db` files on next startup.
   - Before activating, verify: Ed25519 signature → compressed & uncompressed SHA-256 → `PRAGMA quick_check` → `meta.SchemaVersion == SupportedSchemaVersion` → `AppVersion >= meta.MinAppVersion` → `meta.RegistryLineageID == ExpectedLineageID`.
   - Emit Wails event `catalog:updated` so the frontend calls `clearItemCatalogCache()` (`itemCatalog.ts:67`), refreshes `GetDatasetVersion()`, and re-matches any loaded Trove inventory.
5. **Guarantee `app.db` Survival Across Dynamic Catalog Swaps:**
   - Update `internal/appdb/build.go:325-387` (`loadGearsetOrigin`) to resolve `item_uuid`, `augment_uuid`, and `filigree_uuid` against `CatalogSnapshot.ByUUID`:
     - Found in new catalog → return the **current canonical name** (transparently healing upstream renames!) and lazily refresh the denormalized `*_name` column.
     - Absent in new catalog → surface a clean `Orphan` notice using the stored `*_name` tombstone (*"Item X was removed from the catalog"*).
6. **Power-User Escape Hatch (Local DDOBuilderV2 Folder / Lamannia):**
   - Since the solver bundle already ships Python stdlib + `python/rules/*`, including the pure-stdlib `etl/` (~80 KB) as `solver --build-catalog --source <dir> --registry <path> --out <path>` costs ~0.1 MiB with **zero** parser duplication.
   - Users testing Lamannia or local XML edits can point Settings → *Local DDOBuilderV2 Folder* at their directory; output writes to an isolated `catalog-custom.db` seeded from the official `identity_registry.json`, with a 1-click toggle back to the official signed OTA channel.

---

## 7. Prioritized CTO Execution Roadmap

### Phase P0 — Immediate Stabilization & Data-Loss Triage (1–2 Days)
- [ ] **Triage uncommitted working tree:** Revert/fix `python/rules/naming.py` `ELEMENT_SPELL_TERMS` false positives and remove `+15`/`-25` magic offsets from `python/optimizer.py:792-814`; get `pytest` back to **100% green** (0 oracle failures). Fix `svelte-check` errors (`JobConfigurationForm.svelte:108`, `StatPriorityEditor.svelte:201`), preserve manual filigree locks (`:93`), and fix `calculateGearSet` `$hydratedSlots` (`GearsetEditor.svelte:408`).
- [ ] **Stop `app.db` data loss:** Change `saveBuildAs()` (`internal/appdb/build.go:112`) from `DELETE FROM build` to `UPSERT` so `run` history survives saves; add schema v3 migration for `checklist_owned`, `maximize_colorless_first`, `gear_preference`, and multi-same-colour `gearset_augment`; add regression tests.
- [ ] **Fix live catalog & release bugs:** Remove `WITHOUT ROWID` from the 4 XML tables + add `PRAGMA journal_mode=DELETE; VACUUM;` in `etl/load.py` (immediately reclaims ~21 MiB and fixes `mode=ro` version reset); fix `package_release.sh:132` double-zip & macOS symlink handling; fix `catalog_seed.go:99` `*sql.DB` leak.

### Phase P1 — High-ROI Domain, Performance & UX Wins (1–2 Weeks)
- [ ] **Fix the 6 critical DDO engine bugs:** Remove `base_name` filigree set blocker (`optimizer.py:1226-1234`), enable all **429 Rare filigree bonuses** (`rules/extract.py:515`), store all augment `<Type>` tags and enforce DDO colour-slot compatibility for the 3,625 dual-colour + Colorless slots, map `PhysicalSheltering`/`MagicalSheltering`/`Sheltering`/`SchoolFocusNumber`/`SpellcastingImplement`/`SpellLoreNumeral`/`WizardryNumber`/`Speed`/`FortificationBypass` (and fix `MRRCap`), enable filigrees for ML 20–33 + honor `minor_artifact_filigree_slots` + accurate ML→slot defaults, and exempt iconic low-ML augments (`+2 Festive`, `Master's Gift`, LGS) from `min_ml = max_ml - 10`.
- [ ] **Quick 5× engine & startup speedup:** Eliminate O(N²) scans in `create_model()` (2.5–5.6 s → <150 ms), prune dead fixed-0 weapons & empty `w_vars` before variable creation, delete `reconcile_solution()` 7th GLPK pass in favor of `rules/evaluate.py`, fix `M_FOLD` dynamically, push SQLite `WHERE` filters into `catalog_source.py` (especially `resolve_equipped_items`), and embed `catalog.meta.json` + `catalog.db.zst` to kill the 62 MB every-launch `/tmp` copy.
- [ ] **Fix `LoadBuild` UUID resolution (`internal/appdb/build.go:325-387`)** so `identity_registry.json` actually protects saved builds on rename; wire `app.db`'s `owned_item` table for persistent Trove inventory.
- [ ] **High-leverage UX setup fixes:** Complete `STAT_TAXONOMY` (Abilities + R10 Defenses + synonyms), fix `App.svelte:137` 104 px socket crush, add visible per-slot Lock/Unlock padlocks + Exclude Item blacklist + Equip buttons in `OwnedItems`/`ItemSearch`, fix `gearsetFingerprint` to cover augments/filigrees, render `ResultPayload.warnings` and `SlotDetail.item.buffs` crediting, and strip `{@html item.Description}` XSS sink.

### Phase P2 — Core Architectural Leap (3–5 Weeks)
- [ ] **Upgrade MIP backend & formulation:** Migrate GLPK → **HiGHS** (`highspy`, MIT) or **OR-Tools CP-SAT** (Apache-2.0) + aggregate generic augments to colour pools + continuous value-bucketed `d_vars` (or CP-SAT `AddMaxEquality`) + item dominance pruning + Ring/Weapon symmetry collapse → target **<1–3 s proven-optimal solves**.
- [ ] **Ship Option C Dynamic Catalog OTA:** Implement `atomic.Pointer[CatalogSnapshot]`, versioned `catalog-vN.db` + `active_catalog.json` hot-swap, Ed25519 manifest verification, GitHub Actions daily `DDOBuilderV2` watcher + auto-drift PR workflow, `catalog:updated` frontend cache clear, and Settings → Local DDOBuilderV2 Folder override. Retire committed `bundled/*/catalog.db` and `releases/` from Git.
- [ ] **Ship Unified Build Intent & Variant Comparison UX:** Merge `StatSetPicker` + `CasterConfig` into Parameterized Archetype Builder, invert Owned Content to account-level profile (sourced from `catalog.db`), add Top-K Diverse Gearsets & Pin/Compare A-vs-B (including 1-click Set Bonus vs Sun/Moon comparison), upgrade `SlotAlternatives` & Pull/Farm `GearChecklist`.
- [ ] **Production Reliability & CI:** Add `exec.CommandContext` + `CancelOptimization` + `OnShutdown`, Wails `EventsEmit` log streaming, `db.SetMaxOpenConns(1)` + `BEGIN IMMEDIATE`, GitHub Actions multi-OS test/build matrix, `vitest` frontend suite, and fix `CFBundleIdentifier` / `build-mac.sh` venv path.

### Phase P3 — Strategic Evolution (2+ Months)
- [ ] **Deep DDO itemization:** Model Raid Set Augments & `<SetBonus>`/`<SuppressSetBonus/>` augments, inline `<ItemAugment><Augment>` choices (*Nearly Finished* / *Variant*), LGS & Slavers crafting, Armor legality (ASF/MaxDex/Dodge Cap/Centered/Docent), Augment ML Contagion, Baseline Build Bonus Vector, Minimum Thresholds/Floors, and Swap-Set optimization.
- [ ] **Ecosystem & Platform Modernization:** `.DDOBuild` importer/exporter, compact Discord-friendly Share Codes, Multi-Breakpoint Leveling Ladders (ML 5→10→15→20→29→34), Svelte 5 + Vite 6 + TS 5 upgrade, and evaluate Go-native `libhighs` to retire PyInstaller completely for a single ~25–30 MiB notarizable desktop binary.
