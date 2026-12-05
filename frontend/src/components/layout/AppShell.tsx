import { useLanguage } from '../../i18n';
import { createContext, Fragment, useEffect, useLayoutEffect, useRef, useState, type Dispatch, type ReactNode, type SetStateAction } from 'react';
import { Link, NavLink, useLocation } from 'react-router-dom';
import {
  ChevronDown,
  HardDrive,
  Link2,
  LogOut,
  Settings,
  Menu,
  Moon,
  Shield,
  Sun,
  Trash2,
  Users,
  X,
} from 'lucide-react';
import type { SharedCopyItem } from '../../api/client';
import { useAuth } from '../../contexts/AuthContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { ConfirmDialog } from '../ConfirmDialog';
import { AccountAvatar } from './AccountAvatar';
import { Brand } from '../Brand';
import { formatBytes, formatQuota } from '../../utils/format';
import { UploadQueueDrawer } from '../uploads/UploadQueueDrawer';

export const WorkspaceSearchSlot = createContext<HTMLDivElement | null>(null);

type DriveClipboardEntry =
  | { mode: 'move' | 'copy'; ids: string[]; sharedItems?: never }
  | { mode: 'copy'; ids: string[]; sharedItems: SharedCopyItem[] };

export const WorkspaceDriveClipboard = createContext<[
  DriveClipboardEntry | null,
  Dispatch<SetStateAction<DriveClipboardEntry | null>>,
] | null>(null);

