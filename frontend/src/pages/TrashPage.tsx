import { useLanguage } from '../i18n';
import { CollectionHeading, CollectionEmpty } from '../components/layout/CollectionLayout';
import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent as ReactMouseEvent } from 'react';
import { AlertCircle, CheckSquare, Grid2x2, List, RotateCcw, Square, Trash2 } from 'lucide-react';
import { ApiRequestError, trashApi } from '../api/client';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { ItemActionsDialog } from '../components/drive/ItemActionsDialog';
import { SelectionToolbar } from '../components/drive/SelectionToolbar';
import { useBoxSelection } from '../components/drive/useBoxSelection';
import { FileVisual, type FileVisualNode } from '../components/drive/FileVisual';
import { PreviewModal, type PreviewableItem } from '../components/preview/PreviewModal';
import { useAuth } from '../contexts/AuthContext';
import { useToast } from '../contexts/ToastContext';
import { useItemSelection } from '../components/drive/useItemSelection';
import type { SelectionMode } from '../utils/itemSelection';
import { itemActivation, itemSelectionMode, itemSurface } from '../utils/itemActivation';
import type { TrashItem } from '../types/api';
import { formatBytes, formatDateTime, formatShortDate } from '../utils/format';

type TrashAction = 'restore' | 'delete' | 'empty';
interface PendingAction {
  kind: TrashAction;
  items: TrashItem[];
}

