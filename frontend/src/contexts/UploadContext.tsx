import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { uploadsApi } from '../api/client';
import { translate } from '../language.ts';
import type { QueuedFileEntry } from '../utils/dropzone';
import { transferUpload } from '../utils/transferUpload';
import { planUploads, type UploadUnit } from '../utils/uploadPlan';
import { useAuth } from './AuthContext';
import { useToast } from './ToastContext';

type UploadStatus = 'queued' | 'uploading' | 'paused' | 'completed' | 'error';

interface UploadTaskItem {
  id: string;
  name: string;
  isFolder: boolean;
  fileCount: number;
  completedFiles: number;
  failedFiles: number;
  itemCount: number;
  committedItems: number;
  totalBytes: number;
  uploadedBytes: number;
  speedBps: number;
  status: UploadStatus;
  error?: Error | 'unknown';
}

interface FolderFile {
  id: string;
  path: string;
}

interface UploadFileDetail extends FolderFile {
  status: 'completed' | 'error' | 'uploading' | 'pending';
}

interface Job {
  item: UploadTaskItem;
  parentId: string | null;
  pending: UploadUnit[];
  folderFiles: FolderFile[];
  completedFileIds: Set<string>;
  failedFileIds: Set<string>;
  active: Map<UploadUnit, AbortController>;
  notifiedItems: number;
  sampleTime: number;
  sampleBytes: number;
}

interface UploadActions {
  enqueueFiles(entries: QueuedFileEntry[], parentId: string | null): void;
  onUploadCompleteSubscribe(cb: () => void): () => void;
}

interface UploadQueue {
  tasks: UploadTaskItem[];
  isMinimized: boolean;
  setIsMinimized(v: boolean): void;
  pauseTask(id: string): void;
  resumeTask(id: string): void;
  cancelTask(id: string): void;
  clearFinished(): void;
  getFolderFiles(id: string, offset: number, limit: number): UploadFileDetail[];
}

const ActionsContext = createContext<UploadActions | null>(null);
const QueueContext = createContext<UploadQueue | null>(null);
const MAX_ACTIVE_TRANSFERS = 2;

function cancelSession(unit: UploadUnit) {
  if (unit.kind === 'chunked' && unit.sessionId) {
    void uploadsApi.cancel(unit.sessionId).catch(() => {});
  }
}

