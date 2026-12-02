import { CollectionHeading, CollectionEmpty } from '../components/layout/CollectionLayout';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { Check, Copy, ExternalLink, Eye, Globe, Grid2x2, Link2, List, Lock, Trash2 } from 'lucide-react';
import { ApiRequestError, nodesApi, sharesApi } from '../api/client';
import { FileVisual, type FileVisualNode } from '../components/drive/FileVisual';
import { PreviewModal, type PreviewableItem } from '../components/preview/PreviewModal';
import { RevokeShareDialog } from '../components/shares/RevokeShareDialog';
import { useToast } from '../contexts/ToastContext';
import type { ShareRecord } from '../types/api';
import { formatBytes, formatDateTime } from '../utils/format';
import { copyToClipboard } from '../utils/clipboard';

const FALLBACK_MIME: Record<string, string> = {
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.webp': 'image/webp',
  '.gif': 'image/gif',
  '.avif': 'image/avif',
  '.bmp': 'image/bmp',
  '.mp4': 'video/mp4',
  '.m4v': 'video/mp4',
  '.webm': 'video/webm',
  '.mov': 'video/quicktime',
  '.mkv': 'video/x-matroska',
  '.pdf': 'application/pdf',
  '.txt': 'text/plain',
  '.md': 'text/markdown',
  '.json': 'application/json',
  '.csv': 'text/csv',
};

function shareAsVisualNode(s: ShareRecord): FileVisualNode & PreviewableItem {
  const dot = s.nodeName.lastIndexOf('.');
  const inferredExt = dot >= 0 ? s.nodeName.slice(dot).toLowerCase() : '';
  const extension = s.extension || inferredExt;
  const mimeType = s.mimeType || (s.nodeType === 'FILE' ? FALLBACK_MIME[extension] || 'application/octet-stream' : '');
  const isSafeStream =
    s.isSafeStream ??
    (s.nodeType === 'FILE' && (mimeType.startsWith('image/') || mimeType.startsWith('video/') || mimeType === 'application/pdf'));
  const isTextPreviewable =
    s.isTextPreviewable ??
    (s.nodeType === 'FILE' && (mimeType.startsWith('text/') || mimeType === 'application/json'));
  return {
    id: s.nodeId,
    name: s.nodeName,
    type: s.nodeType,
    sizeBytes: s.sizeBytes,
    mimeType,
    extension,
    hasThumbnail: Boolean(s.hasThumbnail),
    isSafeStream,
    isTextPreviewable,
    updatedAt: s.nodeUpdatedAt || s.updatedAt,
    folderCover: s.folderCover,
  };
}

