import { useLanguage } from '../i18n';
import { useCallback, useContext, useEffect, useMemo, useRef, useState, type DragEvent, type FormEvent, type MouseEvent } from 'react';
import { createPortal } from 'react-dom';
import { WorkspaceDriveClipboard, WorkspaceSearchSlot } from '../components/layout/AppShell';
import { useSearchParams } from 'react-router-dom';
import {
  ArrowDownAZ,
  ArrowUpAZ,
  Check,
  CheckSquare,
  ChevronRight,
  Plus,
  Copy,
  Download,
  FilePlus2,
  FolderInput,
  FolderPlus,
  FolderUp,
  Grid2x2,
  Layers,
  Link2,
  List,
  MoreHorizontal,
  Pencil,
  UserPlus,
  Search,
  Square,
  Star,
  Trash2,
  Upload,
  X,
} from 'lucide-react';
import { ApiRequestError, remainingSharedCopyItems, nodesApi, sharedWithMeApi, type SharedCopyItem } from '../api/client';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { CollectionEmpty } from '../components/layout/CollectionLayout';
import { FileVisual } from '../components/drive/FileVisual';
import { DriveCommandMenu } from '../components/drive/DriveCommandMenu';
import { SelectionToolbar } from '../components/drive/SelectionToolbar';
import { ItemInfoDialog } from '../components/drive/ItemInfoDialog';
import { DriveDialog } from '../components/drive/DriveDialog';
import { TransferConflictDialog } from '../components/drive/TransferConflictDialog';
import { useTransferConflicts } from '../components/drive/useTransferConflicts';
import { ItemActionsDialog } from '../components/drive/ItemActionsDialog';
import { FolderPickerModal } from '../components/drive/FolderPickerModal';
import './DrivePage.css';
import { PageNavigation } from '../components/drive/PageNavigation';
import { useNodePage } from '../components/drive/useNodePage';
import { PreviewModal } from '../components/preview/PreviewModal';
import { ShareModal } from '../components/shares/ShareModal';
import { useAuth } from '../contexts/AuthContext';
import { useToast } from '../contexts/ToastContext';
import { useUploadActions } from '../contexts/UploadContext';
import type { DriveNode, DuplicateGroup } from '../types/api';
import { extractDroppedFiles, extractInputFiles, pickDirectory, type QueuedFileEntry } from '../utils/dropzone';
import { useDriveItemDrag } from '../components/drive/useDriveItemDrag';
import { useBoxSelection } from '../components/drive/useBoxSelection';
import { isSelectionBackground, useItemSelection } from '../components/drive/useItemSelection';
import type { SelectionMode } from '../utils/itemSelection';
import { itemActivation, itemSelectionMode, itemSurface } from '../utils/itemActivation';
import { DRIVE_ITEM_DRAG } from '../utils/driveDrop';
import { formatBytes, formatShortDate } from '../utils/format';

