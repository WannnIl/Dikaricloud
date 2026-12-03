import { useCallback, useContext, useEffect, useMemo, useRef, useState, type DragEvent, type FormEvent } from 'react';
import { createPortal } from 'react-dom';
import { WorkspaceSearchSlot } from '../components/layout/AppShell';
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
  Search,
  Square,
  Star,
  Trash2,
  Upload,
  X,
} from 'lucide-react';
import { ApiRequestError, nodesApi } from '../api/client';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { CollectionEmpty } from '../components/layout/CollectionLayout';
import { FileVisual } from '../components/drive/FileVisual';
import { DriveCommandMenu } from '../components/drive/DriveCommandMenu';
import { ItemInfoDialog } from '../components/drive/ItemInfoDialog';
import { DriveDialog } from '../components/drive/DriveDialog';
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
import { formatBytes, formatShortDate } from '../utils/format';

const CATEGORIES = [
  { id: '', label: 'Semua' },
  { id: 'starred', label: 'Favorit' },
  { id: 'folder', label: 'Folder' },
  { id: 'image', label: 'Gambar' },
  { id: 'video', label: 'Video' },
  { id: 'audio', label: 'Audio' },
  { id: 'doc', label: 'Dokumen' },
  { id: 'archive', label: 'Arsip' },
];

