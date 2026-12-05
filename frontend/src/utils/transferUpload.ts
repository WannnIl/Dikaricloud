import { translate } from '../language.ts';
import { ApiRequestError, uploadsApi } from '../api/client.ts';
import type { UploadEntry, UploadUnit } from './uploadPlan';

const MAX_CHUNK_WORKERS = 3;

async function withRetry<T>(signal: AbortSignal, operation: () => Promise<T>): Promise<T> {
  for (let attempt = 1; ; attempt++) {
    signal.throwIfAborted();
    try {
      return await operation();
    } catch (error) {
      const transient = error instanceof TypeError || (error instanceof ApiRequestError &&
        (error.status >= 500 || error.status === 429 || error.status === 408));
      if (!transient || attempt >= 3 || signal.aborted) throw error;
      const delay = error instanceof ApiRequestError ? error.retryAfterSec : undefined;
      // Long rate-limit windows are left to a manual retry.
      if (delay && delay > 10) throw error;
      await new Promise((resolve) => setTimeout(resolve, (delay || attempt * 0.5) * 1000));
    }
  }
}

async function sha256(blob: Blob): Promise<string | undefined> {
  if (!globalThis.crypto?.subtle) return undefined;
  const hash = await crypto.subtle.digest('SHA-256', await blob.arrayBuffer());
  return Array.from(new Uint8Array(hash), (b) => b.toString(16).padStart(2, '0')).join('');
}

interface TransferOptions {
  parentId: string | null;
  chunkSize: number;
  signal: AbortSignal;
  committed(entry: UploadEntry): void;
  progress(deltaBytes: number): void;
}

export async function transferUpload(unit: UploadUnit, opts: TransferOptions) {
  const { parentId, signal } = opts;
  signal.throwIfAborted();
  if (unit.kind === 'batch') {
    const { results } = await withRetry(signal, () => uploadsApi.batch(parentId, unit.entries, signal));
    const lookup = new Map(results.map((result) => [result.id, result]));
    let errorMessage = '';
    // Keep stable ids and only pending entries for a retry, including an interrupted response.
    unit.entries = unit.entries.filter((entry) => {
      const result = lookup.get(entry.id);
      if (result?.nodeId && !result.error) {
        opts.progress(entry.file.size);
        opts.committed(entry);
        return false;
      }
      if (!errorMessage) errorMessage = entry.relativePath + ' — ' + (result?.error ? translate(result.error, 'Could not upload this file.') : translate('Hasil unggahan belum diterima.', 'The upload result is unavailable.'));
      return true;
    });
    if (unit.entries.length) throw new Error(errorMessage);
    return;
  }

  const { file, relativePath } = unit.entry;
  const setBytes = (bytes: number) => {
    const delta = bytes - unit.uploadedBytes;
    unit.uploadedBytes = bytes;
    opts.progress(delta);
  };
  let session;
  // Complete is idempotent for this session. A lost response can be replayed safely.
  if (unit.finalizing && unit.sessionId) {
    try {
      await uploadsApi.complete(unit.sessionId);
      opts.committed(unit.entry);
      return;
    } catch (error) {
      if (!(error instanceof ApiRequestError && error.status === 404)) throw error;
      unit.finalizing = false;
      unit.sessionId = undefined;
    }
  }
  if (unit.sessionId) {
    try {
      session = await uploadsApi.status(unit.sessionId);
    } catch (error) {
      if (!(error instanceof ApiRequestError && error.status === 404)) throw error;
      unit.sessionId = undefined;
    }
  }
  if (!session) {
    signal.throwIfAborted();
    session = await uploadsApi.init({
      fileName: file.name, relativePath: relativePath || undefined, parentId, totalSize: file.size,
      mimeType: file.type || 'application/octet-stream', chunkSize: opts.chunkSize, resume: false,
    });
    unit.sessionId = session.uploadId;
  }
  const { uploadId, chunkSize, totalChunks } = session;
  const received = new Set(session.uploadedChunks);
  const length = (index: number) => Math.min(chunkSize, file.size - index * chunkSize);
  setBytes(session.uploadedChunks.reduce((sum, index) => sum + length(index), 0));

  let cursor = 0;
  let stopped = false;
  const worker = async () => {
    try {
      while (!stopped && cursor < totalChunks) {
        signal.throwIfAborted();
        const index = cursor++;
        if (received.has(index)) continue;
        const offset = index * chunkSize;
        const chunk = file.slice(offset, offset + length(index));
        const checksum = await sha256(chunk);
        await withRetry(signal, () => uploadsApi.uploadChunk(uploadId, index, chunk, signal, checksum));
        setBytes(unit.uploadedBytes + chunk.size);
      }
    } catch (error) {
      stopped = true;
      throw error;
    }
  };
  // Wait for sibling writes to settle before this session can be resumed or cancelled.
  const workers = Array.from({ length: Math.min(MAX_CHUNK_WORKERS, totalChunks - received.size) }, worker);
  const outcomes = await Promise.allSettled(workers);
  const failure = outcomes.find((r) => r.status === 'rejected');
  if (failure?.status === 'rejected') throw failure.reason;

  signal.throwIfAborted();
  unit.finalizing = true;
  await uploadsApi.complete(uploadId);
  opts.committed(unit.entry);
}
