import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';
import { useParams, useSearchParams } from 'react-router-dom';
import {
  AlertCircle,
  BookOpen,
  ChevronRight,
  Download,
  Eye,
  Lock,
  Moon,
  Play,
  Sun,
} from 'lucide-react';
import { ApiRequestError, publicSharesApi } from '../api/client';
import { FileTypeBadge } from '../components/drive/FileTypeBadge';
import { Brand } from '../components/Brand';
import { CollectionEmpty } from '../components/layout/CollectionLayout';
import { PreviewModal } from '../components/preview/PreviewModal';
import { useTheme } from '../contexts/ThemeContext';
import type { PublicNodeItem, PublicShareContent } from '../types/api';
import { formatBytes, formatDateTime, formatShortDate, getSharedOpenLabel } from '../utils/format';

export function PublicSharePage() {
  const { token = '' } = useParams();
  const [params] = useSearchParams();
  return <PublicShareView key={JSON.stringify([token, params.get('folder')])} token={token} />;
}

function PublicShareView({ token }: { token: string }) {
  const [searchParams, setSearchParams] = useSearchParams();
  const folderId = searchParams.get('folder') || null;
  const { resolved, cycleTheme } = useTheme();

  const [result, setContent] = useState<PublicShareContent | null>(null);
  const content = result?.requiresPassword === false ? result : null;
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
      setUnlockError(err instanceof ApiRequestError ? err.message : 'Kata sandi salah');
    } finally {
      setUnlocking(false);
    }
  };

  const allowDownload = content?.share.permission === 'ALLOW_DOWNLOAD';
  const rootAction = content?.rootNode ? getSharedOpenLabel(content.rootNode) : null;
  const RootActionIcon = rootAction === 'Putar' ? Play : rootAction === 'Baca' ? BookOpen : Eye;
  const fileItems = useMemo(
    () => (content?.items || []).filter((i) => i.type === 'FILE' && getSharedOpenLabel(i)),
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
    <div className="min-h-dvh flex flex-col bg-[var(--paper)]">
      {/* Topbar */}
      <header className="flex items-center justify-between px-4 sm:px-8 h-[3.75rem] bg-[var(--surface)] border-b border-[var(--rule)]">
        <div className="flex min-w-0 items-center gap-3">
          <Brand />
          <span className="border-l border-[var(--rule)] pl-3 text-xs font-medium text-[var(--muted)]">Tautan berbagi</span>
        </div>
        <button
          type="button"
          onClick={cycleTheme}
          aria-label="Ubah tema"
          title={resolved === 'dark' ? 'Mode terang' : 'Mode gelap'}
          className="rail-icon"
        >
          {resolved === 'dark' ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
        </button>
      </header>

      <main className="flex-1 max-w-6xl w-full mx-auto p-4 sm:p-8 flex flex-col">
        {loading ? (
          <div role="status" className="py-20 text-center text-sm text-[var(--muted)]">Memuat tautan berbagi…</div>
        ) : fatalError ? (
          <div className="my-auto mx-auto w-full max-w-md rounded-xl border border-[var(--rule)] bg-[var(--surface)] p-8 text-center space-y-3 shadow-sm">
            <AlertCircle className="w-10 h-10 text-rose-500 mx-auto" />
            <h1 className="text-base font-semibold">Tautan tidak dapat diakses</h1>
            <p className="text-xs text-[var(--muted)] leading-relaxed">{fatalError}</p>
            <div className="flex flex-wrap items-center justify-center gap-3 text-sm">
              <button type="button" onClick={() => void loadShare()} className="rounded-lg border px-3 py-2 font-medium">Coba lagi</button>
              {folderId && <button type="button" onClick={() => setSearchParams({})} className="text-[var(--accent-text)] underline">Kembali ke tautan utama</button>}
            </div>
          </div>
        ) : result?.requiresPassword ? (
          /* Password Gate */
          <div className="my-auto mx-auto w-full max-w-sm rounded-xl border border-[var(--rule)] bg-[var(--surface)] p-6 sm:p-8 shadow-sm space-y-5">
            <div className="text-center space-y-2">
              <div className="w-11 h-11 rounded-xl bg-amber-500/15 text-amber-600 dark:text-amber-400 flex items-center justify-center mx-auto">
                <Lock className="w-5 h-5" />
              </div>
              <h1 className="text-xl font-semibold leading-tight tracking-tight break-all">Tautan dilindungi kata sandi</h1>
              <p className="text-xs text-[var(--muted)]">Masukkan kata sandi untuk membuka tautan ini.</p>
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
                placeholder="Kata sandi tautan"
                aria-label="Kata sandi tautan"
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2.5 text-sm"
              />
              <button
                type="submit"
                disabled={unlocking}
                className="w-full py-2.5 rounded-lg action-primary disabled:opacity-50 text-sm font-medium"
              >
                {unlocking ? 'Membuka…' : 'Buka tautan'}
              </button>
            </form>
          </div>
        ) : content?.share.type === 'FILE' && content.rootNode ? (
          /* Single File Share Card */
          <div className="my-auto mx-auto grid w-full max-w-2xl items-center gap-5 rounded-xl border border-[var(--rule)] bg-[var(--surface)] p-6 shadow-sm sm:grid-cols-[7rem_minmax(0,1fr)] sm:gap-x-7 sm:p-8">
            <div className="flex size-20 items-center justify-center overflow-hidden rounded-xl border border-[var(--rule)] bg-[var(--paper)] sm:row-span-2 sm:size-28">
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
              <h1 className="page-title break-all">{content.rootNode.name}</h1>
              <p className="text-xs text-[var(--muted)]">
                {formatBytes(content.rootNode.sizeBytes)} · Diperbarui {formatShortDate(content.rootNode.updatedAt)}
              </p>
              {content.share.expiresAt && (
                <p className="text-[11px] text-amber-600 dark:text-amber-400">
                  Berlaku hingga {formatDateTime(content.share.expiresAt)}
                </p>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-2.5">
              {rootAction && (
                <button
                  type="button"
                  onClick={() => setPreviewItem(content.rootNode!)}
                  className="inline-flex items-center gap-2 px-4 py-2.5 rounded-lg border border-zinc-300 dark:border-zinc-700 hover:bg-zinc-100 dark:hover:bg-zinc-800 text-sm font-medium"
                >
                  <RootActionIcon aria-hidden="true" className="w-4 h-4 text-[var(--accent-text)]" />
                  <span>{rootAction}</span>
                </button>
              )}

              {allowDownload ? (
                <a
                  href={publicSharesApi.downloadUrl(token, content.rootNode.id)}
                  download={content.rootNode.name}
                  className="inline-flex items-center gap-2 px-5 py-2.5 rounded-lg action-primary text-sm font-medium"
                >
                  <Download className="w-4 h-4" />
                  <span>Unduh file</span>
                </a>
              ) : (
                <span className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg bg-amber-500/10 text-amber-700 dark:text-amber-300 text-xs font-medium">
                  <Eye aria-hidden="true" className="w-4 h-4" />
                  {rootAction ? 'Hanya lihat · unduhan dinonaktifkan' : 'Pratinjau dan unduhan tidak tersedia'}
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
                  {(content?.breadcrumbs || []).slice(0, -1).map((b, idx) => (
                    <div key={b.id} className="inline-flex min-w-0 max-w-full items-center gap-1">
                      {idx > 0 && <ChevronRight className="w-4 h-4 text-zinc-400" />}
                      <button
                        type="button"
                        onClick={() => navigateFolder(b.id)}
                        title={b.name}
                        className="truncate rounded-md py-1 pr-2 text-[var(--muted)] hover:underline"
                      >
                        {b.name}
                      </button>
                    </div>
                  ))}
                </div>
                <h1 className="page-title">{content?.currentFolder?.name || content?.share.name}</h1>
                {!allowDownload && (
                  <p className="text-xs text-amber-600 dark:text-amber-400 mt-1 inline-flex items-center gap-1">
                    <Eye className="w-3.5 h-3.5" /> Hanya lihat · unduhan dinonaktifkan
                  </p>
                )}
              </div>

              {allowDownload && content?.currentFolder && (
                <a
                  href={publicSharesApi.downloadUrl(token, content.currentFolder.id)}
                  className="inline-flex items-center gap-2 px-3.5 py-2 rounded-lg action-primary text-xs font-medium self-start sm:self-auto"
                >
                  <Download className="w-4 h-4" />
                  <span>Unduh folder ZIP</span>
                </a>
              )}
            </div>

            {(content?.items || []).length === 0 ? (
              <CollectionEmpty icon={<Eye className="size-6" />} title="Folder kosong">
                Belum ada file atau subfolder yang dibagikan di lokasi ini.
              </CollectionEmpty>
            ) : (
              <div className="overflow-x-auto rounded-xl border border-[var(--rule)] bg-[var(--surface)]">
                <table className="w-full text-left text-xs">
                  <thead className="border-b border-[var(--rule)] bg-zinc-50 dark:bg-zinc-950/50 text-[var(--muted)]">
                    <tr>
                      <th className="px-4 py-3 font-semibold">Nama</th>
                      <th className="px-4 py-3 font-semibold hidden sm:table-cell">Ukuran</th>
                      <th className="px-4 py-3 font-semibold hidden md:table-cell">Diubah</th>
                      <th className="px-4 py-3 font-semibold text-right">Aksi</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                    {(content?.items || []).map((it) => {
                      const label = getSharedOpenLabel(it);
                      const open = () => (it.type === 'FOLDER' ? navigateFolder(it.id) : setPreviewItem(it));
                      const name = <>
                        <FileTypeBadge type={it.type} mimeType={it.mimeType} extension={it.extension} />
                        <span className="break-all text-sm font-semibold">{it.name}</span>
                      </>;
                      return (
                        <tr key={it.id} className="hover:bg-zinc-50 dark:hover:bg-zinc-800/40">
                          <td className="px-4 py-3">
                            {label ? (
                              <button
                                type="button"
                                onClick={open}
                                aria-label={`${label} ${it.name}`}
                                className="flex items-center gap-2.5 text-left hover:text-[var(--accent-text)]"
                              >
                                {name}
                              </button>
                            ) : (
                              <div className="flex items-center gap-2.5">{name}</div>
                            )}
                          </td>
                          <td className="px-4 py-3 text-zinc-500 hidden sm:table-cell whitespace-nowrap">
                            {it.type === 'FOLDER' ? '—' : formatBytes(it.sizeBytes)}
                          </td>
                          <td className="px-4 py-3 text-zinc-500 hidden md:table-cell whitespace-nowrap">
                            {formatShortDate(it.updatedAt)}
                          </td>
                          <td className="px-4 py-3 text-right whitespace-nowrap">
                            <div className="inline-flex items-center gap-1.5">
                              {label && (
                                <button
                                  type="button"
                                  onClick={open}
                                  aria-label={`${label} ${it.name}`}
                                  className="inline-flex min-h-9 items-center rounded-md border border-[var(--rule)] px-2.5 font-medium hover:border-[var(--border-strong)]"
                                >
                                  {label}
                                </button>
                              )}
                              {allowDownload && (
                                <a
                                  href={publicSharesApi.downloadUrl(token, it.id)}
                                  aria-label={`Unduh ${it.name}`}
                                  title="Unduh"
                                  className="inline-grid size-9 place-items-center rounded-md action-primary"
                                >
                                  <Download className="w-3.5 h-3.5" />
                                </a>
                              )}
                            </div>
                          </td>
                        </tr>
                      );
                    })}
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