export function UploadProvider({ children }: { children: ReactNode }) {
  const { chunkSizeBytes, refreshUser } = useAuth();
  const { showToast } = useToast();
  const [tasks, setTasks] = useState<UploadTaskItem[]>([]);
  const [isMinimized, setIsMinimized] = useState(false);
  const jobs = useRef(new Map<string, Job>()).current;
  const active = useRef(0);
  const listeners = useRef(new Set<() => void>()).current;
  const refreshTimer = useRef<number | undefined>(undefined);
  const mounted = useRef(true);

  const publish = useCallback(() => {
    if (mounted.current) setTasks(Array.from(jobs.values(), (job) => ({ ...job.item })));
  }, [jobs]);

  const notifyDrive = useCallback(() => {
    if (!mounted.current || refreshTimer.current !== undefined) return;
    refreshTimer.current = window.setTimeout(() => {
      refreshTimer.current = undefined;
      void refreshUser();
      listeners.forEach((cb) => cb());
    }, 200);
  }, [refreshUser, listeners]);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      window.clearTimeout(refreshTimer.current);
      for (const job of jobs.values()) {
        job.active.forEach((ctrl) => ctrl.abort());
        job.pending.forEach(cancelSession);
      }
      jobs.clear();
    };
  }, [jobs]);

  const runUnit = useCallback(async (job: Job, unit: UploadUnit) => {
    const controller = new AbortController();
    job.active.set(unit, controller);
    active.current++;
    const item = job.item;
    item.status = 'uploading';
    try {
      await transferUpload(unit, {
        parentId: job.parentId,
        chunkSize: chunkSizeBytes,
        signal: controller.signal,
        progress: (deltaBytes) => {
          item.uploadedBytes += deltaBytes;
          const now = performance.now();
          if (now - job.sampleTime >= 250 && jobs.has(item.id) && item.status === 'uploading') {
            item.speedBps = Math.max(0, (item.uploadedBytes - job.sampleBytes) * 1000 / (now - job.sampleTime));
            job.sampleTime = now;
            job.sampleBytes = item.uploadedBytes;
            publish();
          }
        },
        committed: (entry) => {
          item.committedItems++;
          if (!entry.directory) {
            item.completedFiles++;
            if (item.isFolder) {
              job.completedFileIds.add(entry.id);
              job.failedFileIds.delete(entry.id);
              item.failedFiles = job.failedFileIds.size;
            }
          }
        },
      });
    } catch (error) {
      if (jobs.has(item.id)) {
        job.pending.push(unit);
        if (!controller.signal.aborted) {
          const message = error instanceof Error ? error.message : translate('Gagal mengunggah', 'Upload failed');
          if (!item.error) showToast('error', item.name + ' — ' + message);
          item.error = error instanceof Error ? error : 'unknown';
          item.status = 'error';
          if (item.isFolder) {
            for (const entry of unit.kind === 'batch' ? unit.entries : [unit.entry]) {
              if (!entry.directory && !job.completedFileIds.has(entry.id)) job.failedFileIds.add(entry.id);
            }
            item.failedFiles = job.failedFileIds.size;
          }
        }
      }
    } finally {
      job.active.delete(unit);
      active.current--;
      if (!jobs.has(item.id)) {
        // An init already in flight at cancellation can still return a session id.
        cancelSession(unit);
        if (mounted.current) notifyDrive();
      } else {
        if (!job.pending.length && !job.active.size) {
          if (item.status === 'uploading') {
            showToast('success', translate(`"${item.name}" berhasil diunggah`, `"${item.name}" uploaded successfully`));
          }
          item.status = 'completed';
          item.speedBps = 0;
        }
        const settled = !job.active.size && item.status !== 'uploading';
        if ((settled || job.notifiedItems === 0) && item.committedItems > job.notifiedItems) {
          job.notifiedItems = item.committedItems;
          notifyDrive();
        }
      }
      publish();
    }
  }, [jobs, chunkSizeBytes, publish, notifyDrive, showToast]);

  useEffect(() => {
    let started = false;
    for (const job of jobs.values()) {
      if (job.item.status !== 'queued' && job.item.status !== 'uploading') continue;
      while (active.current < MAX_ACTIVE_TRANSFERS && job.pending.length) {
        const unit = job.pending.pop()!;
        void runUnit(job, unit);
        started = true;
      }
    }
    if (started) publish();
  }, [tasks, jobs, publish, runUnit]);

  const enqueueFiles = useCallback((entries: QueuedFileEntry[], parentId: string | null) => {
    if (!entries.length) return;
    // getRandomValues also works on local HTTP installations.
    const selectionId = Array.from(crypto.getRandomValues(new Uint32Array(4)), (n) => n.toString(16).padStart(8, '0')).join('');
    const groups = planUploads(entries, selectionId);
    groups.forEach((group, index) => {
      const { units, ...summary } = group;
      const id = selectionId + '-' + index;
      jobs.set(id, {
        item: { ...summary, id, status: 'queued', uploadedBytes: 0, speedBps: 0, completedFiles: 0, failedFiles: 0, committedItems: 0 },
        folderFiles: group.isFolder ? units.flatMap(unit => (unit.kind === 'batch' ? unit.entries : [unit.entry])
          .filter(entry => !entry.directory)
          .map(entry => ({ id: entry.id, path: entry.relativePath || entry.file.name }))) : [],
        completedFileIds: new Set(),
        failedFileIds: new Set(),
        parentId, pending: units.reverse(), active: new Map(), notifiedItems: 0, sampleTime: performance.now(), sampleBytes: 0,
      });
    });
    setIsMinimized(false);
    publish();
  }, [jobs, publish]);

  const onUploadCompleteSubscribe = useCallback((cb: () => void) => {
    listeners.add(cb);
    return () => { listeners.delete(cb); };
  }, [listeners]);
  const actions = useMemo(() => ({ enqueueFiles, onUploadCompleteSubscribe }), [enqueueFiles, onUploadCompleteSubscribe]);

  const pauseTask = (id: string) => {
    const job = jobs.get(id);
    if (!job) return;
    job.item.status = 'paused';
    job.item.speedBps = 0;
    job.active.forEach((ctrl) => ctrl.abort());
    publish();
  };

  const resumeTask = (id: string) => {
    const job = jobs.get(id);
    if (!job) return;
    job.item.status = 'queued';
    job.item.error = undefined;
    job.sampleTime = performance.now();
    job.sampleBytes = job.item.uploadedBytes;
    publish();
  };

  const cancelTask = (id: string) => {
    const job = jobs.get(id);
    if (!job) return;
    jobs.delete(id);
    job.active.forEach((ctrl) => ctrl.abort());
    job.pending.forEach(cancelSession);
    if (job.item.committedItems > job.notifiedItems) notifyDrive();
    publish();
  };

  const getFolderFiles: UploadQueue['getFolderFiles'] = (id, offset, limit) => {
    const job = jobs.get(id);
    if (!job) return [];
    const activeIds = new Set<string>();
    for (const unit of job.active.keys()) {
      for (const entry of unit.kind === 'batch' ? unit.entries : [unit.entry]) activeIds.add(entry.id);
    }
    return job.folderFiles.slice(offset, offset + limit).map(file => ({
      ...file,
      status: job.completedFileIds.has(file.id) ? 'completed' : activeIds.has(file.id) ? 'uploading'
        : job.failedFileIds.has(file.id) ? 'error' : 'pending',
    }));
  };

  const clearFinished = () => {
    for (const [id, job] of jobs) if (job.item.status === 'completed') jobs.delete(id);
    publish();
  };

  return (
    <ActionsContext.Provider value={actions}>
      <QueueContext.Provider value={{ tasks, isMinimized, setIsMinimized, pauseTask, resumeTask, cancelTask, clearFinished, getFolderFiles }}>
        {children}
      </QueueContext.Provider>
    </ActionsContext.Provider>
  );
}

export function useUploadActions() {
  const ctx = useContext(ActionsContext);
  if (!ctx) throw new Error('Missing UploadProvider');
  return ctx;
}

export function useUploads() {
  const ctx = useContext(QueueContext);
  if (!ctx) throw new Error('Missing UploadProvider');
  return ctx;
}
