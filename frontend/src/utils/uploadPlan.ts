import type { QueuedFileEntry } from './dropzone';

// These bounds match the server's folder batch endpoint.
const MAX_BATCH_ENTRIES = 64;
const MAX_BATCH_BYTES = 8 * 1024 * 1024;
const MAX_BATCH_FILE_BYTES = 2 * 1024 * 1024;

export interface UploadEntry extends QueuedFileEntry {
  id: string;
}

export type UploadUnit =
  | { kind: 'batch'; entries: UploadEntry[] }
  | { kind: 'chunked'; entry: UploadEntry; uploadedBytes: number; sessionId?: string; finalizing?: boolean };

export interface UploadGroup {
  name: string;
  isFolder: boolean;
  fileCount: number;
  itemCount: number;
  totalBytes: number;
  units: UploadUnit[];
}

export function planUploads(selection: QueuedFileEntry[], selectionId: string): UploadGroup[] {
  const groups: UploadGroup[] = [];
  const folders = new Map<string, UploadGroup>();
  const openBatches = new Map<UploadGroup, { entries: UploadEntry[]; bytes: number }>();

  selection.forEach((selected, index) => {
    const slash = selected.relativePath.indexOf('/');
    const isFolder = slash >= 0 || !!selected.directory;
    const name = slash >= 0 ? selected.relativePath.slice(0, slash) : selected.file.name;
    let group = isFolder ? folders.get(name) : undefined;
    if (!group) {
      group = { name, isFolder, fileCount: 0, itemCount: 0, totalBytes: 0, units: [] };
      groups.push(group);
      if (isFolder) folders.set(name, group);
    }

    const entry = { ...selected, id: selectionId + '-' + index };
    const size = entry.file.size;
    group.totalBytes += size;
    group.itemCount++;
    if (!entry.directory) group.fileCount++;
    if (!isFolder || size > MAX_BATCH_FILE_BYTES) {
      group.units.push({ kind: 'chunked', entry, uploadedBytes: 0 });
      return;
    }

    let batch = openBatches.get(group);
    if (!batch || batch.entries.length >= MAX_BATCH_ENTRIES || batch.bytes + size > MAX_BATCH_BYTES) {
      batch = { entries: [], bytes: 0 };
      openBatches.set(group, batch);
      group.units.push({ kind: 'batch', entries: batch.entries });
    }
    batch.entries.push(entry);
    batch.bytes += size;
  });
  return groups;
}
