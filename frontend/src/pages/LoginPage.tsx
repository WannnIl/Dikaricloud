import { useEffect, useRef, useState, type FormEvent } from 'react';
import { Navigate, useLocation, useSearchParams } from 'react-router-dom';
import { AlertCircle, CheckCircle2, Cloud, Eye, EyeOff, Lock, Mail, Moon, Sun, Ticket, User, UserPlus } from 'lucide-react';
import { ApiRequestError, authApi } from '../api/client';
import { useAuth } from '../contexts/AuthContext';
import { useTheme } from '../contexts/ThemeContext';
import type { InvitePublicInfo } from '../types/api';
import { formatDateTime, formatQuota } from '../utils/format';

function RetryNotice({ deadline, message }: { deadline: number; message: string }) {
  const [now, setNow] = useState(Date.now);
  const seconds = Math.max(0, Math.ceil((deadline - now) / 1000));
  const waiting = seconds > 0;
  useEffect(() => {
    if (!waiting) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [waiting]);

  return <div className="rounded-lg border border-amber-200 bg-amber-50 p-3 text-sm text-amber-900 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-200">
    <p role="status">{waiting ? message : 'Waktu tunggu selesai. Silakan coba lagi.'}</p>
    {waiting && <p className="mt-1 text-xs">Coba lagi pukul {new Date(deadline).toLocaleTimeString('id-ID')}.
      {' '}<span role="timer" className="tabular-nums">Sisa {Math.floor(seconds / 60)}:{String(seconds % 60).padStart(2, '0')}.</span></p>}
  </div>;
}

export function LoginPage() {
  const { user, isLoading, login, registerWithInvite } = useAuth();
  const { resolved, cycleTheme } = useTheme();
  const location = useLocation();
  const [searchParams] = useSearchParams();
  const initialInvite = (searchParams.get('invite') || '').trim();

  const [mode, setMode] = useState<'login' | 'register'>(initialInvite ? 'register' : 'login');

  // Login state
  const [identifier, setIdentifier] = useState('');
  const [password, setPassword] = useState('');
  const [totpCode, setTotpCode] = useState('');
  const [needsTwoFactor, setNeedsTwoFactor] = useState(false);

  // Invite registration state
  const [inviteCode, setInviteCode] = useState(initialInvite);
  const [inviteInfo, setInviteInfo] = useState<InvitePublicInfo | null>(null);
  const [checkingInvite, setCheckingInvite] = useState(false);
  const inviteVersion = useRef(0);
  const [regUsername, setRegUsername] = useState('');
  const [regDisplayName, setRegDisplayName] = useState('');
  const [regEmail, setRegEmail] = useState('');
  const [regPassword, setRegPassword] = useState('');

  const [showPwd, setShowPwd] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [retry, setRetry] = useState<{ deadline: number; message: string; identifier: string | null; mode: typeof mode } | null>(null);

  const verifyInviteCode = async (code: string) => {
    const version = ++inviteVersion.current;
    const trimmed = code.trim();
    if (!trimmed) {
      setInviteInfo(null);
      setCheckingInvite(false);
      return;
    }
    setCheckingInvite(true);
    setErrorMsg(null);
    setInviteInfo(null);
    try {
      const info = await authApi.getInvite(trimmed);
      if (version === inviteVersion.current) setInviteInfo(info);
    } catch (err) {
      if (version !== inviteVersion.current) return;
      setErrorMsg(err instanceof ApiRequestError ? err.message : 'Kode undangan tidak valid atau kedaluwarsa.');
    } finally {
      if (version === inviteVersion.current) setCheckingInvite(false);
    }
  };

  useEffect(() => {
    if (initialInvite) {
      setMode('register');
      setInviteCode(initialInvite);
      void verifyInviteCode(initialInvite);
    }
    return () => { inviteVersion.current++; };
  }, [initialInvite]);

  if (!isLoading && user) {
    const destination: unknown = location.state?.returnTo;
    const returnTo = typeof destination === 'string' && /^\/(drive|trash|shared|shares|admin)(?:[?#].*)?$/.test(destination)
      ? destination : '/drive';
    return <Navigate to={returnTo} replace />;
  }

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (submitting) return;
    setErrorMsg(null);
    setRetry(null);
    setSubmitting(true);
    try {
      if (mode === 'register') {
        await registerWithInvite({
          inviteCode: inviteCode.trim(),
          username: regUsername.trim(),
          displayName: regDisplayName.trim() || regUsername.trim(),
          email: regEmail.trim(),
          password: regPassword,
        });
      } else {
        const res = await login(identifier.trim(), password, needsTwoFactor ? totpCode.trim() : undefined);
        if (res.requiresTwoFactor) {
          setNeedsTwoFactor(true);
        }
      }
    } catch (err) {
      if (err instanceof ApiRequestError) {
        if ((err.status === 429 || err.code === 'ACCOUNT_LOCKED') && err.retryAfterSec !== undefined && Number.isFinite(err.retryAfterSec)) {
          setRetry({
            deadline: Date.now() + err.retryAfterSec * 1000,
            identifier: err.code === 'ACCOUNT_LOCKED' ? identifier.trim() : null,
            message: err.code === 'ACCOUNT_LOCKED' ? 'Akun dikunci sementara setelah beberapa percobaan masuk gagal. Admin dapat membuka kunci lebih awal.' : err.message,
            mode,
          });
        } else {
          setErrorMsg(err.message);
        }
      } else {
        setErrorMsg('Tidak dapat terhubung ke server.');
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="min-h-dvh flex flex-col items-center justify-center px-4 pb-6 pt-16 bg-zinc-50 dark:bg-zinc-950 relative">
      <button
        type="button"
        onClick={cycleTheme}
        aria-label="Ubah tema terang atau gelap"
        className="absolute top-4 right-4 p-2.5 rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 text-zinc-600 dark:text-zinc-300 hover:bg-zinc-100 dark:hover:bg-zinc-800"
      >
        {resolved === 'dark' ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
      </button>

      <div className="w-full max-w-sm rounded-2xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-6 sm:p-8 shadow-sm space-y-6">
        <div className="flex flex-col items-center text-center space-y-2">
          <div className="w-11 h-11 rounded-xl bg-sky-600 flex items-center justify-center text-white shadow-xs">
            <Cloud className="w-6 h-6" />
          </div>
          <div>
            <h1 className="text-lg font-bold tracking-tight">
              {mode === 'register' ? 'Gabung Ruang Keluarga Dikaricloud' : 'Masuk ke Dikaricloud'}
            </h1>
            <p className="text-xs text-zinc-500 dark:text-zinc-400 mt-0.5">
              {mode === 'register'
                ? 'Daftar menggunakan kode undangan keluarga.'
                : 'Masuk untuk membuka Drive Anda.'}
            </p>
          </div>
        </div>

        {retry && mode === retry.mode && (retry.identifier === null || identifier.trim() === retry.identifier) &&
          <RetryNotice key={retry.deadline} deadline={retry.deadline} message={retry.message} />}
        {errorMsg && (
          <div
            role="alert"
            className="flex items-start gap-2 rounded-lg border border-rose-200 dark:border-rose-900/80 bg-rose-50 dark:bg-rose-950/40 p-3 text-xs text-rose-700 dark:text-rose-300"
          >
            <AlertCircle className="w-4 h-4 shrink-0 mt-0.5" />
            <span>{errorMsg}</span>
          </div>
        )}

        <form onSubmit={(e) => void handleSubmit(e)} aria-busy={submitting}>
          <fieldset disabled={submitting} className="min-w-0 space-y-4">
          {mode === 'register' ? (
            <>
              <div>
                <label htmlFor="reg-invite" className="block text-xs font-medium mb-1.5">
                  Kode Undangan Keluarga
                </label>
                <div className="flex gap-1.5">
                  <div className="relative flex-1">
                    <Ticket className="w-4 h-4 text-zinc-400 absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none" />
                    <input
                      id="reg-invite"
                      type="text"
                      required
                      value={inviteCode}
                      onChange={(e) => {
                        inviteVersion.current++;
                        setInviteCode(e.target.value.toUpperCase());
                        setInviteInfo(null);
                        setCheckingInvite(false);
                        setErrorMsg(null);
                      }}
                      placeholder="FAM-XXXX-YYYY"
                      className="w-full pl-9 pr-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 text-sm font-mono uppercase focus:outline-none focus:ring-2 focus:ring-sky-500"
                    />
                  </div>
                  <button
                    type="button"
                    disabled={checkingInvite || !inviteCode.trim()}
                    onClick={() => void verifyInviteCode(inviteCode)}
                    className="px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 text-xs font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800 disabled:opacity-50"
                  >
                    {checkingInvite ? 'Memeriksa…' : 'Cek'}
                  </button>
                </div>
              </div>

              {inviteInfo && (
                <div className="flex items-start gap-2 rounded-lg border border-emerald-200 dark:border-emerald-900/80 bg-emerald-50 dark:bg-emerald-950/40 p-3 text-xs text-emerald-800 dark:text-emerald-200">
                  <CheckCircle2 className="w-4 h-4 shrink-0 mt-0.5" />
                  <div className="space-y-0.5">
                    <div className="font-semibold">
                      Undangan Valid {inviteInfo.note ? `· ${inviteInfo.note}` : ''}
                    </div>
                    <div className="text-[11px] opacity-90">
                      Kuota: {inviteInfo.quotaBytes > 0 ? formatQuota(inviteInfo.quotaBytes) : 'Pool Disk Bersama'} · Berlaku s/d{' '}
                      {formatDateTime(inviteInfo.expiresAt)}
                    </div>
                  </div>
                </div>
              )}

              <div className="grid gap-2.5 sm:grid-cols-2">
                <div>
                  <label htmlFor="reg-username" className="block text-xs font-medium mb-1">
                    Username
                  </label>
                  <input
                    id="reg-username"
                    type="text"
                    required
                    minLength={3}
                    maxLength={40}
                    autoComplete="username"
                    value={regUsername}
                    onChange={(e) => setRegUsername(e.target.value)}
                    placeholder="siti"
                    className="w-full px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 text-sm focus:outline-none focus:ring-2 focus:ring-sky-500"
                  />
                </div>
                <div>
                  <label htmlFor="reg-display" className="block text-xs font-medium mb-1">
                    Nama lengkap (opsional)
                  </label>
                  <input
                    id="reg-display"
                    type="text"
                    autoComplete="name"
                    value={regDisplayName}
                    onChange={(e) => setRegDisplayName(e.target.value)}
                    placeholder="Siti Aminah"
                    className="w-full px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 text-sm focus:outline-none focus:ring-2 focus:ring-sky-500"
                  />
                </div>
              </div>

              <div>
                <label htmlFor="reg-email" className="block text-xs font-medium mb-1">
                  Email
                </label>
                <div className="relative">
                  <Mail className="w-4 h-4 text-zinc-400 absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none" />
                  <input
                    id="reg-email"
                    type="email"
                    required
                    autoComplete="email"
                    value={regEmail}
                    onChange={(e) => setRegEmail(e.target.value)}
                    placeholder="siti@keluarga.local"
                    className="w-full pl-9 pr-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 text-sm focus:outline-none focus:ring-2 focus:ring-sky-500"
                  />
                </div>
              </div>

              <div>
                <label htmlFor="reg-pwd" className="block text-xs font-medium mb-1">
                  Password Pribadi (min. 8 karakter)
                </label>
                <div className="relative">
                  <Lock className="w-4 h-4 text-zinc-400 absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none" />
                  <input
                    id="reg-pwd"
                    type={showPwd ? 'text' : 'password'}
                    required
                    minLength={8}
                    autoComplete="new-password"
                    value={regPassword}
                    onChange={(e) => setRegPassword(e.target.value)}
                    placeholder="••••••••"
                    className="w-full pl-9 pr-10 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 text-sm focus:outline-none focus:ring-2 focus:ring-sky-500"
                  />
                  <button
                    type="button"
                    onClick={() => setShowPwd((v) => !v)}
                    aria-label={showPwd ? 'Sembunyikan password' : 'Tampilkan password'}
                    className="absolute right-2.5 top-1/2 -translate-y-1/2 p-1 text-zinc-400 hover:text-zinc-700 dark:hover:text-zinc-200"
                  >
                    {showPwd ? <EyeOff className="w-4 h-4" /> : <Eye className="w-4 h-4" />}
                  </button>
                </div>
              </div>
            </>
          ) : !needsTwoFactor ? (
            <>
              <div>
                <label htmlFor="login-ident" className="block text-xs font-medium mb-1.5">
                  Username atau Email
                </label>
                <div className="relative">
                  <User className="w-4 h-4 text-zinc-400 absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none" />
                  <input
                    id="login-ident"
                    type="text"
                    required
                    autoComplete="username"
                    autoFocus
                    value={identifier}
                    onChange={(e) => setIdentifier(e.target.value)}
                    placeholder="admin"
                    className="w-full pl-9 pr-3 py-2.5 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 text-sm focus:outline-none focus:ring-2 focus:ring-sky-500"
                  />
                </div>
              </div>

              <div>
                <label htmlFor="login-pwd" className="block text-xs font-medium mb-1.5">
                  Password
                </label>
                <div className="relative">
                  <Lock className="w-4 h-4 text-zinc-400 absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none" />
                  <input
                    id="login-pwd"
                    type={showPwd ? 'text' : 'password'}
                    required
                    autoComplete="current-password"
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    placeholder="••••••••"
                    className="w-full pl-9 pr-10 py-2.5 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 text-sm focus:outline-none focus:ring-2 focus:ring-sky-500"
                  />
                  <button
                    type="button"
                    onClick={() => setShowPwd((v) => !v)}
                    aria-label={showPwd ? 'Sembunyikan password' : 'Tampilkan password'}
                    className="absolute right-2.5 top-1/2 -translate-y-1/2 p-1 text-zinc-400 hover:text-zinc-700 dark:hover:text-zinc-200"
                  >
                    {showPwd ? <EyeOff className="w-4 h-4" /> : <Eye className="w-4 h-4" />}
                  </button>
                </div>
              </div>
            </>
          ) : (
            <div className="space-y-3">
              <div className="rounded-lg bg-sky-50 dark:bg-sky-950/40 border border-sky-200 dark:border-sky-900 p-3 text-xs text-sky-900 dark:text-sky-200">
                Masukkan 6 digit kode dari aplikasi Authenticator Anda, atau gunakan salah satu Kode Pemulihan (Recovery Code).
              </div>
              <div>
                <label htmlFor="login-totp" className="block text-xs font-medium mb-1.5">
                  Kode Autentikasi 2FA / Pemulihan
                </label>
                <input
                  id="login-totp"
                  type="text"
                  autoComplete="one-time-code"
                  required
                  autoFocus
                  value={totpCode}
                  onChange={(e) => setTotpCode(e.target.value)}
                  placeholder="123456 atau XXXX-XXXX"
                  className="w-full px-3 py-2.5 rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 text-sm font-mono tracking-wider text-center focus:outline-none focus:ring-2 focus:ring-sky-500"
                />
              </div>
              <button
                type="button"
                disabled={submitting}
                onClick={() => {
                  setNeedsTwoFactor(false);
                  setTotpCode('');
                  setErrorMsg(null);
                }}
                className="text-xs text-zinc-500 hover:text-zinc-800 dark:hover:text-zinc-200"
              >
                ← Kembali ganti akun
              </button>
            </div>
          )}

          <button
            type="submit"
            disabled={submitting || (mode === 'register' && checkingInvite)}
            className="w-full py-2.5 rounded-lg bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-white text-sm font-medium transition flex items-center justify-center gap-1.5"
          >
            {mode === 'register' ? (
              <>
                <UserPlus className="w-4 h-4" />
                <span>{submitting ? 'Mendaftarkan Akun...' : 'Buat Akun & Masuk'}</span>
              </>
            ) : submitting ? (
              'Memverifikasi...'
            ) : needsTwoFactor ? (
              'Verifikasi & Masuk'
            ) : (
              'Masuk'
            )}
          </button>
          </fieldset>
        </form>

        <div className="pt-2 border-t border-zinc-100 dark:border-zinc-800 text-center">
          {mode === 'login' ? (
            <button
              type="button"
              disabled={submitting}
              onClick={() => {
                setMode('register');
                setErrorMsg(null);
                setNeedsTwoFactor(false);
                setShowPwd(false);
                setTotpCode('');
              }}
              className="text-xs font-medium text-sky-600 dark:text-sky-400 hover:underline inline-flex items-center gap-1"
            >
              <Ticket className="w-3.5 h-3.5" /> Punya kode undangan keluarga? Daftar akun
            </button>
          ) : (
            <button
              type="button"
              disabled={submitting}
              onClick={() => {
                inviteVersion.current++;
                setCheckingInvite(false);
                setMode('login');
                setErrorMsg(null);
                setShowPwd(false);
              }}
              className="text-xs font-medium text-sky-600 dark:text-sky-400 hover:underline"
            >
              Sudah punya akun? Masuk di sini
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
