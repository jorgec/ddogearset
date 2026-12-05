package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"goGearset/internal/appdb"
	"goGearset/internal/catalog"
	"goGearset/internal/highs"
	"goGearset/internal/milp"
	"goGearset/internal/models"
	"goGearset/internal/rules"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// solverBinary and glpsolBinary are declared per-platform in
// embed_<GOOS>_<GOARCH>.go (Go's filename-based build-constraint convention),
// each go:embed-ing that platform's own bundled/solver-* and bundled/glpsol-*
// files. Neither PyInstaller nor a prebuilt glpsol binary can be
// cross-compiled, so every supported platform needs its own pair, built
// natively on that platform and committed under bundled/ — see
// build_releases.sh, which stages them before `wails build` runs, and
// docs/PHASE10_HANDOFF.md for the portability rationale. A GOOS/GOARCH with
// no embed file (and no bundled/ pair) simply fails to compile for that
// target, which is the correct, loud failure mode — there is nothing
// meaningful to embed until someone builds natively on that platform.

// defaultStatSets is the bundled stat-set preset library. It is the fallback
// used by GetStatSets whenever no readable/valid ./stat_sets.json override
// exists — see docs/TIERED_SOLVER_FRONTEND_SPEC.md §6.2.
//
//go:embed data/stat_sets.default.json
var defaultStatSets []byte

// packMappingsJSON is services.InitEnrichment's config, embedded rather than
// read from a path relative to the process's working directory — see that
// function's doc comment for why a path was the wrong choice here (confirmed
// from a real Windows install: "The system cannot find the path specified").
//
//go:embed data/PackMappings.json
var packMappingsJSON []byte

// AppVersion is the running app's release version, stamped into every saved
// .ddogearset file (as "app_version", distinct from the file-format schema
// "version" field below) and returned by GetAppVersion so the frontend can
// warn on load when a saved file predates fixes that may affect it (e.g. the
// excluded_packs pack-name migration in Summary.svelte's migrateLegacyConfig).
//
// Wails does NOT expose wails.json's productVersion to the running binary at
// build or runtime (confirmed: no ldflags, no go:embed, no runtime API wired
// anywhere in this codebase) — this MUST be kept in sync by hand with
// wails.json's "version"/"productVersion" on every version bump. There is no
// automated check for drift between the two.
var AppVersion = "0.7.0"

// GetAppVersion returns the running app's release version (see AppVersion).
func (a *App) GetAppVersion() string {
	return AppVersion
}

// GetDatasetVersion returns the DDOBuilder version the catalog was built from
// (e.g. "2.0.0.87"), or "" if unavailable.
func (a *App) GetDatasetVersion() string {
	if !a.awaitCaches("GetDatasetVersion") {
		return ""
	}
	if snap := a.catalog.Load(); snap != nil {
		return snap.Meta.DDOBuilderVersion
	}
	return ""
}

// App struct
type App struct {
	ctx        context.Context
	logs       []string
	solverPath string
	glpsolPath string
	solverDir  string
	// catalogDBPath is the resolved catalog.db location — guarded by stateMu.
	catalogDBPath string
	appDB         *sql.DB
	appDBPath     string

	stateMu       sync.RWMutex
	catalogSwapMu sync.Mutex
	catalog       atomic.Pointer[CatalogSnapshot]

	baseCtxMu sync.Mutex
	appCtx    context.Context
	appCancel context.CancelFunc

	solvesMu     sync.Mutex
	nextSolveID  uint64
	activeSolves map[uint64]context.CancelFunc
	solvesWg     sync.WaitGroup

	emitHook func(event string, data ...interface{})

	cacheReadyMu sync.Mutex
	cacheReadyCh chan struct{}

	logsMu sync.Mutex

	initOnce sync.Once
}

func (a *App) configuredCatalogPath() string {
	a.stateMu.RLock()
	defer a.stateMu.RUnlock()
	return a.catalogDBPath
}

func (a *App) setCatalogDBPath(path string) {
	a.stateMu.Lock()
	a.catalogDBPath = path
	a.stateMu.Unlock()
}

func (a *App) activeCatalogPath() string {
	if p := a.configuredCatalogPath(); p != "" {
		return p
	}
	if snap := a.catalog.Load(); snap != nil && snap.DBPath != "" {
		return snap.DBPath
	}
	return catalogPath()
}

func (a *App) configuredSolverPath() string {
	a.stateMu.RLock()
	defer a.stateMu.RUnlock()
	return a.solverPath
}

func (a *App) solverPathsSnapshot() (string, string, string) {
	a.stateMu.RLock()
	defer a.stateMu.RUnlock()
	return a.solverPath, a.glpsolPath, a.solverDir
}

func (a *App) baseContext() context.Context {
	a.baseCtxMu.Lock()
	defer a.baseCtxMu.Unlock()
	if a.appCtx == nil {
		a.appCtx, a.appCancel = context.WithCancel(context.Background())
	}
	return a.appCtx
}

func (a *App) emitEvent(event string, data ...interface{}) {
	if a.emitHook != nil {
		a.emitHook(event, data...)
		return
	}
	if a.ctx != nil && a.ctx.Value("events") != nil {
		wailsRuntime.EventsEmit(a.ctx, event, data...)
	}
}

// cachesReady returns the channel that closes when loadCaches has published
// the item/augment/filigree/set caches.
func (a *App) cachesReady() chan struct{} {
	a.cacheReadyMu.Lock()
	defer a.cacheReadyMu.Unlock()
	if a.cacheReadyCh == nil {
		a.cacheReadyCh = make(chan struct{})
	}
	return a.cacheReadyCh
}

// markCachesReady releases everything waiting on cachesReady. Safe to call
// more than once (loadCaches can run again on a catalog reload).
func (a *App) markCachesReady() {
	a.cacheReadyMu.Lock()
	defer a.cacheReadyMu.Unlock()
	if a.cacheReadyCh == nil {
		a.cacheReadyCh = make(chan struct{})
	}
	select {
	case <-a.cacheReadyCh: // already released
	default:
		close(a.cacheReadyCh)
	}
}

// catalogWaitTimeout bounds how long a catalog-backed RPC will wait for
// loadCaches. Generous on purpose: the measured load is ~0.5s, so anything
// near this means something is actually wrong and the user deserves to be
// told rather than left with a spinner.
const catalogWaitTimeout = 15 * time.Second

// catalogLoadingMsg is the one wording every catalog-backed RPC uses when the
// gate never opened, so the user sees the same sentence wherever they hit it.
const catalogLoadingMsg = "the item catalog is still loading; try again in a moment"

// awaitCaches blocks until loadCaches has published the item/augment/filigree/
// set caches, and reports whether they arrived before catalogWaitTimeout.
//
// Every reader of those caches must call this first. Two reasons, and the
// second is the one that is easy to miss:
//
//  1. loadCaches runs in a goroutine from startup() while the UI is already
//     interactive, so for the first ~0.5s of a launch every cache is empty.
//     Reading straight through that window returns an empty result that is
//     indistinguishable from a genuine "nothing matched" — the failure mode
//     that made a Trove CSV load look like a no-op (docs/FILE_DIALOG_SILENT_DROP.md).
//  2. Receiving from the channel loadCaches closes AFTER its writes is what
//     gives those reads a happens-before edge against them. Without it the
//     reads are a data race, flagged by `go test -race`, and no amount of
//     "the cache is non-empty by now" reasoning fixes that.
//
// caller names the RPC for the log line on timeout.
func (a *App) awaitCaches(caller string) bool {
	ready := a.cachesReady()

	// Fast path. Once loadCaches has finished — every moment of a run bar the
	// first half second — this is a receive on a closed channel, and it still
	// carries the happens-before edge that point 2 needs. It exists to avoid
	// the time.After below: GetAvailableItems and GetAvailableFiligrees are
	// called on every keystroke of a search box, and a 15s timer per call
	// would leave thousands of them live.
	select {
	case <-ready:
		return true
	default:
	}

	timer := time.NewTimer(catalogWaitTimeout)
	defer timer.Stop()
	select {
	case <-ready:
		return true
	case <-timer.C:
		a.addLog(caller + ": " + catalogLoadingMsg)
		return false
	}
}

// buildNameIndex maps each entry's name to its index in items.
func buildNameIndex[T any](items []T, nameOf func(T) string) map[string]int {
	idx := make(map[string]int, len(items))
	for i, it := range items {
		idx[nameOf(it)] = i
	}
	return idx
}

// NewApp creates a new App application struct
func NewApp() *App {
	return &App{
		logs: []string{},
	}
}

// startup is called when the app starts. The context is saved
// so we can call the runtime methods
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.baseContext()
	a.logsMu.Lock()
	a.logs = make([]string, 0)
	a.logsMu.Unlock()

	if err := a.ensureAppDB(); err != nil {
		a.addLog("Warning: user data unavailable, nothing will be saved: " + err.Error())
	}

	// Runs in a background goroutine so startup() returns immediately; deferred
	// markCachesReady guarantees cache-gated RPCs never deadlock if seeding fails.
	go func() {
		loaded := false
		defer func() {
			if !loaded {
				a.markCachesReady()
			}
		}()
		path, err := a.ensureCatalogSeeded()
		if err != nil {
			a.addLog("Warning: failed to seed catalog: " + err.Error())
			return
		}
		a.setCatalogDBPath(path)
		loaded = true
		a.loadCaches("Cached")
	}()

	a.initOnce.Do(func() {
		if err := a.extractSolver(); err != nil {
			a.addLog("Warning: failed to extract bundled solver: " + err.Error())
		}
	})
}

// catalogEnvVar mirrors python/catalog_source.py's DDO_CATALOG_DB convention
// exactly, so both processes resolve the same file from the same override
// with no separate configuration surface. When set, it wins outright — no
// seeding, no bundle read — which is what makes running against a
// hand-built fixture catalog (dev, this project's own test suite) possible
// without going through the packaged app at all.
const catalogEnvVar = "DDO_CATALOG_DB"

// catalogPath resolves the env override, with a bare relative "catalog.db"
// as the last-resort fallback for callers that never ran
// ensureCatalogSeeded (a direct loadCaches call in a test, or `go run`
// during development). The real app always has a.catalogDBPath set by
// startup() before loadCaches ever runs — see ensureCatalogSeeded.
func catalogPath() string {
	if p := os.Getenv(catalogEnvVar); p != "" {
		return p
	}
	return "catalog.db"
}

// loadCaches parses every data source, rebuilds all four name indexes, and runs
// the one-time acquisition-enrichment pass over the items.
//
// Each Parse* call is per-file fault tolerant (docs/ITEM_DETAIL_SPEC.md §3.1):
// a returned error now means a filesystem-level failure, while individual
// unparseable files arrive in `skipped` and are logged. A cache is only left
// untouched on a genuine walk error, so one bad file can no longer empty the UI.
//
// verb distinguishes the startup log wording from the reload wording.
func (a *App) resolveCatalogSource(path string) string {
	if os.Getenv(catalogEnvVar) != "" {
		return "bundled"
	}
	if dataDir, err := userDataDirVar(); err == nil {
		if rec, err := readActiveCatalogRecord(dataDir); err == nil {
			if rec.Source != "" && filepath.Base(path) == rec.ActiveFile {
				return rec.Source
			}
		}
	}
	return "bundled"
}

