import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import {
  Activity,
  Archive,
  Check,
  Copy,
  Database,
  HardDrive,
  Plus,
  RefreshCw,
  Shield,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Trash2,
  Unlock,
  UserCog,
  UserPlus,
  Users,
  X,
} from 'lucide-react';
import { ApiRequestError, adminApi } from '../api/client';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { useAuth } from '../contexts/AuthContext';
import { useToast } from '../contexts/ToastContext';
import type { AuditLogRecord, FamilyInviteRecord, PaginationMeta, ServerStats, UserRole, UserSummary } from '../types/api';
import { formatBytes, formatDateTime, formatQuota } from '../utils/format';
import { copyToClipboard } from '../utils/clipboard';

const GB = 1024 * 1024 * 1024;
type AdminActionKind = 'deleteUser' | 'deleteInvite' | 'unlock';
interface AdminAction {
  kind: AdminActionKind;
  id: string;
  name: string;
}

const actionLabels = {
  deleteUser: 'Hapus akun',
  deleteInvite: 'Hapus undangan',
  unlock: 'Buka kunci akun',
};

export function AdminPage() {
  const { user: currentUser, refreshUser } = useAuth();
  const { showToast } = useToast();

  const [tab, setTab] = useState<'overview' | 'audit' | 'maintenance'>('overview');
  const [stats, setStats] = useState<ServerStats | null>(null);
  const [invites, setInvites] = useState<FamilyInviteRecord[]>([]);
  const [copiedInviteId, setCopiedInviteId] = useState<string | null>(null);
  const [loadingStats, setLoadingStats] = useState(true);
  const [runningOptimize, setRunningOptimize] = useState(false);
  const [runningBackup, setRunningBackup] = useState(false);
  const [action, setAction] = useState<AdminAction | null>(null);
  const [actionBusy, setActionBusy] = useState(false);
  const [actionError, setActionError] = useState('');
  const submittingAction = useRef(false);

  // Create User Modal
  const [createOpen, setCreateOpen] = useState(false);
  const [newUsername, setNewUsername] = useState('');
  const [newEmail, setNewEmail] = useState('');
  const [newDisplayName, setNewDisplayName] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [newRole, setNewRole] = useState<UserRole>('USER');
  const [newQuotaGB, setNewQuotaGB] = useState('0');

  // Create Family Invite Modal
  const [inviteOpen, setInviteOpen] = useState(false);
  const [inviteNote, setInviteNote] = useState('');
  const [inviteQuotaGB, setInviteQuotaGB] = useState('0');
  const [inviteMaxUses, setInviteMaxUses] = useState('1');
  const [inviteExpiresDays, setInviteExpiresDays] = useState('7');

  // Edit User Modal
  const [editingUser, setEditingUser] = useState<UserSummary | null>(null);
  const [editRole, setEditRole] = useState<UserRole>('USER');
  const [editQuotaGB, setEditQuotaGB] = useState('0');
  const [editActive, setEditActive] = useState(true);
  const [editResetPassword, setEditResetPassword] = useState('');

  // Audit Logs state
  const [logs, setLogs] = useState<AuditLogRecord[]>([]);
  const [logMeta, setLogMeta] = useState<PaginationMeta | null>(null);
  const [logPage, setLogPage] = useState(1);
  const [filterAction, setFilterAction] = useState('');
  const [filterIP, setFilterIP] = useState('');
  const [loadingLogs, setLoadingLogs] = useState(false);

  const loadStats = useCallback(async () => {
    setLoadingStats(true);
    try {
      const [s, invList] = await Promise.all([adminApi.stats(), adminApi.listInvites()]);
      setStats(s);
      setInvites(invList);
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal memuat statistik server');
    } finally {
      setLoadingStats(false);
    }
  }, [showToast]);

  const loadAuditLogs = useCallback(async () => {
    setLoadingLogs(true);
    try {
      const res = await adminApi.listAuditLogs({
        action: filterAction || undefined,
        ip: filterIP.trim() || undefined,
        page: logPage,
        pageSize: 30,
      });
      setLogs(res.data);
      setLogMeta(res.meta || null);
    } catch {
      showToast('error', 'Gagal memuat log audit');
    } finally {
      setLoadingLogs(false);
    }
  }, [filterAction, filterIP, logPage, showToast]);

  useEffect(() => {
    void loadStats();
  }, [loadStats]);

  useEffect(() => {
    if (tab === 'audit') {
      void loadAuditLogs();
    }
  }, [tab, loadAuditLogs]);

  const handleCreateUser = async (e: FormEvent) => {
    e.preventDefault();
    const qVal = Number.parseFloat(newQuotaGB);
    const quotaBytes = Number.isFinite(qVal) && qVal > 0 ? Math.round(qVal * GB) : 0;
    try {
      await adminApi.createUser({
        username: newUsername.trim(),
        email: newEmail.trim(),
        displayName: newDisplayName.trim() || newUsername.trim(),
        password: newPassword,
        role: newRole,
        quotaBytes,
      });
      showToast('success', `Pengguna @${newUsername} berhasil dibuat`);
      setCreateOpen(false);
      setNewUsername('');
      setNewEmail('');
      setNewDisplayName('');
      setNewPassword('');
      await loadStats();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal membuat pengguna');
    }
  };

  const handleCreateInvite = async (e: FormEvent) => {
    e.preventDefault();
    const qVal = Number.parseFloat(inviteQuotaGB);
    const quotaBytes = Number.isFinite(qVal) && qVal > 0 ? Math.round(qVal * GB) : 0;
    const maxUses = Math.max(1, Number.parseInt(inviteMaxUses, 10) || 1);
    const expiresInDays = Math.max(1, Number.parseInt(inviteExpiresDays, 10) || 7);
    try {
      const created = await adminApi.createInvite({
        quotaBytes,
        maxUses,
        expiresInDays,
        note: inviteNote.trim(),
      });
      showToast('success', `Kode undangan ${created.code} berhasil dibuat`);
      setInviteOpen(false);
      setInviteNote('');
      setInviteQuotaGB('0');
      setInviteMaxUses('1');
      setInviteExpiresDays('7');
      await loadStats();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal membuat undangan keluarga');
    }
  };

  const handleCopyInviteLink = async (inv: FamilyInviteRecord) => {
    const link = `${window.location.origin}/login?invite=${encodeURIComponent(inv.code)}`;
    const ok = await copyToClipboard(link);
    if (ok) {
      setCopiedInviteId(inv.id);
      showToast('success', `Link undangan ${inv.code} disalin`);
      setTimeout(() => setCopiedInviteId((prev) => (prev === inv.id ? null : prev)), 2000);
    } else {
      showToast('error', 'Gagal menyalin link undangan');
    }
  };

  const openEditUser = (u: UserSummary) => {
    setEditingUser(u);
    setEditRole(u.role);
    setEditQuotaGB(u.quotaBytes > 0 ? String(Number((u.quotaBytes / GB).toFixed(2))) : '0');
    setEditActive(u.isActive);
    setEditResetPassword('');
  };

  const handleUpdateUser = async (e: FormEvent) => {
    e.preventDefault();
    if (!editingUser) return;
    const qVal = Number.parseFloat(editQuotaGB);
    const quotaBytes = Number.isFinite(qVal) && qVal > 0 ? Math.round(qVal * GB) : 0;
    try {
      await adminApi.updateUser(editingUser.id, {
        role: editRole,
        quotaBytes,
        isActive: editActive,
        password: editResetPassword.trim() || undefined,
      });
      showToast('success', `Pengaturan @${editingUser.username} disimpan`);
      setEditingUser(null);
      await refreshUser();
      await loadStats();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal memperbarui pengguna');
    }
  };

  const requestAction = (kind: AdminActionKind, id: string, name: string) => {
    setActionError('');
    setAction({ kind, id, name });
  };

  const confirmAction = async () => {
    if (!action || submittingAction.current) return;
    submittingAction.current = true;
    setActionBusy(true);
    setActionError('');
    try {
      if (action.kind === 'deleteInvite') {
        await adminApi.deleteInvite(action.id);
        setInvites((previous) => previous.filter((invite) => invite.id !== action.id));
        showToast('success', `Undangan ${action.name} dihapus.`);
      } else if (action.kind === 'deleteUser') {
        await adminApi.deleteUser(action.id);
        setEditingUser(null);
        showToast('success', `Akun @${action.name} dihapus.`);
      } else {
        await adminApi.updateUser(action.id, { unlockAccount: true });
        setEditingUser((previous) => previous?.id === action.id ? { ...previous, isLocked: false } : previous);
        showToast('success', `Kunci akun @${action.name} dibuka.`);
      }
      setAction(null);
      void loadStats();
    } catch (err) {
      setActionError(err instanceof ApiRequestError ? err.message : 'Permintaan gagal. Silakan coba lagi.');
    } finally {
      setActionBusy(false);
      submittingAction.current = false;
    }
  };

  const handleOptimizeDB = async () => {
    setRunningOptimize(true);
    try {
      const res = await adminApi.optimizeDatabase();
      showToast(
        'success',
        `Optimasi selesai: ${String(res.reconciledUsers ?? 0)} user direkonsiliasi, ${String(res.expiredSessionsPurged ?? 0)} sesi usang dihapus.`
      );
      await refreshUser();
      await loadStats();
    } catch {
      showToast('error', 'Gagal menjalankan optimasi database');
    } finally {
      setRunningOptimize(false);
    }
  };

  const handleBackupDB = async () => {
    setRunningBackup(true);
    try {
      const b = await adminApi.backupDatabase();
      showToast('success', `Backup ${b.name} (${formatBytes(b.sizeBytes)}) dibuat`);
      await loadStats();
    } catch {
      showToast('error', 'Gagal membuat backup SQLite');
    } finally {
      setRunningBackup(false);
    }
  };

  const diskPct =
    stats && stats.disk.totalBytes > 0
      ? Math.min(100, Math.round((stats.disk.usedBytes / stats.disk.totalBytes) * 100))
      : 0;

  return (
    <div className="flex-1 flex flex-col p-4 sm:p-6 lg:p-8 gap-6">
      {/* Header & Tabs */}
      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
        <div>
          <h1 className="text-lg font-bold">Dashboard Server & Keamanan</h1>
          <p className="text-xs text-zinc-500 dark:text-zinc-400 mt-0.5">
            Pantau kapasitas fisik partisi Proxmox, kuota per pengguna, dan jejak audit keamanan.
          </p>
        </div>

        <div className="flex items-center gap-2">
          <div className="inline-flex rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-0.5 text-xs font-medium">
            <button
              type="button"
              onClick={() => setTab('overview')}
              className={`px-3 py-1.5 rounded-md ${
                tab === 'overview' ? 'bg-zinc-900 text-white dark:bg-zinc-100 dark:text-zinc-900' : 'text-zinc-500'
              }`}
            >
              Server & User
            </button>
            <button
              type="button"
              onClick={() => setTab('audit')}
              className={`px-3 py-1.5 rounded-md ${
                tab === 'audit' ? 'bg-zinc-900 text-white dark:bg-zinc-100 dark:text-zinc-900' : 'text-zinc-500'
              }`}
            >
              Audit Log
            </button>
            <button
              type="button"
              onClick={() => setTab('maintenance')}
              className={`px-3 py-1.5 rounded-md ${
                tab === 'maintenance' ? 'bg-zinc-900 text-white dark:bg-zinc-100 dark:text-zinc-900' : 'text-zinc-500'
              }`}
            >
              Pemeliharaan
            </button>
          </div>
          <button
            type="button"
            onClick={() => void (tab === 'audit' ? loadAuditLogs() : loadStats())}
            aria-label="Muat ulang data"
            className="p-2 rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 hover:bg-zinc-100 dark:hover:bg-zinc-800"
          >
            <RefreshCw className="w-4 h-4" />
          </button>
        </div>
      </div>

      {tab === 'overview' ? (
        loadingStats || !stats ? (
          <div className="grid sm:grid-cols-2 lg:grid-cols-4 gap-4">
            {Array.from({ length: 4 }).map((_, i) => (
              <div key={i} className="h-28 rounded-xl bg-zinc-200/60 dark:bg-zinc-900 animate-pulse" />
            ))}
          </div>
        ) : (
          <div className="space-y-6">
            {/* Real-Time Proxmox Disk Card */}
            <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-5 space-y-3">
              <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2">
                <div className="flex items-center gap-2.5">
                  <HardDrive className="w-5 h-5 text-sky-600 dark:text-sky-400" />
                  <div>
                    <h2 className="text-sm font-semibold">Partisi Penyimpanan Server (/data)</h2>
                    <p className="text-xs text-zinc-500">Status ruang hardisk fisik host/bind-mount secara real-time</p>
                  </div>
                </div>
                <div className="text-right">
                  <span className="text-sm font-bold text-emerald-600 dark:text-emerald-400">
                    {formatBytes(stats.disk.freeBytes)} Tersedia
                  </span>
                  <span className="text-xs text-zinc-500 ml-1.5">
                    dari {formatBytes(stats.disk.totalBytes)} ({diskPct}% terpakai)
                  </span>
                </div>
              </div>

              <div className="h-2.5 w-full rounded-full bg-zinc-100 dark:bg-zinc-800 overflow-hidden">
                <div
                  className={`h-full transition-all ${
                    diskPct >= 90 ? 'bg-rose-600' : diskPct >= 75 ? 'bg-amber-500' : 'bg-sky-600'
                  }`}
                  style={{ width: `${diskPct}%` }}
                />
              </div>

              <div className="grid grid-cols-2 sm:grid-cols-4 gap-3 pt-1 text-xs">
                <div className="rounded-lg bg-zinc-50 dark:bg-zinc-950/60 p-3 border border-zinc-100 dark:border-zinc-800">
                  <div className="text-zinc-500">Terpakai Drive</div>
                  <div className="text-sm font-semibold mt-0.5">{formatBytes(stats.totalDriveUsedBytes)}</div>
                </div>
                <div className="rounded-lg bg-zinc-50 dark:bg-zinc-950/60 p-3 border border-zinc-100 dark:border-zinc-800">
                  <div className="text-zinc-500">Di Dalam Sampah</div>
                  <div className="text-sm font-semibold mt-0.5">{formatBytes(stats.totalTrashBytes)}</div>
                </div>
                <div className="rounded-lg bg-zinc-50 dark:bg-zinc-950/60 p-3 border border-zinc-100 dark:border-zinc-800">
                  <div className="text-zinc-500">Pengguna Aktif</div>
                  <div className="text-sm font-semibold mt-0.5">
                    {stats.activeUsers} / {stats.totalUsers}
                  </div>
                </div>
                <div className="rounded-lg bg-zinc-50 dark:bg-zinc-950/60 p-3 border border-zinc-100 dark:border-zinc-800">
                  <div className="text-zinc-500">File / Tautan Aktif</div>
                  <div className="text-sm font-semibold mt-0.5">
                    {stats.totalFiles} file · {stats.activeShares} share
                  </div>
                </div>
              </div>
            </div>

            {/* User Management Section */}
            <div className="space-y-3">
              <div className="flex items-center justify-between">
                <h2 className="text-sm font-semibold flex items-center gap-2">
                  <Users className="w-4 h-4 text-sky-600 dark:text-sky-400" />
                  <span>Manajemen Pengguna & Kuota</span>
                </h2>
                <button
                  type="button"
                  onClick={() => setCreateOpen(true)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-white text-xs font-medium"
                >
                  <Plus className="w-4 h-4" /> Tambah Pengguna
                </button>
              </div>

              <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead className="border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/50 text-zinc-500">
                    <tr>
                      <th className="px-4 py-3 font-semibold">Pengguna</th>
                      <th className="px-4 py-3 font-semibold">Role & Status</th>
                      <th className="px-4 py-3 font-semibold">Pemakaian Kuota</th>
                      <th className="px-4 py-3 font-semibold hidden md:table-cell">Item</th>
                      <th className="px-4 py-3 font-semibold text-right">Aksi</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                    {stats.users.map((u) => {
                      const pct = u.quotaBytes > 0 ? Math.min(100, Math.round((u.usedBytes / u.quotaBytes) * 100)) : 0;
                      return (
                        <tr key={u.id} className="hover:bg-zinc-50 dark:hover:bg-zinc-800/40">
                          <td className="px-4 py-3">
                            <div className="font-semibold">{u.displayName}</div>
                            <div className="text-[11px] text-zinc-500">
                              @{u.username} · {u.email}
                            </div>
                          </td>
                          <td className="px-4 py-3">
                            <div className="flex items-center gap-1.5">
                              <span
                                className={`px-2 py-0.5 rounded font-semibold text-[10px] ${
                                  u.role === 'ADMIN'
                                    ? 'bg-sky-500/15 text-sky-700 dark:text-sky-300'
                                    : 'bg-zinc-200/70 dark:bg-zinc-800 text-zinc-700 dark:text-zinc-300'
                                }`}
                              >
                                {u.role}
                              </span>
                              <span
                                className={`px-2 py-0.5 rounded font-medium text-[10px] ${
                                  u.isActive
                                    ? 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300'
                                    : 'bg-rose-500/15 text-rose-700 dark:text-rose-300'
                                }`}
                              >
                                {u.isActive ? 'Aktif' : 'Nonaktif'}
                              </span>
                              {u.totpEnabled && (
                                <span
                                  title="2FA TOTP Aktif"
                                  className="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 text-[10px] font-semibold"
                                >
                                  <ShieldCheck className="w-3 h-3" /> 2FA
                                </span>
                              )}
                              {u.isLocked && (
                                <button
                                  type="button"
                                  onClick={() => requestAction('unlock', u.id, u.username)}
                                  title="Klik untuk membuka kunci akun"
                                  className="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-700 dark:text-amber-300 text-[10px] font-semibold hover:bg-amber-500/25"
                                >
                                  <Unlock className="w-3 h-3" /> Terkunci
                                </button>
                              )}
                            </div>
                          </td>
                          <td className="px-4 py-3 min-w-44">
                            <div className="flex justify-between text-[11px] mb-1">
                              <span className="font-medium">{formatBytes(u.usedBytes)}</span>
                              <span className="text-zinc-500">{formatQuota(u.quotaBytes)}</span>
                            </div>
                            {u.quotaBytes > 0 && (
                              <div className="h-1.5 w-full rounded-full bg-zinc-100 dark:bg-zinc-800 overflow-hidden">
                                <div className="h-full bg-sky-600" style={{ width: `${pct}%` }} />
                              </div>
                            )}
                          </td>
                          <td className="px-4 py-3 hidden md:table-cell text-zinc-500">
                            {u.fileCount} file · {u.folderCount} folder
                          </td>
                          <td className="px-4 py-3 text-right">
                            <button
                              type="button"
                              onClick={() => openEditUser(u)}
                              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:border-sky-500 font-medium"
                            >
                              <UserCog className="w-3.5 h-3.5" /> Kelola
                            </button>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            </div>

            {/* Zero-Peek Privacy Shield Notice */}
            <div className="flex items-start gap-3 rounded-xl border border-emerald-200 dark:border-emerald-900/60 bg-emerald-50/70 dark:bg-emerald-950/30 p-4 text-xs">
              <Shield className="w-5 h-5 text-emerald-600 dark:text-emerald-400 shrink-0 mt-0.5" />
              <div>
                <div className="font-semibold text-emerald-900 dark:text-emerald-200">
                  Zero-Peek Privacy Aktif
                </div>
                <p className="text-emerald-800/90 dark:text-emerald-300/90 mt-0.5">
                  Semua anggota keluarga berbagi pool penyimpanan disk yang sama secara dinamis dengan isolasi direktori pribadi penuh. Daftar nama file milik pengguna lain disembunyikan dari Dashboard Admin demi privasi.
                </p>
              </div>
            </div>

            {/* Family Invites Section */}
            <div className="space-y-3">
              <div className="flex items-center justify-between">
                <h2 className="text-sm font-semibold flex items-center gap-2">
                  <UserPlus className="w-4 h-4 text-sky-600 dark:text-sky-400" />
                  <span>Undangan Anggota Keluarga</span>
                </h2>
                <button
                  type="button"
                  onClick={() => setInviteOpen(true)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg border border-sky-600 text-sky-600 dark:text-sky-400 hover:bg-sky-50 dark:hover:bg-sky-950/40 text-xs font-medium"
                >
                  <Plus className="w-4 h-4" /> Buat Kode Undangan
                </button>
              </div>

              <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead className="border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/50 text-zinc-500">
                    <tr>
                      <th className="px-4 py-2.5 font-semibold">Kode Undangan</th>
                      <th className="px-4 py-2.5 font-semibold">Catatan</th>
                      <th className="px-4 py-2.5 font-semibold">Batas Kuota</th>
                      <th className="px-4 py-2.5 font-semibold">Pemakaian</th>
                      <th className="px-4 py-2.5 font-semibold hidden md:table-cell">Kedaluwarsa</th>
                      <th className="px-4 py-2.5 font-semibold text-right">Aksi</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                    {invites.length === 0 ? (
                      <tr>
                        <td colSpan={6} className="px-4 py-6 text-center text-zinc-500">
                          Belum ada undangan keluarga. Buat kode undangan agar anggota keluarga dapat mendaftar sendiri.
                        </td>
                      </tr>
                    ) : (
                      invites.map((inv) => {
                        const exhausted = inv.usedCount >= inv.maxUses;
                        const usable = inv.isActive && !inv.isExpired && !exhausted;
                        return (
                          <tr key={inv.id} className="hover:bg-zinc-50 dark:hover:bg-zinc-800/40">
                            <td className="px-4 py-2.5 font-mono font-semibold">{inv.code}</td>
                            <td className="px-4 py-2.5 text-zinc-600 dark:text-zinc-300">{inv.note || '—'}</td>
                            <td className="px-4 py-2.5">
                              {inv.quotaBytes > 0 ? formatQuota(inv.quotaBytes) : 'Pool Bersama'}
                            </td>
                            <td className="px-4 py-2.5">
                              <span
                                className={`inline-flex items-center px-2 py-0.5 rounded text-[10px] font-semibold ${
                                  usable
                                    ? 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300'
                                    : 'bg-zinc-200/70 dark:bg-zinc-800 text-zinc-500'
                                }`}
                              >
                                {inv.usedCount} / {inv.maxUses} {inv.isExpired ? '(Kedaluwarsa)' : exhausted ? '(Penuh)' : ''}
                              </span>
                            </td>
                            <td className="px-4 py-2.5 hidden md:table-cell text-zinc-500">
                              {formatDateTime(inv.expiresAt)}
                            </td>
                            <td className="px-4 py-2.5 text-right">
                              <div className="inline-flex items-center gap-1.5">
                                <button
                                  type="button"
                                  onClick={() => void handleCopyInviteLink(inv)}
                                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:border-sky-500 font-medium"
                                >
                                  {copiedInviteId === inv.id ? (
                                    <>
                                      <Check className="w-3.5 h-3.5 text-emerald-600" /> Tersalin
                                    </>
                                  ) : (
                                    <>
                                      <Copy className="w-3.5 h-3.5" /> Salin Link
                                    </>
                                  )}
                                </button>
                                <button
                                  type="button"
                                  onClick={() => requestAction('deleteInvite', inv.id, inv.code)}
                                  aria-label={`Hapus undangan ${inv.code}`}
                                  className="p-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 text-rose-600 hover:bg-rose-50 dark:hover:bg-rose-950/30"
                                >
                                  <Trash2 className="w-3.5 h-3.5" />
                                </button>
                              </div>
                            </td>
                          </tr>
                        );
                      })
                    )}
                  </tbody>
                </table>
              </div>
            </div>
          </div>
        )
      ) : tab === 'audit' ? (
        /* AUDIT LOGS TAB */
        <div className="space-y-4">
          <div className="flex flex-wrap items-center gap-2.5">
            <select
              aria-label="Filter tipe aksi audit"
              value={filterAction}
              onChange={(e) => {
                setFilterAction(e.target.value);
                setLogPage(1);
              }}
              className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-3 py-2 text-xs font-medium"
            >
              <option value="">Semua Aktivitas</option>
              <option value="AUTH_LOGIN_SUCCESS">AUTH_LOGIN_SUCCESS</option>
              <option value="AUTH_LOGIN_FAILED">AUTH_LOGIN_FAILED</option>
              <option value="FILE_UPLOAD">FILE_UPLOAD</option>
              <option value="FILE_DOWNLOAD">FILE_DOWNLOAD</option>
              <option value="FILE_TRASH">FILE_TRASH</option>
              <option value="FILE_DELETE_PERMANENT">FILE_DELETE_PERMANENT</option>
              <option value="SHARE_CREATE">SHARE_CREATE</option>
              <option value="SHARE_ACCESS">SHARE_ACCESS</option>
              <option value="SHARE_AUTH_FAILED">SHARE_AUTH_FAILED</option>
              <option value="ADMIN_USER_CREATE">ADMIN_USER_CREATE</option>
              <option value="ADMIN_USER_UPDATE">ADMIN_USER_UPDATE</option>
            </select>

            <input
              type="search"
              value={filterIP}
              onChange={(e) => {
                setFilterIP(e.target.value);
                setLogPage(1);
              }}
              placeholder="Filter alamat IP..."
              className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 px-3 py-2 text-xs"
            />
          </div>

          <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/50 text-zinc-500">
                <tr>
                  <th className="px-4 py-3 font-semibold">Waktu</th>
                  <th className="px-4 py-3 font-semibold">Aksi</th>
                  <th className="px-4 py-3 font-semibold">Aktor</th>
                  <th className="px-4 py-3 font-semibold">Alamat IP</th>
                  <th className="px-4 py-3 font-semibold">Detail</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                {loadingLogs ? (
                  <tr>
                    <td colSpan={5} className="px-4 py-8 text-center text-zinc-500">
                      Memuat jejak audit...
                    </td>
                  </tr>
                ) : logs.length === 0 ? (
                  <tr>
                    <td colSpan={5} className="px-4 py-8 text-center text-zinc-500">
                      Tidak ada catatan audit.
                    </td>
                  </tr>
                ) : (
                  logs.map((l) => {
                    const isAlert = l.action.includes('FAILED') || l.action.includes('DELETE');
                    return (
                      <tr key={l.id} className="hover:bg-zinc-50 dark:hover:bg-zinc-800/40">
                        <td className="px-4 py-2.5 whitespace-nowrap text-zinc-500">{formatDateTime(l.createdAt)}</td>
                        <td className="px-4 py-2.5 whitespace-nowrap">
                          <span
                            className={`inline-flex items-center gap-1 px-2 py-0.5 rounded font-mono text-[11px] font-medium ${
                              isAlert
                                ? 'bg-rose-500/15 text-rose-700 dark:text-rose-300'
                                : 'bg-zinc-100 dark:bg-zinc-800 text-zinc-800 dark:text-zinc-200'
                            }`}
                          >
                            {isAlert ? <ShieldAlert className="w-3 h-3" /> : <Activity className="w-3 h-3" />}
                            {l.action}
                          </span>
                        </td>
                        <td className="px-4 py-2.5 whitespace-nowrap">
                          {l.actorUsername ? `@${l.actorUsername}` : <span className="text-zinc-400">Guest / Anon</span>}
                        </td>
                        <td className="px-4 py-2.5 font-mono text-zinc-600 dark:text-zinc-300 whitespace-nowrap">
                          {l.ipAddress || '—'}
                        </td>
                        <td className="px-4 py-2.5 font-mono text-[11px] text-zinc-500 max-w-sm truncate">
                          {Object.keys(l.metadata || {}).length > 0 ? JSON.stringify(l.metadata) : l.targetId}
                        </td>
                      </tr>
                    );
                  })
                )}
              </tbody>
            </table>
          </div>

          {logMeta && logMeta.totalPages > 1 && (
            <div className="flex items-center justify-between text-xs text-zinc-500">
              <span>
                Halaman {logMeta.page} dari {logMeta.totalPages} ({logMeta.totalItems} entri)
              </span>
              <div className="flex gap-1.5">
                <button
                  type="button"
                  disabled={logPage <= 1}
                  onClick={() => setLogPage((p) => p - 1)}
                  className="px-3 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 disabled:opacity-40"
                >
                  Sebelumnya
                </button>
                <button
                  type="button"
                  disabled={logPage >= logMeta.totalPages}
                  onClick={() => setLogPage((p) => p + 1)}
                  className="px-3 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 disabled:opacity-40"
                >
                  Berikutnya
                </button>
              </div>
            </div>
          )}
        </div>
      ) : (
        /* MAINTENANCE & BACKUP TAB */
        <div className="space-y-6">
          <div className="grid md:grid-cols-2 gap-4">
            <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-5 space-y-3">
              <div className="flex items-center gap-2.5">
                <Sparkles className="w-5 h-5 text-sky-600 dark:text-sky-400" />
                <div>
                  <h2 className="text-sm font-semibold">Optimasi SQLite WAL & Rekonsiliasi Kuota</h2>
                  <p className="text-xs text-zinc-500">
                    Bersihkan sesi usang, chunk upload kedaluwarsa, sinkronkan pemakaian kuota, & jalankan WAL checkpoint.
                  </p>
                </div>
              </div>
              {stats && (
                <div className="rounded-lg bg-zinc-50 dark:bg-zinc-950/60 border border-zinc-200 dark:border-zinc-800 p-3 text-xs">
                  Potensi penghematan dari file duplikat lintas pengguna:{' '}
                  <strong>{formatBytes(stats.duplicateSavingsBytes || 0)}</strong>
                </div>
              )}
              <button
                type="button"
                disabled={runningOptimize}
                onClick={() => void handleOptimizeDB()}
                className="px-4 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-white text-xs font-medium"
              >
                {runningOptimize ? 'Mengoptimalkan...' : 'Jalankan Optimasi Sekarang'}
              </button>
            </div>

            <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-5 space-y-3">
              <div className="flex items-center gap-2.5">
                <Archive className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
                <div>
                  <h2 className="text-sm font-semibold">Backup Online Database (VACUUM INTO)</h2>
                  <p className="text-xs text-zinc-500">
                    Buat salinan bersih dikaricloud.db ke /data/backups/ tanpa mematikan server (retensi 7 backup terbaru).
                  </p>
                </div>
              </div>
              <button
                type="button"
                disabled={runningBackup}
                onClick={() => void handleBackupDB()}
                className="px-4 py-2 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-white text-xs font-medium"
              >
                {runningBackup ? 'Membuat Backup...' : 'Buat Snapshot Backup'}
              </button>
            </div>
          </div>

          <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 overflow-x-auto">
            <div className="px-4 py-3 border-b border-zinc-200 dark:border-zinc-800 text-xs font-semibold">
              Riwayat Backup Database (/data/backups)
            </div>
            <table className="w-full text-left text-xs">
              <thead className="border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/50 text-zinc-500">
                <tr>
                  <th className="px-4 py-2.5 font-semibold">Nama File Snapshot</th>
                  <th className="px-4 py-2.5 font-semibold">Ukuran</th>
                  <th className="px-4 py-2.5 font-semibold">Waktu Dibuat</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                {!stats || stats.backups.length === 0 ? (
                  <tr>
                    <td colSpan={3} className="px-4 py-8 text-center text-zinc-500">
                      Belum ada snapshot backup database. Klik &ldquo;Buat Snapshot Backup&rdquo; di atas.
                    </td>
                  </tr>
                ) : (
                  stats.backups.map((b) => (
                    <tr key={b.name}>
                      <td className="px-4 py-2.5 font-mono font-medium">{b.name}</td>
                      <td className="px-4 py-2.5 text-zinc-500">{formatBytes(b.sizeBytes)}</td>
                      <td className="px-4 py-2.5 text-zinc-500">{formatDateTime(b.createdAt)}</td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {/* Create User Modal */}
      {createOpen && (
        <div
          role="dialog"
          aria-modal="true"
          className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-zinc-950/60 backdrop-blur-xs"
        >
          <form
            onSubmit={(e) => void handleCreateUser(e)}
            className="w-full max-w-md rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-5 space-y-4 shadow-xl"
          >
            <div className="flex items-center justify-between">
              <h2 className="text-base font-semibold">Tambah Pengguna Baru</h2>
              <button type="button" onClick={() => setCreateOpen(false)} aria-label="Tutup">
                <X className="w-4 h-4 text-zinc-400" />
              </button>
            </div>

            <div className="grid sm:grid-cols-2 gap-3">
              <div>
                <label className="block text-xs font-medium mb-1">Username</label>
                <input
                  type="text"
                  required
                  value={newUsername}
                  onChange={(e) => setNewUsername(e.target.value)}
                  placeholder="budi"
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
                />
              </div>
              <div>
                <label className="block text-xs font-medium mb-1">Nama Tampilan</label>
                <input
                  type="text"
                  required
                  value={newDisplayName}
                  onChange={(e) => setNewDisplayName(e.target.value)}
                  placeholder="Budi Santoso"
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
                />
              </div>
            </div>

            <div>
              <label className="block text-xs font-medium mb-1">Email</label>
              <input
                type="email"
                required
                value={newEmail}
                onChange={(e) => setNewEmail(e.target.value)}
                placeholder="budi@dikaricloud.local"
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
              />
            </div>

            <div>
              <label className="block text-xs font-medium mb-1">Password Awal (min. 8 karakter)</label>
              <input
                type="password"
                required
                minLength={8}
                value={newPassword}
                onChange={(e) => setNewPassword(e.target.value)}
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
              />
            </div>

            <div className="grid grid-cols-2 gap-3">
              <div>
                <label className="block text-xs font-medium mb-1">Role</label>
                <select
                  value={newRole}
                  onChange={(e) => setNewRole(e.target.value as UserRole)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
                >
                  <option value="USER">USER</option>
                  <option value="ADMIN">ADMIN</option>
                </select>
              </div>
              <div>
                <label className="block text-xs font-medium mb-1">Kuota (GB, 0 = Pool Bersama)</label>
                <input
                  type="number"
                  min="0"
                  step="0.5"
                  value={newQuotaGB}
                  onChange={(e) => setNewQuotaGB(e.target.value)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
                />
              </div>
            </div>

            <div className="flex justify-end gap-2 pt-2">
              <button
                type="button"
                onClick={() => setCreateOpen(false)}
                className="px-4 py-2 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs font-medium"
              >
                Batal
              </button>
              <button
                type="submit"
                className="px-4 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 text-white text-xs font-medium"
              >
                Buat Akun
              </button>
            </div>
          </form>
        </div>
      )}

      {/* Create Family Invite Modal */}
      {inviteOpen && (
        <div
          role="dialog"
          aria-modal="true"
          className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-zinc-950/60 backdrop-blur-xs"
        >
          <form
            onSubmit={(e) => void handleCreateInvite(e)}
            className="w-full max-w-md rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-5 space-y-4 shadow-xl"
          >
            <div className="flex items-center justify-between">
              <h2 className="text-base font-semibold">Buat Undangan Keluarga</h2>
              <button type="button" onClick={() => setInviteOpen(false)} aria-label="Tutup">
                <X className="w-4 h-4 text-zinc-400" />
              </button>
            </div>

            <p className="text-xs text-zinc-500 dark:text-zinc-400">
              Bagikan link undangan ini kepada anggota keluarga agar mereka bisa membuat username dan password pribadi mereka sendiri tanpa diketahui Admin.
            </p>

            <div>
              <label className="block text-xs font-medium mb-1">Catatan Undangan (opsional)</label>
              <input
                type="text"
                value={inviteNote}
                onChange={(e) => setInviteNote(e.target.value)}
                placeholder="Misal: Untuk Adik / HP Ibu"
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
              />
            </div>

            <div className="grid grid-cols-3 gap-3">
              <div>
                <label className="block text-xs font-medium mb-1">Kuota GB (0=Pool)</label>
                <input
                  type="number"
                  min="0"
                  step="0.5"
                  value={inviteQuotaGB}
                  onChange={(e) => setInviteQuotaGB(e.target.value)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
                />
              </div>
              <div>
                <label className="block text-xs font-medium mb-1">Maks. Akun</label>
                <input
                  type="number"
                  min="1"
                  max="50"
                  value={inviteMaxUses}
                  onChange={(e) => setInviteMaxUses(e.target.value)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
                />
              </div>
              <div>
                <label className="block text-xs font-medium mb-1">Berlaku (Hari)</label>
                <input
                  type="number"
                  min="1"
                  max="365"
                  value={inviteExpiresDays}
                  onChange={(e) => setInviteExpiresDays(e.target.value)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
                />
              </div>
            </div>

            <div className="flex justify-end gap-2 pt-2">
              <button
                type="button"
                onClick={() => setInviteOpen(false)}
                className="px-4 py-2 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs font-medium"
              >
                Batal
              </button>
              <button
                type="submit"
                className="px-4 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 text-white text-xs font-medium"
              >
                Buat Kode Undangan
              </button>
            </div>
          </form>
        </div>
      )}

      {/* Edit User Modal */}
      {editingUser && (
        <div
          role="dialog"
          aria-modal="true"
          className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-zinc-950/60 backdrop-blur-xs"
        >
          <form
            onSubmit={(e) => void handleUpdateUser(e)}
            className="w-full max-w-md rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-5 space-y-4 shadow-xl"
          >
            <div className="flex items-center justify-between">
              <div>
                <h2 className="text-base font-semibold">Kelola @{editingUser.username}</h2>
                <p className="text-xs text-zinc-500">Terpakai saat ini: {formatBytes(editingUser.usedBytes)}</p>
              </div>
              <button type="button" onClick={() => setEditingUser(null)} aria-label="Tutup">
                <X className="w-4 h-4 text-zinc-400" />
              </button>
            </div>

            {editingUser.isLocked && (
              <div className="flex items-center justify-between gap-2 rounded-lg border border-amber-300 dark:border-amber-800 bg-amber-50 dark:bg-amber-950/40 p-3 text-xs">
                <span className="text-amber-900 dark:text-amber-200">
                  Akun ini sedang terkunci karena gagal login beruntun.
                </span>
                <button
                  type="button"
                  onClick={() => requestAction('unlock', editingUser.id, editingUser.username)}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded bg-amber-600 text-white font-medium shrink-0"
                >
                  <Unlock className="w-3 h-3" /> Buka Kunci
                </button>
              </div>
            )}

            <div className="grid grid-cols-2 gap-3">
              <div>
                <label className="block text-xs font-medium mb-1">Role</label>
                <select
                  value={editRole}
                  disabled={editingUser.id === currentUser?.id}
                  onChange={(e) => setEditRole(e.target.value as UserRole)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm disabled:opacity-50"
                >
                  <option value="USER">USER</option>
                  <option value="ADMIN">ADMIN</option>
                </select>
              </div>
              <div>
                <label className="block text-xs font-medium mb-1 flex items-center gap-1">
                  <Database className="w-3.5 h-3.5" /> Kuota (GB, 0=Unlimited)
                </label>
                <input
                  type="number"
                  min="0"
                  step="0.5"
                  value={editQuotaGB}
                  onChange={(e) => setEditQuotaGB(e.target.value)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
                />
              </div>
            </div>

            <div>
              <label className="block text-xs font-medium mb-1">Reset Password (kosongkan jika tidak diubah)</label>
              <input
                type="password"
                minLength={8}
                value={editResetPassword}
                onChange={(e) => setEditResetPassword(e.target.value)}
                placeholder="Password baru minimal 8 karakter"
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 px-3 py-2 text-sm"
              />
            </div>

            {editingUser.id !== currentUser?.id && (
              <label className="flex items-center gap-2 text-xs">
                <input
                  type="checkbox"
                  checked={editActive}
                  onChange={(e) => setEditActive(e.target.checked)}
                  className="rounded border-zinc-300"
                />
                <span>Akun Aktif (izinkan login)</span>
              </label>
            )}

            <div className="flex items-center justify-between pt-2 border-t border-zinc-200 dark:border-zinc-800">
              {editingUser.id !== currentUser?.id ? (
                <button
                  type="button"
                  onClick={() => requestAction('deleteUser', editingUser.id, editingUser.username)}
                  className="inline-flex items-center gap-1 text-xs font-medium text-rose-600 hover:underline"
                >
                  <Trash2 className="w-3.5 h-3.5" /> Hapus Akun
                </button>
              ) : (
                <span />
              )}
              <div className="flex gap-2">
                <button
                  type="button"
                  onClick={() => setEditingUser(null)}
                  className="px-3.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs font-medium"
                >
                  Batal
                </button>
                <button
                  type="submit"
                  className="px-4 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-white text-xs font-medium"
                >
                  Simpan Perubahan
                </button>
              </div>
            </div>
          </form>
        </div>
      )}
      {action && (
        <ConfirmDialog
          title={`${actionLabels[action.kind]}?`}
          description={
            action.kind === 'deleteUser'
              ? `Akun @${action.name} dan seluruh file miliknya akan dihapus permanen. Tindakan ini tidak dapat dibatalkan.`
              : action.kind === 'deleteInvite'
                ? `Kode ${action.name} dan tautan undangannya tidak dapat digunakan lagi untuk mendaftar.`
                : `Pengguna @${action.name} dapat mencoba masuk lagi setelah kunci dibuka.`
          }
          confirmLabel={actionLabels[action.kind]}
          danger={action.kind !== 'unlock'}
          busy={actionBusy}
          error={actionError}
          onConfirm={() => void confirmAction()}
          onCancel={() => { if (!submittingAction.current) setAction(null); }}
        />
      )}
    </div>
  );
}
