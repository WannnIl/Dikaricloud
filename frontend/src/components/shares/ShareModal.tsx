import { useLanguage } from '../../i18n';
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
  const { t } = useLanguage();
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
      setLoadError(err instanceof ApiRequestError ? err.message : t('Gagal memuat izin berbagi.', "Could not load sharing permissions."));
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
      notify('success', t('Akses berbagi internal berhasil disimpan', "Saved internal sharing access"));
      showToast('success', t(`"${node.name}" dibagikan ke ${isFamilyWide ? 'semua anggota keluarga' : '@' + recipient!.username}`, `Shared "${node.name}" with ${isFamilyWide ? 'all family members' : '@' + recipient!.username}`));
      await loadShares();
      onChanged();
    } catch (err) {
      notify('error', err instanceof ApiRequestError ? err.message : t('Gagal membagikan ke anggota', "Could not share with the family member"));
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
          ? t('Tautan publik berhasil dibuat dan disalin', "Created and copied public link")
          : t('Tautan publik disalin', "Copied public link"),
      );
      showToast(
        'success',
        isNewlyCreated
          ? t(`Tautan publik "${node.name}" dibuat & disalin`, `Created and copied public link for "${node.name}"`)
          : t(`Tautan publik "${node.name}" disalin`, `Copied public link for "${node.name}"`),
      );
      setTimeout(() => setCopiedId((prev) => (prev === share.id ? null : prev)), 2000);
    } else if (isNewlyCreated) {
      notify('success', t('Tautan dibuat. Salin alamatnya dari daftar tautan.', "Link created. Copy its address from the link list."));
      showToast('info', t(`Tautan publik "${node.name}" dibuat`, `Created public link for "${node.name}"`));
    } else {
      notify('error', t('Gagal menyalin tautan', "Could not copy the link"));
      showToast('error', t('Gagal menyalin tautan', "Could not copy the link"));
    }
  };

  const handleCreate = async (e: FormEvent) => {
    e.preventDefault();
    const trimmedPwd = password.trim();
    if (trimmedPwd.length > 0 && trimmedPwd.length < 8) {
      notify('error', t('Kata sandi tautan minimal 8 karakter', "The link password must be at least 8 characters."));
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
        notify('error', t('Tanggal kedaluwarsa tidak valid atau sudah lewat', "The expiration date is invalid or in the past."));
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
      notify('error', err instanceof ApiRequestError ? err.message : t('Gagal membuat tautan berbagi', "Could not create the sharing link"));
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
    notify('success', t('Perubahan tautan disimpan.', "Link changes saved."));
    onChanged();
  };

  return (
    <DriveDialog titleId="share-form-title" width="max-w-lg" busy={submitting || submittingInternal || Boolean(revokeTarget || editTarget)} onCancel={onClose}>
      <div className="flex max-h-[calc(100dvh-2rem)] min-h-0 flex-col">
        <div className="flex items-center justify-between px-5 py-3.5 border-b border-[var(--rule)]">
          <div className="flex items-center gap-2.5 min-w-0">
            <Link2 className="w-5 h-5 text-[var(--accent)] shrink-0" />
            <div className="min-w-0">
              <h2 id="share-form-title" className="text-base font-semibold tracking-tight">{t("Bagikan", "Share")}</h2>
              <p title={node.name} className="truncate text-sm text-[var(--muted)]">{node.name}</p>
            </div>
          </div>
          <button
            type="button"
            disabled={submitting || submittingInternal}
            onClick={onClose}
            aria-label={t("Tutup dialog", "Close dialog")}
            className="rail-icon disabled:opacity-50"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="min-h-0 px-5 pb-5 space-y-5 overflow-y-auto">
          {loading && <p role="status" className="pt-3 text-xs text-[var(--muted)]">{t("Memuat izin berbagi…", "Loading sharing permissions…")}</p>}
          {loadError && <div role="alert" className="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-lg bg-rose-50 p-3 text-sm text-rose-800 dark:bg-rose-950 dark:text-rose-200">
            {loadError}<button type="button" onClick={() => void loadShares()} className="font-semibold underline">{t("Coba lagi", "Try again")}</button>
          </div>}
          {/* Tab Switcher: Internal Family Share vs Public Link */}
          <div role="group" aria-label={t("Cara berbagi", "Sharing method")} className="mt-3 grid grid-cols-2 gap-1 rounded-lg border border-[var(--rule)] bg-[var(--paper)] p-1 text-sm font-medium">
            <button
              type="button"
              aria-pressed={shareTab === 'internal'}
              onClick={() => { setNotice(null); setShareTab('internal'); }}
              className={`inline-flex items-center justify-center gap-1.5 min-h-11 rounded-md border px-1 transition-colors ${
                shareTab === 'internal'
                  ? 'border-[var(--accent-border)] bg-[var(--accent-wash)] text-[var(--accent-text)]'
                  : 'border-transparent text-[var(--muted)] hover:text-[var(--ink)]'
              }`}
            >
              <Users className="w-3.5 h-3.5" />{t(" Anggota keluarga", " Family members")}
            </button>
            <button
              type="button"
              aria-pressed={shareTab === 'public'}
              onClick={() => { setNotice(null); setShareTab('public'); }}
              className={`inline-flex items-center justify-center gap-1.5 min-h-11 rounded-md border px-1 transition-colors ${
                shareTab === 'public'
                  ? 'border-[var(--accent-border)] bg-[var(--accent-wash)] text-[var(--accent-text)]'
                  : 'border-transparent text-[var(--muted)] hover:text-[var(--ink)]'
              }`}
            >
              <Globe className="w-3.5 h-3.5" />{t(" Tautan publik", " Public links")}
            </button>
          </div>

          {notice && <p role={notice.kind === 'error' ? 'alert' : 'status'} className={`rounded-md px-3 py-2 text-sm ${notice.kind === 'error' ? 'bg-rose-50 text-rose-800 dark:bg-rose-950 dark:text-rose-200' : 'bg-[var(--accent-wash)] text-[var(--accent-text)]'}`}>{notice.text}</p>}
          {shareTab === 'internal' ? (
            <div className="space-y-4">
              {!loading && internalShares.length > 0 && (
                <div className="space-y-2">
                  <h3 className="text-sm font-semibold tracking-tight">
                    {t("Penerima akses", "Recipients")}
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
                              ? t('Semua anggota keluarga', "All family members")
                              : `${is.recipientDisplayName || is.recipientUsername} (@${is.recipientUsername})`}
                          </div>
                          <div className="text-[11px] text-zinc-500 flex items-center gap-1 mt-0.5">
                            {is.permission === 'EDITOR' ? (
                              <>
                                <Pencil className="w-3 h-3 text-emerald-500" /> Editor
                              </>
                            ) : (
                              <>
                                <Eye className="w-3 h-3 text-sky-500" />{t(" Lihat dan unduh", " View and download")}
                              </>
                            )}
                          </div>
                        </div>
                        <button
                          type="button"
                          onClick={() => setRevokeTarget({ kind: 'internal', share: is })}
                          aria-label={t("Cabut akses anggota", "Revoke member access")}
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
                    {t("Pilih anggota keluarga", "Select a family member")}
                  </label>
                  <select
                    id="internal-recipient"
                    required
                    disabled={loading || Boolean(loadError) || submittingInternal}
                    value={targetRecipient}
                    onChange={(e) => setTargetRecipient(e.target.value)}
                    className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
                  >
                    <option value="" disabled>{t("Pilih penerima…", "Choose a recipient…")}</option>
                    <option value="__FAMILY__">{t("Semua anggota keluarga", "All family members")}</option>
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
                    <div className="text-xs font-semibold">{t("Lihat dan unduh", "View and download")}</div>
                    <div className="text-[11px] text-[var(--muted)] mt-0.5">{t("Buka dan unduh file.", "Open and download files.")}</div>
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
                    <div className="text-[11px] text-[var(--muted)] mt-0.5">{t("Unggah file dan edit catatan.", "Upload files and edit notes.")}</div>
                  </button>
                </div>

                <div className="flex justify-end gap-2 pt-2">
                  <button
                    type="button"
                    disabled={submitting || submittingInternal}
                    onClick={onClose}
                    className="px-4 py-2 rounded-lg border border-zinc-200 dark:border-zinc-800 text-sm font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800"
                  >
                    {t("Tutup", "Close")}
                  </button>
                  <button
                    type="submit"
                    disabled={submittingInternal || loading || Boolean(loadError) || !targetRecipient}
                    className="px-4 py-2 rounded-lg action-primary disabled:opacity-50 text-sm font-medium"
                  >
                    {submittingInternal ? t('Menyimpan…', "Saving…") : t('Bagikan ke anggota', "Share with family member")}
                  </button>
                </div>
              </form>
            </div>
          ) : (
            <>
          {/* Existing active links */}
          {!loading && existingShares.length > 0 && (
            <div className="space-y-2">
              <h3 className="text-sm font-semibold tracking-tight">{t("Tautan yang dibuat", "Created links")}</h3>
              <ul className="space-y-2">
                {existingShares.map((sh) => (
                  <li
                    key={sh.id}
                    className="share-link-card space-y-3 rounded-xl border border-[var(--rule)] px-3 py-3 text-xs"
                  >
                    <code className="block truncate font-mono text-[var(--accent-text)]" title={buildPublicUrl(sh.token)}>
                      {buildPublicUrl(sh.token)}
                    </code>
                    <dl className="share-summary mb-3">
                      <div><dt>{t('Izin', 'Access')}</dt><dd>{sh.permission === 'ALLOW_DOWNLOAD'
                        ? t('Lihat dan unduh', 'View and download') : t('Hanya lihat', 'View only')}</dd></div>
                      <div><dt>{t('Kata sandi', 'Password')}</dt><dd>{sh.hasPassword
                        ? <><Lock aria-hidden className="size-3" />{t('Dilindungi', 'Protected')}</>
                        : t('Tanpa kata sandi', 'No password')}</dd></div>
                      <div><dt>{t('Masa berlaku', 'Expires')}</dt><dd>{sh.expiresAt ? formatDateTime(sh.expiresAt) : t('Tanpa batas waktu', 'No expiry')}</dd></div>
                      <div><dt>{t('Unduhan', 'Downloads')}</dt><dd>
                        {sh.permission === 'VIEW_ONLY' ? t('Dinonaktifkan', 'Disabled')
                          : sh.maxDownloads > 0 ? `${sh.downloadCount} / ${sh.maxDownloads}`
                            : t(`${sh.downloadCount} · Tanpa batas`, `${sh.downloadCount} · Unlimited`)}
                      </dd></div>
                    </dl>
                    <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--rule)] pt-2">
                      <div className="text-xs text-[var(--text-secondary)]">
                        {(!sh.isActive || sh.isExpired) && <p className="font-medium text-[var(--danger)]">
                          {sh.isActive ? t('Kedaluwarsa', 'Expired') : t('Nonaktif', 'Inactive')}
                        </p>}
                        <p>{t(`Dibuka ${sh.accessCount} kali`, `Opened ${sh.accessCount} times`)}</p>
                      </div>
                      <div className="flex items-center gap-1 shrink-0">
                        <button
                          type="button"
                          onClick={() => void copyShareUrl(sh)}
                          className="action-primary inline-flex min-h-11 items-center gap-1.5 rounded-lg px-3 font-semibold"
                        >
                          {copiedId === sh.id ? <Check className="w-3.5 h-3.5" /> : <Copy className="w-3.5 h-3.5" />}
                          {copiedId === sh.id ? t("Disalin", "Copied") : t("Salin tautan", "Copy link")}
                        </button>
                        <button type="button" onClick={() => setEditTarget(sh)} title={t("Edit tautan", "Edit link")}
                          aria-label={t(`Edit tautan untuk ${sh.nodeName}`, `Edit link for ${sh.nodeName}`)}
                          className="inline-grid size-10 place-items-center rounded-md text-[var(--muted)] hover:bg-[var(--bg-subtle)] hover:text-[var(--ink)]">
                          <Pencil aria-hidden className="size-4" />
                        </button>
                        <button
                          type="button"
                          onClick={() => setRevokeTarget({ kind: 'public', share: sh })}
                          aria-label={t("Cabut tautan", "Revoke link")}
                          title={t("Cabut tautan", "Revoke link")}
                          className="inline-grid size-10 place-items-center rounded-md text-[var(--muted)] hover:bg-[var(--danger-bg)] hover:text-[var(--danger)]"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </div>
                  </li>
                ))}
              </ul>
            </div>
          )}

          {/* New Share Form */}
          <form onSubmit={(e) => void handleCreate(e)} className="space-y-4">
            <h3 className="text-sm font-semibold tracking-tight">{t("Tautan baru", "New link")}</h3>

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
                <div className="text-xs font-semibold">{t("Izinkan unduh", "Allow downloads")}</div>
                <div className="text-[11px] text-[var(--muted)] mt-0.5">{t("Pengunjung bisa pratinjau & unduh file/ZIP", "Visitors can preview and download files or ZIP archives")}</div>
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
                <div className="text-xs font-semibold">{t("Hanya lihat", "View only")}</div>
                <div className="text-[11px] text-[var(--muted)] mt-0.5">{t("Bisa stream/baca di browser, tombol unduh dikunci", "Visitors can stream or read in the browser. Downloads are disabled.")}</div>
              </button>
            </div>

            <div>
              <label htmlFor="share-password" className="block text-xs font-medium mb-1">
                {t("Kata sandi ", "Password ")}<span className="text-[var(--muted)] font-normal">{t("(opsional, min. 8 karakter)", "(optional, at least 8 characters)")}</span>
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
                  placeholder={t("Kosongkan jika tanpa kata sandi", "Leave blank for no password")}
                  className="min-h-10 w-full rounded-lg border border-[var(--rule)] bg-[var(--paper)] px-3 py-2 text-sm"
                />
                <button type="button" onClick={() => setShowPassword(!showPassword)}
                  aria-label={showPassword ? t('Sembunyikan kata sandi', "Hide password") : t('Tampilkan kata sandi', "Show password")}
                  className="inline-grid size-10 shrink-0 place-items-center rounded-lg border border-[var(--rule)] hover:bg-[var(--bg-subtle)]">
                  {showPassword ? <EyeOff aria-hidden className="size-4" /> : <Eye aria-hidden className="size-4" />}
                </button>
              </div>
              <p id="share-password-hint" className="mt-1.5 text-xs text-[var(--muted)]">
                {t("Jika memakai kata sandi, catat sebelum membuat tautan.", "Save a copy of the password before creating the link.")}
              </p>
            </div>

            <div>
              <label htmlFor="share-expiry" className="block text-xs font-medium mb-1">
                {t("Masa berlaku tautan", "Link expires")}
              </label>
              <select
                id="share-expiry"
                value={expiryPreset}
                onChange={(e) => setExpiryPreset(e.target.value as typeof expiryPreset)}
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
              >
                <option value="never">{t("Tanpa batas waktu", "No expiry")}</option>
                <option value="1d">{t("24 jam", "24 hours")}</option>
                <option value="7d">{t("7 hari", "7 days")}</option>
                <option value="30d">{t("30 hari", "30 days")}</option>
                <option value="custom">{t("Pilih tanggal sendiri…", "Choose a custom date…")}</option>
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
                {t("Batas maksimal unduhan ", "Maximum downloads ")}<span className="text-[var(--muted)] font-normal">{t("(0 = tanpa batas)", "(0 = unlimited)")}</span>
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
                {t("Tutup", "Close")}
              </button>
              <button
                type="submit"
                disabled={submitting}
                className="px-4 py-2 rounded-lg action-primary disabled:opacity-50 text-sm font-medium"
              >
                {submitting ? t('Membuat…', "Creating…") : t('Buat & salin tautan', "Create and copy link")}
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
        notify('success', t('Akses berbagi dicabut.', "Sharing access revoked."));
        void loadShares();
        onChanged();
      }} />}
    </DriveDialog>
  );
}
