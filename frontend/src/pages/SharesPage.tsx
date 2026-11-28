import { useCallback, useEffect, useState } from 'react';
import { Check, Copy, ExternalLink, Eye, Globe, Link2, Lock, Trash2 } from 'lucide-react';
import { sharesApi } from '../api/client';
import { FileTypeBadge } from '../components/drive/FileTypeBadge';
import { useToast } from '../contexts/ToastContext';
import type { ShareRecord } from '../types/api';
import { formatBytes, formatDateTime } from '../utils/format';
import { copyToClipboard } from '../utils/clipboard';

export function SharesPage() {
  const { showToast } = useToast();
  const [shares, setShares] = useState<ShareRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [copiedId, setCopiedId] = useState<string | null>(null);

  const loadShares = useCallback(async () => {
    setLoading(true);
    try {
      const list = await sharesApi.list();
      setShares(list);
    } catch {
      showToast('error', 'Gagal memuat daftar tautan berbagi');
    } finally {
      setLoading(false);
    }
  }, [showToast]);

  useEffect(() => {
    void loadShares();
  }, [loadShares]);

  const copyLink = async (s: ShareRecord) => {
    const url = `${window.location.origin}/s/${s.token}`;
    const ok = await copyToClipboard(url);
    if (ok) {
      setCopiedId(s.id);
      showToast('success', 'Tautan disalin ke clipboard');
      setTimeout(() => setCopiedId((prev) => (prev === s.id ? null : prev)), 1800);
    } else {
      showToast('error', 'Gagal menyalin tautan ke clipboard');
    }
  };

  const togglePermission = async (s: ShareRecord) => {
    try {
      await sharesApi.update(s.id, {
        permission: s.permission === 'ALLOW_DOWNLOAD' ? 'VIEW_ONLY' : 'ALLOW_DOWNLOAD',
      });
      await loadShares();
    } catch {
      showToast('error', 'Gagal mengubah izin tautan');
    }
  };

  const revokeShare = async (id: string) => {
    try {
      await sharesApi.remove(id);
      showToast('info', 'Tautan berbagi telah dicabut');
      await loadShares();
    } catch {
      showToast('error', 'Gagal mencabut tautan');
    }
  };

  return (
    <div className="flex-1 flex flex-col p-4 sm:p-6 lg:p-8 gap-5">
      <div>
        <h1 className="text-lg font-bold">Tautan Publik Aktif</h1>
        <p className="text-xs text-zinc-500 dark:text-zinc-400 mt-0.5">
          Kelola seluruh file dan folder yang Anda bagikan beserta proteksi password, masa kedaluwarsa, dan hak unduh.
        </p>
      </div>

      {loading ? (
        <div className="space-y-2">
          {Array.from({ length: 3 }).map((_, i) => (
            <div key={i} className="h-14 rounded-lg bg-zinc-200/60 dark:bg-zinc-900 animate-pulse" />
          ))}
        </div>
      ) : shares.length === 0 ? (
        <div className="flex-1 flex flex-col items-center justify-center rounded-2xl border border-dashed border-zinc-300 dark:border-zinc-800 py-16 text-center">
          <Link2 className="w-10 h-10 text-zinc-400 mb-3" />
          <h2 className="text-sm font-semibold">Belum ada tautan publik</h2>
          <p className="text-xs text-zinc-500 mt-1">
            Klik ikon rantai (Bagikan) pada file atau folder di Drive Saya untuk membuat tautan.
          </p>
        </div>
      ) : (
        <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-zinc-200 dark:border-zinc-800 text-zinc-500 bg-zinc-50 dark:bg-zinc-950/50">
              <tr>
                <th className="px-4 py-3 font-semibold">Item</th>
                <th className="px-4 py-3 font-semibold">Akses & Proteksi</th>
                <th className="px-4 py-3 font-semibold hidden md:table-cell">Kedaluwarsa</th>
                <th className="px-4 py-3 font-semibold hidden sm:table-cell">Kunjungan / Unduhan</th>
                <th className="px-4 py-3 font-semibold text-right">Aksi</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
              {shares.map((s) => (
                <tr key={s.id} className="hover:bg-zinc-50 dark:hover:bg-zinc-800/40">
                  <td className="px-4 py-3">
                    <div className="flex items-center gap-2.5">
                      <FileTypeBadge type={s.nodeType} mimeType="" extension="" />
                      <div className="min-w-0">
                        <div className="font-medium truncate max-w-56">{s.nodeName}</div>
                        <div className="text-[11px] text-zinc-500">
                          {s.nodeType === 'FOLDER' ? 'Folder' : formatBytes(s.sizeBytes)}
                        </div>
                      </div>
                    </div>
                  </td>
                  <td className="px-4 py-3">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <button
                        type="button"
                        onClick={() => void togglePermission(s)}
                        className="inline-flex items-center gap-1 px-2 py-1 rounded-md border border-zinc-200 dark:border-zinc-700 hover:border-sky-500 font-medium"
                      >
                        {s.permission === 'ALLOW_DOWNLOAD' ? (
                          <>
                            <Globe className="w-3.5 h-3.5 text-emerald-500" /> Boleh Unduh
                          </>
                        ) : (
                          <>
                            <Eye className="w-3.5 h-3.5 text-amber-500" /> View Only
                          </>
                        )}
                      </button>
                      {s.hasPassword && (
                        <span className="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-amber-500/10 text-amber-700 dark:text-amber-300 font-medium">
                          <Lock className="w-3 h-3" /> Password
                        </span>
                      )}
                    </div>
                  </td>
                  <td className="px-4 py-3 hidden md:table-cell text-zinc-500 whitespace-nowrap">
                    {s.isExpired ? (
                      <span className="text-rose-600 font-medium">Kedaluwarsa</span>
                    ) : s.expiresAt ? (
                      formatDateTime(s.expiresAt)
                    ) : (
                      'Permanen'
                    )}
                  </td>
                  <td className="px-4 py-3 hidden sm:table-cell text-zinc-500 font-mono">
                    {s.accessCount}x · {s.downloadCount}/{s.maxDownloads > 0 ? s.maxDownloads : '∞'}
                  </td>
                  <td className="px-4 py-3 text-right whitespace-nowrap">
                    <div className="inline-flex items-center gap-1">
                      <button
                        type="button"
                        onClick={() => void copyLink(s)}
                        className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-white font-medium"
                      >
                        {copiedId === s.id ? <Check className="w-3.5 h-3.5" /> : <Copy className="w-3.5 h-3.5" />}
                        Salin URL
                      </button>
                      <a
                        href={`/s/${s.token}`}
                        target="_blank"
                        rel="noopener noreferrer"
                        aria-label="Buka tautan publik"
                        className="p-1.5 rounded-lg hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-500"
                      >
                        <ExternalLink className="w-4 h-4" />
                      </a>
                      <button
                        type="button"
                        onClick={() => void revokeShare(s.id)}
                        aria-label="Cabut tautan"
                        className="p-1.5 rounded-lg hover:bg-rose-50 dark:hover:bg-rose-950/40 text-zinc-400 hover:text-rose-600"
                      >
                        <Trash2 className="w-4 h-4" />
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
