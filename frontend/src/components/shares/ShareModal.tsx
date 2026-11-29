import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { Check, Copy, Eye, Globe, Link2, Lock, Pencil, Trash2, Users, X } from 'lucide-react';
import { ApiRequestError, sharesApi } from '../../api/client';
import { useToast } from '../../contexts/ToastContext';
import type {
  DriveNode,
  FamilyMemberOption,
  InternalSharePermission,
  InternalShareRecord,
  SharePermission,
  ShareRecord,
} from '../../types/api';
import { formatDateTime } from '../../utils/format';
import { copyToClipboard } from '../../utils/clipboard';
import { RevokeShareDialog, type RevokeTarget } from './RevokeShareDialog';

interface ShareModalProps {
  node: DriveNode | null;
  onClose: () => void;
  onChanged: () => void;
}

export function ShareModal({ node, ...props }: ShareModalProps) {
  return node ? <ShareForm key={node.id} node={node} {...props} /> : null;
}

function ShareForm({ node, onClose, onChanged }: Omit<ShareModalProps, 'node'> & { node: DriveNode }) {
  const { showToast } = useToast();
  const [shareTab, setShareTab] = useState<'internal' | 'public'>('internal');

  // Public share state
  const [existingShares, setExistingShares] = useState<ShareRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [revokeTarget, setRevokeTarget] = useState<RevokeTarget | null>(null);

  // Internal family share state
  const [members, setMembers] = useState<FamilyMemberOption[]>([]);
  const [internalShares, setInternalShares] = useState<InternalShareRecord[]>([]);
  const [targetRecipient, setTargetRecipient] = useState('');
  const [internalPerm, setInternalPerm] = useState<InternalSharePermission>('VIEWER');
  const [submittingInternal, setSubmittingInternal] = useState(false);

  const [permission, setPermission] = useState<SharePermission>('ALLOW_DOWNLOAD');
  const [password, setPassword] = useState('');
  const [expiryPreset, setExpiryPreset] = useState<'never' | '1d' | '7d' | '30d' | 'custom'>('never');
  const [customExpiry, setCustomExpiry] = useState('');
  const [maxDownloads, setMaxDownloads] = useState('0');
  const [submitting, setSubmitting] = useState(false);
  const [copiedId, setCopiedId] = useState<string | null>(null);

  const loadShares = useCallback(async () => {
    setLoading(true);
    setLoadError('');
    try {
      const [allPublic, allInternal, memberList] = await Promise.all([
        sharesApi.list(),
        sharesApi.listInternal(node.id),
        sharesApi.members(),
      ]);
      setExistingShares(allPublic.filter((s) => s.nodeId === node.id));
      setInternalShares(allInternal);
      setMembers(memberList);
    } catch (err) {
      setLoadError(err instanceof ApiRequestError ? err.message : 'Gagal memuat izin berbagi.');
    } finally {
      setLoading(false);
    }
  }, [node.id]);

  useEffect(() => {
    void loadShares();
  }, [loadShares]);

  const handleCreateInternal = async (e: FormEvent) => {
    e.preventDefault();
    if (loading || loadError || submittingInternal || !targetRecipient) return;
    const isFamilyWide = targetRecipient === '__FAMILY__';
    const recipient = members.find((member) => member.id === targetRecipient);
    if (!isFamilyWide && !recipient) return;
    setSubmittingInternal(true);
    try {
      await sharesApi.createInternal({
        nodeId: node.id,
        recipientUsername: recipient?.username,
        isFamilyWide,
        permission: internalPerm,
      });
      showToast('success', 'Akses berbagi internal berhasil disimpan');
      await loadShares();
      onChanged();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal membagikan ke anggota');
    } finally {
      setSubmittingInternal(false);
    }
  };

  const buildPublicUrl = (token: string) => `${window.location.origin}/s/${token}`;

  const copyShareUrl = async (share: ShareRecord, isNewlyCreated = false) => {
    const ok = await copyToClipboard(buildPublicUrl(share.token));
    if (ok) {
      setCopiedId(share.id);
      showToast(
        'success',
        isNewlyCreated
          ? 'Tautan publik berhasil dibuat dan disalin ke clipboard'
          : 'Tautan publik disalin ke clipboard',
      );
      setTimeout(() => setCopiedId((prev) => (prev === share.id ? null : prev)), 2000);
    } else if (isNewlyCreated) {
      showToast('success', 'Tautan publik berhasil dibuat (salin manual dari Tautan Aktif)');
    } else {
      showToast('error', 'Gagal menyalin tautan ke clipboard');
    }
  };

  const handleCreate = async (e: FormEvent) => {
    e.preventDefault();
    const trimmedPwd = password.trim();
    if (trimmedPwd.length > 0 && trimmedPwd.length < 8) {
      showToast('error', 'Password tautan minimal harus 8 karakter');
      return;
    }

    let expiresAt: string | null = null;
    const now = Date.now();
    if (expiryPreset === '1d') expiresAt = new Date(now + 86400_000).toISOString();
    else if (expiryPreset === '7d') expiresAt = new Date(now + 7 * 86400_000).toISOString();
    else if (expiryPreset === '30d') expiresAt = new Date(now + 30 * 86400_000).toISOString();
    else if (expiryPreset === 'custom') {
      const parsed = new Date(customExpiry);
      if (!customExpiry || Number.isNaN(parsed.getTime()) || parsed.getTime() <= now) {
        showToast('error', 'Tanggal kedaluwarsa tidak valid atau sudah lewat');
        return;
      }
      expiresAt = parsed.toISOString();
    }

    setSubmitting(true);
    let created: ShareRecord;
    try {
      const maxDlVal = Number.parseInt(maxDownloads, 10);
      created = await sharesApi.create({
        nodeId: node.id,
        password: trimmedPwd || undefined,
        expiresAt,
        permission,
        maxDownloads: Number.isFinite(maxDlVal) && maxDlVal > 0 ? maxDlVal : 0,
      });
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal membuat tautan berbagi');
      setSubmitting(false);
      return;
    }

    try {
      setPassword('');
      await loadShares();
      onChanged();
      await copyShareUrl(created, true);
    } finally {
      setSubmitting(false);
    }
  };

  const handleTogglePermission = async (share: ShareRecord) => {
    const nextPerm: SharePermission = share.permission === 'ALLOW_DOWNLOAD' ? 'VIEW_ONLY' : 'ALLOW_DOWNLOAD';
    try {
      await sharesApi.update(share.id, { permission: nextPerm });
      await loadShares();
    } catch {
      showToast('error', 'Gagal memperbarui izin tautan');
    }
  };

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="Bagikan file atau folder"
      className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-zinc-950/60 backdrop-blur-xs"
    >
      <div className="flex max-h-[calc(100dvh-2rem)] w-full max-w-lg flex-col rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 shadow-xl overflow-hidden">
        <div className="flex items-center justify-between px-5 py-4 border-b border-zinc-200 dark:border-zinc-800">
          <div className="flex items-center gap-2.5 min-w-0">
            <Link2 className="w-5 h-5 text-sky-600 dark:text-sky-400 shrink-0" />
            <div className="min-w-0">
              <h2 className="text-base font-semibold truncate">Bagikan &ldquo;{node.name}&rdquo;</h2>
            </div>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="Tutup dialog"
            className="p-1.5 rounded-lg text-zinc-400 hover:text-zinc-700 dark:hover:text-zinc-200 hover:bg-zinc-100 dark:hover:bg-zinc-800"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="min-h-0 p-5 space-y-5 overflow-y-auto">
          {loading && <p role="status" className="text-xs text-zinc-500">Memuat izin berbagi…</p>}
          {loadError && <div role="alert" className="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-rose-50 p-3 text-sm text-rose-800 dark:bg-rose-950 dark:text-rose-200">
            {loadError}<button type="button" onClick={() => void loadShares()} className="font-semibold underline">Coba lagi</button>
          </div>}
          {/* Tab Switcher: Internal Family Share vs Public Link */}
          <div className="grid grid-cols-2 rounded-lg border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950 p-1 text-xs font-medium">
            <button
              type="button"
              onClick={() => setShareTab('internal')}
              className={`inline-flex items-center justify-center gap-1.5 py-2 rounded-md transition ${
                shareTab === 'internal'
                  ? 'bg-white dark:bg-zinc-900 shadow-xs text-sky-700 dark:text-sky-300'
                  : 'text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-100'
              }`}
            >
              <Users className="w-3.5 h-3.5" /> Anggota Keluarga
            </button>
            <button
              type="button"
              onClick={() => setShareTab('public')}
              className={`inline-flex items-center justify-center gap-1.5 py-2 rounded-md transition ${
                shareTab === 'public'
                  ? 'bg-white dark:bg-zinc-900 shadow-xs text-sky-700 dark:text-sky-300'
                  : 'text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-100'
              }`}
            >
              <Globe className="w-3.5 h-3.5" /> Tautan Publik
            </button>
          </div>

          {shareTab === 'internal' ? (
            <div className="space-y-4">
              {!loading && internalShares.length > 0 && (
                <div className="space-y-2">
                  <h3 className="text-xs font-semibold uppercase tracking-wider text-zinc-500">
                    Memiliki Akses Saat Ini
                  </h3>
                  <ul className="space-y-2">
                    {internalShares.map((is) => (
                      <li
                        key={is.id}
                        className="flex items-center justify-between gap-2 rounded-lg border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/60 px-3 py-2.5 text-xs"
                      >
                        <div className="min-w-0">
                          <div className="font-medium truncate">
                            {is.isFamilyWide
                              ? 'Seluruh Anggota Keluarga'
                              : `${is.recipientDisplayName || is.recipientUsername} (@${is.recipientUsername})`}
                          </div>
                          <div className="text-[11px] text-zinc-500 flex items-center gap-1 mt-0.5">
                            {is.permission === 'EDITOR' ? (
                              <>
                                <Pencil className="w-3 h-3 text-emerald-500" /> Kolaborator (Editor)
                              </>
                            ) : (
                              <>
                                <Eye className="w-3 h-3 text-sky-500" /> Hanya Lihat & Unduh (Viewer)
                              </>
                            )}
                          </div>
                        </div>
                        <button
                          type="button"
                          onClick={() => setRevokeTarget({ kind: 'internal', share: is })}
                          aria-label="Cabut akses anggota"
                          className="p-1.5 rounded text-zinc-400 hover:text-rose-600 hover:bg-rose-50 dark:hover:bg-rose-950/40"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </li>
                    ))}
                  </ul>
                </div>
              )}

              <form onSubmit={(e) => void handleCreateInternal(e)} className="space-y-4">
                <div>
                  <label htmlFor="internal-recipient" className="block text-xs font-medium mb-1">
                    Pilih Anggota Keluarga
                  </label>
                  <select
                    id="internal-recipient"
                    required
                    disabled={loading || Boolean(loadError) || submittingInternal}
                    value={targetRecipient}
                    onChange={(e) => setTargetRecipient(e.target.value)}
                    className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
                  >
                    <option value="" disabled>Pilih penerima…</option>
                    <option value="__FAMILY__">Semua anggota keluarga</option>
                    {members.map((m) => (
                      <option key={m.id} value={m.id}>
                        {m.displayName} (@{m.username})
                      </option>
                    ))}
                  </select>
                </div>

                <div className="grid grid-cols-2 gap-2.5">
                  <button
                    type="button"
                    onClick={() => setInternalPerm('VIEWER')}
                    className={`p-3 rounded-lg border text-left transition ${
                      internalPerm === 'VIEWER'
                        ? 'border-sky-600 bg-sky-50/70 dark:bg-sky-950/40'
                        : 'border-zinc-200 dark:border-zinc-800 hover:bg-zinc-50 dark:hover:bg-zinc-800/50'
                    }`}
                  >
                    <div className="text-xs font-semibold">Viewer (Lihat & Unduh)</div>
                    <div className="text-[11px] text-zinc-500 mt-0.5">Bisa pratinjau, putar media, & unduh</div>
                  </button>
                  <button
                    type="button"
                    onClick={() => setInternalPerm('EDITOR')}
                    className={`p-3 rounded-lg border text-left transition ${
                      internalPerm === 'EDITOR'
                        ? 'border-sky-600 bg-sky-50/70 dark:bg-sky-950/40'
                        : 'border-zinc-200 dark:border-zinc-800 hover:bg-zinc-50 dark:hover:bg-zinc-800/50'
                    }`}
                  >
                    <div className="text-xs font-semibold">Editor (Kolaborator)</div>
                    <div className="text-[11px] text-zinc-500 mt-0.5">Bisa ikut upload file & edit catatan</div>
                  </button>
                </div>

                <div className="flex justify-end gap-2 pt-2">
                  <button
                    type="button"
                    onClick={onClose}
                    className="px-4 py-2 rounded-lg border border-zinc-200 dark:border-zinc-800 text-sm font-medium"
                  >
                    Tutup
                  </button>
                  <button
                    type="submit"
                    disabled={submittingInternal || loading || Boolean(loadError) || !targetRecipient}
                    className="px-4 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-white text-sm font-medium"
                  >
                    {submittingInternal ? 'Menyimpan...' : 'Bagikan ke Anggota'}
                  </button>
                </div>
              </form>
            </div>
          ) : (
            <>
          {/* Existing active links */}
          {!loading && existingShares.length > 0 && (
            <div className="space-y-2">
              <h3 className="text-xs font-semibold uppercase tracking-wider text-zinc-500">Tautan Aktif</h3>
              <ul className="space-y-2">
                {existingShares.map((sh) => (
                  <li
                    key={sh.id}
                    className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/60 p-3 space-y-2 text-xs"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <code className="truncate font-mono text-sky-700 dark:text-sky-300">
                        {buildPublicUrl(sh.token)}
                      </code>
                      <div className="flex items-center gap-1 shrink-0">
                        <button
                          type="button"
                          onClick={() => void copyShareUrl(sh)}
                          className="inline-flex items-center gap-1 px-2 py-1 rounded bg-sky-600 hover:bg-sky-500 text-white font-medium"
                        >
                          {copiedId === sh.id ? <Check className="w-3.5 h-3.5" /> : <Copy className="w-3.5 h-3.5" />}
                          Salin
                        </button>
                        <button
                          type="button"
                          onClick={() => setRevokeTarget({ kind: 'public', share: sh })}
                          aria-label="Cabut tautan"
                          title="Cabut Tautan"
                          className="p-1.5 rounded text-zinc-400 hover:text-rose-600 hover:bg-rose-50 dark:hover:bg-rose-950/40"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </div>
                    <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-zinc-500">
                      <div className="flex flex-wrap items-center gap-2">
                        <button
                          type="button"
                          onClick={() => void handleTogglePermission(sh)}
                          className="inline-flex items-center gap-1 px-2 py-0.5 rounded border border-zinc-200 dark:border-zinc-700 bg-white dark:bg-zinc-900 text-zinc-700 dark:text-zinc-200 hover:border-sky-500"
                        >
                          {sh.permission === 'ALLOW_DOWNLOAD' ? (
                            <>
                              <Globe className="w-3 h-3 text-emerald-500" /> Boleh Unduh
                            </>
                          ) : (
                            <>
                              <Eye className="w-3 h-3 text-amber-500" /> Hanya Lihat
                            </>
                          )}
                        </button>
                        {sh.hasPassword && (
                          <span className="inline-flex items-center gap-1 text-amber-600 dark:text-amber-400">
                            <Lock className="w-3 h-3" /> Password
                          </span>
                        )}
                        <span>Dibuka {sh.accessCount}x</span>
                        <span>Unduhan {sh.downloadCount}/{sh.maxDownloads > 0 ? sh.maxDownloads : '∞'}</span>
                      </div>
                      <span>
                        {sh.expiresAt ? `Exp: ${formatDateTime(sh.expiresAt)}` : 'Permanen'}
                      </span>
                    </div>
                  </li>
                ))}
              </ul>
            </div>
          )}

          {/* New Share Form */}
          <form onSubmit={(e) => void handleCreate(e)} className="space-y-4">
            <h3 className="text-xs font-semibold uppercase tracking-wider text-zinc-500">Buat Tautan Baru</h3>

            <div className="grid grid-cols-2 gap-2.5">
              <button
                type="button"
                onClick={() => setPermission('ALLOW_DOWNLOAD')}
                className={`p-3 rounded-lg border text-left transition ${
                  permission === 'ALLOW_DOWNLOAD'
                    ? 'border-sky-600 bg-sky-50/70 dark:bg-sky-950/40'
                    : 'border-zinc-200 dark:border-zinc-800 hover:bg-zinc-50 dark:hover:bg-zinc-800/50'
                }`}
              >
                <div className="text-xs font-semibold">Izinkan Unduh</div>
                <div className="text-[11px] text-zinc-500 mt-0.5">Pengunjung bisa pratinjau & unduh file/ZIP</div>
              </button>
              <button
                type="button"
                onClick={() => setPermission('VIEW_ONLY')}
                className={`p-3 rounded-lg border text-left transition ${
                  permission === 'VIEW_ONLY'
                    ? 'border-sky-600 bg-sky-50/70 dark:bg-sky-950/40'
                    : 'border-zinc-200 dark:border-zinc-800 hover:bg-zinc-50 dark:hover:bg-zinc-800/50'
                }`}
              >
                <div className="text-xs font-semibold">Hanya Lihat (View Only)</div>
                <div className="text-[11px] text-zinc-500 mt-0.5">Bisa stream/baca di browser, tombol unduh dikunci</div>
              </button>
            </div>

            <div>
              <label htmlFor="share-password" className="block text-xs font-medium mb-1">
                Proteksi Password <span className="text-zinc-400 font-normal">(opsional, min. 8 karakter)</span>
              </label>
              <input
                id="share-password"
                type="password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                minLength={8}
                placeholder="Kosongkan jika tanpa password"
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-sky-500"
              />
            </div>

            <div>
              <label htmlFor="share-expiry" className="block text-xs font-medium mb-1">
                Masa Berlaku Tautan
              </label>
              <select
                id="share-expiry"
                value={expiryPreset}
                onChange={(e) => setExpiryPreset(e.target.value as typeof expiryPreset)}
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-sky-500"
              >
                <option value="never">Tanpa batas waktu</option>
                <option value="1d">24 Jam</option>
                <option value="7d">7 Hari</option>
                <option value="30d">30 Hari</option>
                <option value="custom">Pilih tanggal sendiri...</option>
              </select>

              {expiryPreset === 'custom' && (
                <input
                  type="datetime-local"
                  required
                  value={customExpiry}
                  onChange={(e) => setCustomExpiry(e.target.value)}
                  className="mt-2 w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
                />
              )}
            </div>

            <div>
              <label htmlFor="share-max-downloads" className="block text-xs font-medium mb-1">
                Batas Maksimal Unduhan <span className="text-zinc-400 font-normal">(0 = tanpa batas)</span>
              </label>
              <input
                id="share-max-downloads"
                type="number"
                min="0"
                value={maxDownloads}
                onChange={(e) => setMaxDownloads(e.target.value)}
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-sky-500"
              />
            </div>

            <div className="flex justify-end gap-2 pt-2">
              <button
                type="button"
                onClick={onClose}
                className="px-4 py-2 rounded-lg border border-zinc-200 dark:border-zinc-800 text-sm font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800"
              >
                Tutup
              </button>
              <button
                type="submit"
                disabled={submitting}
                className="px-4 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-white text-sm font-medium"
              >
                {submitting ? 'Membuat...' : 'Buat & Salin Tautan'}
              </button>
            </div>
          </form>
            </>
          )}
        </div>
      </div>
      {revokeTarget && <RevokeShareDialog target={revokeTarget} onCancel={() => setRevokeTarget(null)} onRevoked={() => {
        setRevokeTarget(null);
        void loadShares();
        onChanged();
      }} />}
    </div>
  );
}
