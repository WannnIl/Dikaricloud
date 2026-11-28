import { useState, type ReactNode } from 'react';
import { NavLink } from 'react-router-dom';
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
import { formatBytes, formatQuota } from '../../utils/format';
import { UploadQueueDrawer } from '../uploads/UploadQueueDrawer';
import { AccountSecurityModal } from './AccountSecurityModal';

export function AppShell({ children }: { children: ReactNode }) {
  const { user, storagePool, logout } = useAuth();
  const { resolved, cycleTheme } = useTheme();
  const [mobileOpen, setMobileOpen] = useState(false);
  const [securityOpen, setSecurityOpen] = useState(false);

  if (!user) return null;

  const isPersonalQuota =
    user.quotaBytes > 0 &&
    (!storagePool || storagePool.diskTotalBytes === 0 || user.quotaBytes < storagePool.diskTotalBytes);
  const poolTotal = isPersonalQuota
    ? user.quotaBytes
    : storagePool && storagePool.diskTotalBytes > 0
      ? storagePool.diskTotalBytes
      : 1;
  const selfPct = storagePool
    ? Math.min(100, Math.max(storagePool.userUsedBytes > 0 ? 1 : 0, (storagePool.userUsedBytes / poolTotal) * 100))
    : Math.min(100, Math.max(user.usedBytes > 0 ? 1 : 0, (user.usedBytes / poolTotal) * 100));
  const othersPct =
    !isPersonalQuota && storagePool
      ? Math.min(100 - selfPct, Math.max(storagePool.otherMembersBytes > 0 ? 1 : 0, (storagePool.otherMembersBytes / poolTotal) * 100))
      : 0;

  const navItems = [
    { to: '/drive', label: 'Drive Saya', icon: HardDrive },
    { to: '/shared', label: 'Dibagikan ke Saya', icon: Users },
    { to: '/shares', label: 'Tautan Publik', icon: Link2 },
    { to: '/trash', label: 'Sampah', icon: Trash2 },
    ...(user.role === 'ADMIN' ? [{ to: '/admin', label: 'Admin Server', icon: Shield }] : []),
  ];

  const renderSidebarContent = () => (
    <div className="flex flex-col h-full bg-white dark:bg-zinc-900 border-r border-zinc-200 dark:border-zinc-800">
      {/* Brand */}
      <div className="flex items-center justify-between px-5 h-15 border-b border-zinc-200 dark:border-zinc-800">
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
          className="lg:hidden p-1.5 rounded-lg text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800"
        >
          <X className="w-4 h-4" />
        </button>
      </div>

      {/* Navigation */}
      <nav className="flex-1 p-3 space-y-1 overflow-y-auto" aria-label="Menu utama">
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

      {/* Google One Style Shared Family Storage Pool Meter */}
      <div className="px-4 py-3.5 mx-3 mb-3 rounded-xl bg-zinc-50 dark:bg-zinc-950/70 border border-zinc-200/80 dark:border-zinc-800 space-y-2">
        <div className="flex items-center justify-between text-xs">
          <span className="font-medium text-zinc-700 dark:text-zinc-300">Pool Penyimpanan</span>
          <span className="text-[10px] text-zinc-500">
            {user.quotaBytes > 0 ? `Batas: ${formatQuota(user.quotaBytes)}` : 'Pool Bersama'}
          </span>
        </div>

        <div className="h-2 w-full rounded-full bg-zinc-200 dark:bg-zinc-800 overflow-hidden flex">
          <div
            className="h-full bg-sky-600 transition-all duration-300"
            style={{ width: `${selfPct}%` }}
            title={`Anda: ${formatBytes(user.usedBytes)}`}
          />
          <div
            className="h-full bg-amber-500/85 transition-all duration-300"
            style={{ width: `${othersPct}%` }}
            title={`Anggota lain: ${formatBytes(storagePool?.otherMembersBytes || 0)}`}
          />
        </div>

        <div className="space-y-0.5 text-[11px] text-zinc-500 dark:text-zinc-400">
          <div className="flex items-center justify-between">
            <span className="inline-flex items-center gap-1.5">
              <span className="w-2 h-2 rounded-full bg-sky-600" /> Anda
            </span>
            <span className="font-medium text-zinc-800 dark:text-zinc-200">{formatBytes(user.usedBytes)}</span>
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
      <div className="p-3 border-t border-zinc-200 dark:border-zinc-800 space-y-2">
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
              onClick={() => setSecurityOpen(true)}
              aria-label="Keamanan akun dan sesi"
              title="Keamanan & Sesi"
              className="p-2 rounded-lg text-zinc-500 hover:text-zinc-900 dark:hover:text-zinc-100 hover:bg-zinc-100 dark:hover:bg-zinc-800"
            >
              <Settings className="w-4 h-4" />
            </button>
            <button
              type="button"
              onClick={() => void logout()}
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
    <div className="min-h-screen flex flex-col lg:flex-row bg-zinc-50 dark:bg-zinc-950">
      {/* Mobile Header */}
      <header className="lg:hidden sticky top-0 z-30 flex items-center justify-between px-4 h-14 bg-white dark:bg-zinc-900 border-b border-zinc-200 dark:border-zinc-800">
        <div className="flex items-center gap-2.5">
          <button
            type="button"
            onClick={() => setMobileOpen(true)}
            aria-label="Buka navigasi"
            className="p-2 -ml-2 rounded-lg text-zinc-600 dark:text-zinc-300 hover:bg-zinc-100 dark:hover:bg-zinc-800"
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
            className="p-2 rounded-lg text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800"
          >
            {resolved === 'dark' ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
          </button>
          <button
            type="button"
            onClick={() => setSecurityOpen(true)}
            aria-label="Pengaturan keamanan"
            className="p-2 rounded-lg text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800"
          >
            <Settings className="w-4 h-4" />
          </button>
        </div>
      </header>

      {/* Desktop Sidebar */}
      <aside className="hidden lg:block w-64 shrink-0 h-screen sticky top-0">{renderSidebarContent()}</aside>

      {/* Mobile Drawer */}
      {mobileOpen && (
        <div className="lg:hidden fixed inset-0 z-40 flex">
          <div className="fixed inset-0 bg-zinc-950/60" onClick={() => setMobileOpen(false)} />
          <div className="relative z-10 w-72 max-w-[85vw] h-full">{renderSidebarContent()}</div>
        </div>
      )}

      {/* Main Content */}
      <main className="flex-1 min-w-0 flex flex-col">{children}</main>

      <UploadQueueDrawer />
      <AccountSecurityModal isOpen={securityOpen} onClose={() => setSecurityOpen(false)} />
    </div>
  );
}
