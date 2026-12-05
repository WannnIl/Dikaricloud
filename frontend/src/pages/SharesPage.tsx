import { useLanguage } from '../i18n';
import { CollectionHeading, CollectionEmpty } from '../components/layout/CollectionLayout';
import { useCallback, useEffect, useMemo, useState, type MouseEvent } from 'react';
import { Check, Copy, ExternalLink, Eye, Globe, Grid2x2, Link2, List, Lock, Pencil, Trash2 } from 'lucide-react';
import { ApiRequestError, nodesApi, sharesApi } from '../api/client';
import { FileVisual, type FileVisualNode } from '../components/drive/FileVisual';
import { PreviewModal, type PreviewableItem } from '../components/preview/PreviewModal';
import { EditShareDialog } from '../components/shares/EditShareDialog';
import { RevokeShareDialog } from '../components/shares/RevokeShareDialog';
import { useToast } from '../contexts/ToastContext';
import type { ShareRecord } from '../types/api';
import { formatBytes, formatDateTime } from '../utils/format';
import { ItemActionsDialog, type MenuAction } from '../components/drive/ItemActionsDialog';
import { useBoxSelection } from '../components/drive/useBoxSelection';
import { useItemSelection } from '../components/drive/useItemSelection';
import type { SelectionMode } from '../utils/itemSelection';
import { itemActivation, itemSurface } from '../utils/itemActivation';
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

function openPublicLink(share: ShareRecord) {
  window.open('/s/' + share.token, '_blank', 'noopener,noreferrer');
}

