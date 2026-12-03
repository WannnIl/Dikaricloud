import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import {
  Activity,
  Archive,
  Check,
  Copy,
  Database,
  HardDrive,
  History,
  Pencil,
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
import { DriveDialog } from '../components/drive/DriveDialog';
import { useAuth } from '../contexts/AuthContext';
import { useToast } from '../contexts/ToastContext';
import type { AuditLogRecord, FamilyInviteRecord, InviteRedemption, PaginationMeta, ServerStats, UserRole, UserSummary } from '../types/api';
import { formatBytes, formatDateTime, formatQuota } from '../utils/format';
import { copyToClipboard } from '../utils/clipboard';

const GB = 1024 * 1024 * 1024;

function localInviteExpiry(expiresAt: string) {
  const date = new Date(expiresAt);
  if (Number.isNaN(date.getTime())) return '';
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}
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

  const [inviteOpen, setInviteOpen] = useState(false);
  const [editingInvite, setEditingInvite] = useState<FamilyInviteRecord | null>(null);
  const [inviteBusy, setInviteBusy] = useState(false);
  const [inviteError, setInviteError] = useState('');
  const [inviteNote, setInviteNote] = useState('');
  const [inviteQuotaGB, setInviteQuotaGB] = useState('0');
  const [inviteMaxUses, setInviteMaxUses] = useState('1');
  const [inviteExpiresDays, setInviteExpiresDays] = useState('7');
  const [inviteExpiresAt, setInviteExpiresAt] = useState('');
  const [inviteActive, setInviteActive] = useState(true);
  const [historyInvite, setHistoryInvite] = useState<FamilyInviteRecord | null>(null);
  const [redemptions, setRedemptions] = useState<InviteRedemption[] | null>(null);
  const [historyError, setHistoryError] = useState('');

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

  useEffect(() => {
    if (!historyInvite) return;
    let current = true;
    void adminApi.listInviteRedemptions(historyInvite.id).then(
      (items) => { if (current) setRedemptions(items); },
      (err: unknown) => {
        if (current) setHistoryError(err instanceof ApiRequestError ? err.message : 'Riwayat gagal dimuat.');
      },
    );
    return () => { current = false; };
  }, [historyInvite]);

  const openInviteForm = (invite: FamilyInviteRecord | null) => {
    setEditingInvite(invite);
    setInviteNote(invite?.note ?? '');
    setInviteQuotaGB(String(invite ? invite.quotaBytes / GB : 0));
    setInviteMaxUses(String(invite?.maxUses ?? 1));
    setInviteExpiresDays('7');
    setInviteExpiresAt(invite ? localInviteExpiry(invite.expiresAt) : '');
    setInviteActive(invite?.isActive ?? true);
    setInviteError('');
    setInviteOpen(true);
  };

  const openInviteHistory = (invite: FamilyInviteRecord) => {
    setHistoryError('');
    setRedemptions(null);
    setHistoryInvite(invite);
  };

  const handleSaveInvite = async (e: FormEvent) => {
    e.preventDefault();
    if (inviteBusy) return;

    const quotaBytes = Math.round(Number(inviteQuotaGB) * GB);
    const maxUses = Number(inviteMaxUses);
    if (!Number.isSafeInteger(quotaBytes) || quotaBytes < 0) {
      setInviteError('Masukkan kuota yang valid.');
      return;
    }
    const note = inviteNote.trim();

    setInviteBusy(true);
    setInviteError('');
    try {
      const saved = editingInvite
        ? await adminApi.updateInvite(editingInvite.id, {
            quotaBytes, maxUses, note, isActive: inviteActive,
            expiresAt: inviteExpiresAt !== localInviteExpiry(editingInvite.expiresAt)
              ? new Date(inviteExpiresAt).toISOString()
              : undefined,
          })
        : await adminApi.createInvite({
            quotaBytes, maxUses, note, expiresInDays: Number(inviteExpiresDays),
          });
      setInvites((previous) => editingInvite
        ? previous.map((invite) => invite.id === saved.id ? saved : invite)
        : [saved, ...previous]);
      showToast('success', editingInvite ? 'Perubahan undangan disimpan.' : `Kode undangan ${saved.code} dibuat.`);
      setInviteOpen(false);
    } catch (err) {
      setInviteError(err instanceof ApiRequestError ? err.message : 'Undangan gagal disimpan.');
    } finally {
      setInviteBusy(false);
    }
  };

  const handleCopyInviteLink = async (inv: FamilyInviteRecord) => {
    const link = `${window.location.origin}/login?invite=${encodeURIComponent(inv.code)}`;
    const ok = await copyToClipboard(link);
    if (ok) {
      setCopiedInviteId(inv.id);
      showToast('success', `Tautan undangan ${inv.code} disalin`);
      setTimeout(() => setCopiedInviteId((prev) => (prev === inv.id ? null : prev)), 2000);
    } else {
      showToast('error', 'Gagal menyalin tautan undangan');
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
        `Optimasi selesai: ${String(res.reconciledUsers ?? 0)} pengguna direkonsiliasi, ${String(res.expiredSessionsPurged ?? 0)} sesi usang dihapus.`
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
    <div className="workspace-page w-full max-w-[90rem]">
      <div className="space-y-4">
        <h1 className="page-title">Admin server</h1>
        <div className="flex items-center justify-between gap-2 border-b border-[var(--rule)]">
          <div className="flex min-w-0 flex-wrap" aria-label="Bagian administrasi">
            {([
              ['overview', 'Ringkasan'],
              ['audit', 'Log audit'],
              ['maintenance', 'Pemeliharaan'],
            ] as const).map(([value, label]) => (
              <button key={value} type="button" aria-pressed={tab === value} onClick={() => setTab(value)}
                className="-mb-px min-h-11 whitespace-nowrap border-b-2 border-transparent px-3 text-sm font-medium text-[var(--muted)] hover:text-[var(--ink)] aria-pressed:border-[var(--accent)] aria-pressed:text-[var(--accent-text)]">
                {label}
              </button>
            ))}
          </div>
          <button
            type="button"
            onClick={() => {
              void (tab === 'audit' ? loadAuditLogs() : loadStats()).then(() =>
                showToast('info', 'Status server diperbarui'),
              );
            }}
            aria-label="Muat ulang data"
            className="grid size-9 place-items-center rounded-lg border border-[var(--rule)] bg-[var(--surface)] hover:bg-zinc-100 dark:hover:bg-zinc-800"
          >
            <RefreshCw className="w-4 h-4" />
          </button>
        </div>
      </div>

      {tab === 'overview' ? (
        loadingStats || !stats ? (
          <div className="grid sm:grid-cols-2 lg:grid-cols-4 gap-4">
            {Array.from({ length: 4 }).map((_, i) => (
              <div key={i} className="h-28 rounded-xl bg-zinc-200/70 dark:bg-zinc-800/80 motion-safe:animate-pulse" />
            ))}
          </div>
        ) : (
          <div className="space-y-6">
            {/* Real-Time Proxmox Disk Card */}
            <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-5 space-y-3">
              <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2">
                <div className="flex items-center gap-2.5">
                  <HardDrive className="w-5 h-5 text-[var(--accent)]" />
                  <div>
                    <h2 className="text-sm font-semibold">Partisi penyimpanan server (/data)</h2>
                    <p className="text-xs text-[var(--muted)]">Status ruang hardisk fisik host/bind-mount secara real-time</p>
                  </div>
                </div>
                <div className="text-right tabular-nums">
                  <span className="text-sm font-bold text-emerald-600 dark:text-emerald-400">
                    {formatBytes(stats.disk.freeBytes)} tersedia
                  </span>
                  <span className="text-xs text-[var(--muted)] ml-1.5">
                    dari {formatBytes(stats.disk.totalBytes)} ({diskPct}% terpakai)
                  </span>
                </div>
              </div>

              <div className="h-2.5 w-full rounded-full bg-zinc-100 dark:bg-zinc-800 overflow-hidden">
                <div
                  className={`h-full transition-all ${
                    diskPct >= 90 ? 'bg-rose-600' : diskPct >= 75 ? 'bg-amber-500' : 'bg-[var(--accent)]'
                  }`}
                  style={{ width: `${diskPct}%` }}
                />
              </div>

              <div className="grid grid-cols-2 sm:grid-cols-4 gap-3 pt-1 text-xs">
                <div className="rounded-lg bg-zinc-50 dark:bg-zinc-950/60 p-3 border border-zinc-100 dark:border-zinc-800">
                  <div className="text-[var(--muted)]">Terpakai Drive</div>
                  <div className="text-sm font-semibold tabular-nums mt-0.5">{formatBytes(stats.totalDriveUsedBytes)}</div>
                </div>
                <div className="rounded-lg bg-zinc-50 dark:bg-zinc-950/60 p-3 border border-zinc-100 dark:border-zinc-800">
                  <div className="text-[var(--muted)]">Di dalam Sampah</div>
                  <div className="text-sm font-semibold tabular-nums mt-0.5">{formatBytes(stats.totalTrashBytes)}</div>
                </div>
                <div className="rounded-lg bg-zinc-50 dark:bg-zinc-950/60 p-3 border border-zinc-100 dark:border-zinc-800">
                  <div className="text-[var(--muted)]">Pengguna aktif</div>
                  <div className="text-sm font-semibold tabular-nums mt-0.5">
                    {stats.activeUsers} / {stats.totalUsers}
                  </div>
                </div>
                <div className="rounded-lg bg-zinc-50 dark:bg-zinc-950/60 p-3 border border-zinc-100 dark:border-zinc-800">
                  <div className="text-[var(--muted)]">File / Tautan aktif</div>
                  <div className="text-sm font-semibold tabular-nums mt-0.5">
                    {stats.totalFiles} file · {stats.activeShares} tautan
                  </div>
                </div>
              </div>
            </div>

            {/* User Management Section */}
            <div className="space-y-3">
              <div className="flex items-center justify-between">
                <h2 className="text-sm font-semibold flex items-center gap-2">
                  <Users className="w-4 h-4 text-[var(--accent)]" />
                  <span>Manajemen pengguna & kuota</span>
                </h2>
                <button
                  type="button"
                  onClick={() => setCreateOpen(true)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg action-primary text-xs font-medium"
                >
                  <Plus className="w-4 h-4" /> Tambah pengguna
                </button>
              </div>

              <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead className="border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/50 text-[var(--muted)]">
                    <tr>
                      <th className="px-4 py-3 font-semibold">Pengguna</th>
                      <th className="px-4 py-3 font-semibold">Peran & status</th>
                      <th className="px-4 py-3 font-semibold">Pemakaian kuota</th>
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
                                    ? 'bg-[var(--accent-wash)] text-[var(--accent-text)]'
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
                                <div className="h-full bg-[var(--accent)]" style={{ width: `${pct}%` }} />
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
                  Semua anggota keluarga berbagi pool penyimpanan disk yang sama secara dinamis dengan isolasi direktori pribadi penuh. Log audit memakai ID untuk mengenali file dan folder.
                </p>
              </div>
            </div>

            {/* Family Invites Section */}
            <div className="space-y-3">
              <div className="flex items-center justify-between">
                <h2 className="text-sm font-semibold flex items-center gap-2">
                  <UserPlus className="w-4 h-4 text-[var(--accent)]" />
                  <span>Undangan anggota keluarga</span>
                </h2>
                <button
                  type="button"
                  onClick={() => openInviteForm(null)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg border border-[var(--accent)] text-[var(--accent-text)] hover:bg-[var(--accent-wash)] text-xs font-medium"
                >
                  <Plus className="w-4 h-4" /> Buat kode undangan
                </button>
              </div>

              <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead className="border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/50 text-[var(--muted)]">
                    <tr>
                      <th className="px-4 py-2.5 font-semibold">Kode undangan</th>
                      <th className="px-4 py-2.5 font-semibold">Catatan</th>
                      <th className="px-4 py-2.5 font-semibold">Batas kuota</th>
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
                              {inv.quotaBytes > 0 ? formatQuota(inv.quotaBytes) : 'Ruang bersama'}
                            </td>
                            <td className="px-4 py-2.5">
                              <button
                                type="button"
                                onClick={() => openInviteHistory(inv)}
                                aria-label={`Riwayat pemakaian ${inv.code}`}
                                className="inline-flex min-h-9 items-center gap-1.5 rounded-md px-2 text-xs font-medium hover:bg-[var(--paper)]"
                              >
                                <History className="size-3.5 text-[var(--muted)]" />
                                <span className="whitespace-nowrap tabular-nums">{inv.usedCount} / {inv.maxUses}</span>
                              </button>
                              {!usable && (
                                <p className="px-2 text-[var(--muted)]">
                                  {!inv.isActive ? 'Nonaktif' : exhausted ? 'Penuh' : 'Kedaluwarsa'}
                                </p>
                              )}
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
                                      <Copy className="w-3.5 h-3.5" /> Salin tautan
                                    </>
                                  )}
                                </button>
                                <button
                                  type="button"
                                  onClick={() => openInviteForm(inv)}
                                  aria-label={`Edit undangan ${inv.code}`}
                                  className="inline-flex min-h-9 items-center gap-1 rounded-lg border border-[var(--rule)] px-2.5 font-medium hover:bg-[var(--paper)]"
                                >
                                  <Pencil className="size-3.5" /> Edit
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
              className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-[var(--surface)] px-3 py-2 text-xs font-medium"
            >
              <option value="">Semua aktivitas</option>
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
              placeholder="Filter alamat IP…"
              aria-label="Filter alamat IP"
              className="rounded-lg border border-zinc-200 dark:border-zinc-800 bg-[var(--surface)] px-3 py-2 text-xs"
            />
          </div>

          <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/50 text-[var(--muted)]">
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
                      Memuat jejak audit…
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
                          {l.actorUsername ? `@${l.actorUsername}` : <span className="text-[var(--muted)]">Tamu / Anonim</span>}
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
            <div className="flex items-center justify-between text-xs text-[var(--muted)]">
              <span className="tabular-nums">
                Halaman {logMeta.page} dari {logMeta.totalPages} ({logMeta.totalItems} entri)
              </span>
              <div className="flex gap-1.5">
                <button
                  type="button"
                  disabled={logPage <= 1}
                  onClick={() => setLogPage((p) => p - 1)}
                  className="min-h-9 px-3 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800 disabled:opacity-40"
                >
                  Sebelumnya
                </button>
                <button
                  type="button"
                  disabled={logPage >= logMeta.totalPages}
                  onClick={() => setLogPage((p) => p + 1)}
                  className="min-h-9 px-3 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800 disabled:opacity-40"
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
                <Sparkles className="w-5 h-5 text-[var(--accent)]" />
                <div>
                  <h2 className="text-sm font-semibold">Optimasi SQLite WAL & rekonsiliasi kuota</h2>
                  <p className="text-xs text-[var(--muted)]">
                    Bersihkan sesi usang, chunk upload kedaluwarsa, sinkronkan pemakaian kuota, & jalankan WAL checkpoint.
                  </p>
                </div>
              </div>
              {stats && (
                <div className="rounded-lg bg-zinc-50 dark:bg-zinc-950/60 border border-zinc-200 dark:border-zinc-800 p-3 text-xs">
                  <p className="font-semibold">Deduplikasi unggahan: {stats.smartDedupEnabled ? 'Aktif' : 'Nonaktif'}</p>
                  <p className="mt-1">Ukuran logis salinan ekstra dalam masing-masing Drive: <strong>{formatBytes(stats.duplicateSavingsBytes || 0)}</strong></p>
                </div>
              )}
              <button
                type="button"
                disabled={runningOptimize}
                onClick={() => void handleOptimizeDB()}
                className="px-4 py-2 rounded-lg action-primary disabled:opacity-50 text-xs font-medium"
              >
                {runningOptimize ? 'Mengoptimalkan…' : 'Jalankan optimasi sekarang'}
              </button>
            </div>

            <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-5 space-y-3">
              <div className="flex items-center gap-2.5">
                <Archive className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
                <div>
                  <h2 className="text-sm font-semibold">Backup online database (VACUUM INTO)</h2>
                  <p className="text-xs text-[var(--muted)]">
                    Buat salinan bersih dikaricloud.db ke /data/backups/ tanpa mematikan server (retensi 7 backup terbaru).
                  </p>
                </div>
              </div>
              <button
                type="button"
                disabled={runningBackup}
                onClick={() => void handleBackupDB()}
                className="px-4 py-2 rounded-lg action-primary disabled:opacity-50 text-xs font-medium"
              >
                {runningBackup ? 'Membuat backup…' : 'Buat snapshot backup'}
              </button>
            </div>
          </div>

          <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 overflow-x-auto">
            <div className="px-4 py-3 border-b border-zinc-200 dark:border-zinc-800 text-xs font-semibold">
              Riwayat backup database (/data/backups)
            </div>
            <table className="w-full text-left text-xs">
              <thead className="border-b border-zinc-200 dark:border-zinc-800 bg-zinc-50 dark:bg-zinc-950/50 text-[var(--muted)]">
                <tr>
                  <th className="px-4 py-2.5 font-semibold">Nama file snapshot</th>
                  <th className="px-4 py-2.5 font-semibold">Ukuran</th>
                  <th className="px-4 py-2.5 font-semibold">Waktu dibuat</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                {!stats || stats.backups.length === 0 ? (
                  <tr>
                    <td colSpan={3} className="px-4 py-8 text-center text-zinc-500">
                      Belum ada snapshot backup database. Klik &ldquo;Buat snapshot backup&rdquo; di atas.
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
        <DriveDialog titleId="admin-create-user-title" width="max-w-md" onCancel={() => setCreateOpen(false)}>
          <form onSubmit={(e) => void handleCreateUser(e)} className="p-5 space-y-4">
            <div className="flex items-center justify-between">
              <h2 id="admin-create-user-title" className="text-base font-semibold">Tambah pengguna baru</h2>
              <button type="button" onClick={() => setCreateOpen(false)} aria-label="Tutup" className="rail-icon">
                <X className="w-4 h-4" />
              </button>
            </div>

            <div className="grid sm:grid-cols-2 gap-3">
              <div>
                <label htmlFor="admin-new-username" className="block text-xs font-medium mb-1">Username</label>
                <input
                  id="admin-new-username"
                  type="text"
                  required
                  value={newUsername}
                  onChange={(e) => setNewUsername(e.target.value)}
                  placeholder="budi"
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
                />
              </div>
              <div>
                <label htmlFor="admin-new-display" className="block text-xs font-medium mb-1">Nama tampilan</label>
                <input
                  id="admin-new-display"
                  type="text"
                  required
                  value={newDisplayName}
                  onChange={(e) => setNewDisplayName(e.target.value)}
                  placeholder="Budi Santoso"
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
                />
              </div>
            </div>

            <div>
              <label htmlFor="admin-new-email" className="block text-xs font-medium mb-1">Email</label>
              <input
                id="admin-new-email"
                type="email"
                required
                value={newEmail}
                onChange={(e) => setNewEmail(e.target.value)}
                placeholder="budi@dikaricloud.local"
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
              />
            </div>

            <div>
              <label htmlFor="admin-new-password" className="block text-xs font-medium mb-1">Kata sandi awal (min. 8 karakter)</label>
              <input
                id="admin-new-password"
                type="password"
                required
                minLength={8}
                value={newPassword}
                onChange={(e) => setNewPassword(e.target.value)}
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
              />
            </div>

            <div className="grid grid-cols-2 gap-3">
              <div>
                <label htmlFor="admin-new-role" className="block text-xs font-medium mb-1">Peran</label>
                <select
                  id="admin-new-role"
                  value={newRole}
                  onChange={(e) => setNewRole(e.target.value as UserRole)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
                >
                  <option value="USER">USER</option>
                  <option value="ADMIN">ADMIN</option>
                </select>
              </div>
              <div>
                <label htmlFor="admin-new-quota" className="block text-xs font-medium mb-1">Kuota (GB, 0 = ruang bersama)</label>
                <input
                  id="admin-new-quota"
                  type="number"
                  min="0"
                  step="0.5"
                  value={newQuotaGB}
                  onChange={(e) => setNewQuotaGB(e.target.value)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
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
                className="px-4 py-2 rounded-lg action-primary text-xs font-medium"
              >
                Buat akun
              </button>
            </div>
          </form>
        </DriveDialog>
      )}

      {inviteOpen && (
        <DriveDialog titleId="admin-invite-title" width="max-w-md" busy={inviteBusy} onCancel={() => setInviteOpen(false)}>
          <form onSubmit={(e) => void handleSaveInvite(e)} className="space-y-4 p-5">
            <div className="flex items-start justify-between gap-3">
              <div>
                <h2 id="admin-invite-title" className="text-base font-semibold">
                  {editingInvite ? 'Edit undangan keluarga' : 'Buat undangan keluarga'}
                </h2>
                {editingInvite && <p className="mt-1 font-mono text-xs text-[var(--muted)]">{editingInvite.code}</p>}
              </div>
              <button type="button" disabled={inviteBusy} onClick={() => setInviteOpen(false)} aria-label="Tutup" className="rail-icon">
                <X className="size-4" />
              </button>
            </div>

            {editingInvite && (
              <p className="text-xs text-[var(--muted)]">Perubahan berlaku untuk pendaftaran berikutnya.</p>
            )}

            {inviteError && <p role="alert" className="text-sm text-rose-700 dark:text-rose-300">{inviteError}</p>}

            <div>
              <label htmlFor="admin-invite-note" className="mb-1 block text-xs font-medium">Catatan untuk penerima (opsional)</label>
              <input
                id="admin-invite-note"
                type="text"
                value={inviteNote}
                onChange={(e) => setInviteNote(e.target.value)}
                placeholder="Misal: Untuk Adik / HP Ibu"
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
              />
            </div>

            <div className="grid gap-3 sm:grid-cols-2">
              <div>
                <label htmlFor="admin-invite-quota" className="block text-xs font-medium mb-1">Kuota GB (0 = bersama)</label>
                <input
                  id="admin-invite-quota"
                  type="number"
                  min="0"
                  step="any"
                  required
                  value={inviteQuotaGB}
                  onChange={(e) => setInviteQuotaGB(e.target.value)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
                />
              </div>
              <div>
                <label htmlFor="admin-invite-uses" className="block text-xs font-medium mb-1">Maks. akun</label>
                <input
                  id="admin-invite-uses"
                  type="number"
                  min={Math.max(1, editingInvite?.usedCount ?? 0)}
                  max={Math.max(50, editingInvite?.maxUses ?? 0)}
                  required
                  value={inviteMaxUses}
                  onChange={(e) => setInviteMaxUses(e.target.value)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
                />
              </div>
              {editingInvite ? (
                <div className="sm:col-span-2">
                  <label htmlFor="admin-invite-expiry" className="mb-1 block text-xs font-medium">Tanggal dan jam kedaluwarsa</label>
                  <input
                    id="admin-invite-expiry"
                    type="datetime-local"
                    required
                    value={inviteExpiresAt}
                    onChange={(e) => setInviteExpiresAt(e.target.value)}
                    className="min-h-10 w-full rounded-lg border border-[var(--rule)] bg-[var(--paper)] px-3 py-2 text-sm"
                  />
                </div>
              ) : (
                <div>
                  <label htmlFor="admin-invite-days" className="block text-xs font-medium mb-1">Berlaku (hari)</label>
                  <input
                    id="admin-invite-days"
                    type="number"
                    min="1"
                    max="365"
                    required
                    value={inviteExpiresDays}
                    onChange={(e) => setInviteExpiresDays(e.target.value)}
                    className="w-full rounded-lg border border-[var(--rule)] bg-[var(--paper)] px-3 py-2 text-sm"
                  />
                </div>
              )}
            </div>

            {editingInvite && (
              <label className="flex min-h-10 items-center gap-2 text-sm">
                <input
                  type="checkbox"
                  checked={inviteActive}
                  onChange={(e) => setInviteActive(e.target.checked)}
                  className="size-4 accent-[var(--accent)]"
                />
                Izinkan pendaftaran
              </label>
            )}

            <div className="flex flex-wrap justify-end gap-2 pt-2">
              <button
                type="button"
                disabled={inviteBusy}
                onClick={() => setInviteOpen(false)}
                className="min-h-10 rounded-lg border border-[var(--rule)] px-4 text-sm font-medium disabled:opacity-50"
              >
                Batal
              </button>
              <button
                type="submit"
                disabled={inviteBusy}
                className="action-primary min-h-10 rounded-lg px-4 text-sm font-medium disabled:opacity-50"
              >
                {inviteBusy ? 'Menyimpan…' : editingInvite ? 'Simpan perubahan' : 'Buat kode undangan'}
              </button>
            </div>
          </form>
        </DriveDialog>
      )}

      {historyInvite && (
        <DriveDialog titleId="admin-invite-history-title" width="max-w-lg" onCancel={() => setHistoryInvite(null)}>
          <div className="space-y-4 p-5">
            <div className="flex items-start justify-between gap-3">
              <div>
                <h2 id="admin-invite-history-title" className="text-base font-semibold">Riwayat pendaftaran</h2>
                <p className="mt-1 text-xs text-[var(--muted)]">
                  <span className="font-mono">{historyInvite.code}</span> · {historyInvite.usedCount} pendaftaran
                </p>
              </div>
              <button type="button" onClick={() => setHistoryInvite(null)} aria-label="Tutup" className="rail-icon">
                <X className="size-4" />
              </button>
            </div>

            {historyError ? (
              <p role="alert" className="text-sm text-rose-700 dark:text-rose-300">{historyError}</p>
            ) : redemptions === null ? (
              <p role="status" className="text-sm text-[var(--muted)]">Memuat riwayat…</p>
            ) : (
              <>
                {redemptions.length > 0 ? (
                  <ul className="divide-y divide-[var(--rule)] border-y border-[var(--rule)]">
                    {redemptions.map((entry) => (
                      <li key={entry.userId} className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 py-3 text-sm">
                        <div className="min-w-0 break-words">
                          {entry.displayName && <p className="font-medium">{entry.displayName}</p>}
                          <p className="text-xs text-[var(--muted)]">
                            {entry.username ? `@${entry.username}` : 'Nama pengguna tidak tersedia'}
                            {!entry.accountExists ? ' · Akun dihapus' : ''}
                          </p>
                        </div>
                        <time dateTime={entry.registeredAt} className="text-xs tabular-nums text-[var(--muted)]">
                          {formatDateTime(entry.registeredAt)}
                        </time>
                      </li>
                    ))}
                  </ul>
                ) : historyInvite.usedCount === 0 && (
                  <p className="text-sm text-[var(--muted)]">Undangan ini belum dipakai untuk mendaftar.</p>
                )}
                {redemptions.length < historyInvite.usedCount && (
                  <p className="text-sm text-[var(--muted)]">
                    Rincian {historyInvite.usedCount - redemptions.length} pendaftaran lama tidak tersedia.
                  </p>
                )}
              </>
            )}
          </div>
        </DriveDialog>
      )}

      {/* Edit User Modal */}
      {editingUser && (
        <DriveDialog titleId="admin-edit-user-title" width="max-w-md" busy={Boolean(action)} onCancel={() => setEditingUser(null)}>
          <form onSubmit={(e) => void handleUpdateUser(e)} className="p-5 space-y-4">
            <div className="flex items-center justify-between">
              <div>
                <h2 id="admin-edit-user-title" className="text-base font-semibold">Kelola @{editingUser.username}</h2>
                <p className="text-xs text-[var(--muted)]">Terpakai saat ini: {formatBytes(editingUser.usedBytes)}</p>
              </div>
              <button type="button" onClick={() => setEditingUser(null)} aria-label="Tutup" className="rail-icon">
                <X className="w-4 h-4" />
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
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded bg-amber-700 hover:bg-amber-800 text-white font-medium shrink-0"
                >
                  <Unlock className="w-3 h-3" /> Buka kunci
                </button>
              </div>
            )}

            <div className="grid grid-cols-2 gap-3">
              <div>
                <label htmlFor="admin-edit-role" className="block text-xs font-medium mb-1">Peran</label>
                <select
                  id="admin-edit-role"
                  value={editRole}
                  disabled={editingUser.id === currentUser?.id}
                  onChange={(e) => setEditRole(e.target.value as UserRole)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm disabled:opacity-50"
                >
                  <option value="USER">USER</option>
                  <option value="ADMIN">ADMIN</option>
                </select>
              </div>
              <div>
                <label htmlFor="admin-edit-quota" className="flex items-center gap-1 text-xs font-medium mb-1">
                  <Database className="w-3.5 h-3.5" /> Kuota (GB, 0 = tanpa batas)
                </label>
                <input
                  id="admin-edit-quota"
                  type="number"
                  min="0"
                  step="0.5"
                  value={editQuotaGB}
                  onChange={(e) => setEditQuotaGB(e.target.value)}
                  className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
                />
              </div>
            </div>

            <div>
              <label htmlFor="admin-edit-password" className="block text-xs font-medium mb-1">Reset kata sandi (kosongkan jika tidak diubah)</label>
              <input
                id="admin-edit-password"
                type="password"
                minLength={8}
                value={editResetPassword}
                onChange={(e) => setEditResetPassword(e.target.value)}
                placeholder="Kata sandi baru minimal 8 karakter"
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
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
                <span>Akun aktif (izinkan masuk)</span>
              </label>
            )}

            <div className="flex items-center justify-between pt-2 border-t border-[var(--rule)]">
              {editingUser.id !== currentUser?.id ? (
                <button
                  type="button"
                  onClick={() => requestAction('deleteUser', editingUser.id, editingUser.username)}
                  className="inline-flex items-center gap-1 text-xs font-medium text-rose-600 hover:underline"
                >
                  <Trash2 className="w-3.5 h-3.5" /> Hapus akun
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
                  className="px-4 py-1.5 rounded-lg action-primary text-xs font-medium"
                >
                  Simpan perubahan
                </button>
              </div>
            </div>
          </form>
        </DriveDialog>
      )}
      {action && (
        <ConfirmDialog
          title={`${actionLabels[action.kind]}?`}
          description={
            action.kind === 'deleteUser'
              ? `Akun @${action.name} dan seluruh file miliknya akan dihapus permanen. Tindakan ini tidak dapat dibatalkan.`
              : action.kind === 'deleteInvite'
                ? `Kode ${action.name} beserta riwayat pemakaiannya akan dihapus. Akun yang sudah terdaftar tetap dapat masuk.`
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
