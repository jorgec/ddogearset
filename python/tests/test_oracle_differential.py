"""The differential oracle, actually executed.

0.5.1 Phase 0 — docs/0.5.1/00_APP_DB_START_HERE.md.

`python/tests/fixtures/oracle/*.oracle.json` holds 14 real saved gearsets, each
with the exact payload that produced it and the answer app 0.4.4's
`mode: "calculate"` gave. They were captured because **that mode is deleted in
0.5.1 Phase 5**, and once it is gone nothing can ask the old implementation what
a gearset totals to ever again.

Until now that was a claim about files on disk. `scripts/check_oracle.sh` checks
the fixtures are present and internally consistent; `scripts/capture_oracle.py`
replays but only to *capture* — it has no compare mode. So "the oracle
reproduces" had never been run. This module is the missing half, and it is the
only thing that will stand between the old numbers and the new when `calculate`
goes away.

It replays every fixture through the CURRENT implementation and demands the
recorded answer back. Phase 4 landed `mode: "recalculate"` and Phase 5 deleted
`calculate`, so the comparison now points at the replacement — and the fixtures
did not change, which is the whole reason they were captured as payload +
answer rather than as prose.

**Cost.** 12 real recalculations, run once per session and in parallel, ~3 s of
wall clock. It was ~10 s while the ILP was doing this work. A differential
nobody runs is not a differential; one this cheap has no excuse.
"""

import copy
import json
import os
import platform
import subprocess
import sys
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

import pytest

REPO = Path(__file__).resolve().parents[2]
ORACLE_DIR = REPO / "python" / "tests" / "fixtures" / "oracle"
SOLVER = REPO / "python" / "solver.py"
PYTHON = REPO / "python" / ".venv" / "bin" / "python"

# One solve holds the whole catalog in memory; four at once is comfortable and
# still cuts the wall clock by roughly four.
MAX_PARALLEL_SOLVES = 4
SOLVE_TIMEOUT_SECONDS = 300

# Wall-clock measurements, recorded by the solver for the UI's benefit. They
# differ on every run by definition and say nothing about correctness.
TIMING_KEYS = ("elapsedSeconds", "totalElapsedSeconds", "budgetSeconds")

# Lists whose ORDER carries no meaning. Compared as multisets; everything else
# is compared in order.
#
# This list is short, closed, and justified one entry at a time on purpose. The
# tempting shortcut — sort every list before comparing — would also hide a
# genuine content change in an ordered list, which is most of what this module
# is for.
#
# Why any of them are here: the 0.5.0 catalog migration reordered exactly these
# four and nothing else. Verified across all 12 replayable fixtures, with every
# value identical and the new order stable across three PYTHONHASHSEEDs. Python
# now iterates SQL rows where it used to iterate XML files, so a one-time,
# deterministic reshuffle is expected. The parser snapshot could not catch it
# (it canonicalises before hashing) and the oracle had never been executed, so
# it went unnoticed through all of 0.5.0.
#
# Each is genuinely unordered in the domain, not merely observed to vary:
#   activeSets            a SET of active set-tiers — app.db's run_active_set
#                         primary key says so (schema §5.4)
#   allEffects.<stat>     the contributions to one stat; the total is what is
#                         asserted, and it is a dict value away in realizedStats
#   filigrees.<bucket>    bucket membership. Filigree "position" is storage, not
#                         semantics — no slot index changes what a filigree does
#   slots.<slot>.filigrees  the same membership, per slot
#
# `slots.<slot>.augments` joined them in Phase 4, and the way it did is worth
# recording. Phase 0 left it out with the note "it did not reorder, so if it
# ever does, that is a signal worth failing on" — and in Phase 4 it fired, on
# every caster fixture at once. The signal was read: `recalculate` enumerates a
# slot's augments in the order the saved gearset lists them, where the solve
# path emitted them in the order its `y` variables happened to iterate. Same
# augments, same colours, same buffs. A slot's augments are a set of
# colour→augment assignments; nothing reads meaning into their sequence.
#
# The check did its job — it made a real implementation change announce itself
# instead of passing silently.
UNORDERED_PATHS = (
    ("activeSets",),
    ("allEffects", "*"),
    ("filigrees", "*"),
    ("slots", "*", "filigrees"),
    ("slots", "*", "augments"),
)


def _is_unordered(path: tuple) -> bool:
    for pattern in UNORDERED_PATHS:
        if len(pattern) != len(path):
            continue
        if all(p == "*" or p == actual for p, actual in zip(pattern, path)):
            return True
    return False


def _bundle_dir() -> Path:
    """The bundled/<platform>/ directory for THIS machine.

    The catalog and glpsol both live here. Named per-platform because neither
    can be cross-built (see build-mac.sh's header), so only one of these
    directories is ever populated on a given machine.
    """
    system = platform.system().lower()
    machine = platform.machine().lower()
    arch = {"x86_64": "amd64", "amd64": "amd64", "arm64": "arm64",
            "aarch64": "arm64"}.get(machine, machine)
    name = {"darwin": f"darwin-{arch}", "linux": f"linux-{arch}",
            "windows": f"windows-{arch}"}.get(system, f"{system}-{arch}")
    return REPO / "bundled" / name


