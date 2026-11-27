import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { ApiRequestError, uploadsApi } from '../api/client';
import type { QueuedFileEntry } from '../utils/dropzone';
import { useAuth } from './AuthContext';
import { useToast } from './ToastContext';

export type UploadTaskStatus = 'queued' | 'uploading' | 'paused' | 'completed' | 'error' | 'cancelled';

export interface UploadTaskItem {
  id: string;
  file: File;
  fileName: string;
  relativePath: string;
  parentId: string | null;
  uploadId?: string;
  chunkSize: number;
  totalChunks: number;
  uploadedBytes: number;
  speedBps: number;
  status: UploadTaskStatus;
  errorMessage?: string;
}

interface UploadContextValue {
  tasks: UploadTaskItem[];
  isMinimized: boolean;
  setIsMinimized: (v: boolean) => void;
  enqueueFiles: (entries: QueuedFileEntry[], parentId: string | null) => void;
  pauseTask: (id: string) => void;
  resumeTask: (id: string) => void;
  cancelTask: (id: string) => Promise<void>;
  clearFinished: () => void;
  onUploadCompleteSubscribe: (cb: () => void) => () => void;
}

const UploadContext = createContext<UploadContextValue | null>(null);
const MAX_CONCURRENT_FILES = 2;
const MAX_PARALLEL_CHUNKS = 3;

async function computeBlobSHA256Hex(blob: Blob): Promise<string | undefined> {
  if (typeof crypto === 'undefined' || !crypto.subtle) return undefined;
  try {
    const buf = await blob.arrayBuffer();
    const digest = await crypto.subtle.digest('SHA-256', buf);
    return Array.from(new Uint8Array(digest))
      .map((b) => b.toString(16).padStart(2, '0'))
      .join('');
  } catch {
    return undefined;
  }
}

