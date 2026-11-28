import { useCallback, useEffect, useMemo, useRef, useState, type DragEvent, type FormEvent } from 'react';
import { useSearchParams } from 'react-router-dom';
import {
  ArrowDownAZ,
  ArrowUpAZ,
  CheckSquare,
  ChevronRight,
  Copy,
  Download,
  FilePlus2,
  FolderInput,
  FolderPlus,
  FolderUp,
  Grid2x2,
  Home,
  Layers,
  Link2,
  List,
  Pencil,
  Search,
  Square,
  Star,
  Trash2,
  Upload,
  X,
} from 'lucide-react';
import { ApiRequestError, nodesApi } from '../api/client';
import { FileTypeBadge } from '../components/drive/FileTypeBadge';
import { FolderPickerModal } from '../components/drive/FolderPickerModal';
import { PreviewModal } from '../components/preview/PreviewModal';
import { ShareModal } from '../components/shares/ShareModal';
import { useAuth } from '../contexts/AuthContext';
import { useToast } from '../contexts/ToastContext';
import { useUploads } from '../contexts/UploadContext';
import type { Breadcrumb, DriveNode, DuplicateGroup } from '../types/api';
import { extractDroppedFiles, extractInputFiles } from '../utils/dropzone';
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
  const [searchParams, setSearchParams] = useSearchParams();
  const currentParentId = searchParams.get('folder') || null;

  const { refreshUser } = useAuth();
  const { showToast } = useToast();
  const { enqueueFiles, onUploadCompleteSubscribe } = useUploads();

  const [items, setItems] = useState<DriveNode[]>([]);
  const [breadcrumbs, setBreadcrumbs] = useState<Breadcrumb[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [searchText, setSearchText] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [category, setCategory] = useState('');
  const [sortBy, setSortBy] = useState<'name' | 'size' | 'updatedAt'>('name');
  const [sortOrder, setSortOrder] = useState<'asc' | 'desc'>('asc');
  const [viewMode, setViewMode] = useState<'grid' | 'list'>(() =>
    localStorage.getItem('dikaricloud_view') === 'list' ? 'list' : 'grid'
  );

  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [isDraggingOver, setIsDraggingOver] = useState(false);
  const dragDepthRef = useRef(0);

  // Modals
  const [createFolderOpen, setCreateFolderOpen] = useState(false);
  const [newFolderName, setNewFolderName] = useState('');
  const [createFileOpen, setCreateFileOpen] = useState(false);
  const [newFileName, setNewFileName] = useState('catatan.md');
  const [newFileContent, setNewFileContent] = useState('');
  const [duplicatesOpen, setDuplicatesOpen] = useState(false);
  const [duplicateGroups, setDuplicateGroups] = useState<DuplicateGroup[]>([]);
  const [duplicateWastedBytes, setDuplicateWastedBytes] = useState(0);
  const [loadingDuplicates, setLoadingDuplicates] = useState(false);
  const [renamingNode, setRenamingNode] = useState<DriveNode | null>(null);
  const [renameValue, setRenameValue] = useState('');
  const [sharingNode, setSharingNode] = useState<DriveNode | null>(null);
  const [pickerState, setPickerState] = useState<{ open: boolean; mode: 'move' | 'copy'; ids: string[] }>({
    open: false,
    mode: 'move',
    ids: [],
  });
  const [previewNode, setPreviewNode] = useState<DriveNode | null>(null);

  const fileInputRef = useRef<HTMLInputElement>(null);
  const folderInputRef = useRef<HTMLInputElement>(null);

  // Debounce search input
  useEffect(() => {
    const t = window.setTimeout(() => setDebouncedQuery(searchText.trim()), 250);
    return () => window.clearTimeout(t);
  }, [searchText]);

  const fetchNodes = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const { data } = await nodesApi.list({
        parentId: currentParentId,
        q: debouncedQuery || undefined,
        type: category || undefined,
        sortBy,
        sortOrder,
        pageSize: 300,
      });
      setItems(data.items);
      setBreadcrumbs(data.breadcrumbs || []);
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : 'Gagal memuat isi folder');
    } finally {
      setLoading(false);
    }
  }, [currentParentId, debouncedQuery, category, sortBy, sortOrder]);

  useEffect(() => {
    setSelectedIds(new Set());
    void fetchNodes();
  }, [fetchNodes]);

  useEffect(() => {
    return onUploadCompleteSubscribe(() => {
      void fetchNodes();
    });
  }, [fetchNodes, onUploadCompleteSubscribe]);

  const navigateFolder = (folderId: string | null) => {
    setSearchText('');
    setDebouncedQuery('');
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

  const handleDrop = async (e: DragEvent) => {
    e.preventDefault();
    dragDepthRef.current = 0;
    setIsDraggingOver(false);
    const extracted = await extractDroppedFiles(e.dataTransfer);
    if (extracted.length > 0) {
      enqueueFiles(extracted, currentParentId);
      showToast('info', `Menambahkan ${extracted.length} file ke antrean upload`);
    }
  };

  // CRUD Operations
  const handleCreateFolder = async (e: FormEvent) => {
    e.preventDefault();
    if (!newFolderName.trim()) return;
    try {
      await nodesApi.createFolder(currentParentId, newFolderName.trim());
      setNewFolderName('');
      setCreateFolderOpen(false);
      showToast('success', 'Folder berhasil dibuat');
      await fetchNodes();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal membuat folder');
    }
  };

  const handleCreateFile = async (e: FormEvent) => {
    e.preventDefault();
    if (!newFileName.trim()) return;
    try {
      const created = await nodesApi.createFile(currentParentId, newFileName.trim(), newFileContent);
      setCreateFileOpen(false);
      setNewFileName('catatan.md');
      setNewFileContent('');
      showToast('success', `File ${created.name} berhasil dibuat`);
      await refreshUser();
      await fetchNodes();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal membuat file teks');
    }
  };

  const handleToggleStar = async (node: DriveNode) => {
    try {
      const updated = await nodesApi.toggleStar(node.id, !node.isStarred);
      setItems((prev) => prev.map((it) => (it.id === node.id ? updated : it)));
    } catch {
      showToast('error', 'Gagal mengubah status favorit');
    }
  };

  const openDuplicatesModal = async () => {
    setDuplicatesOpen(true);
    setLoadingDuplicates(true);
    try {
      const res = await nodesApi.duplicates();
      setDuplicateGroups(res.groups);
      setDuplicateWastedBytes(res.totalWastedBytes);
    } catch {
      showToast('error', 'Gagal memindai file duplikat');
    } finally {
      setLoadingDuplicates(false);
    }
  };

  const handleTrashDuplicateExtras = async () => {
    const extraIds = duplicateGroups.flatMap((g) => g.files.slice(1).map((f) => f.id));
    if (extraIds.length === 0) return;
    try {
      await nodesApi.trash(extraIds);
      showToast('success', `${extraIds.length} salinan duplikat dipindahkan ke Sampah`);
      await openDuplicatesModal();
      await fetchNodes();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal membersihkan duplikat');
    }
  };

  useEffect(() => {
    const anyModalOpen =
      Boolean(previewNode) ||
      createFolderOpen ||
      createFileOpen ||
      duplicatesOpen ||
      Boolean(renamingNode) ||
      Boolean(sharingNode) ||
      pickerState.open;

    const onKeyDown = (e: KeyboardEvent) => {
      if (anyModalOpen) return;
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

      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'a') {
        e.preventDefault();
        setSelectedIds(new Set(items.map((it) => it.id)));
      } else if (e.key === 'F2' && selectedIds.size === 1) {
        e.preventDefault();
        const id = Array.from(selectedIds)[0];
        const targetNode = items.find((it) => it.id === id);
        if (targetNode) {
          setRenamingNode(targetNode);
          setRenameValue(targetNode.name);
        }
      } else if (e.key === 'Delete' && selectedIds.size > 0) {
        e.preventDefault();
        void handleTrashIds(Array.from(selectedIds));
      }
    };

    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    items,
    selectedIds,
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
    if (!renamingNode || !renameValue.trim()) return;
    try {
      await nodesApi.rename(renamingNode.id, renameValue.trim());
      setRenamingNode(null);
      showToast('success', 'Nama berhasil diperbarui');
      await fetchNodes();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal mengganti nama');
    }
  };

  const handleTrashIds = async (ids: string[]) => {
    if (ids.length === 0) return;
    try {
      await nodesApi.trash(ids);
      showToast('info', `${ids.length} item dipindahkan ke Sampah`);
      setSelectedIds(new Set());
      await fetchNodes();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal menghapus item');
    }
  };

  const handleMoveOrCopyConfirm = async (targetParentId: string | null) => {
    try {
      if (pickerState.mode === 'move') {
        await nodesApi.move(pickerState.ids, targetParentId);
        showToast('success', `${pickerState.ids.length} item berhasil dipindahkan`);
      } else {
        await nodesApi.copy(pickerState.ids, targetParentId);
        showToast('success', `${pickerState.ids.length} item berhasil disalin`);
        await refreshUser();
      }
      setSelectedIds(new Set());
      await fetchNodes();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Operasi gagal');
      throw err;
    }
  };

  return (
    <div
      onDragEnter={handleDragEnter}
      onDragOver={(e) => e.preventDefault()}
      onDragLeave={handleDragLeave}
      onDrop={(e) => void handleDrop(e)}
      className="relative flex-1 flex flex-col p-4 sm:p-6 lg:p-8 gap-5"
    >
      {/* Drag & Drop Full Overlay */}
      {isDraggingOver && (
        <div className="fixed inset-3 z-40 rounded-2xl border-2 border-dashed border-sky-500 bg-sky-500/10 backdrop-blur-xs flex flex-col items-center justify-center pointer-events-none">
          <Upload className="w-12 h-12 text-sky-600 dark:text-sky-400 mb-2" />
          <p className="text-base font-semibold text-sky-900 dark:text-sky-100">
            Lepaskan file atau folder di sini untuk mengunggah
          </p>
          <p className="text-xs text-sky-700 dark:text-sky-300 mt-1">
            Mendukung Chunked Upload untuk file berukuran besar & struktur subfolder otomatis
          </p>
        </div>
      )}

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
          e.target.value = '';
        }}
      />

      {/* Top Header: Breadcrumbs + Upload Actions */}
      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
        <nav aria-label="Breadcrumb lokasi folder" className="flex items-center flex-wrap gap-1 text-sm">
          <button
            type="button"
            onClick={() => navigateFolder(null)}
            className={`inline-flex items-center gap-1.5 px-2 py-1 rounded-lg font-semibold hover:bg-zinc-200/70 dark:hover:bg-zinc-800 ${
              breadcrumbs.length === 0 ? 'text-zinc-900 dark:text-zinc-100' : 'text-zinc-500 dark:text-zinc-400'
            }`}
          >
            <Home className="w-4 h-4" />
            <span>Drive Saya</span>
          </button>
          {breadcrumbs.map((b, idx) => (
            <div key={b.id} className="inline-flex items-center gap-1">
              <ChevronRight className="w-4 h-4 text-zinc-400" />
              <button
                type="button"
                onClick={() => navigateFolder(b.id)}
                className={`px-2 py-1 rounded-lg font-medium hover:bg-zinc-200/70 dark:hover:bg-zinc-800 max-w-44 truncate ${
                  idx === breadcrumbs.length - 1
                    ? 'font-semibold text-zinc-900 dark:text-zinc-100'
                    : 'text-zinc-500 dark:text-zinc-400'
                }`}
              >
                {b.name}
              </button>
            </div>
          ))}
        </nav>

        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={() => void openDuplicatesModal()}
            className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-900 hover:bg-zinc-50 dark:hover:bg-zinc-800 text-xs font-medium"
          >
            <Layers className="w-4 h-4 text-amber-500" />
            <span>Cek Duplikat</span>
          </button>
          <button
            type="button"
            onClick={() => setCreateFileOpen(true)}
            className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-900 hover:bg-zinc-50 dark:hover:bg-zinc-800 text-xs font-medium"
          >
            <FilePlus2 className="w-4 h-4 text-sky-600 dark:text-sky-400" />
            <span>File Teks</span>
          </button>
          <button
            type="button"
            onClick={() => setCreateFolderOpen(true)}
            className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-900 hover:bg-zinc-50 dark:hover:bg-zinc-800 text-xs font-medium"
          >
            <FolderPlus className="w-4 h-4 text-sky-600 dark:text-sky-400" />
            <span>Folder Baru</span>
          </button>
          <button
            type="button"
            onClick={() => folderInputRef.current?.click()}
            className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-900 hover:bg-zinc-50 dark:hover:bg-zinc-800 text-xs font-medium"
          >
            <FolderUp className="w-4 h-4 text-sky-600 dark:text-sky-400" />
            <span>Upload Folder</span>
          </button>
          <button
            type="button"
            onClick={() => fileInputRef.current?.click()}
            className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 text-white text-xs font-medium shadow-xs"
          >
            <Upload className="w-4 h-4" />
            <span>Upload File</span>
          </button>
        </div>
      </div>

      {/* Search, Filter Pills, Sort & Grid/List View Controls */}
      <div className="flex flex-col lg:flex-row lg:items-center justify-between gap-3">
        <div className="flex flex-col sm:flex-row sm:items-center gap-2.5 flex-1">
          <div className="relative w-full sm:max-w-xs">
            <Search className="w-4 h-4 text-zinc-400 absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none" />
            <input
              type="search"
              value={searchText}
              onChange={(e) => setSearchText(e.target.value)}
              placeholder="Cari file atau folder..."
              aria-label="Cari file atau folder"
              className="w-full pl-9 pr-8 py-2 rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 text-sm focus:outline-none focus:ring-2 focus:ring-sky-500"
            />
            {searchText && (
              <button
                type="button"
                onClick={() => setSearchText('')}
                aria-label="Hapus pencarian"
                className="absolute right-2.5 top-1/2 -translate-y-1/2 text-zinc-400 hover:text-zinc-600"
              >
                <X className="w-3.5 h-3.5" />
              </button>
            )}
          </div>

          <div className="flex items-center gap-1 overflow-x-auto pb-1 sm:pb-0">
            {CATEGORIES.map((c) => (
              <button
                key={c.id}
                type="button"
                onClick={() => setCategory(c.id)}
                className={`px-2.5 py-1.5 rounded-lg text-xs font-medium shrink-0 transition ${
                  category === c.id
                    ? 'bg-zinc-900 text-white dark:bg-zinc-100 dark:text-zinc-900'
                    : 'bg-white dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-800 text-zinc-600 dark:text-zinc-400 hover:text-zinc-900 dark:hover:text-zinc-100'
                }`}
              >
                {c.label}
              </button>
            ))}
          </div>
        </div>

        <div className="flex items-center justify-between sm:justify-end gap-2">
          <div className="flex items-center gap-1.5">
            <select
              aria-label="Urutkan berdasarkan"
              value={sortBy}
              onChange={(e) => setSortBy(e.target.value as typeof sortBy)}
              className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-2.5 py-1.5 text-xs font-medium"
            >
              <option value="name">Nama</option>
              <option value="updatedAt">Terakhir Diubah</option>
              <option value="size">Ukuran</option>
            </select>
            <button
              type="button"
              onClick={() => setSortOrder((o) => (o === 'asc' ? 'desc' : 'asc'))}
              aria-label="Balik urutan"
              title={sortOrder === 'asc' ? 'Urutan Naik' : 'Urutan Turun'}
              className="p-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 hover:bg-zinc-100 dark:hover:bg-zinc-800"
            >
              {sortOrder === 'asc' ? <ArrowDownAZ className="w-4 h-4" /> : <ArrowUpAZ className="w-4 h-4" />}
            </button>
          </div>

          <div className="inline-flex rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-0.5">
            <button
              type="button"
              onClick={() => toggleViewMode('grid')}
              aria-label="Tampilan Grid"
              className={`p-1.5 rounded-md ${
                viewMode === 'grid'
                  ? 'bg-zinc-900 text-white dark:bg-zinc-100 dark:text-zinc-900'
                  : 'text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-100'
              }`}
            >
              <Grid2x2 className="w-4 h-4" />
            </button>
            <button
              type="button"
              onClick={() => toggleViewMode('list')}
              aria-label="Tampilan Daftar"
              className={`p-1.5 rounded-md ${
                viewMode === 'list'
                  ? 'bg-zinc-900 text-white dark:bg-zinc-100 dark:text-zinc-900'
                  : 'text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-100'
              }`}
            >
              <List className="w-4 h-4" />
            </button>
          </div>
        </div>
      </div>

      {/* Batch Multi-Select Toolbar */}
      {selectedIds.size > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-2.5 rounded-xl bg-sky-50 dark:bg-sky-950/50 border border-sky-200 dark:border-sky-900 text-xs">
          <div className="flex items-center gap-3">
            <button
              type="button"
              onClick={toggleSelectAll}
              className="inline-flex items-center gap-1.5 font-semibold text-sky-900 dark:text-sky-200"
            >
              <CheckSquare className="w-4 h-4" />
              <span>{selectedIds.size} dipilih</span>
            </button>
            <button
              type="button"
              onClick={() => setSelectedIds(new Set())}
              className="text-sky-700 dark:text-sky-400 hover:underline"
            >
              Batalkan pilihan
            </button>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <a
              href={nodesApi.archiveUrl(Array.from(selectedIds))}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-white dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-800 font-medium hover:border-sky-500"
            >
              <Download className="w-3.5 h-3.5" /> Unduh ZIP
            </a>
            <button
              type="button"
              onClick={() => setPickerState({ open: true, mode: 'move', ids: Array.from(selectedIds) })}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-white dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-800 font-medium hover:border-sky-500"
            >
              <FolderInput className="w-3.5 h-3.5" /> Pindahkan
            </button>
            <button
              type="button"
              onClick={() => setPickerState({ open: true, mode: 'copy', ids: Array.from(selectedIds) })}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-white dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-800 font-medium hover:border-sky-500"
            >
              <Copy className="w-3.5 h-3.5" /> Salin
            </button>
            <button
              type="button"
              onClick={() => void handleTrashIds(Array.from(selectedIds))}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-rose-600 hover:bg-rose-500 text-white font-medium"
            >
              <Trash2 className="w-3.5 h-3.5" /> Hapus
            </button>
          </div>
        </div>
      )}

      {/* Main Content States */}
      {loading ? (
        <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5 gap-3" aria-busy="true">
          {Array.from({ length: 8 }).map((_, i) => (
            <div key={i} className="h-36 rounded-xl bg-zinc-200/60 dark:bg-zinc-900 animate-pulse" />
          ))}
        </div>
      ) : error ? (
        <div className="rounded-xl border border-rose-200 dark:border-rose-900 bg-rose-50 dark:bg-rose-950/40 p-6 text-center space-y-3">
          <p className="text-sm text-rose-700 dark:text-rose-300">{error}</p>
          <button
            type="button"
            onClick={() => void fetchNodes()}
            className="px-4 py-2 rounded-lg bg-rose-600 text-white text-xs font-medium"
          >
            Muat Ulang
          </button>
        </div>
      ) : items.length === 0 ? (
        <div className="flex-1 flex flex-col items-center justify-center rounded-2xl border border-dashed border-zinc-300 dark:border-zinc-800 bg-white/50 dark:bg-zinc-900/30 py-16 px-4 text-center">
          <Upload className="w-10 h-10 text-zinc-400 mb-3" />
          <h2 className="text-sm font-semibold">
            {debouncedQuery || category ? 'Tidak ada item yang cocok dengan filter' : 'Folder ini masih kosong'}
          </h2>
          <p className="text-xs text-zinc-500 dark:text-zinc-400 mt-1 max-w-sm">
            Tarik dan lepaskan file atau seluruh folder ke halaman ini, atau gunakan tombol Upload di kanan atas.
          </p>
        </div>
      ) : viewMode === 'grid' ? (
        /* GRID VIEW */
        <div className="grid grid-cols-2 sm:grid-cols-3 md:grid-cols-4 xl:grid-cols-5 gap-3">
          {items.map((node) => {
            const isSelected = selectedIds.has(node.id);
            return (
              <div
                key={node.id}
                className={`group relative flex flex-col rounded-xl border bg-white dark:bg-zinc-900 overflow-hidden transition ${
                  isSelected
                    ? 'border-sky-500 ring-2 ring-sky-500/20'
                    : 'border-zinc-200 dark:border-zinc-800 hover:border-zinc-300 dark:hover:border-zinc-700'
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
                  className={`absolute top-2 left-2 z-10 p-1 rounded-md bg-white/90 dark:bg-zinc-900/90 shadow-xs transition ${
                    isSelected ? 'opacity-100 text-sky-600' : 'opacity-0 group-hover:opacity-100 text-zinc-400 hover:text-zinc-700'
                  }`}
                >
                  {isSelected ? <CheckSquare className="w-4 h-4" /> : <Square className="w-4 h-4" />}
                </button>

                {node.isShared && (
                  <span
                    title="Memiliki tautan berbagi aktif"
                    className="absolute top-2 right-2 z-10 p-1 rounded-md bg-sky-600 text-white shadow-xs"
                  >
                    <Link2 className="w-3 h-3" />
                  </span>
                )}

                {/* Visual Thumbnail or Icon Area */}
                <button
                  type="button"
                  onClick={() => openItem(node)}
                  className="h-28 w-full bg-zinc-100/80 dark:bg-zinc-950/60 flex items-center justify-center overflow-hidden focus:outline-none"
                >
                  {node.hasThumbnail ? (
                    <img
                      src={nodesApi.thumbnailUrl(node.id, node.updatedAt)}
                      alt={node.name}
                      loading="lazy"
                      className="w-full h-full object-cover group-hover:scale-103 transition-transform duration-200"
                    />
                  ) : (
                    <FileTypeBadge type={node.type} mimeType={node.mimeType} extension={node.extension} size="lg" />
                  )}
                </button>

                {/* Metadata + Quick Actions */}
                <div className="p-3 flex flex-col gap-1.5">
                  <button
                    type="button"
                    onClick={() => openItem(node)}
                    className="text-left text-xs font-medium truncate hover:text-sky-600 dark:hover:text-sky-400"
                    title={node.name}
                  >
                    {node.name}
                  </button>
                  <div className="flex items-center justify-between text-[11px] text-zinc-500 dark:text-zinc-400">
                    <span>{node.type === 'FOLDER' ? 'Folder' : formatBytes(node.sizeBytes)}</span>
                    <span>{formatShortDate(node.updatedAt)}</span>
                  </div>

                  <div className="flex items-center justify-end gap-0.5 pt-1 border-t border-zinc-100 dark:border-zinc-800/80">
                    <button
                      type="button"
                      onClick={() => void handleToggleStar(node)}
                      title={node.isStarred ? 'Hapus dari Favorit' : 'Tandai Favorit'}
                      aria-label={`Favorit ${node.name}`}
                      className={`p-1.5 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 ${
                        node.isStarred ? 'text-amber-500' : 'text-zinc-400 hover:text-amber-500'
                      }`}
                    >
                      <Star className={`w-3.5 h-3.5 ${node.isStarred ? 'fill-amber-400' : ''}`} />
                    </button>
                    <button
                      type="button"
                      onClick={() => setSharingNode(node)}
                      title="Bagikan tautan"
                      aria-label={`Bagikan ${node.name}`}
                      className="p-1.5 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-500 hover:text-sky-600"
                    >
                      <Link2 className="w-3.5 h-3.5" />
                    </button>
                    <a
                      href={nodesApi.downloadUrl(node.id)}
                      title="Unduh"
                      aria-label={`Unduh ${node.name}`}
                      className="p-1.5 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-100"
                    >
                      <Download className="w-3.5 h-3.5" />
                    </a>
                    <button
                      type="button"
                      onClick={() => {
                        setRenamingNode(node);
                        setRenameValue(node.name);
                      }}
                      title="Ganti nama"
                      aria-label={`Ganti nama ${node.name}`}
                      className="p-1.5 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-100"
                    >
                      <Pencil className="w-3.5 h-3.5" />
                    </button>
                    <button
                      type="button"
                      onClick={() => void handleTrashIds([node.id])}
                      title="Pindahkan ke Sampah"
                      aria-label={`Hapus ${node.name}`}
                      className="p-1.5 rounded hover:bg-rose-50 dark:hover:bg-rose-950/40 text-zinc-500 hover:text-rose-600"
                    >
                      <Trash2 className="w-3.5 h-3.5" />
                    </button>
                  </div>
                </div>
              </div>
            );
          })}
        </div>
      ) : (
        /* LIST VIEW */
        <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-zinc-200 dark:border-zinc-800 text-zinc-500 bg-zinc-50 dark:bg-zinc-950/50">
              <tr>
                <th className="w-10 px-3 py-2.5">
                  <button type="button" onClick={toggleSelectAll} aria-label="Pilih semua">
                    {selectedIds.size === items.length && items.length > 0 ? (
                      <CheckSquare className="w-4 h-4 text-sky-600" />
                    ) : (
                      <Square className="w-4 h-4" />
                    )}
                  </button>
                </th>
                <th className="px-3 py-2.5 font-semibold">Nama</th>
                <th className="px-3 py-2.5 font-semibold hidden sm:table-cell">Ukuran</th>
                <th className="px-3 py-2.5 font-semibold hidden md:table-cell">Diubah</th>
                <th className="px-3 py-2.5 font-semibold text-right">Aksi</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
              {items.map((node) => {
                const isSelected = selectedIds.has(node.id);
                return (
                  <tr
                    key={node.id}
                    className={`hover:bg-zinc-50 dark:hover:bg-zinc-800/40 ${
                      isSelected ? 'bg-sky-50/50 dark:bg-sky-950/20' : ''
                    }`}
                  >
                    <td className="px-3 py-2.5">
                      <button
                        type="button"
                        onClick={() => toggleSelect(node.id)}
                        aria-label={`Pilih ${node.name}`}
                      >
                        {isSelected ? (
                          <CheckSquare className="w-4 h-4 text-sky-600" />
                        ) : (
                          <Square className="w-4 h-4 text-zinc-400" />
                        )}
                      </button>
                    </td>
                    <td className="px-3 py-2.5 max-w-xs sm:max-w-md">
                      <button
                        type="button"
                        onClick={() => openItem(node)}
                        className="flex items-center gap-2.5 w-full text-left group"
                      >
                        <FileTypeBadge type={node.type} mimeType={node.mimeType} extension={node.extension} />
                        <span className="font-medium truncate group-hover:text-sky-600 dark:group-hover:text-sky-400">
                          {node.name}
                        </span>
                        {node.isShared && (
                          <span className="px-1.5 py-0.5 rounded bg-sky-500/15 text-sky-700 dark:text-sky-300 text-[10px] font-medium shrink-0">
                            Dibagikan
                          </span>
                        )}
                      </button>
                    </td>
                    <td className="px-3 py-2.5 text-zinc-500 hidden sm:table-cell whitespace-nowrap">
                      {node.type === 'FOLDER' ? '—' : formatBytes(node.sizeBytes)}
                    </td>
                    <td className="px-3 py-2.5 text-zinc-500 hidden md:table-cell whitespace-nowrap">
                      {formatShortDate(node.updatedAt)}
                    </td>
                    <td className="px-3 py-2.5 text-right whitespace-nowrap">
                      <div className="inline-flex items-center gap-1">
                        <button
                          type="button"
                          onClick={() => void handleToggleStar(node)}
                          title={node.isStarred ? 'Hapus dari Favorit' : 'Tandai Favorit'}
                          aria-label={`Favorit ${node.name}`}
                          className={`p-1.5 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 ${
                            node.isStarred ? 'text-amber-500' : 'text-zinc-400 hover:text-amber-500'
                          }`}
                        >
                          <Star className={`w-3.5 h-3.5 ${node.isStarred ? 'fill-amber-400' : ''}`} />
                        </button>
                        <button
                          type="button"
                          onClick={() => setSharingNode(node)}
                          title="Bagikan"
                          aria-label={`Bagikan ${node.name}`}
                          className="p-1.5 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-500 hover:text-sky-600"
                        >
                          <Link2 className="w-3.5 h-3.5" />
                        </button>
                        <a
                          href={nodesApi.downloadUrl(node.id)}
                          title="Unduh"
                          aria-label={`Unduh ${node.name}`}
                          className="p-1.5 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-500"
                        >
                          <Download className="w-3.5 h-3.5" />
                        </a>
                        <button
                          type="button"
                          onClick={() => {
                            setRenamingNode(node);
                            setRenameValue(node.name);
                          }}
                          title="Ganti Nama"
                          aria-label={`Ganti nama ${node.name}`}
                          className="p-1.5 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-500"
                        >
                          <Pencil className="w-3.5 h-3.5" />
                        </button>
                        <button
                          type="button"
                          onClick={() => setPickerState({ open: true, mode: 'move', ids: [node.id] })}
                          title="Pindahkan"
                          aria-label={`Pindahkan ${node.name}`}
                          className="p-1.5 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-500"
                        >
                          <FolderInput className="w-3.5 h-3.5" />
                        </button>
                        <button
                          type="button"
                          onClick={() => void handleTrashIds([node.id])}
                          title="Hapus"
                          aria-label={`Hapus ${node.name}`}
                          className="p-1.5 rounded hover:bg-rose-50 dark:hover:bg-rose-950/40 text-zinc-500 hover:text-rose-600"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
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

      {/* Create Folder Modal */}
      {createFolderOpen && (
        <div
          role="dialog"
          aria-modal="true"
          className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-zinc-950/60 backdrop-blur-xs"
        >
          <form
            onSubmit={(e) => void handleCreateFolder(e)}
            className="w-full max-w-sm rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-5 space-y-4 shadow-xl"
          >
            <h2 className="text-base font-semibold">Buat Folder Baru</h2>
            <input
              type="text"
              required
              autoFocus
              value={newFolderName}
              onChange={(e) => setNewFolderName(e.target.value)}
              placeholder="Nama folder"
              className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-sky-500"
            />
            <div className="flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setCreateFolderOpen(false)}
                className="px-3.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs font-medium"
              >
                Batal
              </button>
              <button
                type="submit"
                className="px-4 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-white text-xs font-medium"
              >
                Buat Folder
              </button>
            </div>
          </form>
        </div>
      )}

      {/* Rename Modal */}
      {renamingNode && (
        <div
          role="dialog"
          aria-modal="true"
          className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-zinc-950/60 backdrop-blur-xs"
        >
          <form
            onSubmit={(e) => void handleRenameSubmit(e)}
            className="w-full max-w-sm rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-5 space-y-4 shadow-xl"
          >
            <h2 className="text-base font-semibold">Ganti Nama</h2>
            <input
              type="text"
              required
              autoFocus
              value={renameValue}
              onChange={(e) => setRenameValue(e.target.value)}
              className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-sky-500"
            />
            <div className="flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setRenamingNode(null)}
                className="px-3.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs font-medium"
              >
                Batal
              </button>
              <button
                type="submit"
                className="px-4 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-white text-xs font-medium"
              >
                Simpan
              </button>
            </div>
          </form>
        </div>
      )}

      <FolderPickerModal
        isOpen={pickerState.open}
        mode={pickerState.mode}
        excludedIds={new Set(pickerState.ids)}
        onClose={() => setPickerState((s) => ({ ...s, open: false }))}
        onConfirm={handleMoveOrCopyConfirm}
      />

      <ShareModal
        node={sharingNode}
        onClose={() => setSharingNode(null)}
        onChanged={() => void fetchNodes()}
      />

      {/* Create Text / Markdown File Modal */}
      {createFileOpen && (
        <div
          role="dialog"
          aria-modal="true"
          className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-zinc-950/60 backdrop-blur-xs"
        >
          <form
            onSubmit={(e) => void handleCreateFile(e)}
            className="w-full max-w-lg rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-5 space-y-4 shadow-xl"
          >
            <h2 className="text-base font-semibold">Buat File Teks / Markdown Baru</h2>
            <div>
              <label className="block text-xs font-medium mb-1">Nama File</label>
              <input
                type="text"
                required
                autoFocus
                value={newFileName}
                onChange={(e) => setNewFileName(e.target.value)}
                placeholder="catatan.md"
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-sky-500"
              />
            </div>
            <div>
              <label className="block text-xs font-medium mb-1">Isi Awal (opsional)</label>
              <textarea
                rows={7}
                value={newFileContent}
                onChange={(e) => setNewFileContent(e.target.value)}
                placeholder="# Catatan Baru..."
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 font-mono text-xs focus:outline-none focus:ring-2 focus:ring-sky-500"
              />
            </div>
            <div className="flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setCreateFileOpen(false)}
                className="px-3.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs font-medium"
              >
                Batal
              </button>
              <button
                type="submit"
                className="px-4 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-white text-xs font-medium"
              >
                Simpan File
              </button>
            </div>
          </form>
        </div>
      )}

      {/* Duplicate File Detector Modal */}
      {duplicatesOpen && (
        <div
          role="dialog"
          aria-modal="true"
          className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-zinc-950/60 backdrop-blur-xs"
        >
          <div className="w-full max-w-2xl rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 shadow-xl overflow-hidden">
            <div className="flex items-center justify-between px-5 py-4 border-b border-zinc-200 dark:border-zinc-800">
              <div>
                <h2 className="text-base font-semibold">Detektor File Duplikat (SHA-256)</h2>
                <p className="text-xs text-zinc-500">
                  Potensi ruang disk yang bisa dihemat: <strong>{formatBytes(duplicateWastedBytes)}</strong>
                </p>
              </div>
              <button type="button" onClick={() => setDuplicatesOpen(false)} aria-label="Tutup">
                <X className="w-4 h-4 text-zinc-400" />
              </button>
            </div>

            <div className="p-5 max-h-[65vh] overflow-y-auto space-y-3 text-xs">
              {loadingDuplicates ? (
                <div className="py-10 text-center text-zinc-500">Memindai hash SHA-256 file Anda...</div>
              ) : duplicateGroups.length === 0 ? (
                <div className="py-10 text-center text-zinc-500">
                  Bagus! Tidak ditemukan file duplikat di Drive Anda.
                </div>
              ) : (
                duplicateGroups.map((g) => (
                  <div key={g.sha256} className="rounded-lg border border-zinc-200 dark:border-zinc-800 p-3 space-y-2">
                    <div className="flex items-center justify-between text-[11px] text-zinc-500">
                      <span className="font-mono">SHA256: {g.sha256.slice(0, 16)}…</span>
                      <span>
                        {g.count} salinan · Hemat <strong>{formatBytes(g.wastedBytes)}</strong>
                      </span>
                    </div>
                    <ul className="divide-y divide-zinc-100 dark:divide-zinc-800">
                      {g.files.map((f, idx) => (
                        <li key={f.id} className="py-1.5 flex items-center justify-between gap-2">
                          <span className="truncate font-mono" title={f.relPath}>
                            /{f.relPath}
                          </span>
                          {idx === 0 ? (
                            <span className="px-2 py-0.5 rounded bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 text-[10px] font-semibold shrink-0">
                              Asli (Disimpan)
                            </span>
                          ) : (
                            <button
                              type="button"
                              onClick={async () => {
                                await handleTrashIds([f.id]);
                                await openDuplicatesModal();
                              }}
                              className="px-2 py-0.5 rounded bg-rose-50 dark:bg-rose-950/50 text-rose-600 hover:bg-rose-100 text-[10px] font-medium shrink-0"
                            >
                              Hapus ke Sampah
                            </button>
                          )}
                        </li>
                      ))}
                    </ul>
                  </div>
                ))
              )}
            </div>

            <div className="flex items-center justify-between px-5 py-3 border-t border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/50">
              {duplicateGroups.length > 0 ? (
                <button
                  type="button"
                  onClick={() => void handleTrashDuplicateExtras()}
                  className="px-3.5 py-1.5 rounded-lg bg-rose-600 hover:bg-rose-500 text-white text-xs font-medium"
                >
                  Hapus Semua Salinan Ekstra ({formatBytes(duplicateWastedBytes)})
                </button>
              ) : (
                <span />
              )}
              <button
                type="button"
                onClick={() => setDuplicatesOpen(false)}
                className="px-4 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs font-medium"
              >
                Tutup
              </button>
            </div>
          </div>
        </div>
      )}

      <PreviewModal
        item={previewNode}
        streamUrl={previewNode ? nodesApi.streamUrl(previewNode.id) : ''}
        downloadUrl={previewNode ? nodesApi.downloadUrl(previewNode.id) : undefined}
        loadTextPreview={() =>
          previewNode ? nodesApi.fetchPreviewText(previewNode.id) : Promise.resolve({ text: '', truncated: false })
        }
        onSaveText={
          previewNode
            ? async (newContent) => {
                const updated = await nodesApi.updateContent(previewNode.id, newContent);
                setPreviewNode(updated);
                showToast('success', `${updated.name} berhasil disimpan`);
                await refreshUser();
                await fetchNodes();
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
