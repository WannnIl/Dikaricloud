import { CollectionHeading, CollectionEmpty } from '../components/layout/CollectionLayout';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { AlertCircle, CheckSquare, Grid2x2, List, RotateCcw, Square, Trash2, X } from 'lucide-react';
import { ApiRequestError, trashApi } from '../api/client';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { FileVisual, type FileVisualNode } from '../components/drive/FileVisual';
import { PreviewModal, type PreviewableItem } from '../components/preview/PreviewModal';
import { useAuth } from '../contexts/AuthContext';
import { useToast } from '../contexts/ToastContext';
import type { TrashItem } from '../types/api';
import { formatBytes, formatDateTime, formatShortDate } from '../utils/format';

type TrashAction = 'restore' | 'delete' | 'empty';
interface PendingAction {
  kind: TrashAction;
  items: TrashItem[];
}

function originalFolder(item: TrashItem) {
  const slash = item.origPath.lastIndexOf('/');
  return slash < 0 ? 'Drive Saya' : 'Drive Saya/' + item.origPath.slice(0, slash);
}

function trashAsVisualNode(it: TrashItem): FileVisualNode & PreviewableItem {
  return {
    id: it.id,
    name: it.name,
    type: it.type,
    sizeBytes: it.sizeBytes,
    mimeType: it.mimeType,
    extension: it.extension,
    hasThumbnail: Boolean(it.hasThumbnail),
    isSafeStream: Boolean(it.isSafeStream),
    isTextPreviewable: Boolean(it.isTextPreviewable),
    updatedAt: it.updatedAt || it.trashedAt,
    folderCover: it.folderCover,
  };
}