export function UploadProvider({ children }: { children: ReactNode }) {
  const { chunkSizeBytes, refreshUser } = useAuth();
  const { showToast } = useToast();

  const [tasks, setTasks] = useState<UploadTaskItem[]>([]);
  const [isMinimized, setIsMinimized] = useState(false);

  const tasksRef = useRef<UploadTaskItem[]>([]);
  tasksRef.current = tasks;

  const activeSetRef = useRef<Set<string>>(new Set());
  const abortMapRef = useRef<Map<string, AbortController>>(new Map());
  const listenersRef = useRef<Set<() => void>>(new Set());

  const notifyCompleted = useCallback(() => {
    refreshUser();
    listenersRef.current.forEach((cb) => cb());
  }, [refreshUser]);

  const onUploadCompleteSubscribe = useCallback((cb: () => void) => {
    listenersRef.current.add(cb);
    return () => {
      listenersRef.current.delete(cb);
    };
  }, []);

  const updateTask = useCallback((id: string, patch: Partial<UploadTaskItem>) => {
    setTasks((prev) => prev.map((t) => (t.id === id ? { ...t, ...patch } : t)));
  }, []);

  const runSingleTask = useCallback(
    async (taskId: string) => {
      const initial = tasksRef.current.find((t) => t.id === taskId);
      if (!initial || initial.status !== 'queued') {
        activeSetRef.current.delete(taskId);
        return;
      }

      const abortCtrl = new AbortController();
      abortMapRef.current.set(taskId, abortCtrl);
      updateTask(taskId, { status: 'uploading', errorMessage: undefined });

      try {
        const session = await uploadsApi.init({
          fileName: initial.fileName,
          relativePath: initial.relativePath || undefined,
          parentId: initial.parentId,
          totalSize: initial.file.size,
          mimeType: initial.file.type || 'application/octet-stream',
          chunkSize: chunkSizeBytes,
          resume: true,
        });

        const uploadedSet = new Set<number>(session.uploadedChunks || []);
        const cSize = session.chunkSize;
        const totalChunks = session.totalChunks;

        const calcBytesDone = (doneSet: Set<number>) => {
          if (totalChunks === 0) return initial.file.size;
          let sum = 0;
          doneSet.forEach((idx) => {
            if (idx === totalChunks - 1) {
              sum += initial.file.size - idx * cSize;
            } else {
              sum += cSize;
            }
          });
          return Math.min(initial.file.size, sum);
        };

        updateTask(taskId, {
          uploadId: session.uploadId,
          chunkSize: cSize,
          totalChunks,
          uploadedBytes: calcBytesDone(uploadedSet),
        });

        const pendingIndices: number[] = [];
        for (let idx = 0; idx < totalChunks; idx++) {
          if (!uploadedSet.has(idx)) pendingIndices.push(idx);
        }

        let cursor = 0;
        let lastProgressAt = 0;
        const workerCount = Math.min(MAX_PARALLEL_CHUNKS, Math.max(1, pendingIndices.length));

        const chunkWorker = async () => {
          while (true) {
            if (abortCtrl.signal.aborted) {
              throw new DOMException('Aborted', 'AbortError');
            }
            const pos = cursor++;
            if (pos >= pendingIndices.length) return;
            const idx = pendingIndices[pos];

            const start = idx * cSize;
            const end = Math.min(initial.file.size, start + cSize);
            const blob = initial.file.slice(start, end);
            const shaHex = await computeBlobSHA256Hex(blob);

            let attempt = 0;
            while (true) {
              if (abortCtrl.signal.aborted) {
                throw new DOMException('Aborted', 'AbortError');
              }
              const t0 = performance.now();
              try {
                await uploadsApi.uploadChunk(session.uploadId, idx, blob, abortCtrl.signal, shaHex);
                const dtSec = Math.max(0.05, (performance.now() - t0) / 1000);
                const speedBps = (blob.size / dtSec) * workerCount;
                uploadedSet.add(idx);
                const nowMs = performance.now();
                if (nowMs - lastProgressAt >= 120 || uploadedSet.size === totalChunks) {
                  lastProgressAt = nowMs;
                  updateTask(taskId, {
                    uploadedBytes: calcBytesDone(uploadedSet),
                    speedBps,
                  });
                }
                break;
              } catch (err) {
                if (abortCtrl.signal.aborted || (err instanceof DOMException && err.name === 'AbortError')) {
                  throw err;
                }
                attempt++;
                if (attempt >= 3) throw err;
                await new Promise((r) => setTimeout(r, 800 * attempt));
              }
            }
          }
        };

        await Promise.all(Array.from({ length: workerCount }, () => chunkWorker()));

        if (abortCtrl.signal.aborted) {
          throw new DOMException('Aborted', 'AbortError');
        }

        await uploadsApi.complete(session.uploadId, 'rename');
        updateTask(taskId, {
          status: 'completed',
          uploadedBytes: initial.file.size,
          speedBps: 0,
        });
        notifyCompleted();
      } catch (err) {
        const latest = tasksRef.current.find((t) => t.id === taskId);
        if (latest?.status === 'paused' || latest?.status === 'cancelled') {
          // User deliberately paused or cancelled
        } else if (err instanceof DOMException && err.name === 'AbortError') {
          // Handled via pause/cancel state
        } else {
          const msg = err instanceof ApiRequestError ? err.message : 'Gagal mengunggah file';
          updateTask(taskId, { status: 'error', speedBps: 0, errorMessage: msg });
          showToast('error', `${initial.fileName}: ${msg}`);
        }
      } finally {
        abortMapRef.current.delete(taskId);
        activeSetRef.current.delete(taskId);
      }
    },
    [chunkSizeBytes, notifyCompleted, showToast, updateTask]
  );

  // Pump queue whenever tasks state changes
  useEffect(() => {
    const availableSlots = MAX_CONCURRENT_FILES - activeSetRef.current.size;
    if (availableSlots <= 0) return;

    const queued = tasks.filter((t) => t.status === 'queued' && !activeSetRef.current.has(t.id));
    for (const next of queued.slice(0, availableSlots)) {
      activeSetRef.current.add(next.id);
      void runSingleTask(next.id);
    }
  }, [tasks, runSingleTask]);

  const enqueueFiles = useCallback(
    (entries: QueuedFileEntry[], parentId: string | null) => {
      if (entries.length === 0) return;
      setIsMinimized(false);
      const newItems: UploadTaskItem[] = entries.map((e, idx) => ({
        id: `${Date.now()}-${idx}-${Math.random().toString(36).slice(2, 7)}`,
        file: e.file,
        fileName: e.file.name,
        relativePath: e.relativePath,
        parentId,
        chunkSize: chunkSizeBytes,
        totalChunks: Math.ceil(e.file.size / chunkSizeBytes),
        uploadedBytes: 0,
        speedBps: 0,
        status: 'queued',
      }));
      setTasks((prev) => [...newItems, ...prev]);
    },
    [chunkSizeBytes]
  );

  const pauseTask = useCallback(
    (id: string) => {
      updateTask(id, { status: 'paused', speedBps: 0 });
      const ctrl = abortMapRef.current.get(id);
      if (ctrl) ctrl.abort();
    },
    [updateTask]
  );

  const resumeTask = useCallback(
    (id: string) => {
      updateTask(id, { status: 'queued', errorMessage: undefined });
    },
    [updateTask]
  );

  const cancelTask = useCallback(async (id: string) => {
    const target = tasksRef.current.find((t) => t.id === id);
    setTasks((prev) => prev.map((t) => (t.id === id ? { ...t, status: 'cancelled', speedBps: 0 } : t)));
    const ctrl = abortMapRef.current.get(id);
    if (ctrl) ctrl.abort();
    if (target?.uploadId) {
      try {
        await uploadsApi.cancel(target.uploadId);
      } catch {
        // Ignore if session already cleaned up
      }
    }
    setTasks((prev) => prev.filter((t) => t.id !== id));
  }, []);

  const clearFinished = useCallback(() => {
    setTasks((prev) => prev.filter((t) => t.status !== 'completed' && t.status !== 'cancelled'));
  }, []);

  return (
    <UploadContext.Provider
      value={{
        tasks,
        isMinimized,
        setIsMinimized,
        enqueueFiles,
        pauseTask,
        resumeTask,
        cancelTask,
        clearFinished,
        onUploadCompleteSubscribe,
      }}
    >
      {children}
    </UploadContext.Provider>
  );
}

export function useUploads() {
  const ctx = useContext(UploadContext);
  if (!ctx) throw new Error('useUploads must be used within UploadProvider');
  return ctx;
}
