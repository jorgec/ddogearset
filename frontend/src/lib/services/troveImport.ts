// Trove inventory import (drag-and-drop via Wails OnFileDrop, native OS file
// picker via PickTroveCSV, startup hydration via GetPersistedTrove, and reset
// via ClearPersistedTrove).
import {
    LoadTroveFromPath,
    PickTroveCSV,
    GetPersistedTrove,
    ClearPersistedTrove,
} from '../../../wailsjs/go/main/App';
import type { main } from '../../../wailsjs/go/models';
import { troveImportStore, troveImporting, configStore, showToast } from '$lib/store';
import { withTimeout } from '$lib/services/rpc';

// Go waits up to 15s for the item catalog before answering, so this has to
// clear that or it would fire on a legitimately slow first import.
const IMPORT_TIMEOUT_MS = 25_000;

/** True when the dropped path looks like a Trove export we can read. */
export function isCsvPath(path: string): boolean {
    return path.toLowerCase().endsWith('.csv');
}

function applyTroveResult(result: main.TroveLoadResult, restrictToOwned: boolean) {
    troveImportStore.set({
        fileName: result.fileName,
        totalRows: result.totalRows,
        ownedNames: result.ownedNames ?? [],
        items: result.items ?? [],
        restrictToOwned,
    });
    if (restrictToOwned) {
        configStore.update((c) => {
            if (!c.owned_preference_mode || c.owned_preference_mode === 'all') {
                return Object.assign(c, { owned_preference_mode: 'only' });
            }
            return c;
        });
    }
}

function showImportSuccessToast(result: main.TroveLoadResult) {
    showToast(
        `${result.fileName} — ${result.totalRows} rows, ` +
        `${(result.items ?? []).length} usable items, ` +
        `${(result.ownedNames ?? []).length} owned names.`,
        'success',
    );
}

/**
 * Imports the CSV at `path` and reports the outcome by toast. Every drop zone
 * routes here, so the result is identical wherever the file was dropped.
 */
export async function importTroveFromPath(path: string): Promise<void> {
    troveImporting.set(true);
    try {
        const result = await withTimeout(
            LoadTroveFromPath(path),
            IMPORT_TIMEOUT_MS,
            'Trove import',
        );

        if (!result.success) {
            showToast('Could not import that CSV: ' + (result.errorMessage || 'unknown error'), 'error');
            return;
        }

        applyTroveResult(result, true);
        showImportSuccessToast(result);
    } catch (e) {
        showToast('Could not import that CSV: ' + e, 'error');
    } finally {
        troveImporting.set(false);
    }
}

/**
 * Opens the native OS CSV picker via Go runtime.OpenFileDialog and imports the
 * chosen Trove CSV without streaming file contents across IPC.
 */
export async function pickAndImportTroveCSV(): Promise<void> {
    troveImporting.set(true);
    try {
        const result = await withTimeout(
            PickTroveCSV(),
            60_000,
            'Trove file picker',
        );
        if (!result.success) {
            if (result.errorMessage) {
                showToast('Could not import that CSV: ' + result.errorMessage, 'error');
            }
            return;
        }
        applyTroveResult(result, true);
        showImportSuccessToast(result);
    } catch (e) {
        showToast('Could not import that CSV: ' + e, 'error');
    } finally {
        troveImporting.set(false);
    }
}

/**
 * Loads any previously persisted Trove inventory from app.db on startup so
 * Owned Items browsing and inventory badging work across restarts without
 * forcing "Only use items I own" back on unexpectedly.
 */
export async function hydratePersistedTrove(): Promise<void> {
    try {
        const result = await GetPersistedTrove();
        if (!result?.success) return;
        applyTroveResult(result, false);
    } catch {
        // Best-effort hydration on startup; never surface a noisy toast.
    }
}

/** Clears the persisted Trove inventory from both app.db and in-memory stores. */
export async function clearPersistedTrove(): Promise<void> {
    try {
        await ClearPersistedTrove();
        troveImportStore.set({
            fileName: '',
            totalRows: 0,
            ownedNames: [],
            items: [],
            restrictToOwned: false,
        });
        configStore.update(c => Object.assign(c, {
            owned_item_names: [],
            owned_preference_mode: 'all',
        }));
        showToast('Cleared persisted Trove inventory.', 'info');
    } catch (e) {
        showToast('Could not clear Trove inventory: ' + e, 'error');
    }
}