export function DrivePage() {
  const { t } = useLanguage();
  const CATEGORIES = [
    { id: '', label: t('Semua', "All") },
    { id: 'starred', label: t('Favorit', "Starred") },
    { id: 'folder', label: 'Folder' },
    { id: 'image', label: t('Gambar', "Images") },
    { id: 'video', label: 'Video' },
    { id: 'audio', label: 'Audio' },
    { id: 'doc', label: t('Dokumen', "Documents") },
    { id: 'archive', label: t('Arsip', "Archives") },
  ];
  const searchSlot = useContext(WorkspaceSearchSlot);
  const workspaceClipboard = useContext(WorkspaceDriveClipboard);
  const clipboard = workspaceClipboard?.[0];
  const setClipboard = workspaceClipboard?.[1];
  const cutIds = useMemo(() => new Set(clipboard?.mode === 'move' ? clipboard.ids : []), [clipboard]);
  const [searchParams, setSearchParams] = useSearchParams();
  const currentParentId = searchParams.get('folder') || null;

  const { refreshUser } = useAuth();
  const { showToast } = useToast();
  const { enqueueFiles, onUploadCompleteSubscribe } = useUploadActions();

  const [searchText, setSearchText] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [category, setCategory] = useState('');
  const [sortBy, setSortBy] = useState<'name' | 'size' | 'updatedAt'>('name');
  const [sortOrder, setSortOrder] = useState<'asc' | 'desc'>('asc');
  const [viewMode, setViewMode] = useState<'grid' | 'list'>(() =>
    localStorage.getItem('dikaricloud_view') === 'grid' ? 'grid' : 'list'
  );

  const [isDraggingOver, setIsDraggingOver] = useState(false);
  const dragDepthRef = useRef(0);
  const moveOrCopyInFlight = useRef(false);

  // Modals
  const formInFlight = useRef(false);
  const [savingForm, setSavingForm] = useState(false);
  const [formError, setFormError] = useState('');
  const [createFolderOpen, setCreateFolderOpen] = useState(false);
  const [newFolderName, setNewFolderName] = useState('');
  const [createFileOpen, setCreateFileOpen] = useState(false);
  const [newFileName, setNewFileName] = useState('catatan.md');
  const [newFileContent, setNewFileContent] = useState('');
  const [duplicatesOpen, setDuplicatesOpen] = useState(false);
  const duplicatesOpenRef = useRef(false);
  const [duplicateGroups, setDuplicateGroups] = useState<DuplicateGroup[]>([]);
  const [keeperIds, setKeeperIds] = useState<Record<string, string>>({});
  const [duplicateWastedBytes, setDuplicateWastedBytes] = useState(0);
  const [loadingDuplicates, setLoadingDuplicates] = useState(false);
  const [duplicateError, setDuplicateError] = useState('');
  const duplicateScan = useRef<AbortController | null>(null);
  const [clipboardMenu, setClipboardMenu] = useState<{ anchorRect: DOMRect; ids: string[]; folderId?: string } | null>(null);
  const { conflicts: transferConflicts, chooseConflict, requestTransfer } = useTransferConflicts();
  const [actionMenu, setActionMenu] = useState<{ node: DriveNode; anchorRect: DOMRect } | null>(null);
  const [trashRequest, setTrashRequest] = useState<{ ids: string[]; label: string; duplicates?: { id: string; keeperId: string; sha256: string }[]; paths?: string[] } | null>(null);
  const [trashing, setTrashing] = useState(false);
  const trashInFlight = useRef(false);
  const [renamingNode, setRenamingNode] = useState<DriveNode | null>(null);
  const [renameValue, setRenameValue] = useState('');
  const [sharingNode, setSharingNode] = useState<DriveNode | null>(null);
  const [pickerState, setPickerState] = useState<{ open: boolean; mode: 'move' | 'copy'; ids: string[] }>({
    open: false,
    mode: 'move',
    ids: [],
  });
  const [previewNode, setPreviewNode] = useState<DriveNode | null>(null);

  const [infoNode, setInfoNode] = useState<DriveNode | null>(null);
  const [thumbnails, setThumbnails] = useState(() => localStorage.getItem('dikaricloud_thumbnails') !== 'off');
  const searchInputRef = useRef<HTMLInputElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const folderInputRef = useRef<HTMLInputElement>(null);
  const [readingFolders, setReadingFolders] = useState(0);

  const scanDuplicates = useCallback(async () => {
    if (!duplicatesOpenRef.current) return;
    duplicateScan.current?.abort();
    const controller = new AbortController();
    duplicateScan.current = controller;
    setLoadingDuplicates(true);
    setDuplicateError('');
    try {
      const res = await nodesApi.duplicates(controller.signal);
      if (controller.signal.aborted) return;
      setDuplicateGroups(res.groups);
      setDuplicateWastedBytes(res.totalWastedBytes);
      setKeeperIds(previous => {
        const next: Record<string, string> = {};
        for (const group of res.groups) {
          const chosen = group.files.find(file => file.id === previous[group.sha256]) ?? group.files[0];
          if (chosen) next[group.sha256] = chosen.id;
        }
        return next;
      });
    } catch (err) {
      if (!controller.signal.aborted) {
        setDuplicateError(err instanceof ApiRequestError ? err.message : t('Gagal memeriksa duplikat.', "Could not check for duplicates."));
      }
    } finally {
      if (duplicateScan.current === controller) {
        duplicateScan.current = null;
        setLoadingDuplicates(false);
      }
    }
  }, [t]);

  useEffect(() => () => {
    duplicatesOpenRef.current = false;
    duplicateScan.current?.abort();
    duplicateScan.current = null;
  }, []);

  // Debounce search input
  useEffect(() => {
    const t = window.setTimeout(() => setDebouncedQuery(searchText.trim()), 250);
    return () => window.clearTimeout(t);
  }, [searchText]);

  const { items, setItems, breadcrumbs, loading, error, refresh: fetchNodes, page, totalPages, totalItems, setPage } =
    useNodePage({ parentId: currentParentId, q: debouncedQuery, type: category, sortBy, sortOrder });

  const selectionScope = JSON.stringify([currentParentId, debouncedQuery, category, sortBy, sortOrder, page]);
  const { selectedIds, selectItem, replaceSelection, selectAll, toggleSelectAll, clearSelection, clearOnBackground } =
    useItemSelection(items, selectionScope);
  const { box, cancel: cancelBoxSelection, handlers: boxSelectionHandlers } =
    useBoxSelection(!loading && !error && items.length > 0, selectionScope + viewMode, selectedIds, replaceSelection);

  useEffect(() => {
    return onUploadCompleteSubscribe(() => {
      void fetchNodes();
      void scanDuplicates();
    });
  }, [fetchNodes, onUploadCompleteSubscribe, scanDuplicates]);

  const navigateFolder = (folderId: string | null) => {
    setSearchText('');
    setDebouncedQuery('');
    setCategory('');
    if (folderId) {
      setSearchParams({ folder: folderId });
    } else {
      setSearchParams({});
    }
  };

  const toggleViewMode = (mode: 'grid' | 'list') => {
    localStorage.setItem('dikaricloud_view', mode);
    setViewMode(mode);
  };

  const fileItems = useMemo(() => items.filter((it) => it.type === 'FILE'), [items]);
  const previewIdx = useMemo(
    () => (previewNode ? fileItems.findIndex((f) => f.id === previewNode.id) : -1),
    [fileItems, previewNode]
  );

  const openItem = (node: DriveNode) => {
    if (node.type === 'FOLDER') {
      navigateFolder(node.id);
    } else {
      setPreviewNode(node);
    }
  };

  // Upload a drop from the desktop or another external file source.

  const handleDragEnter = (e: DragEvent) => {
    e.preventDefault();
    if (e.dataTransfer.types.includes(DRIVE_ITEM_DRAG) || !e.dataTransfer.types.includes('Files')) return;
    dragDepthRef.current += 1;
    setIsDraggingOver(true);
  };

  const handleDragLeave = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    if (e.dataTransfer.types.includes(DRIVE_ITEM_DRAG)) {
      driveItemDrag.leave(e);
      return;
    }
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
    if (dragDepthRef.current === 0) {
      setIsDraggingOver(false);
    }
  };

  const enqueueDirectory = async (read: Promise<QueuedFileEntry[]>) => {
    setReadingFolders((n) => n + 1);
    try {
      enqueueFiles(await read, currentParentId);
    } catch (error) {
      if (!(error instanceof DOMException && error.name === 'AbortError')) {
        showToast('error', t('Folder gagal dibaca. Periksa izin akses, lalu pilih atau seret folder kembali.', "Could not read the folder. Check access permissions, then select or drop it again."));
      }
    } finally {
      setReadingFolders((n) => n - 1);
    }
  };

  const chooseFolder = () => {
    const selection = pickDirectory();
    if (selection) void enqueueDirectory(selection);
    else folderInputRef.current?.click();
  };

  const handleDrop = async (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    dragDepthRef.current = 0;
    setIsDraggingOver(false);
    if (driveItemDrag.drop(e)) return;
    if (!e.dataTransfer.types.includes('Files')) return;
    void enqueueDirectory(extractDroppedFiles(e.dataTransfer));
  };

  // CRUD Operations
  const handleCreateFolder = async (e: FormEvent) => {
    e.preventDefault();
    const name = newFolderName.trim();
    if (formInFlight.current || !name) return;
    formInFlight.current = true;
    setSavingForm(true);
    setFormError('');
    try {
      await nodesApi.createFolder(currentParentId, name);
      setNewFolderName('');
      setCreateFolderOpen(false);
      showToast('success', t(`Folder "${name}" dibuat`, `Created folder "${name}"`));
      await fetchNodes();
    } catch (err) {
      setFormError(err instanceof ApiRequestError ? err.message : t('Gagal membuat folder', "Could not create folder"));
    } finally {
      formInFlight.current = false;
      setSavingForm(false);
    }
  };

  const handleCreateFile = async (e: FormEvent) => {
    e.preventDefault();
    if (formInFlight.current || !newFileName.trim()) return;
    formInFlight.current = true;
    setSavingForm(true);
    setFormError('');
    try {
      const created = await nodesApi.createFile(currentParentId, newFileName.trim(), newFileContent);
      setCreateFileOpen(false);
      setNewFileName('catatan.md');
      setNewFileContent('');
      showToast('success', t(`"${created.name}" berhasil dibuat`, `Created "${created.name}"`));
      await refreshUser();
      await fetchNodes();
    } catch (err) {
      setFormError(err instanceof ApiRequestError ? err.message : t('Gagal membuat file teks', "Could not create text file"));
    } finally {
      formInFlight.current = false;
      setSavingForm(false);
    }
  };

  const handleToggleStar = async (node: DriveNode) => {
    try {
      const updated = await nodesApi.toggleStar(node.id, !node.isStarred);
      setItems((prev) => prev.map((it) => (it.id === node.id ? updated : it)));
      showToast('success', updated.isStarred ? t(`"${node.name}" ditambahkan ke Favorit`, `Added "${node.name}" to Starred`) : t(`"${node.name}" dihapus dari Favorit`, `Removed "${node.name}" from Starred`));
      if (category === 'starred') fetchNodes();
    } catch {
      showToast('error', t('Gagal mengubah status favorit', "Could not update starred status"));
    }
  };

  const openDuplicatesModal = () => {
    duplicatesOpenRef.current = true;
    setKeeperIds({});
    setDuplicatesOpen(true);
    void scanDuplicates();
  };

  const closeDuplicatesModal = () => {
    duplicatesOpenRef.current = false;
    duplicateScan.current?.abort();
    duplicateScan.current = null;
    setDuplicatesOpen(false);
  };

  const requestTrash = (ids: string[]) => {
    if (ids.length === 0) return;
    const node = ids.length === 1 ? items.find(item => item.id === ids[0]) : undefined;
    setTrashRequest({ ids, label: node ? `“${node.name}”` : t(`${ids.length} item yang dipilih`, `${ids.length} selected items`) });
  };

  const requestDuplicateCleanup = () => {
    const extras = duplicateGroups.flatMap(group => {
      const kept = keeperIds[group.sha256];
      if (!group.files.some(file => file.id === kept)) return [];
      return group.files.filter(file => file.id !== kept).map(file => ({ ...file, keeperId: kept, sha256: group.sha256 }));
    });
    if (extras.length) setTrashRequest({
      ids: extras.map(file => file.id),
      paths: extras.map(file => file.relPath),
      label: t(`${extras.length} salinan ekstra`, `${extras.length} extra copies`),
      duplicates: extras.map(({ id, keeperId, sha256 }) => ({ id, keeperId, sha256 })),
    });
  };

  const moveOrCopyItems = useCallback(async (mode: 'move' | 'copy', ids: string[], targetParentId: string | null, sharedItems?: SharedCopyItem[]) => {
    if (moveOrCopyInFlight.current) throw new Error(t('Operasi file masih berjalan.', 'A file operation is still running.'));
    moveOrCopyInFlight.current = true;
    let cancelled = false;
    const singleName = ids.length === 1
      ? items.find((it) => it.id === ids[0])?.name
      : undefined;
    try {
      if (!await requestTransfer(options => sharedItems
        ? sharedWithMeApi.copy(sharedItems, targetParentId, options)
        : nodesApi[mode](ids, targetParentId, options))) {
        cancelled = true;
        return false;
      }
      if (mode === 'move') {
        showToast('success', singleName ? t(`"${singleName}" berhasil dipindahkan`, `Moved "${singleName}"`) : t(`${ids.length} item berhasil dipindahkan`, `Moved ${ids.length} items`));
      } else {
        showToast('success', singleName ? t(`"${singleName}" berhasil disalin`, `Copied "${singleName}"`) : t(`${ids.length} item berhasil disalin`, `Copied ${ids.length} items`));
      }
      clearSelection();
      return true;
    } catch (err) {
      const fallback = mode === 'copy'
        ? t('Hasil penyalinan belum dapat dipastikan. Periksa folder tujuan sebelum mencoba lagi.', "Could not confirm the copy. Check the destination folder before retrying.")
        : t('Operasi gagal', "Operation failed");
      throw err instanceof ApiRequestError ? err : new Error(fallback);
    } finally {
      moveOrCopyInFlight.current = false;
      if (!cancelled) {
        fetchNodes();
        if (mode === 'copy') {
          void refreshUser();
          void scanDuplicates();
        }
      }
    }
  }, [clearSelection, fetchNodes, items, refreshUser, requestTransfer, scanDuplicates, showToast, t]);

  const driveItemDrag = useDriveItemDrag(items, selectedIds, id => selectItem(id, 'single'), selectionScope,
    moveOrCopyInFlight, (ids, destination) => {
      void moveOrCopyItems('move', ids, destination).catch(error => {
        showToast('error', error instanceof Error ? error.message : t('Gagal memindahkan item.', 'Could not move items.'));
      });
    });
  const { dropFolder } = driveItemDrag;

  const pasteItems = useCallback(async (targetParentId = currentParentId) => {
    if (!clipboard || moveOrCopyInFlight.current) return;
    if (targetParentId && clipboard.ids.includes(targetParentId)) {
      showToast('error', t('Folder tidak bisa ditempel ke dalam dirinya sendiri.', 'A folder cannot be pasted into itself.'));
      return;
    }

    const ids = clipboard.mode === 'move'
      ? clipboard.ids.filter(id => !items.some(item => item.id === id && item.parentId === targetParentId))
      : clipboard.ids;
    if (ids.length === 0) {
      showToast('info', t('Item sudah berada di folder ini.', 'The items are already in this folder.'));
      return;
    }

    try {
      const changed = await moveOrCopyItems(clipboard.mode, ids, targetParentId, clipboard.sharedItems);
      if (changed && clipboard.mode === 'move') setClipboard?.(current => current === clipboard ? null : current);
    } catch (error) {
      const remaining = clipboard.sharedItems && remainingSharedCopyItems(clipboard.sharedItems, error);
      if (remaining) setClipboard?.(current => current === clipboard
        ? { mode: 'copy', ids: remaining.map(item => item.nodeId), sharedItems: remaining } : current);
      showToast('error', error instanceof Error ? error.message : t('Gagal menempel item.', 'Could not paste items.'));
    }
  }, [clipboard, currentParentId, items, moveOrCopyItems, setClipboard, showToast, t]);

  const stageClipboard = useCallback((mode: 'move' | 'copy', ids: string[]) => {
    if (!setClipboard || !ids.length) return;
    setClipboard({ mode, ids });
    showToast('info', mode === 'move'
      ? t(`${ids.length} item dipotong. Buka folder tujuan dan tempel.`, `${ids.length} items cut. Open the destination folder and paste.`)
      : t(`${ids.length} item siap ditempel.`, `${ids.length} items ready to paste.`));
  }, [setClipboard, showToast, t]);

  useEffect(() => {
    setClipboardMenu(null);
  }, [selectionScope]);

  const handleContextMenu = (event: MouseEvent<HTMLDivElement>) => {
    const target = event.target;
    if (!(target instanceof Element) || !event.currentTarget.contains(target)
      || target.closest('input, textarea, select, [contenteditable], dialog')) return;
    const id = target.closest<HTMLElement>('[data-box-select-id]')?.dataset.boxSelectId;
    if (!id && !isSelectionBackground(event) && !target.closest('[data-drive-empty-folder]')) return;
    event.preventDefault();
    let ids: string[] = [];
    if (id) {
      ids = selectedIds.has(id) ? [...selectedIds] : [id];
      if (!selectedIds.has(id)) selectItem(id, 'single');
    }
    setActionMenu(null);
    const folderId = id && items.some(item => item.id === id && item.type === 'FOLDER') ? id : undefined;
    setClipboardMenu({ anchorRect: new DOMRect(event.clientX, event.clientY, 0, 0), ids, folderId });
  };

  useEffect(() => {
    const anyModalOpen =
      Boolean(actionMenu) || Boolean(clipboardMenu) ||
      Boolean(infoNode) ||
      Boolean(trashRequest) ||
      Boolean(previewNode) ||
      createFolderOpen ||
      createFileOpen ||
      duplicatesOpen ||
      Boolean(renamingNode) ||
      Boolean(sharingNode) ||
      pickerState.open;

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || anyModalOpen || document.querySelector('dialog[open], [aria-modal="true"]')) return;
      if (e.key === 'Escape' && cancelBoxSelection()) {
        clearSelection();
        return;
      }
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === 'INPUT' ||
          target.tagName === 'TEXTAREA' ||
          target.tagName === 'SELECT' ||
          target.isContentEditable)
      ) {
        return;
      }

      if (e.key === '/' && !e.ctrlKey && !e.metaKey && !e.altKey) {
        e.preventDefault();
        searchInputRef.current?.focus();
        return;
      }

      if (loading || error) return;

      const key = e.key.toLowerCase();
      const shortcut = (e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey;
      if (shortcut && key === 'v' && clipboard) {
        e.preventDefault();
        if (!e.repeat) void pasteItems();
        return;
      }
      if (shortcut && (key === 'x' || key === 'c') && selectedIds.size > 0 && setClipboard) {
        const textSelection = window.getSelection();
        if (textSelection && !textSelection.isCollapsed) return;
        e.preventDefault();
        if (!e.repeat) stageClipboard(key === 'x' ? 'move' : 'copy', [...selectedIds]);
        return;
      }

      if ((e.ctrlKey || e.metaKey) && key === 'a') {
        e.preventDefault();
        selectAll();
      } else if (e.key === 'F2' && selectedIds.size === 1) {
        e.preventDefault();
        const id = Array.from(selectedIds)[0];
        const targetNode = items.find((it) => it.id === id);
        if (targetNode) {
          setFormError('');
          setRenamingNode(targetNode);
          setRenameValue(targetNode.name);
        }
      } else if (e.key === 'Delete' && selectedIds.size > 0) {
        e.preventDefault();
        requestTrash(Array.from(selectedIds));
      } else if (e.key === 'Escape') {
        clearSelection();
        if (clipboard?.mode === 'move') setClipboard?.(null);
      }
    };

    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    t,
    items,
    selectedIds,
    clipboard,
    setClipboard,
    pasteItems,
    stageClipboard,
    clipboardMenu,
    selectAll,
    clearSelection,
    cancelBoxSelection,
    loading,
    error,
    trashRequest,
    actionMenu,
    infoNode,
    previewNode,
    createFolderOpen,
    createFileOpen,
    duplicatesOpen,
    renamingNode,
    sharingNode,
    pickerState.open,
  ]);

  const handleRenameSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const nextName = renameValue.trim();
    if (formInFlight.current || !renamingNode || !nextName) return;
    formInFlight.current = true;
    setSavingForm(true);
    setFormError('');
    try {
      await nodesApi.rename(renamingNode.id, nextName);
      setRenamingNode(null);
      showToast('success', t(`Nama diubah menjadi "${nextName}"`, `Renamed to "${nextName}"`));
      await fetchNodes();
    } catch (err) {
      setFormError(err instanceof ApiRequestError ? err.message : t('Gagal mengganti nama', "Could not rename"));
    } finally {
      formInFlight.current = false;
      setSavingForm(false);
    }
  };

  const confirmTrash = async () => {
    if (!trashRequest || trashInFlight.current) return;
    trashInFlight.current = true;
    setTrashing(true);
    try {
      if (trashRequest.duplicates) {
        const { trashedCount: trashed, skippedCount: skipped } = await nodesApi.trashDuplicates(trashRequest.duplicates);
        if (skipped) showToast('info', t(`${trashed} salinan dipindahkan. ${skipped} dilewati karena hasil pemeriksaan berubah.`, `${trashed} copies moved to Trash. ${skipped} skipped because the results changed.`));
        else showToast('info', t(`${trashed} salinan ekstra dipindahkan ke Sampah`, `${trashed} extra copies moved to Trash`));
        return;
      }
      const { trashedCount } = await nodesApi.trash(trashRequest.ids);
      if (trashRequest.ids.length === 1) {
        showToast('info', t(`${trashRequest.label} dipindahkan ke Sampah`, `Moved ${trashRequest.label} to Trash`));
      } else {
        showToast('info', t(`${trashedCount} item dipindahkan ke Sampah`, `Moved ${trashedCount} items to Trash`));
      }
    } catch (err) {
      const message = err instanceof ApiRequestError ? err.message : t('Pemindahan ke Sampah belum dapat dipastikan.', "Could not confirm the move to Trash.");
      showToast('error', t(`${message} Periksa kembali daftar item.`, `${message} Check the item list and try again.`));
    } finally {
      // The server may have moved some items even when a batch returns an error.
      fetchNodes();
      void scanDuplicates();
      setTrashRequest(null);
      setTrashing(false);
      trashInFlight.current = false;
    }
  };

  const openRename = (node: DriveNode) => {
    setFormError('');
    setRenameValue(node.name);
    setRenamingNode(node);
  };

  return (
    <div
      onPointerDownCapture={driveItemDrag.onPointerDownCapture}
      onDragStartCapture={driveItemDrag.onDragStartCapture}
      onDragEnd={driveItemDrag.onDragEnd}
      onDragEnter={handleDragEnter}
      onDragOver={driveItemDrag.onDragOver}
      onDragLeave={handleDragLeave}
      onDrop={(e) => void handleDrop(e)}
      {...boxSelectionHandlers}
      onClick={clearOnBackground}
      onContextMenu={handleContextMenu}
      className="workspace-page drive-workspace relative"
    >
      {box && <div className="drive-selection-box" style={box} aria-hidden="true" />}

      {/* Drag & Drop Full Overlay */}
      {isDraggingOver && (
        <div className="fixed inset-3 z-40 rounded-2xl border-2 border-dashed border-sky-500 bg-sky-50/95 dark:bg-sky-950/95 flex flex-col items-center justify-center pointer-events-none">
          <Upload className="w-12 h-12 text-sky-600 dark:text-sky-400 mb-2" />
          <p className="text-base font-semibold text-sky-900 dark:text-sky-100">
            {t("Lepaskan file atau folder di sini untuk mengunggah", "Drop files or folders here to upload")}
          </p>
          <p className="text-xs text-sky-700 dark:text-sky-300 mt-1">
            {t("Struktur folder dan subfolder akan dipertahankan.", "Your folder structure will be preserved.")}
          </p>
        </div>
      )}

      {readingFolders > 0 && <p role="status" className="text-sm text-[var(--muted)]">{t("Membaca isi folder…", "Reading folder contents…")}</p>}

      {/* Hidden File & Folder Inputs */}
      <input
        ref={fileInputRef}
        type="file"
        multiple
        className="hidden"
        onChange={(e) => {
          const list = extractInputFiles(e.target.files);
          if (list.length > 0) enqueueFiles(list, currentParentId);
          e.target.value = '';
        }}
      />
      <input
        ref={folderInputRef}
        type="file"
        multiple
        webkitdirectory=""
        className="hidden"
        onChange={(e) => {
          const list = extractInputFiles(e.target.files);
          if (list.length > 0) enqueueFiles(list, currentParentId);
          else showToast('info', t('Folder tidak berisi file. Seret folder kosong ke Drive untuk mengunggahnya.', "This folder contains no files. Drop an empty folder into Drive to upload it."));
          e.target.value = '';
        }}
      />

      <header className="drive-heading">
        <div className="min-w-0">
          {currentParentId && (
            <nav aria-label={t("Lokasi folder", "Folder location")} className="drive-path">
              <button type="button" data-drive-drop-folder="" data-drive-drop-active={dropFolder === ''} onClick={() => navigateFolder(null)}>{t("Drive Saya", "My Drive")}</button>
              {breadcrumbs.slice(0, -1).map((crumb) => (
                <span key={crumb.id}>
                  <ChevronRight aria-hidden="true" size={13} />
                  <button type="button" title={crumb.name} data-drive-drop-folder={crumb.id} data-drive-drop-active={dropFolder === crumb.id} onClick={() => navigateFolder(crumb.id)}>{crumb.name}</button>
                </span>
              ))}
            </nav>
          )}
          <h1 className="page-title">{currentParentId ? breadcrumbs.at(-1)?.name || 'Folder' : t('Drive Saya', "My Drive")}</h1>
        </div>
        <div className="drive-actions">
          <DriveCommandMenu label={t("Baru", "New")} icon={<Plus size={16} />}>
            <button type="button" onClick={() => { setFormError(''); setCreateFolderOpen(true); }}><FolderPlus size={16} />{t(" Folder baru", " New folder")}</button>
            <button type="button" onClick={() => { setFormError(''); setCreateFileOpen(true); }}><FilePlus2 size={16} />{t(" File teks", " Text file")}</button>
          </DriveCommandMenu>
          <DriveCommandMenu label={t("Unggah", "Upload")} icon={<Upload size={16} />} primary>
            <button type="button" onClick={() => fileInputRef.current?.click()}><Upload size={16} />{t("Unggah file", "Upload files")}</button>
            <button type="button" onClick={chooseFolder}><FolderUp size={16} />{t("Unggah folder", "Upload folder")}</button>
          </DriveCommandMenu>
        </div>
      </header>

      <section className="drive-tools" aria-label={t("Telusuri Drive", "Browse Drive")}>
        <div className="drive-tool-row">
          {searchSlot && createPortal(
            <div className="drive-search">
              <Search size={15} aria-hidden="true" className="shrink-0" />
              <input
                ref={searchInputRef}
                type="search"
                value={searchText}
                onChange={e => setSearchText(e.target.value)}
                placeholder={t("Cari file atau folder di Dikaricloud…", "Search files or folders in Dikaricloud…")}
                aria-label={t("Cari file atau folder", "Search files or folders")}
              />
              {searchText ? (
                <button
                  type="button"
                  onClick={() => {
                    setSearchText('');
                    searchInputRef.current?.focus();
                  }}
                  aria-label={t("Hapus pencarian", "Clear search")}
                  className="text-[var(--muted)] hover:text-[var(--ink)]"
                >
                  <X size={15} />
                </button>
              ) : (
                <kbd
                  aria-hidden="true"
                  className="hidden sm:inline-block mr-2 px-1.5 py-0.5 rounded bg-[var(--surface)] border border-[var(--rule)] font-mono text-[10px] text-[var(--muted)]"
                >
                  /
                </kbd>
              )}
            </div>, searchSlot
          )}
          <div className="drive-order" aria-label={t("Pengaturan tampilan", "View settings")}>
          <div className="flex items-center gap-1.5">
            <select
              aria-label={t("Urutkan berdasarkan", "Sort by")}
              value={sortBy}
              onChange={(e) => setSortBy(e.target.value as typeof sortBy)}
              className="h-9 rounded-lg border border-[var(--rule)] bg-[var(--surface)] px-2.5 text-xs font-medium"
            >
              <option value="name">{t("Nama", "Name")}</option>
              <option value="updatedAt">{t("Terakhir diubah", "Last modified")}</option>
              <option value="size">{t("Ukuran", "Size")}</option>
            </select>
            <button
              type="button"
              onClick={() => setSortOrder((o) => (o === 'asc' ? 'desc' : 'asc'))}
              aria-label={t("Balik urutan", "Reverse order")}
              title={sortOrder === 'asc' ? t('Urutan naik', "Ascending") : t('Urutan turun', "Descending")}
              className="grid size-9 place-items-center rounded-lg border border-[var(--rule)] bg-[var(--surface)] hover:bg-[var(--bg-subtle)]"
            >
              {sortOrder === 'asc' ? <ArrowDownAZ className="w-4 h-4" /> : <ArrowUpAZ className="w-4 h-4" />}
            </button>
          </div>

          <div className="inline-flex h-9 items-center rounded-lg border border-[var(--rule)] bg-[var(--surface)] p-0.5">
            <button
              type="button"
              onClick={() => toggleViewMode('grid')}
              aria-label={t("Tampilan kisi", "Grid view")}
              aria-pressed={viewMode === 'grid'}
              className={`inline-grid size-8 place-items-center rounded-md ${
                viewMode === 'grid'
                  ? 'action-primary'
                  : 'text-[var(--muted)] hover:text-[var(--ink)]'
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
                viewMode === 'list'
                  ? 'action-primary'
                  : 'text-[var(--muted)] hover:text-[var(--ink)]'
              }`}
            >
              <List className="w-4 h-4" />
            </button>
          </div>
          </div>
        </div>
        <div className="drive-filter-row">
          <div className="drive-filters" role="group" aria-label={t("Filter jenis file", "File type filters")}>
            {CATEGORIES.map(c => (
              <button key={c.id} type="button" onClick={() => setCategory(c.id)} aria-pressed={category === c.id}>{c.label}</button>
            ))}
          </div>
        </div>
      </section>

      <div className="selection-slot">
        <div className="drive-inventory" inert={selectedIds.size > 0 && !loading && !error}>
          <span aria-live="polite">{loading ? t('Memuat item…', "Loading items…") : error ? t('Daftar item', "Item list") : totalItems.toLocaleString(t('id-ID', 'en-US')) + (debouncedQuery || category ? t(' hasil', " results") : ' item')}</span>
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <label className="inline-flex min-h-10 cursor-pointer items-center gap-2">
              <input type="checkbox" checked={thumbnails} className="size-4 accent-[var(--accent-text)]"
                onChange={event => {
                  setThumbnails(event.target.checked);
                  localStorage.setItem('dikaricloud_thumbnails', event.target.checked ? 'on' : 'off');
                }} />
              {t("Tampilkan thumbnail", "Show thumbnails")}
            </label>
            <button
              type="button"
              onClick={openDuplicatesModal}
              className="min-h-8 px-2.5 rounded-lg border border-[var(--rule)] bg-[var(--paper)] hover:border-[var(--border-strong)] text-xs font-medium text-[var(--ink)] flex items-center gap-2 transition-colors"
            >
              <Layers size={14} className="text-[var(--accent)] shrink-0" />
              <span>{t("Periksa duplikat", "Check for duplicates")}</span>
            </button>
          </div>
        </div>

        {/* Batch Multi-Select Toolbar */}
        {!loading && !error && items.length > 0 && (
          <div inert={selectedIds.size === 0}>
            <SelectionToolbar count={selectedIds.size} onClear={clearSelection}
              selectAll={<button type="button" className="selection-clear" onClick={toggleSelectAll}
                aria-label={t("Pilih atau batalkan semua item di halaman ini", "Select or deselect all items on this page")}
                title={t("Pilih atau batalkan semua item di halaman ini", "Select or deselect all items on this page")}
                aria-pressed={selectedIds.size === items.length}>
                {selectedIds.size === items.length ? <CheckSquare aria-hidden className="size-4" /> : <Square aria-hidden className="size-4" />}
              </button>}>
              <a
                href={nodesApi.archiveUrl(Array.from(selectedIds))}
                onClick={() => showToast('info', t(`Mengunduh ${selectedIds.size} item sebagai ZIP…`, `Downloading ${selectedIds.size} items as a ZIP…`))}
                className="selection-action"
              >
                <Download className="w-3.5 h-3.5" />{t(" Unduh ZIP", " Download ZIP")}
              </a>
              <button
                type="button"
                onClick={() => setPickerState({ open: true, mode: 'move', ids: Array.from(selectedIds) })}
                className="selection-action"
              >
                <FolderInput className="w-3.5 h-3.5" />{t(" Pindahkan", " Move")}
              </button>
              <button
                type="button"
                onClick={() => setPickerState({ open: true, mode: 'copy', ids: Array.from(selectedIds) })}
                className="selection-action"
              >
                <Copy className="w-3.5 h-3.5" />{t(" Salin", " Copy")}
              </button>
              <button
                type="button"
                onClick={() => requestTrash(Array.from(selectedIds))}
                className="selection-action selection-danger"
              >
                <Trash2 className="w-3.5 h-3.5" />{t(" Ke Sampah", " Move to Trash")}
              </button>
            </SelectionToolbar>
          </div>
        )}
      </div>

      {/* Main Content States */}
      {loading ? (
        <div className={viewMode === 'list' ? 'flex flex-col gap-2' : 'drive-grid'} aria-busy="true">
          {Array.from({ length: 8 }).map((_, i) => (
            <div key={i} className={`${viewMode === 'list' ? 'h-11' : 'h-36'} rounded-md bg-zinc-200/70 dark:bg-zinc-800/80 motion-safe:animate-pulse`} />
          ))}
        </div>
      ) : error ? (
        <div className="rounded-xl border border-rose-200 bg-rose-50/70 p-6 text-center space-y-3 dark:border-rose-900/80 dark:bg-rose-950/40">
          <p className="text-sm text-rose-700 dark:text-rose-300">{error}</p>
          <button
            type="button"
            onClick={() => void fetchNodes()}
            className="px-4 py-2 rounded-lg bg-rose-600 text-white text-xs font-medium"
          >
            {t("Coba lagi", "Try again")}
          </button>
        </div>
      ) : items.length === 0 ? (
        <div className="border-y border-[var(--rule)]" data-drive-empty-folder>
          <CollectionEmpty
            icon={debouncedQuery || category ? <Search className="size-6" /> : <Upload className="size-6" />}
            title={debouncedQuery || category ? t('Tidak ada item yang cocok', "No matching items") : t('Folder ini masih kosong', "This folder is empty")}
            action={debouncedQuery || category ? (
              <button
                type="button"
                className="rounded-lg border border-zinc-300 dark:border-zinc-700 px-3 py-2 text-xs font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800"
                onClick={() => {
                  setSearchText('');
                  setDebouncedQuery('');
                  setCategory('');
                }}
              >
                {t("Tampilkan semua item", "Show all items")}
              </button>
            ) : undefined}
          >
            {debouncedQuery || category ? t('Coba kata kunci atau kategori lain.', "Try a different search term or category.") : t('Tarik file atau folder ke sini untuk mengunggahnya.', "Drag files or folders here to upload them.")}
          </CollectionEmpty>
        </div>
      ) : viewMode === 'grid' ? (
        /* GRID VIEW */
        <div className="drive-grid" data-selection-background>
          {items.map((node) => {
            const isSelected = selectedIds.has(node.id);
            const select = (mode: SelectionMode) => selectItem(node.id, mode);
            const open = () => openItem(node);
            return (
              <div
                key={node.id}
                draggable
                data-box-select-id={node.id}
                data-drive-cut={cutIds.has(node.id)}
                data-drive-drop-folder={node.type === 'FOLDER' ? node.id : undefined}
                data-drive-drop-active={dropFolder === node.id}
                {...itemSurface(select, open)}
                className={`drive-tile group relative flex flex-col rounded-xl border overflow-hidden transition ${
                  isSelected
                    ? 'border-[var(--accent)] bg-[var(--bg-selected)]'
                    : 'border-[var(--rule)] bg-[var(--surface)] hover:border-[var(--border-strong)]'
                }`}
              >
                {/* Select Checkbox */}
                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation();
                    select(itemSelectionMode(e, 'toggle'));
                  }}
                  aria-label={t(`Pilih ${node.name}`, `Select ${node.name}`)}
                  aria-pressed={isSelected}
                  className={`absolute top-1.5 left-1.5 z-10 grid size-7 place-items-center rounded-md bg-[var(--surface)]/90 transition ${
                    isSelected ? 'text-[var(--accent-text)]' : 'drive-tile-checkbox text-[var(--muted)] hover:text-[var(--ink)]'
                  }`}
                >
                  {isSelected ? <CheckSquare className="w-4 h-4" /> : <Square className="w-4 h-4" />}
                </button>

                {node.isShared && (
                  <span
                    title={t("Memiliki tautan berbagi aktif", "Has an active sharing link")}
                    className="absolute top-2 right-2 z-10 p-1 rounded-md bg-[var(--accent)] text-white shadow-xs"
                  >
                    <Link2 className="w-3 h-3" />
                  </span>
                )}

                {/* Visual Thumbnail or Icon Area */}
                <button
                  type="button"
                  draggable
                  data-drive-drag-handle
                  {...itemActivation(select, open)}
                  aria-label={t(`Buka ${node.name}`, `Open ${node.name}`)}
                  className="drive-thumbnail h-28 w-full flex items-center justify-center overflow-hidden bg-[var(--paper)] border-b border-[var(--rule)]"
                >
                  <FileVisual node={node} thumbnails={thumbnails} large />
                </button>

                {/* Metadata + Quick Actions */}
                <div className="p-3 flex flex-col gap-1.5">
                  <button
                    type="button"
                    draggable
                    data-drive-drag-handle
                    {...itemActivation(select, open)}
                    className="text-left text-sm font-semibold truncate"
                    title={node.name}
                  >
                    {node.name}
                  </button>
                  <div className="flex items-center justify-between text-[11px] tabular-nums text-[var(--muted)]">
                    <span>{node.type === 'FOLDER' ? 'Folder' : formatBytes(node.sizeBytes)}</span>
                    <span>{formatShortDate(node.updatedAt)}</span>
                  </div>

                  <div className="flex items-center justify-end gap-0.5 pt-1 border-t border-[var(--rule)]">
                    <button
                      type="button"
                      onClick={() => void handleToggleStar(node)}
                      title={node.isStarred ? t('Hapus dari favorit', "Remove from Starred") : t('Tandai favorit', "Add to Starred")}
                      aria-label={t(`Favorit ${node.name}`, `Starred status for ${node.name}`)}
                      aria-pressed={node.isStarred}
                      className={`inline-grid size-8 place-items-center rounded-md hover:bg-[var(--bg-subtle)] ${
                        node.isStarred ? 'text-[var(--warning)]' : 'text-[var(--muted)] hover:text-[var(--warning)]'
                      }`}
                    >
                      <Star className={`size-4 ${node.isStarred ? 'fill-current' : ''}`} />
                    </button>
                    <a
                      href={nodesApi.downloadUrl(node.id)}
                      onClick={() => showToast('info', t(`Mengunduh "${node.name}"…`, `Downloading "${node.name}"…`))}
                      title={t("Unduh", "Download")}
                      aria-label={t(`Unduh ${node.name}`, `Download ${node.name}`)}
                      className="inline-grid size-8 place-items-center rounded-md text-[var(--muted)] hover:bg-[var(--bg-subtle)] hover:text-[var(--ink)]"
                    >
                      <Download className="size-4" />
                    </a>
                    <button
                      type="button"
                      onClick={(e) => {
                        const rect = e.currentTarget.getBoundingClientRect();
                        setActionMenu((prev) => (prev?.node.id === node.id ? null : { node, anchorRect: rect }));
                      }}
                      aria-label={t(`Tindakan untuk ${node.name}`, `Actions for ${node.name}`)}
                      aria-haspopup="menu"
                      aria-expanded={actionMenu?.node.id === node.id}
                      title={t("Tindakan lainnya", "More actions")}
                      className="inline-grid size-8 place-items-center rounded-md text-[var(--muted)] hover:bg-[var(--bg-subtle)] hover:text-[var(--ink)]"
                    >
                      <MoreHorizontal className="size-4" />
                    </button>
                  </div>
                </div>
              </div>
            );
          })}
        </div>
      ) : (
        /* LIST VIEW */
        <div className="drive-catalog file-catalog overflow-x-auto" data-selection-background>
          <table className="data-table drive-file-table w-full table-fixed text-left text-xs">
            <thead className="border-b border-[var(--rule)] text-[var(--muted)] bg-[var(--paper)]">
              <tr>
                <th scope="col" className="w-10 ps-0 pe-1 py-2">
                  <button type="button" onClick={toggleSelectAll} aria-label={t("Pilih semua di halaman ini", "Select all on this page")} aria-pressed={selectedIds.size === items.length}>
                    {selectedIds.size === items.length && items.length > 0 ? (
                      <CheckSquare className="w-4 h-4 text-[var(--accent-text)]" />
                    ) : (
                      <Square className="w-4 h-4" />
                    )}
                  </button>
                </th>
                <th scope="col" className="drive-name-cell py-2.5 font-semibold"><span className="table-name-label">{t("Nama", "Name")}</span></th>
                <th scope="col" className="table-metric drive-size-cell py-2.5 font-semibold hidden sm:table-cell">{t("Ukuran", "Size")}</th>
                <th scope="col" className="drive-modified-cell py-2.5 font-semibold hidden md:table-cell">{t("Diubah", "Modified")}</th>
                <th scope="col" className="table-action-cell py-2.5 font-semibold">{t("Aksi", "Actions")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--rule)]">
              {items.map((node) => {
                const isSelected = selectedIds.has(node.id);
                const select = (mode: SelectionMode) => selectItem(node.id, mode);
                const open = () => openItem(node);
                return (
                  <tr
                    key={node.id}
                    draggable
                    data-box-select-id={node.id}
                    data-drive-cut={cutIds.has(node.id)}
                    data-drive-drop-folder={node.type === 'FOLDER' ? node.id : undefined}
                    data-drive-drop-active={dropFolder === node.id}
                    {...itemSurface(select, open)}
                    className={`transition-colors ${
                      isSelected ? 'bg-[var(--bg-selected)]' : 'hover:bg-[var(--paper)]'
                    }`}
                  >
                    <td>
                      <button
                        type="button"
                        onClick={(e) => select(itemSelectionMode(e, 'toggle'))}
                        aria-label={t(`Pilih ${node.name}`, `Select ${node.name}`)}
                        aria-pressed={isSelected}
                      >
                        {isSelected ? (
                          <CheckSquare className="w-4 h-4 text-[var(--accent-text)]" />
                        ) : (
                          <Square className="w-4 h-4 text-[var(--muted)]" />
                        )}
                      </button>
                    </td>
                    <td className="drive-name-cell py-1">
                      <button
                        type="button"
                        draggable
                        data-drive-drag-handle
                        {...itemActivation(select, open)}
                        title={node.name} className="drive-row-name table-name-content flex items-center gap-2.5 w-full text-left"
                      >
                        <span className="table-name-icon"><FileVisual node={node} thumbnails={thumbnails} /></span>
                        <span className="min-w-0">
                          <span className="block truncate text-sm font-semibold">{node.name}</span>
                          <span className="file-row-meta block md:hidden">
                            <span className="sm:hidden">{node.type === 'FOLDER' ? 'Folder' : formatBytes(node.sizeBytes)} · </span>{formatShortDate(node.updatedAt)}
                          </span>
                        </span>
                        {node.isShared && (
                          <Link2 size={14} aria-label={t("Dibagikan", "Shared")} className="shrink-0 text-[var(--accent-text)]" />
                        )}
                      </button>
                    </td>
                    <td className="table-metric drive-size-cell py-2.5 text-[var(--muted)] hidden sm:table-cell whitespace-nowrap">
                      {node.type === 'FOLDER' ? '—' : formatBytes(node.sizeBytes)}
                    </td>
                    <td className="drive-modified-cell py-2.5 text-[var(--muted)] hidden md:table-cell whitespace-nowrap">
                      {formatShortDate(node.updatedAt)}
                    </td>
                    <td className="table-action-cell py-1 whitespace-nowrap">
                      <div className="drive-row-actions">
                        <button type="button" className="drive-quick-extra drive-reveal-action drive-row-action"
                          onClick={() => setSharingNode(node)} title={t("Bagikan", "Share")}
                          aria-label={t(`Bagikan ${node.name}`, `Share ${node.name}`)}>
                          <UserPlus aria-hidden className="size-4" />
                        </button>
                        <a className="drive-quick-extra drive-reveal-action drive-row-action" href={nodesApi.downloadUrl(node.id)}
                          title={t("Unduh", "Download")} aria-label={t(`Unduh ${node.name}`, `Download ${node.name}`)}
                          onClick={() => showToast('info', t(`Mengunduh “${node.name}”…`, `Downloading “${node.name}”…`))}>
                          <Download aria-hidden className="size-4" />
                        </a>
                        <button type="button" className="drive-quick-extra drive-reveal-action drive-row-action"
                          onClick={() => openRename(node)} title={t("Ganti nama", "Rename")}
                          aria-label={t(`Ganti nama ${node.name}`, `Rename ${node.name}`)}>
                          <Pencil aria-hidden className="size-4" />
                        </button>
                        <button
                          type="button"
                          onClick={() => void handleToggleStar(node)}
                          title={node.isStarred ? t('Hapus dari favorit', "Remove from Starred") : t('Tandai favorit', "Add to Starred")}
                          aria-label={t(`Favorit ${node.name}`, `Starred status for ${node.name}`)}
                          aria-pressed={node.isStarred}
                          className={`drive-row-action drive-reveal-action ${
                            node.isStarred ? 'text-[var(--warning)]' : 'text-[var(--muted)] hover:text-[var(--warning)]'
                          }`}
                        >
                          <Star className={`size-4 ${node.isStarred ? 'fill-current' : ''}`} />
                        </button>
                        <button
                          type="button"
                          onClick={(e) => {
                            const rect = e.currentTarget.getBoundingClientRect();
                            setActionMenu((prev) => (prev?.node.id === node.id ? null : { node, anchorRect: rect }));
                          }}
                          title={t("Tindakan lainnya", "More actions")}
                          aria-label={t(`Tindakan untuk ${node.name}`, `Actions for ${node.name}`)}
                          aria-haspopup="menu"
                          aria-expanded={actionMenu?.node.id === node.id}
                          className="drive-row-action"
                        >
                          <MoreHorizontal className="size-4" />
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

      {!loading && !error && <PageNavigation page={page} totalPages={totalPages} onChange={setPage} />}

      {/* Create Folder Modal */}
      {createFolderOpen && (
        <DriveDialog titleId="create-folder-title" width="max-w-sm" busy={savingForm} onCancel={() => setCreateFolderOpen(false)}>
          <form
            onSubmit={(e) => void handleCreateFolder(e)}
            className="p-5 space-y-4"
          >
            <h2 id="create-folder-title" className="text-base font-semibold">{t("Buat folder baru", "Create a new folder")}</h2>
            <input
              type="text"
              disabled={savingForm}
              required
              autoFocus
              aria-label={t("Nama folder", "Folder name")}
              value={newFolderName}
              onChange={(e) => setNewFolderName(e.target.value)}
              placeholder={t("Nama folder", "Folder name")}
              className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
            />
            {formError && <p role="alert" className="text-sm text-rose-700 dark:text-rose-400">{formError}</p>}
            <div className="flex justify-end gap-2">
              <button
                type="button"
                disabled={savingForm}
                onClick={() => setCreateFolderOpen(false)}
                className="px-3.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs font-medium"
              >
                {t("Batal", "Cancel")}
              </button>
              <button
                type="submit"
                disabled={savingForm || !newFolderName.trim()}
                className="disabled:opacity-50 px-4 py-1.5 rounded-lg action-primary text-xs font-medium"
              >
                {t("Buat folder", "Create folder")}
              </button>
            </div>
          </form>
        </DriveDialog>
      )}

      {/* Rename Modal */}
      {renamingNode && (
        <DriveDialog titleId="rename-title" width="max-w-sm" busy={savingForm} onCancel={() => setRenamingNode(null)}>
          <form
            onSubmit={(e) => void handleRenameSubmit(e)}
            className="p-5 space-y-4"
          >
            <h2 id="rename-title" className="text-base font-semibold">{t("Ganti nama", "Rename")}</h2>
            <input
              type="text"
              disabled={savingForm}
              required
              autoFocus
              aria-label={t("Nama baru", "New name")}
              value={renameValue}
              onChange={(e) => setRenameValue(e.target.value)}
              className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
            />
            {formError && <p role="alert" className="text-sm text-rose-700 dark:text-rose-400">{formError}</p>}
            <div className="flex justify-end gap-2">
              <button
                type="button"
                disabled={savingForm}
                onClick={() => setRenamingNode(null)}
                className="px-3.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs font-medium"
              >
                {t("Batal", "Cancel")}
              </button>
              <button
                type="submit"
                disabled={savingForm || !renameValue.trim()}
                className="disabled:opacity-50 px-4 py-1.5 rounded-lg action-primary text-xs font-medium"
              >
                {t("Simpan", "Save")}
              </button>
            </div>
          </form>
        </DriveDialog>
      )}

      {pickerState.open && <FolderPickerModal
        mode={pickerState.mode}
        excludedIds={new Set(pickerState.ids)}
        onClose={() => setPickerState((s) => ({ ...s, open: false }))}
        onConfirm={target => moveOrCopyItems(pickerState.mode, pickerState.ids, target)}
      />}

      <ShareModal
        node={sharingNode}
        onClose={() => setSharingNode(null)}
        onChanged={() => void fetchNodes()}
      />

      {/* Create Text / Markdown File Modal */}
      {createFileOpen && (
        <DriveDialog titleId="create-file-title" width="max-w-lg" busy={savingForm} onCancel={() => setCreateFileOpen(false)}>
          <form
            onSubmit={(e) => void handleCreateFile(e)}
            className="p-5 space-y-4"
          >
            <h2 id="create-file-title" className="text-base font-semibold">{t("Buat file teks / Markdown", "Create a text or Markdown file")}</h2>
            <div>
              <label htmlFor="new-file-name" className="block text-xs font-medium mb-1">{t("Nama file", "File name")}</label>
              <input
                type="text"
                disabled={savingForm}
                required
                autoFocus
                id="new-file-name"
                value={newFileName}
                onChange={(e) => setNewFileName(e.target.value)}
                placeholder="catatan.md"
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
              />
            </div>
            <div>
              <label htmlFor="new-file-content" className="block text-xs font-medium mb-1">{t("Isi awal (opsional)", "# New note…")}</label>
              <textarea
                rows={7}
                disabled={savingForm}
                id="new-file-content"
                value={newFileContent}
                onChange={(e) => setNewFileContent(e.target.value)}
                placeholder={t("# Catatan baru…", "Initial contents (optional)")}
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 font-mono text-xs"
              />
            </div>
            {formError && <p role="alert" className="text-sm text-rose-700 dark:text-rose-400">{formError}</p>}
            <div className="flex justify-end gap-2">
              <button
                type="button"
                disabled={savingForm}
                onClick={() => setCreateFileOpen(false)}
                className="px-3.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs font-medium"
              >
                {t("Batal", "Cancel")}
              </button>
              <button
                type="submit"
                disabled={savingForm || !newFileName.trim()}
                className="disabled:opacity-50 px-4 py-1.5 rounded-lg action-primary text-xs font-medium"
              >
                {t("Simpan file", "Save file")}
              </button>
            </div>
          </form>
        </DriveDialog>
      )}

      {/* Duplicate File Detector Modal */}
      {duplicatesOpen && (
        <DriveDialog titleId="duplicates-title" width="max-w-2xl" onCancel={closeDuplicatesModal}>
          <section className="duplicate-panel">
            <header className="px-5 py-4 border-b border-[var(--rule)] flex items-start justify-between gap-4 shrink-0">
              <div className="min-w-0">
                <h2 id="duplicates-title" className="text-[17px] font-bold tracking-[-0.02em] text-[var(--ink)]">
                  {t("File duplikat", "Duplicate files")}
                </h2>
                {!loadingDuplicates && !duplicateError && duplicateGroups.length > 0 && (
                  <p className="mt-0.5 text-[12.5px] text-[var(--muted)]">
                    {t("Ukuran salinan ekstra", "Size of extra copies")}{' '}
                    <strong className="font-mono font-semibold text-[var(--ink)]">
                      {formatBytes(duplicateWastedBytes)}
                    </strong>
                    <span className="hidden sm:inline text-[var(--muted)]">
                      {' '}{t("· Klik baris file untuk memilih yang dipertahankan", "· Select a file to keep that copy")}
                    </span>
                  </p>
                )}
              </div>
              <button
                type="button"
                className="rail-icon shrink-0"
                onClick={closeDuplicatesModal}
                aria-label={t("Tutup pemeriksaan duplikat", "Close duplicate check")}
              >
                <X size={18} />
              </button>
            </header>

            <div className="duplicate-body" aria-busy={loadingDuplicates}>
              {loadingDuplicates ? (
                <p role="status" className="py-10 text-center text-sm text-[var(--muted)]">
                  {t("Memeriksa file dengan isi yang sama…", "Checking for files with identical contents…")}
                </p>
              ) : duplicateError ? (
                <div className="rounded-xl border border-[var(--danger-border)] bg-[var(--danger-bg)] p-5 text-center space-y-3">
                  <p role="alert" className="text-sm text-[var(--danger)]">{duplicateError}</p>
                  <button
                    type="button"
                    className="h-9 px-4 rounded-lg border border-[var(--rule)] bg-[var(--surface)] hover:bg-[var(--bg-subtle)] text-[13px] font-medium text-[var(--ink)]"
                    onClick={() => void scanDuplicates()}
                  >
                    {t("Coba lagi", "Try again")}
                  </button>
                </div>
              ) : duplicateGroups.length === 0 ? (
                <div
                  role="status"
                  className="rounded-xl border border-[var(--rule)] bg-[var(--surface)] py-12 px-6 text-center flex flex-col items-center gap-3"
                >
                  <span className="grid size-11 place-items-center rounded-full bg-[var(--success-bg)] text-[var(--success)] border border-[var(--success-border)]">
                    <Check size={20} strokeWidth={2.25} />
                  </span>
                  <p className="text-sm font-medium text-[var(--ink)]">{t("Tidak ada file duplikat tersisa", "No duplicate files remain")}</p>
                </div>
              ) : (
                <div className="space-y-3.5">
                  {duplicateGroups.map(group => (
                    <div
                      key={group.sha256}
                      className="rounded-xl border border-[var(--rule)] bg-[var(--surface)] overflow-hidden"
                    >
                      <div className="px-4 py-2.5 bg-[var(--paper)] border-b border-[var(--rule)] flex flex-wrap items-center justify-between gap-2 text-[11.5px]">
                        <span className="font-mono text-[var(--muted)]">
                          SHA256:{' '}
                          <span className="text-[var(--text-secondary)]" title={group.sha256}>
                            {group.sha256.slice(0, 16)}…
                          </span>
                        </span>
                        <span className="text-[var(--muted)] tabular-nums">
                          <strong className="font-semibold text-[var(--ink)]">{group.count}{t(" salinan", " copies")}</strong>
                          {t(' · Ekstra ', " · Extra ")}
                          <strong className="font-mono font-semibold text-[var(--ink)]">
                            {formatBytes(group.wastedBytes)}
                          </strong>
                        </span>
                      </div>
                      <div
                        className="divide-y divide-[var(--rule)]"
                        role="radiogroup"
                        aria-label={t(`Pilih salinan untuk SHA-256 ${group.sha256.slice(0, 16)}`, `Choose the copy to keep for SHA-256 ${group.sha256.slice(0, 16)}`)}
                      >
                        {group.files.map(file => {
                          const kept = file.id === keeperIds[group.sha256];
                          return (
                            <button
                              key={file.id}
                              type="button"
                              role="radio"
                              aria-checked={kept}
                              onClick={() =>
                                setKeeperIds(previous => ({ ...previous, [group.sha256]: file.id }))
                              }
                              className="w-full px-4 py-2.5 flex items-center justify-between gap-3 text-left hover:bg-[var(--bg-subtle)] transition-colors focus-visible:outline-offset-[-2px]"
                            >
                              <span className="flex items-center gap-2.5 min-w-0">
                                <span
                                  aria-hidden="true"
                                  className="w-2 h-2 rounded-full shrink-0"
                                  style={{ backgroundColor: kept ? 'var(--success)' : 'var(--danger)' }}
                                />
                                <span
                                  className={`font-mono text-xs truncate ${
                                    kept ? 'font-medium text-[var(--ink)]' : 'text-[var(--text-secondary)]'
                                  }`}
                                  title={'/' + file.relPath}
                                >
                                  /{file.relPath}
                                </span>
                              </span>
                              <span
                                className={`px-2 py-0.5 rounded-md text-[11px] font-semibold shrink-0 border ${
                                  kept
                                    ? 'bg-[var(--success-bg)] text-[var(--success)] border-[var(--success-border)]'
                                    : 'bg-[var(--danger-bg)] text-[var(--danger)] border-[var(--danger-border)]'
                                }`}
                              >
                                {kept ? t('Dipertahankan', "Keep") : t('Ke Sampah', "Move to Trash")}
                              </span>
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>

            <footer className="px-5 py-3.5 border-t border-[var(--rule)] bg-[var(--surface)] flex flex-wrap items-center justify-between gap-3 shrink-0">
              <button
                type="button"
                disabled={loadingDuplicates || Boolean(duplicateError) || duplicateGroups.length === 0}
                onClick={requestDuplicateCleanup}
                className="inline-flex items-center gap-2 h-9 px-4 rounded-lg bg-[var(--danger)] hover:bg-[var(--danger-hover)] dark:bg-rose-700 dark:hover:bg-rose-600 text-white text-[13px] font-medium disabled:opacity-45 transition-colors"
              >
                <Trash2 size={15} />
                {t("Pindahkan salinan ekstra ke Sampah", "Move extra copies to Trash")}
              </button>
              <button
                type="button"
                onClick={closeDuplicatesModal}
                className="h-9 px-4 rounded-lg border border-[var(--rule)] bg-[var(--surface)] hover:bg-[var(--bg-subtle)] text-[13px] font-medium text-[var(--ink)] transition-colors"
              >
                {t("Tutup", "Close")}
              </button>
            </footer>
          </section>
        </DriveDialog>
      )}

      {clipboardMenu && <ItemActionsDialog
        anchorRect={clipboardMenu.anchorRect}
        atPointer
        clipboard={{
          cut: clipboardMenu.ids.length ? () => stageClipboard('move', clipboardMenu.ids) : undefined,
          copy: clipboardMenu.ids.length ? () => stageClipboard('copy', clipboardMenu.ids) : undefined,
          paste: clipboard ? () => void pasteItems(clipboardMenu.folderId ?? currentParentId) : undefined,
        }}
        onClose={() => setClipboardMenu(null)}
      />}

      {transferConflicts && <TransferConflictDialog conflicts={transferConflicts} onChoice={chooseConflict} />}

      {actionMenu && (
        <ItemActionsDialog
          node={actionMenu.node}
          anchorRect={actionMenu.anchorRect}
          onClose={() => setActionMenu(null)}
          onInfo={() => setInfoNode(actionMenu.node)}
          onRename={() => openRename(actionMenu.node)}
          onShare={() => setSharingNode(actionMenu.node)}
          onTransfer={mode => setPickerState({ open: true, mode, ids: [actionMenu.node.id] })}
          onTrash={() => requestTrash([actionMenu.node.id])}
        />
      )}

      {infoNode && <ItemInfoDialog node={infoNode} onClose={() => setInfoNode(null)} />}

      {trashRequest && <ConfirmDialog
        title={t("Pindahkan ke Sampah?", "Move to Trash?")}
        description={<>
          {trashRequest.label}{t(" akan dipindahkan ke Sampah. Anda dapat memulihkannya dari sana.", " will be moved to Trash. You can restore it from there.")}
          {trashRequest.paths && trashRequest.paths.length > 0 && (
            <ul className="mt-3 max-h-36 overflow-y-auto border-t pt-2 font-mono text-xs">
              {trashRequest.paths.map(path => <li key={path} className="break-all py-1">/{path}</li>)}
            </ul>
          )}
        </>}
        confirmLabel={t("Pindahkan ke Sampah", "Move to Trash")}
        busy={trashing}
        danger
        onCancel={() => { if (!trashInFlight.current) setTrashRequest(null); }}
        onConfirm={() => void confirmTrash()}
      />}

      <PreviewModal
        item={previewNode}
        streamUrl={previewNode ? nodesApi.streamUrl(previewNode.id) : ''}
        downloadUrl={previewNode ? nodesApi.downloadUrl(previewNode.id) : undefined}
        loadTextPreview={() =>
          previewNode ? nodesApi.fetchPreviewText(previewNode.id) : Promise.resolve({ text: '', truncated: false })
        }
        onSaveText={
          previewNode
            ? async (newContent, expectedSha256) => {
                const updated = await nodesApi.updateContent(previewNode.id, newContent, expectedSha256);
                setPreviewNode(updated);
                showToast('success', t(`${updated.name} berhasil disimpan`, `Saved ${updated.name}`));
                await refreshUser();
                await fetchNodes();
                return updated.sha256;
              }
            : undefined
        }
        onClose={() => setPreviewNode(null)}
        onPrev={previewIdx > 0 ? () => setPreviewNode(fileItems[previewIdx - 1]) : undefined}
        onNext={
          previewIdx >= 0 && previewIdx < fileItems.length - 1
            ? () => setPreviewNode(fileItems[previewIdx + 1])
            : undefined
        }
      />
    </div>
  );
}
