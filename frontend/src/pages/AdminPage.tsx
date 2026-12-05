import { translate } from '../language';
import { useLanguage } from '../i18n';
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

export function AdminPage() {
  const { t } = useLanguage();
  const actionLabels = {
    deleteUser: t("Hapus akun", "Delete account"),
    deleteInvite: t("Hapus undangan", "Delete invitation"),
    unlock: t("Buka kunci akun", "Unlock account"),
  };
  const { user: currentUser, refreshUser } = useAuth();
  const { showToast } = useToast();

  const [tab, setTab] = useState<'overview' | 'users' | 'invites' | 'audit' | 'maintenance'>('overview');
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
      showToast('error', err instanceof ApiRequestError ? err.message : translate("Gagal memuat statistik server", "Could not load server statistics"));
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
      showToast('error', translate("Gagal memuat log audit", "Could not load the audit log"));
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
      showToast('success', t(`Pengguna @${newUsername} berhasil dibuat`, `User @${newUsername} created`));
      setCreateOpen(false);
      setNewUsername('');
      setNewEmail('');
      setNewDisplayName('');
      setNewPassword('');
      await loadStats();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : t("Gagal membuat pengguna", "Could not create the user"));
    }
  };

  useEffect(() => {
    if (!historyInvite) return;
    let current = true;
    void adminApi.listInviteRedemptions(historyInvite.id).then(
      (items) => { if (current) setRedemptions(items); },
      (err: unknown) => {
        if (current) setHistoryError(err instanceof ApiRequestError ? err.message : translate("Riwayat gagal dimuat.", "Could not load registration history."));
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
      setInviteError(t("Masukkan kuota yang valid.", "Enter a valid quota."));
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
      showToast('success', editingInvite ? t("Perubahan undangan disimpan.", "Invitation changes saved.") : t(`Kode undangan ${saved.code} dibuat.`, `Invitation code ${saved.code} created.`));
      setInviteOpen(false);
    } catch (err) {
      setInviteError(err instanceof ApiRequestError ? err.message : t("Undangan gagal disimpan.", "Could not save the invitation."));
    } finally {
      setInviteBusy(false);
    }
  };

  const handleCopyInviteLink = async (inv: FamilyInviteRecord) => {
    const link = `${window.location.origin}/login?invite=${encodeURIComponent(inv.code)}`;
    const ok = await copyToClipboard(link);
    if (ok) {
      setCopiedInviteId(inv.id);
      showToast('success', t(`Tautan undangan ${inv.code} disalin`, `Invitation link for ${inv.code} copied`));
      setTimeout(() => setCopiedInviteId((prev) => (prev === inv.id ? null : prev)), 2000);
    } else {
      showToast('error', t("Gagal menyalin tautan undangan", "Could not copy the invitation link"));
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
      showToast('success', t(`Pengaturan @${editingUser.username} disimpan`, `Settings for @${editingUser.username} saved`));
      setEditingUser(null);
      await refreshUser();
      await loadStats();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : t("Gagal memperbarui pengguna", "Could not update the user"));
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
        showToast('success', t(`Undangan ${action.name} dihapus.`, `Invitation ${action.name} deleted.`));
      } else if (action.kind === 'deleteUser') {
        await adminApi.deleteUser(action.id);
        setEditingUser(null);
        showToast('success', t(`Akun @${action.name} dihapus.`, `Account @${action.name} deleted.`));
      } else {
        await adminApi.updateUser(action.id, { unlockAccount: true });
        setEditingUser((previous) => previous?.id === action.id ? { ...previous, isLocked: false } : previous);
        showToast('success', t(`Kunci akun @${action.name} dibuka.`, `Account @${action.name} unlocked.`));
      }
      setAction(null);
      void loadStats();
    } catch (err) {
      setActionError(err instanceof ApiRequestError ? err.message : t("Permintaan gagal. Silakan coba lagi.", "Request failed. Please try again."));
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
        t(`Optimasi selesai: ${String(res.reconciledUsers ?? 0)} pengguna direkonsiliasi, ${String(res.expiredSessionsPurged ?? 0)} sesi usang dihapus.`, `Optimization complete: ${String(res.reconciledUsers ?? 0)} users reconciled, ${String(res.expiredSessionsPurged ?? 0)} expired sessions removed.`)
      );
      await refreshUser();
      await loadStats();
    } catch {
      showToast('error', t("Gagal menjalankan optimasi database", "Could not optimize the database"));
    } finally {
      setRunningOptimize(false);
    }
  };

  const handleBackupDB = async () => {
    setRunningBackup(true);
    try {
      const b = await adminApi.backupDatabase();
      showToast('success', t(`Backup ${b.name} (${formatBytes(b.sizeBytes)}) dibuat`, `Backup ${b.name} (${formatBytes(b.sizeBytes)}) created`));
      await loadStats();
    } catch {
      showToast('error', t("Gagal membuat backup SQLite", "Could not create the SQLite backup"));
    } finally {
      setRunningBackup(false);
    }
  };

  const diskPct =
    stats && stats.disk.totalBytes > 0
      ? Math.min(100, Math.round((stats.disk.usedBytes / stats.disk.totalBytes) * 100))
      : 0;

  return (
    <div className="workspace-page management-page">
      <div className="management-toolbar">
        <h1 className="page-title">{t("Admin server", "Server administration")}</h1>
        <button type="button" onClick={() => void (tab === 'audit' ? loadAuditLogs() : loadStats())}
          disabled={tab === 'audit' ? loadingLogs : loadingStats} className="management-button disabled:opacity-50">
          <RefreshCw aria-hidden="true" className="size-4" />{t("Muat ulang", "Refresh")}
        </button>
      </div>
      <div role="group" aria-label={t("Bagian administrasi", "Administration sections")} className="admin-nav">
        {([
          ['overview', t("Ringkasan", "Overview"), HardDrive],
          ['users', t("Pengguna", "Users"), Users],
          ['invites', t("Undangan", "Invitations"), UserPlus],
          ['audit', t("Log audit", "Audit log"), Activity],
          ['maintenance', t("Pemeliharaan", "Maintenance"), Database],
        ] as const).map(([value, label, Icon]) => (
          <button key={value} type="button" aria-pressed={tab === value} onClick={() => setTab(value)} className="management-nav-link">
            <Icon aria-hidden="true" className="size-4 shrink-0" />{label}
          </button>
        ))}
      </div>
      {tab !== 'audit' && !stats ? (
        <p role={loadingStats ? 'status' : 'alert'} className="management-panel text-sm text-[var(--text-secondary)]">
          {loadingStats ? t("Memuat data server…", "Loading server data…")
            : t("Data server gagal dimuat. Pilih Muat ulang untuk mencoba lagi.", "Could not load server data. Select Refresh to try again.")}
        </p>
      ) : tab === 'overview' && stats ? (
        <div>
            {/* Real-Time Proxmox Disk Card */}
            <div className="management-panel space-y-4">
              <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2">
                <div className="flex items-center gap-2.5">
                  <HardDrive className="w-5 h-5 text-[var(--accent)]" />
                  <div>
                    <h2 className="text-sm font-semibold">{t("Partisi penyimpanan server (/data)", "Server storage volume (/data)")}</h2>
                    <p className="text-xs text-[var(--muted)]">{t("Status ruang hardisk fisik host/bind-mount secara real-time", "Live disk usage for the host or bind mount")}</p>
                  </div>
                </div>
                <div className="text-right tabular-nums">
                  <span className="text-sm font-bold text-emerald-600 dark:text-emerald-400">
                    {formatBytes(stats.disk.freeBytes)}{t(" tersedia", " available")}
                  </span>
                  <span className="text-xs text-[var(--muted)] ml-1.5">
                    {t("dari ", "of ")}{formatBytes(stats.disk.totalBytes)} ({diskPct}{t("% terpakai)", "% used)")}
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

              <div className="grid grid-cols-2 gap-3 text-xs sm:grid-cols-4">
                <div className="rounded-lg bg-[var(--paper)] px-3 py-3">
                  <div className="text-[var(--muted)]">{t("Terpakai Drive", "Drive usage")}</div>
                  <div className="text-base font-semibold tabular-nums mt-1">{formatBytes(stats.totalDriveUsedBytes)}</div>
                </div>
                <div className="rounded-lg bg-[var(--paper)] px-3 py-3">
                  <div className="text-[var(--muted)]">{t("Di dalam Sampah", "In Trash")}</div>
                  <div className="text-sm font-semibold tabular-nums mt-0.5">{formatBytes(stats.totalTrashBytes)}</div>
                </div>
                <div className="rounded-lg bg-[var(--paper)] px-3 py-3">
                  <div className="text-[var(--muted)]">{t("Pengguna aktif", "Active users")}</div>
                  <div className="text-sm font-semibold tabular-nums mt-0.5">
                    {stats.activeUsers} / {stats.totalUsers}
                  </div>
                </div>
                <div className="rounded-lg bg-[var(--paper)] px-3 py-3">
                  <div className="text-[var(--muted)]">{t("File / Tautan aktif", "Files / Active links")}</div>
                  <div className="text-sm font-semibold tabular-nums mt-0.5">
                    {stats.totalFiles}{t(" file · ", " files · ")}{stats.activeShares}{t(" tautan", " links")}
                  </div>
                </div>
              </div>
            </div>

        </div>
      ) : tab === 'users' && stats ? (
        <div className="space-y-4">
            {/* User Management Section */}
            <div className="space-y-3">
              <div className="management-toolbar">
                <h2 className="text-sm font-semibold flex items-center gap-2">
                  <Users className="w-4 h-4 text-[var(--accent)]" />
                  <span>{t("Manajemen pengguna & kuota", "Users and quotas")}</span>
                </h2>
                <button
                  type="button"
                  onClick={() => setCreateOpen(true)}
                  className="action-primary inline-flex min-h-11 items-center gap-1.5 rounded-lg px-3 text-sm font-semibold"
                >
                  <Plus className="w-4 h-4" />{t(" Tambah pengguna", " Add user")}
                </button>
              </div>

              <div className="admin-table" role="region" tabIndex={0} aria-label={t("Pengguna dan kuota", "Users and quotas")}>
                <table className="data-table w-full text-left text-sm">
                  <thead className="border-b border-[var(--rule)] bg-[var(--paper)] text-xs text-[var(--text-secondary)]">
                    <tr>
                      <th scope="col" className="px-4 py-3 font-semibold w-[34%]">{t("Pengguna", "User")}</th>
                      <th scope="col" className="px-4 py-3 font-semibold">{t("Peran & status", "Role & status")}</th>
                      <th scope="col" className="px-4 py-3 font-semibold w-[24%]">{t("Pemakaian kuota", "Quota usage")}</th>
                      <th scope="col" className="px-4 py-3 font-semibold hidden md:table-cell">{t("Item", "Items")}</th>
                      <th scope="col" className="px-4 py-3 font-semibold table-action-cell">{t("Aksi", "Actions")}</th>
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
                            <div className="flex flex-wrap items-center gap-1.5">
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
                                {u.isActive ? t("Aktif", "Active") : t("Nonaktif", "Inactive")}
                              </span>
                              {u.totpEnabled && (
                                <span
                                  title={t("2FA TOTP Aktif", "TOTP 2FA is enabled")}
                                  className="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 text-[10px] font-semibold"
                                >
                                  <ShieldCheck className="w-3 h-3" /> 2FA
                                </span>
                              )}
                              {u.isLocked && (
                                <button
                                  type="button"
                                  onClick={() => requestAction('unlock', u.id, u.username)}
                                  title={t("Klik untuk membuka kunci akun", "Unlock account")}
                                  className="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-700 dark:text-amber-300 text-[10px] font-semibold hover:bg-amber-500/25"
                                >
                                  <Unlock className="w-3 h-3" />{t(" Terkunci", " Locked")}
                                </button>
                              )}
                            </div>
                          </td>
                          <td className="px-4 py-3 min-w-44">
                            <div className="mb-1 flex flex-wrap justify-between gap-x-3 text-[11px] tabular-nums">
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
                            {u.fileCount}{t(" file · ", " files · ")}{u.folderCount}{t(" folder", " folders")}
                          </td>
                          <td className="table-action-cell py-3">
                            <button
                              type="button"
                              onClick={() => openEditUser(u)}
                              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:border-sky-500 font-medium"
                            >
                              <UserCog className="w-3.5 h-3.5" />{t(" Kelola", " Manage")}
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
                  {t("Zero-Peek Privacy Aktif", "Zero-Peek Privacy Enabled")}
                </div>
                <p className="text-emerald-800/90 dark:text-emerald-300/90 mt-0.5">
                  {t("Semua anggota keluarga berbagi pool penyimpanan disk yang sama secara dinamis dengan isolasi direktori pribadi penuh. Log audit memakai ID untuk mengenali file dan folder.", "Family members share the available disk space while keeping their private folders isolated. The audit log identifies files and folders by ID.")}
                </p>
              </div>
            </div>

        </div>
      ) : tab === 'invites' ? (
        <div className="space-y-3">
              <div className="management-toolbar">
            <h2 className="text-sm font-semibold flex items-center gap-2">
              <UserPlus className="w-4 h-4 text-[var(--accent)]" />
              <span>{t("Undangan anggota keluarga", "Family invitations")}</span>
            </h2>
            <button
              type="button"
              onClick={() => openInviteForm(null)}
              className="action-primary inline-flex min-h-11 items-center gap-1.5 rounded-lg px-3 text-sm font-semibold"
            >
              <Plus className="w-4 h-4" />{t(" Buat kode undangan", " Create invitation code")}
            </button>
              </div>

              <div className="admin-table" role="region" tabIndex={0} aria-label={t("Undangan keluarga", "Family invitations")}>
            <table className="data-table w-full text-left text-sm">
              <thead className="border-b border-[var(--rule)] bg-[var(--paper)] text-xs text-[var(--text-secondary)]">
                <tr>
                  <th scope="col" className="px-4 py-2.5 font-semibold">{t("Kode undangan", "Invitation code")}</th>
                  <th scope="col" className="px-4 py-2.5 font-semibold w-[28%]">{t("Catatan", "Note")}</th>
                  <th scope="col" className="px-4 py-2.5 font-semibold table-metric">{t("Batas kuota", "Quota limit")}</th>
                  <th scope="col" className="px-4 py-2.5 font-semibold table-count-cell">{t("Pemakaian", "Usage")}</th>
                  <th scope="col" className="px-4 py-2.5 font-semibold hidden md:table-cell">{t("Masa berlaku", "Expires")}</th>
                  <th scope="col" className="px-4 py-2.5 font-semibold table-action-cell">{t("Aksi", "Actions")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                {invites.length === 0 ? (
                  <tr>
                    <td colSpan={6} className="px-4 py-6 text-center text-zinc-500">
                      {t("Belum ada undangan keluarga. Buat kode undangan agar anggota keluarga dapat mendaftar sendiri.", "No family invitations yet. Create an invitation code so family members can register.")}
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
                        <td className="table-metric px-4 py-2.5">
                          {inv.quotaBytes > 0 ? formatQuota(inv.quotaBytes) : t("Ruang bersama", "Shared storage")}
                        </td>
                        <td className="table-count-cell px-4 py-2.5">
                          <button
                            type="button"
                            onClick={() => openInviteHistory(inv)}
                            aria-label={t(`Riwayat pemakaian ${inv.code}`, `Usage history for ${inv.code}`)}
                            className="inline-flex min-h-9 items-center gap-1.5 rounded-md px-2 text-xs font-medium hover:bg-[var(--paper)]"
                          >
                            <History className="size-3.5 text-[var(--muted)]" />
                            <span className="whitespace-nowrap tabular-nums">{inv.usedCount} / {inv.maxUses}</span>
                          </button>
                          {!usable && (
                            <p className="px-2 text-[var(--muted)]">
                              {!inv.isActive ? t("Nonaktif", "Inactive") : exhausted ? t("Penuh", "Fully used") : t("Kedaluwarsa", "Expired")}
                            </p>
                          )}
                        </td>
                        <td className="px-4 py-2.5 hidden md:table-cell text-zinc-500">
                          {formatDateTime(inv.expiresAt)}
                        </td>
                        <td className="table-action-cell py-2.5">
                          <div className="inline-flex items-center gap-1.5">
                            <button
                              type="button"
                              onClick={() => void handleCopyInviteLink(inv)}
                              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-zinc-200 dark:border-zinc-700 hover:border-sky-500 font-medium"
                            >
                              {copiedInviteId === inv.id ? (
                                <>
                                  <Check className="w-3.5 h-3.5 text-emerald-600" />{t(" Tersalin", " Copied")}
                                </>
                              ) : (
                                <>
                                  <Copy className="w-3.5 h-3.5" />{t(" Salin tautan", " Copy link")}
                                </>
                              )}
                            </button>
                            <button
                              type="button"
                              onClick={() => openInviteForm(inv)}
                              aria-label={t(`Edit undangan ${inv.code}`, `Edit invitation ${inv.code}`)}
                              className="inline-flex min-h-9 items-center gap-1 rounded-lg border border-[var(--rule)] px-2.5 font-medium hover:bg-[var(--paper)]"
                            >
                              <Pencil className="size-3.5" /> Edit
                            </button>
                            <button
                              type="button"
                              onClick={() => requestAction('deleteInvite', inv.id, inv.code)}
                              aria-label={t(`Hapus undangan ${inv.code}`, `Delete invitation ${inv.code}`)}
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
      ) : tab === 'audit' ? (
        /* AUDIT LOGS TAB */
        <div className="space-y-4">
          <div className="flex flex-wrap items-center gap-2.5">
            <select
              aria-label={t("Filter tipe aksi audit", "Filter audit actions")}
              value={filterAction}
              onChange={(e) => {
                setFilterAction(e.target.value);
                setLogPage(1);
              }}
              className="rounded-lg border border-zinc-200 dark:border-zinc-800 min-h-11 min-w-0 bg-[var(--surface)] px-3 py-2 text-sm font-medium"
            >
              <option value="">{t("Semua aktivitas", "All activity")}</option>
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
              placeholder={t("Filter alamat IP…", "Filter by IP address…")}
              aria-label={t("Filter alamat IP", "Filter by IP address")}
              className="rounded-lg border border-zinc-200 dark:border-zinc-800 min-h-11 min-w-0 bg-[var(--surface)] px-3 py-2 text-sm"
            />
          </div>

          <div className="admin-table" role="region" tabIndex={0} aria-label={t("Log audit", "Audit log")}>
            <table className="data-table w-full text-left text-sm">
              <thead className="border-b border-[var(--rule)] bg-[var(--paper)] text-xs text-[var(--text-secondary)]">
                <tr>
                  <th scope="col" className="px-4 py-3 font-semibold">{t("Waktu", "Time")}</th>
                  <th scope="col" className="px-4 py-3 font-semibold">{t("Aktivitas", "Activity")}</th>
                  <th scope="col" className="px-4 py-3 font-semibold">{t("Aktor", "Actor")}</th>
                  <th scope="col" className="px-4 py-3 font-semibold">{t("Alamat IP", "IP address")}</th>
                  <th scope="col" className="px-4 py-3 font-semibold w-[34%]">{t("Detail", "Details")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                {loadingLogs ? (
                  <tr>
                    <td colSpan={5} className="px-4 py-8 text-center text-zinc-500">
                      {t("Memuat jejak audit…", "Loading the audit log…")}
                    </td>
                  </tr>
                ) : logs.length === 0 ? (
                  <tr>
                    <td colSpan={5} className="px-4 py-8 text-center text-zinc-500">
                      {t("Tidak ada catatan audit.", "No audit entries.")}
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
                          {l.actorUsername ? `@${l.actorUsername}` : <span className="text-[var(--muted)]">{t("Tamu / Anonim", "Guest / Anonymous")}</span>}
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
            <div className="management-toolbar text-xs text-[var(--text-secondary)]">
              <span className="tabular-nums">
                {t("Halaman ", "Page ")}{logMeta.page}{t(" dari ", " of ")}{logMeta.totalPages} ({logMeta.totalItems}{t(" entri)", " entries)")}
              </span>
              <div className="flex gap-1.5">
                <button
                  type="button"
                  disabled={logPage <= 1}
                  onClick={() => setLogPage((p) => p - 1)}
                  className="min-h-9 px-3 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800 disabled:opacity-40"
                >
                  {t("Sebelumnya", "Previous")}
                </button>
                <button
                  type="button"
                  disabled={logPage >= logMeta.totalPages}
                  onClick={() => setLogPage((p) => p + 1)}
                  className="min-h-9 px-3 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800 disabled:opacity-40"
                >
                  {t("Berikutnya", "Next")}
                </button>
              </div>
            </div>
          )}
        </div>
      ) : (
        /* MAINTENANCE & BACKUP TAB */
        <div className="space-y-6">
          <div className="grid md:grid-cols-2 gap-4">
            <div className="management-panel flex flex-col items-start gap-3">
              <div className="flex items-center gap-2.5">
                <Sparkles className="w-5 h-5 text-[var(--accent)]" />
                <div>
                  <h2 className="text-sm font-semibold">{t("Optimasi SQLite WAL & rekonsiliasi kuota", "SQLite WAL optimization and quota reconciliation")}</h2>
                  <p className="text-xs text-[var(--muted)]">
                    {t("Bersihkan sesi usang, chunk upload kedaluwarsa, sinkronkan pemakaian kuota, & jalankan WAL checkpoint.", "Remove expired sessions and upload chunks, reconcile quotas, and run a WAL checkpoint.")}
                  </p>
                </div>
              </div>
              {stats && (
                <div className="rounded-lg bg-zinc-50 dark:bg-zinc-950/60 border border-zinc-200 dark:border-zinc-800 p-3 text-xs">
                  <p className="font-semibold">{t("Deduplikasi unggahan: ", "Upload deduplication: ")}{stats.smartDedupEnabled ? t("Aktif", "Active") : t("Nonaktif", "Inactive")}</p>
                  <p className="mt-1">{t("Ukuran logis salinan ekstra dalam masing-masing Drive: ", "Total logical size of extra copies across all Drives: ")}<strong>{formatBytes(stats.duplicateSavingsBytes || 0)}</strong></p>
                </div>
              )}
              <button
                type="button"
                disabled={runningOptimize}
                onClick={() => void handleOptimizeDB()}
                className="action-primary mt-auto min-h-11 rounded-lg px-4 text-sm font-medium disabled:opacity-50"
              >
                {runningOptimize ? t("Mengoptimalkan…", "Optimizing…") : t("Jalankan optimasi sekarang", "Optimize now")}
              </button>
            </div>

            <div className="management-panel flex flex-col items-start gap-3">
              <div className="flex items-center gap-2.5">
                <Archive className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
                <div>
                  <h2 className="text-sm font-semibold">{t("Backup online database (VACUUM INTO)", "Online database backup (VACUUM INTO)")}</h2>
                  <p className="text-xs text-[var(--muted)]">
                    {t("Buat salinan bersih dikaricloud.db ke /data/backups/ tanpa mematikan server (retensi 7 backup terbaru).", "Copy dikaricloud.db to /data/backups/ while the server is running. The seven most recent backups are kept.")}
                  </p>
                </div>
              </div>
              <button
                type="button"
                disabled={runningBackup}
                onClick={() => void handleBackupDB()}
                className="action-primary mt-auto min-h-11 rounded-lg px-4 text-sm font-medium disabled:opacity-50"
              >
                {runningBackup ? t("Membuat backup…", "Creating backup…") : t("Buat snapshot backup", "Create backup snapshot")}
              </button>
            </div>
          </div>

          <div className="admin-table" role="region" tabIndex={0} aria-label={t("Riwayat backup", "Backup history")}>
            <div className="px-4 py-3 border-b border-zinc-200 dark:border-zinc-800 text-xs font-semibold">
              {t("Riwayat backup database (/data/backups)", "Database backup history (/data/backups)")}
            </div>
            <table className="data-table w-full text-left text-sm">
              <thead className="border-b border-[var(--rule)] bg-[var(--paper)] text-xs text-[var(--text-secondary)]">
                <tr>
                  <th scope="col" className="px-4 py-2.5 font-semibold w-[58%]">{t("Nama file snapshot", "Snapshot filename")}</th>
                  <th scope="col" className="table-metric px-4 py-2.5 font-semibold">{t("Ukuran", "Size")}</th>
                  <th scope="col" className="px-4 py-2.5 font-semibold">{t("Waktu dibuat", "Created")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
                {!stats || stats.backups.length === 0 ? (
                  <tr>
                    <td colSpan={3} className="px-4 py-8 text-center text-zinc-500">
                      {t("Belum ada snapshot backup database. Klik “Buat snapshot backup” di atas.", "No database backup snapshots yet. Select “Create backup snapshot” to make one.")}
                    </td>
                  </tr>
                ) : (
                  stats.backups.map((b) => (
                    <tr key={b.name}>
                      <td className="px-4 py-2.5 font-mono font-medium">{b.name}</td>
                      <td className="table-metric px-4 py-2.5 text-zinc-500">{formatBytes(b.sizeBytes)}</td>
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
              <h2 id="admin-create-user-title" className="text-base font-semibold">{t("Tambah pengguna baru", "Add new user")}</h2>
              <button type="button" onClick={() => setCreateOpen(false)} aria-label={t("Tutup", "Close")} className="rail-icon">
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
                <label htmlFor="admin-new-display" className="block text-xs font-medium mb-1">{t("Nama tampilan", "Display name")}</label>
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
              <label htmlFor="admin-new-password" className="block text-xs font-medium mb-1">{t("Kata sandi awal (min. 8 karakter)", "Initial password (at least 8 characters)")}</label>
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
                <label htmlFor="admin-new-role" className="block text-xs font-medium mb-1">{t("Peran", "Role")}</label>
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
                <label htmlFor="admin-new-quota" className="block text-xs font-medium mb-1">{t("Kuota (GB, 0 = ruang bersama)", "Quota (GB, 0 = shared storage)")}</label>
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
                {t("Batal", "Cancel")}
              </button>
              <button
                type="submit"
                className="px-4 py-2 rounded-lg action-primary text-xs font-medium"
              >
                {t("Buat akun", "Create account")}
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
                  {editingInvite ? t("Edit undangan keluarga", "Edit family invitation") : t("Buat undangan keluarga", "Create family invitation")}
                </h2>
                {editingInvite && <p className="mt-1 font-mono text-xs text-[var(--muted)]">{editingInvite.code}</p>}
              </div>
              <button type="button" disabled={inviteBusy} onClick={() => setInviteOpen(false)} aria-label={t("Tutup", "Close")} className="rail-icon">
                <X className="size-4" />
              </button>
            </div>

            {editingInvite && (
              <p className="text-xs text-[var(--muted)]">{t("Perubahan berlaku untuk pendaftaran berikutnya.", "Changes apply to future registrations.")}</p>
            )}

            {inviteError && <p role="alert" className="text-sm text-rose-700 dark:text-rose-300">{inviteError}</p>}

            <div>
              <label htmlFor="admin-invite-note" className="mb-1 block text-xs font-medium">{t("Catatan untuk penerima (opsional)", "Note for the recipient (optional)")}</label>
              <input
                id="admin-invite-note"
                type="text"
                value={inviteNote}
                onChange={(e) => setInviteNote(e.target.value)}
                placeholder={t("Misal: Untuk Adik / HP Ibu", "Example: For a family member")}
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-[var(--paper)] px-3 py-2 text-sm"
              />
            </div>

            <div className="grid gap-3 sm:grid-cols-2">
              <div>
                <label htmlFor="admin-invite-quota" className="block text-xs font-medium mb-1">{t("Kuota GB (0 = bersama)", "Quota in GB (0 = shared)")}</label>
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
                <label htmlFor="admin-invite-uses" className="block text-xs font-medium mb-1">{t("Maks. akun", "Maximum accounts")}</label>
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
                  <label htmlFor="admin-invite-expiry" className="mb-1 block text-xs font-medium">{t("Tanggal dan jam kedaluwarsa", "Expiration date and time")}</label>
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
                  <label htmlFor="admin-invite-days" className="block text-xs font-medium mb-1">{t("Berlaku (hari)", "Valid for (days)")}</label>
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
                {t("Izinkan pendaftaran", "Allow registration")}
              </label>
            )}

            <div className="flex flex-wrap justify-end gap-2 pt-2">
              <button
                type="button"
                disabled={inviteBusy}
                onClick={() => setInviteOpen(false)}
                className="min-h-10 rounded-lg border border-[var(--rule)] px-4 text-sm font-medium disabled:opacity-50"
              >
                {t("Batal", "Cancel")}
              </button>
              <button
                type="submit"
                disabled={inviteBusy}
                className="action-primary min-h-10 rounded-lg px-4 text-sm font-medium disabled:opacity-50"
              >
                {inviteBusy ? t("Menyimpan…", "Saving…") : editingInvite ? t("Simpan perubahan", "Save changes") : t("Buat kode undangan", "Create invitation code")}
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
                <h2 id="admin-invite-history-title" className="text-base font-semibold">{t("Riwayat pendaftaran", "Registration history")}</h2>
                <p className="mt-1 text-xs text-[var(--muted)]">
                  <span className="font-mono">{historyInvite.code}</span> · {historyInvite.usedCount}{t(" pendaftaran", " registrations")}
                </p>
              </div>
              <button type="button" onClick={() => setHistoryInvite(null)} aria-label={t("Tutup", "Close")} className="rail-icon">
                <X className="size-4" />
              </button>
            </div>

            {historyError ? (
              <p role="alert" className="text-sm text-rose-700 dark:text-rose-300">{historyError}</p>
            ) : redemptions === null ? (
              <p role="status" className="text-sm text-[var(--muted)]">{t("Memuat riwayat…", "Loading history…")}</p>
            ) : (
              <>
                {redemptions.length > 0 ? (
                  <ul className="divide-y divide-[var(--rule)] border-y border-[var(--rule)]">
                    {redemptions.map((entry) => (
                      <li key={entry.userId} className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 py-3 text-sm">
                        <div className="min-w-0 break-words">
                          {entry.displayName && <p className="font-medium">{entry.displayName}</p>}
                          <p className="text-xs text-[var(--muted)]">
                            {entry.username ? `@${entry.username}` : t("Nama pengguna tidak tersedia", "Username unavailable")}
                            {!entry.accountExists ? t(" · Akun dihapus", " · Account deleted") : ''}
                          </p>
                        </div>
                        <time dateTime={entry.registeredAt} className="text-xs tabular-nums text-[var(--muted)]">
                          {formatDateTime(entry.registeredAt)}
                        </time>
                      </li>
                    ))}
                  </ul>
                ) : historyInvite.usedCount === 0 && (
                  <p className="text-sm text-[var(--muted)]">{t("Undangan ini belum dipakai untuk mendaftar.", "This invitation has not been used.")}</p>
                )}
                {redemptions.length < historyInvite.usedCount && (
                  <p className="text-sm text-[var(--muted)]">
                    {t("Rincian ", "Details for ")}{historyInvite.usedCount - redemptions.length}{t(" pendaftaran lama tidak tersedia.", " earlier registrations are unavailable.")}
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
                <h2 id="admin-edit-user-title" className="text-base font-semibold">{t("Kelola @", "Manage @")}{editingUser.username}</h2>
                <p className="text-xs text-[var(--muted)]">{t("Terpakai saat ini: ", "Current usage: ")}{formatBytes(editingUser.usedBytes)}</p>
              </div>
              <button type="button" onClick={() => setEditingUser(null)} aria-label={t("Tutup", "Close")} className="rail-icon">
                <X className="w-4 h-4" />
              </button>
            </div>

            {editingUser.isLocked && (
              <div className="flex items-center justify-between gap-2 rounded-lg border border-amber-300 dark:border-amber-800 bg-amber-50 dark:bg-amber-950/40 p-3 text-xs">
                <span className="text-amber-900 dark:text-amber-200">
                  {t("Akun ini sedang terkunci karena gagal login beruntun.", "This account is locked after repeated failed sign-in attempts.")}
                </span>
                <button
                  type="button"
                  onClick={() => requestAction('unlock', editingUser.id, editingUser.username)}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded bg-amber-700 hover:bg-amber-800 text-white font-medium shrink-0"
                >
                  <Unlock className="w-3 h-3" />{t(" Buka kunci", " Unlock")}
                </button>
              </div>
            )}

            <div className="grid grid-cols-2 gap-3">
              <div>
                <label htmlFor="admin-edit-role" className="block text-xs font-medium mb-1">{t("Peran", "Role")}</label>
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
                  <Database className="w-3.5 h-3.5" />{t(" Kuota (GB, 0 = tanpa batas)", " Quota (GB, 0 = unlimited)")}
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
              <label htmlFor="admin-edit-password" className="block text-xs font-medium mb-1">{t("Reset kata sandi (kosongkan jika tidak diubah)", "Reset password (leave blank to keep the current password)")}</label>
              <input
                id="admin-edit-password"
                type="password"
                minLength={8}
                value={editResetPassword}
                onChange={(e) => setEditResetPassword(e.target.value)}
                placeholder={t("Kata sandi baru minimal 8 karakter", "New password must have at least 8 characters")}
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
                <span>{t("Akun aktif (izinkan masuk)", "Active account (allow sign-in)")}</span>
              </label>
            )}

            <div className="flex items-center justify-between pt-2 border-t border-[var(--rule)]">
              {editingUser.id !== currentUser?.id ? (
                <button
                  type="button"
                  onClick={() => requestAction('deleteUser', editingUser.id, editingUser.username)}
                  className="inline-flex items-center gap-1 text-xs font-medium text-rose-600 hover:underline"
                >
                  <Trash2 className="w-3.5 h-3.5" />{t(" Hapus akun", " Delete account")}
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
                  {t("Batal", "Cancel")}
                </button>
                <button
                  type="submit"
                  className="px-4 py-1.5 rounded-lg action-primary text-xs font-medium"
                >
                  {t("Simpan perubahan", "Save changes")}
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
              ? t(`Akun @${action.name} dan seluruh file miliknya akan dihapus permanen. Tindakan ini tidak dapat dibatalkan.`, `Account @${action.name} and all its files will be permanently deleted. This action cannot be undone.`)
              : action.kind === 'deleteInvite'
                ? t(`Kode ${action.name} beserta riwayat pemakaiannya akan dihapus. Akun yang sudah terdaftar tetap dapat masuk.`, `Code ${action.name} and its usage history will be deleted. Existing accounts can still sign in.`)
                : t(`Pengguna @${action.name} dapat mencoba masuk lagi setelah kunci dibuka.`, `User @${action.name} can sign in again after the account is unlocked.`)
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