function originalFolder(item: TrashItem, t: (id: string, en: string) => string) {
  const slash = item.origPath.lastIndexOf('/');
  return slash < 0 ? t('Drive Saya', "My Drive") : t('Drive Saya/', "My Drive/") + item.origPath.slice(0, slash);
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
  const { t } = useLanguage();
  const { refreshUser } = useAuth();
  const { showToast } = useToast();
  const [items, setItems] = useState<TrashItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadFailed, setLoadFailed] = useState(false);
  const { selectedIds, selectItem, replaceSelection, selectAll, allSelected, toggleSelectAll, clearSelection, clearOnBackground } = useItemSelection(items);
  const [viewMode, setViewMode] = useState<'grid' | 'list'>(() =>
    localStorage.getItem('dikaricloud_trash_view') === 'list' ? 'list' : 'grid'
  );
  const [previewTarget, setPreviewTarget] = useState<TrashItem | null>(null);
  const [pending, setPending] = useState<PendingAction | null>(null);
  const [busy, setBusy] = useState(false);
  const [contextMenu, setContextMenu] = useState<{ anchorRect: DOMRect; items: TrashItem[] } | null>(null);
  const { box, cancel: cancelBoxSelection, handlers: boxSelectionHandlers } = useBoxSelection(
    !loading && !loadFailed && !pending && !contextMenu && !previewTarget && items.length > 0,
    viewMode,
    selectedIds,
    replaceSelection,
  );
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

  useEffect(() => {
    if (loading || loadFailed || pending || previewTarget || contextMenu) return;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || document.querySelector('dialog[open], [aria-modal="true"]')) return;
      if (event.key === 'Escape' && cancelBoxSelection()) {
        clearSelection();
        return;
      }
      const target = event.target;
      if (target instanceof HTMLElement && (target.isContentEditable || target.closest('input:not([type=checkbox]), textarea, select'))) return;
      if ((event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey && event.key.toLowerCase() === 'a') {
        event.preventDefault();
        selectAll();
      } else if (event.key === 'Escape') {
        clearSelection();
      }
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [cancelBoxSelection, clearSelection, contextMenu, loadFailed, loading, pending, previewTarget, selectAll]);

  const handleContextMenu = (event: ReactMouseEvent<HTMLDivElement>) => {
    const target = event.target;
    if (!(target instanceof Element) || !event.currentTarget.contains(target) || busy || pending || previewTarget) return;
    const card = target.closest<HTMLElement>('[data-box-select-id]');
    if (!card) return;
    const id = card.dataset.boxSelectId;
    const item = items.find(entry => entry.id === id);
    if (!item) return;
    event.preventDefault();
    const picked = selectedIds.has(item.id) ? items.filter(entry => selectedIds.has(entry.id)) : [item];
    const anchorRect = new DOMRect(event.clientX, event.clientY, 0, 0);
    if (!selectedIds.has(item.id)) selectItem(item.id, 'single');
    setContextMenu({ anchorRect, items: picked });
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
          ? t(`Item dipulihkan ke Drive Saya/${restored[0].relPath}.`, `Restored the item to My Drive/${restored[0].relPath}.`)
          : t(`${restored.length} item dipulihkan ke Drive.`, `Restored ${restored.length} items to Drive.`));
      } else {
        // Even when emptying, act only on the items covered by this confirmation.
        const result = await trashApi.deletePermanent(pending.items.map((item) => item.id));
        showToast('success', t(`${result.deletedCount} item dihapus permanen. Pemakaian akun berkurang ${formatBytes(result.freedBytes)}.`, `Permanently deleted ${result.deletedCount} items and freed ${formatBytes(result.freedBytes)} of account storage.`));
      }
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : t('Permintaan gagal. Periksa kembali item yang masih ada di Sampah.', "The request failed. Check which items are still in Trash."));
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
  const selected = () => items.filter((item) => selectedIds.has(item.id));
  const single = pending?.items.length === 1 ? pending.items[0] : null;
  const target = single ? `“${single.name}”` : t(`${pending?.items.length ?? 0} item`, `${pending?.items.length ?? 0} items`);
  const restoring = pending?.kind === 'restore';

  return (
    <div className="workspace-page" {...boxSelectionHandlers} onClick={clearOnBackground} onContextMenu={handleContextMenu}>
      {box && <div className="drive-selection-box" style={box} aria-hidden="true" />}
      <CollectionHeading title={t("Sampah", "Trash")} details={ready && items.length > 0 ? t(`${items.length} item · ${formatBytes(totalBytes)}`, `${items.length} items · ${formatBytes(totalBytes)}`) : undefined}>
        {ready && items.length > 0 && (
          <div className="selection-slot">
            <div className="flex flex-wrap items-center gap-2" inert={selectedIds.size > 0}>
              {viewMode === 'grid' && (
                <button
                  type="button"
                  onClick={toggleSelectAll}
                  className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-[var(--rule)] bg-[var(--surface)] px-3 text-xs font-medium text-[var(--ink)] hover:bg-[var(--bg-subtle)]"
                >
                  {allSelected ? <CheckSquare className="size-4 text-[var(--accent-text)]" /> : <Square className="size-4 text-[var(--muted)]" />}
                  <span>{allSelected ? t('Batal pilih semua', "Deselect all") : t('Pilih semua', "Select all")}</span>
                </button>
              )}
              <div className="inline-flex h-9 items-center rounded-lg border border-[var(--rule)] bg-[var(--surface)] p-0.5">
                <button
                  type="button"
                  onClick={() => toggleViewMode('grid')}
                  aria-label={t("Tampilan kisi", "Grid view")}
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
                  aria-label={t("Tampilan daftar", "List view")}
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
                <Trash2 className="size-4" />{t(" Kosongkan Sampah", " Empty Trash")}
              </button>
            </div>
            <div inert={selectedIds.size === 0}>
              <SelectionToolbar count={selectedIds.size} onClear={clearSelection}
                selectAll={viewMode === 'grid' && <button type="button" className="selection-clear"
                  onClick={toggleSelectAll}
                  aria-label={allSelected ? t("Batal pilih semua", "Deselect all") : t("Pilih semua", "Select all")}
                  aria-pressed={allSelected}>
                  {allSelected ? <CheckSquare aria-hidden className="size-4" /> : <Square aria-hidden className="size-4" />}
                </button>}>
                <button type="button" onClick={() => setPending({ kind: 'restore', items: selected() })}
                  className="selection-action selection-restore">
                  <RotateCcw aria-hidden className="size-4" />{t("Pulihkan", "Restore")}
                </button>
                <button type="button" onClick={() => setPending({ kind: 'delete', items: selected() })}
                  className="selection-action selection-danger">
                  <Trash2 aria-hidden className="size-4" />{t("Hapus permanen", "Delete permanently")}
                </button>
              </SelectionToolbar>
            </div>
          </div>
        )}
      </CollectionHeading>

      {loading ? (
        <div role="status" className="space-y-2">
          <span className="sr-only">{t("Memuat isi Sampah…", "Loading Trash…")}</span>
          {Array.from({ length: 4 }, (_, i) => <div key={i} className="h-14 rounded-lg bg-[var(--bg-subtle)] motion-safe:animate-pulse" />)}
        </div>
      ) : loadFailed ? (
        <div role="alert" className="rounded-xl border border-[var(--danger-border)] bg-[var(--danger-bg)] p-6 text-center text-[var(--danger)]">
          <AlertCircle className="mx-auto mb-2 size-6" />
          <p className="text-sm">{t("Isi Sampah gagal dimuat.", "Could not load Trash.")}</p>
          <button type="button" onClick={() => void loadTrash()} className="mt-3 rounded-lg border border-[var(--danger-border)] px-3 py-2 text-sm font-semibold hover:bg-[var(--surface)]">{t("Coba lagi", "Try again")}</button>
        </div>
      ) : items.length === 0 ? (
        <CollectionEmpty icon={<Trash2 className="size-6" />} title={t("Sampah kosong", "Trash is empty")}>
          {t("File dan folder yang Anda hapus dari Drive akan muncul di sini.", "Files and folders you remove from Drive appear here.")}
        </CollectionEmpty>
      ) : viewMode === 'grid' ? (
        <div className="drive-grid" data-selection-background>
          {items.map((it) => {
            const isSelected = selectedIds.has(it.id);
            const vis = trashAsVisualNode(it);
            const select = (mode: SelectionMode) => selectItem(it.id, mode);
            const open = it.type === 'FILE' ? () => setPreviewTarget(it) : undefined;
            return (
              <div
                key={it.id}
                data-box-select-id={it.id}
                {...itemSurface(select, open)}
                className={`drive-tile group relative rounded-xl border transition-all overflow-hidden bg-[var(--surface)] ${
                  isSelected ? 'border-[var(--accent)] ring-2 ring-[var(--accent-wash)]' : 'border-[var(--rule)] hover:border-[var(--border-strong)]'
                }`}
              >
                <button
                  type="button"
                  onClick={(event) => select(itemSelectionMode(event, 'toggle'))}
                  aria-label={t(`Pilih ${it.name}`, `Select ${it.name}`)}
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
                    {...itemActivation(select, open)}
                    aria-label={t(`Pratinjau ${it.name}`, `Preview ${it.name}`)}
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
                      {...itemActivation(select, open)}
                      className="text-left text-sm font-semibold truncate"
                      title={it.name}
                    >
                      {it.name}
                    </button>
                  ) : (
                    <div className="text-sm font-semibold truncate" title={it.name}>
                      {it.name}
                    </div>
                  )}
                  <div className="truncate text-[11px] text-[var(--muted)]" title={originalFolder(it, t)}>
                    {originalFolder(it, t)}
                  </div>
                  <div className="flex items-center justify-between text-[11px] tabular-nums text-[var(--muted)]">
                    <span>{it.type === 'FOLDER' ? 'Folder' : formatBytes(it.sizeBytes)}</span>
                    <span>{formatShortDate(it.trashedAt)}</span>
                  </div>

                  <div className="flex items-center justify-between gap-1 pt-1.5 border-t border-[var(--rule)]">
                    <button
                      type="button"
                      onClick={() => setPending({ kind: 'restore', items: [it] })}
                      className="selection-action selection-restore"
                    >
                      <RotateCcw className="size-3.5" />{t(" Pulihkan", " Restore")}
                    </button>
                  </div>
                </div>
              </div>
            );
          })}
        </div>
      ) : (
        <div className="file-catalog overflow-x-auto border-y border-[var(--rule)]" data-selection-background>
          <table className="data-table trash-table w-full table-fixed text-left text-sm">
            <thead className="border-b border-[var(--rule)] bg-[var(--paper)] text-xs text-[var(--muted)]">
              <tr>
                <th scope="col" className="w-10 text-center">
                  <input type="checkbox" aria-label={t("Pilih semua item Sampah", "Select all items in Trash")} checked={allSelected}
                    ref={(input) => { if (input) input.indeterminate = selectedIds.size > 0 && !allSelected; }}
                    onChange={toggleSelectAll}
                    className="size-4 align-middle" />
                </th>
                <th scope="col" className="py-3 pr-2 font-semibold"><span className="table-name-label-with-optional-icon">{t("Nama", "Name")}</span></th>
                <th scope="col" className="hidden table-origin-cell md:table-cell font-semibold">{t("Folder asal", "Original folder")}</th>
                <th scope="col" className="table-metric table-size-cell hidden sm:table-cell font-semibold">{t("Ukuran", "Size")}</th>
                <th scope="col" className="hidden table-date-cell lg:table-cell font-semibold">{t("Dihapus", "Deleted")}</th>
                <th scope="col" className="w-24 table-action-cell font-semibold sm:w-32">{t("Aksi", "Actions")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--rule)]">
              {items.map((it) => {
                const vis = trashAsVisualNode(it);
                const select = (mode: SelectionMode) => selectItem(it.id, mode);
                const open = it.type === 'FILE' ? () => setPreviewTarget(it) : undefined;
                return (
                  <tr key={it.id} data-box-select-id={it.id} {...itemSurface(select, open)} className={selectedIds.has(it.id) ? 'bg-[var(--bg-selected)]' : 'hover:bg-[var(--paper)]'}>
                    <td className="text-center">
                      <input type="checkbox" aria-label={t(`Pilih ${it.name}`, `Select ${it.name}`)} checked={selectedIds.has(it.id)} onChange={(event) => select(itemSelectionMode(event.nativeEvent as MouseEvent, 'toggle'))}
                        className="size-4 align-middle" />
                    </td>
                    <td className="py-2 pr-2">
                      {it.type === 'FILE' ? (
                        <button type="button" {...itemActivation(select, open)} className="flex items-center gap-2.5 w-full text-left">
                          <span className="table-name-icon hidden sm:inline-grid"><FileVisual node={vis} thumbnails source={trashApi} /></span>
                          <div className="min-w-0">
                            <div className="truncate font-semibold" title={it.name}>{it.name}</div>
                            <div className="file-row-meta truncate md:hidden" title={originalFolder(it, t)}>{originalFolder(it, t)}</div>
                            <div className="file-row-meta lg:hidden">{formatShortDate(it.trashedAt)}</div>
                          </div>
                        </button>
                      ) : (
                        <div className="flex items-center gap-2.5">
                          <span className="table-name-icon hidden sm:inline-grid"><FileVisual node={vis} thumbnails source={trashApi} /></span>
                          <div className="min-w-0">
                            <div className="truncate font-semibold" title={it.name}>{it.name}</div>
                            <div className="file-row-meta truncate md:hidden" title={originalFolder(it, t)}>{originalFolder(it, t)}</div>
                            <div className="file-row-meta lg:hidden">{formatShortDate(it.trashedAt)}</div>
                          </div>
                        </div>
                      )}
                    </td>
                    <td className="hidden truncate table-origin-cell text-xs text-[var(--muted)] md:table-cell" title={originalFolder(it, t)}>{originalFolder(it, t)}</td>
                    <td className="table-metric table-size-cell hidden text-xs tabular-nums sm:table-cell">{formatBytes(it.sizeBytes)}</td>
                    <td className="hidden table-date-cell text-xs tabular-nums lg:table-cell">{formatDateTime(it.trashedAt)}</td>
                    <td className="table-action-cell">
                      <div className="inline-flex gap-0.5">
                        <button type="button" aria-label={t(`Pulihkan ${it.name}`, `Restore ${it.name}`)} title={t("Pulihkan", "Restore")} onClick={() => setPending({ kind: 'restore', items: [it] })}
                          className="selection-action selection-restore ml-auto">
                          <RotateCcw className="size-4" /><span className="hidden text-xs sm:inline">{t("Pulihkan", "Restore")}</span>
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

      {contextMenu && (
        <ItemActionsDialog
          ariaLabel={t("Tindakan Sampah", "Trash actions")}
          anchorRect={contextMenu.anchorRect}
          atPointer
          onClose={() => setContextMenu(null)}
          actions={[
            { label: t("Pulihkan", "Restore"), onSelect: () => setPending({ kind: 'restore', items: contextMenu.items }) },
            { label: t("Hapus permanen", "Delete permanently"), onSelect: () => setPending({ kind: 'delete', items: contextMenu.items }), danger: true },
          ]}
        />
      )}

      {pending && (
        <ConfirmDialog
          title={restoring ? t('Pulihkan ke Drive?', "Restore to Drive?") : pending.kind === 'empty' ? t('Kosongkan Sampah?', "Empty Trash?") : t('Hapus permanen?', "Permanently delete?")}
          description={<>{restoring
            ? <>{target}{t(" akan dikembalikan ke ", " will be restored to ")}{single ? originalFolder(single, t) : t('folder asal masing-masing', "their original folders")}.{(!single || single.origParentId) && t(' Jika folder asal sudah tidak tersedia, item akan muncul di Drive Saya.', " If the original folder no longer exists, the item will appear in My Drive.")}</>
            : <>{target}{single && t(` dari ${originalFolder(single, t)}`, ` from ${originalFolder(single, t)}`)}{t(" akan dihapus permanen", " will be permanently deleted")}{pending.items.some((it) => it.type === 'FOLDER') ? t(', termasuk isi folder', ", including folder contents") : ''}{t(". Setelah dihapus, item tidak dapat dipulihkan.", ". Deleted items cannot be recovered.")}</>}
            {pending.items.length > 1 && <ul aria-label={t("Item yang dipilih", "Selected items")} className="mt-3 max-h-32 overflow-auto rounded-md border border-zinc-200 px-3 py-1 dark:border-zinc-700">
              {pending.items.slice(0, 8).map(it => <li key={it.id} className="break-words py-1.5 text-xs">{it.origPath || it.name}</li>)}
              {pending.items.length > 8 && <li className="py-1.5 text-xs font-semibold">{t("Dan ", "And ")}{pending.items.length - 8}{t(" item lainnya", " more items")}</li>}
            </ul>}
          </>}
          confirmLabel={restoring ? t('Pulihkan', "Restore") : t('Hapus permanen', "Delete permanently")}
          danger={!restoring}
          busy={busy}
          onCancel={() => { if (!inFlight.current) setPending(null); }}
          onConfirm={() => void confirmAction()}
        />
      )}
    </div>
  );
}
