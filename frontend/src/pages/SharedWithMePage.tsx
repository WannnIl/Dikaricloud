import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from 'react';
import { useSearchParams } from 'react-router-dom';
import {
  ChevronRight,
  Download,
  Eye,
  FilePlus2,
  FolderPlus,
  Pencil,
  Upload,
  Users,
} from 'lucide-react';
import { ApiRequestError, sharedWithMeApi } from '../api/client';
import { FileTypeBadge } from '../components/drive/FileTypeBadge';
import { PreviewModal } from '../components/preview/PreviewModal';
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

  const browseFiles = useMemo(
    () => (browseData?.items || []).filter((it) => it.type === 'FILE'),
    [browseData]
  );
  const previewIdx = useMemo(
    () => (previewTarget ? browseFiles.findIndex((f) => f.id === previewTarget.node.id) : -1),
    [browseFiles, previewTarget]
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

  return (
    <div className="flex-1 flex flex-col p-4 sm:p-6 lg:p-8 gap-5">
      {/* Header */}
      {!activeShareId ? (
        <div>
          <h1 className="text-lg font-bold">Dibagikan kepada Saya</h1>
          <p className="text-xs text-zinc-500 dark:text-zinc-400 mt-0.5">
            File dan folder pribadi yang dibagikan oleh anggota keluarga lain kepada akun Anda.
          </p>
        </div>
      ) : (
        <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
          <div className="space-y-1">
            <div className="flex items-center flex-wrap gap-1 text-sm">
              <button
                type="button"
                onClick={() => setSearchParams({})}
                className="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg font-semibold text-zinc-500 hover:bg-zinc-200/70 dark:hover:bg-zinc-800"
              >
                <Users className="w-4 h-4" />
                <span>Dibagikan ke Saya</span>
              </button>
              {browseData?.breadcrumbs.map((b, idx) => (
                <div key={b.id} className="inline-flex items-center gap-1">
                  <ChevronRight className="w-4 h-4 text-zinc-400" />
                  <button
                    type="button"
                    onClick={() => setSearchParams({ share: browseData.shareId, folder: b.id })}
                    className={`px-2 py-1 rounded-lg hover:bg-zinc-200/70 dark:hover:bg-zinc-800 ${
                      idx === browseData.breadcrumbs.length - 1 ? 'font-bold' : 'text-zinc-500'
                    }`}
                  >
                    {b.name}
                  </button>
                </div>
              ))}
            </div>
            {browseData && (
              <p className="text-xs text-zinc-500 px-2">
                Pemilik: <strong>@{browseData.ownerUsername}</strong> · Izin Anda:{' '}
                <span className="font-semibold text-sky-600 dark:text-sky-400">
                  {browseData.permission === 'EDITOR' ? 'Kolaborator (Editor)' : 'Hanya Lihat (Viewer)'}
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
                    className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-900 text-xs font-medium"
                  >
                    <FilePlus2 className="w-4 h-4 text-sky-600" /> File Teks
                  </button>
                  <button
                    type="button"
                    onClick={() => setCreateFolderOpen(true)}
                    className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-900 text-xs font-medium"
                  >
                    <FolderPlus className="w-4 h-4 text-sky-600" /> Folder Baru
                  </button>
                  <button
                    type="button"
                    disabled={Boolean(uploadProgress)}
                    onClick={() => fileInputRef.current?.click()}
                    className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-white text-xs font-medium"
                  >
                    <Upload className="w-4 h-4" /> {uploadProgress ? `Mengunggah · ${uploadProgress.completed}/${uploadProgress.total}` : 'Unggah file'}
                  </button>
                </>
              )}
              <a
                href={sharedWithMeApi.downloadUrl(browseData.shareId, browseData.currentFolder.id)}
                className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-900 text-xs font-medium"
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
            <div key={i} className="h-14 rounded-lg bg-zinc-200/60 dark:bg-zinc-900 animate-pulse" />
          ))}
        </div>
      ) : loadError ? (
        <div role="alert" className="rounded-xl border border-rose-200 p-4 text-sm dark:border-rose-900">
          {loadError}
          <button type="button" onClick={() => void (activeShareId ? loadBrowse(activeShareId, activeFolderId) : loadRoot())}
            className="ml-2 font-semibold text-sky-700 underline dark:text-sky-400">Coba lagi</button>
        </div>
      ) : !activeShareId ? (
        rootItems.length === 0 ? (
          <div className="flex-1 flex flex-col items-center justify-center rounded-2xl border border-dashed border-zinc-300 dark:border-zinc-800 py-16 text-center">
            <Users className="w-10 h-10 text-zinc-400 mb-3" />
            <h2 className="text-sm font-semibold">Belum ada item yang dibagikan ke Anda</h2>
            <p className="text-xs text-zinc-500 mt-1 max-w-sm">
              Jika anggota keluarga lain membagikan folder atau file lewat menu Bagikan → Anggota Keluarga, itemnya akan muncul di sini.
            </p>
          </div>
        ) : (
          <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/50 text-zinc-500">
                <tr>
                  <th className="px-4 py-3 font-semibold">Nama Item</th>
                  <th className="px-4 py-3 font-semibold">Pemilik</th>
                  <th className="px-4 py-3 font-semibold">Akses</th>
                  <th className="px-4 py-3 font-semibold hidden sm:table-cell">Ukuran</th>
                  <th className="px-4 py-3 font-semibold text-right">Aksi</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                {rootItems.map((it) => (
                  <tr key={it.shareId} className="hover:bg-zinc-50 dark:hover:bg-zinc-800/40">
                    <td className="px-4 py-3">
                      <button
                        type="button"
                        onClick={() => {
                          if (it.node.type === 'FOLDER') {
                            setSearchParams({ share: it.shareId, folder: it.node.id });
                          } else {
                            setPreviewTarget({ shareId: it.shareId, permission: it.permission, node: it.node });
                          }
                        }}
                        className="flex items-center gap-2.5 text-left group"
                      >
                        <FileTypeBadge type={it.node.type} mimeType={it.node.mimeType} extension={it.node.extension} />
                        <span className="font-medium group-hover:text-sky-600 dark:group-hover:text-sky-400">
                          {it.node.name}
                        </span>
                      </button>
                    </td>
                    <td className="px-4 py-3 text-zinc-600 dark:text-zinc-300">
                      @{it.ownerUsername}
                    </td>
                    <td className="px-4 py-3">
                      <div className="flex items-center gap-1.5">
                        <span
                          className={`inline-flex items-center gap-1 px-2 py-0.5 rounded font-medium text-[10px] ${
                            it.permission === 'EDITOR'
                              ? 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300'
                              : 'bg-sky-500/15 text-sky-700 dark:text-sky-300'
                          }`}
                        >
                          {it.permission === 'EDITOR' ? <Pencil className="w-3 h-3" /> : <Eye className="w-3 h-3" />}
                          {it.permission === 'EDITOR' ? 'Editor' : 'Viewer'}
                        </span>
                        {it.isFamilyWide && (
                          <span className="px-1.5 py-0.5 rounded bg-zinc-200/80 dark:bg-zinc-800 text-[10px] font-medium">
                            Semua Keluarga
                          </span>
                        )}
                      </div>
                    </td>
                    <td className="px-4 py-3 text-zinc-500 hidden sm:table-cell">
                      {it.node.type === 'FOLDER' ? 'Folder' : formatBytes(it.node.sizeBytes)}
                    </td>
                    <td className="px-4 py-3 text-right">
                      <a
                        href={sharedWithMeApi.downloadUrl(it.shareId, it.node.id)}
                        className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:border-sky-500 font-medium"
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
        <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 py-16 text-center text-xs text-zinc-500">
          Folder bersama ini masih kosong.
        </div>
      ) : (
        <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/50 text-zinc-500">
              <tr>
                <th className="px-4 py-3 font-semibold">Nama</th>
                <th className="px-4 py-3 font-semibold hidden sm:table-cell">Ukuran</th>
                <th className="px-4 py-3 font-semibold hidden md:table-cell">Diubah</th>
                <th className="px-4 py-3 font-semibold text-right">Aksi</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
              {(browseData?.items || []).map((n) => (
                <tr key={n.id} className="hover:bg-zinc-50 dark:hover:bg-zinc-800/40">
                  <td className="px-4 py-3">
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
                      <FileTypeBadge type={n.type} mimeType={n.mimeType} extension={n.extension} />
                      <span className="font-medium group-hover:text-sky-600 dark:group-hover:text-sky-400">
                        {n.name}
                      </span>
                    </button>
                  </td>
                  <td className="px-4 py-3 text-zinc-500 hidden sm:table-cell">
                    {n.type === 'FOLDER' ? '—' : formatBytes(n.sizeBytes)}
                  </td>
                  <td className="px-4 py-3 text-zinc-500 hidden md:table-cell">
                    {formatShortDate(n.updatedAt)}
                  </td>
                  <td className="px-4 py-3 text-right">
                    <a
                      href={sharedWithMeApi.downloadUrl(browseData!.shareId, n.id)}
                      className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:border-sky-500 font-medium"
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
        <div role="dialog" aria-modal="true" className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-zinc-950/60 backdrop-blur-xs">
          <form onSubmit={(e) => void handleCreateSubfolder(e)} className="w-full max-w-sm rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-5 space-y-4 shadow-xl">
            <h2 className="text-base font-semibold">Buat Folder Bersama</h2>
            <input
              type="text"
              required
              autoFocus
              value={newFolderName}
              onChange={(e) => setNewFolderName(e.target.value)}
              placeholder="Nama folder"
              className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
            />
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setCreateFolderOpen(false)} className="px-3.5 py-1.5 rounded-lg border text-xs font-medium">
                Batal
              </button>
              <button type="submit" className="px-4 py-1.5 rounded-lg bg-sky-600 text-white text-xs font-medium">
                Buat
              </button>
            </div>
          </form>
        </div>
      )}

      {/* Create Text File Modal */}
      {createFileOpen && (
        <div role="dialog" aria-modal="true" className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-zinc-950/60 backdrop-blur-xs">
          <form onSubmit={(e) => void handleCreateFile(e)} className="w-full max-w-lg rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-5 space-y-4 shadow-xl">
            <h2 className="text-base font-semibold">Buat File Teks Bersama</h2>
            <input
              type="text"
              required
              autoFocus
              value={newFileName}
              onChange={(e) => setNewFileName(e.target.value)}
              className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
            />
            <textarea
              rows={6}
              value={newFileContent}
              onChange={(e) => setNewFileContent(e.target.value)}
              placeholder="# Catatan bersama..."
              className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 font-mono text-xs"
            />
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setCreateFileOpen(false)} className="px-3.5 py-1.5 rounded-lg border text-xs font-medium">
                Batal
              </button>
              <button type="submit" className="px-4 py-1.5 rounded-lg bg-sky-600 text-white text-xs font-medium">
                Simpan
              </button>
            </div>
          </form>
        </div>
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
          previewIdx > 0 && browseData
            ? () => setPreviewTarget({ shareId: browseData.shareId, permission: browseData.permission, node: browseFiles[previewIdx - 1] })
            : undefined
        }
        onNext={
          previewIdx >= 0 && previewIdx < browseFiles.length - 1 && browseData
            ? () => setPreviewTarget({ shareId: browseData.shareId, permission: browseData.permission, node: browseFiles[previewIdx + 1] })
            : undefined
        }
      />
    </div>
  );
}