func (a *App) swapCatalogSnapshot(snap *CatalogSnapshot, emit bool) {
	a.catalog.Store(snap)
	a.markCachesReady()
	if emit {
		a.emitEvent("catalog:updated", a.GetCatalogStatus())
	}
}

// loadCaches builds an immutable CatalogSnapshot from the active catalog.db
// and publishes it atomically.
func (a *App) loadCaches(verb string) {
	defer a.markCachesReady()

	path := a.configuredCatalogPath()
	if path == "" {
		path = catalogPath()
	}
	source := a.resolveCatalogSource(path)

	snap, logs, err := loadCatalogSnapshot(path, source)
	for _, msg := range logs {
		a.addLog(msg)
	}
	if err != nil {
		a.addLog(fmt.Sprintf("Failed to open catalog at %s: %s", path, err.Error()))
		return
	}

	a.addLog(fmt.Sprintf("%s %d items for Gearset Editor", verb, len(snap.Items)))
	a.addLog(fmt.Sprintf("%s %d augments for Gearset Editor", verb, len(snap.Augments)))
	a.addLog(fmt.Sprintf("%s %d filigrees for Gearset Editor", verb, len(snap.Filigrees)))
	a.addLog(fmt.Sprintf("%s %d set bonuses", verb, len(snap.SetBonuses)))
	a.swapCatalogSnapshot(snap, false)
}

// solverCacheDirName is the per-app subdirectory under the OS cache directory
// that holds extracted solver bundles. A CACHE, not user data (that's
// catalog_seed.go's userDataDir): every byte in it is reproducible from the
// app binary, so the OS is free to evict it and the next launch just
// re-extracts.
const solverCacheDirName = "ddo-solver"

// symlinkManifestName lists the symbolic links the bundle contains, because
// go:embed CANNOT carry them — it silently skips symlinks (see `go doc embed`).
//
// PyInstaller's --onedir output is full of them: `_internal/Python` points at
// `Python.framework/Versions/3.11/Python`, and the framework has three more.
// Embedded, those paths simply vanished, and the extracted solver died at
// startup with "Failed to load Python shared library" — which is what this file
// exists to prevent recurring.
//
// A manifest rather than dereferencing them at build time: `cp -RL` would work
// and costs 14 MB of duplicated library, paid twice (once inside the binary,
// once in every extracted cache directory), to avoid thirty lines here.
//
// Written by the build scripts after staging; absent from a bundle built before
// this existed, which extractSolver treats as "no symlinks" rather than an error.
const symlinkManifestName = ".symlinks.json"

// extractionStampName marks a solver cache directory as COMPLETE. Written
// last, inside the staging directory, before that directory is renamed into
// place — so a directory that exists but lacks the stamp can only be debris
// from a build that pre-dates this scheme, never a half-extracted bundle from
// this one.
const extractionStampName = ".extraction-complete"

// userCacheDir is a var, not a direct os.UserCacheDir call, purely so tests
// can point extraction at a temp directory. os.UserCacheDir reads a different
// environment variable on each platform (HOME, XDG_CACHE_HOME, LocalAppData),
// so overriding it via the environment would mean per-GOOS test setup for a
// behaviour that has nothing to do with the platform.
var userCacheDir = os.UserCacheDir

// bundleFingerprint hashes every embedded file's path and contents into the
// cache directory's name, alongside AppVersion.
//
// AppVersion alone is not enough, and the failure it misses is a nasty one:
// during development the version does not change between builds, so a cached
// extraction from an earlier build would keep being reused and the app would
// silently keep running a stale solver — behaviour that looks like the edit
// simply had no effect. Hashing the contents makes a changed bundle a changed
// directory, always. Measured cost is a few milliseconds over ~21 MB; see the
// timing note on extractSolver.
func bundleFingerprint() (string, error) {
	h := sha256.New()
	err := fs.WalkDir(bundleFS, bundleRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(bundleRoot, path)
		if relErr != nil {
			return relErr
		}
		if isBundledCatalogAsset(rel) {
			return nil
		}
		// The symlink manifest is hashed like any other file, so changing where
		// a link points invalidates the cached extraction.
		data, err := bundleFS.ReadFile(path)
		if err != nil {
			return err
		}
		h.Write([]byte(path))
		h.Write(data)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("fingerprinting embedded solver bundle: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

// extractSolver makes the embedded solver bundle available on disk and points
// a.solverPath/glpsolPath/solverDir at it.
//
// What gets extracted: everything in bundleFS (the PyInstaller solver tree,
// glpsol, and glpsol's own shared libraries — see embed_<GOOS>_<GOARCH>.go),
// with its directory structure PRESERVED. The structure matters twice over.
// The solver is a PyInstaller --onedir build, which finds its ~55-file
// _internal/ tree as a sibling of the executable and will not start without
// it. And glpsol needs its libraries beside it: on macOS its references are
// rewritten to @executable_path (build-mac.sh's install_name_tool step), and
// on Linux/Windows runSolver points LD_LIBRARY_PATH at this same directory.
//
// Where, and how often: ONCE per (AppVersion, bundle contents) pair, into
// <user cache>/ddo-solver/<version>-<hash>/. Re-extracting 21 MB across 57
// files on every launch would cost more than the --onedir switch saves —
// docs/0.5.0/00_ETL_START_HERE.md Phase 7 asks for zero extraction I/O on a
// second launch, and the stamp check below is what delivers it.
func (a *App) extractSolver() error {
	fingerprint, err := bundleFingerprint()
	if err != nil {
		return err
	}
	cacheRoot, err := userCacheDir()
	if err != nil {
		return fmt.Errorf("resolving user cache directory: %w", err)
	}
	parent := filepath.Join(cacheRoot, solverCacheDirName)
	targetDir := filepath.Join(parent, AppVersion+"-"+fingerprint)

	if _, err := os.Stat(filepath.Join(targetDir, extractionStampName)); err == nil {
		a.addLog("Solver already extracted at " + targetDir)
		return a.useSolverDir(targetDir)
	}

	if err := os.MkdirAll(parent, 0755); err != nil {
		return fmt.Errorf("creating solver cache directory: %w", err)
	}
	// Staged elsewhere and renamed in, so two instances launching at once can
	// never read a partially-written solver: the loser of the race finds
	// targetDir already there (rename onto an existing directory fails on both
	// POSIX and Windows) and simply uses it.
	stagingDir, err := os.MkdirTemp(parent, "staging-*")
	if err != nil {
		return fmt.Errorf("creating staging directory: %w", err)
	}
	defer os.RemoveAll(stagingDir) // no-op once the rename below succeeds

	err = fs.WalkDir(bundleFS, bundleRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(bundleRoot, path)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(stagingDir, relative), 0755)
		}
		// catalog.db.gz / catalog.meta.json ride in the same bundle but have their
		// own destination — ensureCatalogSeeded (catalog_seed.go) puts the
		// catalog in the persistent user data directory.
		if isBundledCatalogAsset(relative) {
			return nil
		}
		// Instructions for the extraction, not part of it.
		if relative == symlinkManifestName {
			return nil
		}
		data, err := bundleFS.ReadFile(path)
		if err != nil {
			return fmt.Errorf("reading embedded %s: %w", relative, err)
		}
		if err := os.WriteFile(filepath.Join(stagingDir, relative), data, 0755); err != nil {
			return fmt.Errorf("extracting %s: %w", relative, err)
		}
		return nil
	})
	if err != nil {
		return err
	}

	if err := recreateSymlinks(stagingDir); err != nil {
		return err
	}

	// Stamp last: until this exists the directory is not a valid cache entry.
	if err := os.WriteFile(filepath.Join(stagingDir, extractionStampName),
		[]byte(AppVersion+"-"+fingerprint+"\n"), 0644); err != nil {
		return fmt.Errorf("writing extraction stamp: %w", err)
	}

	if err := os.Rename(stagingDir, targetDir); err != nil {
		// Something is already at targetDir. Either another instance won the
		// race — in which case its extraction is as good as ours and we use it
		// — or it is unstamped debris, which nothing can be using (no launch
		// ever returns a directory without a stamp) and which must be cleared
		// rather than left to block every future launch. The stamp is
		// re-checked HERE, not earlier, so the window between "decided it is
		// debris" and "deleted it" is as small as it can be.
		stamp := filepath.Join(targetDir, extractionStampName)
		if _, statErr := os.Stat(stamp); statErr != nil {
			os.RemoveAll(targetDir)
			if retryErr := os.Rename(stagingDir, targetDir); retryErr != nil {
				return fmt.Errorf("installing extracted solver at %s: %w", targetDir, retryErr)
			}
		}
	}
	a.addLog(fmt.Sprintf("Solver and GLPK extracted to %s", targetDir))
	pruneStaleSolverCaches(parent, filepath.Base(targetDir))
	return a.useSolverDir(targetDir)
}

// recreateSymlinks restores the links go:embed could not carry.
//
// Runs after every regular file is written, so each link's target already
// exists — not required by os.Symlink, but it keeps a half-extracted directory
// from ever looking complete.
func recreateSymlinks(root string) error {
	raw, err := bundleFS.ReadFile(bundleRoot + "/" + symlinkManifestName)
	if err != nil {
		// No manifest: either a platform whose bundle has no symlinks (Windows),
		// or a bundle staged before the manifest existed. Neither is an error
		// here — a bundle that NEEDS links and lacks them fails loudly at
		// useSolverDir instead, with the missing file named.
		return nil
	}

	var links map[string]string
	if err := json.Unmarshal(raw, &links); err != nil {
		return fmt.Errorf("reading the bundle's symlink manifest: %w", err)
	}
	for name, target := range links {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			return fmt.Errorf("creating directory for symlink %s: %w", name, err)
		}
		// Remove first: a rerun over a partially-extracted directory would
		// otherwise fail with EEXIST on every link.
		os.Remove(full)
		if err := os.Symlink(filepath.FromSlash(target), full); err != nil {
			return fmt.Errorf("recreating symlink %s -> %s: %w", name, target, err)
		}
	}
	return nil
}

// useSolverDir points the App at an extracted bundle and verifies it actually
// contains the two executables — a cache directory that survived but lost
// files (manual cleanup, an aggressive disk utility) must fail here rather
// than at solve time.
func (a *App) useSolverDir(dir string) error {
	solverPath := filepath.Join(dir, solverBinaryName)
	glpsolPath := filepath.Join(dir, glpsolBinaryName)
	hasSolver := false
	if _, err := os.Stat(solverPath); err == nil {
		hasSolver = true
	}
	hasHighs := false
	for _, libName := range highs.DefaultLibraryNames() {
		if _, err := os.Stat(filepath.Join(dir, libName)); err == nil {
			hasHighs = true
			break
		}
	}
	if !hasSolver && !hasHighs {
		return fmt.Errorf("bundle did not contain %s or libhighs", solverBinaryName)
	}
	if hasSolver {
		if _, err := os.Stat(glpsolPath); err != nil {
			return fmt.Errorf("bundle did not contain %s: %w", glpsolBinaryName, err)
		}
	}
	a.stateMu.Lock()
	a.solverDir = dir
	if hasSolver {
		a.solverPath = solverPath
		a.glpsolPath = glpsolPath
	}
	a.stateMu.Unlock()
	return nil
}

