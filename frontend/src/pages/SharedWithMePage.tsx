import { useLanguage } from '../i18n';
import { CollectionHeading, CollectionEmpty } from '../components/layout/CollectionLayout';
import { useCallback, useContext, useEffect, useMemo, useRef, useState, type DragEvent, type FormEvent, type MouseEvent, type ReactNode } from 'react';
import { useSearchParams } from 'react-router-dom';
import {
  CheckSquare,
  ChevronRight,
  Copy,
  Download,
  FilePlus2,
  FolderPlus,
  Grid2x2,
  List,
  Plus,
  Square,
  Upload,
  Users,
} from 'lucide-react';
import { ApiRequestError, remainingSharedCopyItems, sharedWithMeApi, type SharedCopyItem } from '../api/client';
import { DriveCommandMenu } from '../components/drive/DriveCommandMenu';
import { DriveDialog } from '../components/drive/DriveDialog';
import { FolderPickerModal } from '../components/drive/FolderPickerModal';
import { SelectionToolbar } from '../components/drive/SelectionToolbar';
import { TransferConflictDialog } from '../components/drive/TransferConflictDialog';
import { useTransferConflicts } from '../components/drive/useTransferConflicts';
import { ItemActionsDialog } from '../components/drive/ItemActionsDialog';
import { WorkspaceDriveClipboard } from '../components/layout/AppShell';
import { FileVisual, type FileVisualSource } from '../components/drive/FileVisual';
import { PreviewModal } from '../components/preview/PreviewModal';
import { useAuth } from '../contexts/AuthContext';
import { useToast } from '../contexts/ToastContext';
import type { DriveNode, SharedWithMeBrowseResult, SharedWithMeItem } from '../types/api';
import { useBoxSelection } from '../components/drive/useBoxSelection';
import { useItemSelection } from '../components/drive/useItemSelection';
import { itemActivation, itemSelectionMode, itemSurface, type SelectItem } from '../utils/itemActivation';
import { formatBytes, formatShortDate, getSharedOpenLabel, sharedOpenLabel } from '../utils/format';

function sharedVisualSource(shareId: string): FileVisualSource {
  return {
    thumbnailUrl: (id, updatedAt) => sharedWithMeApi.thumbnailUrl(shareId, id, updatedAt),
    streamUrl: (id) => sharedWithMeApi.streamUrl(shareId, id),
    fetchPreviewText: (id, options) => sharedWithMeApi.fetchPreviewText(shareId, id, options),
  };
}

function SharedSelectionButton({ name, selected, onSelect, grid }: {
  name: string;
  selected: boolean;
  onSelect: SelectItem;
  grid?: boolean;
}) {
  const { t } = useLanguage();
  const layout = grid ? 'absolute start-1.5 top-1.5 z-10 bg-[var(--surface)]/90' : 'shrink-0';
  const visibility = grid && !selected ? 'drive-tile-checkbox' : '';
  return (
    <button type="button" className={["selection-clear", layout, visibility].join(" ")}
      aria-label={t("Pilih ", "Select ") + name} aria-pressed={selected}
      onClick={event => onSelect(itemSelectionMode(event, 'toggle'))}>
      {selected ? <CheckSquare aria-hidden="true" className="size-4" /> : <Square aria-hidden="true" className="size-4" />}
    </button>
  );
}

function SharedItemOpener({
  node, className, labelClassName, onSelect, onOpen, children,
}: {
  node: DriveNode;
  className: string;
  labelClassName?: string;
  onSelect: SelectItem;
  onOpen: () => void;
  children: ReactNode;
}) {
  const action = getSharedOpenLabel(node);
  const { t } = useLanguage();
  const label = action === 'Buka' ? t('Buka', 'Open')
    : action === 'Putar' ? t('Putar', 'Play')
    : action === 'Lihat' ? t('Lihat', 'View')
    : action === 'Baca' ? t('Baca', 'Read') : null;
  return (
    <button type="button" className={className}
      aria-label={label ? label + ' ' + node.name : node.name} {...itemActivation(onSelect, label ? onOpen : undefined)}>
      {children}
      {label && labelClassName && <span className={labelClassName}>{label}</span>}
    </button>
  );
}

export function SharedWithMePage() {
  const [params] = useSearchParams();
  return <SharedFolderView key={JSON.stringify([params.get('share'), params.get('folder')])} />;
}

