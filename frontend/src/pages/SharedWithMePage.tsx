import { CollectionHeading, CollectionEmpty } from '../components/layout/CollectionLayout';
import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from 'react';
import { useSearchParams } from 'react-router-dom';
import {
  ChevronRight,
  Download,
  FilePlus2,
  FolderPlus,
  Grid2x2,
  List,
  Upload,
  Users,
} from 'lucide-react';
import { ApiRequestError, sharedWithMeApi } from '../api/client';
import { DriveDialog } from '../components/drive/DriveDialog';
import { FileVisual, type FileVisualSource } from '../components/drive/FileVisual';
import { PreviewModal } from '../components/preview/PreviewModal';

function sharedVisualSource(shareId: string): FileVisualSource {
  return {
    thumbnailUrl: (id, updatedAt) => sharedWithMeApi.thumbnailUrl(shareId, id, updatedAt),
    streamUrl: (id) => sharedWithMeApi.streamUrl(shareId, id),
    fetchPreviewText: (id, options) => sharedWithMeApi.fetchPreviewText(shareId, id, options),
  };
}
import { useAuth } from '../contexts/AuthContext';
import { useToast } from '../contexts/ToastContext';
import type { DriveNode, SharedWithMeBrowseResult, SharedWithMeItem } from '../types/api';
import { formatBytes, formatShortDate } from '../utils/format';

export function SharedWithMePage() {
  const [params] = useSearchParams();
  return <SharedFolderView key={JSON.stringify([params.get('share'), params.get('folder')])} />;
}