// pruneStaleSolverCaches deletes extractions from other versions/builds. Every
// app update, and every dev rebuild, produces a new 21 MB directory; without
// this they accumulate forever in a directory no user will ever think to look
// in.
//
// Best-effort by design: a directory another running instance is using may
// refuse to delete (Windows locks running executables), and that is fine —
// the next launch tries again.
func pruneStaleSolverCaches(parent, keep string) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.Name() == keep {
			continue
		}
		os.RemoveAll(filepath.Join(parent, entry.Name()))
	}
}

// StatPriorityEntry is one user priority (Phase 10, docs/PHASE10_PLAN.md §2.2).
//
// Array order is load-bearing: intra-tier rank is the index of appearance among
// the entries sharing a Tier, which is why this is a slice and not a map (a map
// loses ordering once marshaled — Go sorts map keys).
//
// Wire-shape notes, verified against python/solver.py's parse_stat_priorities:
//   - `tier` carries `omitempty` on purpose. parse_stat_priorities detects the
//     new tiered format ("Shape C") by the *presence* of a `tier` key on any
//     element, and rejects a Shape-C list that has an element without one. Old
//     saved .ddogearset files carry only `value`; they deserialize here with
//     Tier == 0, and omitempty keeps `tier` off the wire so Python still sees a
//     legacy "Shape B" list and runs its value->tier migration. Tier is never
//     legitimately 0 (valid range is 1..5), so nothing real is ever dropped.
//   - There is deliberately no `order` field. Python derives `order` from array
//     position; sending one would be ignored.
type StatPriorityEntry struct {
	Stat          string   `json:"stat"`
	Tier          int      `json:"tier,omitempty"` // 1..5; omitted (0) only for legacy payloads
	Cap           *int     `json:"cap,omitempty"`  // pointer so "no cap" and "cap 0" differ on the wire
	MinFloor      *int     `json:"min_floor,omitempty"`
	SubSelections []string `json:"sub_selections,omitempty"`
	Weight        *float64 `json:"weight,omitempty"`
	WeightUnit    string   `json:"weight_unit,omitempty"` // "" | "auto" | "per_point"
	Tolerance     *float64 `json:"tolerance,omitempty"`
	Parity        string   `json:"parity,omitempty"` // "" | "even"
	BaseScore     *int     `json:"base_score,omitempty"`
	// Value is LEGACY ONLY: solver.py migrates it to a tier. New code never
	// writes it, but it must survive a round trip so old saved gearsets load.
	Value int `json:"value,omitempty"`
}

// BonusEquivalenceRule marks [MinVal, MaxVal] on (Stat, BonusType) as equally optimal.
type BonusEquivalenceRule struct {
	Stat      string  `json:"stat"`
	BonusType string  `json:"bonus_type"`
	MinVal    float64 `json:"min_val"`
	MaxVal    float64 `json:"max_val"`
}

// BaselineBonus represents an innate/past-life/reaper/enhancement-tree bonus
// already present on the character before gear is selected.
type BaselineBonus struct {
	Stat      string  `json:"stat"`
	BonusType string  `json:"bonus_type"`
	Value     float64 `json:"value"`
	Source    string  `json:"source,omitempty"`
}

type OptimizationPayload struct {
	GearsetName   string `json:"gearset_name"`
	MaxLevel      int    `json:"max_level"`
	BuildType     string `json:"build_type"`
	WeaponStyle   string `json:"weapon_style"`
	Swashbuckling bool   `json:"swashbuckling"`
	OffhandStyle  string `json:"offhand_style"`
	// WeaponDamageType (Slashing/Piercing/Bludgeoning) restricts the
	// hard-required Weapon1 slot for Melee builds — see
	// docs/HARD_REQUIRED_SLOTS_SPEC.md. Ignored for every other build_type;
	// Ranged/Tank don't have a heuristic defined yet (deliberately deferred).
	WeaponDamageType string `json:"weapon_damage_type,omitempty"`
	WeaponType       string `json:"weapon_type,omitempty"`
	// CasterRestrictWeaponFamilies gates the craftable-family restriction on
	// caster Weapon1 (all styles) and Weapon2 (Dual Caster only) — see
	// docs/CASTER_WEAPON_SELECTION_SPEC.md. Deliberately NOT `omitempty`: the
	// Go zero-value (false) means "opted out," which must be distinguishable
	// on the wire from "field absent" (an old saved file, which solver.py
	// defaults to true — the new intended behavior — via parsed_data.get's
	// own default, not this struct's zero-value). Ignored for non-Caster
	// build_type.
	CasterRestrictWeaponFamilies bool                `json:"caster_restrict_weapon_families"`
	CasterSpellpowers            []string            `json:"caster_spellpowers"`
	CasterSchools                []string            `json:"caster_schools"`
	StatPriorities               []StatPriorityEntry `json:"stat_priorities"`
	ArmorRestriction             string              `json:"armor_restriction"`
	ReservedMinorArtifactSlot    string              `json:"reserved_minor_artifact_slot"`
	MinorArtifactFiligreeSlots   int                 `json:"minor_artifact_filigree_slots"`
	WeaponFiligreeSlots          *int                `json:"weapon_filigree_slots,omitempty"`
	ExcludeGemOfManyFacets       bool                `json:"exclude_gem_of_many_facets"`
	ExcludeRareItems             bool                `json:"exclude_rare_items"`
	RunearmUse                   bool                `json:"runearm_use"`
	ExcludedPacks                []string            `json:"excluded_packs"`
	ExcludedItems                []string            `json:"excluded_items,omitempty"`
	// OwnedItemNames restricts item/augment selection to exact-name matches
	// against this set (see docs/TROVE_INVENTORY_IMPORT_SPEC.md and
	// LoadTroveInventory). Empty/absent means unrestricted — this is an
	// opt-in filter, not a standing mode, so nobody who hasn't loaded a
	// Trove export gets an accidentally-empty item pool.
	OwnedItemNames    []string          `json:"owned_item_names,omitempty"`
	RaidItemLimit     int               `json:"raid_item_limit"`
	RareItemLimit     *int              `json:"rare_item_limit,omitempty"`
	RaidAugmentPolicy string            `json:"raid_augment_policy,omitempty"`
	RareAugmentPolicy string            `json:"rare_augment_policy,omitempty"`
	IsDinoArtifact    bool              `json:"is_dino_artifact"`
	OutputFilename string            `json:"output_filename"`
	PreEquipped    map[string]string `json:"pre_equipped"`
	// Keyed by slot -> augment color/type -> augment name (e.g. {"Weapon1": {"Green": "..."}}).
	// interface{} rather than a fixed map type so older saved gearsets that stored this
	// as a plain array of names per slot still deserialize without error; python/solver.py
	// normalizes both shapes.
	PreFilledAugments  map[string]interface{} `json:"pre_filled_augments"`
	PreFilledFiligrees map[string][]string    `json:"pre_filled_filigrees"`
	ChecklistOwned     map[string]bool        `json:"checklist_owned,omitempty"`
	CalculateOnly      bool                   `json:"calculate_only"`
	// MaximizeColorlessFirst tells the solver to prefer diamond/festive augments
	// in colorless slots for tier 3+ stats rather than seeking items for them.
	MaximizeColorlessFirst bool `json:"maximize_colorless_first,omitempty"`
	// GearPreference controls a tie-breaking preference: "balanced" (default),
	// "set_bonuses" (favor completing named sets), or "sun_moon_slots" (favor
	// items with Sun/Moon augment slots).
	GearPreference string `json:"gear_preference,omitempty"`
	// MaxSearchTime is the TOTAL wall-clock budget in seconds shared across all
	// solve stages (not a per-solve limit). The frontend has produced this value
	// since Phase 9 but it was absent from this struct and therefore silently
	// dropped before Python ever saw it. Python clamps it to [10, 1800] and
	// defaults to 60 when absent/zero.
	MaxSearchTime int `json:"max_search_time,omitempty"`
	// Mode is "optimize" | "calculate" | "alternatives". Empty falls back to
	// CalculateOnly (legacy) and then to "optimize" in solver.py's
	// normalize_mode. An unrecognized value is a validation failure.
	Mode string `json:"mode,omitempty"`
	// P2 multi-variant and raid-selection fields. Excluded from RecalculationRequest.
	TopK             int                          `json:"top_k,omitempty"`
	DiversityMinDiff int                          `json:"diversity_min_diff,omitempty"`
	CompareParadigms bool                         `json:"compare_paradigms,omitempty"`
	RaidSelections   map[string]RaidSelectionRule `json:"raid_selections,omitempty"`
	// P3-1 deep itemization, armor legality, soft acquisition & baseline controls.
	ArmorRestrictions    []string        `json:"armor_restrictions,omitempty"`
	MaxASF               *int            `json:"max_asf,omitempty"`
	MinMaxDex            *int            `json:"min_max_dex,omitempty"`
	RequireCentered      bool            `json:"require_centered,omitempty"`
	OwnedPreferenceMode  string          `json:"owned_preference_mode,omitempty"`
	UnownedItemPenalty   float64         `json:"unowned_item_penalty,omitempty"`
	RaidItemPenalty      float64         `json:"raid_item_penalty,omitempty"`
	EnableSetAugments    bool            `json:"enable_set_augments,omitempty"`
	EnableInlineAugments bool            `json:"enable_inline_augments,omitempty"`
	PreventAugmentMLBump     bool                   `json:"prevent_augment_ml_bump,omitempty"`
	BaselineBonuses          []BaselineBonus        `json:"baseline_bonuses,omitempty"`
	BonusEquivalenceRules    []BonusEquivalenceRule `json:"bonus_equivalence_rules,omitempty"`
	TierSlacks               map[int]float64        `json:"tier_slacks,omitempty"`
	ReservedAugmentSlots     map[string]int         `json:"reserved_augment_slots,omitempty"`
	EnableCrossSlotAugRepack *bool                  `json:"enable_cross_slot_aug_repack,omitempty"`
}

// SwapSetPayload runs bounded slot swaps starting from an existing gearset.
type SwapSetPayload struct {
	OptimizationPayload
	BaseEquipped     map[string]string `json:"base_equipped"`
	SwapSlots        []string          `json:"swap_slots,omitempty"`
	MaxSwappedSlots  int               `json:"max_swapped_slots,omitempty"`
	PreserveCoreSets bool              `json:"preserve_core_sets"`
}

// LevelingLadderPayload solves a multi-breakpoint leveling progression in one solver pass.
type LevelingLadderPayload struct {
	OptimizationPayload
	LadderBreakpoints  []int `json:"ladder_breakpoints"`
	PreferCarryForward bool  `json:"prefer_carry_forward"`
}

// LadderMilestone holds the solved gearset and carry-forward diff for one level breakpoint.
type LadderMilestone struct {
	Level             int            `json:"level"`
	Success           bool           `json:"success"`
	ErrorMessage      string         `json:"errorMessage,omitempty"`
	Result            *ResultPayload `json:"result,omitempty"`
	CarryForwardSlots []string       `json:"carryForwardSlots"`
	NewSlots          []string       `json:"newSlots"`
	CarriedCount      int            `json:"carriedCount"`
	TotalSlots        int            `json:"totalSlots"`
}

// LadderStatRow tracks one prioritized stat's realized value across ladder breakpoints.
type LadderStatRow struct {
	Stat   string             `json:"stat"`
	Tier   int                `json:"tier"`
	Values map[string]float64 `json:"values"`
}

