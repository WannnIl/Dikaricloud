import { useState } from 'react';
import { ChevronRight, Folder, FolderPlus, Home, X } from 'lucide-react';
import { nodesApi } from '../../api/client';
import { DriveDialog } from './DriveDialog';
import { PageNavigation } from './PageNavigation';
import { useNodePage } from './useNodePage';

interface FolderPickerModalProps {
  mode: 'move' | 'copy';
  excludedIds: Set<string>;
  onClose: () => void;
  onConfirm: (targetParentId: string | null) => Promise<void>;
}

export function FolderPickerModal({
  mode,
  excludedIds,
  onClose,
  onConfirm,
}: FolderPickerModalProps) {
  const [currentFolderId, setCurrentFolderId] = useState<string | null>(null);
  const { items: folders, breadcrumbs, loading, error, page, totalPages, setPage, refresh } =
    useNodePage({ parentId: currentFolderId, scope: 'children', type: 'folder', sortBy: 'name', sortOrder: 'asc' });
  const [submitting, setSubmitting] = useState(false);
  const [newFolderName, setNewFolderName] = useState('');
  const [creatingFolder, setCreatingFolder] = useState(false);
  const [savingFolder, setSavingFolder] = useState(false);
  const [operationError, setOperationError] = useState('');
  const busy = submitting || savingFolder;

  const navigateTo = (folderId: string | null) => {
    setOperationError('');
    setCurrentFolderId(folderId);
  };

  const handleCreateSubfolder = async () => {
    if (busy || !newFolderName.trim()) return;
    setSavingFolder(true);
    setOperationError('');
    try {
      const created = await nodesApi.createFolder(currentFolderId, newFolderName.trim());
      setNewFolderName('');
      setCreatingFolder(false);
      navigateTo(created.id);
    } catch (err) {
      setOperationError(err instanceof Error ? err.message : 'Gagal membuat folder');
    } finally {
      setSavingFolder(false);
    }
  };

  const handleSubmit = async () => {
    if (busy) return;
    setOperationError('');
    setSubmitting(true);
    try {
      await onConfirm(currentFolderId);
      onClose();
    } catch (err) {
      setOperationError(err instanceof Error ? err.message : 'Periksa folder tujuan sebelum mencoba lagi.');
      if (mode === 'copy') refresh();
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <DriveDialog width="max-w-md" titleId="folder-picker-title" busy={busy} onCancel={onClose}>
      <fieldset disabled={busy} className="min-w-0 p-0">
        <div className="flex items-center justify-between px-4 py-3.5 border-b border-zinc-200 dark:border-zinc-800">
          <h2 id="folder-picker-title" className="text-sm font-semibold">
            {mode === 'move' ? 'Pindahkan Item ke...' : 'Salin Item ke...'}
          </h2>
          <button
            type="button"
            onClick={onClose}
            aria-label="Tutup dialog"
            className="p-1 rounded-lg text-zinc-400 hover:text-zinc-700 dark:hover:text-zinc-200"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        {/* Breadcrumbs */}
        <div className="flex items-center gap-1 px-4 py-2 text-xs bg-zinc-50 dark:bg-zinc-950/60 border-b border-zinc-200 dark:border-zinc-800 overflow-x-auto">
          <button
            type="button"
            onClick={() => navigateTo(null)}
            className="inline-flex items-center gap-1 px-1.5 py-1 rounded hover:bg-zinc-200/70 dark:hover:bg-zinc-800 font-medium shrink-0"
          >
            <Home className="w-3.5 h-3.5" /> Drive Saya
          </button>
          {breadcrumbs.map((b) => (
            <div key={b.id} className="inline-flex items-center gap-1 shrink-0">
              <ChevronRight className="w-3.5 h-3.5 text-zinc-400" />
              <button
                type="button"
                onClick={() => navigateTo(b.id)}
                className="px-1.5 py-1 rounded hover:bg-zinc-200/70 dark:hover:bg-zinc-800 font-medium truncate max-w-28"
              >
                {b.name}
              </button>
            </div>
          ))}
        </div>

        {/* Folder List */}
        <div className="h-[min(16rem,40dvh)] overflow-y-auto p-2">
          {loading ? (
            <div className="py-12 text-center text-xs text-zinc-500">Memuat folder...</div>
          ) : error ? (
            <div className="py-12 text-center text-xs">
              <p>{error}</p>
              <button type="button" onClick={refresh} className="mt-2 underline">Coba lagi</button>
            </div>
          ) : folders.length === 0 ? (
            <div className="py-12 text-center text-xs text-zinc-500">Tidak ada subfolder di lokasi ini.</div>
          ) : (
            <ul className="space-y-1">
              {folders.map((f) => {
                const disabled = excludedIds.has(f.id);
                return (
                  <li key={f.id}>
                    <button
                      type="button"
                      disabled={disabled}
                      onClick={() => navigateTo(f.id)}
                      className="w-full flex items-center justify-between px-3 py-2 rounded-lg text-sm hover:bg-zinc-100 dark:hover:bg-zinc-800 disabled:opacity-40 disabled:pointer-events-none text-left"
                    >
                      <span className="flex items-center gap-2.5 truncate">
                        <Folder className="w-4 h-4 text-sky-600 dark:text-sky-400 shrink-0" />
                        <span className="truncate">{f.name}</span>
                      </span>
                      <ChevronRight className="w-4 h-4 text-zinc-400 shrink-0" />
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
        </div>
        {!loading && !error && totalPages > 1 && (
          <div className="py-2"><PageNavigation page={page} totalPages={totalPages} onChange={setPage} /></div>
        )}

        {/* Optional inline new folder */}
        {creatingFolder && (
          <form onSubmit={e => { e.preventDefault(); void handleCreateSubfolder(); }} className="px-4 py-2.5 border-t border-zinc-200 dark:border-zinc-800 flex items-center gap-2">
            <input
              type="text"
              value={newFolderName}
              onChange={(e) => setNewFolderName(e.target.value)}
              placeholder="Nama folder baru..."
              aria-label="Nama folder baru"
              autoFocus
              className="min-w-0 flex-1 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-2.5 py-1.5 text-xs"
            />
            <button
              type="submit"
              disabled={!newFolderName.trim()}
              className="px-3 py-1.5 rounded-lg bg-zinc-900 dark:bg-zinc-100 text-white dark:text-zinc-900 text-xs font-medium"
            >
              Buat
            </button>
          </form>
        )}

        {operationError && <p role="alert" className="px-4 py-2 text-sm text-rose-700 dark:text-rose-400">{operationError}</p>}
        <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 border-t border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/50">
          <button
            type="button"
            onClick={() => setCreatingFolder((v) => !v)}
            className="inline-flex items-center gap-1.5 text-xs font-medium text-sky-600 dark:text-sky-400 hover:underline"
          >
            <FolderPlus className="w-4 h-4" /> Folder Baru
          </button>
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={onClose}
              className="px-3 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs font-medium"
            >
              Batal
            </button>
            <button
              type="button"
              disabled={busy || loading || !!error || creatingFolder}
              onClick={() => void handleSubmit()}
              className="px-3.5 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-white text-xs font-medium"
            >
              {submitting ? 'Memproses...' : mode === 'move' ? 'Pindahkan ke Sini' : 'Salin ke Sini'}
            </button>
          </div>
        </div>
      </fieldset>
    </DriveDialog>
  );
}
