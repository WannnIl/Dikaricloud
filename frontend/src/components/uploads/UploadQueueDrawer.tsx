import {
  AlertCircle,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Pause,
  Play,
  RotateCcw,
  Trash2,
  UploadCloud,
  X,
} from 'lucide-react';
import { useUploads } from '../../contexts/UploadContext';
import { formatBytes, formatSpeed } from '../../utils/format';

export function UploadQueueDrawer() {
  const { tasks, isMinimized, setIsMinimized, pauseTask, resumeTask, cancelTask, clearFinished } = useUploads();

  if (tasks.length === 0) return null;

  const activeCount = tasks.filter((t) => t.status === 'uploading' || t.status === 'queued').length;
  const completedCount = tasks.filter((t) => t.status === 'completed').length;
  const totalBytes = tasks.reduce((acc, t) => acc + t.file.size, 0);
  const uploadedBytes = tasks.reduce((acc, t) => acc + t.uploadedBytes, 0);
  const overallPct = totalBytes > 0 ? Math.min(100, Math.round((uploadedBytes / totalBytes) * 100)) : 100;

  return (
    <aside
      aria-label="Manajer antrean upload"
      className="fixed bottom-4 right-4 z-40 w-[calc(100vw-2rem)] max-w-md rounded-xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 shadow-xl overflow-hidden"
    >
      <div className="flex items-center justify-between gap-2 px-4 py-3 bg-zinc-900 dark:bg-zinc-950 text-white">
        <div className="flex items-center gap-2.5 min-w-0">
          <UploadCloud className="w-4 h-4 text-sky-400 shrink-0" />
          <div className="truncate text-sm font-medium">
            {activeCount > 0
              ? `Mengunggah ${activeCount} file (${overallPct}%)`
              : `${completedCount}/${tasks.length} unggahan selesai`}
          </div>
        </div>
        <div className="flex items-center gap-1">
          {completedCount > 0 && activeCount === 0 && (
            <button
              type="button"
              onClick={clearFinished}
              title="Bersihkan daftar selesai"
              className="text-xs px-2 py-1 rounded text-zinc-300 hover:text-white hover:bg-zinc-800"
            >
              Bersihkan
            </button>
          )}
          <button
            type="button"
            onClick={() => setIsMinimized(!isMinimized)}
            aria-label={isMinimized ? 'Perluas panel upload' : 'Kecilkan panel upload'}
            className="p-1 rounded text-zinc-300 hover:text-white hover:bg-zinc-800"
          >
            {isMinimized ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
          </button>
        </div>
      </div>

      {activeCount > 0 && (
        <div className="h-1 w-full bg-zinc-200 dark:bg-zinc-800">
          <div className="h-full bg-sky-600 transition-all duration-200" style={{ width: `${overallPct}%` }} />
        </div>
      )}

      {!isMinimized && (
        <ul className="max-h-72 overflow-y-auto divide-y divide-zinc-100 dark:divide-zinc-800/80">
          {tasks.map((t) => {
            const pct = t.file.size > 0 ? Math.min(100, Math.round((t.uploadedBytes / t.file.size) * 100)) : 100;
            return (
              <li key={t.id} className="px-4 py-3 text-xs space-y-1.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-medium text-zinc-900 dark:text-zinc-100 truncate" title={t.relativePath || t.fileName}>
                    {t.relativePath || t.fileName}
                  </span>
                  <div className="flex items-center gap-1 shrink-0">
                    {t.status === 'uploading' && (
                      <button
                        type="button"
                        onClick={() => pauseTask(t.id)}
                        aria-label="Jeda upload"
                        title="Jeda (Pause)"
                        className="p-1 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-600 dark:text-zinc-300"
                      >
                        <Pause className="w-3.5 h-3.5" />
                      </button>
                    )}
                    {t.status === 'paused' && (
                      <button
                        type="button"
                        onClick={() => resumeTask(t.id)}
                        aria-label="Lanjutkan upload"
                        title="Lanjutkan (Resume)"
                        className="p-1 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-sky-600 dark:text-sky-400"
                      >
                        <Play className="w-3.5 h-3.5" />
                      </button>
                    )}
                    {t.status === 'error' && (
                      <button
                        type="button"
                        onClick={() => resumeTask(t.id)}
                        aria-label="Coba ulang upload"
                        title="Coba Ulang (Resume)"
                        className="p-1 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-amber-600 dark:text-amber-400"
                      >
                        <RotateCcw className="w-3.5 h-3.5" />
                      </button>
                    )}
                    {t.status !== 'completed' ? (
                      <button
                        type="button"
                        onClick={() => void cancelTask(t.id)}
                        aria-label="Batalkan upload"
                        title="Batalkan"
                        className="p-1 rounded hover:bg-rose-50 dark:hover:bg-rose-950/50 text-zinc-400 hover:text-rose-600"
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    ) : (
                      <button
                        type="button"
                        onClick={() => void cancelTask(t.id)}
                        aria-label="Hapus dari daftar"
                        className="p-1 rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-400"
                      >
                        <X className="w-3.5 h-3.5" />
                      </button>
                    )}
                  </div>
                </div>

                <div className="h-1.5 w-full rounded-full bg-zinc-100 dark:bg-zinc-800 overflow-hidden">
                  <div
                    className={`h-full transition-all duration-150 ${
                      t.status === 'completed'
                        ? 'bg-emerald-500'
                        : t.status === 'error'
                        ? 'bg-rose-500'
                        : t.status === 'paused'
                        ? 'bg-amber-500'
                        : 'bg-sky-600'
                    }`}
                    style={{ width: `${pct}%` }}
                  />
                </div>

                <div className="flex items-center justify-between text-[11px] text-zinc-500 dark:text-zinc-400">
                  <span>
                    {formatBytes(t.uploadedBytes)} / {formatBytes(t.file.size)} ({pct}%)
                  </span>
                  <span className="flex items-center gap-1">
                    {t.status === 'uploading' && formatSpeed(t.speedBps)}
                    {t.status === 'queued' && 'Dalam antrean...'}
                    {t.status === 'paused' && 'Dijeda'}
                    {t.status === 'completed' && (
                      <span className="inline-flex items-center gap-1 text-emerald-600 dark:text-emerald-400 font-medium">
                        <CheckCircle2 className="w-3 h-3" /> Selesai
                      </span>
                    )}
                    {t.status === 'error' && (
                      <span className="inline-flex items-center gap-1 text-rose-600 dark:text-rose-400 truncate max-w-44">
                        <AlertCircle className="w-3 h-3 shrink-0" /> {t.errorMessage || 'Gagal'}
                      </span>
                    )}
                  </span>
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </aside>
  );
}
