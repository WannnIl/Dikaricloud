import { useLanguage } from '../../i18n';
import { useId, useState, type FormEvent } from 'react';
import { Eye, EyeOff } from 'lucide-react';
import { ApiRequestError, sharesApi } from '../../api/client';
import type { SharePermission, ShareRecord } from '../../types/api';
import { ConfirmDialog } from '../ConfirmDialog';
import { DriveDialog } from '../drive/DriveDialog';

const field = 'min-h-10 w-full rounded-lg border border-[var(--rule)] bg-[var(--paper)] px-3 py-2 text-sm';
const secondary = 'min-h-10 rounded-lg border border-[var(--rule)] px-3 text-sm font-medium hover:bg-[var(--bg-subtle)] disabled:opacity-50';

function localDateTime(value: string | null) {
  if (!value) return '';
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) return '';
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}

export function EditShareDialog({ share, onClose, onSaved }: {
  share: ShareRecord;
  onClose: () => void;
  onSaved: (share: ShareRecord) => void;
}) {
  const { t } = useLanguage();
  const titleId = useId();
  const passwordHintId = useId();
  const [permission, setPermission] = useState(share.permission);
  const [expiry, setExpiry] = useState(localDateTime(share.expiresAt));
  const [limit, setLimit] = useState(String(share.maxDownloads));
  const [active, setActive] = useState(share.isActive);
  const [password, setPassword] = useState('');
  const [showNewPassword, setShowNewPassword] = useState(false);
  const [removePassword, setRemovePassword] = useState(false);
  const [confirmRemoval, setConfirmRemoval] = useState(false);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const save = async () => {
    const maxDownloads = Number(limit);
    if (!Number.isSafeInteger(maxDownloads) || maxDownloads < 0) {
      setError(t('Masukkan batas unduhan berupa bilangan bulat 0 atau lebih.', "Enter a download limit of zero or a positive whole number."));
      return;
    }
    const expiryChanged = expiry !== localDateTime(share.expiresAt);
    const expiresAt = expiryChanged && expiry ? new Date(expiry) : null;
    if (expiresAt && (!Number.isFinite(expiresAt.getTime()) || expiresAt <= new Date())) {
      setError(t('Pilih waktu kedaluwarsa setelah waktu sekarang.', "Select an expiration time in the future."));
      return;
    }
    setConfirmRemoval(false);
    setError('');
    setBusy(true);
    try {
      const updated = await sharesApi.update(share.id, {
        ...(permission !== share.permission && { permission }),
        ...(expiresAt && { expiresAt: expiresAt.toISOString() }),
        ...(expiryChanged && !expiry && { clearExpiry: true }),
        ...(maxDownloads !== share.maxDownloads && { maxDownloads }),
        ...(active !== share.isActive && { isActive: active }),
        ...(removePassword ? { clearPassword: true } : password.trim() ? { password } : {}),
      });
      onSaved(updated);
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : t('Perubahan tautan gagal disimpan. Coba lagi.', "Could not save link changes. Try again."));
      setBusy(false);
    }
  };

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    if (removePassword && active) setConfirmRemoval(true);
    else void save();
  };

  const dirty = permission !== share.permission || expiry !== localDateTime(share.expiresAt) ||
    limit !== String(share.maxDownloads) || active !== share.isActive || password.trim() !== '' || removePassword;

  return (
    <DriveDialog titleId={titleId} width="max-w-lg" busy={busy || confirmRemoval} onCancel={onClose}>
      <header className="border-b border-[var(--rule)] px-5 py-4">
        <h2 id={titleId} className="text-base font-semibold">{t("Edit tautan publik", "Edit public link")}</h2>
        <p className="mt-1 break-all text-sm text-[var(--muted)]">{share.nodeName}</p>
      </header>
      <form onSubmit={submit}>
        <fieldset disabled={busy} className="space-y-4 p-5">
          <div className="grid gap-4 sm:grid-cols-2">
            <label className="grid gap-1.5 text-sm font-medium">
              {t("Izin pengunjung", "Visitor permissions")}
              <select className={field} value={permission} onChange={e => setPermission(e.target.value as SharePermission)}>
                <option value="ALLOW_DOWNLOAD">{t("Lihat dan unduh", "View and download")}</option>
                <option value="VIEW_ONLY">{t("Hanya lihat", "View only")}</option>
              </select>
            </label>
            <label className="grid gap-1.5 text-sm font-medium">
              {t("Batas transfer", "Transfer limit")}
              <input className={field} type="number" min={0} step={1} required value={limit} onChange={e => setLimit(e.target.value)} />
              <span className="text-xs font-normal text-[var(--muted)]">{t("0 untuk tanpa batas. Terpakai ", "0 for unlimited. Used ")}{share.downloadCount}.</span>
            </label>
          </div>
          <label className="grid gap-1.5 text-sm font-medium">
            {t("Kedaluwarsa", "Expired")}
            <input className={field} type="datetime-local" value={expiry} onChange={e => setExpiry(e.target.value)} />
            <span className="text-xs font-normal text-[var(--muted)]">{t("Waktu setempat. Kosongkan untuk tanpa batas waktu.", "Local time. Leave blank for no expiry.")}</span>
          </label>
          <label className="flex min-h-10 items-center gap-2 text-sm font-medium">
            <input type="checkbox" checked={active} onChange={e => setActive(e.target.checked)} />
            {t("Tautan aktif", "Link active")}
          </label>

          <div className="space-y-2 border-t border-[var(--rule)] pt-4">
            {!removePassword && (
              <div className="space-y-1.5">
                <div className="flex items-end gap-2">
                  <label className="grid min-w-0 flex-1 gap-1.5 text-sm font-medium">
                    {share.hasPassword ? t('Kata sandi baru', "New password") : t('Tambah kata sandi', "Add password")}
                    <input className={field} type={showNewPassword ? 'text' : 'password'} autoComplete="new-password" minLength={8}
                      aria-describedby={passwordHintId} value={password} onChange={e => setPassword(e.target.value)} placeholder={t("Minimal 8 karakter", "At least 8 characters")} />
                  </label>
                  <button type="button" className={secondary} aria-label={showNewPassword ? t('Sembunyikan kata sandi baru', "Hide new password") : t('Tampilkan kata sandi baru', "Show new password")}
                    onClick={() => setShowNewPassword(!showNewPassword)}>
                    {showNewPassword ? <EyeOff aria-hidden className="size-4" /> : <Eye aria-hidden className="size-4" />}
                  </button>
                </div>
                <p id={passwordHintId} className="text-xs text-[var(--muted)]">{t("Catat kata sandi baru sebelum menyimpan perubahan.", "Save a copy of the new password before applying changes.")}</p>
              </div>
            )}
            {share.hasPassword && (
              <label className="flex min-h-10 items-center gap-2 text-sm">
                <input type="checkbox" checked={removePassword} onChange={e => {
                  setRemovePassword(e.target.checked);
                  setShowNewPassword(false);
                }} />
                {t("Hapus kata sandi", "Remove password")}
              </label>
            )}
          </div>
          {error && <p role="alert" className="text-sm text-[var(--danger)]">{error}</p>}
        </fieldset>
        <footer className="flex flex-wrap justify-end gap-2 border-t border-[var(--rule)] px-5 py-4">
          <button type="button" className={secondary} onClick={onClose} disabled={busy}>{t("Batal", "Cancel")}</button>
          <button type="submit" className="action-primary min-h-10 rounded-lg px-4 text-sm font-semibold disabled:opacity-50" disabled={busy || !dirty}>
            {busy ? t('Menyimpan…', "Saving…") : t('Simpan perubahan', "Save changes")}
          </button>
        </footer>
      </form>
      {confirmRemoval && <ConfirmDialog danger title={t("Hapus kata sandi tautan?", "Remove link password?")}
        description={t("Siapa pun yang memiliki tautan ini dapat membukanya selama masih berlaku.", "Anyone with the link can open it while it remains valid.")}
        confirmLabel={t("Hapus kata sandi dan simpan", "Remove password and save")} onCancel={() => setConfirmRemoval(false)} onConfirm={() => void save()} />}
    </DriveDialog>
  );
}