// LadderFarmingItem summarizes a unique item used across one or more milestones.
type LadderFarmingItem struct {
	Name       string  `json:"name"`
	Slot       string  `json:"slot"`
	ML         int     `json:"ml"`
	Pack       *string `json:"pack,omitempty"`
	IsRaid     bool    `json:"isRaid"`
	IsRare     bool    `json:"isRare,omitempty"`
	RareSource string  `json:"rareSource,omitempty"`
	FirstLevel int     `json:"firstLevel"`
	LastLevel  int     `json:"lastLevel"`
	Levels     []int   `json:"levels"`
}

// LadderPackSummary aggregates unique item and raid counts per adventure pack.
type LadderPackSummary struct {
	Pack      string `json:"pack"`
	ItemCount int    `json:"itemCount"`
	RaidCount int    `json:"raidCount"`
}

// LadderFarmingSummary lists deduplicated items and packs required across the ladder.
type LadderFarmingSummary struct {
	Items                   []LadderFarmingItem `json:"items"`
	Packs                   []LadderPackSummary `json:"packs"`
	TotalUniqueItems        int                 `json:"totalUniqueItems"`
	TotalRaidItems          int                 `json:"totalRaidItems"`
	TotalCarriedTransitions int                 `json:"totalCarriedTransitions"`
}

// LevelingLadderResult is returned by RunLevelingLadder.
type LevelingLadderResult struct {
	Success            bool                  `json:"success"`
	ErrorMessage       string                `json:"errorMessage,omitempty"`
	TimeTaken          float64               `json:"timeTaken"`
	Breakpoints        []int                 `json:"breakpoints"`
	PreferCarryForward bool                  `json:"preferCarryForward"`
	Milestones         []LadderMilestone     `json:"milestones"`
	StatProgression    []LadderStatRow       `json:"statProgression"`
	FarmingSummary     *LadderFarmingSummary `json:"farmingSummary,omitempty"`
	Warnings           []GearsetWarning      `json:"warnings,omitempty"`
}

// AlternativesPayload drives the on-demand "what else could go in this slot"
// query (docs/PHASE10_PLAN.md §7). It embeds OptimizationPayload so the
// candidate pool is filtered exactly like the main solve's.
type AlternativesPayload struct {
	OptimizationPayload
	TargetSlot    string            `json:"target_slot"`
	CurrentItem   string            `json:"current_item"`
	EquippedItems map[string]string `json:"equipped_items"`
	Count         int               `json:"count"` // clamped to [3, 10] before sending
}

// AugmentAssignment is one color slot filled on a candidate item.
type AugmentAssignment struct {
	Color string `json:"color"`
	Name  string `json:"name"`
}

// AlternativeItem is one ranked candidate for the target slot.
type AlternativeItem struct {
	Rank     int    `json:"rank"`
	ItemName string `json:"itemName"`
	Slot     string `json:"slot"`
	ML         int    `json:"ml"`
	IsRaid     bool   `json:"isRaid"`
	IsRare     bool   `json:"isRare,omitempty"`
	RareSource string `json:"rareSource,omitempty"`
	IsMinor    bool   `json:"isMinor"`
	// TierScores ("1".."5") is the AUTHORITATIVE ranking vector; compare
	// candidates lexicographically on it. Only populated tiers appear.
	TierScores map[string]float64 `json:"tierScores"`
	// ObjectiveScore is the §7.6 display collapse
	// (10000*G1 + 1000*G2 + 100*G3 + 10*G4 + G5). It is display sugar ONLY and
	// is NOT authoritative: it preserves the lexicographic order only when the
	// higher-tier gap exceeds ~0.333. Sort by Rank, compare via TierScores.
	ObjectiveScore    float64                        `json:"objectiveScore"`
	StatDeltas        map[string]float64             `json:"statDeltas"` // vs. baseline, per priority stat
	Augments          []AugmentAssignment    `json:"augments"`
	// map[string]interface{} instead of map[string][]AugmentAssignment because Wails
	// generates invalid TypeScript for map-of-slice-of-struct.
	RelocatedAugments map[string]interface{} `json:"relocatedAugments,omitempty"`
	Filigrees         map[string][]string    `json:"filigrees"` // "weapon" / "artifact"
}

// AlternativesResult is what GetSlotAlternatives hands back to the UI.
type AlternativesResult struct {
	Success            bool               `json:"success"`
	Slot               string             `json:"slot"`
	BaselineTierScores map[string]float64 `json:"baselineTierScores"`
	Alternatives       []AlternativeItem  `json:"alternatives"`
	Warnings           []string           `json:"warnings,omitempty"`
	ErrorMessage       string             `json:"errorMessage,omitempty"`
}

// EffectDetail is one contribution to a stat, already parsed.
//
// The solver has always had these three fields structured and flattened them
// into a display string on the way out; `parseEffectSource` pulled them back
// with a regex until 0.5.1 Phase 5. They travel as data now.
type EffectDetail struct {
	// Stat is carried per entry because this travels as a FLAT list: Wails
	// generates invalid TypeScript for map[string][]Struct (it writes
	// `EffectDetail[]` where a value belongs). Entries stay grouped by stat in
	// emission order, so filtering by stat matches AllEffects[stat] index for
	// index — which is how the UI pairs them.
	Stat       string  `json:"stat"`
	Value      float64 `json:"value"`
	BonusType  string  `json:"bonusType"`
	SourceName string  `json:"sourceName"`
	// item | augment | filigree | set
	SourceKind string `json:"sourceKind,omitempty"`
}

// GearsetWarning is one thing `validate_physical_rules` noticed. Warnings never
// stop the numbers coming back — see python/rules/evaluate.py.
type GearsetWarning struct {
	Kind    string `json:"kind"`
	Slot    string `json:"slot,omitempty"`
	Message string `json:"message"`
}

type ResultPayload struct {
	Success       bool                   `json:"success"`
	TimeTaken     float64                `json:"timeTaken"`
	GearSet       map[string]interface{} `json:"gearSet"`
	RealizedStats map[string]interface{} `json:"realizedStats,omitempty"`
	ActiveSets           []string               `json:"activeSets,omitempty"`
	EquivalentSetMembers map[string][]string    `json:"equivalentSetMembers,omitempty"`
	FreeAugmentSlots     map[string]int         `json:"freeAugmentSlots,omitempty"`
	Filigrees     map[string][]string    `json:"filigrees,omitempty"`
	AllEffects    map[string]interface{} `json:"allEffects,omitempty"`

	// --- 0.5.1 recalculation additions ---
	//
	// DECLARED, not merely produced. encoding/json silently discards any field
	// the target struct does not have, so a value Python emits and this struct
	// omits reaches neither the frontend nor run history — it simply vanishes at
	// the boundary, with nothing anywhere reporting a problem. That is exactly
	// what happened to all three of these: the solver emitted them, the UI
	// rendered empty rows, and every test passed because none of them crossed
	// this line.

	// OtherStats is everything the gear grants beyond what the user asked for.
	// RealizedStats holds the asked-for ones, spelled the user's way.
	OtherStats map[string]float64 `json:"otherStats,omitempty"`
	// AllEffectsDetail is AllEffects, structured — same entries, same order,
	// flat rather than grouped. See EffectDetail.Stat.
	AllEffectsDetail []EffectDetail `json:"allEffectsDetail,omitempty"`
	// Warnings describe an odd gearset without refusing to evaluate it.
	Warnings []GearsetWarning `json:"warnings,omitempty"`
	// Slots is the authoritative per-slot detail (item, location, augments,
	// filigrees, set bonus contributions) — see docs/PHASE9_PLAN.md Phase 9.2.
	// The frontend calculator/Summary should read from this instead of
	// re-deriving state from GearSet/Filigrees/ActiveSets where possible.
	Slots        map[string]interface{} `json:"slots,omitempty"`
	ErrorMessage string                 `json:"errorMessage,omitempty"`

	// --- Phase 10 tiered-solver additions (docs/PHASE10_PLAN.md §9) ---

	// TierReport is the per-stage trace of the sequential lexicographic solve.
	TierReport *TierReport `json:"tierReport,omitempty"`
	// TierScores maps tier number ("1".."5") to the goal value G_t recomputed
	// from the FINAL reconciled solution — not echoed from the stage records.
	// Only populated tiers appear. Empty in calculate mode.
	TierScores map[string]float64 `json:"tierScores,omitempty"`
	// PriorityTiers maps each priority's base stat name to its tier.
	PriorityTiers map[string]int `json:"priorityTiers,omitempty"`
	// UnmetTier4 lists tier-4 stats the solve could not include at all. Not an
	// error: tier 4 is breadth-before-magnitude and is subordinate to tiers 1-3.
	UnmetTier4 []string `json:"unmetTier4,omitempty"`
	// UnmatchedPriorities lists priority stats with zero sources anywhere in the
	// parsed data (typos, or nothing in the game grants them).
	UnmatchedPriorities []string `json:"unmatchedPriorities,omitempty"`
	// Degraded is a convenience mirror of TierReport.Degraded, populated by Go
	// after unmarshaling so callers need not walk into the report. Python emits
	// it only inside tierReport.
	Degraded            bool                     `json:"degraded,omitempty"`
	AlternativeGearsets []map[string]interface{} `json:"alternativeGearsets,omitempty"`
	ParadigmComparison  map[string]interface{}   `json:"paradigmComparison,omitempty"`
	UnmetFloors         []map[string]interface{} `json:"unmetFloors,omitempty"`
	SwapSummary         map[string]interface{}   `json:"swapSummary,omitempty"`
}

// TierStageReport is one tier stage of the sequential solve.
type TierStageReport struct {
	Tier int `json:"tier"`
	// GoalValue is nil when the stage produced no usable incumbent.
	GoalValue *float64 `json:"goalValue"`
	// Status is "optimal" | "time_limited" | "no_incumbent" | "infeasible" |
	// "lock_violation" | "unknown".
	Status         string  `json:"status"`
	Proven         bool    `json:"proven"`
	BudgetSeconds  float64 `json:"budgetSeconds"`
	ElapsedSeconds float64 `json:"elapsedSeconds"`
	// Folded lists earlier tiers whose goals were folded into this stage's
	// objective because their own stage produced no incumbent.
	Folded []int `json:"folded"`
}

// ConsolidationReport covers the stage that sheds items and redundant sources
// once every tier goal is locked. Nil in calculate mode.
type ConsolidationReport struct {
	// Status is "optimal" | "time_limited" | "restored".
	Status           string  `json:"status"`
	ElapsedSeconds   float64 `json:"elapsedSeconds"`
	ItemsEquipped    int     `json:"itemsEquipped"`
	DuplicateSources int     `json:"duplicateSources"`
}

// ReconciliationReport covers the final pure LP that maximizes the displayed
// totals over the already-fixed equipment.
type ReconciliationReport struct {
	Status         string  `json:"status"` // "optimal" | "failed"
	ElapsedSeconds float64 `json:"elapsedSeconds"`
}

// TierReport is the trace of a tiered solve. In calculate mode Stages is empty
// and Consolidation is nil — both are skipped by design.
type TierReport struct {
	Stages              []TierStageReport     `json:"stages"`
	Consolidation       *ConsolidationReport  `json:"consolidation"`
	Reconciliation      *ReconciliationReport `json:"reconciliation"`
	TotalElapsedSeconds float64               `json:"totalElapsedSeconds"`
	// Degraded is true when the run completed but had to fall back somewhere
	// (a stage timed out with no incumbent, a lock was violated, consolidation
	// or reconciliation was rolled back). The result is still usable.
	Degraded bool     `json:"degraded"`
	Notes    []string `json:"notes"`
}

