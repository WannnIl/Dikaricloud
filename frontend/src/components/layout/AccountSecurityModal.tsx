import { useEffect, useLayoutEffect, useRef, useState, type FormEvent } from 'react';
import { Check, Copy, KeyRound, Laptop, ShieldCheck, Smartphone, Trash2, X } from 'lucide-react';
import { ApiRequestError, authApi } from '../../api/client';
import { useAuth } from '../../contexts/AuthContext';
import { useToast } from '../../contexts/ToastContext';
import { PCSyncSetup } from './PCSyncSetup';
import { ConfirmDialog } from '../ConfirmDialog';
import type { SessionInfo } from '../../types/api';
import { formatDateTime } from '../../utils/format';
import { copyToClipboard } from '../../utils/clipboard';

interface AccountSecurityModalProps {
  onClose: () => void;
}

export function AccountSecurityModal({ onClose }: AccountSecurityModalProps) {
  const { user, refreshUser } = useAuth();
  const { showToast } = useToast();
  const dialogRef = useRef<HTMLDialogElement>(null);
  const sessionRequest = useRef(0);
  const [feedback, setFeedback] = useState<{ message: string; error: boolean } | null>(null);
  const notify = (error: boolean, message: string) => setFeedback({ error, message });
  const [sessions, setSessions] = useState<SessionInfo[]>([]);
  const [loadingSessions, setLoadingSessions] = useState(false);
  const [sessionError, setSessionError] = useState('');
  const [revokeTarget, setRevokeTarget] = useState<SessionInfo | null>(null);
  const [revoking, setRevoking] = useState(false);
  const [revokeError, setRevokeError] = useState('');

  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [revokeOthers, setRevokeOthers] = useState(true);
  const [savingPwd, setSavingPwd] = useState(false);

  // 2FA TOTP state
  const [totpSetup, setTotpSetup] = useState<{ secret: string; otpauthUrl: string } | null>(null);
  const [totpVerifyCode, setTotpVerifyCode] = useState('');
  const [totpPassword, setTotpPassword] = useState('');
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null);
  const [disablePwd, setDisablePwd] = useState('');
  const [disableCode, setDisableCode] = useState('');
  const [copiedRecovery, setCopiedRecovery] = useState(false);
  const [savingTotp, setSavingTotp] = useState(false);
  const busy = savingPwd || savingTotp || revoking;

  const loadSessions = async () => {
    const request = ++sessionRequest.current;
    setSessionError('');
    setLoadingSessions(true);
    try {
      const list = await authApi.listSessions();
      if (request === sessionRequest.current) setSessions(list);
    } catch (err) {
      if (request === sessionRequest.current) {
        setSessionError(err instanceof ApiRequestError ? err.message : 'Gagal memuat daftar perangkat.');
      }
    } finally {
      if (request === sessionRequest.current) setLoadingSessions(false);
    }
  };

  useLayoutEffect(() => {
    const dialog = dialogRef.current!;
    dialog.showModal();
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    return () => {
      document.body.style.overflow = previousOverflow;
      dialog.close();
    };
  }, []);

  useEffect(() => { void loadSessions(); }, []);

  const handleStart2FA = async () => {
    setSavingTotp(true);
    setFeedback(null);
    try {
      const res = await authApi.setup2FA();
      setTotpSetup(res);
      setTotpVerifyCode('');
    } catch (err) {
      notify(true, err instanceof ApiRequestError ? err.message : 'Gagal memulai pengaturan 2FA');
    } finally {
      setSavingTotp(false);
    }
  };

  const handleEnable2FA = async (e: FormEvent) => {
    e.preventDefault();
    setSavingTotp(true);
    setFeedback(null);
    try {
      const res = await authApi.enable2FA(totpPassword, totpVerifyCode.trim());
      setRecoveryCodes(res.recoveryCodes);
      setTotpSetup(null);
      setTotpVerifyCode('');
      setTotpPassword('');
      await refreshUser();
      notify(false, 'Autentikasi dua langkah aktif. Simpan kode pemulihan Anda.');
      showToast('success', 'Verifikasi dua langkah (2FA) diaktifkan');
    } catch (err) {
      notify(true, err instanceof ApiRequestError ? err.message : 'Gagal mengaktifkan autentikasi dua langkah.');
    } finally {
      setSavingTotp(false);
    }
  };

  const handleDisable2FA = async (e: FormEvent) => {
    e.preventDefault();
    setSavingTotp(true);
    setFeedback(null);
    try {
      await authApi.disable2FA(disablePwd, disableCode.trim());
      setDisablePwd('');
      setDisableCode('');
      setRecoveryCodes(null);
      await refreshUser();
      await loadSessions();
      notify(false, 'Autentikasi dua langkah dinonaktifkan.');
      showToast('success', 'Verifikasi dua langkah dinonaktifkan');
    } catch (err) {
      notify(true, err instanceof ApiRequestError ? err.message : 'Gagal menonaktifkan 2FA');
    } finally {
      setSavingTotp(false);
    }
  };

  const handlePasswordSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setSavingPwd(true);
    setFeedback(null);
    try {
      await authApi.changePassword(currentPassword, newPassword, revokeOthers);
      notify(false, 'Kata sandi berhasil diperbarui.');
      showToast('success', 'Kata sandi berhasil diperbarui');
      setCurrentPassword('');
      setNewPassword('');
      await loadSessions();
    } catch (err) {
      notify(true, err instanceof ApiRequestError ? err.message : 'Gagal memperbarui kata sandi');
    } finally {
      setSavingPwd(false);
    }
  };

  const handleRevoke = async () => {
    if (!revokeTarget || revoking) return;
    setRevoking(true);
    setRevokeError('');
    try {
      await authApi.revokeSession(revokeTarget.id);
      notify(false, 'Sesi perangkat dicabut.');
      showToast('success', 'Perangkat berhasil dikeluarkan');
      setRevokeTarget(null);
      await loadSessions();
    } catch (err) {
      setRevokeError(err instanceof ApiRequestError ? err.message : 'Gagal mencabut sesi perangkat.');
    } finally {
      setRevoking(false);
    }
  };

  return (
    <dialog
      ref={dialogRef}
      aria-labelledby="account-security-title"
      onCancel={(event) => {
        event.preventDefault();
        if (!busy && !revokeTarget) onClose();
      }}
      className="fixed inset-0 m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-xl rounded-xl border border-[var(--rule)] bg-[var(--surface)] p-0 text-[var(--ink)] shadow-xl backdrop:bg-zinc-950/60"
    >
      <div className="flex max-h-[calc(100dvh-2.25rem)] flex-col">
        <div className="flex shrink-0 items-center justify-between gap-2 px-5 py-3.5 border-b border-[var(--rule)]">
          <div className="flex items-center gap-2">
            <ShieldCheck className="w-5 h-5 text-[var(--accent)]" />
            <h2 id="account-security-title" className="text-base font-semibold">Keamanan akun</h2>
          </div>
          <button
            type="button"
            onClick={onClose}
            disabled={busy}
            aria-label="Tutup dialog"
            className="rail-icon disabled:opacity-50"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        {feedback && <p role={feedback.error ? 'alert' : 'status'} className={`px-4 py-2 text-sm ${feedback.error ? 'bg-rose-50 text-rose-800 dark:bg-rose-950 dark:text-rose-200' : 'bg-[var(--accent-wash)] text-[var(--accent-text)]'}`}>{feedback.message}</p>}
        <fieldset disabled={busy} className="min-h-0 min-w-0 overflow-y-auto overscroll-contain p-4 sm:p-5 space-y-7">
          {/* Change Password */}
          <form onSubmit={(e) => void handlePasswordSubmit(e)} className="space-y-3">
            <h3 className="flex items-center gap-1.5 text-base font-semibold">
              <KeyRound className="size-4 text-[var(--muted)]" /> Ganti kata sandi
            </h3>
            <div className="grid sm:grid-cols-2 gap-3">
              <div>
                <label htmlFor="curr-pwd" className="block text-xs font-medium mb-1">
                  Kata sandi saat ini
                </label>
                <input
                  id="curr-pwd"
                  autoComplete="current-password"
                  type="password"
                  required
                  value={currentPassword}
                  onChange={(e) => setCurrentPassword(e.target.value)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
                />
              </div>
              <div>
                <label htmlFor="new-pwd" className="block text-xs font-medium mb-1">
                  Kata sandi baru (min. 8 karakter)
                </label>
                <input
                  id="new-pwd"
                  autoComplete="new-password"
                  type="password"
                  required
                  minLength={8}
                  value={newPassword}
                  onChange={(e) => setNewPassword(e.target.value)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
                />
              </div>
            </div>
            <label className="flex items-center gap-2 text-xs text-zinc-600 dark:text-zinc-300">
              <input
                type="checkbox"
                checked={revokeOthers}
                onChange={(e) => setRevokeOthers(e.target.checked)}
                className="rounded border-zinc-300"
              />
              Keluarkan perangkat lain setelah kata sandi diganti
            </label>
            <div>
              <button
                type="submit"
                disabled={savingPwd}
                className="px-4 py-2 rounded-lg action-primary disabled:opacity-50 text-xs font-medium"
              >
                {savingPwd ? 'Menyimpan…' : 'Simpan kata sandi'}
              </button>
            </div>
          </form>

          {/* Two-Factor Authentication (2FA TOTP) */}
          <div className="space-y-3 border-t border-[var(--rule)] pt-4">
            <div className="flex items-center justify-between">
              <h3 className="flex items-center gap-1.5 text-base font-semibold">
                <Smartphone className="size-4 text-[var(--muted)]" /> Verifikasi dua langkah
              </h3>
              {user?.totpEnabled ? (
                <span className="px-2 py-0.5 rounded-md border border-[var(--success-border)] bg-[var(--success-bg)] text-[var(--success)] text-[11px] font-medium">
                  Aktif
                </span>
              ) : (
                <span className="px-2 py-0.5 rounded-md border border-[var(--rule)] bg-[var(--bg-subtle)] text-[var(--text-secondary)] text-[11px] font-medium">
                  Belum aktif
                </span>
              )}
            </div>

            {recoveryCodes && (
              <div className="rounded-lg border border-amber-300 dark:border-amber-800 bg-amber-50 dark:bg-amber-950/40 p-3.5 space-y-2.5 text-xs">
                <div className="flex items-center justify-between">
                  <strong className="text-amber-900 dark:text-amber-200">
                    Simpan {recoveryCodes.length} kode pemulihan sekali pakai
                  </strong>
                  <button
                    type="button"
                    onClick={async () => {
                      const ok = await copyToClipboard(recoveryCodes.join('\n'));
                      if (ok) {
                        setCopiedRecovery(true);
                        notify(false, 'Kode pemulihan disalin.');
                        showToast('success', 'Kode pemulihan disalin');
                        setTimeout(() => setCopiedRecovery(false), 1800);
                      } else {
                        notify(true, 'Gagal menyalin kode pemulihan.');
                      }
                    }}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded bg-amber-700 hover:bg-amber-800 text-white text-[11px] font-medium"
                  >
                    {copiedRecovery ? <Check className="w-3 h-3" /> : <Copy className="w-3 h-3" />}
                    Salin semua
                  </button>
                </div>
                <div className="grid grid-cols-2 gap-1.5 font-mono text-[11px]">
                  {recoveryCodes.map((rc) => (
                    <div key={rc} className="px-2 py-1 rounded bg-white dark:bg-zinc-900 border border-amber-200 dark:border-amber-900 text-center">
                      {rc}
                    </div>
                  ))}
                </div>
              </div>
            )}

            {!user?.totpEnabled ? (
              !totpSetup ? (
                <div className="rounded-xl border border-[var(--rule)] bg-[var(--paper)] p-3.5 flex flex-col items-start gap-3">
                  <span className="text-[12.5px] text-[var(--text-secondary)]">
                    Lindungi akun dengan Google Authenticator, Bitwarden, atau Ente Auth.
                  </span>
                  <button
                    type="button"
                    onClick={() => void handleStart2FA()}
                    className="px-4 py-2 rounded-lg action-accent text-xs font-semibold shrink-0"
                  >
                    Aktifkan 2FA
                  </button>
                </div>
              ) : (
                <form onSubmit={(e) => void handleEnable2FA(e)} className="rounded-lg border border-zinc-200 dark:border-zinc-800 p-3.5 space-y-3 text-xs">
                  <div>
                    <div className="font-medium mb-1">1. Tambahkan kunci rahasia ke aplikasi autentikator:</div>
                    <code className="block p-2 rounded border border-[var(--rule)] bg-[var(--paper)] font-mono text-[var(--accent-text)] select-all break-all">
                      {totpSetup.secret}
                    </code>
                    <p className="text-[11px] text-zinc-500 mt-1 break-all">
                      URI: <span className="font-mono">{totpSetup.otpauthUrl}</span>
                    </p>
                  </div>
                  <label className="grid gap-1 text-xs font-medium">
                    Kata sandi saat ini
                    <input type="password" autoComplete="current-password" required value={totpPassword}
                      onChange={(e) => setTotpPassword(e.target.value)}
                      className="rounded-lg border border-[var(--rule)] bg-[var(--paper)] px-3 py-1.5" />
                  </label>
                  <div className="flex flex-col gap-2 sm:flex-row">
                    <input
                      type="text"
                      inputMode="numeric"
                      autoComplete="one-time-code"
                      aria-label="Kode verifikasi enam digit"
                      maxLength={6}
                      pattern="[0-9]{6}"
                      required
                      value={totpVerifyCode}
                      onChange={(e) => setTotpVerifyCode(e.target.value)}
                      placeholder="Masukkan 6 digit kode"
                      className="flex-1 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-1.5 font-mono"
                    />
                    <button
                      type="submit"
                      className="px-3.5 py-1.5 rounded-lg action-accent font-medium"
                    >
                      Verifikasi & aktifkan
                    </button>
                  </div>
                </form>
              )
            ) : (
              <form onSubmit={(e) => void handleDisable2FA(e)} className="flex flex-col gap-2 text-xs sm:flex-row">
                <input
                  type="password"
                  autoComplete="current-password"
                  aria-label="Kata sandi untuk menonaktifkan autentikasi dua langkah"
                  required
                  value={disablePwd}
                  onChange={(e) => setDisablePwd(e.target.value)}
                  placeholder="Kata sandi saat ini"
                  className="flex-1 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-1.5"
                />
                <input
                  type="text"
                  autoComplete="one-time-code"
                  aria-label="Kode 2FA atau pemulihan untuk menonaktifkan autentikasi dua langkah"
                  required
                  value={disableCode}
                  onChange={(e) => setDisableCode(e.target.value)}
                  placeholder="Kode 6 digit / pemulihan"
                  className="sm:w-44 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-1.5 font-mono"
                />
                <button
                  type="submit"
                  className="px-3 py-1.5 rounded-lg border border-rose-300 dark:border-rose-800 text-rose-600 hover:bg-rose-50 dark:hover:bg-rose-950/40 font-medium shrink-0"
                >
                  Nonaktifkan 2FA
                </button>
              </form>
            )}
          </div>

          {user && <PCSyncSetup username={user.username} />}

          {/* Active Sessions */}
          <div className="space-y-2.5 border-t border-zinc-200 dark:border-zinc-800 pt-4">
            <h3 className="flex items-center gap-1.5 text-base font-semibold">
              <Laptop className="size-4 text-[var(--muted)]" /> Perangkat yang masuk
            </h3>
            {loadingSessions ? (
              <p className="text-xs text-zinc-500">Memuat daftar sesi…</p>
            ) : sessionError ? (
              <div className="space-y-1 text-xs">
                <p role="alert" className="text-rose-700 dark:text-rose-300">{sessionError}</p>
                <button type="button" onClick={() => void loadSessions()} className="rounded py-2 font-semibold text-[var(--accent-text)]">Coba lagi</button>
              </div>
            ) : sessions.length === 0 ? (
              <p className="text-xs text-zinc-500">Tidak ada sesi aktif.</p>
            ) : (
              <ul className="space-y-2">
                {sessions.map((s) => (
                  <li
                    key={s.id}
                    className="flex items-center justify-between gap-3 rounded-lg border border-zinc-200 dark:border-zinc-800 p-3 text-xs"
                  >
                    <div className="min-w-0 space-y-0.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="break-all font-mono font-medium">{s.ipAddress || 'IP tidak tersedia'}</span>
                        {s.isCurrent && (
                          <span className="px-1.5 py-0.5 rounded bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 text-[10px] font-semibold">
                            Perangkat ini
                          </span>
                        )}
                      </div>
                      <p className="text-zinc-500 truncate">{s.userAgent || 'Browser'}</p>
                      <p className="text-[11px] text-[var(--muted)]">Masuk: {formatDateTime(s.createdAt)}</p>
                    </div>
                    {!s.isCurrent && (
                      <button
                        type="button"
                        onClick={() => { setRevokeError(''); setRevokeTarget(s); }}
                        aria-label={`Cabut sesi ${s.ipAddress || s.userAgent || 'perangkat'}`}
                        className="grid size-10 place-items-center rounded text-zinc-500 hover:text-rose-600 hover:bg-rose-50 dark:hover:bg-rose-950/40 shrink-0"
                      >
                        <Trash2 className="w-4 h-4" />
                      </button>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </div>
        </fieldset>
      </div>
      {revokeTarget && (
        <ConfirmDialog
          title="Cabut sesi perangkat ini?"
          description={`Perangkat ${revokeTarget.userAgent || 'ini'}${revokeTarget.ipAddress ? ` (${revokeTarget.ipAddress})` : ''} harus masuk kembali untuk mengakses akun Anda.`}
          confirmLabel="Cabut sesi"
          danger
          busy={revoking}
          error={revokeError}
          onConfirm={() => void handleRevoke()}
          onCancel={() => setRevokeTarget(null)}
        />
      )}
    </dialog>
  );
}
