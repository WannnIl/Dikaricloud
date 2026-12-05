import { useEffect, useRef, useState, type FormEvent } from 'react';
import { Navigate, useLocation, useSearchParams } from 'react-router-dom';
import { AlertCircle, CheckCircle2, Eye, EyeOff, Lock, Mail, Moon, Sun, Ticket, User, UserPlus } from 'lucide-react';
import { Brand } from '../components/Brand';
import { ApiRequestError, authApi } from '../api/client';
import { useAuth } from '../contexts/AuthContext';
import { useTheme } from '../contexts/ThemeContext';
import { LanguageMenu, useLanguage } from '../i18n';
import type { InvitePublicInfo } from '../types/api';
import { formatDateTime, formatQuota } from '../utils/format';

function RetryNotice({ deadline, message }: { deadline: number; message: string }) {
  const { t } = useLanguage();
  const [now, setNow] = useState(Date.now);
  const seconds = Math.max(0, Math.ceil((deadline - now) / 1000));
  const waiting = seconds > 0;
  useEffect(() => {
    if (!waiting) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [waiting]);

  return <div className="rounded-lg border border-amber-200 bg-amber-50 p-3 text-sm text-amber-900 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-200">
    <p role="status">{waiting ? message : t('Waktu tunggu selesai. Silakan coba lagi.', 'The wait is over. Try again.')}</p>
    {waiting && <p className="mt-1 text-xs">{t('Coba lagi pukul', 'Try again at')} {new Date(deadline).toLocaleTimeString(t('id-ID', 'en-US'))}.
      {' '}<span role="timer" className="tabular-nums">{t('Sisa', 'Remaining')} {Math.floor(seconds / 60)}:{String(seconds % 60).padStart(2, '0')}.</span></p>}
  </div>;
}

export function LoginPage() {
  const { t } = useLanguage();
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
  const [formError, setError] = useState<ApiRequestError | 'invite' | 'network' | null>(null);
  const [retry, setRetry] = useState<{ deadline: number; error: ApiRequestError; identifier: string | null; mode: typeof mode } | null>(null);

  const verifyInviteCode = async (code: string) => {
    const version = ++inviteVersion.current;
    const trimmed = code.trim();
    if (!trimmed) {
      setInviteInfo(null);
      setCheckingInvite(false);
      return;
    }
    setCheckingInvite(true);
    setError(null);
    setInviteInfo(null);
    try {
      const info = await authApi.getInvite(trimmed);
      if (version === inviteVersion.current) setInviteInfo(info);
    } catch (err) {
      if (version !== inviteVersion.current) return;
      setError(err instanceof ApiRequestError ? err : 'invite');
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
    setError(null);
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
            error: err,
            mode,
          });
        } else {
          setError(err);
        }
      } else {
        setError('network');
      }
    } finally {
      setSubmitting(false);
    }
  };

  const errorMsg = formError instanceof ApiRequestError ? formError.message
    : formError === 'invite' ? t('Kode undangan tidak valid atau kedaluwarsa.', 'The invitation code is invalid or has expired.')
    : formError === 'network' ? t('Tidak dapat terhubung ke server.', 'Could not connect to the server.') : null;
  return (
    <div className="login-shell">
      <header className="login-mast">
        <Brand />
        <div className="login-controls">
          <LanguageMenu />
          <button
            type="button"
            onClick={cycleTheme}
            aria-label={t('Ubah tema terang atau gelap', 'Switch between light and dark themes')}
            title={resolved === 'dark' ? t('Mode terang', 'Light mode') : t('Mode gelap', 'Dark mode')}
            className="grid size-11 place-items-center rounded-lg border border-[var(--rule)] bg-[var(--surface)] text-[var(--muted)] hover:bg-zinc-100 hover:text-[var(--ink)] dark:hover:bg-zinc-800"
          >
            {resolved === 'dark' ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
          </button>
        </div>
      </header>
      <main className="login-body space-y-6">
        <div>
          <h1>{mode === 'register' ? t('Daftar akun', 'Create an account') : needsTwoFactor ? t('Verifikasi akun', 'Verify your account') : t('Masuk ke Drive', 'Sign in to Drive')}</h1>
          {mode === 'register' && <p className="mt-2 text-sm text-[var(--muted)]">{t('Gunakan kode undangan keluarga Anda.', 'Use your family invitation code.')}</p>}
        </div>

        {retry && mode === retry.mode && (retry.identifier === null || identifier.trim() === retry.identifier) &&
          <RetryNotice key={retry.deadline} deadline={retry.deadline} message={retry.identifier === null ? retry.error.message : t('Akun dikunci sementara setelah beberapa percobaan masuk gagal. Admin dapat membuka kunci lebih awal.', 'Your account is temporarily locked after several unsuccessful sign-in attempts. An administrator can unlock it earlier.')} />}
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
                  {t('Kode undangan keluarga', 'Family invitation code')}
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
                        setError(null);
                      }}
                      placeholder="FAM-XXXX-YYYY"
                      className="w-full pl-9 pr-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 text-sm font-mono uppercase"
                    />
                  </div>
                  <button
                    type="button"
                    disabled={checkingInvite || !inviteCode.trim()}
                    onClick={() => void verifyInviteCode(inviteCode)}
                    className="px-3.5 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 text-sm font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800 disabled:opacity-50"
                  >
                    {checkingInvite ? t('Memeriksa…', 'Checking…') : t('Cek', 'Check')}
                  </button>
                </div>
              </div>

              {inviteInfo && (
                <div className="flex items-start gap-2 rounded-lg border border-emerald-200 dark:border-emerald-900/80 bg-emerald-50 dark:bg-emerald-950/40 p-3 text-xs text-emerald-800 dark:text-emerald-200">
                  <CheckCircle2 className="w-4 h-4 shrink-0 mt-0.5" />
                  <div className="space-y-0.5">
                    <div className="font-semibold">
                      {t('Undangan valid', 'Invitation accepted')} {inviteInfo.note ? `· ${inviteInfo.note}` : ''}
                    </div>
                    <div className="text-[11px] opacity-90">
                      {t('Kuota', 'Quota')}: {inviteInfo.quotaBytes > 0 ? formatQuota(inviteInfo.quotaBytes) : t('Ruang bersama', 'Shared storage')} · {t('Berlaku s/d', 'Valid until')}{' '}
                      {formatDateTime(inviteInfo.expiresAt)}
                    </div>
                  </div>
                </div>
              )}

              <div className="grid gap-2.5 sm:grid-cols-2">
                <div>
                  <label htmlFor="reg-username" className="block text-xs font-medium mb-1.5">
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
                    className="w-full px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 text-sm"
                  />
                </div>
                <div>
                  <label htmlFor="reg-display" className="block text-xs font-medium mb-1.5">
                    {t('Nama lengkap (opsional)', 'Full name (optional)')}
                  </label>
                  <input
                    id="reg-display"
                    type="text"
                    autoComplete="name"
                    value={regDisplayName}
                    onChange={(e) => setRegDisplayName(e.target.value)}
                    placeholder="Siti Aminah"
                    className="w-full px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 text-sm"
                  />
                </div>
              </div>

              <div>
                <label htmlFor="reg-email" className="block text-xs font-medium mb-1.5">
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
                    className="w-full pl-9 pr-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 text-sm"
                  />
                </div>
              </div>

              <div>
                <label htmlFor="reg-pwd" className="block text-xs font-medium mb-1.5">
                  {t('Kata sandi (min. 8 karakter)', 'Password (at least 8 characters)')}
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
                    className="w-full pl-9 pr-11 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 text-sm"
                  />
                  <button
                    type="button"
                    onClick={() => setShowPwd((v) => !v)}
                    aria-label={showPwd ? t('Sembunyikan kata sandi', 'Hide password') : t('Tampilkan kata sandi', 'Show password')}
                    className="absolute right-1.5 top-1/2 -translate-y-1/2 grid size-9 place-items-center rounded-md text-[var(--muted)] hover:text-[var(--ink)]"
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
                  {t('Username atau email', 'Username or email')}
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
                    className="w-full pl-9 pr-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 text-sm"
                  />
                </div>
              </div>

              <div>
                <label htmlFor="login-pwd" className="block text-xs font-medium mb-1.5">
                  {t('Kata sandi', 'Password')}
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
                    className="w-full pl-9 pr-11 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 text-sm"
                  />
                  <button
                    type="button"
                    onClick={() => setShowPwd((v) => !v)}
                    aria-label={showPwd ? t('Sembunyikan kata sandi', 'Hide password') : t('Tampilkan kata sandi', 'Show password')}
                    className="absolute right-1.5 top-1/2 -translate-y-1/2 grid size-9 place-items-center rounded-md text-[var(--muted)] hover:text-[var(--ink)]"
                  >
                    {showPwd ? <EyeOff className="w-4 h-4" /> : <Eye className="w-4 h-4" />}
                  </button>
                </div>
              </div>
            </>
          ) : (
            <div className="space-y-3">
              <div className="rounded-lg bg-[var(--accent-wash)] border border-[var(--rule)] p-3 text-xs text-[var(--accent-text)]">
                {t('Masukkan 6 digit kode dari aplikasi autentikator Anda, atau gunakan salah satu kode pemulihan.', 'Enter the 6-digit code from your authenticator app, or use a recovery code.')}
              </div>
              <div>
                <label htmlFor="login-totp" className="block text-xs font-medium mb-1.5">
                  {t('Kode autentikasi 2FA / pemulihan', 'Two-factor or recovery code')}
                </label>
                <input
                  id="login-totp"
                  type="text"
                  autoComplete="one-time-code"
                  required
                  autoFocus
                  value={totpCode}
                  onChange={(e) => setTotpCode(e.target.value)}
                  placeholder={t('123456 atau XXXX-XXXX', '123456 or XXXX-XXXX')}
                  className="w-full px-3 py-2 rounded-lg border border-zinc-300 dark:border-zinc-700 text-sm font-mono tracking-wider text-center"
                />
              </div>
              <button
                type="button"
                disabled={submitting}
                onClick={() => {
                  setNeedsTwoFactor(false);
                  setTotpCode('');
                  setError(null);
                }}
                className="text-xs text-[var(--muted)] hover:text-[var(--ink)]"
              >
                {t('← Kembali ganti akun', '← Switch accounts')}
              </button>
            </div>
          )}

          <button
            type="submit"
            disabled={submitting || (mode === 'register' && checkingInvite)}
            className="w-full py-2.5 rounded-lg action-primary disabled:opacity-50 text-sm font-medium transition flex items-center justify-center gap-1.5"
          >
            {mode === 'register' ? (
              <>
                <UserPlus className="w-4 h-4" />
                <span>{submitting ? t('Mendaftarkan akun…', 'Creating your account…') : t('Buat akun & masuk', 'Create account and sign in')}</span>
              </>
            ) : submitting ? (
              t('Memverifikasi…', 'Verifying…')
            ) : needsTwoFactor ? (
              t('Verifikasi & masuk', 'Verify and sign in')
            ) : (
              t('Masuk', 'Sign in')
            )}
          </button>
          </fieldset>
        </form>

        <div className="pt-4 border-t border-[var(--rule)] text-center">
          {mode === 'login' ? (
            <button
              type="button"
              disabled={submitting}
              onClick={() => {
                setMode('register');
                setError(null);
                setNeedsTwoFactor(false);
                setShowPwd(false);
                setTotpCode('');
              }}
              className="text-xs font-medium text-[var(--accent-text)] hover:underline inline-flex items-center gap-1"
            >
              <Ticket className="w-3.5 h-3.5" /> {t('Daftar dengan kode undangan', 'Sign up with an invitation code')}
            </button>
          ) : (
            <button
              type="button"
              disabled={submitting}
              onClick={() => {
                inviteVersion.current++;
                setCheckingInvite(false);
                setMode('login');
                setError(null);
                setShowPwd(false);
              }}
              className="text-xs font-medium text-[var(--accent-text)] hover:underline"
            >
              {t('Sudah punya akun? Masuk di sini', 'Already have an account? Sign in')}
            </button>
          )}
        </div>
      </main>
    </div>
  );
}