// maxLogLines caps the in-memory system log.
//
// It used to grow without bound for the life of the process while the status
// console re-fetched ALL of it once a second — so a long session paid a
// steadily growing marshal-and-rebuild cost every tick, for scrollback nobody
// reads. The cap is generous enough to cover a whole session's worth of
// interesting output and turns that into a fixed cost.
const maxLogLines = 2000

func (a *App) addLog(msg string) {
	a.logsMu.Lock()
	a.logs = append(a.logs, msg)
	if len(a.logs) > maxLogLines {
		// Re-slice onto a fresh array rather than a.logs[n:], which would keep
		// the whole original backing array alive behind the smaller slice.
		trimmed := make([]string, maxLogLines)
		copy(trimmed, a.logs[len(a.logs)-maxLogLines:])
		a.logs = trimmed
	}
	a.logsMu.Unlock()
	a.emitEvent("solver:log", msg)
}

// ParseMetadata triggers the Phase 2 XML parsing logic.
func (a *App) ParseMetadata(filePath string) error {
	a.addLog(fmt.Sprintf("Parsing metadata from %s...", filePath))
	// Mock implementation
	a.addLog("Successfully parsed metadata.")
	return nil
}

// CancelOptimization cancels every currently executing optimization subprocess.
func (a *App) CancelOptimization() bool {
	a.solvesMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(a.activeSolves))
	for _, cancel := range a.activeSolves {
		cancels = append(cancels, cancel)
	}
	a.solvesMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	if len(cancels) > 0 {
		a.addLog("Cancelling active optimization...")
	}
	return len(cancels) > 0
}

// shutdown is registered as Wails OnShutdown to terminate running solver process
// groups and close app.db cleanly when the window exits.
func (a *App) shutdown(ctx context.Context) {
	a.CancelOptimization()
	a.baseCtxMu.Lock()
	cancel := a.appCancel
	a.baseCtxMu.Unlock()
	if cancel != nil {
		cancel()
	}

	done := make(chan struct{})
	go func() {
		a.solvesWg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	case <-ctx.Done():
	}

	if a.appDB != nil {
		_ = a.appDB.Close()
	}
}

// solverCommandContext constructs the solver subprocess command configured with an
// isolated per-run scratch working directory, process group termination hooks,
// and catalog/solver environment variables.
func (a *App) solverCommandContext(ctx context.Context, payloadPath, scratchDir string) *exec.Cmd {
	solverPath, glpsolPath, solverDir := a.solverPathsSnapshot()
	cmd := exec.CommandContext(ctx, solverPath, payloadPath)
	configureSolverProcessGroup(cmd)

	if scratchDir != "" {
		cmd.Dir = scratchDir
	} else if dir, err := userDataDirVar(); err == nil {
		if err := os.MkdirAll(dir, 0755); err == nil {
			cmd.Dir = dir
		}
	}

	activeCat := a.activeCatalogPath()
	catalogAbsPath, absErr := filepath.Abs(activeCat)
	if absErr != nil {
		catalogAbsPath = activeCat
	}
	env := append(os.Environ(),
		"GLPSOL_PATH="+glpsolPath,
		"LD_LIBRARY_PATH="+solverDir,
		"DYLD_LIBRARY_PATH="+solverDir,
		"DDO_CATALOG_DB="+catalogAbsPath,
	)
	if scratchDir != "" {
		env = append(env,
			"DDO_SOLVER_LOG_DIR="+scratchDir,
			"TMPDIR="+scratchDir,
			"TEMP="+scratchDir,
			"TMP="+scratchDir,
		)
	}
	cmd.Env = env
	return cmd
}

func (a *App) solverCommand(payloadPath string) *exec.Cmd {
	return a.solverCommandContext(a.baseContext(), payloadPath, os.TempDir())
}

func (a *App) runSolver(payload any) (json.RawMessage, error) {
	return a.runSolverContext(a.baseContext(), payload, false)
}

func (a *App) runSolverContext(ctx context.Context, payload any, trackCancel bool) (json.RawMessage, error) {
	if a.configuredSolverPath() == "" {
		if err := a.extractSolver(); err != nil {
			return nil, fmt.Errorf("solver not available: %w", err)
		}
	}

	a.addLog("Serializing payload...")
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	scratchDir, err := os.MkdirTemp("", "ddo-solve-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(scratchDir)

	payloadPath := filepath.Join(scratchDir, "payload.json")
	if err := os.WriteFile(payloadPath, payloadBytes, 0600); err != nil {
		return nil, err
	}

	runCtx, runCancel := context.WithCancel(ctx)
	var solveID uint64
	if trackCancel {
		a.solvesMu.Lock()
		a.nextSolveID++
		solveID = a.nextSolveID
		if a.activeSolves == nil {
			a.activeSolves = make(map[uint64]context.CancelFunc)
		}
		a.activeSolves[solveID] = runCancel
		a.solvesWg.Add(1)
		a.solvesMu.Unlock()
		defer func() {
			a.solvesMu.Lock()
			delete(a.activeSolves, solveID)
			a.solvesMu.Unlock()
			a.solvesWg.Done()
		}()
	}
	defer runCancel()

	a.addLog("Invoking solver...")
	cmd := a.solverCommandContext(runCtx, payloadPath, scratchDir)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = cmd.Stdout

	if err := cmd.Start(); err != nil {
		return nil, err
	}

	var captured json.RawMessage
	scanner := bufio.NewScanner(stdout)
	// The solver's JSON_RESULT line carries the full gearset and can far exceed
	// bufio.Scanner's 64KiB default line limit.
	scanner.Buffer(make([]byte, 0, 64*1024), solverMaxLine)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "JSON_RESULT:") {
			captured = json.RawMessage(strings.TrimPrefix(line, "JSON_RESULT:"))
		} else {
			a.addLog(line)
		}
	}
	scanErr := scanner.Err()

	waitErr := cmd.Wait()
	if errors.Is(runCtx.Err(), context.Canceled) {
		a.addLog("Optimization cancelled by user.")
		return nil, fmt.Errorf("Optimization cancelled.")
	}
	if scanErr != nil {
		a.addLog("Warning reading solver output: " + scanErr.Error())
	}
	if waitErr != nil {
		a.addLog("Solver exited with error: " + waitErr.Error())
		if captured == nil {
			return nil, waitErr
		}
		// A JSON_RESULT was captured — it carries the real message.
		return captured, nil
	}
	if captured == nil {
		return nil, fmt.Errorf("solver produced no result")
	}
	a.addLog("Solver completed successfully.")
	return captured, nil
}

// solverMaxLine bounds a single JSON_RESULT line. 16 MiB is far above any real
// gearset payload while still refusing to grow without limit.
const solverMaxLine = 16 * 1024 * 1024

func (a *App) withExpandedRaidExclusions(cfg OptimizationPayload) OptimizationPayload {
	if len(cfg.RaidSelections) == 0 {
		return cfg
	}
	snap := a.catalog.Load()
	if snap == nil || len(snap.Raids) == 0 {
		return cfg
	}
	raidExcl := expandRaidSelectionExclusions(snap.Raids, cfg.RaidSelections)
	if len(raidExcl) == 0 {
		return cfg
	}
	seen := make(map[string]bool, len(cfg.ExcludedItems)+len(raidExcl))
	merged := make([]string, 0, len(cfg.ExcludedItems)+len(raidExcl))
	for _, name := range cfg.ExcludedItems {
		if !seen[name] {
			seen[name] = true
			merged = append(merged, name)
		}
	}
	for _, name := range raidExcl {
		if !seen[name] {
			seen[name] = true
			merged = append(merged, name)
		}
	}
	sort.Strings(merged)
	cfg.ExcludedItems = merged
	return cfg
}

func (a *App) initNativeHighs() error {
	_, _, solverDir := a.solverPathsSnapshot()
	if solverDir == "" {
		if err := a.extractSolver(); err != nil {
			// Fallback to auto-discovery (e.g. unit tests)
			return highs.Init("")
		}
		_, _, solverDir = a.solverPathsSnapshot()
	}
	for _, libName := range highs.DefaultLibraryNames() {
		cand := filepath.Join(solverDir, libName)
		if _, err := os.Stat(cand); err == nil {
			return highs.Init(cand)
		}
	}
	return highs.Init("")
}

func evalResultToResultPayload(ev rules.EvalResult) (ResultPayload, error) {
	raw, err := json.Marshal(ev)
	if err != nil {
		return ResultPayload{}, err
	}
	var res ResultPayload
	if err := json.Unmarshal(raw, &res); err != nil {
		return ResultPayload{}, err
	}
	return res, nil
}

// RunOptimization runs the native Go + libhighs optimizer (or recalculation when mode == "calculate").
func (a *App) RunOptimization(config OptimizationPayload) (ResultPayload, error) {
	if config.Mode == "" && config.CalculateOnly {
		config.Mode = "calculate"
	}

	if config.Mode == "calculate" || config.CalculateOnly {
		reqBytes, err := json.Marshal(config)
		if err != nil {
			return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
		}
		var rReq RecalculationRequest
		if err := json.Unmarshal(reqBytes, &rReq); err != nil {
			return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
		}
		return a.RecalculateGearset(rReq)
	}

	solverPayload := a.withExpandedRaidExclusions(config)
	started := time.Now()

	if err := a.initNativeHighs(); err != nil {
		a.recordRun(config, solveMode(config), ResultPayload{}, time.Since(started).Seconds(), err)
		return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
	}

	db, err := catalog.Open(a.activeCatalogPath())
	if err != nil {
		a.recordRun(config, solveMode(config), ResultPayload{}, time.Since(started).Seconds(), err)
		return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
	}
	defer db.Close()

	reqBytes, err := json.Marshal(solverPayload)
	if err != nil {
		return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
	}
	var sReq milp.SolveRequest
	if err := json.Unmarshal(reqBytes, &sReq); err != nil {
		return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
	}

	var richResult ResultPayload
	if sReq.TopK > 1 {
		variants, rep, err := milp.RunTopK(db, sReq)
		if err != nil {
			a.recordRun(config, solveMode(config), ResultPayload{}, time.Since(started).Seconds(), err)
			return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
		}
		if rep.Failed || len(variants) == 0 {
			res := ResultPayload{Success: false, ErrorMessage: rep.Reason}
			a.recordRun(config, solveMode(config), res, time.Since(started).Seconds(), nil)
			return res, nil
		}
		richResult, err = evalResultToResultPayload(variants[0].Result)
		if err != nil {
			return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
		}
		if len(variants) > 1 {
			alts := make([]map[string]interface{}, 0, len(variants))
			for _, v := range variants {
				vBytes, _ := json.Marshal(v)
				var vm map[string]interface{}
				if json.Unmarshal(vBytes, &vm) == nil {
					alts = append(alts, vm)
				}
			}
			richResult.AlternativeGearsets = alts
		}
	} else {
		ev, rep, err := milp.RunOptimization(db, sReq)
		if err != nil {
			a.recordRun(config, solveMode(config), ResultPayload{}, time.Since(started).Seconds(), err)
			return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
		}
		if rep.Failed {
			res := ResultPayload{Success: false, ErrorMessage: rep.Reason}
			a.recordRun(config, solveMode(config), res, time.Since(started).Seconds(), nil)
			return res, nil
		}
		richResult, err = evalResultToResultPayload(ev)
		if err != nil {
			return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
		}
	}

	richResult.Success = true
	richResult.TimeTaken = time.Since(started).Seconds()
	if richResult.TierReport != nil {
		richResult.Degraded = richResult.TierReport.Degraded
	}

	if shouldRecordSuggestion(config, richResult) {
		a.recordSuggestion(config, richResult)
	}
	a.recordRun(config, solveMode(config), richResult, richResult.TimeTaken, nil)
	return richResult, nil
}