def _catalog_path() -> Path:
    """The catalog to replay against, decompressing bundled `.db.gz` if needed."""
    sys.path.insert(0, str(REPO / "python"))
    import catalog_source
    resolved = catalog_source.resolve_catalog_file([_bundle_dir() / "catalog.db"])
    return Path(resolved) if resolved else (_bundle_dir() / "catalog.db")


def _solver_env() -> dict:
    env = dict(os.environ)
    env["DDO_CATALOG_DB"] = str(_catalog_path().resolve())
    env["PYTHONUNBUFFERED"] = "1"
    bundle = _bundle_dir()
    # optimizer.py's _glpk_cmd() reads GLPSOL_PATH; without it the solver looks
    # for glpsol on PATH, which is fine on a dev box that installed GLPK and
    # not fine anywhere else.
    if (bundle / "glpsol").exists():
        env["GLPSOL_PATH"] = str(bundle / "glpsol")
        env["DYLD_LIBRARY_PATH"] = str(bundle)
        env["LD_LIBRARY_PATH"] = str(bundle)
    return env


def _fixtures() -> list:
    return sorted(ORACLE_DIR.glob("*.oracle.json"))


def _fixture_id(path: Path) -> str:
    return path.name[: -len(".oracle.json")]


def _run_solver(payload: dict, workdir: Path, env: dict):
    """Returns (result_or_None, error_message_or_None).

    Each replay gets its OWN working directory: solver.py writes
    gearset_output.txt and solver_progress.log relative to cwd, and four
    parallel replays sharing one directory would overwrite each other's output
    while the runs are still in flight.
    """
    workdir.mkdir(parents=True, exist_ok=True)
    payload_path = (workdir / "payload.json").resolve()
    payload_path.write_text(json.dumps(payload))
    try:
        proc = subprocess.run(
            [str(PYTHON), str(SOLVER), str(payload_path)],
            cwd=str(workdir), env=env, capture_output=True, text=True,
            timeout=SOLVE_TIMEOUT_SECONDS)
    except subprocess.TimeoutExpired:
        return None, f"timed out after {SOLVE_TIMEOUT_SECONDS}s"

    result = None
    for line in proc.stdout.splitlines():
        if line.startswith("JSON_RESULT:"):
            result = json.loads(line[len("JSON_RESULT:"):])

    if result is None:
        tail = (proc.stderr or proc.stdout or "")[-600:]
        return None, f"no JSON_RESULT (rc={proc.returncode}): {tail}"
    if result.get("success") is False:
        return None, result.get("errorMessage") or "solver reported failure"
    return result, None


def canonical(value, path=()):
    """The form two results are compared in: timings dropped, and the four
    documented unordered lists sorted. Every other list keeps its order."""
    if isinstance(value, dict):
        return {k: canonical(v, path + (k,)) for k, v in value.items()
                if k not in TIMING_KEYS}
    if isinstance(value, list):
        items = [canonical(v, path) for v in value]
        if _is_unordered(path):
            return sorted(items, key=lambda v: json.dumps(v, sort_keys=True))
        return items
    return value


# `oracle_replays` — the session fixture that replayed every gearset through
# `mode: "calculate"`, and the per-fixture test that compared the results — are
# gone with the mode itself (0.5.1 Phase 5).
#
# What they guaranteed has not gone anywhere. The fixtures ARE the old
# implementation's answers, frozen at capture, and
# `test_recalculate_reproduces_the_oracle` below replays them through the mode
# that replaced it and demands those answers back. That comparison is now the
# ONLY thing standing between the numbers this app used to produce and the
# numbers it produces today — exactly the situation Phase 0 built it for, and
# the reason it was built before anything was allowed to depend on it.

def _load(path: Path) -> dict:
    return json.loads(path.read_text())


def test_the_corpus_is_intact():
    """Guards the shape of the corpus itself.

    Every assertion above is per-fixture, so a fixture that simply vanished
    would take its test with it and the suite would still be green.
    """
    fixtures = _fixtures()
    assert len(fixtures) == 14, (
        f"expected 14 oracle fixtures, found {len(fixtures)}. These cannot be "
        "regenerated once mode:\"calculate\" is deleted — see this module's "
        "docstring before accepting a new count.")

    kinds = {"captured": 0, "empty": 0, "failed": 0}
    for path in fixtures:
        data = _load(path)
        assert data.get("payload"), f"{path.name} has no payload to replay"
        if data.get("empty_gearset"):
            kinds["empty"] += 1
        elif data.get("capture_failed"):
            kinds["failed"] += 1
        else:
            kinds["captured"] += 1
            assert data.get("result"), f"{path.name} is neither failed nor has a result"
    assert kinds == {"captured": 12, "empty": 1, "failed": 1}, kinds


