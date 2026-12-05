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
import { useLanguage } from '../../i18n';
import { ConfirmDialog } from '../ConfirmDialog';
import { formatBytes, formatSpeed } from '../../utils/format';

const FOLDER_PAGE_SIZE = 20;

export function UploadQueueDrawer() {
  const { t: translate } = useLanguage();
  const { tasks, isMinimized, setIsMinimized, pauseTask, resumeTask, cancelTask, clearFinished, getFolderFiles } = useUploads();
  const [cancelId, setCancelId] = useState<string | null>(null);
  const [detail, setDetail] = useState<{ id: string; page: number } | null>(null);
  const toggleRef = useRef<HTMLButtonElement>(null);

  if (tasks.length === 0) return null;

  const active = tasks.filter((t) => t.status === 'uploading' || t.status === 'queued');
  const activeCount = active.length;
  const completedCount = tasks.filter((t) => t.status === 'completed').length;
  const failedCount = tasks.filter((t) => t.status === 'error').length;
  const pausedCount = tasks.filter((t) => t.status === 'paused').length;
  const attention = [failedCount > 0 && translate(`${failedCount} gagal`, `${failedCount} failed`), pausedCount > 0 && translate(`${pausedCount} dijeda`, `${pausedCount} paused`)].filter(Boolean).join(' · ');
  const cancelTarget = tasks.find((task) => task.id === cancelId && task.status !== 'completed');
  const totalBytes = active.reduce((acc, t) => acc + t.totalBytes, 0);
  const uploadedBytes = active.reduce((acc, t) => acc + t.uploadedBytes, 0);
  const totalItems = active.reduce((acc, t) => acc + t.itemCount, 0);
  const committedItems = active.reduce((acc, t) => acc + t.committedItems, 0);
  const overallPct = Math.min(99, Math.floor(100 * (totalBytes ? uploadedBytes / totalBytes : committedItems / (totalItems || 1))));
  const activeName = activeCount === 1
    ? (active[0].isFolder ? 'folder ' : '') + active[0].name
    : translate(`${activeCount} unggahan`, `${activeCount} uploads`);

  return (
    <aside
      aria-label={translate('Antrean unggahan', 'Upload queue')}
      className="fixed bottom-2 right-2 z-40 flex max-h-[calc(100dvh-4.5rem)] w-[calc(100%-1rem)] max-w-md flex-col rounded-xl border border-[var(--rule)] bg-[var(--surface)] shadow-xl overflow-hidden sm:bottom-4 sm:right-4"
    >
      <div className="flex shrink-0 items-center justify-between gap-2 px-3 py-2 border-b border-[var(--rule)] bg-[var(--paper)] text-[var(--ink)]">
        <div className="flex items-center gap-2.5 min-w-0">
          <UploadCloud className="w-5 h-5 text-[var(--accent-text)] shrink-0" />
          <div className="min-w-0 text-sm font-medium">
            <p className="truncate">
            {activeCount > 0
              ? translate(`Mengunggah ${activeName} (${overallPct}%)`, `Uploading ${activeName} (${overallPct}%)`)
              : completedCount === tasks.length ? translate(`${completedCount} unggahan selesai`, `${completedCount} completed`) : translate('Antrean unggahan', 'Upload queue')}
            </p>
            {attention && <p role="status" className="text-xs text-[var(--warning)]">{attention}</p>}
          </div>
        </div>
        <div className="flex items-center gap-1">
          {completedCount > 0 && activeCount === 0 && (
            <button
              type="button"
              onClick={clearFinished}
              aria-label={translate('Bersihkan unggahan yang selesai dari daftar', 'Clear completed uploads')}
              title={translate('Bersihkan unggahan yang selesai dari daftar', 'Clear completed uploads')}
              className="text-xs px-2 py-1 rounded text-[var(--text-secondary)] hover:text-[var(--ink)] hover:bg-[var(--bg-hover)]"
            >
              {translate('Bersihkan', 'Clear')}
            </button>
          )}
          <button
            type="button"
            ref={toggleRef}
            onClick={() => setIsMinimized(!isMinimized)}
            aria-expanded={!isMinimized}
            aria-controls={isMinimized ? undefined : 'upload-queue-list'}
            aria-label={isMinimized ? translate('Buka daftar unggahan', 'Expand upload queue') : translate('Kecilkan daftar unggahan', 'Collapse upload queue')}
            className="grid size-11 place-items-center rounded-lg text-[var(--text-secondary)] hover:text-[var(--ink)] hover:bg-[var(--bg-hover)]"
          >
            {isMinimized ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
          </button>
        </div>
      </div>

      {activeCount > 0 && (
        <div className="h-1 w-full shrink-0 bg-zinc-200 dark:bg-zinc-800">
          <div className="h-full bg-[var(--accent)] transition-all duration-200 motion-reduce:transition-none" style={{ width: `${overallPct}%` }} />
        </div>
      )}

      {!isMinimized && (
        <ul id="upload-queue-list" className="min-h-0 max-h-[min(25rem,65dvh)] overflow-y-auto overscroll-contain divide-y divide-zinc-100 dark:divide-zinc-800/80">
          {tasks.map((t) => {
            const fraction = t.totalBytes ? t.uploadedBytes / t.totalBytes : t.committedItems / t.itemCount;
            const ItemIcon = t.isFolder ? Folder : File;
            const pct = t.status === 'completed' ? 100 : Math.min(99, Math.floor(fraction * 100));
            const page = detail?.id === t.id ? detail.page : null;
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
                        aria-label={translate(`Jeda unggahan ${t.name}`, `Pause upload for ${t.name}`)}
                        title={translate('Jeda unggahan', 'Pause upload')}
                        className="grid size-10 place-items-center rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-zinc-600 dark:text-zinc-300"
                      >
                        <Pause className="w-3.5 h-3.5" />
                      </button>
                    )}
                    {t.status === 'paused' && (
                      <button
                        type="button"
                        onClick={() => resumeTask(t.id)}
                        aria-label={translate(`Lanjutkan unggahan ${t.name}`, `Resume upload for ${t.name}`)}
                        title={translate('Lanjutkan unggahan', 'Resume upload')}
                        className="inline-flex h-10 items-center gap-1 rounded border px-2 text-xs hover:bg-zinc-100 dark:hover:bg-zinc-800 text-[var(--accent-text)]"
                      >
                        <Play className="w-3.5 h-3.5" /> <span>{translate('Lanjut', 'Resume')}</span>
                      </button>
                    )}
                    {t.status === 'error' && (
                      <button
                        type="button"
                        onClick={() => resumeTask(t.id)}
                        aria-label={translate(`Coba lagi unggahan ${t.name}`, `Retry upload for ${t.name}`)}
                        title={translate('Coba lagi', 'Retry')}
                        className="inline-flex h-10 items-center gap-1 rounded border px-2 text-xs hover:bg-zinc-100 dark:hover:bg-zinc-800 text-amber-700 dark:text-amber-400"
                      >
                        <RotateCcw className="w-3.5 h-3.5" /> <span>{translate('Coba lagi', 'Retry')}</span>
                      </button>
                    )}
                    {t.status !== 'completed' ? (
                      <button
                        type="button"
                        onClick={() => setCancelId(t.id)}
                        aria-label={translate(`Batalkan unggahan ${t.name}`, `Cancel upload for ${t.name}`)}
                        title={translate('Batalkan unggahan', 'Cancel upload')}
                        className="grid size-10 place-items-center rounded hover:bg-rose-50 dark:hover:bg-rose-950/50 text-[var(--muted)] hover:text-rose-600"
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    ) : (
                      <button
                        type="button"
                        onClick={() => void cancelTask(t.id)}
                        aria-label={translate(`Hapus ${t.name} dari daftar unggahan`, `Remove ${t.name} from the upload queue`)}
                        title={translate('Hapus dari daftar', 'Remove from queue')}
                        className="grid size-10 place-items-center rounded hover:bg-zinc-100 dark:hover:bg-zinc-800 text-[var(--muted)]"
                      >
                        <X className="w-3.5 h-3.5" />
                      </button>
                    )}
                  </div>
                </div>

                <div role="progressbar" aria-label={translate(`Progres unggahan ${t.name}`, `Upload progress for ${t.name}`)} aria-valuenow={pct}
                  aria-valuemin={0} aria-valuemax={100} className="h-1 w-full rounded-full bg-zinc-100 dark:bg-zinc-800 overflow-hidden">
                  <div
                    className={`h-full transition-all duration-150 motion-reduce:transition-none ${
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
                    {t.isFolder && (t.fileCount ? translate(`${t.completedFiles}/${t.fileCount} file · `, `${t.completedFiles}/${t.fileCount} files · `) : translate('Folder kosong · ', 'Empty folder · '))}
                    {t.failedFiles > 0 && <span className="text-[var(--danger)]">
                      {translate(t.failedFiles + ' gagal · ', t.failedFiles + ' failed · ')}
                    </span>}
                    {formatBytes(t.uploadedBytes)} / {formatBytes(t.totalBytes)} ({pct}%)
                  </span>
                  <span className="flex min-w-0 items-center gap-1">
                    {t.status === 'uploading' && (t.speedBps > 0 ? formatSpeed(t.speedBps) : translate('Mengunggah', 'Uploading'))}
                    {t.status === 'queued' && translate('Menunggu', 'Queued')}
                    {t.status === 'paused' && translate('Dijeda', 'Paused')}
                    {t.status === 'completed' && (
                      <span className="inline-flex items-center gap-1 text-emerald-600 dark:text-emerald-400 font-medium">
                        <CheckCircle2 className="w-3 h-3" /> {translate('Selesai', 'Complete')}
                      </span>
                    )}
                    {t.status === 'error' && (
                      <span className="inline-flex items-start gap-1 break-words text-rose-600 dark:text-rose-400">
                        <AlertCircle className="mt-0.5 w-3 h-3 shrink-0" /> <span className="min-w-0 break-all">{t.error instanceof Error ? t.error.message : translate('Unggahan gagal', 'Upload failed')}</span>
                      </span>
                    )}
                  </span>
                </div>
                {t.isFolder && t.fileCount > 0 && <>
                  <button type="button"
                    aria-expanded={page !== null} aria-controls={page !== null ? 'upload-files-' + t.id : undefined}
                    onClick={() => setDetail(page === null ? { id: t.id, page: 0 } : null)}
                    className="inline-flex min-h-11 items-center gap-1.5 rounded-md px-2 text-xs font-semibold text-[var(--accent-text)] hover:bg-[var(--accent-wash)]">
                    {page === null ? <ChevronDown aria-hidden className="size-4" /> : <ChevronUp aria-hidden className="size-4" />}
                    {page === null ? translate('Rincian file', 'File details') : translate('Tutup rincian', 'Hide details')}
                  </button>
                  {page !== null && <div id={'upload-files-' + t.id} className="rounded-lg border border-[var(--rule)] bg-[var(--paper)]">
                    <ul className="divide-y divide-[var(--rule)] text-xs">
                      {getFolderFiles(t.id, page * FOLDER_PAGE_SIZE, FOLDER_PAGE_SIZE).map(file => (
                        <li key={file.id} className="flex items-baseline justify-between gap-3 px-3 py-2">
                          <span className="min-w-0 [overflow-wrap:anywhere]">{file.path}</span>
                          <span className={file.status === 'error' ? 'shrink-0 text-[var(--danger)]' : 'shrink-0 text-[var(--text-secondary)]'}>
                            {file.status === 'completed' ? translate('Selesai', 'Complete') : file.status === 'uploading' ? translate('Mengunggah', 'Uploading')
                              : file.status === 'error' ? translate('Gagal', 'Failed') : translate('Menunggu', 'Pending')}
                          </span>
                        </li>
                      ))}
                    </ul>
                    {t.fileCount > FOLDER_PAGE_SIZE && <div className="flex flex-wrap items-center justify-between gap-1 border-t border-[var(--rule)] px-2 py-1 text-xs">
                      <button type="button" className="min-h-11 px-2 disabled:opacity-50" disabled={page === 0} onClick={() => setDetail({ id: t.id, page: page - 1 })}>
                        {translate('Sebelumnya', 'Previous')}
                      </button>
                      <span>{page * FOLDER_PAGE_SIZE + 1}–{Math.min(t.fileCount, (page + 1) * FOLDER_PAGE_SIZE)} / {t.fileCount}</span>
                      <button type="button" className="min-h-11 px-2 disabled:opacity-50" disabled={(page + 1) * FOLDER_PAGE_SIZE >= t.fileCount} onClick={() => setDetail({ id: t.id, page: page + 1 })}>
                        {translate('Berikutnya', 'Next')}
                      </button>
                    </div>}
                  </div>}
                </>}
              </li>
            );
          })}
        </ul>
      )}
      {cancelTarget && (
        <ConfirmDialog
          danger
          title={translate('Batalkan unggahan?', 'Cancel upload?')}
          description={<>
            {translate('Unggahan', 'The upload for')} {cancelTarget.isFolder ? 'folder' : 'file'} <strong>“{cancelTarget.name}”</strong>{' '}
            {translate('akan dihentikan.', 'will stop.')}
            {cancelTarget.isFolder && translate(' File yang sudah selesai diunggah tetap tersedia di Drive.', ' Files already uploaded will remain available in Drive.')}</>}
          confirmLabel={translate('Hentikan unggahan', 'Cancel upload')}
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