// OptimizeSwapSet optimizes up to MaxSwappedSlots slot replacements relative to BaseEquipped.
func (a *App) OptimizeSwapSet(payload SwapSetPayload) (ResultPayload, error) {
	payload.OptimizationPayload = a.withExpandedRaidExclusions(payload.OptimizationPayload)
	payload.Mode = "swap_set"
	payload.CalculateOnly = false

	started := time.Now()
	if err := a.initNativeHighs(); err != nil {
		a.recordRun(payload.OptimizationPayload, "optimize", ResultPayload{}, time.Since(started).Seconds(), err)
		return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
	}

	db, err := catalog.Open(a.activeCatalogPath())
	if err != nil {
		a.recordRun(payload.OptimizationPayload, "optimize", ResultPayload{}, time.Since(started).Seconds(), err)
		return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
	}
	defer db.Close()

	reqBytes, err := json.Marshal(payload)
	if err != nil {
		return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
	}
	var sReq milp.SwapRequest
	if err := json.Unmarshal(reqBytes, &sReq); err != nil {
		return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
	}

	ev, rep, err := milp.RunSwapSet(db, sReq)
	if err != nil {
		a.recordRun(payload.OptimizationPayload, "optimize", ResultPayload{}, time.Since(started).Seconds(), err)
		return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
	}
	if rep.Failed {
		res := ResultPayload{Success: false, ErrorMessage: rep.Reason}
		a.recordRun(payload.OptimizationPayload, "optimize", res, time.Since(started).Seconds(), nil)
		return res, nil
	}

	richResult, err := evalResultToResultPayload(ev)
	if err != nil {
		return ResultPayload{Success: false, ErrorMessage: err.Error()}, err
	}
	richResult.Success = true
	richResult.TimeTaken = time.Since(started).Seconds()
	if richResult.TierReport != nil {
		richResult.Degraded = richResult.TierReport.Degraded
	}
	if shouldRecordSuggestion(payload.OptimizationPayload, richResult) {
		a.recordSuggestion(payload.OptimizationPayload, richResult)
	}
	a.recordRun(payload.OptimizationPayload, "optimize", richResult, richResult.TimeTaken, nil)
	return richResult, nil
}

// RunLevelingLadder solves a sequence of level breakpoints natively in Go
// and returns per-milestone gearsets, carry-forward reuse, stat progression, and farming list.
func (a *App) RunLevelingLadder(payload LevelingLadderPayload) (LevelingLadderResult, error) {
	payload.OptimizationPayload = a.withExpandedRaidExclusions(payload.OptimizationPayload)
	payload.Mode = "leveling_ladder"
	payload.CalculateOnly = false

	started := time.Now()
	if err := a.initNativeHighs(); err != nil {
		return LevelingLadderResult{Success: false, ErrorMessage: err.Error()}, err
	}

	db, err := catalog.Open(a.activeCatalogPath())
	if err != nil {
		return LevelingLadderResult{Success: false, ErrorMessage: err.Error()}, err
	}
	defer db.Close()

	reqBytes, err := json.Marshal(payload)
	if err != nil {
		return LevelingLadderResult{Success: false, ErrorMessage: err.Error()}, err
	}
	var lReq milp.LadderRequest
	if err := json.Unmarshal(reqBytes, &lReq); err != nil {
		return LevelingLadderResult{Success: false, ErrorMessage: err.Error()}, err
	}

	out, err := milp.RunLevelingLadder(db, lReq)
	if err != nil {
		return LevelingLadderResult{Success: false, ErrorMessage: err.Error()}, err
	}
	outBytes, err := json.Marshal(out)
	if err != nil {
		return LevelingLadderResult{Success: false, ErrorMessage: err.Error()}, err
	}
	var result LevelingLadderResult
	if err := json.Unmarshal(outBytes, &result); err != nil {
		return LevelingLadderResult{
			Success:      false,
			ErrorMessage: "Could not read leveling ladder result: " + err.Error(),
		}, err
	}
	result.TimeTaken = time.Since(started).Seconds()
	return result, nil
}

// solveMode is the mode a run is recorded under. `run.mode`'s CHECK constraint
// admits optimize/recalculate/alternatives only, so an empty or legacy value
// normalizes here rather than aborting the record for a reporting detail.
func solveMode(config OptimizationPayload) string {
	switch config.Mode {
	case "recalculate", "alternatives":
		return config.Mode
	default:
		if config.CalculateOnly {
			return "recalculate"
		}
		return "optimize"
	}
}

// shouldRecordSuggestion decides whether a solve's output is a PROPOSAL worth
// storing as origin='suggested'.
//
// Two things disqualify a run. `calculate` and `recalculate` both EVALUATE gear
// the user already has and propose nothing, so recording either would replace a
// pending suggestion with the very thing it was being compared against. And a
// run that produced no gearset has nothing to propose — storing an empty
// suggestion would put a one-click gearset-eraser behind the Accept All button.
//
// A predicate rather than an inline condition because it is the guard the
// two-node model rests on, and a guard that cannot be tested without a
// tens-of-seconds solve is a guard nobody checks.
func shouldRecordSuggestion(config OptimizationPayload, result ResultPayload) bool {
	if config.Mode == "calculate" || config.Mode == "recalculate" || config.CalculateOnly {
		return false
	}
	return result.Success && len(result.GearSet) > 0
}

// recordSuggestion stores what a solve proposed, as origin='suggested'.
//
// Best-effort and never fatal: a solve that produced a gearset must still reach
// the user even if storage is unavailable. Reported in the log rather than
// swallowed.
//
// It never writes an `equipped` row. That is the structural half of the fix for
// *"Optimize → Save wrote an empty gearset"* — the old code had one place for
// both the solver's output and the user's own gearset, so whichever wrote last
// won. Here a solve cannot reach the user's gearset at all; only AcceptAll
// moves rows across, and only when asked.
func (a *App) recordSuggestion(config OptimizationPayload, result ResultPayload) {
	if a.appDB == nil {
		return
	}
	resolver, closeCatalog, err := a.nameResolver()
	if err != nil {
		a.addLog("Could not store the suggestion: " + err.Error())
		return
	}
	defer closeCatalog()

	// A suggestion needs a build to hang off. Solving before ever saving is
	// normal, so the build is created from the current configuration when it is
	// missing — and left completely alone when it already exists, because its
	// `equipped` rows are the user's, not this solve's to rewrite.
	buildUUID, err := a.ensureBuildFor(config, resolver)
	if err != nil {
		a.addLog("Could not store the suggestion: " + err.Error())
		return
	}

	resultMap, err := resultAsMap(result)
	if err != nil {
		a.addLog("Could not store the suggestion: " + err.Error())
		return
	}
	orphans, err := appdb.SaveSuggestion(a.appDB, resolver, buildUUID, resultMap)
	if err != nil {
		a.addLog("Could not store the suggestion: " + err.Error())
		return
	}
	a.addLog(fmt.Sprintf("Stored the solver's suggestion for this build (%d slots, %d unresolved).",
		len(result.GearSet), len(orphans)))
}

// ensureBuildFor returns the build a solve belongs to, creating it from the
// current configuration only if it does not exist yet.
func (a *App) ensureBuildFor(config OptimizationPayload, resolver appdb.Catalog) (string, error) {
	name := strings.TrimSpace(config.GearsetName)
	if name == "" {
		name = "Untitled"
	}
	buildUUID := appdb.BuildUUIDForName(name)

	var exists int
	if err := a.appDB.QueryRow("SELECT count(*) FROM build WHERE uuid = ?", buildUUID).Scan(&exists); err != nil {
		return "", err
	}
	if exists > 0 {
		return buildUUID, nil
	}

	configMap, err := payloadAsMap(config)
	if err != nil {
		return "", err
	}
	if _, err := appdb.SaveBuildAs(a.appDB, resolver, configMap, buildUUID, AppVersion); err != nil {
		return "", err
	}
	return buildUUID, nil
}

// resultAsMap round-trips a result through JSON so appdb reads exactly the
// field names a .ddogearset's `result` object uses — the same reason
// payloadAsMap exists, and what lets one writer serve both.
func resultAsMap(result ResultPayload) (map[string]interface{}, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("serializing the result: %w", err)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("serializing the result: %w", err)
	}
	return out, nil
}

// GetSlotAlternatives ranks the other items that could occupy TargetSlot, with
// every other slot hard-locked to the passed-in EquippedItems.
//
// It is COLD-CALLABLE (docs/PHASE10_PLAN.md §7.1): no prior RunOptimization is
// required. Baseline tier scores are computed directly from whatever
// EquippedItems map is supplied, including one the user assembled by hand in
// the editor. A target slot with zero legal candidates is a success with an
// empty Alternatives list, not an error.
func (a *App) GetSlotAlternatives(payload AlternativesPayload) (AlternativesResult, error) {
	payload.Mode = "alternatives"
	payload.CalculateOnly = false

	if payload.TargetSlot == "Weapon2" && isWeapon2Locked(payload.OptimizationPayload) {
		return AlternativesResult{
			Success:  true,
			Slot:     payload.TargetSlot,
			Warnings: []string{"Cannot suggest alternatives for Weapon2 while using a two-handed or bow weapon style."},
		}, nil
	}

	// Clamp before sending so Python and the UI agree on what was asked for.
	if payload.Count < minAlternatives {
		payload.Count = minAlternatives
	} else if payload.Count > maxAlternatives {
		payload.Count = maxAlternatives
	}

	payload.OptimizationPayload = a.withExpandedRaidExclusions(payload.OptimizationPayload)

	db, err := catalog.Open(a.activeCatalogPath())
	if err != nil {
		return AlternativesResult{Success: false, Slot: payload.TargetSlot, ErrorMessage: err.Error()}, err
	}
	defer db.Close()

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return AlternativesResult{Success: false, Slot: payload.TargetSlot, ErrorMessage: err.Error()}, err
	}
	var altReq milp.FindSlotAlternativesRequest
	if err := json.Unmarshal(payloadBytes, &altReq); err != nil {
		return AlternativesResult{Success: false, Slot: payload.TargetSlot, ErrorMessage: err.Error()}, err
	}

	altRes, err := milp.FindSlotAlternatives(db, altReq)
	if err != nil {
		return AlternativesResult{Success: false, Slot: payload.TargetSlot, ErrorMessage: err.Error()}, err
	}

	raw, err := json.Marshal(altRes)
	if err != nil {
		return AlternativesResult{Success: false, Slot: payload.TargetSlot, ErrorMessage: err.Error()}, err
	}

	var result AlternativesResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return AlternativesResult{
			Success:      false,
			Slot:         payload.TargetSlot,
			ErrorMessage: "Could not read alternatives result: " + err.Error(),
		}, err
	}
	if result.Slot == "" {
		result.Slot = payload.TargetSlot
	}
	return result, nil
}