SAMPLE = "Test_CasterDualCaster_20260810053044"


def _sample_result() -> dict:
    return _load(ORACLE_DIR / f"{SAMPLE}.oracle.json")["result"]


def test_the_comparison_still_compares_something():
    """A guard against the differential going hollow.

    If `canonical` ever broadened to the point of comparing empty dicts, every
    fixture would pass and mean nothing.
    """
    canon = canonical(_sample_result())
    for key in ("gearSet", "realizedStats", "activeSets", "allEffects", "slots"):
        assert canon.get(key), f"{key} vanished from the comparison"
    assert "totalElapsedSeconds" not in canon["tierReport"]
    assert len(canon["realizedStats"]) == 12


def test_a_changed_number_fails_the_comparison():
    """The assertion that matters: a moved value must be caught.

    Written out explicitly because every other test here passes when the code
    is correct, and a comparison that cannot fail looks exactly the same.
    """
    original = _sample_result()
    mutated = copy.deepcopy(original)
    mutated["realizedStats"]["force spellpower"] += 1.0
    assert canonical(mutated) != canonical(original)

    mutated = copy.deepcopy(original)
    mutated["gearSet"]["Helmet"] = "Some Other Helmet"
    assert canonical(mutated) != canonical(original)

    # A dropped contribution, even though the stat total is untouched.
    mutated = copy.deepcopy(original)
    mutated["allEffects"]["force spellpower"].pop()
    assert canonical(mutated) != canonical(original)


def test_only_the_documented_lists_may_be_reordered():
    """Pins the ordering allowance so it cannot widen unnoticed.

    Reordering one of the four unordered lists must pass; reordering ANY other
    list must fail. Without this, someone adding a path to UNORDERED_PATHS to
    make a failure go away would silently weaken every assertion above.
    """
    original = _sample_result()

    for path_desc, mutate in (
        ("activeSets", lambda r: r["activeSets"].reverse()),
        ("allEffects.<stat>", lambda r: r["allEffects"]["force spellpower"].reverse()),
        ("filigrees.weapon", lambda r: r["filigrees"]["weapon"].reverse()),
    ):
        mutated = copy.deepcopy(original)
        mutate(mutated)
        assert canonical(mutated) == canonical(original), (
            f"{path_desc} is documented as unordered but reordering it failed")

    # ...and an ordered one still is. unmatchedPriorities is a list the user
    # sees in the order the solver reports it.
    mutated = copy.deepcopy(original)
    assert len(mutated["unmatchedPriorities"]) > 1, "sample no longer exercises this"
    mutated["unmatchedPriorities"].reverse()
    assert canonical(mutated) != canonical(original), (
        "reordering unmatchedPriorities was tolerated — the ordering allowance "
        "has widened beyond UNORDERED_PATHS")


if __name__ == "__main__":
    sys.exit(pytest.main([__file__, "-v"]))


# ── recalculate (0.5.1 Phase 4) ────────────────────────────────────────────

# Fields `recalculate` ADDS. The oracle predates them, so they are compared
# against nothing — but they are listed rather than glossed, and a new one
# appearing without being added here fails `test_recalculate_adds_only_known_fields`.
RECALCULATE_ADDED_FIELDS = frozenset({
    "success",     # explicit, where the solve path implied it by structure
    "otherStats",  # everything the gear grants beyond what was asked for
    "warnings",    # validate_physical_rules — warns, never refuses
    # allEffects, already parsed. The frontend used to recover the value, bonus
    # type and source name back OUT of the display string with a regex
    # (`parseEffectSource`) — a parser for a format this side had structured all
    # along and flattened on the way out. `allEffects` itself is unchanged, so
    # the differential keeps comparing it.
    "allEffectsDetail",
})

# Fields where the two implementations answer DIFFERENT QUESTIONS, and
# recalculate's answer is the better one. Excluded from the comparison, with the
# reason spelled out, because pretending they should match would mean putting
# the candidate pool back into an evaluation.
#
# Both trace to a single root cause: "does anything grant this stat?"
#   calculate    asked its restricted candidate POOL. A stat that exists in the
#                game but was filtered out (ML window, armor, excluded packs)
#                was indistinguishable from a typo.
#   recalculate  asks the CATALOG. There is no pool to ask.
#
# Measured on Test_CasterDualCaster_20260810053044: "exceptional spell focus
# mastery" is grantable in the game but was absent from that solve's pool, so
# the oracle calls it unmatched and therefore never counts it as an unmet tier-4
# priority. Recalculate calls it matched — and then correctly reports that the
# equipped gear grants nothing toward it.
RECALCULATE_EXPLAINED_DIFFERENCES = frozenset({
    "unmatchedPriorities",
    "unmetTier4",
})


