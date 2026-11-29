import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';
import { useParams, useSearchParams } from 'react-router-dom';
import {
  AlertCircle,
  ChevronRight,
  Cloud,
  Download,
  Eye,
  Lock,
  Moon,
  Play,
  Sun,
} from 'lucide-react';
import { ApiRequestError, publicSharesApi } from '../api/client';
import { FileTypeBadge } from '../components/drive/FileTypeBadge';
import { PreviewModal } from '../components/preview/PreviewModal';
import { useTheme } from '../contexts/ThemeContext';
import type { PublicNodeItem, PublicShareContent } from '../types/api';
import { formatBytes, formatDateTime, formatShortDate } from '../utils/format';

export function PublicSharePage() {
  const { token = '' } = useParams();
  const [params] = useSearchParams();
  return <PublicShareView key={JSON.stringify([token, params.get('folder')])} token={token} />;
}

function PublicShareView({ token }: { token: string }) {
  const [searchParams, setSearchParams] = useSearchParams();
  const folderId = searchParams.get('folder') || null;
  const { resolved, cycleTheme } = useTheme();

  const [content, setContent] = useState<PublicShareContent | null>(null);
  const [loading, setLoading] = useState(true);
  const [fatalError, setFatalError] = useState<string | null>(null);

  const [password, setPassword] = useState('');
  const [unlockError, setUnlockError] = useState<string | null>(null);
  const [unlocking, setUnlocking] = useState(false);

  const [previewItem, setPreviewItem] = useState<PublicNodeItem | null>(null);

  const loadShare = useCallback(async () => {
    if (!token) return;
    setLoading(true);
    setFatalError(null);
    try {
      const res = await publicSharesApi.get(token, folderId);
      setContent(res);
    } catch (err) {
      setFatalError(err instanceof ApiRequestError ? err.message : 'Tautan tidak tersedia.');
    } finally {
      setLoading(false);
    }
  }, [token, folderId]);

  useEffect(() => {
    void loadShare();
  }, [loadShare]);

  const handleUnlock = async (e: FormEvent) => {
    e.preventDefault();
    setUnlockError(null);
    setUnlocking(true);
    try {
      await publicSharesApi.unlock(token, password);
      setPassword('');
      await loadShare();
    } catch (err) {
      setUnlockError(err instanceof ApiRequestError ? err.message : 'Password salah');
    } finally {
      setUnlocking(false);
    }
  };

  const allowDownload = content?.share.permission === 'ALLOW_DOWNLOAD';
  const fileItems = useMemo(
    () => (content?.items || []).filter((i) => i.type === 'FILE'),
    [content?.items]
  );
  const previewIdx = useMemo(
    () => (previewItem ? fileItems.findIndex((f) => f.id === previewItem.id) : -1),
    [fileItems, previewItem]
  );

  const navigateFolder = (id: string | null) => {
    if (!id || id === content?.rootNode?.id) {
      setSearchParams({});
    } else {
      setSearchParams({ folder: id });
    }
  };

  return (
    <div className="min-h-screen flex flex-col bg-zinc-50 dark:bg-zinc-950">
      {/* Topbar */}
      <header className="flex items-center justify-between px-4 sm:px-8 h-14 bg-white dark:bg-zinc-900 border-b border-zinc-200 dark:border-zinc-800">
        <div className="flex items-center gap-2.5">
          <div className="w-8 h-8 rounded-lg bg-sky-600 flex items-center justify-center text-white">
            <Cloud className="w-4 h-4" />
          </div>
          <div>
            <span className="text-sm font-bold">Dikaricloud</span>
            <span className="ml-2 text-xs text-zinc-500">Tautan Berbagi</span>
          </div>
        </div>
        <button
          type="button"
          onClick={cycleTheme}
          aria-label="Ubah tema"
          className="p-2 rounded-lg text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800"
        >
          {resolved === 'dark' ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
        </button>
      </header>

      <main className="flex-1 max-w-5xl w-full mx-auto p-4 sm:p-8 flex flex-col">
        {loading ? (
          <div role="status" className="py-20 text-center text-sm text-zinc-500">Memuat tautan berbagi...</div>
        ) : fatalError ? (
          <div className="my-auto mx-auto w-full max-w-md rounded-2xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-8 text-center space-y-3">
            <AlertCircle className="w-10 h-10 text-rose-500 mx-auto" />
            <h1 className="text-base font-semibold">Tautan Tidak Dapat Diakses</h1>
            <p className="text-xs text-zinc-500 leading-relaxed">{fatalError}</p>
            <div className="flex flex-wrap items-center justify-center gap-3 text-sm">
              <button type="button" onClick={() => void loadShare()} className="rounded-lg border px-3 py-2 font-medium">Coba lagi</button>
              {folderId && <button type="button" onClick={() => setSearchParams({})} className="text-sky-700 underline dark:text-sky-400">Kembali ke tautan utama</button>}
            </div>
          </div>
        ) : content?.requiresPassword ? (
          /* Password Gate */
          <div className="my-auto mx-auto w-full max-w-sm rounded-2xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-6 sm:p-8 shadow-sm space-y-5">
            <div className="text-center space-y-2">
              <div className="w-11 h-11 rounded-xl bg-amber-500/15 text-amber-600 dark:text-amber-400 flex items-center justify-center mx-auto">
                <Lock className="w-5 h-5" />
              </div>
              <h1 className="text-base font-bold break-all">{content.share.name}</h1>
              <p className="text-xs text-zinc-500">Masukkan password untuk membuka tautan ini.</p>
            </div>

            {unlockError && (
              <div role="alert" className="rounded-lg bg-rose-50 dark:bg-rose-950/40 border border-rose-200 dark:border-rose-900 p-2.5 text-xs text-rose-600 dark:text-rose-300 text-center">
                {unlockError}
              </div>
            )}

            <form onSubmit={(e) => void handleUnlock(e)} className="space-y-3">
              <input
                type="password"
                required
                autoFocus
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="Password tautan"
                aria-label="Password tautan"
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2.5 text-sm focus:outline-none focus:ring-2 focus:ring-sky-500"
              />
              <button
                type="submit"
                disabled={unlocking}
                className="w-full py-2.5 rounded-lg bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-white text-sm font-medium"
              >
                {unlocking ? 'Membuka...' : 'Buka Tautan'}
              </button>
            </form>
          </div>
        ) : content?.share.type === 'FILE' && content.rootNode ? (
          /* Single File Share Card */
          <div className="my-auto mx-auto w-full max-w-lg rounded-2xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-6 sm:p-8 shadow-sm text-center space-y-5">
            <div className="mx-auto w-24 h-24 rounded-2xl bg-zinc-100 dark:bg-zinc-950 flex items-center justify-center overflow-hidden border border-zinc-200 dark:border-zinc-800">
              {content.rootNode.hasThumbnail ? (
                <img
                  src={publicSharesApi.thumbnailUrl(token, content.rootNode.id)}
                  alt={content.rootNode.name}
                  className="w-full h-full object-cover"
                />
              ) : (
                <FileTypeBadge
                  type="FILE"
                  mimeType={content.rootNode.mimeType}
                  extension={content.rootNode.extension}
                  size="lg"
                />
              )}
            </div>

            <div className="space-y-1">
              <h1 className="text-base font-bold break-all">{content.rootNode.name}</h1>
              <p className="text-xs text-zinc-500">
                {formatBytes(content.rootNode.sizeBytes)} · Diperbarui {formatShortDate(content.rootNode.updatedAt)}
              </p>
              {content.share.expiresAt && (
                <p className="text-[11px] text-amber-600 dark:text-amber-400">
                  Berlaku hingga {formatDateTime(content.share.expiresAt)}
                </p>
              )}
            </div>

            <div className="flex flex-wrap items-center justify-center gap-2.5 pt-2">
              {(content.rootNode.isSafeStream || content.rootNode.isTextPreviewable) && (
                <button
                  type="button"
                  onClick={() => setPreviewItem(content.rootNode!)}
                  className="inline-flex items-center gap-2 px-4 py-2.5 rounded-lg border border-zinc-300 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-sm font-medium"
                >
                  <Play className="w-4 h-4 text-sky-600 dark:text-sky-400" />
                  <span>Pratinjau / Putar</span>
                </button>
              )}

              {allowDownload ? (
                <a
                  href={publicSharesApi.downloadUrl(token, content.rootNode.id)}
                  download={content.rootNode.name}
                  className="inline-flex items-center gap-2 px-5 py-2.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-white text-sm font-medium"
                >
                  <Download className="w-4 h-4" />
                  <span>Unduh File</span>
                </a>
              ) : (
                <span className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg bg-amber-500/10 text-amber-700 dark:text-amber-300 text-xs font-medium">
                  <Eye className="w-4 h-4" /> Mode Hanya Lihat (Unduhan Dinonaktifkan)
                </span>
              )}
            </div>
          </div>
        ) : (
          /* Shared Folder Explorer */
          <div className="space-y-5">
            <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
              <div>
                <div className="flex items-center flex-wrap gap-1 text-sm">
                  {(content?.breadcrumbs || []).map((b, idx) => (
                    <div key={b.id} className="inline-flex min-w-0 max-w-full items-center gap-1">
                      {idx > 0 && <ChevronRight className="w-4 h-4 text-zinc-400" />}
                      <button
                        type="button"
                        onClick={() => navigateFolder(b.id)}
                        title={b.name}
                        aria-current={idx === (content?.breadcrumbs?.length || 1) - 1 ? 'page' : undefined}
                        className={`truncate px-2 py-1 rounded-lg hover:bg-zinc-200/70 dark:hover:bg-zinc-800 ${
                          idx === (content?.breadcrumbs?.length || 1) - 1 ? 'font-bold' : 'text-zinc-500'
                        }`}
                      >
                        {b.name}
                      </button>
                    </div>
                  ))}
                </div>
                {!allowDownload && (
                  <p className="text-xs text-amber-600 dark:text-amber-400 mt-1 inline-flex items-center gap-1">
                    <Eye className="w-3.5 h-3.5" /> Tautan ini dalam mode Hanya Lihat (View Only)
                  </p>
                )}
              </div>

              {allowDownload && content?.currentFolder && (
                <a
                  href={publicSharesApi.downloadUrl(token, content.currentFolder.id)}
                  className="inline-flex items-center gap-2 px-3.5 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 text-white text-xs font-medium self-start sm:self-auto"
                >
                  <Download className="w-4 h-4" />
                  <span>Unduh Folder (.zip)</span>
                </a>
              )}
            </div>

            {(content?.items || []).length === 0 ? (
              <div className="rounded-xl border border-dashed border-zinc-300 dark:border-zinc-800 py-16 text-center text-xs text-zinc-500">
                Folder ini kosong.
              </div>
            ) : (
              <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 overflow-hidden">
                <table className="w-full text-left text-xs">
                  <thead className="border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/50 text-zinc-500">
                    <tr>
                      <th className="px-4 py-3 font-semibold">Nama</th>
                      <th className="px-4 py-3 font-semibold hidden sm:table-cell">Ukuran</th>
                      <th className="px-4 py-3 font-semibold hidden md:table-cell">Diperbarui</th>
                      <th className="px-4 py-3 font-semibold text-right">Aksi</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                    {(content?.items || []).map((it) => (
                      <tr key={it.id} className="hover:bg-zinc-50 dark:hover:bg-zinc-800/40">
                        <td className="px-4 py-3">
                          <button
                            type="button"
                            onClick={() => (it.type === 'FOLDER' ? navigateFolder(it.id) : setPreviewItem(it))}
                            className="flex items-center gap-2.5 text-left group"
                          >
                            <FileTypeBadge type={it.type} mimeType={it.mimeType} extension={it.extension} />
                            <span className="font-medium group-hover:text-sky-600 dark:group-hover:text-sky-400 break-all">
                              {it.name}
                            </span>
                          </button>
                        </td>
                        <td className="px-4 py-3 text-zinc-500 hidden sm:table-cell whitespace-nowrap">
                          {it.type === 'FOLDER' ? '—' : formatBytes(it.sizeBytes)}
                        </td>
                        <td className="px-4 py-3 text-zinc-500 hidden md:table-cell whitespace-nowrap">
                          {formatShortDate(it.updatedAt)}
                        </td>
                        <td className="px-4 py-3 text-right whitespace-nowrap">
                          <div className="inline-flex items-center gap-1.5">
                            {it.type === 'FILE' && (
                              <button
                                type="button"
                                onClick={() => setPreviewItem(it)}
                                className="px-2.5 py-1 rounded-md border border-zinc-200 dark:border-zinc-700 hover:border-sky-500 font-medium"
                              >
                                Lihat
                              </button>
                            )}
                            {allowDownload && (
                              <a
                                href={publicSharesApi.downloadUrl(token, it.id)}
                                title="Unduh"
                                className="p-1.5 rounded-md bg-sky-600 hover:bg-sky-500 text-white"
                              >
                                <Download className="w-3.5 h-3.5" />
                              </a>
                            )}
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        )}
      </main>

      <PreviewModal
        item={previewItem}
        streamUrl={previewItem ? publicSharesApi.streamUrl(token, previewItem.id) : ''}
        downloadUrl={
          previewItem && allowDownload ? publicSharesApi.downloadUrl(token, previewItem.id) : undefined
        }
        loadTextPreview={() =>
          previewItem
            ? publicSharesApi.fetchPreviewText(token, previewItem.id)
            : Promise.resolve({ text: '', truncated: false })
        }
        onClose={() => setPreviewItem(null)}
        onPrev={previewIdx > 0 ? () => setPreviewItem(fileItems[previewIdx - 1]) : undefined}
        onNext={
          previewIdx >= 0 && previewIdx < fileItems.length - 1
            ? () => setPreviewItem(fileItems[previewIdx + 1])
            : undefined
        }
      />
    </div>
  );
}
