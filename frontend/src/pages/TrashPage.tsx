import { useCallback, useEffect, useState } from 'react';
import { AlertTriangle, CheckSquare, RotateCcw, Square, Trash2 } from 'lucide-react';
import { ApiRequestError, trashApi } from '../api/client';
import { FileTypeBadge } from '../components/drive/FileTypeBadge';
import { useAuth } from '../contexts/AuthContext';
import { useToast } from '../contexts/ToastContext';
import type { TrashItem } from '../types/api';
import { formatBytes, formatDateTime } from '../utils/format';

export function TrashPage() {
  const { refreshUser } = useAuth();
  const { showToast } = useToast();

  const [items, setItems] = useState<TrashItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [confirmEmptyOpen, setConfirmEmptyOpen] = useState(false);

  const loadTrash = useCallback(async () => {
    setLoading(true);
    try {
      const list = await trashApi.list();
      setItems(list);
    } catch {
      showToast('error', 'Gagal memuat isi Sampah');
    } finally {
      setLoading(false);
    }
  }, [showToast]);

  useEffect(() => {
    void loadTrash();
  }, [loadTrash]);

  const toggleSelect = (id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const handleRestore = async (ids: string[]) => {
    try {
      await trashApi.restore(ids);
      showToast('success', `${ids.length} item dipulihkan ke Drive`);
      setSelectedIds(new Set());
      await loadTrash();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal memulihkan item');
    }
  };

  const handlePermanentDelete = async (ids: string[]) => {
    try {
      const res = await trashApi.deletePermanent(ids);
      showToast('info', `${res.deletedCount} item dihapus permanen (${formatBytes(res.freedBytes)} dibebaskan)`);
      setSelectedIds(new Set());
      await refreshUser();
      await loadTrash();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal menghapus permanen');
    }
  };

  const handleEmptyTrash = async () => {
    try {
      const res = await trashApi.emptyTrash();
      setConfirmEmptyOpen(false);
      showToast('info', `Sampah dikosongkan (${formatBytes(res.freedBytes)} ruang kuota dibebaskan)`);
      setSelectedIds(new Set());
      await refreshUser();
      await loadTrash();
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Gagal mengosongkan Sampah');
    }
  };

  const totalTrashBytes = items.reduce((acc, it) => acc + it.sizeBytes, 0);

  return (
    <div className="flex-1 flex flex-col p-4 sm:p-6 lg:p-8 gap-5">
      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
        <div>
          <h1 className="text-lg font-bold">Sampah (Recycle Bin)</h1>
          <p className="text-xs text-zinc-500 dark:text-zinc-400 mt-0.5">
            File di Sampah tetap memakai kuota sampai dihapus permanen ({formatBytes(totalTrashBytes)} total).
          </p>
        </div>

        {items.length > 0 && (
          <button
            type="button"
            onClick={() => setConfirmEmptyOpen(true)}
            className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg bg-rose-600 hover:bg-rose-500 text-white text-xs font-medium self-start sm:self-auto"
          >
            <Trash2 className="w-4 h-4" />
            <span>Kosongkan Sampah</span>
          </button>
        )}
      </div>

      {selectedIds.size > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-2.5 rounded-xl bg-sky-50 dark:bg-sky-950/50 border border-sky-200 dark:border-sky-900 text-xs">
          <span className="font-semibold">{selectedIds.size} dipilih</span>
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => void handleRestore(Array.from(selectedIds))}
              className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-white font-medium"
            >
              <RotateCcw className="w-3.5 h-3.5" /> Pulihkan
            </button>
            <button
              type="button"
              onClick={() => void handlePermanentDelete(Array.from(selectedIds))}
              className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-rose-600 hover:bg-rose-500 text-white font-medium"
            >
              <Trash2 className="w-3.5 h-3.5" /> Hapus Permanen
            </button>
          </div>
        </div>
      )}

      {loading ? (
        <div className="space-y-2">
          {Array.from({ length: 4 }).map((_, i) => (
            <div key={i} className="h-12 rounded-lg bg-zinc-200/60 dark:bg-zinc-900 animate-pulse" />
          ))}
        </div>
      ) : items.length === 0 ? (
        <div className="flex-1 flex flex-col items-center justify-center rounded-2xl border border-dashed border-zinc-300 dark:border-zinc-800 py-16 text-center">
          <Trash2 className="w-10 h-10 text-zinc-400 mb-3" />
          <h2 className="text-sm font-semibold">Sampah bersih</h2>
          <p className="text-xs text-zinc-500 mt-1">Tidak ada file atau folder yang dihapus.</p>
        </div>
      ) : (
        <div className="rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-zinc-200 dark:border-zinc-800 text-zinc-500 bg-zinc-50 dark:bg-zinc-950/50">
              <tr>
                <th className="w-10 px-3 py-2.5">
                  <button
                    type="button"
                    onClick={() =>
                      setSelectedIds(
                        selectedIds.size === items.length ? new Set() : new Set(items.map((i) => i.id))
                      )
                    }
                    aria-label="Pilih semua item sampah"
                  >
                    {selectedIds.size === items.length ? (
                      <CheckSquare className="w-4 h-4 text-sky-600" />
                    ) : (
                      <Square className="w-4 h-4" />
                    )}
                  </button>
                </th>
                <th className="px-3 py-2.5 font-semibold">Nama</th>
                <th className="px-3 py-2.5 font-semibold hidden md:table-cell">Lokasi Asal</th>
                <th className="px-3 py-2.5 font-semibold hidden sm:table-cell">Ukuran</th>
                <th className="px-3 py-2.5 font-semibold hidden lg:table-cell">Waktu Dihapus</th>
                <th className="px-3 py-2.5 font-semibold text-right">Aksi</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800/80">
              {items.map((it) => {
                const isSelected = selectedIds.has(it.id);
                return (
                  <tr key={it.id} className="hover:bg-zinc-50 dark:hover:bg-zinc-800/40">
                    <td className="px-3 py-2.5">
                      <button type="button" onClick={() => toggleSelect(it.id)} aria-label={`Pilih ${it.name}`}>
                        {isSelected ? (
                          <CheckSquare className="w-4 h-4 text-sky-600" />
                        ) : (
                          <Square className="w-4 h-4 text-zinc-400" />
                        )}
                      </button>
                    </td>
                    <td className="px-3 py-2.5">
                      <div className="flex items-center gap-2.5">
                        <FileTypeBadge type={it.type} mimeType={it.mimeType} extension={it.extension} />
                        <span className="font-medium truncate max-w-xs">{it.name}</span>
                      </div>
                    </td>
                    <td className="px-3 py-2.5 text-zinc-500 font-mono hidden md:table-cell truncate max-w-xs">
                      /{it.origPath}
                    </td>
                    <td className="px-3 py-2.5 text-zinc-500 hidden sm:table-cell whitespace-nowrap">
                      {formatBytes(it.sizeBytes)}
                    </td>
                    <td className="px-3 py-2.5 text-zinc-500 hidden lg:table-cell whitespace-nowrap">
                      {formatDateTime(it.trashedAt)}
                    </td>
                    <td className="px-3 py-2.5 text-right whitespace-nowrap">
                      <div className="inline-flex items-center gap-1">
                        <button
                          type="button"
                          onClick={() => void handleRestore([it.id])}
                          title="Pulihkan"
                          className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md border border-zinc-200 dark:border-zinc-700 hover:border-sky-500 text-xs font-medium"
                        >
                          <RotateCcw className="w-3.5 h-3.5" /> Pulihkan
                        </button>
                        <button
                          type="button"
                          onClick={() => void handlePermanentDelete([it.id])}
                          title="Hapus Permanen"
                          aria-label={`Hapus permanen ${it.name}`}
                          className="p-1.5 rounded hover:bg-rose-50 dark:hover:bg-rose-950/40 text-zinc-400 hover:text-rose-600"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}

      {confirmEmptyOpen && (
        <div
          role="dialog"
          aria-modal="true"
          className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-zinc-950/60 backdrop-blur-xs"
        >
          <div className="w-full max-w-sm rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 p-5 space-y-4 shadow-xl">
            <div className="flex items-center gap-2.5 text-rose-600 dark:text-rose-400">
              <AlertTriangle className="w-5 h-5 shrink-0" />
              <h2 className="text-base font-semibold">Kosongkan Seluruh Sampah?</h2>
            </div>
            <p className="text-xs text-zinc-600 dark:text-zinc-300 leading-relaxed">
              Seluruh <strong>{items.length} item</strong> ({formatBytes(totalTrashBytes)}) akan dihapus secara permanen dari hardisk server dan tidak dapat dikembalikan.
            </p>
            <div className="flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setConfirmEmptyOpen(false)}
                className="px-3.5 py-1.5 rounded-lg border border-zinc-200 dark:border-zinc-800 text-xs font-medium"
              >
                Batal
              </button>
              <button
                type="button"
                onClick={() => void handleEmptyTrash()}
                className="px-4 py-1.5 rounded-lg bg-rose-600 hover:bg-rose-500 text-white text-xs font-medium"
              >
                Ya, Hapus Permanen
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