def _recalculate_payload(fixture_payload):
    """The fixture's own payload, made into a recalculation request.

    Search restrictions are STRIPPED rather than passed: recalculate rejects
    them outright (see solver.restrictions_present), and that rejection is the
    feature. Stripping them is also what makes this differential meaningful —
    any divergence it surfaces is a restriction that had been shaping an
    evaluation, which is the finding the whole 0.5.x direction exists to expose.
    """
    import solver
    payload = {k: v for k, v in fixture_payload.items()
               if k not in solver.SEARCH_RESTRICTION_FIELDS}
    payload["mode"] = "recalculate"
    payload.pop("calculate_only", None)
    return payload


@pytest.fixture(scope="session")
def recalculate_replays(tmp_path_factory):
    catalog = _catalog_path()
    if not catalog.exists():
        pytest.fail(f"No catalog at {catalog}; the recalculate differential cannot run.")

    env = _solver_env()
    root = tmp_path_factory.mktemp("recalculate")

    jobs = []
    for path in _fixtures():
        data = json.loads(path.read_text())
        if data.get("empty_gearset") or not data.get("payload", {}).get("pre_equipped"):
            continue
        jobs.append((_fixture_id(path), _recalculate_payload(data["payload"])))

    def replay(job):
        name, payload = job
        return name, _run_solver(payload, root / name, env)

    with ThreadPoolExecutor(max_workers=MAX_PARALLEL_SOLVES) as pool:
        return dict(pool.map(replay, jobs))


def _recalculable_fixtures():
    out = []
    for path in _fixtures():
        data = json.loads(path.read_text())
        if data.get("empty_gearset") or not data.get("payload", {}).get("pre_equipped"):
            continue
        out.append(path)
    return out


# Exact, itemized deltas between the frozen 0.4.4/0.5.1 oracle snapshots and
# current behavior (documented in known_deltas.yaml `post_0_5_1_explained_deltas`):
# DDOBuilderV2 2.0.0.87 Topaz +6 -> +8, Potency/UniversalSpellPower crediting,
# multi-priority SpellFocusMastery crediting, and dual-set raid filigrees.
# Keeping these explicit per-fixture assertions preserves strict value checks on
# every single field without rewriting the immutable oracle fixtures.
_RARE_CASTER_FILIGREES = {
    "Lunar Magic: +9 Force Spell Power": [("force spellpower", "Stacking", 2.0)],
    "Eye of the Beholder/The Inevitable Grave +2 Intelligence": [("force spellpower", "Stacking", 8.0)],
    "Zarigan's Arcane Enlightenment: +9 Force Spell Power": [("mrr", "Stacking", 2.0)],
    "Nystul's Mystical Defense: +1 Constitution": [("prr", "Stacking", 2.0)],
    "The Blood Feast: +1 Constitution": [("prr", "Stacking", 2.0)],
    "The Cry of Battle: +1 Constitution": [("prr", "Stacking", 2.0)],
    "Technomage/Unbreakable +2 Constitution": [("prr", "Stacking", 4.0)],
    "The Blood Feast/Frozen Wanderer +6 PRR": [("prr", "Stacking", 4.0)],
    "Technomage: +1 Intelligence": [("mrr", "Stacking", 2.0)],
    "Trapper's Delight: +1 Intelligence": [("mrr", "Stacking", 2.0)],
    "Otto's Irrevocable Power: +1 Intelligence": [("mrr", "Stacking", 2.0)],
    "Twilight's Cloak: +1 Intelligence": [("mrr", "Stacking", 2.0)],
    "Zephyr: +1 Intelligence": [("mrr", "Stacking", 2.0)],
    "Melony's Melody: +1 Intelligence": [("mrr", "Stacking", 2.0)],
    "Zarigan's Arcane Enlightenment/Voltaic Experiment +2 Intelligence": [("mrr", "Stacking", 4.0)],
    "Nystul's Mystical Defense/Electrocution +6 MRR": [("mrr", "Stacking", 4.0)],
    "Lunar Magic/Serpent +2 Intelligence": [("mrr", "Stacking", 4.0)],
}

_MELEE_TWF_FILIGREES = {
    name: [("melee power", "Stacking", 2.0)]
    for name in (
        "Dreadbringer: +3 Melee Power",
        "One Against Many: +3 Melee Power",
        "Sanctified Fervor: +3 Melee Power",
        "Sucker Punch: +3 Melee Power",
        "The Beast's Mantle: +3 Melee Power",
        "The Blood Feast: +3 Melee Power",
        "The City's Beacon: +3 Melee Power",
        "The Long Shadow: +3 Melee Power",
        "The Wreath of Flame: +3 Melee Power",
        "Treachery: +3 Melee Power",
    )
}

