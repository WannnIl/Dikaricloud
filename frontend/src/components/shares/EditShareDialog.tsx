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
      setError('Masukkan batas unduhan berupa bilangan bulat 0 atau lebih.');
      return;
    }
    const expiryChanged = expiry !== localDateTime(share.expiresAt);
    const expiresAt = expiryChanged && expiry ? new Date(expiry) : null;
    if (expiresAt && (!Number.isFinite(expiresAt.getTime()) || expiresAt <= new Date())) {
      setError('Pilih waktu kedaluwarsa setelah waktu sekarang.');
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
      setError(err instanceof ApiRequestError ? err.message : 'Perubahan tautan gagal disimpan. Coba lagi.');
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
        <h2 id={titleId} className="text-base font-semibold">Edit tautan publik</h2>
        <p className="mt-1 break-all text-sm text-[var(--muted)]">{share.nodeName}</p>
      </header>
      <form onSubmit={submit}>
        <fieldset disabled={busy} className="space-y-4 p-5">
          <div className="grid gap-4 sm:grid-cols-2">
            <label className="grid gap-1.5 text-sm font-medium">
              Izin pengunjung
              <select className={field} value={permission} onChange={e => setPermission(e.target.value as SharePermission)}>
                <option value="ALLOW_DOWNLOAD">Lihat dan unduh</option>
                <option value="VIEW_ONLY">Hanya lihat</option>
              </select>
            </label>
            <label className="grid gap-1.5 text-sm font-medium">
              Batas transfer
              <input className={field} type="number" min={0} step={1} required value={limit} onChange={e => setLimit(e.target.value)} />
              <span className="text-xs font-normal text-[var(--muted)]">0 untuk tanpa batas. Terpakai {share.downloadCount}.</span>
            </label>
          </div>
          <label className="grid gap-1.5 text-sm font-medium">
            Kedaluwarsa
            <input className={field} type="datetime-local" value={expiry} onChange={e => setExpiry(e.target.value)} />
            <span className="text-xs font-normal text-[var(--muted)]">Waktu setempat. Kosongkan untuk tanpa batas waktu.</span>
          </label>
          <label className="flex min-h-10 items-center gap-2 text-sm font-medium">
            <input type="checkbox" checked={active} onChange={e => setActive(e.target.checked)} />
            Tautan aktif
          </label>

          <div className="space-y-2 border-t border-[var(--rule)] pt-4">
            {!removePassword && (
              <div className="space-y-1.5">
                <div className="flex items-end gap-2">
                  <label className="grid min-w-0 flex-1 gap-1.5 text-sm font-medium">
                    {share.hasPassword ? 'Kata sandi baru' : 'Tambah kata sandi'}
                    <input className={field} type={showNewPassword ? 'text' : 'password'} autoComplete="new-password" minLength={8}
                      aria-describedby={passwordHintId} value={password} onChange={e => setPassword(e.target.value)} placeholder="Minimal 8 karakter" />
                  </label>
                  <button type="button" className={secondary} aria-label={showNewPassword ? 'Sembunyikan kata sandi baru' : 'Tampilkan kata sandi baru'}
                    onClick={() => setShowNewPassword(!showNewPassword)}>
                    {showNewPassword ? <EyeOff aria-hidden className="size-4" /> : <Eye aria-hidden className="size-4" />}
                  </button>
                </div>
                <p id={passwordHintId} className="text-xs text-[var(--muted)]">Catat kata sandi baru sebelum menyimpan perubahan.</p>
              </div>
            )}
            {share.hasPassword && (
              <label className="flex min-h-10 items-center gap-2 text-sm">
                <input type="checkbox" checked={removePassword} onChange={e => {
                  setRemovePassword(e.target.checked);
                  setShowNewPassword(false);
                }} />
                Hapus kata sandi
              </label>
            )}
          </div>
          {error && <p role="alert" className="text-sm text-[var(--danger)]">{error}</p>}
        </fieldset>
        <footer className="flex flex-wrap justify-end gap-2 border-t border-[var(--rule)] px-5 py-4">
          <button type="button" className={secondary} onClick={onClose} disabled={busy}>Batal</button>
          <button type="submit" className="action-primary min-h-10 rounded-lg px-4 text-sm font-semibold disabled:opacity-50" disabled={busy || !dirty}>
            {busy ? 'Menyimpan…' : 'Simpan perubahan'}
          </button>
        </footer>
      </form>
      {confirmRemoval && <ConfirmDialog danger title="Hapus kata sandi tautan?"
        description="Siapa pun yang memiliki tautan ini dapat membukanya selama masih berlaku."
        confirmLabel="Hapus kata sandi dan simpan" onCancel={() => setConfirmRemoval(false)} onConfirm={() => void save()} />}
    </DriveDialog>
  );
}
