"""Identity resolution against the checked-in registry.

See docs/0.5.0/00_ETL_START_HERE.md §6. The rule this module exists to enforce:
**once minted, a UUID never changes.** Deterministic v5 hashing alone cannot
promise that (a rename changes the natural key, and therefore the hash), so
identity is pinned in `etl/identity_registry.json` and hashing is only how a
*new* entity gets a UUID the first time it is ever seen.

This module never writes app-facing data. It answers one question per natural
key — "what UUID does this get, and why" — and returns a report the caller uses
to update the registry file and render the drift report.
"""

from __future__ import annotations

import difflib
import gzip
import json
import os
import re
import sqlite3
import tempfile
import uuid
from dataclasses import dataclass, field
from pathlib import Path
from typing import Dict, List, Optional

# Fixed namespace UUID for this application. Never changes — it seeds every
# per-kind namespace below via uuid5, so those are themselves deterministic
# and need not be hardcoded separately.
_APP_NAMESPACE = uuid.UUID("6f9c7f2e-6b8b-4e9b-8c1a-2f7b5e9d3a11")

DEFAULT_LINEAGE_ID = str(uuid.uuid5(_APP_NAMESPACE, "ddogearset:registry-lineage:v1"))

NAMESPACES = {
    kind: uuid.uuid5(_APP_NAMESPACE, f"ddogearset:{kind}")
    for kind in ("item", "item_family", "augment", "filigree", "filigree_base",
                "gear_set", "set_tier", "stat", "quest")
}

# "Clean derivation" — the ONLY automatic rename resolutions. Anything else is
# a guess, and a wrong guess silently rewrites what a saved gearset means.
# Mirrors rules.provenance.RAID_UPGRADE_TIER_PREFIXES; not imported directly so
# this module has zero dependency on python/rules — identity resolution is
# infrastructure, not a domain rule.
_TIER_PREFIXES = ("Epic ", "Legendary ", "Mythic ", "Perfected ", "Elite ")
_VERSION_OF_RE = re.compile(r'(?:upgraded )?version of\s+(.+)', re.IGNORECASE)


def _normalize_whitespace(name: str) -> str:
    return re.sub(r'\s+', ' ', name).strip()


def _strip_tier_prefix(name: str) -> Optional[str]:
    for prefix in _TIER_PREFIXES:
        if name.startswith(prefix):
            return name[len(prefix):]
    return None


def _is_clean_derivation(old_key: str, new_key: str) -> Optional[str]:
    """Returns a short reason string if `new_key` is a clean derivation of
    `old_key`, else None. Order matters only for the reason text."""
    if _normalize_whitespace(old_key).lower() == _normalize_whitespace(new_key).lower():
        return "whitespace/case normalization"

    old_stripped = _strip_tier_prefix(old_key)
    new_stripped = _strip_tier_prefix(new_key)
    base_old = old_stripped if old_stripped is not None else old_key
    base_new = new_stripped if new_stripped is not None else new_key
    if (old_stripped is not None or new_stripped is not None) and \
            _normalize_whitespace(base_old).lower() == _normalize_whitespace(base_new).lower():
        return "upgrade-tier prefix changed"

    m = _VERSION_OF_RE.search(new_key)
    if m and _normalize_whitespace(m.group(1)).lower() == _normalize_whitespace(old_key).lower():
        return "explicit 'version of' relationship"

    return None


@dataclass
class ResolvedEntity:
    key: str
    kind: str
    entity_uuid: str
    is_new: bool = False
    auto_resolved_from: Optional[str] = None
    reason: Optional[str] = None


@dataclass
class DriftEntry:
    kind: str
    disappeared: str
    candidates: List[str] = field(default_factory=list)


@dataclass
class AutoResolution:
    """One rename the ETL resolved on its own, per the narrow "clean
    derivation" rules — kept so the drift report can show what was auto-fixed,
    not just what needed a human. See §6.1's `AUTO` classification."""
    kind: str
    old_key: str
    new_key: str
    reason: str


