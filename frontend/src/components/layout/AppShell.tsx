import { createContext, Fragment, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { NavLink, useLocation } from 'react-router-dom';
import {
  HardDrive,
  Link2,
  LogOut,
  Menu,
  Moon,
  Shield,
  ShieldCheck,
  Sun,
  Trash2,
  Users,
  X,
} from 'lucide-react';
import { useAuth } from '../../contexts/AuthContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { Brand } from '../Brand';
import { formatBytes, formatQuota } from '../../utils/format';
import { UploadQueueDrawer } from '../uploads/UploadQueueDrawer';
import { AccountSecurityModal } from './AccountSecurityModal';
import { ConfirmDialog } from '../ConfirmDialog';

export const WorkspaceSearchSlot = createContext<HTMLDivElement | null>(null);

export function AppShell({ children }: { children: ReactNode }) {
  const { user, storagePool, logout } = useAuth();
  const { resolved, cycleTheme } = useTheme();
  const { showToast } = useToast();
  const [searchSlot, setSearchSlot] = useState<HTMLDivElement | null>(null);
  const [mobileOpen, setMobileOpen] = useState(false);
  const [securityOpen, setSecurityOpen] = useState(false);
  const [logoutOpen, setLogoutOpen] = useState(false);
  const [loggingOut, setLoggingOut] = useState(false);
  const [logoutError, setLogoutError] = useState('');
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
  }, [pathname]);

  const openSecurity = () => {
    setMobileOpen(false);
    setSecurityOpen(true);
  };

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
  const nameParts = nameSource.split(/\s+/).filter(Boolean);
  const initials = nameParts.length >= 2
    ? `${nameParts[0][0]}${nameParts[1][0]}`.toUpperCase()
    : (nameParts[0] || '?').slice(0, 2).toUpperCase();

  const navItems = [
    { to: '/drive', label: 'Drive Saya', icon: HardDrive },
    { to: '/shared', label: 'Dibagikan ke saya', icon: Users },
    { to: '/shares', label: 'Tautan publik', icon: Link2 },
    { to: '/trash', label: 'Sampah', icon: Trash2 },
    ...(user.role === 'ADMIN' ? [{ to: '/admin', label: 'Admin server', icon: Shield }] : []),
  ];

  const requestLogout = () => {
    setLogoutError('');
    setLogoutOpen(true);
  };

  const confirmLogout = async () => {
    if (loggingOut) return;
    setLoggingOut(true);
    setLogoutError('');
    try {
      await logout();
      setLogoutOpen(false);
      showToast('info', 'Berhasil keluar dari akun');
    } catch {
      setLogoutError('Gagal keluar dari akun. Periksa koneksi, lalu coba lagi.');
    } finally {
      setLoggingOut(false);
    }
  };

  const renderAccountChip = (stretch = false) => (
    <button
      type="button"
      onClick={openSecurity}
      title="Keamanan & sesi"
      className={`flex items-center gap-2 min-w-0 rounded-lg px-2 py-1 text-left transition-colors hover:bg-[var(--bg-hover)] ${stretch ? 'flex-1' : 'max-w-[13rem]'}`}
    >
      <span
        aria-hidden="true"
        className="w-7 h-7 shrink-0 rounded-full flex items-center justify-center text-[11px] font-bold bg-[var(--accent-wash)] text-[var(--accent-text)]"
      >
        {initials}
      </span>
      <span className="min-w-0 leading-tight">
        <span className="block truncate text-[12px] font-semibold text-[var(--ink)]">{user.displayName}</span>
        <span className="block truncate text-[10px] font-mono text-[var(--muted)]">
          @{user.username}{user.role === 'ADMIN' && ' · Admin'}
        </span>
      </span>
    </button>
  );

  const renderAccount = (mobile = false) => (
    <div className="rail-user">
      {mobile ? (
        <>
          {renderAccountChip(true)}
          <div className="flex items-center gap-0.5 shrink-0">
            <button
              type="button"
              onClick={cycleTheme}
              aria-label="Ubah tema terang atau gelap"
              title={resolved === 'dark' ? 'Mode terang' : 'Mode gelap'}
              className="rail-icon"
            >
              {resolved === 'dark' ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
            </button>
            <button
              type="button"
              onClick={requestLogout}
              aria-haspopup="dialog"
              aria-label="Keluar dari akun"
              title="Keluar"
              className="rail-icon"
            >
              <LogOut className="w-4 h-4" />
            </button>
          </div>
        </>
      ) : (
        <>
          <button
            type="button"
            onClick={cycleTheme}
            aria-label="Ubah tema terang atau gelap"
            title={resolved === 'dark' ? 'Mode terang' : 'Mode gelap'}
            className="rail-icon shrink-0"
          >
            {resolved === 'dark' ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
          </button>
          <button
            type="button"
            onClick={openSecurity}
            aria-label="Keamanan akun dan sesi"
            title="Keamanan & sesi"
            className="rail-icon shrink-0"
          >
            <ShieldCheck className="w-4 h-4" />
          </button>
          <span aria-hidden="true" className="h-4 w-px bg-[var(--rule)] mx-1 shrink-0" />
          {renderAccountChip()}
          <button
            type="button"
            onClick={requestLogout}
            aria-haspopup="dialog"
            aria-label="Keluar dari akun"
            title="Keluar"
            className="rail-icon shrink-0"
          >
            <LogOut className="w-4 h-4" />
          </button>
        </>
      )}
    </div>
  );

  const renderSidebarContent = (mobile = false) => (
    <div className="workspace-rail">
      {mobile && <div className="rail-brand">
        <Brand />
        <button
          type="button"
          onClick={() => setMobileOpen(false)}
          aria-label="Tutup menu"
          className="rail-icon lg:hidden!"
        >
          <X className="w-4 h-4" />
        </button>
      </div>}

      {/* Navigation */}
      <nav className="rail-links" aria-label="Menu utama">
        <span className="rail-section">Penyimpanan</span>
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

      <section className="rail-storage" aria-label="Penyimpanan">
        <div className="flex flex-wrap items-baseline justify-between gap-1">
          <h2 className="text-sm font-semibold">Penyimpanan</h2>
          <span className="text-xs text-[var(--muted)]">{user.quotaBytes > 0 ? formatQuota(user.quotaBytes) : 'Bersama'}</span>
        </div>
        {poolTotal > 0 && <div aria-hidden="true" className="my-3 flex h-1.5 overflow-hidden rounded-full bg-[var(--rule)]">
          <span style={{ width: `${selfPct}%`, backgroundColor: meterColor }} />
          <span className="bg-[var(--muted)]" style={{ width: `${othersPct}%` }} />
        </div>}
        <dl className="mt-2">
          <dt>Terpakai oleh Anda</dt><dd>{formatBytes(selfUsed)}</dd>
          {!isPersonalQuota && storagePool && storagePool.otherMembersBytes > 0 && <><dt>Anggota lain</dt><dd>{formatBytes(storagePool.otherMembersBytes)}</dd></>}
          {storagePool && <><dt>Tersedia</dt><dd style={storagePool.effectiveFreeBytes > 0 ? { color: 'var(--success)' } : undefined}>{formatBytes(storagePool.effectiveFreeBytes)}</dd></>}
          {user.quotaBytes === 0 && storagePool && storagePool.diskTotalBytes > 0 && <><dt>Kapasitas disk</dt><dd>{formatBytes(storagePool.diskTotalBytes)}</dd></>}
        </dl>
      </section>
      {mobile && renderAccount(true)}
    </div>
  );

  return (
    <div className="workspace-shell">
      <a href="#main-content" className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-lg focus:bg-sky-700 focus:px-4 focus:py-2 focus:text-white">
        Langsung ke konten utama
      </a>
      <header className="workspace-mast">
        <div className="flex items-center gap-2.5">
          <button
            type="button"
            ref={menuButtonRef}
            onClick={() => setMobileOpen(true)}
            aria-label="Buka navigasi"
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
        <div className="workspace-account hidden min-w-0 lg:block">{renderAccount(false)}</div>
        <div className="col-start-2 row-start-1 flex items-center gap-1 lg:hidden">
          <button
            type="button"
            onClick={cycleTheme}
            aria-label="Ubah tema"
            title={resolved === 'dark' ? 'Mode terang' : 'Mode gelap'}
            className="grid size-11 place-items-center rounded-lg text-[var(--muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--ink)]"
          >
            {resolved === 'dark' ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
          </button>
          <button
            type="button"
            onClick={openSecurity}
            aria-label="Pengaturan keamanan"
            title="Keamanan & sesi"
            className="grid size-11 place-items-center rounded-lg text-[var(--muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--ink)]"
          >
            <ShieldCheck className="w-4 h-4" />
          </button>
        </div>
      </header>

      {/* Desktop Sidebar */}
      <aside className="workspace-sidebar hidden lg:block">{renderSidebarContent()}</aside>

      {/* Mobile Drawer */}
      {mobileOpen && (
        <dialog
          ref={drawerRef}
          id="mobile-navigation"
          aria-label="Navigasi Dikaricloud"
          className="fixed inset-0 m-0 h-dvh max-h-none w-full max-w-none bg-transparent text-inherit backdrop:bg-zinc-950/60"
          onCancel={(event) => { event.preventDefault(); setMobileOpen(false); }}
          onClick={(event) => { if (event.target === event.currentTarget) setMobileOpen(false); }}
        >
          <div className="h-full w-72 max-w-[85vw] shadow-xl">{renderSidebarContent(true)}</div>
        </dialog>
      )}

      {/* Main Content */}
      <main id="main-content" tabIndex={-1} className="flex-1 min-w-0 flex flex-col scroll-mt-14 lg:scroll-mt-0">
        <WorkspaceSearchSlot.Provider value={searchSlot}>{children}</WorkspaceSearchSlot.Provider>
      </main>

      <UploadQueueDrawer />
      {securityOpen && <AccountSecurityModal onClose={() => setSecurityOpen(false)} />}
      {logoutOpen && (
        <ConfirmDialog
          title="Keluar dari akun?"
          description={<>Sesi <strong>@{user.username}</strong> di browser ini akan berakhir. Unggahan yang belum selesai akan dihentikan.</>}
          confirmLabel="Keluar"
          busy={loggingOut}
          error={logoutError}
          onCancel={() => setLogoutOpen(false)}
          onConfirm={() => void confirmLogout()}
        />
      )}
    </div>
  );
}