function SharedFolderView() {
  const { t } = useLanguage();
  const [searchParams, setSearchParams] = useSearchParams();
  const activeShareId = searchParams.get('share') || null;
  const activeFolderId = searchParams.get('folder') || null;

  const { refreshUser } = useAuth();
  const { showToast } = useToast();
  const setClipboard = useContext(WorkspaceDriveClipboard)?.[1];

  const [rootItems, setRootItems] = useState<SharedWithMeItem[]>([]);
  const [browseData, setBrowseData] = useState<SharedWithMeBrowseResult | null>(null);
  const [viewMode, setViewMode] = useState<'grid' | 'list'>(() =>
    localStorage.getItem('dikaricloud_shared_view') === 'list' ? 'list' : 'grid'
  );
  const sharedRoots = useMemo(() => rootItems.map(item => ({ id: item.shareId })), [rootItems]);
  const visibleItems = activeShareId ? browseData?.items : sharedRoots;
  const { selectedIds, selectItem, replaceSelection, selectAll, allSelected, toggleSelectAll, clearSelection, clearOnBackground } = useItemSelection(visibleItems);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const { box, cancel, handlers: boxHandlers } = useBoxSelection(
    !loading && !loadError && Boolean(visibleItems?.length), viewMode, selectedIds, replaceSelection,
  );
  const [contextMenu, setContextMenu] = useState<{ id: string; anchorRect: DOMRect } | null>(null);
  const [capabilities, setCapabilities] = useState<Awaited<ReturnType<typeof sharedWithMeApi.capabilities>>>(null);
  const canCopy = capabilities?.copy;
  const [copyTargets, setCopyTargets] = useState<SharedCopyItem[] | null>(null);
  const { conflicts, chooseConflict, requestTransfer } = useTransferConflicts();

  useEffect(() => {
    const controller = new AbortController();
    void sharedWithMeApi.capabilities(controller.signal).then(available => {
      if (!controller.signal.aborted) setCapabilities(available);
    }).catch(() => { /* Listing and downloading remain usable during a failed availability check. */ });
    return () => controller.abort();
  }, []);

  const [previewTarget, setPreviewTarget] = useState<{
    shareId: string;
    permission: 'VIEWER' | 'EDITOR';
    node: DriveNode;
  } | null>(null);

  const [createFolderOpen, setCreateFolderOpen] = useState(false);
  const [newFolderName, setNewFolderName] = useState('');
  const [createFileOpen, setCreateFileOpen] = useState(false);
  const [newFileName, setNewFileName] = useState('catatan-bersama.md');
  const [newFileContent, setNewFileContent] = useState('');
  const [uploadProgress, setUploadProgress] = useState<{ completed: number; total: number } | null>(null);

  const fileInputRef = useRef<HTMLInputElement>(null);
  const uploadingRef = useRef(false);

  const loadRoot = useCallback(async () => {
    setLoading(true);
    setLoadError('');
    try {
      const list = await sharedWithMeApi.list();
      setRootItems(list);
    } catch (err) {
      setLoadError(err instanceof ApiRequestError ? err.message : t('Gagal memuat item yang dibagikan kepada Anda.', "Could not load items shared with you."));
    } finally {
      setLoading(false);
    }
  }, []);

  const loadBrowse = useCallback(
    async (shareId: string, folderId: string | null) => {
      setLoading(true);
      setLoadError('');
      try {
        const res = await sharedWithMeApi.browse(shareId, folderId);
        setBrowseData(res);
      } catch (err) {
        setBrowseData(null);
        setLoadError(err instanceof ApiRequestError ? err.message : t('Gagal membuka folder bersama.', "Could not open the shared folder."));
      } finally {
        setLoading(false);
      }
    },
    []
  );

  useEffect(() => {
    if (activeShareId) {
      void loadBrowse(activeShareId, activeFolderId);
    } else {
      setBrowseData(null);
      void loadRoot();
    }
  }, [activeShareId, activeFolderId, loadBrowse, loadRoot]);

  const toggleViewMode = (mode: 'grid' | 'list') => {
    setViewMode(mode);
    localStorage.setItem('dikaricloud_shared_view', mode);
  };

  const rootFiles = useMemo(
    () => rootItems.filter((it) => it.node.type === 'FILE' && getSharedOpenLabel(it.node)),
    [rootItems]
  );
  const browseFiles = useMemo(
    () => (browseData?.items || []).filter((it) => it.type === 'FILE' && getSharedOpenLabel(it)),
    [browseData]
  );
  const activeFiles = activeShareId ? browseFiles : rootFiles.map((it) => it.node);
  const previewIdx = useMemo(
    () => (previewTarget ? activeFiles.findIndex((f) => f.id === previewTarget.node.id) : -1),
    [activeFiles, previewTarget]
  );

  const openNode = (shareId: string, permission: 'VIEWER' | 'EDITOR', node: DriveNode) => {
    if (node.type === 'FOLDER') setSearchParams({ share: shareId, folder: node.id });
    else setPreviewTarget({ shareId, permission, node });
  };

  const actionLabelClass = 'shrink-0 text-xs font-medium text-[var(--accent-text)]';

  const handleCreateSubfolder = async (e: FormEvent) => {
    e.preventDefault();
    if (!browseData || !newFolderName.trim()) return;
    try {
      await sharedWithMeApi.createFolder(browseData.shareId, browseData.currentFolder.id, newFolderName.trim());
      setCreateFolderOpen(false);
      setNewFolderName('');
      showToast('success', t('Subfolder bersama dibuat', "Created shared subfolder"));
      await loadBrowse(browseData.shareId, browseData.currentFolder.id);
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : t('Gagal membuat folder', "Could not create folder"));
    }
  };

  const handleCreateFile = async (e: FormEvent) => {
    e.preventDefault();
    if (!browseData || !newFileName.trim()) return;
    try {
      await sharedWithMeApi.createFile(
        browseData.shareId,
        browseData.currentFolder.id,
        newFileName.trim(),
        newFileContent
      );
      setCreateFileOpen(false);
      setNewFileName('catatan-bersama.md');
      setNewFileContent('');
      showToast('success', t('File bersama dibuat', "Created shared file"));
      await refreshUser();
      await loadBrowse(browseData.shareId, browseData.currentFolder.id);
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : t('Gagal membuat file', "Could not create file"));
    }
  };

  const handleUploadFiles = async (files: File[]) => {
    if (!files.length || browseData?.permission !== 'EDITOR' || uploadingRef.current) return;
    uploadingRef.current = true;
    let completed = 0;
    setUploadProgress({ completed, total: files.length });
    try {
      for (const f of files) {
        await sharedWithMeApi.uploadFile(browseData.shareId, browseData.currentFolder.id, f);
        completed++;
        setUploadProgress({ completed, total: files.length });
      }
      showToast('success', t(`${completed} file diunggah ke “${browseData.currentFolder.name}”.`, `Uploaded ${completed} files to “${browseData.currentFolder.name}”.`));
    } catch (err) {
      const reason = err instanceof ApiRequestError ? err.message : t('Koneksi terputus.', "Connection lost.");
      showToast('error', t(`${completed} dari ${files.length} file selesai. Unggahan berhenti pada “${files[completed].name}”. ${reason}`, `${completed} of ${files.length} files uploaded. Upload stopped at “${files[completed].name}”. ${reason}`));
    } finally {
      uploadingRef.current = false;
      setUploadProgress(null);
      if (completed > 0) {
        await Promise.all([refreshUser(), loadBrowse(browseData.shareId, browseData.currentFolder.id)]);
      }
    }
  };

  const handleFileDrop = (event: DragEvent<HTMLDivElement>) => {
    if (!event.dataTransfer.types.includes('Files')) return;
    event.preventDefault();
    if (browseData?.permission !== 'EDITOR' || uploadingRef.current) return;

    const entries = Array.from(event.dataTransfer.items).filter(item => item.kind === 'file');
    const folders = entries.filter(item => item.webkitGetAsEntry?.()?.isDirectory);
    if (folders.length) {
      showToast('info', t('Seret file untuk mengunggahnya ke folder bersama.', 'Drop files to upload them to the shared folder.'));
    }
    const files = entries.length
      ? entries.filter(item => !folders.includes(item)).map(item => item.getAsFile()).filter(file => file !== null)
      : Array.from(event.dataTransfer.files);
    void handleUploadFiles(files);
  };

  const handleContextMenu = (event: MouseEvent<HTMLDivElement>) => {
    if (!(event.target instanceof Element) || !event.currentTarget.contains(event.target)) return;
    const id = event.target.closest<HTMLElement>('[data-box-select-id]')?.dataset.boxSelectId;
    if (!id) return;

    event.preventDefault();
    if (!selectedIds.has(id)) selectItem(id, 'single');
    setContextMenu({ id, anchorRect: new DOMRect(event.clientX, event.clientY, 0, 0) });
  };

  const menuItem = contextMenu && (browseData
    ? browseData.items.find(item => item.id === contextMenu.id)
    : rootItems.find(item => item.shareId === contextMenu.id)?.node);
  const menuShare = contextMenu && (browseData ?? rootItems.find(item => item.shareId === contextMenu.id));
  const menuOpenLabel = menuItem ? getSharedOpenLabel(menuItem) : null;

  const sharedRefsFor = useCallback((ids: ReadonlySet<string>): SharedCopyItem[] => (
    browseData
      ? browseData.items.filter(item => ids.has(item.id)).map(item => ({ shareId: browseData.shareId, nodeId: item.id }))
      : rootItems.filter(item => ids.has(item.shareId)).map(item => ({ shareId: item.shareId, nodeId: item.node.id }))
  ), [browseData, rootItems]);

  const selectedRefs = useMemo(() => sharedRefsFor(selectedIds), [sharedRefsFor, selectedIds]);
  const multipleSelected = selectedRefs.length > 1;
  const showArchiveError = (frame: HTMLIFrameElement) => {
    const doc = frame.contentDocument;
    if (!doc || doc.URL === 'about:blank') return;
    const raw = doc.querySelector('pre')?.textContent;
    if (raw) {
      try {
        const { error } = JSON.parse(raw);
        if (typeof error?.code === 'string' && typeof error.message === 'string') {
          showToast('error', new ApiRequestError(400, error.code, error.message).message);
          return;
        }
      } catch { /* A proxy may return a different error page. */ }
    }
    showToast('error', t('ZIP gagal diunduh. Coba lagi.', 'Could not download the ZIP. Try again.'));
  };
  const selectedDownload = selectedRefs[0];
  const openCopyPicker = (ids: ReadonlySet<string>) => {
    const refs = sharedRefsFor(ids);
    if (refs.length) setCopyTargets(refs);
  };

  const copySelected = useCallback((ids: ReadonlySet<string>) => {
    if (!canCopy || !setClipboard) return;
    const refs = sharedRefsFor(ids);
    if (refs.length === 0) return;
    setClipboard({ mode: 'copy', ids: refs.map(ref => ref.nodeId), sharedItems: refs });
    showToast('info', t('Item disalin. Buka Drive Saya untuk menempel.', 'Items copied. Open My Drive to paste.'));
  }, [canCopy, sharedRefsFor, setClipboard, showToast, t]);

  const copyToDrive = async (parentId: string | null) => {
    if (!copyTargets) return false;
    let copied;
    try {
      copied = await requestTransfer(options => sharedWithMeApi.copy(copyTargets, parentId, options));
    } catch (error) {
      const remaining = remainingSharedCopyItems(copyTargets, error);
      if (remaining) {
        setCopyTargets(remaining);
        void refreshUser();
      }
      throw error;
    }
    if (copied) {
      showToast('success', t('Item disalin ke Drive Saya.', 'Items copied to My Drive.'));
      clearSelection();
      void refreshUser();
    }
    return copied;
  };

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      const target = event.target;
      if (event.defaultPrevented || contextMenu || document.querySelector('dialog[open], [aria-modal="true"]')
        || (target instanceof HTMLElement && (target.isContentEditable || target.closest('input, textarea, select')))) return;

      if (event.key === 'Escape') {
        if (cancel() || selectedIds.size) {
          event.preventDefault();
          clearSelection();
        }
        return;
      }
      if (loading || loadError || !visibleItems?.length || !(event.ctrlKey || event.metaKey)
        || event.altKey || event.shiftKey) return;
      const shortcut = event.key.toLowerCase();
      if (shortcut === 'a') {
        event.preventDefault();
        selectAll();
      } else if (shortcut === 'c' && canCopy && selectedIds.size && window.getSelection()?.isCollapsed !== false) {
        event.preventDefault();
        copySelected(selectedIds);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [canCopy, cancel, clearSelection, contextMenu, copySelected, loadError, loading, selectAll, selectedIds, visibleItems?.length]);

  const viewSwitch = (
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
  );

  return (
    <div className="workspace-page" {...boxHandlers} onClick={clearOnBackground} onContextMenu={handleContextMenu}
      onDragStart={event => {
        if (event.target instanceof Element && event.target.closest('[data-box-select-id]')) event.preventDefault();
      }}
      onDragOver={event => {
        if (event.dataTransfer.types.includes('Files')) {
          event.preventDefault();
          event.dataTransfer.dropEffect = browseData?.permission === 'EDITOR' && !uploadingRef.current ? 'copy' : 'none';
        }
      }}
      onDrop={handleFileDrop}
    >
      {box && <div className="drive-selection-box" style={box} aria-hidden="true" />}
      {contextMenu && menuItem && menuShare && (
        <ItemActionsDialog
          ariaLabel={t("Tindakan item bersama", "Shared item actions")}
          anchorRect={contextMenu.anchorRect}
          atPointer
          onClose={() => setContextMenu(null)}
          actions={[
            ...(menuOpenLabel ? [{
              label: sharedOpenLabel(menuOpenLabel, t),
              onSelect: () => openNode(menuShare.shareId, menuShare.permission, menuItem),
            }] : []),
            ...(canCopy ? [{
              label: t("Salin ke Drive Saya…", "Copy to My Drive…"),
              onSelect: () => openCopyPicker(selectedIds.has(contextMenu.id) ? selectedIds : new Set([contextMenu.id])),
            }] : []),
            {
              label: t("Unduh", "Download"),
              onSelect: () => {
                const link = document.createElement('a');
                link.href = sharedWithMeApi.downloadUrl(menuShare.shareId, menuItem.id);
                link.click();
                showToast('info', t(`Mengunduh "${menuItem.name}"…`, `Downloading "${menuItem.name}"…`));
              },
            },
          ]}
        />
      )}
      {copyTargets && <FolderPickerModal mode="copy" excludedIds={new Set()}
        onClose={() => setCopyTargets(null)} onConfirm={copyToDrive} />}
      {conflicts && <TransferConflictDialog conflicts={conflicts} onChoice={chooseConflict} />}
      {/* Header */}
      {!activeShareId ? (
        <CollectionHeading title={t("Dibagikan ke saya", "Shared with me")} details={!loading && !loadError && rootItems.length > 0 ? t(`${rootItems.length} item dari anggota keluarga`, `${rootItems.length} items from family members`) : undefined}>
          {!loading && !loadError && rootItems.length > 0 && viewSwitch}
        </CollectionHeading>
      ) : (
        <div className="shared-folder-heading border-b border-[var(--rule)] pb-4">
          <div className="min-w-0 space-y-2">
            <nav aria-label={t("Lokasi folder bersama", "Shared folder location")} className="flex max-w-full flex-wrap items-center gap-1 text-sm">
              <button
                type="button"
                onClick={() => setSearchParams({})}
                className="inline-flex shrink-0 items-center gap-1.5 py-1 rounded-md font-medium text-[var(--muted)] hover:bg-zinc-200/70 dark:hover:bg-zinc-800"
              >
                <Users className="w-4 h-4" />
                <span>{t("Dibagikan ke saya", "Shared with me")}</span>
              </button>
              {browseData?.breadcrumbs.slice(0, -1).map((b) => (
                <div key={b.id} className="inline-flex shrink-0 items-center gap-1">
                  <ChevronRight className="w-4 h-4 text-zinc-400" />
                  <button
                    type="button"
                    onClick={() => setSearchParams({ share: browseData.shareId, folder: b.id })}
                    className="max-w-48 truncate rounded-md px-2 py-1 text-[var(--muted)] hover:underline"
                  >
                    {b.name}
                  </button>
                </div>
              ))}
            </nav>
            {browseData && <h1 className="page-title">{browseData.currentFolder.name}</h1>}
            {browseData && (
              <p className="text-sm text-[var(--muted)]">
                {t("Pemilik: ", "Owner: ")}<strong className="text-[var(--ink)]">@{browseData.ownerUsername}</strong>{t(" · Izin Anda:", " · Your access:")}{' '}
                <span className="font-semibold text-[var(--accent-text)]">
                  {browseData.permission === 'EDITOR' ? 'Editor' : t('Lihat dan unduh', "View and download")}
                </span>
              </p>
            )}
          </div>

          {browseData && (
            <div className="shared-folder-tools">
              {browseData.permission === 'EDITOR' && (
                <>
                  <input
                    ref={fileInputRef}
                    type="file"
                    multiple
                    className="hidden"
                    onChange={(e) => {
                      void handleUploadFiles(Array.from(e.target.files || []));
                      e.target.value = '';
                    }}
                  />
                  <div className="shared-write-actions">
                    <DriveCommandMenu label={t("Baru", "New")} icon={<Plus size={16} />}>
                      <button type="button" onClick={() => setCreateFolderOpen(true)}><FolderPlus size={16} />{t("Folder baru", "New folder")}</button>
                      <button type="button" onClick={() => setCreateFileOpen(true)}><FilePlus2 size={16} />{t("File teks", "Text file")}</button>
                    </DriveCommandMenu>
                    <button
                      type="button"
                      disabled={Boolean(uploadProgress)}
                      onClick={() => fileInputRef.current?.click()}
                      className="drive-command drive-primary disabled:opacity-50"
                      >
                      <Upload className="w-4 h-4" /> {uploadProgress ? t(`Mengunggah · ${uploadProgress.completed}/${uploadProgress.total}`, `Uploading · ${uploadProgress.completed}/${uploadProgress.total}`) : t('Unggah file', "Upload files")}
                      </button>
                  </div>
                </>
              )}
              <div className="shared-view-actions">
                {viewSwitch}
                <a
                  href={sharedWithMeApi.downloadUrl(browseData.shareId, browseData.currentFolder.id)}
                  onClick={() => showToast('info', t(`Mengunduh "${browseData.currentFolder.name}"…`, `Downloading "${browseData.currentFolder.name}"…`))}
                  className="drive-command"
                >
                  <Download aria-hidden="true" className="w-4 h-4" />{t("Unduh folder", "Download folder")}
                </a>
              </div>
            </div>
          )}
        </div>
      )}

      {capabilities?.archive && <iframe name="shared-archive" title={t('Unduh ZIP', 'Download ZIP')}
        sandbox="allow-same-origin allow-downloads" hidden onLoad={event => showArchiveError(event.currentTarget)} />}
      {!loading && !loadError && Boolean(visibleItems?.length) && (
        <div className="selection-slot">
          <div inert={selectedIds.size === 0}>
            <SelectionToolbar count={selectedIds.size} onClear={clearSelection}
              selectAll={<button type="button" className="selection-clear" onClick={toggleSelectAll}
                aria-label={t("Pilih atau batalkan semua item", "Select or deselect all items")}
                aria-pressed={allSelected}>
                {allSelected ? <CheckSquare aria-hidden="true" className="size-4" /> : <Square aria-hidden="true" className="size-4" />}
              </button>}>
              {multipleSelected ? (
                <form method="post" action={sharedWithMeApi.archiveAction + '?frame=1'} target="shared-archive" className="contents">
                  <input type="hidden" name="items" value={JSON.stringify(selectedRefs)} />
                  <button type="submit" className="selection-action disabled:opacity-50" disabled={!capabilities?.archive}>
                    <Download aria-hidden="true" className="size-4" />{t("Unduh ZIP", "Download ZIP")}
                  </button>
                </form>
              ) : (
                <a className={selectedDownload ? "selection-action" : "selection-action invisible"}
                  href={selectedDownload ? sharedWithMeApi.downloadUrl(selectedDownload.shareId, selectedDownload.nodeId) : undefined}>
                  <Download aria-hidden="true" className="size-4" />{t("Unduh", "Download")}
                </a>
              )}
              {canCopy && <button type="button" className="selection-action" onClick={() => openCopyPicker(selectedIds)}>
                <Copy aria-hidden="true" className="size-4" />{t("Salin ke Drive Saya", "Copy to My Drive")}
              </button>}
            </SelectionToolbar>
          </div>
        </div>
      )}

      {/* Body */}
      {canCopy === false && !loading && !loadError && Boolean(visibleItems?.length) && (
        <p className="text-xs text-[var(--muted)]" role="status">
          {t('Muat ulang backend Dikaricloud untuk mengaktifkan Salin ke Drive Saya.', 'Restart with the latest Dikaricloud backend to enable Copy to My Drive.')}
        </p>
      )}

      {!loading && !loadError && multipleSelected && capabilities?.archive === false && (
        <p className="text-xs text-[var(--muted)]" role="status">
          {t("Muat ulang Dikaricloud dengan backend terbaru untuk mengunduh pilihan sebagai ZIP.", "Restart with the latest Dikaricloud backend to download the selection as a ZIP.")}
        </p>
      )}

      {loading ? (
        <div className="space-y-2">
          {Array.from({ length: 4 }).map((_, i) => (
            <div key={i} className="h-14 rounded-lg bg-zinc-200/70 dark:bg-zinc-800/80 motion-safe:animate-pulse" />
          ))}
        </div>
      ) : loadError ? (
        <div role="alert" className="rounded-xl border border-rose-200 bg-rose-50/70 p-4 text-sm text-rose-800 dark:border-rose-900/80 dark:bg-rose-950/40 dark:text-rose-200">
          {loadError}
          <button type="button" onClick={() => void (activeShareId ? loadBrowse(activeShareId, activeFolderId) : loadRoot())}
            className="ml-2 font-semibold text-[var(--accent-text)] underline">{t("Coba lagi", "Try again")}</button>
        </div>
      ) : !activeShareId ? (
        rootItems.length === 0 ? (
          <CollectionEmpty icon={<Users className="size-6" />} title={t("Belum ada item bersama", "No shared items yet")}>
            {t("File dan folder yang dibagikan keluarga kepada Anda akan muncul di sini.", "Files and folders your family shares with you will appear here.")}
          </CollectionEmpty>
        ) : viewMode === 'grid' ? (
          <ul className="shared-grid" data-selection-background>
            {rootItems.map(it => (
              <li key={it.shareId} className="shared-tile"
                data-box-select-id={it.shareId}
                data-item-selected={selectedIds.has(it.shareId)}
                {...itemSurface(mode => selectItem(it.shareId, mode), getSharedOpenLabel(it.node) ? () => openNode(it.shareId, it.permission, it.node) : undefined)}>
                <SharedSelectionButton name={it.node.name} selected={selectedIds.has(it.shareId)}
                  onSelect={mode => selectItem(it.shareId, mode)} grid />
                <SharedItemOpener node={it.node} className="shared-open"
                  labelClassName={`block px-3 ${actionLabelClass}`}
                  onSelect={mode => selectItem(it.shareId, mode)}
                  onOpen={() => openNode(it.shareId, it.permission, it.node)}>
                  <span className="drive-thumbnail flex h-24 w-full items-center justify-center overflow-hidden sm:h-28">
                    <FileVisual node={it.node} thumbnails source={sharedVisualSource(it.shareId)} large />
                  </span>
                  <span className="block truncate px-3 pt-3 text-sm font-semibold" title={it.node.name}>{it.node.name}</span>
                </SharedItemOpener>
                <div className="shared-meta">
                  <span className="truncate" title={it.ownerUsername}>@{it.ownerUsername}</span>
                  <span>{it.node.type === 'FOLDER' ? 'Folder' : formatBytes(it.node.sizeBytes)}</span>
                </div>
                <div className="shared-controls">
                  <span>{it.permission === 'EDITOR' ? 'Editor' : t('Lihat dan unduh', "View and download")}{it.isFamilyWide && t(' · Semua keluarga', " · Entire family")}</span>
                  <a href={sharedWithMeApi.downloadUrl(it.shareId, it.node.id)}
                    onClick={() => showToast('info', t(`Mengunduh "${it.node.name}"…`, `Downloading "${it.node.name}"…`))}
                    className="rail-icon"
                    aria-label={t('Unduh ', "Download ") + it.node.name} title={t("Unduh", "Download")}><Download size={16} /></a>
                </div>
              </li>
            ))}
          </ul>
        ) : (
          <div className="file-catalog shared-catalog overflow-x-auto border-y border-[var(--rule)]" data-selection-background>
            <table className="data-table shared-items-table w-full table-fixed text-left text-xs">
              <thead className="border-b border-[var(--rule)] bg-[var(--paper)] text-[var(--muted)]">
                <tr>
                  <th scope="col" className="px-4 py-3 font-semibold"><span className="table-name-label ps-12">{t("Nama", "Name")}</span></th>
                  <th scope="col" className="px-4 py-3 font-semibold hidden table-owner-cell text-center sm:table-cell">{t("Pemilik", "Owner")}</th>
                  <th scope="col" className="table-metric table-size-cell py-3 font-semibold hidden md:table-cell">{t("Ukuran", "Size")}</th>
                  <th scope="col" className="px-4 py-3 w-[4.75rem] font-semibold table-action-cell sm:w-36">{t("Aksi", "Actions")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--rule)]">
                {rootItems.map((it) => (
                  <tr key={it.shareId} className="hover:bg-[var(--paper)]"
                    data-box-select-id={it.shareId}
                    data-item-selected={selectedIds.has(it.shareId)}
                    {...itemSurface(mode => selectItem(it.shareId, mode), getSharedOpenLabel(it.node) ? () => openNode(it.shareId, it.permission, it.node) : undefined)}>
                    <td className="px-4 py-2.5">
                      <div className="flex items-center gap-1">
                        <SharedSelectionButton name={it.node.name} selected={selectedIds.has(it.shareId)}
                          onSelect={mode => selectItem(it.shareId, mode)} />
                        <SharedItemOpener
                          node={it.node}
                          onSelect={mode => selectItem(it.shareId, mode)}
                          onOpen={() => openNode(it.shareId, it.permission, it.node)}
                          className="flex min-w-0 w-full items-center gap-2.5 text-left"
                          labelClassName={actionLabelClass}
                        >
                          <span className="table-name-icon"><FileVisual node={it.node} thumbnails source={sharedVisualSource(it.shareId)} /></span>
                          <span className="min-w-0">
                            <span className="block truncate text-sm font-semibold" title={it.node.name}>{it.node.name}</span>
                            <span className="block text-[11px] text-[var(--muted)] sm:hidden">
                              @{it.ownerUsername} · {it.permission === 'EDITOR' ? 'Editor' : t('Lihat dan unduh', "View and download")}
                            </span>
                            <span className="file-row-meta block md:hidden">{it.node.type === 'FOLDER' ? 'Folder' : formatBytes(it.node.sizeBytes)} · {formatShortDate(it.node.updatedAt)}</span>
                          </span>
                        </SharedItemOpener>
                      </div>
                    </td>
                    <td className="px-4 py-2.5 text-[var(--muted)] truncate hidden text-center sm:table-cell" title={it.ownerUsername}>
                      @{it.ownerUsername} · {it.permission === 'EDITOR' ? 'Editor' : t('Lihat & unduh', "View & download")}
                    </td>
                    <td className="table-metric table-size-cell py-2.5 text-[var(--muted)] tabular-nums hidden md:table-cell">
                      {it.node.type === 'FOLDER' ? '—' : formatBytes(it.node.sizeBytes)}
                    </td>
                    <td className="table-action-cell py-1">
                      <a
                        href={sharedWithMeApi.downloadUrl(it.shareId, it.node.id)}
                        onClick={() => showToast('info', t(`Mengunduh "${it.node.name}"…`, `Downloading "${it.node.name}"…`))}
                        className="selection-action" aria-label={t("Unduh", "Download")}
                      >
                        <Download aria-hidden className="size-4" /><span className="hidden sm:inline">{t("Unduh", "Download")}</span>
                      </a>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )
      ) : browseData && browseData.items.length === 0 ? (
        <CollectionEmpty icon={<Users className="size-6" />} title={t("Folder bersama kosong", "This shared folder is empty")}>
          {t("Belum ada file atau subfolder di lokasi ini.", "There are no files or subfolders here.")}
        </CollectionEmpty>
      ) : viewMode === 'grid' && browseData ? (
        <div className="drive-grid" data-selection-background>
          {browseData.items.map((n) => (
            <div
              key={n.id}
              data-box-select-id={n.id}
              data-item-selected={selectedIds.has(n.id)}
              {...itemSurface(mode => selectItem(n.id, mode), getSharedOpenLabel(n) ? () => openNode(browseData.shareId, browseData.permission, n) : undefined)}
              className="drive-tile group relative rounded-xl border border-[var(--rule)] hover:border-[var(--border-strong)] transition-all overflow-hidden bg-[var(--surface)]"
            >
              <SharedSelectionButton name={n.name} selected={selectedIds.has(n.id)}
                onSelect={mode => selectItem(n.id, mode)} grid />
              <SharedItemOpener node={n}
                onSelect={mode => selectItem(n.id, mode)}
                onOpen={() => openNode(browseData.shareId, browseData.permission, n)}
                className="drive-thumbnail h-28 w-full flex items-center justify-center overflow-hidden bg-[var(--paper)] border-b border-[var(--rule)]"
              >
                <FileVisual node={n} thumbnails source={sharedVisualSource(browseData.shareId)} large />
              </SharedItemOpener>

              <div className="p-3 flex flex-col gap-1.5">
                <SharedItemOpener node={n}
                  onSelect={mode => selectItem(n.id, mode)}
                  onOpen={() => openNode(browseData.shareId, browseData.permission, n)}
                  className="flex w-full items-center justify-between gap-2 text-left text-sm font-semibold"
                  labelClassName={actionLabelClass}
                >
                  <span className="truncate" title={n.name}>{n.name}</span>
                </SharedItemOpener>
                <div className="flex items-center justify-between text-[11px] tabular-nums text-[var(--muted)]">
                  <span>{n.type === 'FOLDER' ? 'Folder' : formatBytes(n.sizeBytes)}</span>
                  <span>{formatShortDate(n.updatedAt)}</span>
                </div>

                <div className="flex items-center justify-end gap-0.5 pt-1 border-t border-[var(--rule)]">
                  <a
                    href={sharedWithMeApi.downloadUrl(browseData.shareId, n.id)}
                    onClick={() => showToast('info', t(`Mengunduh "${n.name}"…`, `Downloading "${n.name}"…`))}
                    title={t("Unduh", "Download")}
                    aria-label={t(`Unduh ${n.name}`, `Download ${n.name}`)}
                    className="inline-grid size-8 place-items-center rounded-md text-[var(--muted)] hover:bg-[var(--bg-subtle)] hover:text-[var(--ink)]"
                  >
                    <Download className="size-4" />
                  </a>
                </div>
              </div>
            </div>
          ))}
        </div>
      ) : (
        <div className="file-catalog shared-catalog overflow-x-auto border-y border-[var(--rule)]" data-selection-background>
          <table className="data-table w-full table-fixed text-left text-xs">
            <thead className="border-b border-[var(--rule)] bg-[var(--paper)] text-[var(--muted)]">
              <tr>
                <th scope="col" className="px-4 py-3 font-semibold"><span className="table-name-label ps-12">{t("Nama", "Name")}</span></th>
                <th scope="col" className="table-metric table-size-cell py-3 font-semibold hidden sm:table-cell">{t("Ukuran", "Size")}</th>
                <th scope="col" className="table-date-cell py-3 font-semibold hidden md:table-cell">{t("Diubah", "Modified")}</th>
                <th scope="col" className="px-4 py-3 w-[4.75rem] font-semibold table-action-cell sm:w-36">{t("Aksi", "Actions")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--rule)]">
              {(browseData?.items || []).map((n) => (
                <tr key={n.id} className="hover:bg-[var(--paper)]"
                  data-box-select-id={n.id}
                  data-item-selected={selectedIds.has(n.id)}
                  {...itemSurface(mode => selectItem(n.id, mode), getSharedOpenLabel(n) ? () => openNode(browseData!.shareId, browseData!.permission, n) : undefined)}>
                  <td className="px-4 py-2.5">
                    <div className="flex items-center gap-1">
                      <SharedSelectionButton name={n.name} selected={selectedIds.has(n.id)}
                        onSelect={mode => selectItem(n.id, mode)} />
                      <SharedItemOpener node={n}
                        onSelect={mode => selectItem(n.id, mode)}
                        onOpen={() => openNode(browseData!.shareId, browseData!.permission, n)}
                        className="flex min-w-0 w-full items-center gap-2.5 text-left"
                        labelClassName={actionLabelClass}
                      >
                        <span className="table-name-icon"><FileVisual node={n} thumbnails source={sharedVisualSource(browseData!.shareId)} /></span>
                        <span className="min-w-0">
                          <span className="block truncate text-sm font-semibold" title={n.name}>{n.name}</span>
                          <span className="file-row-meta block md:hidden">
                            <span className="sm:hidden">{n.type === 'FOLDER' ? 'Folder' : formatBytes(n.sizeBytes)} · </span>{formatShortDate(n.updatedAt)}
                          </span>
                        </span>
                      </SharedItemOpener>
                    </div>
                  </td>
                  <td className="table-metric table-size-cell py-2.5 text-[var(--muted)] tabular-nums hidden sm:table-cell">
                    {n.type === 'FOLDER' ? '—' : formatBytes(n.sizeBytes)}
                  </td>
                  <td className="table-date-cell py-2.5 text-[var(--muted)] tabular-nums hidden md:table-cell">
                    {formatShortDate(n.updatedAt)}
                  </td>
                  <td className="table-action-cell py-1">
                    <a
                      href={sharedWithMeApi.downloadUrl(browseData!.shareId, n.id)}
                      onClick={() => showToast('info', t(`Mengunduh "${n.name}"…`, `Downloading "${n.name}"…`))}
                      className="selection-action" aria-label={t("Unduh", "Download")}
                    >
                      <Download aria-hidden className="size-4" /><span className="hidden sm:inline">{t("Unduh", "Download")}</span>
                    </a>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {/* Create Subfolder Modal */}
      {createFolderOpen && (
        <DriveDialog titleId="shared-folder-title" width="max-w-sm" onCancel={() => setCreateFolderOpen(false)}>
          <form onSubmit={(e) => void handleCreateSubfolder(e)} className="p-5 space-y-4">
            <h2 id="shared-folder-title" className="text-base font-semibold">{t("Buat folder bersama", "Create shared folder")}</h2>
            <input
              type="text"
              required
              autoFocus
              aria-label={t("Nama folder", "Folder name")}
              value={newFolderName}
              onChange={(e) => setNewFolderName(e.target.value)}
              placeholder={t("Nama folder", "Folder name")}
              className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
            />
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setCreateFolderOpen(false)} className="px-3.5 py-1.5 rounded-lg border text-xs font-medium">
                {t("Batal", "Cancel")}
              </button>
              <button type="submit" className="px-4 py-1.5 rounded-lg action-primary text-xs font-medium">
                {t("Buat", "Create")}
              </button>
            </div>
          </form>
        </DriveDialog>
      )}

      {/* Create Text File Modal */}
      {createFileOpen && (
        <DriveDialog titleId="shared-file-title" width="max-w-lg" onCancel={() => setCreateFileOpen(false)}>
          <form onSubmit={(e) => void handleCreateFile(e)} className="p-5 space-y-4">
            <h2 id="shared-file-title" className="text-base font-semibold">{t("Buat file teks bersama", "Create shared text file")}</h2>
            <input
              type="text"
              required
              autoFocus
              aria-label={t("Nama file", "File name")}
              value={newFileName}
              onChange={(e) => setNewFileName(e.target.value)}
              className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
            />
            <textarea
              rows={6}
              aria-label={t("Isi file", "File contents")}
              value={newFileContent}
              onChange={(e) => setNewFileContent(e.target.value)}
              placeholder={t("# Catatan bersama…", "# Shared note…")}
              className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 font-mono text-xs"
            />
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setCreateFileOpen(false)} className="px-3.5 py-1.5 rounded-lg border text-xs font-medium">
                {t("Batal", "Cancel")}
              </button>
              <button type="submit" className="px-4 py-1.5 rounded-lg action-primary text-xs font-medium">
                {t("Simpan", "Save")}
              </button>
            </div>
          </form>
        </DriveDialog>
      )}

      <PreviewModal
        item={previewTarget?.node || null}
        streamUrl={previewTarget ? sharedWithMeApi.streamUrl(previewTarget.shareId, previewTarget.node.id) : ''}
        downloadUrl={previewTarget ? sharedWithMeApi.downloadUrl(previewTarget.shareId, previewTarget.node.id) : undefined}
        loadTextPreview={() =>
          previewTarget
            ? sharedWithMeApi.fetchPreviewText(previewTarget.shareId, previewTarget.node.id)
            : Promise.resolve({ text: '', truncated: false })
        }
        onSaveText={
          previewTarget && previewTarget.permission === 'EDITOR'
            ? async (newContent, expectedSha256) => {
                const updated = await sharedWithMeApi.updateContent(
                  previewTarget.shareId,
                  previewTarget.node.id,
                  newContent,
                  expectedSha256
                );
                setPreviewTarget({ ...previewTarget, node: updated });
                showToast('success', t('Perubahan disimpan ke folder bersama', "Saved changes to the shared folder"));
                await refreshUser();
                if (activeShareId) {
                  await loadBrowse(activeShareId, activeFolderId);
                }
                return updated.sha256;
              }
            : undefined
        }
        onClose={() => setPreviewTarget(null)}
        onPrev={
          previewIdx > 0
            ? () =>
                browseData
                  ? setPreviewTarget({ shareId: browseData.shareId, permission: browseData.permission, node: browseFiles[previewIdx - 1] })
                  : setPreviewTarget({ shareId: rootFiles[previewIdx - 1].shareId, permission: rootFiles[previewIdx - 1].permission, node: rootFiles[previewIdx - 1].node })
            : undefined
        }
        onNext={
          previewIdx >= 0 && previewIdx < activeFiles.length - 1
            ? () =>
                browseData
                  ? setPreviewTarget({ shareId: browseData.shareId, permission: browseData.permission, node: browseFiles[previewIdx + 1] })
                  : setPreviewTarget({ shareId: rootFiles[previewIdx + 1].shareId, permission: rootFiles[previewIdx + 1].permission, node: rootFiles[previewIdx + 1].node })
            : undefined
        }
      />
    </div>
  );
}