@dataclass
class Registry:
    """In-memory view of identity_registry.json, plus the running diff a
    Transform run produces against it. `entities` is keyed by UUID (string);
    `_by_name` is a derived reverse index built once at load time."""

    version: int
    entities: Dict[str, dict]
    path: Path
    lineage_id: str = DEFAULT_LINEAGE_ID

    _by_name: Dict[str, str] = field(default_factory=dict, repr=False)
    _seen_this_run: Dict[str, set] = field(default_factory=dict, repr=False)
    _initial_serialized: Optional[str] = field(default=None, repr=False)
    new_count: int = 0
    auto_resolved_count: int = 0
    auto_resolutions: List[AutoResolution] = field(default_factory=list)
    unresolved: List[DriftEntry] = field(default_factory=list)
    # Aliases that could not be applied because their `now:` target already
    # belongs to a different, established entity. Fatal in every mode — see
    # reconcile_disappeared.
    alias_conflicts: List[str] = field(default_factory=list)

    @classmethod
    def load(cls, path: Path) -> "Registry":
        initial_text: Optional[str] = None
        if path.exists():
            if path.suffix == ".gz":
                with gzip.open(path, "rt", encoding="utf-8") as fh:
                    initial_text = fh.read()
            else:
                initial_text = path.read_text(encoding="utf-8")
            data = json.loads(initial_text)
        else:
            data = {"version": 1, "lineage_id": DEFAULT_LINEAGE_ID, "entities": {}}
        lineage_id = data.get("lineage_id") or DEFAULT_LINEAGE_ID
        reg = cls(
            version=data.get("version", 1),
            entities=data.get("entities", {}),
            path=path,
            lineage_id=lineage_id,
            _initial_serialized=initial_text,
        )
        for eid, info in reg.entities.items():
            reg._by_name[(info["kind"], info["canonical"])] = eid
            for aka in info.get("aka", []):
                reg._by_name[(info["kind"], aka)] = eid
        return reg

    def save(self) -> None:
        payload = {
            "version": self.version,
            "lineage_id": self.lineage_id,
            "entities": self.entities,
        }
        serialized = json.dumps(payload, indent=2, sort_keys=True) + "\n"
        if self.path.exists() and self._initial_serialized == serialized:
            return
        self.path.parent.mkdir(parents=True, exist_ok=True)
        suffix = ".json.gz.tmp" if self.path.suffix == ".gz" else ".json.tmp"
        fd, tmp_name = tempfile.mkstemp(dir=str(self.path.parent), suffix=suffix)
        os.close(fd)
        tmp_path = Path(tmp_name)
        try:
            if self.path.suffix == ".gz":
                with gzip.open(tmp_path, "wt", encoding="utf-8", compresslevel=9) as fh:
                    fh.write(serialized)
            else:
                tmp_path.write_text(serialized, encoding="utf-8")
            os.replace(str(tmp_path), str(self.path))
            self._initial_serialized = serialized
        finally:
            if tmp_path.exists():
                tmp_path.unlink()

    @classmethod
    def seed_from_catalog(cls, db_path: Path, out_registry_path: Path) -> "Registry":
        """Seed a fresh identity registry directly from an existing catalog DB (or .db.gz)."""
        tmp_db: Optional[Path] = None
        actual_db = db_path
        if db_path.suffix == ".gz":
            fd, tmp_name = tempfile.mkstemp(suffix=".db")
            os.close(fd)
            tmp_db = Path(tmp_name)
            with gzip.open(db_path, "rb") as src, open(tmp_db, "wb") as dst:
                while True:
                    chunk = src.read(1 << 16)
                    if not chunk:
                        break
                    dst.write(chunk)
            actual_db = tmp_db

        try:
            conn = sqlite3.connect(f"file:{actual_db}?mode=ro&immutable=1", uri=True)
            try:
                built_at = "1970-01-01T00:00:00Z"
                commit = ""
                lineage_id = DEFAULT_LINEAGE_ID
                try:
                    row = conn.execute(
                        "SELECT built_at, ddobuilder_commit FROM catalog_meta WHERE id = 1"
                    ).fetchone()
                    if row:
                        built_at = row[0] or built_at
                        commit = row[1] or ""
                except sqlite3.Error:
                    pass
                try:
                    row = conn.execute(
                        "SELECT registry_lineage_id FROM catalog_meta WHERE id = 1"
                    ).fetchone()
                    if row and row[0]:
                        lineage_id = row[0]
                except sqlite3.Error:
                    pass

                entities: Dict[str, dict] = {}

                def _add(kind: str, eid: str, canonical: str) -> None:
                    entities[eid] = {
                        "kind": kind,
                        "canonical": canonical,
                        "aka": [],
                        "first_seen": built_at,
                        "last_seen_commit": commit,
                    }

                for eid, name in conn.execute("SELECT uuid, name FROM item"):
                    _add("item", eid, name)
                for eid, name in conn.execute("SELECT uuid, name FROM item_family"):
                    _add("item_family", eid, name)
                for eid, name, colour in conn.execute("SELECT uuid, name, colour FROM augment"):
                    _add("augment", eid, f"{name}\x1f{colour}")
                for eid, name in conn.execute("SELECT uuid, name FROM filigree"):
                    _add("filigree", eid, name)
                for eid, name in conn.execute("SELECT uuid, name FROM filigree_base"):
                    _add("filigree_base", eid, name)
                for eid, name in conn.execute("SELECT uuid, name FROM gear_set"):
                    _add("gear_set", eid, name)
                for eid, set_name, pc in conn.execute(
                    "SELECT st.uuid, gs.name, st.piece_count "
                    "FROM set_tier st JOIN gear_set gs ON gs.uuid = st.set_uuid"
                ):
                    _add("set_tier", eid, f"{set_name}\x1f{pc}")
                for eid, rtype, rtarget in conn.execute(
                    "SELECT uuid, raw_type, raw_target FROM stat"
                ):
                    _add("stat", eid, f"{rtype}\x1f{rtarget or ''}")
                for eid, name in conn.execute("SELECT uuid, name FROM quest"):
                    _add("quest", eid, name)
            finally:
                conn.close()
        finally:
            if tmp_db is not None and tmp_db.exists():
                tmp_db.unlink()

        reg = cls(
            version=1,
            entities=entities,
            path=out_registry_path,
            lineage_id=lineage_id,
        )
        for eid, info in reg.entities.items():
            reg._by_name[(info["kind"], info["canonical"])] = eid
        reg.save()
        return reg

    def resolve(self, kind: str, key: str, *, built_at: str, commit: str,
               strict: bool) -> ResolvedEntity:
        """Resolve one natural key to a UUID. Mints on first sight; reuses
        forever after. Does NOT detect renames by itself — see
        `reconcile_disappeared`, which runs once all keys for a kind are known.
        """
        self._seen_this_run.setdefault(kind, set()).add(key)

        existing = self._by_name.get((kind, key))
        if existing is not None:
            return ResolvedEntity(key=key, kind=kind, entity_uuid=existing)

        new_uuid = str(uuid.uuid5(NAMESPACES[kind], key))
        self.entities[new_uuid] = {
            "kind": kind,
            "canonical": key,
            "aka": [],
            "first_seen": built_at,
            "last_seen_commit": commit,
        }
        self._by_name[(kind, key)] = new_uuid
        self.new_count += 1
        return ResolvedEntity(key=key, kind=kind, entity_uuid=new_uuid, is_new=True)

    def reconcile_disappeared(self, kind: str, all_current_keys: set,
                              aliases: Dict[str, Optional[str]]) -> None:
        """Given every natural key of `kind` in the current corpus, find
        registry entries that are NOT among them and try to explain each: an
        operator-confirmed alias, or a clean derivation onto a key that is new
        to the registry (i.e. looks like its replacement). Anything left over
        is unresolved drift for a human.

        **Runs BEFORE any `resolve()` call for this kind**, which is what makes
        a resolved rename actually keep its UUID. Reconciling afterwards would
        be too late in a way that is easy to miss: `resolve` would already have
        minted a fresh UUID for the new name and handed it to Transform, which
        stamps it into every row it emits — folding the rename in here would
        then repoint the NAME at the original UUID while the catalog kept the
        fresh one. The build succeeds, every foreign key resolves, and the
        registry's one promise ("once minted, a UUID never changes") is
        quietly broken. The guard below makes that ordering an invariant
        rather than a comment.
        """
        if self._seen_this_run.get(kind):
            raise RuntimeError(
                f"reconcile_disappeared({kind!r}) called after {kind} keys were "
                "already resolved — renames would be folded into the registry "
                "but not into the rows Transform already emitted. Reconcile "
                "first, then resolve.")

        # A rename TARGET can only be a key the registry has never seen under
        # any name. A key it already knows belongs to an established identity,
        # and letting a disappeared entity claim it would hand that identity's
        # UUID to data pointing somewhere else entirely.
        unclaimed = {k for k in all_current_keys if (kind, k) not in self._by_name}

        for eid, info in list(self.entities.items()):
            if info["kind"] != kind:
                continue
            all_names = {info["canonical"], *info.get("aka", [])}
            if all_names & all_current_keys:
                continue  # still present under some known name

            # Report the MOST RECENTLY seen name, not necessarily the original
            # canonical — that is the key that actually vanished from this
            # run's corpus, and the one an operator resolving drift needs to
            # recognise. An item through two renames should not keep surfacing
            # its very first name.
            old_key = info.get("aka", [info["canonical"]])[-1] if info.get("aka") else info["canonical"]

            if old_key in aliases:
                new_key = aliases[old_key]
                if new_key is None:
                    # Operator confirmed: genuinely removed. Not drift.
                    continue
                if new_key in all_current_keys:
                    if self._merge_alias(eid, new_key, kind):
                        continue
                    # The operator pointed a rename at a name that is already
                    # somebody else's. Applying it would delete a live identity;
                    # reporting it lets them fix the typo instead.
                    self.alias_conflicts.append(
                        f"[{kind}] alias {old_key!r} -> {new_key!r}: {new_key!r} "
                        "is already an established, still-present identity. "
                        "Aliasing onto it would destroy that entity's UUID.")
                    continue
                self.alias_conflicts.append(
                    f"[{kind}] alias {old_key!r} -> {new_key!r}: {new_key!r} is "
                    "not in the current corpus. Check the spelling, or use "
                    "'now: null' if it is genuinely gone.")
                continue

            auto_target = None
            reason = None
            for cand in sorted(unclaimed):
                r = _is_clean_derivation(old_key, cand)
                if r:
                    auto_target, reason = cand, r
                    break

            if auto_target:
                self._merge_alias(eid, auto_target, kind)
                unclaimed.discard(auto_target)  # one replacement, one entity
                self.auto_resolved_count += 1
                self.auto_resolutions.append(AutoResolution(
                    kind=kind, old_key=old_key, new_key=auto_target, reason=reason))
                continue

            # Rank against the unclaimed keys only: a name that already belongs
            # to a live entity is not a place this one can go, so offering it as
            # a candidate would just invite the alias conflict above.
            ranked = difflib.get_close_matches(old_key, unclaimed, n=5, cutoff=0.4)
            self.unresolved.append(DriftEntry(kind=kind, disappeared=old_key, candidates=ranked))

    def _merge_alias(self, eid: str, new_key: str, kind: str) -> bool:
        """Point `new_key` at the existing `eid` and record it as an `aka`, so
        the rename resolves to the original UUID. Returns False, changing
        nothing, if `new_key` already belongs to a different entity."""
        owner = self._by_name.get((kind, new_key))
        if owner is not None and owner != eid:
            return False
        info = self.entities[eid]
        if new_key not in info.get("aka", []) and new_key != info["canonical"]:
            info.setdefault("aka", []).append(new_key)
        self._by_name[(kind, new_key)] = eid
        return True