export function AppShell({ children }: { children: ReactNode }) {
  const { t } = useLanguage();
  const { user, storagePool, logout } = useAuth();
  const { resolved, cycleTheme } = useTheme();
  const { showToast } = useToast();
  const driveClipboard = useState<DriveClipboardEntry | null>(null);
  const [searchSlot, setSearchSlot] = useState<HTMLDivElement | null>(null);
  const [mobileOpen, setMobileOpen] = useState(false);
  const [logoutOpen, setLogoutOpen] = useState(false);
  const [loggingOut, setLoggingOut] = useState(false);
  const [logoutError, setLogoutError] = useState('');
  const accountMenu = useRef<HTMLDetailsElement>(null);
  const accountTrigger = useRef<HTMLElement>(null);
  const drawerRef = useRef<HTMLDialogElement>(null);
  const menuButtonRef = useRef<HTMLButtonElement>(null);
  const { pathname } = useLocation();

  useLayoutEffect(() => {
    const drawer = drawerRef.current;
    if (!mobileOpen || !drawer) return;
    drawer.showModal();
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    const desktop = window.matchMedia('(min-width: 64rem)');
    const closeOnDesktop = () => {
      if (desktop.matches) setMobileOpen(false);
    };
    desktop.addEventListener('change', closeOnDesktop);
    closeOnDesktop();
    return () => {
      desktop.removeEventListener('change', closeOnDesktop);
      document.body.style.overflow = previousOverflow;
      drawer.close();
      if (!desktop.matches) menuButtonRef.current?.focus({ preventScroll: true });
    };
  }, [mobileOpen]);

  useEffect(() => {
    setMobileOpen(false);
    if (accountMenu.current) accountMenu.current.open = false;
  }, [pathname]);

  useEffect(() => {
    const closeOnOutsidePress = (event: PointerEvent) => {
      const menu = accountMenu.current;
      if (menu?.open && event.target instanceof Node && !menu.contains(event.target)) menu.open = false;
    };
    document.addEventListener('pointerdown', closeOnOutsidePress);
    return () => document.removeEventListener('pointerdown', closeOnOutsidePress);
  }, []);

  if (!user) return null;

  const isPersonalQuota =
    user.quotaBytes > 0 &&
    (!storagePool || storagePool.diskTotalBytes === 0 || user.quotaBytes < storagePool.diskTotalBytes);
  const poolTotal = isPersonalQuota ? user.quotaBytes : storagePool?.diskTotalBytes ?? 0;
  const selfUsed = storagePool?.userUsedBytes ?? user.usedBytes;
  const selfPct = poolTotal > 0 ? Math.min(100, selfUsed / poolTotal * 100) : 0;
  const othersPct =
    !isPersonalQuota && storagePool && poolTotal > 0
      ? Math.min(100 - selfPct, storagePool.otherMembersBytes / poolTotal * 100)
      : 0;
  const usagePct = selfPct + othersPct;
  const meterColor = usagePct >= 90 ? 'var(--danger)' : usagePct >= 75 ? 'var(--warning)' : 'var(--accent)';

  const nameSource = (user.displayName || user.username || '').trim();

  const navItems = [
    { to: '/drive', label: t("Drive Saya", "My Drive"), icon: HardDrive },
    { to: '/shared', label: t("Dibagikan ke saya", "Shared with me"), icon: Users },
    { to: '/shares', label: t("Tautan publik", "Public links"), icon: Link2 },
    { to: '/trash', label: t("Sampah", "Trash"), icon: Trash2 },
    ...(user.role === 'ADMIN' ? [{ to: '/admin', label: t("Admin server", "Server admin"), icon: Shield }] : []),
  ];

  const closeAccount = () => {
    accountTrigger.current?.focus({ preventScroll: true });
    if (accountMenu.current) accountMenu.current.open = false;
  };

  const requestLogout = () => {
    closeAccount();
    setLogoutError('');
    setLogoutOpen(true);
  };

  async function confirmLogout() {
    if (loggingOut) return;
    setLoggingOut(true);
    setLogoutError('');
    try {
      await logout();
      showToast('info', t('Berhasil keluar dari akun', 'Signed out'));
    } catch {
      setLogoutError(t('Gagal keluar dari akun. Periksa koneksi, lalu coba lagi.', 'Could not sign out. Check your connection and try again.'));
    } finally {
      setLoggingOut(false);
    }
  }

  const renderSidebarContent = (mobile = false) => (
    <div className="workspace-rail">
      {mobile && <div className="rail-brand">
        <Brand />
        <button
          type="button"
          onClick={() => setMobileOpen(false)}
          aria-label={t("Tutup menu", "Close menu")}
          className="rail-icon lg:hidden!"
        >
          <X className="w-4 h-4" />
        </button>
      </div>}

      {/* Navigation */}
      <nav className="rail-links" aria-label={t("Menu utama", "Main menu")}>
        <span className="rail-section">{t("Penyimpanan", "Storage")}</span>
        {navItems.map((item) => {
          const Icon = item.icon;
          return (
            <Fragment key={item.to}>
              {item.to === '/admin' && <span className="rail-section">Server</span>}
              <NavLink
                to={item.to}
                onClick={() => setMobileOpen(false)}
                className="rail-link"
              >
                <Icon className="w-4 h-4 shrink-0" />
                <span>{item.label}</span>
              </NavLink>
            </Fragment>
          );
        })}
      </nav>

      <section className="rail-storage" aria-label={t("Penyimpanan", "Storage")}>
        <div className="flex flex-wrap items-baseline justify-between gap-1">
          <h2 className="text-sm font-semibold">{t("Penyimpanan", "Storage")}</h2>
          <span className="text-xs text-[var(--muted)]">{user.quotaBytes > 0 ? formatQuota(user.quotaBytes) : t("Bersama", "Shared")}</span>
        </div>
        {poolTotal > 0 && <div aria-hidden="true" className="my-3 flex h-1.5 overflow-hidden rounded-full bg-[var(--rule)]">
          <span style={{ width: `${selfPct}%`, backgroundColor: meterColor }} />
          <span className="bg-[var(--muted)]" style={{ width: `${othersPct}%` }} />
        </div>}
        <dl className="mt-2">
          <dt>{t("Terpakai oleh Anda", "Used by you")}</dt><dd>{formatBytes(selfUsed)}</dd>
          {!isPersonalQuota && storagePool && storagePool.otherMembersBytes > 0 && <><dt>{t("Anggota lain", "Other members")}</dt><dd>{formatBytes(storagePool.otherMembersBytes)}</dd></>}
          {storagePool && <><dt>{t("Tersedia", "Available")}</dt><dd style={storagePool.effectiveFreeBytes > 0 ? { color: 'var(--success)' } : undefined}>{formatBytes(storagePool.effectiveFreeBytes)}</dd></>}
          {user.quotaBytes === 0 && storagePool && storagePool.diskTotalBytes > 0 && <><dt>{t("Kapasitas disk", "Disk capacity")}</dt><dd>{formatBytes(storagePool.diskTotalBytes)}</dd></>}
        </dl>
      </section>
    </div>
  );

  return (
    <div className="workspace-shell">
      <a href="#main-content" className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-lg focus:bg-sky-700 focus:px-4 focus:py-2 focus:text-white">
        {t("Langsung ke konten utama", "Skip to main content")}
      </a>
      <header className="workspace-mast">
        <div className="flex items-center gap-2.5">
          <button
            type="button"
            ref={menuButtonRef}
            onClick={() => setMobileOpen(true)}
            aria-label={t("Buka navigasi", "Open navigation")}
            aria-haspopup="dialog"
            aria-expanded={mobileOpen}
            aria-controls={mobileOpen ? 'mobile-navigation' : undefined}
            className="grid size-11 lg:hidden -ml-2 place-items-center rounded-lg text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]"
          >
            <Menu className="w-5 h-5" />
          </button>
          <Brand />
        </div>
        <div ref={setSearchSlot} className="workspace-search-slot" />
        <div className="workspace-account">
          <button
            type="button"
            onClick={cycleTheme}
            aria-label={t("Ubah tema", "Change theme")}
            title={resolved === 'dark' ? t("Mode terang", "Light mode") : t("Mode gelap", "Dark mode")}
            className="account-theme"
          >
            {resolved === 'dark' ? <Sun className="size-4" /> : <Moon className="size-4" />}
          </button>
          <details ref={accountMenu} className="account-dropdown"
            onBlur={event => {
              if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) {
                event.currentTarget.open = false;
              }
            }}
            onKeyDown={event => {
              if (event.key === 'Escape' && event.currentTarget.open) {
                event.stopPropagation();
                closeAccount();
              }
            }}>
            <summary ref={accountTrigger} className="account-trigger" aria-label={t("Menu profil", "Profile menu")}>
              <AccountAvatar name={nameSource} />
              <span className="account-trigger-name hidden min-w-0 truncate lg:block">{nameSource}</span>
              <ChevronDown aria-hidden="true" className="account-chevron size-3.5 shrink-0 text-[var(--muted)]" />
            </summary>
            <div className="account-popover">
              <div className="account-popover-identity grid gap-0.5 px-3 pt-2 pb-3">
                <span className="truncate text-sm font-semibold">{nameSource}</span>
                <span className="account-handle truncate">@{user.username}</span>
              </div>
              <Link to="/settings" className="account-action" onClick={closeAccount}>
                <Settings aria-hidden="true" className="size-4 shrink-0" />{t("Pengaturan", "Settings")}
              </Link>
              <button type="button" aria-haspopup="dialog" className="account-action account-logout" onClick={requestLogout}>
                <LogOut aria-hidden="true" className="size-4 shrink-0" />{t("Keluar", "Sign out")}
              </button>
            </div>
          </details>
        </div>
      </header>

      {/* Desktop Sidebar */}
      <aside className="workspace-sidebar hidden lg:block">{renderSidebarContent()}</aside>

      {/* Mobile Drawer */}
      {mobileOpen && (
        <dialog
          ref={drawerRef}
          id="mobile-navigation"
          aria-label={t("Navigasi Dikaricloud", "Dikaricloud navigation")}
          className="fixed inset-0 m-0 h-dvh max-h-none w-full max-w-none bg-transparent text-inherit backdrop:bg-zinc-950/60"
          onCancel={(event) => { event.preventDefault(); setMobileOpen(false); }}
          onClick={(event) => { if (event.target === event.currentTarget) setMobileOpen(false); }}
        >
          <div className="h-full w-72 max-w-[85vw] shadow-xl">{renderSidebarContent(true)}</div>
        </dialog>
      )}

      {/* Main Content */}
      <main id="main-content" tabIndex={-1} className="flex-1 min-w-0 flex flex-col scroll-mt-14 focus:outline-none lg:scroll-mt-0">
        <WorkspaceDriveClipboard.Provider value={driveClipboard}>
          <WorkspaceSearchSlot.Provider value={searchSlot}>{children}</WorkspaceSearchSlot.Provider>
        </WorkspaceDriveClipboard.Provider>
      </main>

      <UploadQueueDrawer />
      {logoutOpen && <ConfirmDialog title={t('Keluar dari akun?', 'Sign out?')}
        description={t(`Sesi @${user.username} di browser ini akan berakhir. Unggahan yang belum selesai akan dihentikan.`,
          `Your @${user.username} session in this browser will end. Incomplete uploads will stop.`)}
        confirmLabel={t('Keluar', 'Sign out')} busy={loggingOut} error={logoutError}
        onCancel={() => setLogoutOpen(false)} onConfirm={() => void confirmLogout()} />}
    </div>
  );
}