const (
	minAlternatives = 3
	maxAlternatives = 10
)

// isWeapon2Locked returns true when the build's weapon style means that
// Weapon2 should be empty (two-handed, bow, etc.). This mirrors the
// w2_list == ['none'] branches of python/solver.py resolve_weapon_lists.
func isWeapon2Locked(cfg OptimizationPayload) bool {
	if cfg.BuildType == "Tank" {
		return false
	}
	switch cfg.WeaponStyle {
	case "Two Handed Fighting", "Bow", "Quarterstaff", "Two-Handed Weapon":
		return true
	case "Repeating Crossbow", "Great Crossbow", "Dual Crossbow":
		return !cfg.RunearmUse
	case "Single Weapon Fighting":
		if cfg.Swashbuckling {
			return false
		}
		return cfg.OffhandStyle == "" || cfg.OffhandStyle == "None" || cfg.OffhandStyle == "Empty"
	default:
		return false
	}
}

// GetSystemLogs retrieves real-time execution logs.
func (a *App) GetSystemLogs() []string {
	a.logsMu.Lock()
	defer a.logsMu.Unlock()
	// A copy, not a.logs itself: handing out the live slice lets the JSON
	// marshaller read the backing array while another RPC's addLog appends
	// to it, which is a data race even with the append itself locked.
	out := make([]string, len(a.logs))
	copy(out, a.logs)
	return out
}

// GetAvailableItems returns items for a given slot, maxLevel, and artifact filter
func (a *App) GetAvailableItems(slot string, maxLevel int, searchTerm string) []models.XMLItem {
	results := make([]models.XMLItem, 0)
	if !a.awaitCaches("GetAvailableItems") {
		return results
	}
	snap := a.catalog.Load()
	if snap == nil {
		return results
	}
	minLvl := maxLevel - 10
	searchTermLower := strings.ToLower(searchTerm)
	for _, item := range snap.Items {
		if item.MinLevel >= minLvl && item.MinLevel <= maxLevel {
			for _, s := range item.EquipmentSlot.Slots {
				slotName := s.Local
				if slotName == slot || (slot == "Ring_1" && slotName == "Ring") || (slot == "Ring_2" && slotName == "Ring") {
					if searchTermLower == "" || strings.Contains(strings.ToLower(item.Name), searchTermLower) || strings.Contains(strings.ToLower(item.RawXML), searchTermLower) {
						results = append(results, item)
					}
					break
				}
			}
		}
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].MinLevel > results[j].MinLevel
	})

	return results
}

// GetItemDetails returns the full XMLItem for a given item name
func (a *App) GetItemDetails(itemName string) models.XMLItem {
	if !a.awaitCaches("GetItemDetails") {
		return models.XMLItem{}
	}
	snap := a.catalog.Load()
	if snap == nil {
		return models.XMLItem{}
	}
	if idx, ok := snap.ItemsByName[itemName]; ok && idx < len(snap.Items) {
		return snap.Items[idx]
	}
	return models.XMLItem{}
}

// GetSetBonus returns a named set's full tier detail.
func (a *App) GetSetBonus(name string) models.XMLSetBonus {
	if !a.awaitCaches("GetSetBonus") {
		return models.XMLSetBonus{}
	}
	snap := a.catalog.Load()
	if snap == nil {
		return models.XMLSetBonus{}
	}
	if idx, ok := snap.SetsByName[name]; ok && idx < len(snap.SetBonuses) {
		return snap.SetBonuses[idx]
	}
	return models.XMLSetBonus{}
}

// GetAugmentByName returns one augment's full detail by exact name.
func (a *App) GetAugmentByName(name string) models.XMLAugment {
	if !a.awaitCaches("GetAugmentByName") {
		return models.XMLAugment{}
	}
	snap := a.catalog.Load()
	if snap == nil {
		return models.XMLAugment{}
	}
	if idx, ok := snap.AugmentsByName[name]; ok && idx < len(snap.Augments) {
		return snap.Augments[idx]
	}
	return models.XMLAugment{}
}

// GetFiligreeByName returns one filigree's full detail by exact name, unfiltered.
func (a *App) GetFiligreeByName(name string) models.XMLFiligree {
	if !a.awaitCaches("GetFiligreeByName") {
		return models.XMLFiligree{}
	}
	snap := a.catalog.Load()
	if snap == nil {
		return models.XMLFiligree{}
	}
	if idx, ok := snap.FiligreesByName[name]; ok && idx < len(snap.Filigrees) {
		return snap.Filigrees[idx]
	}
	return models.XMLFiligree{}
}

// GetAvailableAugments returns augments matching a given slot type, maxLevel, and search term
func (a *App) GetAvailableAugments(slotType string, maxLevel int, searchTerm string) []models.XMLAugment {
	results := make([]models.XMLAugment, 0)
	if !a.awaitCaches("GetAvailableAugments") {
		return results
	}
	snap := a.catalog.Load()
	if snap == nil {
		return results
	}
	searchTermLower := strings.ToLower(searchTerm)

	for _, aug := range snap.Augments {
		if aug.MinLevel <= maxLevel {
			matchType := false
			for _, t := range aug.Types {
				if t == slotType {
					matchType = true
					break
				}
			}

			if matchType {
				if searchTermLower == "" || strings.Contains(strings.ToLower(aug.Name), searchTermLower) || strings.Contains(strings.ToLower(aug.RawXML), searchTermLower) {
					results = append(results, aug)
				}
			}
		}
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].MinLevel > results[j].MinLevel
	})

	return results
}

// GetAvailableFiligrees returns filigrees matching a search term (by Name, Menu, or SetName)
func (a *App) GetAvailableFiligrees(searchTerm string) []models.XMLFiligree {
	results := make([]models.XMLFiligree, 0)
	if !a.awaitCaches("GetAvailableFiligrees") {
		return results
	}
	snap := a.catalog.Load()
	if snap == nil {
		return results
	}
	searchTermLower := strings.ToLower(searchTerm)

	for _, fil := range snap.Filigrees {
		if searchTermLower == "" ||
			strings.Contains(strings.ToLower(fil.Name), searchTermLower) ||
			strings.Contains(strings.ToLower(fil.SetName), searchTermLower) ||
			strings.Contains(strings.ToLower(fil.Menu), searchTermLower) ||
			strings.Contains(strings.ToLower(fil.RawXML), searchTermLower) {
			results = append(results, fil)
		}
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].Name < results[j].Name
	})

	return results
}

// OpenFile opens a file using the default OS application.
func (a *App) OpenFile(filePath string) error {
	absPath, err := filepath.Abs(filePath)
	if err != nil {
		return err
	}
	return exec.Command("open", absPath).Start()
}

// SaveGearset persists a build and writes a .ddogearset export of it.
//
// Both, on purpose. app.db is the storage from 0.5.1 on (schema §8 Q3), but a
// file is the only thing you can hand to somebody else, so exporting stays —
// same format, same version "1.2", same checksum, byte-for-byte what 0.5.0
// wrote. Whichever the user thinks they pressed, they get both.
//
// The database write is the one that must not be silently skipped: a save
// reported as successful that only produced a file would look identical from
// the UI and lose the build on the next launch. The export is best-effort by
// comparison — it is a copy.
func (a *App) SaveGearset(payload OptimizationPayload, result ResultPayload) (string, error) {
	if err := a.persistBuild(payload); err != nil {
		return "", err
	}
	return a.exportGearsetFile(payload, result)
}

// persistBuild upserts the configuration and equipped gearset into app.db.
func (a *App) persistBuild(payload OptimizationPayload) error {
	if a.appDB == nil {
		return fmt.Errorf("user data is unavailable, so this build cannot be saved")
	}
	config, err := payloadAsMap(payload)
	if err != nil {
		return err
	}
	resolver, closeCatalog, err := a.nameResolver()
	if err != nil {
		return err
	}
	defer closeCatalog()

	saved, err := appdb.SaveBuild(a.appDB, resolver, config, AppVersion)
	if err != nil {
		return err
	}
	verb := "Updated"
	if saved.Created {
		verb = "Saved"
	}
	a.addLog(fmt.Sprintf("%s build %q (%d unresolved reference(s)).",
		verb, saved.Name, len(saved.Orphans)))
	return nil
}

// payloadAsMap round-trips the payload through JSON so appdb sees exactly the
// field names the .ddogearset format uses — which is what lets a save and an
// import share one writer.
func payloadAsMap(payload OptimizationPayload) (map[string]interface{}, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("serializing the build: %w", err)
	}
	var config map[string]interface{}
	if err := json.Unmarshal(raw, &config); err != nil {
		return nil, fmt.Errorf("serializing the build: %w", err)
	}
	return config, nil
}

// nameResolver returns the active SQLCatalog UUID index without opening SQLite
// when the live snapshot already matches the configured path, falling back to
// opening the active catalog DB cleanly otherwise.
func (a *App) nameResolver() (*appdb.SQLCatalog, func(), error) {
	snap := a.catalog.Load()
	override := a.configuredCatalogPath()
	if snap != nil && snap.ByUUID != nil && (override == "" || override == snap.DBPath) {
		return snap.ByUUID, func() {}, nil
	}
	path := a.activeCatalogPath()
	catalogDB, err := catalog.Open(path)
	if err != nil {
		return nil, func() {}, fmt.Errorf("cannot resolve item names without the catalog: %w", err)
	}
	resolver, err := appdb.NewSQLCatalog(catalogDB)
	if err != nil {
		catalogDB.Close()
		return nil, func() {}, err
	}
	return resolver, func() { catalogDB.Close() }, nil
}

// exportGearsetFile writes the .ddogearset. Unchanged in format from 0.5.0 —
// only the DIRECTORY moved, out of the process working directory and into the
// user data directory (see gearsetExportDir).
func (a *App) exportGearsetFile(payload OptimizationPayload, result ResultPayload) (string, error) {
	timestamp := time.Now().Format("20060102150405")
	bt := strings.ReplaceAll(payload.BuildType, " ", "")
	ws := strings.ReplaceAll(payload.WeaponStyle, " ", "")
	name := strings.ReplaceAll(payload.GearsetName, " ", "_")

	var filename string
	if name != "" {
		filename = fmt.Sprintf("%s_%s%s_%s.ddogearset", name, bt, ws, timestamp)
	} else {
		filename = fmt.Sprintf("%s%s_%s.ddogearset", bt, ws, timestamp)
	}

	dir, err := gearsetExportDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("creating the export directory: %w", err)
	}

	path := filepath.Join(dir, filename)

	saveData := map[string]interface{}{
		"version": "1.2",
		// app_version is the release version that produced this file (see
		// AppVersion) — distinct from "version" above, which is the .ddogearset
		// file-format schema version, not the app's release version.
		"app_version":  AppVersion,
		"gearset_name": payload.GearsetName,
		"saved_at":     time.Now().Format(time.RFC3339),
		"config":       payload,
		"result":       result,
	}

	// checksum lets VerifyGearsetChecksum (gearset_checksum.go) detect a file
	// edited outside the app between save and load — see that file's doc
	// comment for why this must be computed via gearsetChecksum() and not
	// hashed some other way.
	checksum, err := gearsetChecksum(saveData)
	if err != nil {
		return "", err
	}
	saveData["checksum"] = checksum

	bytes, err := json.MarshalIndent(saveData, "", "  ")
	if err != nil {
		return "", err
	}

	err = os.WriteFile(path, bytes, 0644)
	return path, err
}