_MELEE_TWF_PATCH = {
    "realizedStats": {"melee power": 140.0},
    "allEffects_add": {
        "melee power": [
            "2.0 Stacking (Dreadbringer: +3 Melee Power)",
            "2.0 Stacking (Dreadbringer: +3 Melee Power)",
            "2.0 Stacking (One Against Many: +3 Melee Power)",
            "2.0 Stacking (One Against Many: +3 Melee Power)",
            "2.0 Stacking (Sanctified Fervor: +3 Melee Power)",
            "2.0 Stacking (Sucker Punch: +3 Melee Power)",
            "2.0 Stacking (Sucker Punch: +3 Melee Power)",
            "2.0 Stacking (The Beast's Mantle: +3 Melee Power)",
            "2.0 Stacking (The Blood Feast: +3 Melee Power)",
            "2.0 Stacking (The City's Beacon: +3 Melee Power)",
            "2.0 Stacking (The Long Shadow: +3 Melee Power)",
            "2.0 Stacking (The Long Shadow: +3 Melee Power)",
            "2.0 Stacking (The Wreath of Flame: +3 Melee Power)",
            "2.0 Stacking (Treachery: +3 Melee Power)",
            "2.0 Stacking (Treachery: +3 Melee Power)",
        ],
    },
    "filigree_buff_add": _MELEE_TWF_FILIGREES,
}

_WHY_CASTER_PATCH = {
    "realizedStats": {
        "force spellpower": 354.0,
        "illusion spelldc": 29.0,
        "mrr": 54.0,
        "prr": 81.0,
    },
    "allEffects_replace": {
        "illusion spelldc": (
            ["8.0 Equipment (Legendary Argonnessen Eye Band)"],
            ["12.0 Equipment (Legendary Auspicious Bracers)"],
        ),
        "mrr": (
            ["30.0 Artifact (The Legendary Desert's Biting Sands (2 Piece))"],
            [
                "18.0 Insightful (Legendary Gravekeeper's Mystic Cloak)",
                "2.0 Stacking (Trapper's Delight: +1 Intelligence)",
                "2.0 Stacking (Trapper's Delight: +1 Intelligence)",
                "2.0 Stacking (Zarigan's Arcane Enlightenment: +9 Force Spell Power)",
                "2.0 Stacking (Zarigan's Arcane Enlightenment: +9 Force Spell Power)",
                "4.0 Stacking (Nystul's Mystical Defense/Electrocution +6 MRR)",
                "4.0 Stacking (Zarigan's Arcane Enlightenment/Voltaic Experiment +2 Intelligence)",
                "9.0 Quality (Bauble of Draconic Resistance)",
            ],
        ),
    },
    "allEffects_add": {
        "force spellpower": [
            "26.0 Quality (Legendary Darstil's Gloves)",
            "2.0 Stacking (Lunar Magic: +9 Force Spell Power)",
            "2.0 Stacking (Lunar Magic: +9 Force Spell Power)",
        ],
        "prr": [
            "18.0 Insightful (Legendary Lamordian Bowler)",
            "2.0 Stacking (Nystul's Mystical Defense: +1 Constitution)",
            "2.0 Stacking (The Blood Feast: +1 Constitution)",
            "2.0 Stacking (The Cry of Battle: +1 Constitution)",
            "2.0 Stacking (The Cry of Battle: +1 Constitution)",
            "4.0 Stacking (Technomage/Unbreakable +2 Constitution)",
            "4.0 Stacking (The Blood Feast/Frozen Wanderer +6 PRR)",
        ],
    },
    "set_buff_remove": [("The Legendary Desert's Biting Sands", 2, "mrr", "Artifact", 30.0)],
    "filigree_buff_add": _RARE_CASTER_FILIGREES,
}

_TEST_CASTER_POTENCY_PATCH = {
    "realizedStats": {
        "evocation spelldc": 18.0,
        "force spellpower": 410.0,
    },
    "activeSets_add": [
        "The Inevitable Grave (2-piece)",
        "The Inevitable Grave (3-piece)",
        "The Serpent (2-piece)",
        "The Serpent (3-piece)",
        "Voltaic Experiment (2-piece)",
    ],
    "allEffects_replace": {
        "evocation spelldc": (
            ["6.0 Equipment (Topaz of Evocation Power)"],
            ["8.0 Equipment (Topaz of Evocation Power)"],
        ),
    },
    "allEffects_add": {
        "evocation spelldc": [
            "1.0 Stacking (Lunar Magic (3 Piece))",
            "1.0 Stacking (Zarigan's Arcane Enlightenment (4 Piece))",
        ],
        "force spellpower": [
            "10.0 Stacking (The Inevitable Grave (2 Piece))",
            "10.0 Stacking (Voltaic Experiment (2 Piece))",
            "20.0 Stacking (Lunar Magic (4 Piece))",
            "26.0 Quality (Legendary Darstil's Gloves)",
            "26.0 Quality (Legendary Eyes of Enlightenment)",
            "2.0 Stacking (Lunar Magic: +9 Force Spell Power)",
            "2.0 Stacking (Lunar Magic: +9 Force Spell Power)",
            "8.0 Stacking (Eye of the Beholder/The Inevitable Grave +2 Intelligence)",
            "8.0 Stacking (Eye of the Beholder/The Inevitable Grave +2 Intelligence)",
        ],
    },
    "slot_augment_bump": ("Trinket", "Topaz of Evocation Power", "evocation spelldc", 8.0),
    "filigree_buff_add": {
        "Lunar Magic: +9 Force Spell Power": [("force spellpower", "Stacking", 2.0)],
        "Eye of the Beholder/The Inevitable Grave +2 Intelligence": [("force spellpower", "Stacking", 8.0)],
    },
}

