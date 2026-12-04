import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { Check, Copy, Eye, EyeOff, Globe, Link2, Lock, Pencil, Trash2, Users, X } from 'lucide-react';
import { ApiRequestError, sharesApi } from '../../api/client';
import { useToast } from '../../contexts/ToastContext';
import { DriveDialog } from '../drive/DriveDialog';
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
import { EditShareDialog } from './EditShareDialog';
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
  const [notice, setNotice] = useState<{ kind: 'success' | 'error'; text: string } | null>(null);
  const notify = (kind: 'success' | 'error', text: string) => setNotice({ kind, text });
  const [shareTab, setShareTab] = useState<'internal' | 'public'>('internal');

  // Public share state
  const [existingShares, setExistingShares] = useState<ShareRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [revokeTarget, setRevokeTarget] = useState<RevokeTarget | null>(null);
  const [editTarget, setEditTarget] = useState<ShareRecord | null>(null);

  // Internal family share state
  const [members, setMembers] = useState<FamilyMemberOption[]>([]);
  const [internalShares, setInternalShares] = useState<InternalShareRecord[]>([]);
  const [targetRecipient, setTargetRecipient] = useState('');
  const [internalPerm, setInternalPerm] = useState<InternalSharePermission>('VIEWER');
  const [submittingInternal, setSubmittingInternal] = useState(false);

  const [permission, setPermission] = useState<SharePermission>('ALLOW_DOWNLOAD');
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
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
      notify('success', 'Akses berbagi internal berhasil disimpan');
      showToast('success', `"${node.name}" dibagikan ke ${isFamilyWide ? 'semua anggota keluarga' : '@' + recipient!.username}`);
      await loadShares();
      onChanged();
    } catch (err) {
      notify('error', err instanceof ApiRequestError ? err.message : 'Gagal membagikan ke anggota');
    } finally {
      setSubmittingInternal(false);
    }
  };

  const buildPublicUrl = (token: string) => `${window.location.origin}/s/${token}`;

  const copyShareUrl = async (share: ShareRecord, isNewlyCreated = false) => {
    const ok = await copyToClipboard(buildPublicUrl(share.token));
    if (ok) {
      setCopiedId(share.id);
      notify(
        'success',
        isNewlyCreated
          ? 'Tautan publik berhasil dibuat dan disalin'
          : 'Tautan publik disalin',
      );
      showToast(
        'success',
        isNewlyCreated
          ? `Tautan publik "${node.name}" dibuat & disalin`
          : `Tautan publik "${node.name}" disalin`,
      );
      setTimeout(() => setCopiedId((prev) => (prev === share.id ? null : prev)), 2000);
    } else if (isNewlyCreated) {
      notify('success', 'Tautan dibuat. Salin alamatnya dari daftar tautan.');
      showToast('info', `Tautan publik "${node.name}" dibuat`);
    } else {
      notify('error', 'Gagal menyalin tautan');
      showToast('error', 'Gagal menyalin tautan');
    }
  };

  const handleCreate = async (e: FormEvent) => {
    e.preventDefault();
    const trimmedPwd = password.trim();
    if (trimmedPwd.length > 0 && trimmedPwd.length < 8) {
      notify('error', 'Kata sandi tautan minimal 8 karakter');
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
        notify('error', 'Tanggal kedaluwarsa tidak valid atau sudah lewat');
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
      notify('error', err instanceof ApiRequestError ? err.message : 'Gagal membuat tautan berbagi');
      setSubmitting(false);
      return;
    }

    try {
      setPassword('');
      setShowPassword(false);
      await loadShares();
      onChanged();
      await copyShareUrl(created, true);
    } finally {
      setSubmitting(false);
    }
  };

  const onShareSaved = (updated: ShareRecord) => {
    setExistingShares((list) => list.map((share) => share.id === updated.id ? updated : share));
    setEditTarget(null);
    notify('success', 'Perubahan tautan disimpan.');
    onChanged();
  };

  return (
    <DriveDialog titleId="share-form-title" width="max-w-lg" busy={submitting || submittingInternal || Boolean(revokeTarget || editTarget)} onCancel={onClose}>
      <div className="flex max-h-[calc(100dvh-2rem)] min-h-0 flex-col">
        <div className="flex items-center justify-between px-5 py-3.5 border-b border-[var(--rule)]">
          <div className="flex items-center gap-2.5 min-w-0">
            <Link2 className="w-5 h-5 text-[var(--accent)] shrink-0" />
            <div className="min-w-0">
              <h2 id="share-form-title" className="text-base font-semibold tracking-tight">Bagikan</h2>
              <p title={node.name} className="truncate text-sm text-[var(--muted)]">{node.name}</p>
            </div>
          </div>
          <button
            type="button"
            disabled={submitting || submittingInternal}
            onClick={onClose}
            aria-label="Tutup dialog"
            className="rail-icon disabled:opacity-50"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="min-h-0 px-5 pb-5 space-y-5 overflow-y-auto">
          {loading && <p role="status" className="pt-3 text-xs text-[var(--muted)]">Memuat izin berbagi…</p>}
          {loadError && <div role="alert" className="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-lg bg-rose-50 p-3 text-sm text-rose-800 dark:bg-rose-950 dark:text-rose-200">
            {loadError}<button type="button" onClick={() => void loadShares()} className="font-semibold underline">Coba lagi</button>
          </div>}
          {/* Tab Switcher: Internal Family Share vs Public Link */}
          <div className="grid grid-cols-2 border-b border-[var(--rule)] text-sm font-medium">
            <button
              type="button"
              aria-pressed={shareTab === 'internal'}
              onClick={() => { setNotice(null); setShareTab('internal'); }}
              className={`-mb-px inline-flex items-center justify-center gap-1.5 min-h-11 border-b-2 transition-colors ${
                shareTab === 'internal'
                  ? 'border-[var(--accent)] text-[var(--accent-text)]'
                  : 'border-transparent text-[var(--muted)] hover:text-[var(--ink)]'
              }`}
            >
              <Users className="w-3.5 h-3.5" /> Anggota keluarga
            </button>
            <button
              type="button"
              aria-pressed={shareTab === 'public'}
              onClick={() => { setNotice(null); setShareTab('public'); }}
              className={`-mb-px inline-flex items-center justify-center gap-1.5 min-h-11 border-b-2 transition-colors ${
                shareTab === 'public'
                  ? 'border-[var(--accent)] text-[var(--accent-text)]'
                  : 'border-transparent text-[var(--muted)] hover:text-[var(--ink)]'
              }`}
            >
              <Globe className="w-3.5 h-3.5" /> Tautan publik
            </button>
          </div>

          {notice && <p role={notice.kind === 'error' ? 'alert' : 'status'} className={`rounded-md px-3 py-2 text-sm ${notice.kind === 'error' ? 'bg-rose-50 text-rose-800 dark:bg-rose-950 dark:text-rose-200' : 'bg-[var(--accent-wash)] text-[var(--accent-text)]'}`}>{notice.text}</p>}
          {shareTab === 'internal' ? (
            <div className="space-y-4">
              {!loading && internalShares.length > 0 && (
                <div className="space-y-2">
                  <h3 className="text-sm font-semibold tracking-tight">
                    Penerima akses
                  </h3>
                  <ul className="space-y-2">
                    {internalShares.map((is) => (
                      <li
                        key={is.id}
                        className="flex items-center justify-between gap-2 border-b border-zinc-200 dark:border-zinc-800 py-2.5 text-xs"
                      >
                        <div className="min-w-0">
                          <div className="font-medium truncate">
                            {is.isFamilyWide
                              ? 'Semua anggota keluarga'
                              : `${is.recipientDisplayName || is.recipientUsername} (@${is.recipientUsername})`}
                          </div>
                          <div className="text-[11px] text-zinc-500 flex items-center gap-1 mt-0.5">
                            {is.permission === 'EDITOR' ? (
                              <>
                                <Pencil className="w-3 h-3 text-emerald-500" /> Editor
                              </>
                            ) : (
                              <>
                                <Eye className="w-3 h-3 text-sky-500" /> Lihat dan unduh
                              </>
                            )}
                          </div>
                        </div>
                        <button
                          type="button"
                          onClick={() => setRevokeTarget({ kind: 'internal', share: is })}
                          aria-label="Cabut akses anggota"
                          className="inline-grid size-10 place-items-center rounded-md text-[var(--muted)] hover:bg-[var(--danger-bg)] hover:text-[var(--danger)]"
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
                    Pilih anggota keluarga
                  </label>
                  <select
                    id="internal-recipient"
                    required
                    disabled={loading || Boolean(loadError) || submittingInternal}
                    value={targetRecipient}
                    onChange={(e) => setTargetRecipient(e.target.value)}
                    className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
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
                    aria-pressed={internalPerm === 'VIEWER'}
                    onClick={() => setInternalPerm('VIEWER')}
                    className={`p-3 rounded-lg border text-left transition ${
                      internalPerm === 'VIEWER'
                        ? 'border-[var(--accent)] bg-[var(--accent-wash)]'
                        : 'border-zinc-200 dark:border-zinc-800 hover:bg-zinc-50 dark:hover:bg-zinc-800/50'
                    }`}
                  >
                    <div className="text-xs font-semibold">Lihat dan unduh</div>
                    <div className="text-[11px] text-[var(--muted)] mt-0.5">Buka dan unduh file.</div>
                  </button>
                  <button
                    type="button"
                    aria-pressed={internalPerm === 'EDITOR'}
                    onClick={() => setInternalPerm('EDITOR')}
                    className={`p-3 rounded-lg border text-left transition ${
                      internalPerm === 'EDITOR'
                        ? 'border-[var(--accent)] bg-[var(--accent-wash)]'
                        : 'border-zinc-200 dark:border-zinc-800 hover:bg-zinc-50 dark:hover:bg-zinc-800/50'
                    }`}
                  >
                    <div className="text-xs font-semibold">Editor</div>
                    <div className="text-[11px] text-[var(--muted)] mt-0.5">Unggah file dan edit catatan.</div>
                  </button>
                </div>

                <div className="flex justify-end gap-2 pt-2">
                  <button
                    type="button"
                    disabled={submitting || submittingInternal}
                    onClick={onClose}
                    className="px-4 py-2 rounded-lg border border-zinc-200 dark:border-zinc-800 text-sm font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800"
                  >
                    Tutup
                  </button>
                  <button
                    type="submit"
                    disabled={submittingInternal || loading || Boolean(loadError) || !targetRecipient}
                    className="px-4 py-2 rounded-lg action-primary disabled:opacity-50 text-sm font-medium"
                  >
                    {submittingInternal ? 'Menyimpan…' : 'Bagikan ke anggota'}
                  </button>
                </div>
              </form>
            </div>
          ) : (
            <>
          {/* Existing active links */}
          {!loading && existingShares.length > 0 && (
            <div className="space-y-2">
              <h3 className="text-sm font-semibold tracking-tight">Tautan yang dibuat</h3>
              <ul className="space-y-2">
                {existingShares.map((sh) => (
                  <li
                    key={sh.id}
                    className="border-b border-zinc-200 dark:border-zinc-800 py-3 space-y-2 text-xs"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <code className="truncate font-mono text-[var(--accent-text)]">
                        {buildPublicUrl(sh.token)}
                      </code>
                      <div className="flex items-center gap-1 shrink-0">
                        <button
                          type="button"
                          onClick={() => void copyShareUrl(sh)}
                          className="inline-flex items-center gap-1 px-2 py-1 rounded action-primary font-medium"
                        >
                          {copiedId === sh.id ? <Check className="w-3.5 h-3.5" /> : <Copy className="w-3.5 h-3.5" />}
                          Salin
                        </button>
                        <button type="button" onClick={() => setEditTarget(sh)} title="Edit tautan"
                          aria-label={`Edit tautan untuk ${sh.nodeName}`}
                          className="inline-grid size-10 place-items-center rounded-md text-[var(--muted)] hover:bg-[var(--bg-subtle)] hover:text-[var(--ink)]">
                          <Pencil aria-hidden className="size-4" />
                        </button>
                        <button
                          type="button"
                          onClick={() => setRevokeTarget({ kind: 'public', share: sh })}
                          aria-label="Cabut tautan"
                          title="Cabut tautan"
                          className="inline-grid size-10 place-items-center rounded-md text-[var(--muted)] hover:bg-[var(--danger-bg)] hover:text-[var(--danger)]"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </div>
                    <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-[var(--muted)]">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="inline-flex items-center gap-1 font-medium">
                          {sh.permission === 'ALLOW_DOWNLOAD' ? (
                            <><Globe className="size-3 text-[var(--success)]" /> Boleh unduh</>
                          ) : (
                            <><Eye className="size-3 text-[var(--warning)]" /> Hanya lihat</>
                          )}
                        </span>
                        {!sh.isActive && <span>Nonaktif</span>}
                        {sh.hasPassword && (
                          <span className="inline-flex items-center gap-1 text-amber-600 dark:text-amber-400">
                            <Lock className="w-3 h-3" /> Kata sandi
                          </span>
                        )}
                        <span>Dibuka {sh.accessCount}x</span>
                        <span>Unduhan {sh.downloadCount}/{sh.maxDownloads > 0 ? sh.maxDownloads : '∞'}</span>
                      </div>
                      <span>
                        {sh.expiresAt ? `Berlaku s.d. ${formatDateTime(sh.expiresAt)}` : 'Permanen'}
                      </span>
                    </div>
                  </li>
                ))}
              </ul>
            </div>
          )}

          {/* New Share Form */}
          <form onSubmit={(e) => void handleCreate(e)} className="space-y-4">
            <h3 className="text-sm font-semibold tracking-tight">Tautan baru</h3>

            <div className="grid grid-cols-2 gap-2.5">
              <button
                type="button"
                aria-pressed={permission === 'ALLOW_DOWNLOAD'}
                onClick={() => setPermission('ALLOW_DOWNLOAD')}
                className={`p-3 rounded-lg border text-left transition ${
                  permission === 'ALLOW_DOWNLOAD'
                    ? 'border-[var(--accent)] bg-[var(--accent-wash)]'
                    : 'border-zinc-200 dark:border-zinc-800 hover:bg-zinc-50 dark:hover:bg-zinc-800/50'
                }`}
              >
                <div className="text-xs font-semibold">Izinkan unduh</div>
                <div className="text-[11px] text-[var(--muted)] mt-0.5">Pengunjung bisa pratinjau & unduh file/ZIP</div>
              </button>
              <button
                type="button"
                aria-pressed={permission === 'VIEW_ONLY'}
                onClick={() => setPermission('VIEW_ONLY')}
                className={`p-3 rounded-lg border text-left transition ${
                  permission === 'VIEW_ONLY'
                    ? 'border-[var(--accent)] bg-[var(--accent-wash)]'
                    : 'border-zinc-200 dark:border-zinc-800 hover:bg-zinc-50 dark:hover:bg-zinc-800/50'
                }`}
              >
                <div className="text-xs font-semibold">Hanya lihat</div>
                <div className="text-[11px] text-[var(--muted)] mt-0.5">Bisa stream/baca di browser, tombol unduh dikunci</div>
              </button>
            </div>

            <div>
              <label htmlFor="share-password" className="block text-xs font-medium mb-1">
                Kata sandi <span className="text-[var(--muted)] font-normal">(opsional, min. 8 karakter)</span>
              </label>
              <div className="flex items-center gap-2">
                <input
                  id="share-password"
                  aria-describedby="share-password-hint"
                  type={showPassword ? 'text' : 'password'}
                  autoComplete="new-password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  minLength={8}
                  placeholder="Kosongkan jika tanpa kata sandi"
                  className="min-h-10 w-full rounded-lg border border-[var(--rule)] bg-[var(--paper)] px-3 py-2 text-sm"
                />
                <button type="button" onClick={() => setShowPassword(!showPassword)}
                  aria-label={showPassword ? 'Sembunyikan kata sandi' : 'Tampilkan kata sandi'}
                  className="inline-grid size-10 shrink-0 place-items-center rounded-lg border border-[var(--rule)] hover:bg-[var(--bg-subtle)]">
                  {showPassword ? <EyeOff aria-hidden className="size-4" /> : <Eye aria-hidden className="size-4" />}
                </button>
              </div>
              <p id="share-password-hint" className="mt-1.5 text-xs text-[var(--muted)]">
                Jika memakai kata sandi, catat sebelum membuat tautan.
              </p>
            </div>

            <div>
              <label htmlFor="share-expiry" className="block text-xs font-medium mb-1">
                Masa berlaku tautan
              </label>
              <select
                id="share-expiry"
                value={expiryPreset}
                onChange={(e) => setExpiryPreset(e.target.value as typeof expiryPreset)}
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
              >
                <option value="never">Tanpa batas waktu</option>
                <option value="1d">24 jam</option>
                <option value="7d">7 hari</option>
                <option value="30d">30 hari</option>
                <option value="custom">Pilih tanggal sendiri…</option>
              </select>

              {expiryPreset === 'custom' && (
                <input
                  type="datetime-local"
                  required
                  value={customExpiry}
                  onChange={(e) => setCustomExpiry(e.target.value)}
                  className="mt-2 w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
                />
              )}
            </div>

            <div>
              <label htmlFor="share-max-downloads" className="block text-xs font-medium mb-1">
                Batas maksimal unduhan <span className="text-[var(--muted)] font-normal">(0 = tanpa batas)</span>
              </label>
              <input
                id="share-max-downloads"
                type="number"
                min="0"
                value={maxDownloads}
                onChange={(e) => setMaxDownloads(e.target.value)}
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
              />
            </div>

            <div className="flex justify-end gap-2 pt-2">
              <button
                type="button"
                disabled={submitting || submittingInternal}
                onClick={onClose}
                className="px-4 py-2 rounded-lg border border-zinc-200 dark:border-zinc-800 text-sm font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800"
              >
                Tutup
              </button>
              <button
                type="submit"
                disabled={submitting}
                className="px-4 py-2 rounded-lg action-primary disabled:opacity-50 text-sm font-medium"
              >
                {submitting ? 'Membuat…' : 'Buat & salin tautan'}
              </button>
            </div>
          </form>
            </>
          )}
        </div>
      </div>
      {editTarget && <EditShareDialog key={editTarget.id} share={editTarget} onClose={() => setEditTarget(null)} onSaved={onShareSaved} />}
      {revokeTarget && <RevokeShareDialog target={revokeTarget} onCancel={() => setRevokeTarget(null)} onRevoked={() => {
        setRevokeTarget(null);
        notify('success', 'Akses berbagi dicabut.');
        void loadShares();
        onChanged();
      }} />}
    </DriveDialog>
  );
}
