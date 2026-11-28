import { useEffect, useState, type FormEvent } from 'react';
import { Check, Copy, KeyRound, Laptop, ShieldCheck, Smartphone, Trash2, X } from 'lucide-react';
import { ApiRequestError, authApi } from '../../api/client';
import { useAuth } from '../../contexts/AuthContext';
import { useToast } from '../../contexts/ToastContext';
import type { SessionInfo } from '../../types/api';
import { formatDateTime } from '../../utils/format';
import { copyToClipboard } from '../../utils/clipboard';

interface AccountSecurityModalProps {
  isOpen: boolean;
  onClose: () => void;
}

export function AccountSecurityModal({ isOpen, onClose }: AccountSecurityModalProps) {
  const { user, refreshUser } = useAuth();
  const { showToast } = useToast();
  const [sessions, setSessions] = useState<SessionInfo[]>([]);
  const [loadingSessions, setLoadingSessions] = useState(false);

  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [revokeOthers, setRevokeOthers] = useState(true);
  const [savingPwd, setSavingPwd] = useState(false);

  // 2FA TOTP state
  const [totpSetup, setTotpSetup] = useState<{ secret: string; otpauthUrl: string } | null>(null);
  const [totpVerifyCode, setTotpVerifyCode] = useState('');
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null);
  const [disablePwd, setDisablePwd] = useState('');
  const [copiedRecovery, setCopiedRecovery] = useState(false);

  const loadSessions = async () => {
    setLoadingSessions(true);
    try {
      const list = await authApi.listSessions();
      setSessions(list);
    } catch {
      // ignore
    } finally {
      setLoadingSessions(false);
    }
  };

  useEffect(() => {
    if (isOpen) {
      setCurrentPassword('');
      setNewPassword('');
      setTotpSetup(null);
      setTotpVerifyCode('');
      setRecoveryCodes(null);
      setDisablePwd('');
      void loadSessions();
    }
  }, [isOpen]);

  const handleStart2FA = async () => {
    try {
      const res = await authApi.setup2FA();
      setTotpSetup(res);
      setTotpVerifyCode('');
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal memulai setup 2FA');
    }
  };

  const handleEnable2FA = async (e: FormEvent) => {
    e.preventDefault();
    try {
      const res = await authApi.enable2FA(totpVerifyCode.trim());
      setRecoveryCodes(res.recoveryCodes);
      setTotpSetup(null);
      setTotpVerifyCode('');
      await refreshUser();
      showToast('success', 'Autentikasi 2 Langkah (2FA) aktif!');
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Kode TOTP tidak valid');
    }
  };

  const handleDisable2FA = async (e: FormEvent) => {
    e.preventDefault();
    try {
      await authApi.disable2FA(disablePwd);
      setDisablePwd('');
      setRecoveryCodes(null);
      await refreshUser();
      showToast('info', 'Autentikasi 2 Langkah (2FA) dinonaktifkan');
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal menonaktifkan 2FA');
    }
  };

  if (!isOpen) return null;

  const handlePasswordSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setSavingPwd(true);
    try {
      await authApi.changePassword(currentPassword, newPassword, revokeOthers);
      showToast('success', 'Password berhasil diperbarui');
      setCurrentPassword('');
      setNewPassword('');
      await loadSessions();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal memperbarui password');
    } finally {
      setSavingPwd(false);
    }
  };

  const handleRevoke = async (id: string) => {
    try {
      await authApi.revokeSession(id);
      showToast('info', 'Sesi perangkat dicabut');
      await loadSessions();
    } catch {
      showToast('error', 'Gagal mencabut sesi');
    }
  };

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="Pengaturan keamanan akun"
      className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-zinc-950/60 backdrop-blur-xs"
    >
      <div className="w-full max-w-lg rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 shadow-xl overflow-hidden">
        <div className="flex items-center justify-between px-5 py-4 border-b border-zinc-200 dark:border-zinc-800">
          <div className="flex items-center gap-2">
            <ShieldCheck className="w-5 h-5 text-sky-600 dark:text-sky-400" />
            <h2 className="text-base font-semibold">Keamanan Akun & Sesi Aktif</h2>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="Tutup dialog"
            className="p-1 rounded-lg text-zinc-400 hover:text-zinc-700 dark:hover:text-zinc-200"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="p-5 space-y-6 max-h-[80vh] overflow-y-auto">
          {/* Change Password */}
          <form onSubmit={(e) => void handlePasswordSubmit(e)} className="space-y-3">
            <h3 className="flex items-center gap-1.5 text-xs font-semibold uppercase tracking-wider text-zinc-500">
              <KeyRound className="w-3.5 h-3.5" /> Ganti Password (Argon2id)
            </h3>
            <div className="grid sm:grid-cols-2 gap-3">
              <div>
                <label htmlFor="curr-pwd" className="block text-xs font-medium mb-1">
                  Password Saat Ini
                </label>
                <input
                  id="curr-pwd"
                  type="password"
                  required
                  value={currentPassword}
                  onChange={(e) => setCurrentPassword(e.target.value)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
                />
              </div>
              <div>
                <label htmlFor="new-pwd" className="block text-xs font-medium mb-1">
                  Password Baru (min. 8 karakter)
                </label>
                <input
                  id="new-pwd"
                  type="password"
                  required
                  minLength={8}
                  value={newPassword}
                  onChange={(e) => setNewPassword(e.target.value)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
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
              Logout otomatis semua perangkat lain setelah ganti password
            </label>
            <div>
              <button
                type="submit"
                disabled={savingPwd}
                className="px-4 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-white text-xs font-medium"
              >
                {savingPwd ? 'Menyimpan...' : 'Simpan Password Baru'}
              </button>
            </div>
          </form>

          {/* Two-Factor Authentication (2FA TOTP) */}
          <div className="space-y-3 border-t border-zinc-200 dark:border-zinc-800 pt-4">
            <div className="flex items-center justify-between">
              <h3 className="flex items-center gap-1.5 text-xs font-semibold uppercase tracking-wider text-zinc-500">
                <Smartphone className="w-3.5 h-3.5" /> Autentikasi 2 Langkah (2FA TOTP)
              </h3>
              {user?.totpEnabled ? (
                <span className="px-2 py-0.5 rounded bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 text-[10px] font-semibold">
                  Aktif
                </span>
              ) : (
                <span className="px-2 py-0.5 rounded bg-zinc-200 dark:bg-zinc-800 text-zinc-600 dark:text-zinc-400 text-[10px] font-semibold">
                  Belum Aktif
                </span>
              )}
            </div>

            {recoveryCodes && (
              <div className="rounded-lg border border-amber-300 dark:border-amber-800 bg-amber-50 dark:bg-amber-950/40 p-3.5 space-y-2.5 text-xs">
                <div className="flex items-center justify-between">
                  <strong className="text-amber-900 dark:text-amber-200">
                    Simpan 8 Kode Pemulihan Ini (Sekali Pakai):
                  </strong>
                  <button
                    type="button"
                    onClick={async () => {
                      const ok = await copyToClipboard(recoveryCodes.join('\n'));
                      if (ok) {
                        setCopiedRecovery(true);
                        showToast('success', 'Kode pemulihan disalin ke clipboard');
                        setTimeout(() => setCopiedRecovery(false), 1800);
                      } else {
                        showToast('error', 'Gagal menyalin kode pemulihan ke clipboard');
                      }
                    }}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded bg-amber-600 text-white text-[11px]"
                  >
                    {copiedRecovery ? <Check className="w-3 h-3" /> : <Copy className="w-3 h-3" />}
                    Salin Semua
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
                <div className="flex items-center justify-between gap-3 rounded-lg border border-zinc-200 dark:border-zinc-800 p-3 text-xs">
                  <span className="text-zinc-600 dark:text-zinc-300">
                    Lindungi akun dengan Google Authenticator, Bitwarden, atau Ente Auth.
                  </span>
                  <button
                    type="button"
                    onClick={() => void handleStart2FA()}
                    className="px-3 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-white font-medium shrink-0"
                  >
                    Aktifkan 2FA
                  </button>
                </div>
              ) : (
                <form onSubmit={(e) => void handleEnable2FA(e)} className="rounded-lg border border-zinc-200 dark:border-zinc-800 p-3.5 space-y-3 text-xs">
                  <div>
                    <div className="font-medium mb-1">1. Tambahkan Secret Key ke Aplikasi Authenticator:</div>
                    <code className="block p-2 rounded bg-zinc-100 dark:bg-zinc-950 font-mono text-sky-700 dark:text-sky-300 select-all break-all">
                      {totpSetup.secret}
                    </code>
                    <p className="text-[11px] text-zinc-500 mt-1 break-all">
                      URI: <span className="font-mono">{totpSetup.otpauthUrl}</span>
                    </p>
                  </div>
                  <div className="flex items-center gap-2">
                    <input
                      type="text"
                      required
                      value={totpVerifyCode}
                      onChange={(e) => setTotpVerifyCode(e.target.value)}
                      placeholder="Masukkan 6 digit kode"
                      className="flex-1 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-1.5 font-mono"
                    />
                    <button
                      type="submit"
                      className="px-3.5 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white font-medium"
                    >
                      Verifikasi & Aktifkan
                    </button>
                  </div>
                </form>
              )
            ) : (
              <form onSubmit={(e) => void handleDisable2FA(e)} className="flex items-center gap-2 text-xs">
                <input
                  type="password"
                  required
                  value={disablePwd}
                  onChange={(e) => setDisablePwd(e.target.value)}
                  placeholder="Masukkan password untuk menonaktifkan 2FA"
                  className="flex-1 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-1.5"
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

          {/* Active Sessions */}
          <div className="space-y-2.5 border-t border-zinc-200 dark:border-zinc-800 pt-4">
            <h3 className="flex items-center gap-1.5 text-xs font-semibold uppercase tracking-wider text-zinc-500">
              <Laptop className="w-3.5 h-3.5" /> Perangkat Login Aktif
            </h3>
            {loadingSessions ? (
              <p className="text-xs text-zinc-500">Memuat daftar sesi...</p>
            ) : (
              <ul className="space-y-2">
                {sessions.map((s) => (
                  <li
                    key={s.id}
                    className="flex items-center justify-between gap-3 rounded-lg border border-zinc-200 dark:border-zinc-800 p-3 text-xs"
                  >
                    <div className="min-w-0 space-y-0.5">
                      <div className="flex items-center gap-2">
                        <span className="font-mono font-medium">{s.ipAddress || 'Unknown IP'}</span>
                        {s.isCurrent && (
                          <span className="px-1.5 py-0.5 rounded bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 text-[10px] font-semibold">
                            Perangkat Ini
                          </span>
                        )}
                      </div>
                      <p className="text-zinc-500 truncate">{s.userAgent || 'Browser'}</p>
                      <p className="text-[11px] text-zinc-400">Login: {formatDateTime(s.createdAt)}</p>
                    </div>
                    {!s.isCurrent && (
                      <button
                        type="button"
                        onClick={() => void handleRevoke(s.id)}
                        aria-label="Cabut sesi perangkat"
                        className="p-1.5 rounded text-zinc-400 hover:text-rose-600 hover:bg-rose-50 dark:hover:bg-rose-950/40 shrink-0"
                      >
                        <Trash2 className="w-4 h-4" />
                      </button>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