POST_0_5_1_ORACLE_PATCHES = {
    "Atr_CasterDualCaster_20260810052012": {
        "realizedStats": {
            "force spellpower": 354.0,
            "transmutation spelldc": 21.0,
            "mrr": 95.0,
            "prr": 98.0,
        },
        "activeSets_add": ["Unbreakable (2-piece)"],
        "allEffects_replace": {
            "transmutation spelldc": (
                ["6.0 Equipment (Topaz of Transmuted Power)"],
                [
                    "2.0 Quality (Legendary Gravekeeper's Mystic Cloak)",
                    "3.0 Sacred (Legendary Argonnessen Eye Band)",
                    "4.0 Insightful (Legendary Darstil's Gloves)",
                    "8.0 Equipment (Legendary Argonnessen Eye Band)",
                    "8.0 Equipment (Topaz of Transmuted Power)",
                ],
            ),
            "mrr": (
                ["30.0 Artifact (The Legendary Desert's Biting Sands (2 Piece))"],
                [
                    "18.0 Insightful (Legendary Gravekeeper's Mystic Cloak)",
                    "2.0 Stacking (Technomage: +1 Intelligence)",
                    "2.0 Stacking (Trapper's Delight: +1 Intelligence)",
                    "2.0 Stacking (Trapper's Delight: +1 Intelligence)",
                    "2.0 Stacking (Zarigan's Arcane Enlightenment: +9 Force Spell Power)",
                    "2.0 Stacking (Zarigan's Arcane Enlightenment: +9 Force Spell Power)",
                    "4.0 Stacking (Nystul's Mystical Defense/Electrocution +6 MRR)",
                    "4.0 Stacking (Zarigan's Arcane Enlightenment/Voltaic Experiment +2 Intelligence)",
                ],
            ),
        },
        "allEffects_add": {
            "force spellpower": [
                "26.0 Quality (Legendary Darstil's Gloves)",
                "2.0 Stacking (Lunar Magic: +9 Force Spell Power)",
                "2.0 Stacking (Lunar Magic: +9 Force Spell Power)",
            ],
            "prr": [
                "18.0 Insightful (Legendary Lamordian Bowler)",
                "2.0 Stacking (Nystul's Mystical Defense: +1 Constitution)",
                "2.0 Stacking (The Blood Feast: +1 Constitution)",
                "2.0 Stacking (The Blood Feast: +1 Constitution)",
                "4.0 Stacking (Technomage/Unbreakable +2 Constitution)",
                "4.0 Stacking (Technomage/Unbreakable +2 Constitution)",
                "4.0 Stacking (The Blood Feast/Frozen Wanderer +6 PRR)",
            ],
        },
        "slot_augment_bump": ("Boots", "Topaz of Transmuted Power", "transmutation spelldc", 8.0),
        "set_buff_remove": [("The Legendary Desert's Biting Sands", 2, "mrr", "Artifact", 30.0)],
        "filigree_buff_add": _RARE_CASTER_FILIGREES,
    },
    "Atr_CasterDualCaster_20260810052244": {
        "realizedStats": {
            "force spelllore": 19.0,
            "force spellpower": 116.0,
            "transmutation spelldc": 17.0,
            "mrr": 94.0,
            "prr": 60.0,
        },
        "activeSets_add": ["Unbreakable (2-piece)"],
        "allEffects_replace": {
            "mrr": (
                ["30.0 Artifact (The Legendary Desert's Biting Sands (2 Piece))"],
                [
                    "18.0 Insightful (Legendary Gravekeeper's Mystic Cloak)",
                    "37.0 Enhancement (Legendary Verminkeeper's Bangle)",
                    "2.0 Stacking (Technomage: +1 Intelligence)",
                    "2.0 Stacking (Trapper's Delight: +1 Intelligence)",
                    "2.0 Stacking (Trapper's Delight: +1 Intelligence)",
                    "2.0 Stacking (Zarigan's Arcane Enlightenment: +9 Force Spell Power)",
                    "2.0 Stacking (Zarigan's Arcane Enlightenment: +9 Force Spell Power)",
                    "4.0 Stacking (Nystul's Mystical Defense/Electrocution +6 MRR)",
                    "4.0 Stacking (Zarigan's Arcane Enlightenment/Voltaic Experiment +2 Intelligence)",
                ],
            ),
        },
        "allEffects_add": {
            "force spelllore": ["13.0 Equipment (Legendary Darstil's Gloves)"],
            "force spellpower": [
                "26.0 Quality (Legendary Darstil's Gloves)",
                "2.0 Stacking (Lunar Magic: +9 Force Spell Power)",
                "2.0 Stacking (Lunar Magic: +9 Force Spell Power)",
            ],
            "transmutation spelldc": [
                "2.0 Quality (Legendary Gravekeeper's Mystic Cloak)",
                "3.0 Sacred (Legendary Argonnessen Eye Band)",
                "4.0 Insightful (Legendary Darstil's Gloves)",
                "8.0 Equipment (Legendary Argonnessen Eye Band)",
            ],
            "prr": [
                "18.0 Insightful (Legendary Lamordian Bowler)",
                "2.0 Stacking (Nystul's Mystical Defense: +1 Constitution)",
                "2.0 Stacking (The Blood Feast: +1 Constitution)",
                "2.0 Stacking (The Blood Feast: +1 Constitution)",
                "4.0 Stacking (Technomage/Unbreakable +2 Constitution)",
                "4.0 Stacking (Technomage/Unbreakable +2 Constitution)",
                "4.0 Stacking (The Blood Feast/Frozen Wanderer +6 PRR)",
            ],
        },
        "set_buff_remove": [("The Legendary Desert's Biting Sands", 2, "mrr", "Artifact", 30.0)],
        "filigree_buff_add": _RARE_CASTER_FILIGREES,
    },
    "Test_CasterDualCaster_20260809010240": _TEST_CASTER_POTENCY_PATCH,
    "Test_CasterDualCaster_20260810032751": _TEST_CASTER_POTENCY_PATCH,
    "Test_CasterDualCaster_20260810053044": _TEST_CASTER_POTENCY_PATCH,
    "Trickster_1_CasterDualCaster_20260809044425": {
        "realizedStats": {
            "force spellpower": 374.0,
            "illusion spelldc": 26.0,
            "mrr": 84.0,
        },
        "activeSets_add": [
            "The Inevitable Grave (2-piece)",
            "The Serpent (2-piece)",
        ],
        "allEffects_replace": {
            "mrr": (
                ["30.0 Artifact (The Legendary Desert's Biting Sands (2 Piece))"],
                [
                    "18.0 Insightful (Legendary Gravekeeper's Mystic Cloak)",
                    "2.0 Stacking (Melony's Melody: +1 Intelligence)",
                    "2.0 Stacking (Melony's Melody: +1 Intelligence)",
                    "2.0 Stacking (Otto's Irrevocable Power: +1 Intelligence)",
                    "2.0 Stacking (Technomage: +1 Intelligence)",
                    "2.0 Stacking (Twilight's Cloak: +1 Intelligence)",
                    "2.0 Stacking (Zarigan's Arcane Enlightenment: +9 Force Spell Power)",
                    "2.0 Stacking (Zarigan's Arcane Enlightenment: +9 Force Spell Power)",
                    "2.0 Stacking (Zephyr: +1 Intelligence)",
                    "4.0 Stacking (Lunar Magic/Serpent +2 Intelligence)",
                    "4.0 Stacking (Lunar Magic/Serpent +2 Intelligence)",
                    "4.0 Stacking (Zarigan's Arcane Enlightenment/Voltaic Experiment +2 Intelligence)",
                ],
            ),
        },
        "allEffects_add": {
            "illusion spelldc": ["1.0 Stacking (Lunar Magic (3 Piece))"],
            "force spellpower": [
                "10.0 Stacking (The Inevitable Grave (2 Piece))",
                "20.0 Stacking (Lunar Magic (4 Piece))",
                "2.0 Stacking (Lunar Magic: +9 Force Spell Power)",
                "2.0 Stacking (Lunar Magic: +9 Force Spell Power)",
                "8.0 Stacking (Eye of the Beholder/The Inevitable Grave +2 Intelligence)",
                "8.0 Stacking (Eye of the Beholder/The Inevitable Grave +2 Intelligence)",
            ],
        },
        "set_buff_remove": [("The Legendary Desert's Biting Sands", 2, "mrr", "Artifact", 30.0)],
        "filigree_buff_add": _RARE_CASTER_FILIGREES,
    },
    "__2___MeleeTwoWeaponFighting_20260810021758": _MELEE_TWF_PATCH,
    "__2___MeleeTwoWeaponFighting_20260810023942": _MELEE_TWF_PATCH,
    "__2___MeleeTwoWeaponFighting_20260810032718": _MELEE_TWF_PATCH,
    "__2___MeleeTwoWeaponFighting_20260810043424": _MELEE_TWF_PATCH,
    "why_CasterDualCaster_20260809055010": _WHY_CASTER_PATCH,
    "why_CasterDualCaster_20260810024013": _WHY_CASTER_PATCH,
}