export function SharesPage() {
  const { t } = useLanguage();
  const { showToast } = useToast();
  const [shares, setShares] = useState<ShareRecord[]>([]);
  const { selectedIds, selectItem, selectAll, clearSelection, clearOnBackground, replaceSelection } = useItemSelection(shares);
  const [loading, setLoading] = useState(true);
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<ShareRecord | null>(null);
  const [previewTarget, setPreviewTarget] = useState<ShareRecord | null>(null);
  const [viewMode, setViewMode] = useState<'grid' | 'list'>(() =>
    localStorage.getItem('dikaricloud_shares_view') === 'list' ? 'list' : 'grid'
  );
  const [loadError, setLoadError] = useState('');
  const [editTarget, setEditTarget] = useState<ShareRecord | null>(null);
  const [contextMenu, setContextMenu] = useState<{ anchor: DOMRect; share: ShareRecord } | null>(null);
  const ready = !loading && !loadError;
  const marquee = useBoxSelection(ready && shares.length > 0, viewMode, selectedIds, replaceSelection);

  const loadShares = useCallback(async () => {
    setLoading(true);
    setLoadError('');
    try {
      const list = await sharesApi.list();
      setShares(list);
    } catch (err) {
      setLoadError(err instanceof ApiRequestError ? err.message : t('Gagal memuat daftar tautan berbagi.', "Could not load the list of sharing links."));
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
      showToast('success', t(`Tautan publik "${s.nodeName}" disalin`, `Copied public link for "${s.nodeName}"`));
      setTimeout(() => setCopiedId((prev) => (prev === s.id ? null : prev)), 1800);
    } else {
      showToast('error', t('Gagal menyalin tautan ke clipboard', "Could not copy the link to the clipboard"));
    }
  };

  const onShareSaved = (updated: ShareRecord) => {
    setShares((list) => list.map((item) => item.id === updated.id ? updated : item));
    setEditTarget(null);
    showToast('success', t('Perubahan tautan disimpan', "Saved link changes"));
  };

  const toggleViewMode = (mode: 'grid' | 'list') => {
    setViewMode(mode);
    localStorage.setItem('dikaricloud_shares_view', mode);
  };

  useEffect(() => {
    const handleKey = (event: KeyboardEvent) => {
      if (event.defaultPrevented || !ready || contextMenu || editTarget || revokeTarget || previewTarget
        || document.querySelector('dialog[open], [aria-modal="true"]')) return;
      if (event.key === 'Escape' && marquee.cancel()) {
        clearSelection();
        return;
      }
      if (event.target instanceof HTMLElement && (event.target.isContentEditable || event.target.closest('input, textarea, select'))) return;
      if (event.key === 'Escape') {
        clearSelection();
        return;
      }
      if (!(event.ctrlKey || event.metaKey) || event.altKey || event.shiftKey) return;
      const key = event.key.toLowerCase();
      if (key === 'a' && window.getSelection()?.isCollapsed === false) return;
      if (key === 'a' && shares.length) {
        event.preventDefault();
        selectAll();
      }
    };
    window.addEventListener('keydown', handleKey);
    return () => window.removeEventListener('keydown', handleKey);
  }, [clearSelection, contextMenu, editTarget, marquee.cancel, previewTarget, ready, revokeTarget, selectAll, shares.length]);

  const openContextMenu = (event: MouseEvent<HTMLDivElement>) => {
    if (!ready || !(event.target instanceof Element) || !event.currentTarget.contains(event.target)
      || event.target.closest('input, textarea, select, [contenteditable], dialog')) return;
    const id = event.target.closest<HTMLElement>('[data-box-select-id]')?.dataset.boxSelectId;
    const share = shares.find(item => item.id === id);
    if (!share) return;
    event.preventDefault();
    if (!selectedIds.has(share.id)) selectItem(share.id, 'single');
    setContextMenu({
      anchor: new DOMRect(event.clientX, event.clientY, 0, 0),
      share,
    });
  };

  const shareFiles = useMemo(() => shares.filter((s) => s.nodeType === 'FILE'), [shares]);
  const previewIdx = useMemo(
    () => (previewTarget ? shareFiles.findIndex((s) => s.id === previewTarget.id) : -1),
    [shareFiles, previewTarget]
  );

  const contextActions: MenuAction[] = [];
  if (contextMenu) {
    const { share } = contextMenu;
    if (share.nodeType === 'FILE') {
      contextActions.push({ label: t('Pratinjau', 'Preview'), onSelect: () => setPreviewTarget(share) });
    }
    contextActions.push(
      { label: t('Buka tautan publik', 'Open public link'), onSelect: () => openPublicLink(share) },
      { label: t('Salin tautan', 'Copy link'), onSelect: () => void copyLink(share) },
      { label: t('Edit tautan', 'Edit link'), onSelect: () => setEditTarget(share) },
      { label: t('Cabut tautan', 'Revoke link'), onSelect: () => setRevokeTarget(share), danger: true },
    );
  }

  return (
    <div className="workspace-page" onClick={clearOnBackground} onContextMenu={openContextMenu} {...marquee.handlers}>
      {marquee.box && <div className="drive-selection-box" aria-hidden style={marquee.box} />}
      <CollectionHeading title={t("Tautan publik", "Public links")} details={selectedIds.size > 0 ? <span role="status">{t(`${selectedIds.size} dipilih`, `${selectedIds.size} selected`)}</span> : ready && shares.length > 0 ? t(`${shares.length} tautan berbagi`, `${shares.length} sharing links`) : undefined}>
        {!loading && !loadError && shares.length > 0 && (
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
        )}
      </CollectionHeading>

      {loading ? (
        <div role="status" aria-label={t("Memuat tautan publik", "Loading public links")} className="space-y-2">
          {Array.from({ length: 3 }).map((_, i) => (
            <div key={i} className="h-14 rounded-lg bg-[var(--bg-subtle)] motion-safe:animate-pulse" />
          ))}
        </div>
      ) : loadError ? (
        <div role="alert" className="rounded-xl border border-[var(--danger-border)] bg-[var(--danger-bg)] p-4 text-sm text-[var(--danger)]">
          {loadError} <button type="button" onClick={() => void loadShares()} className="ml-2 font-semibold text-[var(--accent-text)] underline">{t("Coba lagi", "Try again")}</button>
        </div>
      ) : shares.length === 0 ? (
        <CollectionEmpty icon={<Link2 className="size-6" />} title={t("Belum ada tautan publik", "No public links yet")}>
          {t("Pilih file atau folder di Drive Saya, lalu pilih Bagikan untuk membuat tautan.", "Select a file or folder in My Drive, then choose Share to create a link.")}
        </CollectionEmpty>
      ) : viewMode === 'grid' ? (
        <div className="drive-grid" data-selection-background>
          {shares.map((s) => {
            const vis = shareAsVisualNode(s);
            const select = (mode: SelectionMode) => selectItem(s.id, mode);
            const open = s.nodeType === 'FILE' ? () => setPreviewTarget(s) : () => openPublicLink(s);
            return (
              <div
                key={s.id}
                data-box-select-id={s.id}
                data-item-selected={selectedIds.has(s.id)}
                {...itemSurface(select, open)}
                className="drive-tile group relative rounded-xl border border-[var(--rule)] hover:border-[var(--border-strong)] transition-all overflow-hidden bg-[var(--surface)]"
              >
                {s.hasPassword && (
                  <span
                    title={t("Dilindungi kata sandi", "Password protected")}
                    className="absolute top-2 right-2 z-10 inline-flex items-center gap-1 rounded-md bg-[var(--warning-bg)] border border-[var(--warning-border)] px-1.5 py-0.5 text-[10px] font-medium text-[var(--warning)]"
                  >
                    <Lock className="w-3 h-3" />{t(" Sandi", " Password")}
                  </span>
                )}

                {s.nodeType === 'FILE' ? (
                  <button
                    type="button"
                    {...itemActivation(select, open)}
                    aria-label={t(`Pratinjau ${s.nodeName}`, `Preview ${s.nodeName}`)}
                    className="drive-thumbnail h-28 w-full flex items-center justify-center overflow-hidden bg-[var(--paper)] border-b border-[var(--rule)]"
                  >
                    <FileVisual node={vis} thumbnails large />
                  </button>
                ) : (
                  <a
                    href={`/s/${s.token}`}
                    target="_blank"
                    rel="noopener noreferrer" draggable={false} {...itemActivation(select, open, true)}
                    aria-label={t(`Buka tautan publik ${s.nodeName}`, `Open public link for ${s.nodeName}`)}
                    className="drive-thumbnail h-28 w-full flex items-center justify-center overflow-hidden bg-[var(--paper)] border-b border-[var(--rule)]"
                  >
                    <FileVisual node={vis} thumbnails large />
                  </a>
                )}

                <div className="p-3 flex flex-col gap-2">
                  {s.nodeType === 'FILE' ? (
                    <button
                      type="button"
                      {...itemActivation(select, open)}
                      className="text-left text-sm font-semibold truncate"
                      title={s.nodeName}
                    >
                      {s.nodeName}
                    </button>
                  ) : (
                    <a
                      href={`/s/${s.token}`}
                      target="_blank"
                      rel="noopener noreferrer" draggable={false} {...itemActivation(select, open, true)}
                      className="text-sm font-semibold truncate"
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
                    <span className="inline-flex items-center gap-1 font-medium">
                      {s.permission === 'ALLOW_DOWNLOAD' ? (
                        <><Globe className="size-3 text-[var(--success)]" />{t(" Boleh unduh", " Downloads allowed")}</>
                      ) : (
                        <><Eye className="size-3 text-[var(--warning)]" />{t(" Hanya lihat", " View only")}</>
                      )}
                    </span>
                    <span className={s.isExpired ? 'text-[var(--danger)] font-medium' : 'text-[var(--muted)]'}>
                      {!s.isActive ? t('Nonaktif', "Inactive") : s.isExpired ? t('Kedaluwarsa', "Expired") : s.expiresAt ? formatDateTime(s.expiresAt) : t('Permanen', "No expiry")}
                    </span>
                  </div>

                  <div className="flex items-center justify-between gap-1 pt-1.5 border-t border-[var(--rule)]">
                    <button
                      type="button"
                      onClick={() => void copyLink(s)}
                      className="inline-flex h-8 whitespace-nowrap items-center gap-1.5 rounded-md border border-[var(--rule)] px-2.5 text-xs font-medium text-[var(--accent-text)] hover:bg-[var(--accent-wash)]"
                    >
                      {copiedId === s.id ? <Check className="w-3.5 h-3.5" /> : <Copy className="w-3.5 h-3.5" />}
                      {t("Salin tautan", "Copy link")}
                    </button>
                    <div className="inline-flex items-center gap-0.5">
                      <a
                        href={`/s/${s.token}`}
                        target="_blank"
                        rel="noopener noreferrer" draggable={false}
                        aria-label={t("Buka tautan publik", "Open public link")}
                        title={t("Buka tautan publik", "Open public link")}
                        className="inline-grid size-8 place-items-center rounded-md text-[var(--muted)] hover:bg-[var(--bg-subtle)] hover:text-[var(--ink)]"
                      >
                        <ExternalLink className="w-4 h-4" />
                      </a>
                      <button
                        type="button"
                        onClick={() => setEditTarget(s)}
                        aria-label={t(`Edit tautan untuk ${s.nodeName}`, `Edit link for ${s.nodeName}`)}
                        title={t("Edit tautan", "Edit link")}
                        className="inline-grid size-8 place-items-center rounded-md text-[var(--muted)] hover:bg-[var(--bg-subtle)] hover:text-[var(--ink)]"
                      >
                        <Pencil aria-hidden className="size-4" />
                      </button>
                      <button
                        type="button"
                        onClick={() => setRevokeTarget(s)}
                        aria-label={t(`Cabut tautan untuk ${s.nodeName}`, `Revoke link for ${s.nodeName}`)}
                        title={t("Cabut tautan", "Revoke link")}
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
        <div className="file-catalog overflow-x-auto" data-selection-background>
          <table className="data-table share-links-table block w-full text-left text-xs md:table">
            <thead className="hidden md:table-header-group border-b border-[var(--rule)] text-[var(--muted)] bg-[var(--paper)]">
              <tr>
                <th scope="col" className="px-4 py-3 font-semibold"><span className="table-name-label">Item</span></th>
                <th scope="col" className="px-4 py-3 font-semibold">{t("Izin akses", "Access permissions")}</th>
                <th scope="col" className="px-4 py-3 font-semibold hidden md:table-cell">{t("Masa berlaku", "Expires")}</th>
                <th scope="col" className="px-4 py-3 font-semibold table-count-cell">{t("Kunjungan / Unduhan", "Visits / Downloads")}</th>
                <th scope="col" className="px-4 py-3 font-semibold table-action-cell">{t("Aksi", "Actions")}</th>
              </tr>
            </thead>
            <tbody className="block md:table-row-group divide-y divide-[var(--rule)]">
              {shares.map((s) => {
                const vis = shareAsVisualNode(s);
                const select = (mode: SelectionMode) => selectItem(s.id, mode);
                const open = s.nodeType === 'FILE' ? () => setPreviewTarget(s) : () => openPublicLink(s);
                return (
                  <tr key={s.id} data-box-select-id={s.id} data-item-selected={selectedIds.has(s.id)} {...itemSurface(select, open)} className="grid gap-2.5 px-3 py-4 md:table-row md:p-0 hover:bg-[var(--paper)]">
                    <td className="min-w-0 md:px-4 md:py-2.5">
                      {s.nodeType === 'FILE' ? (
                        <button type="button" {...itemActivation(select, open)} className="flex items-center gap-2.5 text-left">
                          <span className="table-name-icon"><FileVisual node={vis} thumbnails /></span>
                          <div className="min-w-0">
                            <div title={s.nodeName} className="text-sm font-semibold break-words md:[overflow-wrap:anywhere]">{s.nodeName}</div>
                            <div className="text-[11px] text-[var(--muted)]">
                              {formatBytes(s.sizeBytes)} · …{s.token.slice(-8)}
                            </div>
                          </div>
                        </button>
                      ) : (
                        <a href={`/s/${s.token}`} target="_blank" rel="noopener noreferrer" draggable={false} {...itemActivation(select, open, true)} className="flex items-center gap-2.5">
                          <span className="table-name-icon"><FileVisual node={vis} thumbnails /></span>
                          <div className="min-w-0">
                            <div title={s.nodeName} className="text-sm font-semibold break-words md:[overflow-wrap:anywhere]">{s.nodeName}</div>
                            <div className="text-[11px] text-[var(--muted)]">
                              Folder · …{s.token.slice(-8)}
                            </div>
                          </div>
                        </a>
                      )}
                    </td>
                    <td className="md:px-4 md:py-3">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="inline-flex items-center gap-1 font-medium">
                          {s.permission === 'ALLOW_DOWNLOAD' ? (
                            <><Globe className="size-3.5 text-[var(--success)]" />{t(" Boleh unduh", " Downloads allowed")}</>
                          ) : (
                            <><Eye className="size-3.5 text-[var(--warning)]" />{t(" Hanya lihat", " View only")}</>
                          )}
                        </span>
                        {s.hasPassword && (
                          <span className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-[var(--warning-bg)] text-[var(--warning)] font-medium">
                            <Lock className="w-3 h-3" />{t(" Kata sandi", " Password")}
                          </span>
                        )}
                      </div>
                    </td>
                    <td className="md:px-4 md:py-3 text-[var(--muted)] whitespace-nowrap">
                      <span className="md:hidden">{t("Masa berlaku · ", "Expires · ")}</span>
                      {!s.isActive ? t('Nonaktif', "Inactive") : s.isExpired ? (
                        <span className="text-[var(--danger)] font-medium">{t("Kedaluwarsa", "Expired")}</span>
                      ) : s.expiresAt ? (
                        formatDateTime(s.expiresAt)
                      ) : (
                        t('Permanen', "No expiry")
                      )}
                    </td>
                    <td className="md:px-4 md:py-3 text-[var(--muted)] tabular-nums table-count-cell">
                      <span className="md:hidden font-sans">{t("Kunjungan / unduhan · ", "Visits / downloads · ")}</span>
                      {s.accessCount}x · {s.downloadCount}/{s.maxDownloads > 0 ? s.maxDownloads : '∞'}
                    </td>
                    <td className="table-action-cell md:py-3 whitespace-nowrap">
                      <div className="inline-flex items-center gap-1">
                        <button
                          type="button"
                          onClick={() => void copyLink(s)}
                          className="inline-flex min-h-10 items-center gap-1.5 rounded-md border border-[var(--rule)] px-3 font-medium text-[var(--accent-text)] hover:bg-[var(--accent-wash)]"
                        >
                          {copiedId === s.id ? <Check className="w-3.5 h-3.5" /> : <Copy className="w-3.5 h-3.5" />}
                          {t("Salin tautan", "Copy link")}
                        </button>
                        <a
                          href={`/s/${s.token}`}
                          target="_blank"
                          rel="noopener noreferrer" draggable={false}
                          aria-label={t("Buka tautan publik", "Open public link")}
                          className="inline-grid size-11 place-items-center rounded-lg hover:bg-[var(--bg-subtle)] text-[var(--muted)]"
                        >
                          <ExternalLink className="w-4 h-4" />
                        </a>
                        <button
                          type="button"
                          onClick={() => setEditTarget(s)}
                          aria-label={t(`Edit tautan untuk ${s.nodeName}`, `Edit link for ${s.nodeName}`)}
                          title={t("Edit tautan", "Edit link")}
                          className="inline-grid size-11 place-items-center rounded-lg hover:bg-[var(--bg-subtle)] text-[var(--muted)]"
                        >
                          <Pencil aria-hidden className="size-4" />
                        </button>
                        <button
                          type="button"
                          onClick={() => setRevokeTarget(s)}
                          aria-label={t(`Cabut tautan untuk ${s.nodeName}`, `Revoke link for ${s.nodeName}`)}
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
      {contextMenu && <ItemActionsDialog atPointer anchorRect={contextMenu.anchor}
        ariaLabel={t('Tindakan tautan publik', 'Public link actions')} actions={contextActions} onClose={() => setContextMenu(null)} />}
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
      {editTarget && <EditShareDialog key={editTarget.id} share={editTarget} onClose={() => setEditTarget(null)} onSaved={onShareSaved} />}
      {revokeTarget && <RevokeShareDialog target={{ kind: 'public', share: revokeTarget }}
        onCancel={() => setRevokeTarget(null)} onRevoked={() => {
          setShares((list) => list.filter((share) => share.id !== revokeTarget.id));
          setRevokeTarget(null);
        }} />}
    </div>
  );
}
