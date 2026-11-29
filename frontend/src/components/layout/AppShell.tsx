import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { NavLink, useLocation } from 'react-router-dom';
import {
  Cloud,
  HardDrive,
  Link2,
  LogOut,
  Menu,
  Moon,
  Settings,
  Shield,
  Sun,
  Trash2,
  Users,
  X,
} from 'lucide-react';
import { useAuth } from '../../contexts/AuthContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { formatBytes, formatQuota } from '../../utils/format';
import { UploadQueueDrawer } from '../uploads/UploadQueueDrawer';
import { AccountSecurityModal } from './AccountSecurityModal';

export function AppShell({ children }: { children: ReactNode }) {
  const { user, storagePool, logout } = useAuth();
  const { resolved, cycleTheme } = useTheme();
  const { showToast } = useToast();
  const [mobileOpen, setMobileOpen] = useState(false);
  const [securityOpen, setSecurityOpen] = useState(false);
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

  const navItems = [
    { to: '/drive', label: 'Drive Saya', icon: HardDrive },
    { to: '/shared', label: 'Dibagikan ke Saya', icon: Users },
    { to: '/shares', label: 'Tautan Publik', icon: Link2 },
    { to: '/trash', label: 'Sampah', icon: Trash2 },
    ...(user.role === 'ADMIN' ? [{ to: '/admin', label: 'Admin Server', icon: Shield }] : []),
  ];

  const renderSidebarContent = () => (
    <div className="flex h-full flex-col overflow-y-auto overscroll-contain bg-white dark:bg-zinc-900 border-r border-zinc-200 dark:border-zinc-800">
      {/* Brand */}
      <div className="flex shrink-0 items-center justify-between px-5 h-15 border-b border-zinc-200 dark:border-zinc-800">
        <div className="flex items-center gap-2.5">
          <div className="w-8 h-8 rounded-lg bg-sky-600 flex items-center justify-center text-white">
            <Cloud className="w-5 h-5" />
          </div>
          <div>
            <div className="text-sm font-bold tracking-tight leading-none">Dikaricloud</div>
            <div className="text-[11px] text-zinc-500 dark:text-zinc-400 mt-0.5">Personal Cloud</div>
          </div>
        </div>
        <button
          type="button"
          onClick={() => setMobileOpen(false)}
          aria-label="Tutup menu"
          className="lg:hidden grid size-11 place-items-center rounded-lg text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800"
        >
          <X className="w-4 h-4" />
        </button>
      </div>

      {/* Navigation */}
      <nav className="grow shrink-0 p-3 space-y-1" aria-label="Menu utama">
        {navItems.map((item) => {
          const Icon = item.icon;
          return (
            <NavLink
              key={item.to}
              to={item.to}
              onClick={() => setMobileOpen(false)}
              className={({ isActive }) =>
                `flex items-center gap-3 px-3 py-2.5 rounded-lg text-sm font-medium transition ${
                  isActive
                    ? 'bg-sky-50 text-sky-700 dark:bg-sky-950/60 dark:text-sky-300'
                    : 'text-zinc-600 dark:text-zinc-400 hover:bg-zinc-100 dark:hover:bg-zinc-800/70 hover:text-zinc-900 dark:hover:text-zinc-100'
                }`
              }
            >
              <Icon className="w-4 h-4 shrink-0" />
              <span>{item.label}</span>
            </NavLink>
          );
        })}
      </nav>

      {/* Storage usage */}
      <div className="px-4 py-3.5 mx-3 mb-3 rounded-xl bg-zinc-50 dark:bg-zinc-950/70 border border-zinc-200/80 dark:border-zinc-800 space-y-2">
        <div className="flex items-center justify-between text-xs">
          <span className="font-medium text-zinc-700 dark:text-zinc-300">Penyimpanan</span>
          <span className="text-[10px] text-zinc-500">
            {user.quotaBytes > 0 ? `Batas: ${formatQuota(user.quotaBytes)}` : 'Bersama'}
          </span>
        </div>

        {poolTotal > 0 && <div aria-hidden="true" className="h-2 w-full rounded-full bg-zinc-200 dark:bg-zinc-800 overflow-hidden flex">
          <div
            className="h-full bg-sky-600 transition-all duration-300"
            style={{ width: `${selfPct}%` }}
            title={`Anda: ${formatBytes(selfUsed)}`}
          />
          <div
            className="h-full bg-amber-500/85 transition-all duration-300"
            style={{ width: `${othersPct}%` }}
            title={`Anggota lain: ${formatBytes(storagePool?.otherMembersBytes || 0)}`}
          />
        </div>}

        <div className="space-y-0.5 text-[11px] text-zinc-500 dark:text-zinc-400">
          <div className="flex items-center justify-between">
            <span className="inline-flex items-center gap-1.5">
              <span className="w-2 h-2 rounded-full bg-sky-600" /> Anda
            </span>
            <span className="font-medium text-zinc-800 dark:text-zinc-200">{formatBytes(selfUsed)}</span>
          </div>
          {!isPersonalQuota && storagePool && storagePool.otherMembersBytes > 0 && (
            <div className="flex items-center justify-between">
              <span className="inline-flex items-center gap-1.5">
                <span className="w-2 h-2 rounded-full bg-amber-500" /> Anggota Lain
              </span>
              <span>{formatBytes(storagePool.otherMembersBytes)}</span>
            </div>
          )}
          {storagePool && (
            <div className="flex items-center justify-between pt-0.5 border-t border-zinc-200/60 dark:border-zinc-800/80">
              <span>Sisa Tersedia</span>
              <span className="font-medium text-emerald-600 dark:text-emerald-400">
                {formatBytes(storagePool.effectiveFreeBytes)}
              </span>
            </div>
          )}
          {user.quotaBytes === 0 && storagePool && storagePool.diskTotalBytes > 0 && (
            <div className="flex items-center justify-between text-[10px] text-zinc-400 dark:text-zinc-500">
              <span>Kapasitas Disk</span>
              <span>{formatBytes(storagePool.diskTotalBytes)}</span>
            </div>
          )}
        </div>
      </div>

      {/* User & Theme Controls */}
      <div className="p-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] border-t border-zinc-200 dark:border-zinc-800 space-y-2">
        <div className="flex items-center justify-between gap-2 px-2 py-1">
          <div className="min-w-0">
            <div className="flex items-center gap-1.5">
              <span className="text-xs font-semibold truncate">{user.displayName}</span>
              {user.role === 'ADMIN' && (
                <span className="px-1.5 py-0.5 text-[10px] font-semibold rounded bg-sky-500/15 text-sky-700 dark:text-sky-300">
                  ADMIN
                </span>
              )}
            </div>
            <div className="text-[11px] text-zinc-500 truncate">@{user.username}</div>
          </div>

          <div className="flex items-center gap-0.5 shrink-0">
            <button
              type="button"
              onClick={cycleTheme}
              aria-label="Ubah tema terang atau gelap"
              title={resolved === 'dark' ? 'Mode Terang' : 'Mode Gelap'}
              className="p-2 rounded-lg text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-100 hover:bg-zinc-100 dark:hover:bg-zinc-800"
            >
              {resolved === 'dark' ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
            </button>
            <button
              type="button"
              onClick={openSecurity}
              aria-label="Keamanan akun dan sesi"
              title="Keamanan & Sesi"
              className="p-2 rounded-lg text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-100 hover:bg-zinc-100 dark:hover:bg-zinc-800"
            >
              <Settings className="w-4 h-4" />
            </button>
            <button
              type="button"
              onClick={() => void logout().catch(() => showToast('error', 'Gagal keluar dari akun. Periksa koneksi lalu coba lagi.'))}
              aria-label="Keluar dari akun"
              title="Logout"
              className="p-2 rounded-lg text-zinc-500 hover:text-rose-600 hover:bg-rose-50 dark:hover:bg-rose-950/40"
            >
              <LogOut className="w-4 h-4" />
            </button>
          </div>
        </div>
      </div>
    </div>
  );

  return (
    <div className="min-h-dvh flex flex-col lg:flex-row bg-zinc-50 dark:bg-zinc-950">
      <a href="#main-content" className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-lg focus:bg-sky-700 focus:px-4 focus:py-2 focus:text-white">
        Langsung ke konten utama
      </a>
      {/* Mobile Header */}
      <header className="lg:hidden sticky top-0 z-30 flex items-center justify-between px-4 h-14 bg-white dark:bg-zinc-900 border-b border-zinc-200 dark:border-zinc-800">
        <div className="flex items-center gap-2.5">
          <button
            type="button"
            ref={menuButtonRef}
            onClick={() => setMobileOpen(true)}
            aria-label="Buka navigasi"
            aria-haspopup="dialog"
            aria-expanded={mobileOpen}
            aria-controls={mobileOpen ? 'mobile-navigation' : undefined}
            className="grid size-11 -ml-2 place-items-center rounded-lg text-zinc-600 dark:text-zinc-300 hover:bg-zinc-100 dark:hover:bg-zinc-800"
          >
            <Menu className="w-5 h-5" />
          </button>
          <div className="flex items-center gap-2">
            <div className="w-7 h-7 rounded-lg bg-sky-600 flex items-center justify-center text-white">
              <Cloud className="w-4 h-4" />
            </div>
            <span className="font-bold text-sm">Dikaricloud</span>
          </div>
        </div>
        <div className="flex items-center gap-1">
          <button
            type="button"
            onClick={cycleTheme}
            aria-label="Ubah tema"
            className="grid size-11 place-items-center rounded-lg text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800"
          >
            {resolved === 'dark' ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
          </button>
          <button
            type="button"
            onClick={openSecurity}
            aria-label="Pengaturan keamanan"
            className="grid size-11 place-items-center rounded-lg text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800"
          >
            <Settings className="w-4 h-4" />
          </button>
        </div>
      </header>

      {/* Desktop Sidebar */}
      <aside className="hidden lg:block w-64 shrink-0 h-dvh sticky top-0">{renderSidebarContent()}</aside>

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
          <div className="h-full w-72 max-w-[85vw] shadow-xl">{renderSidebarContent()}</div>
        </dialog>
      )}

      {/* Main Content */}
      <main id="main-content" tabIndex={-1} className="flex-1 min-w-0 flex flex-col scroll-mt-14 lg:scroll-mt-0">{children}</main>

      <UploadQueueDrawer />
      {securityOpen && <AccountSecurityModal onClose={() => setSecurityOpen(false)} />}
    </div>
  );
}