function SharedFolderView() {
  const [searchParams, setSearchParams] = useSearchParams();
  const activeShareId = searchParams.get('share') || null;
  const activeFolderId = searchParams.get('folder') || null;

  const { refreshUser } = useAuth();
  const { showToast } = useToast();

  const [rootItems, setRootItems] = useState<SharedWithMeItem[]>([]);
  const [browseData, setBrowseData] = useState<SharedWithMeBrowseResult | null>(null);
  const [viewMode, setViewMode] = useState<'grid' | 'list'>(() =>
    localStorage.getItem('dikaricloud_shared_view') === 'list' ? 'list' : 'grid'
  );
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');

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

  const loadRoot = useCallback(async () => {
    setLoading(true);
    setLoadError('');
    try {
      const list = await sharedWithMeApi.list();
      setRootItems(list);
    } catch (err) {
      setLoadError(err instanceof ApiRequestError ? err.message : 'Gagal memuat item yang dibagikan kepada Anda.');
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
        setLoadError(err instanceof ApiRequestError ? err.message : 'Gagal membuka folder bersama.');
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
    () => rootItems.filter((it) => it.node.type === 'FILE'),
    [rootItems]
  );
  const browseFiles = useMemo(
    () => (browseData?.items || []).filter((it) => it.type === 'FILE'),
    [browseData]
  );
  const activeFiles = activeShareId ? browseFiles : rootFiles.map((it) => it.node);
  const previewIdx = useMemo(
    () => (previewTarget ? activeFiles.findIndex((f) => f.id === previewTarget.node.id) : -1),
    [activeFiles, previewTarget]
  );

  const handleCreateSubfolder = async (e: FormEvent) => {
    e.preventDefault();
    if (!browseData || !newFolderName.trim()) return;
    try {
      await sharedWithMeApi.createFolder(browseData.shareId, browseData.currentFolder.id, newFolderName.trim());
      setCreateFolderOpen(false);
      setNewFolderName('');
      showToast('success', 'Subfolder bersama dibuat');
      await loadBrowse(browseData.shareId, browseData.currentFolder.id);
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal membuat folder');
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
      showToast('success', 'File bersama dibuat');
      await refreshUser();
      await loadBrowse(browseData.shareId, browseData.currentFolder.id);
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal membuat file');
    }
  };

  const handleUploadFiles = async (files: File[]) => {
    if (!files.length || !browseData || uploadProgress) return;
    let completed = 0;
    setUploadProgress({ completed, total: files.length });
    try {
      for (const f of files) {
        await sharedWithMeApi.uploadFile(browseData.shareId, browseData.currentFolder.id, f);
        completed++;
        setUploadProgress({ completed, total: files.length });
      }
      showToast('success', `${completed} file diunggah ke “${browseData.currentFolder.name}”.`);
    } catch (err) {
      const reason = err instanceof ApiRequestError ? err.message : 'Koneksi terputus.';
      showToast('error', `${completed} dari ${files.length} file selesai. Unggahan berhenti pada “${files[completed].name}”. ${reason}`);
    } finally {
      setUploadProgress(null);
      if (completed > 0) {
        await Promise.all([refreshUser(), loadBrowse(browseData.shareId, browseData.currentFolder.id)]);
      }
    }
  };

  const viewSwitch = (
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
  );

  return (
    <div className="workspace-page">
      {/* Header */}
      {!activeShareId ? (
        <CollectionHeading title="Dibagikan ke saya" details={!loading && !loadError && rootItems.length > 0 ? `${rootItems.length} item dari anggota keluarga` : undefined}>
          {!loading && !loadError && rootItems.length > 0 && viewSwitch}
        </CollectionHeading>
      ) : (
        <div className="flex flex-wrap items-end justify-between gap-4 border-b border-[var(--rule)] pb-4">
          <div className="min-w-0 space-y-2">
            <nav aria-label="Lokasi folder bersama" className="flex max-w-full items-center gap-1 overflow-x-auto text-sm">
              <button
                type="button"
                onClick={() => setSearchParams({})}
                className="inline-flex shrink-0 items-center gap-1.5 py-1 rounded-md font-medium text-[var(--muted)] hover:bg-zinc-200/70 dark:hover:bg-zinc-800"
              >
                <Users className="w-4 h-4" />
                <span>Dibagikan ke saya</span>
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
                Pemilik: <strong className="text-[var(--ink)]">@{browseData.ownerUsername}</strong> · Izin Anda:{' '}
                <span className="font-semibold text-[var(--accent-text)]">
                  {browseData.permission === 'EDITOR' ? 'Editor' : 'Lihat dan unduh'}
                </span>
              </p>
            )}
          </div>

          {browseData && (
            <div className="flex flex-wrap items-center gap-2">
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
                  <button
                    type="button"
                    onClick={() => setCreateFileOpen(true)}
                    className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--surface)] text-xs font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800"
                  >
                    <FilePlus2 className="w-4 h-4 text-[var(--accent-text)]" /> File teks
                  </button>
                  <button
                    type="button"
                    onClick={() => setCreateFolderOpen(true)}
                    className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--surface)] text-xs font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800"
                  >
                    <FolderPlus className="w-4 h-4 text-[var(--accent-text)]" /> Folder baru
                  </button>
                  <button
                    type="button"
                    disabled={Boolean(uploadProgress)}
                    onClick={() => fileInputRef.current?.click()}
                    className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg action-primary disabled:opacity-50 text-xs font-medium"
                  >
                    <Upload className="w-4 h-4" /> {uploadProgress ? `Mengunggah · ${uploadProgress.completed}/${uploadProgress.total}` : 'Unggah file'}
                  </button>
                </>
              )}
              {viewSwitch}
              <a
                href={sharedWithMeApi.downloadUrl(browseData.shareId, browseData.currentFolder.id)}
                onClick={() => showToast('info', `Mengunduh "${browseData.currentFolder.name}"…`)}
                className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--surface)] text-xs font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800"
              >
                <Download className="w-4 h-4" /> Unduh ZIP
              </a>
            </div>
          )}
        </div>
      )}

      {/* Body */}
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
            className="ml-2 font-semibold text-[var(--accent-text)] underline">Coba lagi</button>
        </div>
      ) : !activeShareId ? (
        rootItems.length === 0 ? (
          <CollectionEmpty icon={<Users className="size-6" />} title="Belum ada item bersama">
            File dan folder yang dibagikan keluarga kepada Anda akan muncul di sini.
          </CollectionEmpty>
        ) : viewMode === 'grid' ? (
          <ul className="shared-grid">
            {rootItems.map(it => (
              <li key={it.shareId} className="shared-tile">
                <button type="button" className="shared-open" aria-label={'Buka ' + it.node.name}
                  onClick={() => {
                    if (it.node.type === 'FOLDER') setSearchParams({ share: it.shareId, folder: it.node.id });
                    else setPreviewTarget({ shareId: it.shareId, permission: it.permission, node: it.node });
                  }}>
                  <span className="drive-thumbnail flex h-24 w-full items-center justify-center overflow-hidden sm:h-28">
                    <FileVisual node={it.node} thumbnails source={sharedVisualSource(it.shareId)} large />
                  </span>
                  <span className="block truncate px-3 pt-3 text-sm font-semibold" title={it.node.name}>{it.node.name}</span>
                </button>
                <div className="shared-meta">
                  <span className="truncate" title={it.ownerUsername}>@{it.ownerUsername}</span>
                  <span>{it.node.type === 'FOLDER' ? 'Folder' : formatBytes(it.node.sizeBytes)}</span>
                </div>
                <div className="shared-controls">
                  <span>{it.permission === 'EDITOR' ? 'Editor' : 'Lihat dan unduh'}{it.isFamilyWide && ' · Semua keluarga'}</span>
                  <a href={sharedWithMeApi.downloadUrl(it.shareId, it.node.id)}
                    onClick={() => showToast('info', `Mengunduh "${it.node.name}"…`)}
                    className="rail-icon"
                    aria-label={'Unduh ' + it.node.name} title="Unduh"><Download size={16} /></a>
                </div>
              </li>
            ))}
          </ul>
        ) : (
          <div className="overflow-x-auto border-y border-[var(--rule)]">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-[var(--rule)] bg-[var(--paper)] text-[var(--muted)]">
                <tr>
                  <th className="px-4 py-3 font-semibold">Nama</th>
                  <th className="px-4 py-3 font-semibold hidden sm:table-cell">Pemilik</th>
                  <th className="px-4 py-3 font-semibold hidden md:table-cell">Ukuran</th>
                  <th className="px-4 py-3 font-semibold text-right">Aksi</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--rule)]">
                {rootItems.map((it) => (
                  <tr key={it.shareId} className="hover:bg-[var(--paper)]">
                    <td className="px-4 py-2.5">
                      <button
                        type="button"
                        onClick={() => {
                          if (it.node.type === 'FOLDER') setSearchParams({ share: it.shareId, folder: it.node.id });
                          else setPreviewTarget({ shareId: it.shareId, permission: it.permission, node: it.node });
                        }}
                        className="flex items-center gap-2.5 text-left group"
                      >
                        <FileVisual node={it.node} thumbnails source={sharedVisualSource(it.shareId)} />
                        <span className="min-w-0">
                          <span className="block truncate text-sm font-semibold group-hover:text-[var(--accent-text)]" title={it.node.name}>{it.node.name}</span>
                          <span className="block text-[11px] text-[var(--muted)] sm:hidden">
                            @{it.ownerUsername} · {it.permission === 'EDITOR' ? 'Editor' : 'Lihat dan unduh'}
                          </span>
                        </span>
                      </button>
                    </td>
                    <td className="px-4 py-2.5 text-[var(--muted)] hidden sm:table-cell">
                      @{it.ownerUsername} · {it.permission === 'EDITOR' ? 'Editor' : 'Lihat & unduh'}
                    </td>
                    <td className="px-4 py-2.5 text-[var(--muted)] tabular-nums hidden md:table-cell">
                      {it.node.type === 'FOLDER' ? '—' : formatBytes(it.node.sizeBytes)}
                    </td>
                    <td className="px-4 py-2.5 text-right">
                      <a
                        href={sharedWithMeApi.downloadUrl(it.shareId, it.node.id)}
                        onClick={() => showToast('info', `Mengunduh "${it.node.name}"…`)}
                        className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-[var(--rule)] hover:border-[var(--border-strong)] font-medium"
                      >
                        <Download className="w-3.5 h-3.5" /> Unduh
                      </a>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )
      ) : browseData && browseData.items.length === 0 ? (
        <CollectionEmpty icon={<Users className="size-6" />} title="Folder bersama kosong">
          Belum ada file atau subfolder di lokasi ini.
        </CollectionEmpty>
      ) : viewMode === 'grid' && browseData ? (
        <div className="drive-grid">
          {browseData.items.map((n) => (
            <div
              key={n.id}
              className="drive-tile group relative rounded-xl border border-[var(--rule)] hover:border-[var(--border-strong)] transition-all overflow-hidden bg-[var(--surface)]"
            >
              <button
                type="button"
                onClick={() => {
                  if (n.type === 'FOLDER') {
                    setSearchParams({ share: browseData.shareId, folder: n.id });
                  } else {
                    setPreviewTarget({ shareId: browseData.shareId, permission: browseData.permission, node: n });
                  }
                }}
                aria-label={`Buka ${n.name}`}
                className="drive-thumbnail h-28 w-full flex items-center justify-center overflow-hidden bg-[var(--paper)] border-b border-[var(--rule)]"
              >
                <FileVisual node={n} thumbnails source={sharedVisualSource(browseData.shareId)} large />
              </button>

              <div className="p-3 flex flex-col gap-1.5">
                <button
                  type="button"
                  onClick={() => {
                    if (n.type === 'FOLDER') {
                      setSearchParams({ share: browseData.shareId, folder: n.id });
                    } else {
                      setPreviewTarget({ shareId: browseData.shareId, permission: browseData.permission, node: n });
                    }
                  }}
                  className="text-left text-sm font-semibold truncate hover:text-[var(--accent-text)]"
                  title={n.name}
                >
                  {n.name}
                </button>
                <div className="flex items-center justify-between text-[11px] tabular-nums text-[var(--muted)]">
                  <span>{n.type === 'FOLDER' ? 'Folder' : formatBytes(n.sizeBytes)}</span>
                  <span>{formatShortDate(n.updatedAt)}</span>
                </div>

                <div className="flex items-center justify-end gap-0.5 pt-1 border-t border-[var(--rule)]">
                  <a
                    href={sharedWithMeApi.downloadUrl(browseData.shareId, n.id)}
                    onClick={() => showToast('info', `Mengunduh "${n.name}"…`)}
                    title="Unduh"
                    aria-label={`Unduh ${n.name}`}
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
        <div className="overflow-x-auto border-y border-[var(--rule)]">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-[var(--rule)] bg-[var(--paper)] text-[var(--muted)]">
              <tr>
                <th className="px-4 py-3 font-semibold">Nama</th>
                <th className="px-4 py-3 font-semibold hidden sm:table-cell">Ukuran</th>
                <th className="px-4 py-3 font-semibold hidden md:table-cell">Diubah</th>
                <th className="px-4 py-3 font-semibold text-right">Aksi</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--rule)]">
              {(browseData?.items || []).map((n) => (
                <tr key={n.id} className="hover:bg-[var(--paper)]">
                  <td className="px-4 py-2.5">
                    <button
                      type="button"
                      onClick={() => {
                        if (n.type === 'FOLDER') {
                          setSearchParams({ share: browseData!.shareId, folder: n.id });
                        } else {
                          setPreviewTarget({ shareId: browseData!.shareId, permission: browseData!.permission, node: n });
                        }
                      }}
                      className="flex items-center gap-2.5 text-left group"
                    >
                      <FileVisual node={n} thumbnails source={sharedVisualSource(browseData!.shareId)} />
                      <span className="min-w-0 break-all text-sm font-semibold group-hover:text-[var(--accent-text)]">
                        {n.name}
                      </span>
                    </button>
                  </td>
                  <td className="px-4 py-2.5 text-[var(--muted)] tabular-nums hidden sm:table-cell">
                    {n.type === 'FOLDER' ? '—' : formatBytes(n.sizeBytes)}
                  </td>
                  <td className="px-4 py-2.5 text-[var(--muted)] tabular-nums hidden md:table-cell">
                    {formatShortDate(n.updatedAt)}
                  </td>
                  <td className="px-4 py-2.5 text-right">
                    <a
                      href={sharedWithMeApi.downloadUrl(browseData!.shareId, n.id)}
                      onClick={() => showToast('info', `Mengunduh "${n.name}"…`)}
                      className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-[var(--rule)] hover:border-[var(--border-strong)] font-medium"
                    >
                      <Download className="w-3.5 h-3.5" /> Unduh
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
            <h2 id="shared-folder-title" className="text-base font-semibold">Buat folder bersama</h2>
            <input
              type="text"
              required
              autoFocus
              aria-label="Nama folder"
              value={newFolderName}
              onChange={(e) => setNewFolderName(e.target.value)}
              placeholder="Nama folder"
              className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
            />
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setCreateFolderOpen(false)} className="px-3.5 py-1.5 rounded-lg border text-xs font-medium">
                Batal
              </button>
              <button type="submit" className="px-4 py-1.5 rounded-lg action-primary text-xs font-medium">
                Buat
              </button>
            </div>
          </form>
        </DriveDialog>
      )}

      {/* Create Text File Modal */}
      {createFileOpen && (
        <DriveDialog titleId="shared-file-title" width="max-w-lg" onCancel={() => setCreateFileOpen(false)}>
          <form onSubmit={(e) => void handleCreateFile(e)} className="p-5 space-y-4">
            <h2 id="shared-file-title" className="text-base font-semibold">Buat file teks bersama</h2>
            <input
              type="text"
              required
              autoFocus
              aria-label="Nama file"
              value={newFileName}
              onChange={(e) => setNewFileName(e.target.value)}
              className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
            />
            <textarea
              rows={6}
              aria-label="Isi file"
              value={newFileContent}
              onChange={(e) => setNewFileContent(e.target.value)}
              placeholder="# Catatan bersama…"
              className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 font-mono text-xs"
            />
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setCreateFileOpen(false)} className="px-3.5 py-1.5 rounded-lg border text-xs font-medium">
                Batal
              </button>
              <button type="submit" className="px-4 py-1.5 rounded-lg action-primary text-xs font-medium">
                Simpan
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
            ? async (newContent) => {
                const updated = await sharedWithMeApi.updateContent(
                  previewTarget.shareId,
                  previewTarget.node.id,
                  newContent
                );
                setPreviewTarget({ ...previewTarget, node: updated });
                showToast('success', 'Perubahan disimpan ke folder bersama');
                await refreshUser();
                if (activeShareId) {
                  await loadBrowse(activeShareId, activeFolderId);
                }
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