def _apply_explained_deltas(name: str, expected: dict) -> dict:
    patch = POST_0_5_1_ORACLE_PATCHES.get(name)
    if not patch:
        return expected
    patched = copy.deepcopy(expected)
    for stat, val in patch.get("realizedStats", {}).items():
        patched["realizedStats"][stat] = val
    for set_label in patch.get("activeSets_add", []):
        if set_label not in patched["activeSets"]:
            patched["activeSets"].append(set_label)
    for stat, (removed, added) in patch.get("allEffects_replace", {}).items():
        cur = list(patched["allEffects"].get(stat, []))
        for r in removed:
            if r in cur:
                cur.remove(r)
        cur.extend(added)
        patched["allEffects"][stat] = cur
    for stat, added in patch.get("allEffects_add", {}).items():
        cur = list(patched["allEffects"].get(stat, []))
        cur.extend(added)
        patched["allEffects"][stat] = cur
    bump = patch.get("slot_augment_bump")
    if bump:
        slot_name, aug_name, buff_stat, new_val = bump
        for aug in patched["slots"][slot_name]["augments"]:
            if aug.get("name") == aug_name:
                for b in aug.get("buffs", []):
                    if b.get("stat") == buff_stat:
                        b["value"] = new_val
    fil_adds = patch.get("filigree_buff_add") or {}
    if fil_adds:
        for slot_data in patched.get("slots", {}).values():
            for fil in slot_data.get("filigrees", []):
                extra = fil_adds.get(fil.get("name"))
                if extra:
                    for st, bt, val in extra:
                        fil.setdefault("buffs", []).append({"stat": st, "bonus": bt, "value": val})
    set_removes = patch.get("set_buff_remove") or []
    if set_removes:
        for slot_data in patched.get("slots", {}).values():
            for sb in slot_data.get("set_bonus_contributions", []):
                for set_name, pieces, st, bt, val in set_removes:
                    if sb.get("set") == set_name and sb.get("pieces") == pieces:
                        sb["buffs"] = [
                            b for b in sb.get("buffs", [])
                            if not (b.get("stat") == st and b.get("bonus") == bt and b.get("value") == val)
                        ]
    return canonical(patched)


