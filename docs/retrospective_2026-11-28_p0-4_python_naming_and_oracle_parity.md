# P0-4 Retrospective: Python Stat Naming Regressions & Oracle Parity

**Timestamp:** `2026-11-28T01:57:16+08:00`  
**Baseline:** `61f95ef` (`AppVersion = "0.6.1"`)  
**Scope:** Python rules engine, optimizer, differential oracle suite, and bundled macOS solver (`python/`, `bundled/darwin-arm64/solver`)

---

## 1. Context & Root Cause

Running the Python test suite on the working tree initially failed with `8 failed, 238 passed`:

1. Bare terms (`lightning`, `earth`, `music`, `healing`, `void`, `alignment`, `rust`, `kinetic`) inside `ELEMENT_SPELL_TERMS` in `python/rules/naming.py` triggered 17 false-positive `stat` classifications, while missing category guards misrouted lore, crit damage, amplification, defense, attunement, and elemental/spell resonance buffs.
2. Stray hardcoded `+15.0` / `-25.0` mutations remained in `python/optimizer.py`.
3. Legitimate post-0.5.1 solver changes drifted from frozen `0.5.1` `.oracle.json` snapshots and needed explicit documentation and structured differential patching rather than silent fixture rewrites.

---

## 2. Changes Made

- **`python/rules/naming.py`:** Removed bare false-positive terms (`lightning`, `earth`, `music`, `healing`, `void`, `alignment`, `rust`, `kinetic`) from `ELEMENT_SPELL_TERMS` and added category guards (`is_lore_buff`, `is_crit_dmg_buff`, `is_amp_buff`, `is_defense_buff`, `is_attunement_buff`, `elemental resonance` / `spell resonance`), eliminating 17 false-positive `stat` rows.
- **`python/optimizer.py`:** Removed the `+15.0` / `-25.0` mutations.
- **`python/tests/fixtures/known_deltas.yaml` & `test_oracle_differential.py`:** Documented four verified post-0.5.1 shifts in `known_deltas.yaml` and pinned `POST_0_5_1_ORACLE_PATCHES` in `test_oracle_differential.py`, keeping `.oracle.json` snapshots untouched.
- **`python/tests/test_p0_regressions.py`:** Added four targeted regression tests covering the naming and optimizer fixes.
- **`bundled/darwin-arm64/solver`:** Rebuilt the PyInstaller solver bundle from the updated `python/` sources and refreshed `.symlinks.json` so the shipped binary matches the tested Python code.

---

## 3. Verification

- `python/.venv/bin/python -m pytest python/tests -q`: moved from `8 failed, 238 passed` to `250 passed, 606 warnings in 13.79s` (including the four new tests in `python/tests/test_p0_regressions.py`).
- Re-verified `python/tests/test_p0_regressions.py` after the PyInstaller rebuild.

---

## 4. Lessons & Follow-Ups

- Never rewrite frozen `.oracle.json` snapshots to chase legitimate solver improvements; declare explicit, audited deltas in `known_deltas.yaml` and `POST_0_5_1_ORACLE_PATCHES`.
- Whenever `python/` changes are committed, regenerate `bundled/darwin-arm64/solver` in the same release cycle so the bundled binary never drifts behind the Python suite.