export function DrivePage() {
  const searchSlot = useContext(WorkspaceSearchSlot);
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

  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [isDraggingOver, setIsDraggingOver] = useState(false);
  const dragDepthRef = useRef(0);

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
  const [duplicatesScanned, setDuplicatesScanned] = useState(false);
  const [duplicateGroups, setDuplicateGroups] = useState<DuplicateGroup[]>([]);
  const [keeperIds, setKeeperIds] = useState<Record<string, string>>({});
  const [duplicateWastedBytes, setDuplicateWastedBytes] = useState(0);
  const [loadingDuplicates, setLoadingDuplicates] = useState(false);
  const [duplicateError, setDuplicateError] = useState('');
  const duplicateScan = useRef(0);
  const [actionMenu, setActionMenu] = useState<{ node: DriveNode; anchorRect: DOMRect } | null>(null);
  const [trashRequest, setTrashRequest] = useState<{ ids: string[]; label: string; duplicates?: boolean; paths?: string[] } | null>(null);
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

  useEffect(() => {
    duplicatesOpenRef.current = duplicatesOpen;
  }, [duplicatesOpen]);

  const scanDuplicates = useCallback(async ({ silent = false }: { silent?: boolean } = {}) => {
    const request = ++duplicateScan.current;
    if (!silent) {
      setLoadingDuplicates(true);
      setDuplicateError('');
    }
    try {
      const res = await nodesApi.duplicates();
      if (request !== duplicateScan.current) return;
      setDuplicateGroups(res.groups);
      setDuplicateWastedBytes(res.totalWastedBytes);
      setDuplicatesScanned(true);
      if (!silent || !duplicatesOpenRef.current) {
        setKeeperIds(previous => {
          const next: Record<string, string> = {};
          for (const group of res.groups) {
            const chosen = group.files.find(file => file.id === previous[group.sha256]) ?? group.files[0];
            if (chosen) next[group.sha256] = chosen.id;
          }
          return next;
        });
      } else {
        setKeeperIds(previous => {
          let changed = false;
          const next = { ...previous };
          for (const group of res.groups) {
            if (!group.files.some(file => file.id === next[group.sha256]) && group.files[0]) {
              next[group.sha256] = group.files[0].id;
              changed = true;
            }
          }
          return changed ? next : previous;
        });
      }
    } catch (err) {
      if (request === duplicateScan.current && !silent) {
        setDuplicateError(err instanceof ApiRequestError ? err.message : 'Gagal memeriksa duplikat.');
      }
    } finally {
      if (request === duplicateScan.current) setLoadingDuplicates(false);
    }
  }, []);

  useEffect(() => {
    void scanDuplicates({ silent: true });
    return () => {
      duplicateScan.current += 1;
    };
  }, [scanDuplicates]);

  // Debounce search input
  useEffect(() => {
    const t = window.setTimeout(() => setDebouncedQuery(searchText.trim()), 250);
    return () => window.clearTimeout(t);
  }, [searchText]);

  const { items, setItems, breadcrumbs, loading, error, refresh: fetchNodes, page, totalPages, totalItems, setPage } =
    useNodePage({ parentId: currentParentId, q: debouncedQuery, type: category, sortBy, sortOrder });

  useEffect(() => {
    setSelectedIds(new Set());
  }, [currentParentId, debouncedQuery, category, sortBy, sortOrder, page]);

  useEffect(() => {
    return onUploadCompleteSubscribe(() => {
      void fetchNodes();
      void scanDuplicates({ silent: true });
    });
  }, [fetchNodes, onUploadCompleteSubscribe, scanDuplicates]);

  useEffect(() => {
    const visible = new Set(items.map(item => item.id));
    setSelectedIds(previous => {
      const remaining = [...previous].filter(id => visible.has(id));
      return remaining.length === previous.size ? previous : new Set(remaining);
    });
  }, [items]);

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

  const toggleSelect = (id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const toggleSelectAll = () => {
    if (selectedIds.size === items.length) {
      setSelectedIds(new Set());
    } else {
      setSelectedIds(new Set(items.map((it) => it.id)));
    }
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

  // Drag & Drop Handlers
  const handleDragEnter = (e: DragEvent) => {
    e.preventDefault();
    dragDepthRef.current += 1;
    if (e.dataTransfer.types.includes('Files')) {
      setIsDraggingOver(true);
    }
  };

  const handleDragLeave = (e: DragEvent) => {
    e.preventDefault();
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
        showToast('error', 'Folder gagal dibaca. Periksa izin akses, lalu pilih atau seret folder kembali.');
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

  const handleDrop = (e: DragEvent) => {
    e.preventDefault();
    dragDepthRef.current = 0;
    setIsDraggingOver(false);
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
      showToast('success', `Folder "${name}" dibuat`);
      await fetchNodes();
    } catch (err) {
      setFormError(err instanceof ApiRequestError ? err.message : 'Gagal membuat folder');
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
      showToast('success', `"${created.name}" berhasil dibuat`);
      await refreshUser();
      await fetchNodes();
    } catch (err) {
      setFormError(err instanceof ApiRequestError ? err.message : 'Gagal membuat file teks');
    } finally {
      formInFlight.current = false;
      setSavingForm(false);
    }
  };

  const handleToggleStar = async (node: DriveNode) => {
    try {
      const updated = await nodesApi.toggleStar(node.id, !node.isStarred);
      setItems((prev) => prev.map((it) => (it.id === node.id ? updated : it)));
      showToast('success', updated.isStarred ? `"${node.name}" ditambahkan ke Favorit` : `"${node.name}" dihapus dari Favorit`);
      if (category === 'starred') fetchNodes();
    } catch {
      showToast('error', 'Gagal mengubah status favorit');
    }
  };

  const openDuplicatesModal = () => {
    setKeeperIds({});
    setDuplicatesOpen(true);
    void scanDuplicates();
  };

  const requestTrash = (ids: string[]) => {
    if (ids.length === 0) return;
    const node = ids.length === 1 ? items.find(item => item.id === ids[0]) : undefined;
    setTrashRequest({ ids, label: node ? `“${node.name}”` : `${ids.length} item yang dipilih` });
  };

  const requestDuplicateCleanup = () => {
    const extras = duplicateGroups.flatMap(group => {
      const kept = keeperIds[group.sha256];
      if (!group.files.some(file => file.id === kept)) return [];
      return group.files.filter(file => file.id !== kept);
    });
    if (extras.length) setTrashRequest({
      ids: extras.map(file => file.id),
      paths: extras.map(file => file.relPath),
      label: `${extras.length} salinan ekstra`,
      duplicates: true,
    });
  };

  useEffect(() => {
    const anyModalOpen =
      Boolean(actionMenu) ||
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
      if (anyModalOpen || document.querySelector('dialog[open], [aria-modal="true"]')) return;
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

      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'a') {
        e.preventDefault();
        setSelectedIds(new Set(items.map((it) => it.id)));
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
        setSelectedIds(new Set());
      }
    };

    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    items,
    selectedIds,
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
      showToast('success', `Nama diubah menjadi "${nextName}"`);
      await fetchNodes();
    } catch (err) {
      setFormError(err instanceof ApiRequestError ? err.message : 'Gagal mengganti nama');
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
      const { trashedCount } = await nodesApi.trash(trashRequest.ids);
      if (trashRequest.duplicates) {
        showToast('info', `${trashedCount} salinan ekstra dipindahkan ke Sampah`);
      } else if (trashRequest.ids.length === 1) {
        showToast('info', `${trashRequest.label} dipindahkan ke Sampah`);
      } else {
        showToast('info', `${trashedCount} item dipindahkan ke Sampah`);
      }
    } catch (err) {
      const message = err instanceof ApiRequestError ? err.message : 'Pemindahan ke Sampah belum dapat dipastikan.';
      showToast('error', `${message} Periksa kembali daftar item.`);
    } finally {
      // The server may have moved some items even when a batch returns an error.
      fetchNodes();
      if (trashRequest.duplicates) void scanDuplicates();
      else void scanDuplicates({ silent: true });
      setTrashRequest(null);
      setTrashing(false);
      trashInFlight.current = false;
    }
  };

  const handleMoveOrCopyConfirm = async (targetParentId: string | null) => {
    const singleName = pickerState.ids.length === 1
      ? items.find((it) => it.id === pickerState.ids[0])?.name
      : undefined;
    try {
      if (pickerState.mode === 'move') {
        await nodesApi.move(pickerState.ids, targetParentId);
        showToast('success', singleName ? `"${singleName}" berhasil dipindahkan` : `${pickerState.ids.length} item berhasil dipindahkan`);
      } else {
        await nodesApi.copy(pickerState.ids, targetParentId);
        showToast('success', singleName ? `"${singleName}" berhasil disalin` : `${pickerState.ids.length} item berhasil disalin`);
      }
      setSelectedIds(new Set());
    } catch (err) {
      const fallback = pickerState.mode === 'copy'
        ? 'Hasil penyalinan belum dapat dipastikan. Periksa folder tujuan sebelum mencoba lagi.'
        : 'Operasi gagal';
      throw err instanceof ApiRequestError ? err : new Error(fallback);
    } finally {
      fetchNodes();
      if (pickerState.mode === 'copy') {
        void refreshUser();
        void scanDuplicates({ silent: true });
      }
    }
  };

  return (
    <div
      onDragEnter={handleDragEnter}
      onDragOver={(e) => e.preventDefault()}
      onDragLeave={handleDragLeave}
      onDrop={(e) => void handleDrop(e)}
      className="workspace-page drive-workspace relative"
    >
      {/* Drag & Drop Full Overlay */}
      {isDraggingOver && (
        <div className="fixed inset-3 z-40 rounded-2xl border-2 border-dashed border-sky-500 bg-sky-50/95 dark:bg-sky-950/95 flex flex-col items-center justify-center pointer-events-none">
          <Upload className="w-12 h-12 text-sky-600 dark:text-sky-400 mb-2" />
          <p className="text-base font-semibold text-sky-900 dark:text-sky-100">
            Lepaskan file atau folder di sini untuk mengunggah
          </p>
          <p className="text-xs text-sky-700 dark:text-sky-300 mt-1">
            Struktur folder dan subfolder akan dipertahankan.
          </p>
        </div>
      )}

      {readingFolders > 0 && <p role="status" className="text-sm text-[var(--muted)]">Membaca isi folder…</p>}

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
          else showToast('info', 'Folder tidak berisi file. Seret folder kosong ke Drive untuk mengunggahnya.');
          e.target.value = '';
        }}
      />

      <header className="drive-heading">
        <div className="min-w-0">
          {currentParentId && (
            <nav aria-label="Lokasi folder" className="drive-path">
              <button type="button" onClick={() => navigateFolder(null)}>Drive Saya</button>
              {breadcrumbs.slice(0, -1).map((crumb) => (
                <span key={crumb.id}>
                  <ChevronRight aria-hidden="true" size={13} />
                  <button type="button" title={crumb.name} onClick={() => navigateFolder(crumb.id)}>{crumb.name}</button>
                </span>
              ))}
              <ChevronRight aria-hidden="true" size={13} />
            </nav>
          )}
          <h1 className="page-title">{currentParentId ? breadcrumbs.at(-1)?.name || 'Folder' : 'Drive Saya'}</h1>
        </div>
        <div className="drive-actions">
          <DriveCommandMenu label="Baru" icon={<Plus size={16} />}>
            <button type="button" onClick={() => { setFormError(''); setCreateFolderOpen(true); }}><FolderPlus size={16} /> Folder baru</button>
            <button type="button" onClick={() => { setFormError(''); setCreateFileOpen(true); }}><FilePlus2 size={16} /> File teks</button>
          </DriveCommandMenu>
          <DriveCommandMenu label="Unggah" icon={<Upload size={16} />} primary>
            <button type="button" onClick={() => fileInputRef.current?.click()}><Upload size={16} />Unggah file</button>
            <button type="button" onClick={chooseFolder}><FolderUp size={16} />Unggah folder</button>
          </DriveCommandMenu>
        </div>
      </header>

      <section className="drive-tools" aria-label="Telusuri Drive">
        <div className="drive-tool-row">
          {searchSlot && createPortal(
            <div className="drive-search">
              <Search size={15} aria-hidden="true" className="shrink-0" />
              <input
                ref={searchInputRef}
                type="search"
                value={searchText}
                onChange={e => setSearchText(e.target.value)}
                placeholder="Cari file atau folder di Dikaricloud…"
                aria-label="Cari file atau folder"
              />
              {searchText ? (
                <button
                  type="button"
                  onClick={() => {
                    setSearchText('');
                    searchInputRef.current?.focus();
                  }}
                  aria-label="Hapus pencarian"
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
          <div className="drive-order" aria-label="Pengaturan tampilan">
          <div className="flex items-center gap-1.5">
            <select
              aria-label="Urutkan berdasarkan"
              value={sortBy}
              onChange={(e) => setSortBy(e.target.value as typeof sortBy)}
              className="h-9 rounded-lg border border-[var(--rule)] bg-[var(--surface)] px-2.5 text-xs font-medium"
            >
              <option value="name">Nama</option>
              <option value="updatedAt">Terakhir diubah</option>
              <option value="size">Ukuran</option>
            </select>
            <button
              type="button"
              onClick={() => setSortOrder((o) => (o === 'asc' ? 'desc' : 'asc'))}
              aria-label="Balik urutan"
              title={sortOrder === 'asc' ? 'Urutan naik' : 'Urutan turun'}
              className="grid size-9 place-items-center rounded-lg border border-[var(--rule)] bg-[var(--surface)] hover:bg-[var(--bg-subtle)]"
            >
              {sortOrder === 'asc' ? <ArrowDownAZ className="w-4 h-4" /> : <ArrowUpAZ className="w-4 h-4" />}
            </button>
          </div>

          <div className="inline-flex h-9 items-center rounded-lg border border-[var(--rule)] bg-[var(--surface)] p-0.5">
            <button
              type="button"
              onClick={() => toggleViewMode('grid')}
              aria-label="Tampilan kisi"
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
              aria-label="Tampilan daftar"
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
          <div className="drive-filters" role="group" aria-label="Filter jenis file">
            {CATEGORIES.map(c => (
              <button key={c.id} type="button" onClick={() => setCategory(c.id)} aria-pressed={category === c.id}>{c.label}</button>
            ))}
          </div>
        </div>
      </section>

      <div className="drive-inventory">
        <span aria-live="polite">{loading ? 'Memuat item…' : error ? 'Daftar item' : totalItems.toLocaleString('id-ID') + (debouncedQuery || category ? ' hasil' : ' item')}</span>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <label className="inline-flex min-h-10 cursor-pointer items-center gap-2">
            <input type="checkbox" checked={thumbnails} className="size-4 accent-[var(--accent-text)]"
              onChange={event => {
                setThumbnails(event.target.checked);
                localStorage.setItem('dikaricloud_thumbnails', event.target.checked ? 'on' : 'off');
              }} />
            Tampilkan thumbnail
          </label>
          <button
            type="button"
            onClick={() => void openDuplicatesModal()}
            className="min-h-8 px-2.5 rounded-lg border border-[var(--rule)] bg-[var(--paper)] hover:border-[var(--border-strong)] text-xs font-medium text-[var(--ink)] flex items-center gap-2 transition-colors"
          >
            <Layers size={14} className="text-[var(--accent)] shrink-0" />
            <span>Periksa duplikat</span>
            {duplicatesScanned && (
              <span className="font-mono text-[10.5px] px-1.5 py-0.5 rounded bg-[var(--accent-wash)] text-[var(--accent-text)] tabular-nums">
                {duplicateWastedBytes > 0 ? formatBytes(duplicateWastedBytes) : 'Bersih'}
              </span>
            )}
          </button>
        </div>
      </div>

      {/* Batch Multi-Select Toolbar */}
      {!loading && !error && selectedIds.size > 0 && (
        <div className="drive-selection flex flex-wrap items-center justify-between gap-2 px-4 py-2.5 rounded-xl bg-[var(--accent-wash)] border border-[var(--accent-border)] text-xs">
          <div className="flex items-center gap-3">
            <button
              type="button"
              onClick={toggleSelectAll}
              title="Pilih atau batalkan semua item di halaman ini"
              aria-pressed={selectedIds.size === items.length}
              className="inline-flex items-center gap-1.5 font-semibold text-[var(--accent-text)]"
            >
              <CheckSquare className="w-4 h-4" />
              <span>{selectedIds.size} dipilih</span>
            </button>
            <button
              type="button"
              onClick={() => setSelectedIds(new Set())}
              className="text-[var(--accent-text)] hover:underline"
            >
              Batalkan pilihan
            </button>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <a
              href={nodesApi.archiveUrl(Array.from(selectedIds))}
              onClick={() => showToast('info', `Mengunduh ${selectedIds.size} item sebagai ZIP…`)}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-[var(--surface)] border border-[var(--rule)] font-medium hover:border-[var(--border-strong)]"
            >
              <Download className="w-3.5 h-3.5" /> Unduh ZIP
            </a>
            <button
              type="button"
              onClick={() => setPickerState({ open: true, mode: 'move', ids: Array.from(selectedIds) })}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-[var(--surface)] border border-[var(--rule)] font-medium hover:border-[var(--border-strong)]"
            >
              <FolderInput className="w-3.5 h-3.5" /> Pindahkan
            </button>
            <button
              type="button"
              onClick={() => setPickerState({ open: true, mode: 'copy', ids: Array.from(selectedIds) })}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-[var(--surface)] border border-[var(--rule)] font-medium hover:border-[var(--border-strong)]"
            >
              <Copy className="w-3.5 h-3.5" /> Salin
            </button>
            <button
              type="button"
              onClick={() => requestTrash(Array.from(selectedIds))}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-[var(--danger)] hover:bg-[var(--danger-hover)] dark:bg-rose-700 dark:hover:bg-rose-600 text-white font-medium"
            >
              <Trash2 className="w-3.5 h-3.5" /> Ke Sampah
            </button>
          </div>
        </div>
      )}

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
            Coba lagi
          </button>
        </div>
      ) : items.length === 0 ? (
        <div className="border-y border-[var(--rule)]">
          <CollectionEmpty
            icon={debouncedQuery || category ? <Search className="size-6" /> : <Upload className="size-6" />}
            title={debouncedQuery || category ? 'Tidak ada item yang cocok' : 'Folder ini masih kosong'}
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
                Tampilkan semua item
              </button>
            ) : undefined}
          >
            {debouncedQuery || category ? 'Coba kata kunci atau kategori lain.' : 'Tarik file atau folder ke sini untuk mengunggahnya.'}
          </CollectionEmpty>
        </div>
      ) : viewMode === 'grid' ? (
        /* GRID VIEW */
        <div className="drive-grid">
          {items.map((node) => {
            const isSelected = selectedIds.has(node.id);
            return (
              <div
                key={node.id}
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
                    toggleSelect(node.id);
                  }}
                  aria-label={`Pilih ${node.name}`}
                  aria-pressed={isSelected}
                  className={`absolute top-1.5 left-1.5 z-10 grid size-7 place-items-center rounded-md bg-[var(--surface)]/90 transition ${
                    isSelected ? 'text-[var(--accent-text)]' : 'drive-tile-checkbox text-[var(--muted)] hover:text-[var(--ink)]'
                  }`}
                >
                  {isSelected ? <CheckSquare className="w-4 h-4" /> : <Square className="w-4 h-4" />}
                </button>

                {node.isShared && (
                  <span
                    title="Memiliki tautan berbagi aktif"
                    className="absolute top-2 right-2 z-10 p-1 rounded-md bg-[var(--accent)] text-white shadow-xs"
                  >
                    <Link2 className="w-3 h-3" />
                  </span>
                )}

                {/* Visual Thumbnail or Icon Area */}
                <button
                  type="button"
                  onClick={() => openItem(node)}
                  aria-label={`Buka ${node.name}`}
                  className="drive-thumbnail h-28 w-full flex items-center justify-center overflow-hidden bg-[var(--paper)] border-b border-[var(--rule)] focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--accent)]"
                >
                  <FileVisual node={node} thumbnails={thumbnails} large />
                </button>

                {/* Metadata + Quick Actions */}
                <div className="p-3 flex flex-col gap-1.5">
                  <button
                    type="button"
                    onClick={() => openItem(node)}
                    className="text-left text-sm font-semibold truncate hover:text-[var(--accent-text)]"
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
                      title={node.isStarred ? 'Hapus dari favorit' : 'Tandai favorit'}
                      aria-label={`Favorit ${node.name}`}
                      aria-pressed={node.isStarred}
                      className={`inline-grid size-8 place-items-center rounded-md hover:bg-[var(--bg-subtle)] ${
                        node.isStarred ? 'text-[var(--warning)]' : 'text-[var(--muted)] hover:text-[var(--warning)]'
                      }`}
                    >
                      <Star className={`size-4 ${node.isStarred ? 'fill-current' : ''}`} />
                    </button>
                    <a
                      href={nodesApi.downloadUrl(node.id)}
                      onClick={() => showToast('info', `Mengunduh "${node.name}"…`)}
                      title="Unduh"
                      aria-label={`Unduh ${node.name}`}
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
                      aria-label={`Tindakan untuk ${node.name}`}
                      aria-haspopup="menu"
                      aria-expanded={actionMenu?.node.id === node.id}
                      title="Tindakan lainnya"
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
        <div className="drive-catalog overflow-x-auto">
          <table className="w-full table-fixed text-left text-xs">
            <thead className="border-b border-[var(--rule)] text-[var(--muted)] bg-[var(--paper)]">
              <tr>
                <th className="w-10 ps-0 pe-1 py-2">
                  <button type="button" onClick={toggleSelectAll} aria-label="Pilih semua di halaman ini" aria-pressed={selectedIds.size === items.length}>
                    {selectedIds.size === items.length && items.length > 0 ? (
                      <CheckSquare className="w-4 h-4 text-[var(--accent-text)]" />
                    ) : (
                      <Square className="w-4 h-4" />
                    )}
                  </button>
                </th>
                <th className="ps-0 pe-2 py-2.5 font-semibold">Nama</th>
                <th className="w-24 px-3 py-2.5 font-semibold hidden sm:table-cell">Ukuran</th>
                <th className="w-32 px-3 py-2.5 font-semibold hidden md:table-cell">Diubah</th>
                <th className="w-20 py-2.5 pe-1 font-semibold text-right">Aksi</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--rule)]">
              {items.map((node) => {
                const isSelected = selectedIds.has(node.id);
                return (
                  <tr
                    key={node.id}
                    className={`transition-colors ${
                      isSelected ? 'bg-[var(--bg-selected)]' : 'hover:bg-[var(--paper)]'
                    }`}
                  >
                    <td>
                      <button
                        type="button"
                        onClick={() => toggleSelect(node.id)}
                        aria-label={`Pilih ${node.name}`}
                        aria-pressed={isSelected}
                      >
                        {isSelected ? (
                          <CheckSquare className="w-4 h-4 text-[var(--accent-text)]" />
                        ) : (
                          <Square className="w-4 h-4 text-[var(--muted)]" />
                        )}
                      </button>
                    </td>
                    <td className="py-1 ps-0 pe-2">
                      <button
                        type="button"
                        onClick={() => openItem(node)}
                        title={node.name} className="drive-row-name flex items-center gap-2.5 w-full text-left group"
                      >
                        <FileVisual node={node} thumbnails={thumbnails} />
                        <span className="min-w-0">
                          <span className="block truncate text-sm font-semibold group-hover:text-[var(--accent-text)]">{node.name}</span>
                          <span className="mt-0.5 block text-xs text-[var(--muted)] sm:hidden">{node.type === 'FOLDER' ? 'Folder' : formatBytes(node.sizeBytes)}</span>
                        </span>
                        {node.isShared && (
                          <Link2 size={14} aria-label="Dibagikan" className="shrink-0 text-[var(--accent-text)]" />
                        )}
                      </button>
                    </td>
                    <td className="px-3 py-2.5 text-[var(--muted)] hidden sm:table-cell whitespace-nowrap">
                      {node.type === 'FOLDER' ? '—' : formatBytes(node.sizeBytes)}
                    </td>
                    <td className="px-3 py-2.5 text-[var(--muted)] hidden md:table-cell whitespace-nowrap">
                      {formatShortDate(node.updatedAt)}
                    </td>
                    <td className="py-1 pe-1 text-right whitespace-nowrap">
                      <div className="inline-flex items-center gap-1">
                        <button
                          type="button"
                          onClick={() => void handleToggleStar(node)}
                          title={node.isStarred ? 'Hapus dari favorit' : 'Tandai favorit'}
                          aria-label={`Favorit ${node.name}`}
                          aria-pressed={node.isStarred}
                          className={`inline-grid size-8 place-items-center rounded-md hover:bg-[var(--bg-subtle)] ${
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
                          title="Tindakan lainnya"
                          aria-label={`Tindakan untuk ${node.name}`}
                          aria-haspopup="menu"
                          aria-expanded={actionMenu?.node.id === node.id}
                          className="inline-grid size-8 place-items-center rounded-md text-[var(--muted)] hover:bg-[var(--bg-subtle)] hover:text-[var(--ink)]"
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
            <h2 id="create-folder-title" className="text-base font-semibold">Buat folder baru</h2>
            <input
              type="text"
              disabled={savingForm}
              required
              autoFocus
              aria-label="Nama folder"
              value={newFolderName}
              onChange={(e) => setNewFolderName(e.target.value)}
              placeholder="Nama folder"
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
                Batal
              </button>
              <button
                type="submit"
                disabled={savingForm || !newFolderName.trim()}
                className="disabled:opacity-50 px-4 py-1.5 rounded-lg action-primary text-xs font-medium"
              >
                Buat folder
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
            <h2 id="rename-title" className="text-base font-semibold">Ganti nama</h2>
            <input
              type="text"
              disabled={savingForm}
              required
              autoFocus
              aria-label="Nama baru"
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
                Batal
              </button>
              <button
                type="submit"
                disabled={savingForm || !renameValue.trim()}
                className="disabled:opacity-50 px-4 py-1.5 rounded-lg action-primary text-xs font-medium"
              >
                Simpan
              </button>
            </div>
          </form>
        </DriveDialog>
      )}

      {pickerState.open && <FolderPickerModal
        mode={pickerState.mode}
        excludedIds={new Set(pickerState.ids)}
        onClose={() => setPickerState((s) => ({ ...s, open: false }))}
        onConfirm={handleMoveOrCopyConfirm}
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
            <h2 id="create-file-title" className="text-base font-semibold">Buat file teks / Markdown</h2>
            <div>
              <label htmlFor="new-file-name" className="block text-xs font-medium mb-1">Nama file</label>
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
              <label htmlFor="new-file-content" className="block text-xs font-medium mb-1">Isi awal (opsional)</label>
              <textarea
                rows={7}
                disabled={savingForm}
                id="new-file-content"
                value={newFileContent}
                onChange={(e) => setNewFileContent(e.target.value)}
                placeholder="# Catatan baru…"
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
                Batal
              </button>
              <button
                type="submit"
                disabled={savingForm || !newFileName.trim()}
                className="disabled:opacity-50 px-4 py-1.5 rounded-lg action-primary text-xs font-medium"
              >
                Simpan file
              </button>
            </div>
          </form>
        </DriveDialog>
      )}

      {/* Duplicate File Detector Modal */}
      {duplicatesOpen && (
        <DriveDialog titleId="duplicates-title" width="max-w-2xl" onCancel={() => setDuplicatesOpen(false)}>
          <section className="duplicate-panel">
            <header className="px-5 py-4 border-b border-[var(--rule)] flex items-start justify-between gap-4 shrink-0">
              <div className="min-w-0">
                <h2 id="duplicates-title" className="text-[17px] font-bold tracking-[-0.02em] text-[var(--ink)]">
                  File duplikat
                </h2>
                {!loadingDuplicates && !duplicateError && duplicateGroups.length > 0 && (
                  <p className="mt-0.5 text-[12.5px] text-[var(--muted)]">
                    Potensi ruang disk yang bisa dihemat:{' '}
                    <strong className="font-mono font-semibold text-[var(--ink)]">
                      {formatBytes(duplicateWastedBytes)}
                    </strong>
                    <span className="hidden sm:inline text-[var(--muted)]">
                      {' '}· Klik baris file untuk memilih yang dipertahankan
                    </span>
                  </p>
                )}
              </div>
              <button
                type="button"
                className="rail-icon shrink-0"
                onClick={() => setDuplicatesOpen(false)}
                aria-label="Tutup pemeriksaan duplikat"
              >
                <X size={18} />
              </button>
            </header>

            <div className="duplicate-body" aria-busy={loadingDuplicates}>
              {loadingDuplicates ? (
                <p role="status" className="py-10 text-center text-sm text-[var(--muted)]">
                  Memeriksa file dengan isi yang sama…
                </p>
              ) : duplicateError ? (
                <div className="rounded-xl border border-[var(--danger-border)] bg-[var(--danger-bg)] p-5 text-center space-y-3">
                  <p role="alert" className="text-sm text-[var(--danger)]">{duplicateError}</p>
                  <button
                    type="button"
                    className="h-9 px-4 rounded-lg border border-[var(--rule)] bg-[var(--surface)] hover:bg-[var(--bg-subtle)] text-[13px] font-medium text-[var(--ink)]"
                    onClick={() => void scanDuplicates()}
                  >
                    Coba lagi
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
                  <p className="text-sm font-medium text-[var(--ink)]">Tidak ada file duplikat tersisa</p>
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
                          <strong className="font-semibold text-[var(--ink)]">{group.count} salinan</strong>
                          {' · Hemat '}
                          <strong className="font-mono font-semibold text-[var(--ink)]">
                            {formatBytes(group.wastedBytes)}
                          </strong>
                        </span>
                      </div>
                      <div
                        className="divide-y divide-[var(--rule)]"
                        role="radiogroup"
                        aria-label={`Pilih salinan untuk SHA-256 ${group.sha256.slice(0, 16)}`}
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
                                {kept ? 'Dipertahankan' : 'Ke Sampah'}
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
                Pindahkan salinan ekstra ke Sampah
              </button>
              <button
                type="button"
                onClick={() => setDuplicatesOpen(false)}
                className="h-9 px-4 rounded-lg border border-[var(--rule)] bg-[var(--surface)] hover:bg-[var(--bg-subtle)] text-[13px] font-medium text-[var(--ink)] transition-colors"
              >
                Tutup
              </button>
            </footer>
          </section>
        </DriveDialog>
      )}

      {actionMenu && (
        <ItemActionsDialog
          node={actionMenu.node}
          anchorRect={actionMenu.anchorRect}
          onClose={() => setActionMenu(null)}
          onInfo={() => setInfoNode(actionMenu.node)}
          onRename={() => {
            setFormError('');
            setRenameValue(actionMenu.node.name);
            setRenamingNode(actionMenu.node);
          }}
          onShare={() => setSharingNode(actionMenu.node)}
          onTransfer={mode => setPickerState({ open: true, mode, ids: [actionMenu.node.id] })}
          onTrash={() => requestTrash([actionMenu.node.id])}
        />
      )}

      {infoNode && <ItemInfoDialog node={infoNode} onClose={() => setInfoNode(null)} />}

      {trashRequest && <ConfirmDialog
        title="Pindahkan ke Sampah?"
        description={<>
          {trashRequest.label} akan dipindahkan ke Sampah. Anda dapat memulihkannya dari sana.
          {trashRequest.paths && trashRequest.paths.length > 0 && (
            <ul className="mt-3 max-h-36 overflow-y-auto border-t pt-2 font-mono text-xs">
              {trashRequest.paths.map(path => <li key={path} className="break-all py-1">/{path}</li>)}
            </ul>
          )}
        </>}
        confirmLabel="Pindahkan ke Sampah"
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
                showToast('success', `${updated.name} berhasil disimpan`);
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
