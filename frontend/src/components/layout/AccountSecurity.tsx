import { useLanguage } from '../../i18n';
import { useEffect, useRef, useState, type FormEvent } from 'react';
import { Check, Copy, KeyRound, Laptop, Smartphone, Trash2 } from 'lucide-react';
import { ApiRequestError, authApi } from '../../api/client';
import { useAuth } from '../../contexts/AuthContext';
import { useToast } from '../../contexts/ToastContext';
import { PCSyncSetup } from './PCSyncSetup';
import { ConfirmDialog } from '../ConfirmDialog';
import type { SessionInfo } from '../../types/api';
import { formatDateTime } from '../../utils/format';
import { copyToClipboard } from '../../utils/clipboard';

export function AccountSecurity() {
  const { t } = useLanguage();
  const { user, refreshUser } = useAuth();
  const { showToast } = useToast();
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
        setSessionError(err instanceof ApiRequestError ? err.message : t("Gagal memuat daftar perangkat.", "Could not load the device list."));
      }
    } finally {
      if (request === sessionRequest.current) setLoadingSessions(false);
    }
  };

  useEffect(() => { void loadSessions(); }, []);

  const handleStart2FA = async () => {
    setSavingTotp(true);
    setFeedback(null);
    try {
      const res = await authApi.setup2FA();
      setTotpSetup(res);
      setTotpVerifyCode('');
    } catch (err) {
      notify(true, err instanceof ApiRequestError ? err.message : t("Gagal memulai pengaturan 2FA", "Could not start 2FA setup"));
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
      notify(false, t("Autentikasi dua langkah aktif. Simpan kode pemulihan Anda.", "Two-factor authentication is enabled. Save your recovery codes."));
      showToast('success', t("Verifikasi dua langkah (2FA) diaktifkan", "Two-factor authentication (2FA) enabled"));
    } catch (err) {
      notify(true, err instanceof ApiRequestError ? err.message : t("Gagal mengaktifkan autentikasi dua langkah.", "Could not enable two-factor authentication."));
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
      notify(false, t("Autentikasi dua langkah dinonaktifkan.", "Two-factor authentication is disabled."));
      showToast('success', t("Verifikasi dua langkah dinonaktifkan", "Two-factor authentication disabled"));
    } catch (err) {
      notify(true, err instanceof ApiRequestError ? err.message : t("Gagal menonaktifkan 2FA", "Could not disable 2FA"));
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
      notify(false, t("Kata sandi berhasil diperbarui.", "Password updated."));
      showToast('success', t("Kata sandi berhasil diperbarui", "Password updated"));
      setCurrentPassword('');
      setNewPassword('');
      await loadSessions();
    } catch (err) {
      notify(true, err instanceof ApiRequestError ? err.message : t("Gagal memperbarui kata sandi", "Could not update the password"));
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
      notify(false, t("Sesi perangkat dicabut.", "Device session revoked."));
      showToast('success', t("Perangkat berhasil dikeluarkan", "Device signed out"));
      setRevokeTarget(null);
      await loadSessions();
    } catch (err) {
      setRevokeError(err instanceof ApiRequestError ? err.message : t("Gagal mencabut sesi perangkat.", "Could not revoke the device session."));
    } finally {
      setRevoking(false);
    }
  };

  return (
    <section aria-labelledby="settings-security-title" className="management-panel">
      <h2 id="settings-security-title" className="management-heading">{t("Keamanan & sesi", "Security and sessions")}</h2>
      {feedback && <p role={feedback.error ? 'alert' : 'status'}
        className={`mb-4 rounded-lg px-3 py-2 text-sm ${feedback.error ? 'bg-[var(--danger-bg)] text-[var(--danger)]' : 'bg-[var(--success-bg)] text-[var(--success)]'}`}>
        {feedback.message}
      </p>}
      <fieldset disabled={busy} className="min-w-0">
        <legend className="sr-only">{t("Kontrol keamanan", "Security controls")}</legend>
        <div className="space-y-6">
          {/* Change Password */}
          <form onSubmit={(e) => void handlePasswordSubmit(e)} className="space-y-3">
            <h3 className="flex items-center gap-1.5 text-base font-semibold">
              <KeyRound className="size-4 text-[var(--muted)]" />{t(" Ganti kata sandi", " Change password")}
            </h3>
            <div className="grid sm:grid-cols-2 gap-3">
              <div>
                <label htmlFor="curr-pwd" className="block text-xs font-medium mb-1">
                  {t("Kata sandi saat ini", "Current password")}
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
                  {t("Kata sandi baru (min. 8 karakter)", "New password (at least 8 characters)")}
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
              {t("Keluarkan perangkat lain setelah kata sandi diganti", "Sign out other devices after changing the password")}
            </label>
            <div>
              <button
                type="submit"
                disabled={savingPwd}
                className="min-h-11 px-4 py-2 rounded-lg action-primary disabled:opacity-50 text-xs font-medium"
              >
                {savingPwd ? t("Menyimpan…", "Saving…") : t("Simpan kata sandi", "Save password")}
              </button>
            </div>
          </form>

          {/* Two-Factor Authentication (2FA TOTP) */}
          <div className="space-y-3 border-t border-[var(--rule)] pt-4">
            <div className="flex items-center justify-between">
              <h3 className="flex items-center gap-1.5 text-base font-semibold">
                <Smartphone className="size-4 text-[var(--muted)]" />{t(" Verifikasi dua langkah", " Two-factor authentication")}
              </h3>
              {user?.totpEnabled ? (
                <span className="px-2 py-0.5 rounded-md border border-[var(--success-border)] bg-[var(--success-bg)] text-[var(--success)] text-[11px] font-medium">
                  {t("Aktif", "Active")}
                </span>
              ) : (
                <span className="px-2 py-0.5 rounded-md border border-[var(--rule)] bg-[var(--bg-subtle)] text-[var(--text-secondary)] text-[11px] font-medium">
                  {t("Belum aktif", "Disabled")}
                </span>
              )}
            </div>

            {recoveryCodes && (
              <div className="rounded-lg border border-amber-300 dark:border-amber-800 bg-amber-50 dark:bg-amber-950/40 p-3.5 space-y-2.5 text-xs">
                <div className="flex items-center justify-between">
                  <strong className="text-amber-900 dark:text-amber-200">
                    {t("Simpan ", "Save your ")}{recoveryCodes.length}{t(" kode pemulihan sekali pakai", " one-time recovery codes")}
                  </strong>
                  <button
                    type="button"
                    onClick={async () => {
                      const ok = await copyToClipboard(recoveryCodes.join('\n'));
                      if (ok) {
                        setCopiedRecovery(true);
                        notify(false, t("Kode pemulihan disalin.", "Recovery codes copied."));
                        showToast('success', t("Kode pemulihan disalin", "Recovery codes copied"));
                        setTimeout(() => setCopiedRecovery(false), 1800);
                      } else {
                        notify(true, t("Gagal menyalin kode pemulihan.", "Could not copy the recovery codes."));
                      }
                    }}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded bg-amber-700 hover:bg-amber-800 text-white text-[11px] font-medium"
                  >
                    {copiedRecovery ? <Check className="w-3 h-3" /> : <Copy className="w-3 h-3" />}
                    {t("Salin semua", "Copy all")}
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
                    {t("Lindungi akun dengan Google Authenticator, Bitwarden, atau Ente Auth.", "Protect your account with Google Authenticator, Bitwarden, or Ente Auth.")}
                  </span>
                  <button
                    type="button"
                    onClick={() => void handleStart2FA()}
                    className="min-h-11 px-4 py-2 rounded-lg action-accent text-xs font-semibold shrink-0"
                  >
                    {t("Aktifkan 2FA", "Enable 2FA")}
                  </button>
                </div>
              ) : (
                <form onSubmit={(e) => void handleEnable2FA(e)} className="rounded-lg border border-zinc-200 dark:border-zinc-800 p-3.5 space-y-3 text-xs">
                  <div>
                    <div className="font-medium mb-1">{t("1. Tambahkan kunci rahasia ke aplikasi autentikator:", "1. Add the secret key to your authenticator app:")}</div>
                    <code className="block p-2 rounded border border-[var(--rule)] bg-[var(--paper)] font-mono text-[var(--accent-text)] select-all break-all">
                      {totpSetup.secret}
                    </code>
                    <p className="text-[11px] text-zinc-500 mt-1 break-all">
                      URI: <span className="font-mono">{totpSetup.otpauthUrl}</span>
                    </p>
                  </div>
                  <label className="grid gap-1 text-xs font-medium">
                    {t("Kata sandi saat ini", "Current password")}
                    <input type="password" autoComplete="current-password" required value={totpPassword}
                      onChange={(e) => setTotpPassword(e.target.value)}
                      className="rounded-lg border border-[var(--rule)] bg-[var(--paper)] px-3 py-1.5" />
                  </label>
                  <div className="flex flex-col gap-2 xl:flex-row">
                    <input
                      type="text"
                      inputMode="numeric"
                      autoComplete="one-time-code"
                      aria-label={t("Kode verifikasi enam digit", "Six-digit verification code")}
                      maxLength={6}
                      pattern="[0-9]{6}"
                      required
                      value={totpVerifyCode}
                      onChange={(e) => setTotpVerifyCode(e.target.value)}
                      placeholder={t("Masukkan 6 digit kode", "Enter the six-digit code")}
                      className="flex-1 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-1.5 font-mono"
                    />
                    <button
                      type="submit"
                      className="px-3.5 py-1.5 rounded-lg action-accent font-medium"
                    >
                      {t("Verifikasi & aktifkan", "Verify and enable")}
                    </button>
                  </div>
                </form>
              )
            ) : (
              <form onSubmit={(e) => void handleDisable2FA(e)} className="flex flex-col gap-2 text-xs xl:flex-row">
                <input
                  type="password"
                  autoComplete="current-password"
                  aria-label={t("Kata sandi untuk menonaktifkan autentikasi dua langkah", "Password to disable two-factor authentication")}
                  required
                  value={disablePwd}
                  onChange={(e) => setDisablePwd(e.target.value)}
                  placeholder={t("Kata sandi saat ini", "Current password")}
                  className="flex-1 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-1.5"
                />
                <input
                  type="text"
                  autoComplete="one-time-code"
                  aria-label={t("Kode 2FA atau pemulihan untuk menonaktifkan autentikasi dua langkah", "2FA or recovery code to disable two-factor authentication")}
                  required
                  value={disableCode}
                  onChange={(e) => setDisableCode(e.target.value)}
                  placeholder={t("Kode 6 digit / pemulihan", "Six-digit code or recovery code")}
                  className="xl:w-44 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-1.5 font-mono"
                />
                <button
                  type="submit"
                  className="px-3 py-1.5 rounded-lg border border-rose-300 dark:border-rose-800 text-rose-600 hover:bg-rose-50 dark:hover:bg-rose-950/40 font-medium shrink-0"
                >
                  {t("Nonaktifkan 2FA", "Disable 2FA")}
                </button>
              </form>
            )}
          </div>

          {/* Active Sessions */}
          <div className="space-y-2.5 border-t border-zinc-200 dark:border-zinc-800 pt-4">
            <h3 className="flex items-center gap-1.5 text-base font-semibold">
              <Laptop className="size-4 text-[var(--muted)]" />{t(" Perangkat yang masuk", " Signed-in devices")}
            </h3>
            {loadingSessions ? (
              <p className="text-xs text-zinc-500">{t("Memuat daftar sesi…", "Loading sessions…")}</p>
            ) : sessionError ? (
              <div className="space-y-1 text-xs">
                <p role="alert" className="text-rose-700 dark:text-rose-300">{sessionError}</p>
                <button type="button" onClick={() => void loadSessions()} className="rounded py-2 font-semibold text-[var(--accent-text)]">{t("Coba lagi", "Try again")}</button>
              </div>
            ) : sessions.length === 0 ? (
              <p className="text-xs text-zinc-500">{t("Tidak ada sesi aktif.", "No active sessions.")}</p>
            ) : (
              <ul className="space-y-2">
                {sessions.map((s) => (
                  <li
                    key={s.id}
                    className="flex items-center justify-between gap-3 rounded-lg border border-zinc-200 dark:border-zinc-800 p-3 text-xs"
                  >
                    <div className="min-w-0 space-y-0.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="break-all font-mono font-medium">{s.ipAddress || t("IP tidak tersedia", "IP unavailable")}</span>
                        {s.isCurrent && (
                          <span className="px-1.5 py-0.5 rounded bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 text-[10px] font-semibold">
                            {t("Perangkat ini", "This device")}
                          </span>
                        )}
                      </div>
                      <p className="text-zinc-500 truncate">{s.userAgent || 'Browser'}</p>
                      <p className="text-[11px] text-[var(--muted)]">{t("Masuk: ", "Signed in: ")}{formatDateTime(s.createdAt)}</p>
                    </div>
                    {!s.isCurrent && (
                      <button
                        type="button"
                        onClick={() => { setRevokeError(''); setRevokeTarget(s); }}
                        aria-label={t(`Cabut sesi ${s.ipAddress || s.userAgent || 'perangkat'}`, `Revoke session for ${s.ipAddress || s.userAgent || 'device'}`)}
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
          {user && <PCSyncSetup username={user.username} />}
        </div>
      </fieldset>
      {revokeTarget && (
        <ConfirmDialog
          title={t("Cabut sesi perangkat ini?", "Revoke this device session?")}
          description={t(`Perangkat ${revokeTarget.userAgent || 'ini'}${revokeTarget.ipAddress ? ` (${revokeTarget.ipAddress})` : ''} harus masuk kembali untuk mengakses akun Anda.`, `${revokeTarget.userAgent || 'This device'}${revokeTarget.ipAddress ? ` (${revokeTarget.ipAddress})` : ''} will need to sign in again to access your account.`)}
          confirmLabel={t("Cabut sesi", "Revoke session")}
          danger
          busy={revoking}
          error={revokeError}
          onConfirm={() => void handleRevoke()}
          onCancel={() => setRevokeTarget(null)}
        />
      )}
    </section>
  );
}
