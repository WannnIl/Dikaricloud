import { useRef, useState } from 'react';
import {
  AlertCircle,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Folder,
  File,
  Pause,
  Play,
  RotateCcw,
  Trash2,
  UploadCloud,
  X,
} from 'lucide-react';
import { useUploads } from '../../contexts/UploadContext';
import { ConfirmDialog } from '../ConfirmDialog';
import { formatBytes, formatSpeed } from '../../utils/format';

export function UploadQueueDrawer() {
  const { tasks, isMinimized, setIsMinimized, pauseTask, resumeTask, cancelTask, clearFinished } = useUploads();
  const [cancelId, setCancelId] = useState<string | null>(null);
  const toggleRef = useRef<HTMLButtonElement>(null);

  if (tasks.length === 0) return null;

  const active = tasks.filter((t) => t.status === 'uploading' || t.status === 'queued');
  const activeCount = active.length;
  const completedCount = tasks.filter((t) => t.status === 'completed').length;
  const failedCount = tasks.filter((t) => t.status === 'error').length;
  const pausedCount = tasks.filter((t) => t.status === 'paused').length;
  const attention = [failedCount > 0 && `${failedCount} gagal`, pausedCount > 0 && `${pausedCount} dijeda`].filter(Boolean).join(' · ');
  const cancelTarget = tasks.find((task) => task.id === cancelId && task.status !== 'completed');
  const totalBytes = active.reduce((acc, t) => acc + t.totalBytes, 0);
  const uploadedBytes = active.reduce((acc, t) => acc + t.uploadedBytes, 0);
  const totalItems = active.reduce((acc, t) => acc + t.itemCount, 0);
  const committedItems = active.reduce((acc, t) => acc + t.committedItems, 0);
  const overallPct = Math.min(99, Math.floor(100 * (totalBytes ? uploadedBytes / totalBytes : committedItems / (totalItems || 1))));
  const activeName = activeCount === 1
    ? (active[0].isFolder ? 'folder ' : '') + active[0].name
    : activeCount + ' unggahan';

  return (
    <aside
      aria-label="Antrean unggahan"
      className="fixed bottom-2 right-2 z-40 flex max-h-[calc(100dvh-4.5rem)] w-[calc(100%-1rem)] max-w-md flex-col rounded-xl border border-[var(--rule)] bg-[var(--surface)] shadow-xl overflow-hidden sm:bottom-4 sm:right-4"
    >
      <div className="flex shrink-0 items-center justify-between gap-2 px-3 py-2 bg-zinc-900 dark:bg-zinc-800 text-white">
        <div className="flex items-center gap-2.5 min-w-0">
          <UploadCloud className="w-5 h-5 text-zinc-100 shrink-0" />
          <div className="min-w-0 text-sm font-medium">
            <p className="truncate">
            {activeCount > 0
              ? `Mengunggah ${activeName} (${overallPct}%)`
              : completedCount === tasks.length ? `${completedCount} unggahan selesai` : 'Antrean unggahan'}
            </p>
            {attention && <p role="status" className="text-xs text-amber-300">{attention}</p>}
          </div>
        </div>
        <div className="flex items-center gap-1">
          {completedCount > 0 && activeCount === 0 && (
            <button
              type="button"
              onClick={clearFinished}
              aria-label="Bersihkan unggahan yang selesai dari daftar"
              title="Bersihkan unggahan yang selesai dari daftar"
              className="text-xs px-2 py-1 rounded text-zinc-200 hover:text-white hover:bg-zinc-700"
            >
              Bersihkan
            </button>
          )}
          <button
            type="button"
            ref={toggleRef}
            onClick={() => setIsMinimized(!isMinimized)}
            aria-expanded={!isMinimized}
            aria-controls={isMinimized ? undefined : 'upload-queue-list'}
            aria-label={isMinimized ? 'Buka daftar unggahan' : 'Kecilkan daftar unggahan'}
            className="grid size-10 place-items-center rounded text-zinc-200 hover:text-white hover:bg-zinc-700"
          >
            {isMinimized ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
          </button>
        </div>
      </div>

      {activeCount > 0 && (
        <div className="h-1 w-full shrink-0 bg-zinc-200 dark:bg-zinc-800">
          <div className="h-full bg-[var(--accent)] transition-all duration-200" style={{ width: `${overallPct}%` }} />
        </div>
      )}

      {!isMinimized && (
        <ul id="upload-queue-list" className="min-h-0 max-h-72 overflow-y-auto overscroll-contain divide-y divide-zinc-100 dark:divide-zinc-800/80">
          {tasks.map((t) => {
            const fraction = t.totalBytes ? t.uploadedBytes / t.totalBytes : t.committedItems / t.itemCount;
            const ItemIcon = t.isFolder ? Folder : File;
            const pct = t.status === 'completed' ? 100 : Math.min(99, Math.floor(fraction * 100));
            return (
              <li key={t.id} className="px-4 py-3 text-sm space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <span className="flex min-w-0 items-center gap-2 font-medium text-zinc-900 dark:text-zinc-100" title={t.name}>
                    <ItemIcon aria-hidden="true" className="size-4 shrink-0 text-zinc-600 dark:text-zinc-300" />
                    <span className="truncate">{t.name}</span>
                  </span>
                  <div className="flex items-center gap-1 shrink-0">
                    {t.status === 'uploading' && (
                      <button
                        type="button"
                        onClick={() => pauseTask(t.id)}
                        aria-label={`Jeda unggahan ${t.name}`}
                        title="Jeda unggahan"
                        className="grid size-10 place-items-center rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-600 dark:text-zinc-300"
                      >
                        <Pause className="w-3.5 h-3.5" />
                      </button>
                    )}
                    {t.status === 'paused' && (
                      <button
                        type="button"
                        onClick={() => resumeTask(t.id)}
                        aria-label={`Lanjutkan unggahan ${t.name}`}
                        title="Lanjutkan unggahan"
                        className="inline-flex h-10 items-center gap-1 rounded border px-2 text-xs hover:bg-zinc-100 dark:hover:bg-zinc-800 text-[var(--accent-text)]"
                      >
                        <Play className="w-3.5 h-3.5" /> <span>Lanjut</span>
                      </button>
                    )}
                    {t.status === 'error' && (
                      <button
                        type="button"
                        onClick={() => resumeTask(t.id)}
                        aria-label={`Coba lagi unggahan ${t.name}`}
                        title="Coba lagi"
                        className="inline-flex h-10 items-center gap-1 rounded border px-2 text-xs hover:bg-zinc-100 dark:hover:bg-zinc-800 text-amber-700 dark:text-amber-400"
                      >
                        <RotateCcw className="w-3.5 h-3.5" /> <span>Ulangi</span>
                      </button>
                    )}
                    {t.status !== 'completed' ? (
                      <button
                        type="button"
                        onClick={() => setCancelId(t.id)}
                        aria-label={`Batalkan unggahan ${t.name}`}
                        title="Batalkan unggahan"
                        className="grid size-10 place-items-center rounded hover:bg-rose-50 dark:hover:bg-rose-950/50 text-[var(--muted)] hover:text-rose-600"
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    ) : (
                      <button
                        type="button"
                        onClick={() => void cancelTask(t.id)}
                        aria-label={`Hapus ${t.name} dari daftar unggahan`}
                        title="Hapus dari daftar"
                        className="grid size-10 place-items-center rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-[var(--muted)]"
                      >
                        <X className="w-3.5 h-3.5" />
                      </button>
                    )}
                  </div>
                </div>

                <div role="progressbar" aria-label={`Progres unggahan ${t.name}`} aria-valuenow={pct}
                  aria-valuemin={0} aria-valuemax={100} className="h-1 w-full rounded-full bg-zinc-100 dark:bg-zinc-800 overflow-hidden">
                  <div
                    className={`h-full transition-all duration-150 ${
                      t.status === 'completed'
                        ? 'bg-emerald-500'
                        : t.status === 'error'
                        ? 'bg-rose-500'
                        : t.status === 'paused'
                        ? 'bg-amber-500'
                        : 'bg-[var(--accent)]'
                    }`}
                    style={{ width: `${pct}%` }}
                  />
                </div>

                <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1 text-xs tabular-nums text-zinc-600 dark:text-zinc-300">
                  <span>
                    {t.isFolder && (t.fileCount ? `${t.completedFiles}/${t.fileCount} file · ` : 'Folder kosong · ')}
                    {formatBytes(t.uploadedBytes)} / {formatBytes(t.totalBytes)} ({pct}%)
                  </span>
                  <span className="flex items-center gap-1">
                    {t.status === 'uploading' && (t.speedBps > 0 ? formatSpeed(t.speedBps) : 'Mengunggah')}
                    {t.status === 'queued' && 'Menunggu'}
                    {t.status === 'paused' && 'Dijeda'}
                    {t.status === 'completed' && (
                      <span className="inline-flex items-center gap-1 text-emerald-600 dark:text-emerald-400 font-medium">
                        <CheckCircle2 className="w-3 h-3" /> Selesai
                      </span>
                    )}
                    {t.status === 'error' && (
                      <span className="inline-flex items-start gap-1 break-words text-rose-600 dark:text-rose-400">
                        <AlertCircle className="mt-0.5 w-3 h-3 shrink-0" /> <span className="min-w-0 break-all">{t.errorMessage || 'Unggahan gagal'}</span>
                      </span>
                    )}
                  </span>
                </div>
              </li>
            );
          })}
        </ul>
      )}
      {cancelTarget && (
        <ConfirmDialog
          danger
          title="Batalkan unggahan?"
          description={<>Unggahan {cancelTarget.isFolder ? 'folder' : 'file'} <strong>“{cancelTarget.name}”</strong> akan dihentikan.
            {cancelTarget.isFolder && ' File yang sudah selesai diunggah tetap tersedia di Drive.'}</>}
          confirmLabel="Hentikan unggahan"
          onCancel={() => setCancelId(null)}
          onConfirm={() => {
            cancelTask(cancelTarget.id);
            setCancelId(null);
            requestAnimationFrame(() => toggleRef.current?.focus());
          }}
        />
      )}
    </aside>
  );
}
