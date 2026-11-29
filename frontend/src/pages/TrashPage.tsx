import { useCallback, useEffect, useRef, useState } from 'react';
import { AlertCircle, RotateCcw, Trash2, X } from 'lucide-react';
import { ApiRequestError, trashApi } from '../api/client';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { FileTypeBadge } from '../components/drive/FileTypeBadge';
import { useAuth } from '../contexts/AuthContext';
import { useToast } from '../contexts/ToastContext';
import type { TrashItem } from '../types/api';
import { formatBytes, formatDateTime } from '../utils/format';

type TrashAction = 'restore' | 'delete' | 'empty';
interface PendingAction {
  kind: TrashAction;
  items: TrashItem[];
}

function originalFolder(item: TrashItem) {
  const slash = item.origPath.lastIndexOf('/');
  return slash < 0 ? 'Drive Saya' : 'Drive Saya/' + item.origPath.slice(0, slash);
}

export function TrashPage() {
  const { refreshUser } = useAuth();
  const { showToast } = useToast();
  const [items, setItems] = useState<TrashItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadFailed, setLoadFailed] = useState(false);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [pending, setPending] = useState<PendingAction | null>(null);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const loadVersion = useRef(0);

  const loadTrash = useCallback(async () => {
    const version = ++loadVersion.current;
    setLoading(true);
    setLoadFailed(false);
    try {
      const list = await trashApi.list();
      if (version !== loadVersion.current) return;
      setItems(list);
      const currentIds = new Set(list.map((item) => item.id));
      setSelectedIds((previous) => new Set([...previous].filter((id) => currentIds.has(id))));
    } catch {
      if (version === loadVersion.current) setLoadFailed(true);
    } finally {
      if (version === loadVersion.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadTrash();
    return () => { loadVersion.current++; };
  }, [loadTrash]);

  const toggleSelect = (id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const confirmAction = async () => {
    if (!pending || inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    const restoring = pending.kind === 'restore';
    try {
      if (restoring) {
        // Restore parents first when both a folder and its independently trashed children are selected.
        const ordered = [...pending.items].sort((a, b) => a.origPath.split('/').length - b.origPath.split('/').length);
        const restored = await trashApi.restore(ordered.map((item) => item.id));
        showToast('success', restored.length === 1
          ? `Item dipulihkan ke Drive Saya/${restored[0].relPath}.`
          : `${restored.length} item dipulihkan ke Drive.`);
      } else {
        // Even when emptying, act only on the items covered by this confirmation.
        const result = await trashApi.deletePermanent(pending.items.map((item) => item.id));
        showToast('success', `${result.deletedCount} item dihapus permanen. ${formatBytes(result.freedBytes)} dibebaskan.`);
      }
    } catch (err) {
      showToast('error', err instanceof ApiRequestError ? err.message : 'Permintaan gagal. Periksa kembali item yang masih ada di Sampah.');
    } finally {
      setPending(null);
      setBusy(false);
      inFlight.current = false;
      // Some items may have been processed before a later request failed.
      void loadTrash();
      if (!restoring) void refreshUser();
    }
  };

  const totalBytes = items.reduce((sum, item) => sum + item.sizeBytes, 0);
  const ready = !loading && !loadFailed;
  const allSelected = items.length > 0 && selectedIds.size === items.length;
  const selected = () => items.filter((item) => selectedIds.has(item.id));
  const single = pending?.items.length === 1 ? pending.items[0] : null;
  const target = single ? `“${single.name}”` : `${pending?.items.length ?? 0} item`;
  const restoring = pending?.kind === 'restore';

  return (
    <div className="flex-1 min-w-0 flex flex-col gap-5 p-4 sm:p-6 lg:p-8">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-bold">Sampah</h1>
          {ready && items.length > 0 && (
            <p className="mt-1 text-sm text-zinc-600 dark:text-zinc-400">
              {items.length} item menggunakan {formatBytes(totalBytes)} ruang penyimpanan.
            </p>
          )}
        </div>
        {ready && items.length > 0 && (
          <button type="button" onClick={() => setPending({ kind: 'empty', items })}
            className="inline-flex items-center gap-2 rounded-lg border border-rose-200 px-3 py-2 text-sm font-medium text-rose-700 hover:bg-rose-50 dark:border-rose-900 dark:text-rose-300 dark:hover:bg-rose-950/40">
            <Trash2 className="size-4" /> Kosongkan Sampah
          </button>
        )}
      </header>

      {ready && selectedIds.size > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-sky-200 bg-sky-50 px-3 py-2 text-sm dark:border-sky-900 dark:bg-sky-950/50">
          <div className="flex items-center gap-2">
            <button type="button" onClick={() => setSelectedIds(new Set())} aria-label="Batalkan pilihan"
              className="rounded-lg p-2 hover:bg-sky-100 dark:hover:bg-sky-900"><X className="size-4" /></button>
            <span className="font-semibold">{selectedIds.size} dipilih</span>
          </div>
          <div className="flex flex-wrap gap-2">
            <button type="button" onClick={() => setPending({ kind: 'restore', items: selected() })}
              className="inline-flex items-center gap-1.5 rounded-lg bg-sky-700 px-3 py-2 text-xs font-medium text-white hover:bg-sky-800">
              <RotateCcw className="size-4" /> Pulihkan
            </button>
            <button type="button" onClick={() => setPending({ kind: 'delete', items: selected() })}
              className="inline-flex items-center gap-1.5 rounded-lg border border-rose-200 bg-white px-3 py-2 text-xs font-medium text-rose-700 hover:bg-rose-50 dark:border-rose-900 dark:bg-zinc-900 dark:text-rose-300">
              <Trash2 className="size-4" /> Hapus permanen
            </button>
          </div>
        </div>
      )}

      {loading ? (
        <div role="status" className="space-y-2">
          <span className="sr-only">Memuat isi Sampah…</span>
          {Array.from({ length: 4 }, (_, i) => <div key={i} className="h-14 rounded-lg bg-zinc-200/60 dark:bg-zinc-900 animate-pulse" />)}
        </div>
      ) : loadFailed ? (
        <div role="alert" className="rounded-xl border p-6 text-center">
          <AlertCircle className="mx-auto mb-2 size-6 text-amber-600" />
          <p className="text-sm">Isi Sampah gagal dimuat.</p>
          <button type="button" onClick={() => void loadTrash()} className="mt-3 rounded-lg border px-3 py-2 text-sm font-semibold">Coba lagi</button>
        </div>
      ) : items.length === 0 ? (
        <div className="flex-1 flex flex-col items-center justify-center rounded-2xl border border-dashed border-zinc-300 dark:border-zinc-800 py-16 text-center">
          <Trash2 className="mb-3 size-10 text-zinc-400" />
          <h2 className="font-semibold">Sampah kosong</h2>
          <p className="mt-1 text-sm text-zinc-500 dark:text-zinc-400">File dan folder yang Anda hapus dari Drive akan muncul di sini.</p>
        </div>
      ) : (
        <div className="overflow-hidden rounded-xl border bg-white dark:bg-zinc-900">
          <table className="w-full table-fixed text-left text-sm">
            <thead className="border-b bg-zinc-50 text-xs text-zinc-600 dark:bg-zinc-950/50 dark:text-zinc-400">
              <tr>
                <th className="w-10 text-center">
                  <input type="checkbox" aria-label="Pilih semua item Sampah" checked={allSelected}
                    ref={(input) => { if (input) input.indeterminate = selectedIds.size > 0 && !allSelected; }}
                    onChange={() => setSelectedIds(allSelected ? new Set() : new Set(items.map((it) => it.id)))}
                    className="size-4 align-middle accent-sky-600" />
                </th>
                <th className="py-3 pr-2 font-semibold">Nama</th>
                <th className="hidden w-[22%] px-2 md:table-cell font-semibold">Folder asal</th>
                <th className="hidden w-24 px-2 sm:table-cell font-semibold">Ukuran</th>
                <th className="hidden w-40 px-2 lg:table-cell font-semibold">Dihapus</th>
                <th className="w-24 px-3 text-right font-semibold sm:w-36">Tindakan</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-zinc-100 dark:divide-zinc-800">
              {items.map((it) => (
                <tr key={it.id} className={selectedIds.has(it.id) ? 'bg-sky-50 dark:bg-sky-950/40' : 'hover:bg-zinc-50 dark:hover:bg-zinc-800/40'}>
                  <td className="text-center">
                    <input type="checkbox" aria-label={`Pilih ${it.name}`} checked={selectedIds.has(it.id)} onChange={() => toggleSelect(it.id)}
                      className="size-4 align-middle accent-sky-600" />
                  </td>
                  <td className="py-3 pr-2">
                    <div className="flex items-center gap-2.5">
                      <span className="hidden shrink-0 sm:block"><FileTypeBadge type={it.type} mimeType={it.mimeType} extension={it.extension} /></span>
                      <div className="min-w-0">
                        <div className="truncate font-medium" title={it.name}>{it.name}</div>
                        <div className="truncate text-xs text-zinc-500 dark:text-zinc-400 md:hidden" title={originalFolder(it)}>{originalFolder(it)}</div>
                      </div>
                    </div>
                  </td>
                  <td className="hidden truncate px-2 text-xs text-zinc-500 dark:text-zinc-400 md:table-cell" title={originalFolder(it)}>{originalFolder(it)}</td>
                  <td className="hidden px-2 text-xs sm:table-cell">{formatBytes(it.sizeBytes)}</td>
                  <td className="hidden px-2 text-xs lg:table-cell">{formatDateTime(it.trashedAt)}</td>
                  <td className="pr-2 text-right">
                    <div className="inline-flex gap-1">
                      <button type="button" aria-label={`Pulihkan ${it.name}`} title="Pulihkan" onClick={() => setPending({ kind: 'restore', items: [it] })}
                        className="inline-flex h-9 min-w-9 items-center justify-center gap-1 rounded-md px-2 text-sky-700 hover:bg-sky-50 dark:text-sky-300 dark:hover:bg-sky-950">
                        <RotateCcw className="size-4" /><span className="hidden text-xs sm:inline">Pulihkan</span>
                      </button>
                      <button type="button" aria-label={`Hapus permanen ${it.name}`} title="Hapus permanen" onClick={() => setPending({ kind: 'delete', items: [it] })}
                        className="inline-grid size-9 place-items-center rounded-md text-rose-700 hover:bg-rose-50 dark:text-rose-300 dark:hover:bg-rose-950">
                        <Trash2 className="size-4" />
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {pending && (
        <ConfirmDialog
          title={restoring ? 'Pulihkan ke Drive?' : pending.kind === 'empty' ? 'Kosongkan Sampah?' : 'Hapus permanen?'}
          description={restoring
            ? <>{target} akan dikembalikan ke {single ? originalFolder(single) : 'folder asal masing-masing'}.{(!single || single.origParentId) && ' Jika folder asal sudah tidak tersedia, item akan muncul di Drive Saya.'}</>
            : <>{target}{single && ` dari ${originalFolder(single)}`} akan dihapus permanen{pending.items.some((it) => it.type === 'FOLDER') ? ', termasuk isi folder' : ''}. Setelah dihapus, item tidak dapat dipulihkan.</>}
          confirmLabel={restoring ? 'Pulihkan' : 'Hapus permanen'}
          danger={!restoring}
          busy={busy}
          onCancel={() => { if (!inFlight.current) setPending(null); }}
          onConfirm={() => void confirmAction()}
        />
      )}
    </div>
  );
}