export function TrashPage() {
  const { refreshUser } = useAuth();
  const { showToast } = useToast();
  const [items, setItems] = useState<TrashItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadFailed, setLoadFailed] = useState(false);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [viewMode, setViewMode] = useState<'grid' | 'list'>(() =>
    localStorage.getItem('dikaricloud_trash_view') === 'list' ? 'list' : 'grid'
  );
  const [previewTarget, setPreviewTarget] = useState<TrashItem | null>(null);
  const [pending, setPending] = useState<PendingAction | null>(null);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const loadVersion = useRef(0);

  const loadTrash = useCallback(async () => {
    const version = ++loadVersion.current;
    setLoading(true);
    setLoadFailed(false);
    try {
      const list = await trashApi.list();
      if (version !== loadVersion.current) return;
      setItems(list);
      const currentIds = new Set(list.map((item) => item.id));
      setSelectedIds((previous) => new Set([...previous].filter((id) => currentIds.has(id))));
    } catch {
      if (version === loadVersion.current) setLoadFailed(true);
    } finally {
      if (version === loadVersion.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadTrash();
    return () => { loadVersion.current++; };
  }, [loadTrash]);

  const toggleSelect = (id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const confirmAction = async () => {
    if (!pending || inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    const restoring = pending.kind === 'restore';
    try {
      if (restoring) {
        // Restore parents first when both a folder and its independently trashed children are selected.
        const ordered = [...pending.items].sort((a, b) => a.origPath.split('/').length - b.origPath.split('/').length);
        const restored = await trashApi.restore(ordered.map((item) => item.id));
        showToast('success', restored.length === 1
          ? `Item dipulihkan ke Drive Saya/${restored[0].relPath}.`
          : `${restored.length} item dipulihkan ke Drive.`);
      } else {
        // Even when emptying, act only on the items covered by this confirmation.
        const result = await trashApi.deletePermanent(pending.items.map((item) => item.id));
        showToast('success', `${result.deletedCount} item dihapus permanen. Pemakaian akun berkurang ${formatBytes(result.freedBytes)}.`);
      }
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Permintaan gagal. Periksa kembali item yang masih ada di Sampah.');
    } finally {
      setPending(null);
      setBusy(false);
      inFlight.current = false;
      // Some items may have been processed before a later request failed.
      void loadTrash();
      if (!restoring) void refreshUser();
    }
  };

  const toggleViewMode = (mode: 'grid' | 'list') => {
    setViewMode(mode);
    localStorage.setItem('dikaricloud_trash_view', mode);
  };

  const trashFiles = useMemo(() => items.filter((it) => it.type === 'FILE'), [items]);
  const previewIdx = useMemo(
    () => (previewTarget ? trashFiles.findIndex((f) => f.id === previewTarget.id) : -1),
    [trashFiles, previewTarget]
  );

  const totalBytes = items.reduce((sum, item) => sum + item.sizeBytes, 0);
  const ready = !loading && !loadFailed;
  const allSelected = items.length > 0 && selectedIds.size === items.length;
  const selected = () => items.filter((item) => selectedIds.has(item.id));
  const single = pending?.items.length === 1 ? pending.items[0] : null;
  const target = single ? `“${single.name}”` : `${pending?.items.length ?? 0} item`;
  const restoring = pending?.kind === 'restore';

  return (
    <div className="workspace-page">
      <CollectionHeading title="Sampah" details={ready && items.length > 0 ? `${items.length} item · ${formatBytes(totalBytes)}` : undefined}>
        {ready && items.length > 0 && (
          <div className="flex flex-wrap items-center gap-2">
            {viewMode === 'grid' && (
              <button
                type="button"
                onClick={() => setSelectedIds(allSelected ? new Set() : new Set(items.map((it) => it.id)))}
                className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-[var(--rule)] bg-[var(--surface)] px-3 text-xs font-medium text-[var(--ink)] hover:bg-[var(--bg-subtle)]"
              >
                {allSelected ? <CheckSquare className="size-4 text-[var(--accent-text)]" /> : <Square className="size-4 text-[var(--muted)]" />}
                <span>{allSelected ? 'Batal pilih semua' : 'Pilih semua'}</span>
              </button>
            )}
            <div className="inline-flex h-9 items-center rounded-lg border border-[var(--rule)] bg-[var(--surface)] p-0.5">
              <button
                type="button"
                onClick={() => toggleViewMode('grid')}
                aria-label="Tampilan kisi"
                aria-pressed={viewMode === 'grid'}
                className={`inline-grid size-8 place-items-center rounded-md ${
                  viewMode === 'grid' ? 'action-primary' : 'text-[var(--muted)] hover:text-[var(--ink)]'
                }`}
              >
                <Grid2x2 className="w-4 h-4" />
              </button>
              <button
                type="button"
                onClick={() => toggleViewMode('list')}
                aria-label="Tampilan daftar"
                aria-pressed={viewMode === 'list'}
                className={`inline-grid size-8 place-items-center rounded-md ${
                  viewMode === 'list' ? 'action-primary' : 'text-[var(--muted)] hover:text-[var(--ink)]'
                }`}
              >
                <List className="w-4 h-4" />
              </button>
            </div>
            <button type="button" onClick={() => setPending({ kind: 'empty', items })}
              className="inline-flex h-9 items-center gap-2 rounded-lg border border-[var(--danger-border)] bg-[var(--danger-bg)] px-3 text-xs font-medium text-[var(--danger)] hover:opacity-90">
              <Trash2 className="size-4" /> Kosongkan Sampah
            </button>
          </div>
        )}
      </CollectionHeading>

      {ready && selectedIds.size > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--accent-border)] bg-[var(--accent-wash)] px-3 py-2 text-sm">
          <div className="flex items-center gap-2">
            <button type="button" onClick={() => setSelectedIds(new Set())} aria-label="Batalkan pilihan"
              className="rounded-lg p-2 hover:bg-[var(--bg-hover)]"><X className="size-4" /></button>
            <span className="font-semibold">{selectedIds.size} dipilih</span>
          </div>
          <div className="flex flex-wrap gap-2">
            <button type="button" onClick={() => setPending({ kind: 'restore', items: selected() })}
              className="inline-flex items-center gap-1.5 rounded-lg action-primary px-3 py-2 text-xs font-medium">
              <RotateCcw className="size-4" /> Pulihkan
            </button>
            <button type="button" onClick={() => setPending({ kind: 'delete', items: selected() })}
              className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--danger-border)] bg-[var(--surface)] px-3 py-2 text-xs font-medium text-[var(--danger)] hover:bg-[var(--danger-bg)]">
              <Trash2 className="size-4" /> Hapus permanen
            </button>
          </div>
        </div>
      )}

      {loading ? (
        <div role="status" className="space-y-2">
          <span className="sr-only">Memuat isi Sampah…</span>
          {Array.from({ length: 4 }, (_, i) => <div key={i} className="h-14 rounded-lg bg-[var(--bg-subtle)] motion-safe:animate-pulse" />)}
        </div>
      ) : loadFailed ? (
        <div role="alert" className="rounded-xl border border-[var(--danger-border)] bg-[var(--danger-bg)] p-6 text-center text-[var(--danger)]">
          <AlertCircle className="mx-auto mb-2 size-6" />
          <p className="text-sm">Isi Sampah gagal dimuat.</p>
          <button type="button" onClick={() => void loadTrash()} className="mt-3 rounded-lg border border-[var(--danger-border)] px-3 py-2 text-sm font-semibold hover:bg-[var(--surface)]">Coba lagi</button>
        </div>
      ) : items.length === 0 ? (
        <CollectionEmpty icon={<Trash2 className="size-6" />} title="Sampah kosong">
          File dan folder yang Anda hapus dari Drive akan muncul di sini.
        </CollectionEmpty>
      ) : viewMode === 'grid' ? (
        <div className="drive-grid">
          {items.map((it) => {
            const isSelected = selectedIds.has(it.id);
            const vis = trashAsVisualNode(it);
            return (
              <div
                key={it.id}
                className={`drive-tile group relative rounded-xl border transition-all overflow-hidden bg-[var(--surface)] ${
                  isSelected ? 'border-[var(--accent)] ring-2 ring-[var(--accent-wash)]' : 'border-[var(--rule)] hover:border-[var(--border-strong)]'
                }`}
              >
                <button
                  type="button"
                  onClick={() => toggleSelect(it.id)}
                  aria-label={`Pilih ${it.name}`}
                  aria-pressed={isSelected}
                  className={`drive-tile-checkbox absolute top-2 left-2 z-10 inline-grid size-9 place-items-center rounded-lg border transition-opacity ${
                    isSelected
                      ? 'opacity-100 bg-[var(--accent)] text-white border-[var(--accent)]'
                      : 'bg-[var(--surface)]/90 text-[var(--muted)] border-[var(--rule)]'
                  }`}
                >
                  {isSelected ? <CheckSquare className="w-4 h-4" /> : <Square className="w-4 h-4" />}
                </button>

                {it.type === 'FILE' ? (
                  <button
                    type="button"
                    onClick={() => setPreviewTarget(it)}
                    aria-label={`Pratinjau ${it.name}`}
                    className="drive-thumbnail h-28 w-full flex items-center justify-center overflow-hidden bg-[var(--paper)] border-b border-[var(--rule)]"
                  >
                    <FileVisual node={vis} thumbnails source={trashApi} large />
                  </button>
                ) : (
                  <div className="drive-thumbnail h-28 w-full flex items-center justify-center overflow-hidden bg-[var(--paper)] border-b border-[var(--rule)]">
                    <FileVisual node={vis} thumbnails source={trashApi} large />
                  </div>
                )}

                <div className="p-3 flex flex-col gap-1.5">
                  {it.type === 'FILE' ? (
                    <button
                      type="button"
                      onClick={() => setPreviewTarget(it)}
                      className="text-left text-sm font-semibold truncate hover:text-[var(--accent-text)]"
                      title={it.name}
                    >
                      {it.name}
                    </button>
                  ) : (
                    <div className="text-sm font-semibold truncate" title={it.name}>
                      {it.name}
                    </div>
                  )}
                  <div className="truncate text-[11px] text-[var(--muted)]" title={originalFolder(it)}>
                    {originalFolder(it)}
                  </div>
                  <div className="flex items-center justify-between text-[11px] tabular-nums text-[var(--muted)]">
                    <span>{it.type === 'FOLDER' ? 'Folder' : formatBytes(it.sizeBytes)}</span>
                    <span>{formatShortDate(it.trashedAt)}</span>
                  </div>

                  <div className="flex items-center justify-between gap-1 pt-1.5 border-t border-[var(--rule)]">
                    <button
                      type="button"
                      onClick={() => setPending({ kind: 'restore', items: [it] })}
                      className="inline-flex h-8 items-center gap-1 rounded-md px-2 text-xs font-medium text-[var(--accent-text)] hover:bg-[var(--accent-wash)]"
                    >
                      <RotateCcw className="size-3.5" /> Pulihkan
                    </button>
                    <button
                      type="button"
                      aria-label={`Hapus permanen ${it.name}`}
                      title="Hapus permanen"
                      onClick={() => setPending({ kind: 'delete', items: [it] })}
                      className="inline-grid size-8 place-items-center rounded-md text-[var(--danger)] hover:bg-[var(--danger-bg)]"
                    >
                      <Trash2 className="size-4" />
                    </button>
                  </div>
                </div>
              </div>
            );
          })}
        </div>
      ) : (
        <div className="overflow-x-auto border-y border-[var(--rule)]">
          <table className="w-full table-fixed text-left text-sm">
            <thead className="border-b border-[var(--rule)] bg-[var(--paper)] text-xs text-[var(--muted)]">
              <tr>
                <th className="w-10 text-center">
                  <input type="checkbox" aria-label="Pilih semua item Sampah" checked={allSelected}
                    ref={(input) => { if (input) input.indeterminate = selectedIds.size > 0 && !allSelected; }}
                    onChange={() => setSelectedIds(allSelected ? new Set() : new Set(items.map((it) => it.id)))}
                    className="size-4 align-middle" />
                </th>
                <th className="py-3 pr-2 font-semibold">Nama</th>
                <th className="hidden w-[22%] px-2 md:table-cell font-semibold">Folder asal</th>
                <th className="hidden w-24 px-2 sm:table-cell font-semibold">Ukuran</th>
                <th className="hidden w-40 px-2 lg:table-cell font-semibold">Dihapus</th>
                <th className="w-[6.25rem] px-3 text-right font-semibold sm:w-36">Aksi</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--rule)]">
              {items.map((it) => {
                const vis = trashAsVisualNode(it);
                return (
                  <tr key={it.id} className={selectedIds.has(it.id) ? 'bg-[var(--bg-selected)]' : 'hover:bg-[var(--paper)]'}>
                    <td className="text-center">
                      <input type="checkbox" aria-label={`Pilih ${it.name}`} checked={selectedIds.has(it.id)} onChange={() => toggleSelect(it.id)}
                        className="size-4 align-middle" />
                    </td>
                    <td className="py-2 pr-2">
                      {it.type === 'FILE' ? (
                        <button type="button" onClick={() => setPreviewTarget(it)} className="flex items-center gap-2.5 w-full text-left group">
                          <span className="hidden shrink-0 sm:inline-flex"><FileVisual node={vis} thumbnails source={trashApi} /></span>
                          <div className="min-w-0">
                            <div className="truncate font-semibold group-hover:text-[var(--accent-text)]" title={it.name}>{it.name}</div>
                            <div className="truncate text-xs text-[var(--muted)] md:hidden" title={originalFolder(it)}>{originalFolder(it)}</div>
                          </div>
                        </button>
                      ) : (
                        <div className="flex items-center gap-2.5">
                          <span className="hidden shrink-0 sm:inline-flex"><FileVisual node={vis} thumbnails source={trashApi} /></span>
                          <div className="min-w-0">
                            <div className="truncate font-semibold" title={it.name}>{it.name}</div>
                            <div className="truncate text-xs text-[var(--muted)] md:hidden" title={originalFolder(it)}>{originalFolder(it)}</div>
                          </div>
                        </div>
                      )}
                    </td>
                    <td className="hidden truncate px-2 text-xs text-[var(--muted)] md:table-cell" title={originalFolder(it)}>{originalFolder(it)}</td>
                    <td className="hidden px-2 text-xs tabular-nums sm:table-cell">{formatBytes(it.sizeBytes)}</td>
                    <td className="hidden px-2 text-xs tabular-nums lg:table-cell">{formatDateTime(it.trashedAt)}</td>
                    <td className="pr-2 text-right">
                      <div className="inline-flex gap-0.5">
                        <button type="button" aria-label={`Pulihkan ${it.name}`} title="Pulihkan" onClick={() => setPending({ kind: 'restore', items: [it] })}
                          className="inline-flex h-11 min-w-11 items-center justify-center gap-1 rounded-md px-2 text-[var(--accent-text)] hover:bg-[var(--accent-wash)]">
                          <RotateCcw className="size-4" /><span className="hidden text-xs sm:inline">Pulihkan</span>
                        </button>
                        <button type="button" aria-label={`Hapus permanen ${it.name}`} title="Hapus permanen" onClick={() => setPending({ kind: 'delete', items: [it] })}
                          className="inline-grid size-11 place-items-center rounded-md text-[var(--danger)] hover:bg-[var(--danger-bg)]">
                          <Trash2 className="size-4" />
                        </button>
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}

      <PreviewModal
        item={previewTarget ? trashAsVisualNode(previewTarget) : null}
        streamUrl={previewTarget ? trashApi.streamUrl(previewTarget.id) : ''}
        loadTextPreview={() =>
          previewTarget ? trashApi.fetchPreviewText(previewTarget.id) : Promise.resolve({ text: '', truncated: false })
        }
        onClose={() => setPreviewTarget(null)}
        onPrev={previewIdx > 0 ? () => setPreviewTarget(trashFiles[previewIdx - 1]) : undefined}
        onNext={previewIdx >= 0 && previewIdx < trashFiles.length - 1 ? () => setPreviewTarget(trashFiles[previewIdx + 1]) : undefined}
      />

      {pending && (
        <ConfirmDialog
          title={restoring ? 'Pulihkan ke Drive?' : pending.kind === 'empty' ? 'Kosongkan Sampah?' : 'Hapus permanen?'}
          description={<>{restoring
            ? <>{target} akan dikembalikan ke {single ? originalFolder(single) : 'folder asal masing-masing'}.{(!single || single.origParentId) && ' Jika folder asal sudah tidak tersedia, item akan muncul di Drive Saya.'}</>
            : <>{target}{single && ` dari ${originalFolder(single)}`} akan dihapus permanen{pending.items.some((it) => it.type === 'FOLDER') ? ', termasuk isi folder' : ''}. Setelah dihapus, item tidak dapat dipulihkan.</>}
            {pending.items.length > 1 && <ul aria-label="Item yang dipilih" className="mt-3 max-h-32 overflow-auto rounded-md border border-zinc-200 px-3 py-1 dark:border-zinc-700">
              {pending.items.slice(0, 8).map(it => <li key={it.id} className="break-words py-1.5 text-xs">{it.origPath || it.name}</li>)}
              {pending.items.length > 8 && <li className="py-1.5 text-xs font-semibold">Dan {pending.items.length - 8} item lainnya</li>}
            </ul>}
          </>}
          confirmLabel={restoring ? 'Pulihkan' : 'Hapus permanen'}
          danger={!restoring}
          busy={busy}
          onCancel={() => { if (!inFlight.current) setPending(null); }}
          onConfirm={() => void confirmAction()}
        />
      )}
    </div>
  );
}
