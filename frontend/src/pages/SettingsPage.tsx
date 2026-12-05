import { useEffect, useState, type FormEvent } from 'react';
import { Languages, ShieldCheck, UserRound } from 'lucide-react';
import { Link, useSearchParams } from 'react-router-dom';
import { ApiRequestError } from '../api/client';
import { AccountAvatar } from '../components/layout/AccountAvatar';
import { AccountSecurity } from '../components/layout/AccountSecurity';
import { useAuth } from '../contexts/AuthContext';
import { useToast } from '../contexts/ToastContext';
import { LanguageMenu, useLanguage } from '../i18n';
import type { User } from '../types/api';

const field = 'w-full min-h-11 rounded-lg border border-[var(--rule)] bg-[var(--paper)] px-3 text-sm';
const label = 'grid gap-1.5 text-sm font-medium';

function ProfileForm({ user, active }: { user: User; active: boolean }) {
  const { t } = useLanguage();
  const { updateProfile } = useAuth();
  const { showToast } = useToast();
  const [username, setUsername] = useState(user.username);
  const [email, setEmail] = useState(user.email);
  const [displayName, setDisplayName] = useState(user.displayName);
  const [password, setPassword] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const changed = username.trim() !== user.username || email.trim().toLowerCase() !== user.email
    || (displayName.trim() || username.trim()) !== user.displayName;

  useEffect(() => {
    if (!active) setPassword('');
  }, [active]);

  async function save(event: FormEvent) {
    event.preventDefault();
    if (saving || !changed) return;
    setSaving(true);
    setError('');
    try {
      const saved = await updateProfile({ username, email, displayName }, password);
      setUsername(saved.username);
      setEmail(saved.email);
      setDisplayName(saved.displayName);
      setPassword('');
      showToast('success', t('Profil disimpan.', 'Profile saved.'));
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : t('Gagal menyimpan profil. Coba lagi.', 'Could not save your profile. Try again.'));
    } finally {
      setSaving(false);
    }
  }

  return <form onSubmit={save}>
    <fieldset disabled={saving} className="grid gap-4">
      <legend className="sr-only">{t('Edit profil', 'Edit profile')}</legend>
      <label className={label}>{t('Nama tampilan', 'Display name')}
        <input className={field} autoComplete="name" maxLength={120} value={displayName} onChange={e => setDisplayName(e.target.value)} />
      </label>
      <div className="grid gap-4 sm:grid-cols-2">
        <label className={label}>{t('Nama pengguna', 'Username')}
          <input className={field} autoComplete="username" required pattern="[a-zA-Z0-9._\x2D]{3,40}"
            title={t('3–40 huruf, angka, titik, garis bawah, atau tanda hubung.', '3–40 letters, digits, periods, underscores, or hyphens.')}
            maxLength={40} value={username} onChange={e => setUsername(e.target.value)} />
        </label>
        <label className={label}>Email
          <input className={field} autoComplete="email" type="email" required maxLength={120} value={email} onChange={e => setEmail(e.target.value)} />
        </label>
      </div>
      {changed && <label className={label}>{t('Konfirmasi dengan kata sandi saat ini', 'Confirm with your current password')}
        <input className={field} type="password" autoComplete="current-password" required value={password} onChange={e => setPassword(e.target.value)} />
      </label>}
      {error && <p role="alert" className="text-sm text-[var(--danger)]">{error}</p>}
      <div className="flex flex-wrap items-center justify-end gap-2 border-t border-[var(--rule)] pt-4">
        {changed && <button type="button" onClick={() => {
          setUsername(user.username);
          setEmail(user.email);
          setDisplayName(user.displayName);
          setPassword('');
          setError('');
        }} className="management-button">
          {t('Batal', 'Cancel')}
        </button>}
        <button type="submit" disabled={!changed || saving} className="action-primary settings-save min-h-11 rounded-lg px-4 text-sm font-semibold">
          {saving ? t('Menyimpan…', 'Saving…') : t('Simpan profil', 'Save profile')}
        </button>
      </div>
    </fieldset>
  </form>;
}

export default function SettingsPage() {
  const { t } = useLanguage();
  const { user } = useAuth();
  const [params] = useSearchParams();
  if (!user) return null;

  const name = user.displayName || user.username;
  const sections = [
    { id: 'profile', label: t('Profil', 'Profile'), icon: UserRound },
    { id: 'language', label: t('Bahasa', 'Language'), icon: Languages },
    { id: 'security', label: t('Keamanan & sesi', 'Security and sessions'), icon: ShieldCheck },
  ];
  const section = sections.find(({ id }) => id === params.get('section')) ?? sections[0];

  return <div className="workspace-page management-page settings-page">
    <h1 className="page-title">{t('Pengaturan', 'Settings')}</h1>
    <div className="settings-layout">
      <aside className="settings-rail">
        <div className="settings-identity flex min-w-0 items-center gap-3 p-4">
          <AccountAvatar name={name} large />
          <div className="min-w-0">
            <p className="truncate text-sm font-semibold">{name}</p>
            <p className="account-handle truncate">@{user.username}</p>
          </div>
        </div>
        <nav aria-label={t('Bagian pengaturan', 'Settings sections')} className="settings-nav">
          {sections.map(({ id, label, icon: Icon }) => <Link key={id}
            to={id === 'profile' ? '/settings' : '/settings?section=' + id}
            aria-current={section.id === id ? 'page' : undefined}
            className="management-nav-link">
            <Icon aria-hidden="true" className="size-4 shrink-0" />{label}
          </Link>)}
        </nav>
      </aside>
      <div className="min-w-0">
        <section aria-labelledby="settings-profile-title" hidden={section.id !== 'profile'} className="management-panel">
          <h2 id="settings-profile-title" className="management-heading">{t('Profil', 'Profile')}</h2>
          <ProfileForm key={user.id} user={user} active={section.id === 'profile'} />
        </section>
        {section.id === 'language' && <section aria-labelledby="settings-language-title" className="management-panel">
          <h2 id="settings-language-title" className="management-heading">{t('Bahasa', 'Language')}</h2>
          <div className="flex flex-wrap items-center justify-between gap-4">
            <p className="text-sm text-[var(--text-secondary)]">{t('Pilihan bahasa disimpan di browser ini.', 'Your language preference is saved in this browser.')}</p>
            <LanguageMenu />
          </div>
        </section>}
        {section.id === 'security' && <AccountSecurity />}
      </div>
    </div>
  </div>;
}