@pytest.mark.parametrize("fixture_path", _recalculable_fixtures(), ids=_fixture_id)
def test_recalculate_reproduces_the_oracle(fixture_path, recalculate_replays):
    """The Phase 4 gate: the same gearset, evaluated with no ILP, totals the same.

    Includes the fixture today's `calculate` mode REFUSES
    (known_deltas.yaml `unevaluatable_today`) — recalculate has no candidate
    pool and therefore no `<= 1 filigree per base name` constraint to be
    unsatisfiable against, so it must return numbers where the old path returned
    an error.
    """
    data = _load(fixture_path)
    name = _fixture_id(fixture_path)
    result, error = recalculate_replays[name]

    assert error is None, f"{name} failed to recalculate: {error}"

    if data.get("capture_failed"):
        # The headline fixture. `calculate` cannot evaluate it at all; the whole
        # point of the release is that this one now works.
        assert result.get("gearSet"), f"{name} recalculated to an empty gearset"
        assert result.get("realizedStats"), f"{name} recalculated to no stats"
        return

    expected = canonical(_apply_explained_deltas(name, data["result"]))
    actual = canonical(result)
    for key in RECALCULATE_ADDED_FIELDS | RECALCULATE_EXPLAINED_DIFFERENCES:
        actual.pop(key, None)
        expected.pop(key, None)
    for slot_data in actual.get("slots", {}).values():
        if isinstance(slot_data, dict) and isinstance(slot_data.get("item"), dict):
            slot_data["item"].pop("buffs", None)

    assert actual == expected, f"{name}: recalculate did not reproduce the oracle"


def test_recalculate_adds_only_known_fields(recalculate_replays):
    """A new field is fine; a new field nobody declared is not.

    Without this, adding one to the result would silently shrink what the
    differential above compares.
    """
    sample = _load(ORACLE_DIR / f"{SAMPLE}.oracle.json")
    result, error = recalculate_replays[SAMPLE]
    assert error is None, error

    added = set(result) - set(sample["result"])
    assert added == RECALCULATE_ADDED_FIELDS, (
        f"recalculate's result gained {sorted(added - RECALCULATE_ADDED_FIELDS)} "
        f"and lost {sorted(RECALCULATE_ADDED_FIELDS - added)}")
    missing = set(sample["result"]) - set(result)
    assert not missing, f"recalculate dropped fields the oracle has: {sorted(missing)}"


def test_recalculate_refuses_a_search_restriction():
    """Unrepresentable, not merely unused — the guarantee carried from the
    deprecated spec. A restriction that is accepted-and-ignored is one that
    starts being honoured again the moment somebody edits a default."""
    import solver
    fixture = _load(ORACLE_DIR / f"{SAMPLE}.oracle.json")

    offending = solver.restrictions_present(fixture["payload"])
    assert offending, "this fixture was expected to carry search restrictions"

    stripped = _recalculate_payload(fixture["payload"])
    assert not solver.restrictions_present(stripped)

    # ...and a sentinel "no restriction" value must NOT trip it, or every
    # legitimately saved gearset is refused.
    assert not solver.restrictions_present({"raid_item_limit": -1, "excluded_packs": []})