// --- Stat sets (docs/TIERED_SOLVER_FRONTEND_SPEC.md §6) ---------------------

// StatSetsFileVersion is the only schema version this build understands. An
// override file declaring anything else is treated exactly like a parse
// failure (spec EC-5) rather than migrated, since only one version exists.
const StatSetsFileVersion = 1

// StatSetPriority is one entry of a preset. Deliberately NOT StatPriorityEntry:
// presets never carry the legacy `value` field, and `tier` is mandatory here.
type StatSetPriority struct {
	Stat string `json:"stat"`
	Tier int    `json:"tier"`
	Cap  *int   `json:"cap,omitempty"`
}

// StatSet is one named, hand-authored bundle of priorities.
type StatSet struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// BuildTypes drives SOFT ordering in the UI only (matching sets float to
	// the top). It is never a hard filter — see spec §6.1/EC-4.
	BuildTypes  []string          `json:"buildTypes"`
	Description string            `json:"description"`
	Notes       *string           `json:"notes"` // pointer: the schema uses explicit null
	Priorities  []StatSetPriority `json:"priorities"`
}

type StatSetsFile struct {
	Version int       `json:"version"`
	Sets    []StatSet `json:"sets"`
}

// GetStatSets returns the user's stat-set presets. It checks for a
// hand-editable override file first (./stat_sets.json, alongside the existing
// gearsets/ directory), and falls back to the bundled default embedded in the
// binary if no override file exists, it fails to parse, or it declares an
// unsupported version.
//
// Re-reads the override file from disk on every call — no caching — so
// hand-edits take effect on the next call with no app restart required.
func (a *App) GetStatSets() (StatSetsFile, error) {
	if data, err := os.ReadFile("stat_sets.json"); err == nil {
		var parsed StatSetsFile
		if err := json.Unmarshal(data, &parsed); err != nil {
			a.addLog("Warning: stat_sets.json exists but failed to parse; using bundled defaults.")
		} else if parsed.Version != StatSetsFileVersion {
			a.addLog(fmt.Sprintf("Warning: stat_sets.json declares unsupported version %d (expected %d); using bundled defaults.", parsed.Version, StatSetsFileVersion))
		} else {
			return parsed, nil
		}
	}

	var parsed StatSetsFile
	if err := json.Unmarshal(defaultStatSets, &parsed); err != nil {
		// The embedded file is compiled in, so this is a build-time defect
		// rather than a user-recoverable condition; surface it instead of
		// silently returning an empty list.
		return StatSetsFile{Version: StatSetsFileVersion}, fmt.Errorf("bundled stat sets are corrupt: %w", err)
	}
	return parsed, nil
}

// --- Stat Search (docs/DUPLICATE_STATS_AND_ITEM_SEARCH_PLAN.md) ---

type StatSearchPayload struct {
	Mode     string `json:"mode"`
	Stat     string `json:"stat"`
	MaxLevel int    `json:"max_level"`
	// MinLevel is the ML floor for the search pool. The solver defaults it to
	// max_level-6 for a stat search when it is 0, which is what the panel used
	// to be hard-wired to; the search panel now sets it explicitly.
	MinLevel int `json:"min_level,omitempty"`
}

type StatSearchEntry struct {
	SourceType string   `json:"sourceType"`
	SourceName string   `json:"sourceName"`
	BonusType  string   `json:"bonusType"`
	Value      float64  `json:"value"`
	ML         int      `json:"ml"`
	Slots      []string `json:"slots,omitempty"`
	Pack       *string  `json:"pack,omitempty"`

	// Set by name searches only, which return one row per matching SOURCE
	// rather than one per matching buff: BonusType/Value have no meaning
	// there, so what the thing actually grants is summarised here instead.
	Stats      []string `json:"stats,omitempty"`
	IsRaid     bool     `json:"isRaid,omitempty"`
	IsRare     bool     `json:"isRare,omitempty"`
	RareSource string   `json:"rareSource,omitempty"`
}

type StatSearchResult struct {
	Stat         string            `json:"stat"`
	// Mode echoes back "stat" or "name" so the panel knows which shape of
	// rows it is rendering without having to remember what it asked for.
	Mode         string            `json:"mode,omitempty"`
	Results      []StatSearchEntry `json:"results"`
	Success      bool              `json:"success"`
	ErrorMessage string            `json:"errorMessage,omitempty"`
}

// SearchItems answers the Item Search panel. It is deliberately independent of
// the configuration panel: every bound of the search — level window, slot,
// mode, query — is passed in, so browsing the catalog never depends on, or
// disturbs, what is currently being solved for.
//
//	mode "stat" — what the panel has always done: ask the solver which items,
//	              augments and filigrees grant a stat, one row per buff. The ML
//	              window is pushed down into the solver's parse (a narrower
//	              window is a smaller pool, not just a smaller answer) and the
//	              slot filter is applied here, to the rows it returns.
//
//	mode "name" — a substring match over the item, augment and filigree caches,
//	              answered entirely in-process. No solver subprocess: name
//	              matching needs no ILP, no stat normalisation and no XML
//	              re-parse, and spawning Python to grep ~8,800 names the caches
//	              already hold would make the fastest search the slowest.
//
// slot is a catalog slot name ("Helmet", "Ring", "Weapon1", …) or "" for any.
// Augments and filigrees are not slotted items, so any slot filter drops them.
func (a *App) SearchItems(mode, query string, minLevel, maxLevel int, slot string) (StatSearchResult, error) {
	query = strings.TrimSpace(query)
	if minLevel > maxLevel {
		minLevel, maxLevel = maxLevel, minLevel
	}
	if minLevel < 0 {
		minLevel = 0
	}

	if mode == "name" {
		return a.searchItemsByName(query, minLevel, maxLevel, slot), nil
	}

	if query == "" {
		return StatSearchResult{Success: false, Mode: "stat", ErrorMessage: "Pick a stat to search for."}, nil
	}

	db, err := catalog.Open(a.activeCatalogPath())
	if err != nil {
		return StatSearchResult{Success: false, Mode: "stat", Stat: query, ErrorMessage: err.Error()}, err
	}
	defer db.Close()

	rawEntries, err := rules.SearchCatalogByStat(db, query, minLevel, maxLevel)
	if err != nil {
		return StatSearchResult{Success: false, Mode: "stat", Stat: query, ErrorMessage: err.Error()}, err
	}

	filtered := make([]StatSearchEntry, 0, len(rawEntries))
	for _, entry := range rawEntries {
		if entry.SourceType != "filigree" && (entry.ML < minLevel || entry.ML > maxLevel) {
			continue
		}
		if !slotMatches(entry.Slots, slot, entry.SourceType) {
			continue
		}
		filtered = append(filtered, StatSearchEntry{
			SourceType: entry.SourceType,
			SourceName: entry.SourceName,
			BonusType:  entry.BonusType,
			Value:      entry.Value,
			ML:         entry.ML,
			Slots:      entry.Slots,
			Pack:       entry.Pack,
		})
	}
	return StatSearchResult{
		Stat:    query,
		Mode:    "stat",
		Results: filtered,
		Success: true,
	}, nil
}

// slotMatches reports whether a result belongs in a slot-filtered answer.
// An empty filter keeps everything; anything else keeps only slotted items,
// because "show me Helmet results" is not a question an augment can answer.
func slotMatches(slots []string, slot, sourceType string) bool {
	if slot == "" {
		return true
	}
	if sourceType != "item" {
		return false
	}
	for _, s := range slots {
		if strings.EqualFold(s, slot) {
			return true
		}
	}
	return false
}

func (a *App) searchItemsByName(query string, minLevel, maxLevel int, slot string) StatSearchResult {
	result := StatSearchResult{Mode: "name", Stat: query, Results: []StatSearchEntry{}, Success: true}
	if query == "" {
		result.Success = false
		result.ErrorMessage = "Type at least one character to search for."
		return result
	}
	if !a.awaitCaches("SearchItems") {
		result.Success = false
		result.ErrorMessage = "The item catalog is still loading — try again in a moment."
		return result
	}
	snap := a.catalog.Load()
	if snap == nil {
		result.Success = false
		result.ErrorMessage = "The item catalog is unavailable."
		return result
	}

	needle := strings.ToLower(query)

	for i := range snap.Items {
		item := &snap.Items[i]
		if !strings.Contains(strings.ToLower(item.Name), needle) {
			continue
		}
		if item.MinLevel < minLevel || item.MinLevel > maxLevel {
			continue
		}
		slots := make([]string, 0, len(item.EquipmentSlot.Slots))
		for _, s := range item.EquipmentSlot.Slots {
			slots = append(slots, s.Local)
		}
		if !slotMatches(slots, slot, "item") {
			continue
		}
		entry := StatSearchEntry{
			SourceType: "item",
			SourceName: item.Name,
			ML:         item.MinLevel,
			Slots:      slots,
			Stats:      summariseBuffs(item.Buffs),
			IsRaid:     item.IsRaid,
			IsRare:     item.IsRare,
			RareSource: item.RareSource,
		}
		if item.AdventurePack != "" {
			pack := item.AdventurePack
			entry.Pack = &pack
		}
		result.Results = append(result.Results, entry)
	}

	if slot == "" {
		for i := range snap.Augments {
			aug := &snap.Augments[i]
			if !strings.Contains(strings.ToLower(aug.Name), needle) {
				continue
			}
			if aug.MinLevel < minLevel || aug.MinLevel > maxLevel {
				continue
			}
			result.Results = append(result.Results, StatSearchEntry{
				SourceType: "augment",
				SourceName: aug.Name,
				ML:         aug.MinLevel,
				Slots:      append([]string(nil), aug.Types...),
			})
		}

		for i := range snap.Filigrees {
			fil := &snap.Filigrees[i]
			if !strings.Contains(strings.ToLower(fil.Name), needle) {
				continue
			}
			entry := StatSearchEntry{
				SourceType: "filigree",
				SourceName: fil.Name,
			}
			if fil.SetName != "" {
				set := fil.SetName
				entry.Pack = &set
			}
			result.Results = append(result.Results, entry)
		}
	}

	sort.Slice(result.Results, func(i, j int) bool {
		if result.Results[i].ML != result.Results[j].ML {
			return result.Results[i].ML > result.Results[j].ML
		}
		return result.Results[i].SourceName < result.Results[j].SourceName
	})
	return result
}

// summariseBuffs renders an item's <Buff> list as short "Stat +N (Type)"
// strings for the search table. Values stay verbatim: they are strings in the
// catalog on purpose (models.XMLBuff), and the solver does its own, different
// parsing — reformatting them here would invent precision this view does not
// have.
func summariseBuffs(buffs []models.XMLBuff) []string {
	if len(buffs) == 0 {
		return nil
	}
	out := make([]string, 0, len(buffs))
	seen := make(map[string]bool, len(buffs))
	for _, b := range buffs {
		name := strings.TrimSpace(b.Type)
		if name == "" {
			continue
		}
		text := name
		if v := strings.TrimSpace(b.Value1); v != "" && v != "0" {
			text += " " + v
		}
		if bt := strings.TrimSpace(b.BonusType); bt != "" {
			text += " (" + bt + ")"
		}
		if seen[text] {
			continue
		}
		seen[text] = true
		out = append(out, text)
	}
	return out
}