export function SharesPage() {
  const { showToast } = useToast();
  const [shares, setShares] = useState<ShareRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<ShareRecord | null>(null);
  const [previewTarget, setPreviewTarget] = useState<ShareRecord | null>(null);
  const [viewMode, setViewMode] = useState<'grid' | 'list'>(() =>
    localStorage.getItem('dikaricloud_shares_view') === 'list' ? 'list' : 'grid'
  );
  const [loadError, setLoadError] = useState('');
  const [updating, setUpdating] = useState<Set<string>>(new Set());

  const loadShares = useCallback(async () => {
    setLoading(true);
    setLoadError('');
    try {
      const list = await sharesApi.list();
      setShares(list);
    } catch (err) {
      setLoadError(err instanceof ApiRequestError ? err.message : 'Gagal memuat daftar tautan berbagi.');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadShares();
  }, [loadShares]);

  const copyLink = async (s: ShareRecord) => {
    const url = `${window.location.origin}/s/${s.token}`;
    const ok = await copyToClipboard(url);
    if (ok) {
      setCopiedId(s.id);
      showToast('success', `Tautan publik "${s.nodeName}" disalin`);
      setTimeout(() => setCopiedId((prev) => (prev === s.id ? null : prev)), 1800);
    } else {
      showToast('error', 'Gagal menyalin tautan ke clipboard');
    }
  };

  const togglePermission = async (s: ShareRecord) => {
    if (updating.has(s.id)) return;
    setUpdating((ids) => new Set(ids).add(s.id));
    const permission = s.permission === 'ALLOW_DOWNLOAD' ? 'VIEW_ONLY' : 'ALLOW_DOWNLOAD';
    try {
      await sharesApi.update(s.id, { permission });
      setShares((list) => list.map((item) => item.id === s.id ? { ...item, permission } : item));
      showToast('success', permission === 'VIEW_ONLY' ? 'Izin diubah menjadi hanya lihat' : 'Unduhan diizinkan');
    } catch {
      showToast('error', 'Gagal mengubah izin tautan');
    } finally {
      setUpdating((ids) => { const next = new Set(ids); next.delete(s.id); return next; });
    }
  };

  const toggleViewMode = (mode: 'grid' | 'list') => {
    setViewMode(mode);
    localStorage.setItem('dikaricloud_shares_view', mode);
  };

  const shareFiles = useMemo(() => shares.filter((s) => s.nodeType === 'FILE'), [shares]);
  const previewIdx = useMemo(
    () => (previewTarget ? shareFiles.findIndex((s) => s.id === previewTarget.id) : -1),
    [shareFiles, previewTarget]
  );

  return (
    <div className="workspace-page">
      <CollectionHeading title="Tautan publik" details={!loading && !loadError && shares.length > 0 ? `${shares.length} tautan berbagi` : undefined}>
        {!loading && !loadError && shares.length > 0 && (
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
        )}
      </CollectionHeading>

      {loading ? (
        <div role="status" aria-label="Memuat tautan publik" className="space-y-2">
          {Array.from({ length: 3 }).map((_, i) => (
            <div key={i} className="h-14 rounded-lg bg-[var(--bg-subtle)] motion-safe:animate-pulse" />
          ))}
        </div>
      ) : loadError ? (
        <div role="alert" className="rounded-xl border border-[var(--danger-border)] bg-[var(--danger-bg)] p-4 text-sm text-[var(--danger)]">
          {loadError} <button type="button" onClick={() => void loadShares()} className="ml-2 font-semibold text-[var(--accent-text)] underline">Coba lagi</button>
        </div>
      ) : shares.length === 0 ? (
        <CollectionEmpty icon={<Link2 className="size-6" />} title="Belum ada tautan publik">
          Pilih file atau folder di Drive Saya, lalu pilih Bagikan untuk membuat tautan.
        </CollectionEmpty>
      ) : viewMode === 'grid' ? (
        <div className="drive-grid">
          {shares.map((s) => {
            const vis = shareAsVisualNode(s);
            return (
              <div
                key={s.id}
                className="drive-tile group relative rounded-xl border border-[var(--rule)] hover:border-[var(--border-strong)] transition-all overflow-hidden bg-[var(--surface)]"
              >
                {s.hasPassword && (
                  <span
                    title="Dilindungi kata sandi"
                    className="absolute top-2 right-2 z-10 inline-flex items-center gap-1 rounded-md bg-[var(--warning-bg)] border border-[var(--warning-border)] px-1.5 py-0.5 text-[10px] font-medium text-[var(--warning)]"
                  >
                    <Lock className="w-3 h-3" /> Sandi
                  </span>
                )}

                {s.nodeType === 'FILE' ? (
                  <button
                    type="button"
                    onClick={() => setPreviewTarget(s)}
                    aria-label={`Pratinjau ${s.nodeName}`}
                    className="drive-thumbnail h-28 w-full flex items-center justify-center overflow-hidden bg-[var(--paper)] border-b border-[var(--rule)]"
                  >
                    <FileVisual node={vis} thumbnails large />
                  </button>
                ) : (
                  <a
                    href={`/s/${s.token}`}
                    target="_blank"
                    rel="noopener noreferrer"
                    aria-label={`Buka tautan publik ${s.nodeName}`}
                    className="drive-thumbnail h-28 w-full flex items-center justify-center overflow-hidden bg-[var(--paper)] border-b border-[var(--rule)]"
                  >
                    <FileVisual node={vis} thumbnails large />
                  </a>
                )}

                <div className="p-3 flex flex-col gap-2">
                  {s.nodeType === 'FILE' ? (
                    <button
                      type="button"
                      onClick={() => setPreviewTarget(s)}
                      className="text-left text-sm font-semibold truncate hover:text-[var(--accent-text)]"
                      title={s.nodeName}
                    >
                      {s.nodeName}
                    </button>
                  ) : (
                    <a
                      href={`/s/${s.token}`}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="text-sm font-semibold truncate hover:text-[var(--accent-text)]"
                      title={s.nodeName}
                    >
                      {s.nodeName}
                    </a>
                  )}

                  <div className="flex items-center justify-between text-[11px] tabular-nums text-[var(--muted)]">
                    <span>{s.nodeType === 'FOLDER' ? 'Folder' : formatBytes(s.sizeBytes)}</span>
                    <span>{s.accessCount}x · {s.downloadCount}/{s.maxDownloads > 0 ? s.maxDownloads : '∞'}</span>
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-1.5 text-[11px]">
                    <button
                      type="button"
                      onClick={() => void togglePermission(s)}
                      disabled={updating.has(s.id)}
                      title={s.permission === 'ALLOW_DOWNLOAD' ? 'Ubah menjadi hanya lihat' : 'Izinkan unduhan'}
                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md border border-[var(--rule)] bg-[var(--paper)] hover:border-[var(--border-strong)] font-medium"
                    >
                      {s.permission === 'ALLOW_DOWNLOAD' ? (
                        <><Globe className="w-3 h-3 text-[var(--success)]" /> Boleh unduh</>
                      ) : (
                        <><Eye className="w-3 h-3 text-[var(--warning)]" /> Hanya lihat</>
                      )}
                    </button>
                    <span className={s.isExpired ? 'text-[var(--danger)] font-medium' : 'text-[var(--muted)]'}>
                      {s.isExpired ? 'Kedaluwarsa' : s.expiresAt ? formatDateTime(s.expiresAt) : 'Permanen'}
                    </span>
                  </div>

                  <div className="flex items-center justify-between gap-1 pt-1.5 border-t border-[var(--rule)]">
                    <button
                      type="button"
                      onClick={() => void copyLink(s)}
                      className="inline-flex h-8 whitespace-nowrap items-center gap-1.5 rounded-md border border-[var(--rule)] px-2.5 text-xs font-medium text-[var(--accent-text)] hover:bg-[var(--accent-wash)]"
                    >
                      {copiedId === s.id ? <Check className="w-3.5 h-3.5" /> : <Copy className="w-3.5 h-3.5" />}
                      Salin tautan
                    </button>
                    <div className="inline-flex items-center gap-0.5">
                      <a
                        href={`/s/${s.token}`}
                        target="_blank"
                        rel="noopener noreferrer"
                        aria-label="Buka tautan publik"
                        title="Buka tautan publik"
                        className="inline-grid size-8 place-items-center rounded-md text-[var(--muted)] hover:bg-[var(--bg-subtle)] hover:text-[var(--ink)]"
                      >
                        <ExternalLink className="w-4 h-4" />
                      </a>
                      <button
                        type="button"
                        onClick={() => setRevokeTarget(s)}
                        aria-label={`Cabut tautan untuk ${s.nodeName}`}
                        title="Cabut tautan"
                        className="inline-grid size-8 place-items-center rounded-md text-[var(--muted)] hover:bg-[var(--danger-bg)] hover:text-[var(--danger)]"
                      >
                        <Trash2 className="w-4 h-4" />
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            );
          })}
        </div>
      ) : (
        <div className="overflow-x-auto border-y border-[var(--rule)]">
          <table className="block w-full text-left text-xs md:table">
            <thead className="hidden md:table-header-group border-b border-[var(--rule)] text-[var(--muted)] bg-[var(--paper)]">
              <tr>
                <th className="px-4 py-3 font-semibold">Item</th>
                <th className="px-4 py-3 font-semibold">Izin akses</th>
                <th className="px-4 py-3 font-semibold hidden md:table-cell">Kedaluwarsa</th>
                <th className="px-4 py-3 font-semibold hidden sm:table-cell">Kunjungan / Unduhan</th>
                <th className="px-4 py-3 font-semibold text-right">Aksi</th>
              </tr>
            </thead>
            <tbody className="block md:table-row-group divide-y divide-[var(--rule)]">
              {shares.map((s) => {
                const vis = shareAsVisualNode(s);
                return (
                  <tr key={s.id} className="grid gap-2.5 px-1 py-4 md:table-row md:p-0 hover:bg-[var(--paper)]">
                    <td className="min-w-0 md:px-4 md:py-2.5">
                      {s.nodeType === 'FILE' ? (
                        <button type="button" onClick={() => setPreviewTarget(s)} className="flex items-center gap-2.5 text-left group">
                          <FileVisual node={vis} thumbnails />
                          <div className="min-w-0">
                            <div title={s.nodeName} className="text-sm font-semibold break-words md:[overflow-wrap:anywhere] group-hover:text-[var(--accent-text)]">{s.nodeName}</div>
                            <div className="text-[11px] text-[var(--muted)]">
                              {formatBytes(s.sizeBytes)} · …{s.token.slice(-8)}
                            </div>
                          </div>
                        </button>
                      ) : (
                        <a href={`/s/${s.token}`} target="_blank" rel="noopener noreferrer" className="flex items-center gap-2.5 group">
                          <FileVisual node={vis} thumbnails />
                          <div className="min-w-0">
                            <div title={s.nodeName} className="text-sm font-semibold break-words md:[overflow-wrap:anywhere] group-hover:text-[var(--accent-text)]">{s.nodeName}</div>
                            <div className="text-[11px] text-[var(--muted)]">
                              Folder · …{s.token.slice(-8)}
                            </div>
                          </div>
                        </a>
                      )}
                    </td>
                    <td className="md:px-4 md:py-3">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <button
                          type="button"
                          onClick={() => void togglePermission(s)}
                          disabled={updating.has(s.id)}
                          title={s.permission === 'ALLOW_DOWNLOAD' ? 'Ubah menjadi hanya lihat' : 'Izinkan unduhan'}
                          className="inline-flex items-center gap-1 px-2 py-1 rounded-md border border-[var(--rule)] hover:border-[var(--border-strong)] font-medium"
                        >
                          {s.permission === 'ALLOW_DOWNLOAD' ? (
                            <>
                              <Globe className="w-3.5 h-3.5 text-[var(--success)]" /> Boleh unduh
                            </>
                          ) : (
                            <>
                              <Eye className="w-3.5 h-3.5 text-[var(--warning)]" /> Hanya lihat
                            </>
                          )}
                        </button>
                        {s.hasPassword && (
                          <span className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-[var(--warning-bg)] text-[var(--warning)] font-medium">
                            <Lock className="w-3 h-3" /> Kata sandi
                          </span>
                        )}
                      </div>
                    </td>
                    <td className="md:px-4 md:py-3 text-[var(--muted)] whitespace-nowrap">
                      <span className="md:hidden">Masa berlaku · </span>
                      {s.isExpired ? (
                        <span className="text-[var(--danger)] font-medium">Kedaluwarsa</span>
                      ) : s.expiresAt ? (
                        formatDateTime(s.expiresAt)
                      ) : (
                        'Permanen'
                      )}
                    </td>
                    <td className="md:px-4 md:py-3 text-[var(--muted)] tabular-nums">
                      <span className="md:hidden font-sans">Kunjungan / unduhan · </span>
                      {s.accessCount}x · {s.downloadCount}/{s.maxDownloads > 0 ? s.maxDownloads : '∞'}
                    </td>
                    <td className="md:px-4 md:py-3 md:text-right whitespace-nowrap">
                      <div className="inline-flex items-center gap-1">
                        <button
                          type="button"
                          onClick={() => void copyLink(s)}
                          className="inline-flex min-h-10 items-center gap-1.5 rounded-md border border-[var(--rule)] px-3 font-medium text-[var(--accent-text)] hover:bg-[var(--accent-wash)]"
                        >
                          {copiedId === s.id ? <Check className="w-3.5 h-3.5" /> : <Copy className="w-3.5 h-3.5" />}
                          Salin tautan
                        </button>
                        <a
                          href={`/s/${s.token}`}
                          target="_blank"
                          rel="noopener noreferrer"
                          aria-label="Buka tautan publik"
                          className="inline-grid size-11 place-items-center rounded-lg hover:bg-[var(--bg-subtle)] text-[var(--muted)]"
                        >
                          <ExternalLink className="w-4 h-4" />
                        </a>
                        <button
                          type="button"
                          onClick={() => setRevokeTarget(s)}
                          aria-label={`Cabut tautan untuk ${s.nodeName}`}
                          className="inline-grid size-11 place-items-center rounded-lg hover:bg-[var(--danger-bg)] text-[var(--muted)] hover:text-[var(--danger)]"
                        >
                          <Trash2 className="w-4 h-4" />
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
        item={previewTarget ? shareAsVisualNode(previewTarget) : null}
        streamUrl={previewTarget ? nodesApi.streamUrl(previewTarget.nodeId) : ''}
        downloadUrl={previewTarget ? nodesApi.downloadUrl(previewTarget.nodeId) : undefined}
        loadTextPreview={() =>
          previewTarget ? nodesApi.fetchPreviewText(previewTarget.nodeId) : Promise.resolve({ text: '', truncated: false })
        }
        onClose={() => setPreviewTarget(null)}
        onPrev={previewIdx > 0 ? () => setPreviewTarget(shareFiles[previewIdx - 1]) : undefined}
        onNext={previewIdx >= 0 && previewIdx < shareFiles.length - 1 ? () => setPreviewTarget(shareFiles[previewIdx + 1]) : undefined}
      />
      {revokeTarget && <RevokeShareDialog target={{ kind: 'public', share: revokeTarget }}
        onCancel={() => setRevokeTarget(null)} onRevoked={() => {
          setShares((list) => list.filter((share) => share.id !== revokeTarget.id));
          setRevokeTarget(null);
        }} />}
    </div>
  );
}
