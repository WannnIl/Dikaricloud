export interface QueuedFileEntry {
  file: File;
  relativePath: string;
}

interface WebkitEntry {
  isFile: boolean;
  isDirectory: boolean;
  name: string;
  fullPath: string;
  file?: (success: (file: File) => void, error?: (err: unknown) => void) => void;
  createReader?: () => {
    readEntries: (success: (entries: WebkitEntry[]) => void, error?: (err: unknown) => void) => void;
  };
}

export function extractInputFiles(fileList: FileList | null): QueuedFileEntry[] {
  if (!fileList) return [];
  const out: QueuedFileEntry[] = [];
  for (let i = 0; i < fileList.length; i++) {
    const f = fileList[i];
    const rel = (f as File & { webkitRelativePath?: string }).webkitRelativePath || '';
    out.push({ file: f, relativePath: rel });
  }
  return out;
}

export async function extractDroppedFiles(dataTransfer: DataTransfer): Promise<QueuedFileEntry[]> {
  const items = Array.from(dataTransfer.items || []);
  const entries: WebkitEntry[] = [];

  for (const item of items) {
    if (item.kind !== 'file') continue;
    const getEntry = (item as DataTransferItem & { webkitGetAsEntry?: () => WebkitEntry | null }).webkitGetAsEntry;
    if (typeof getEntry === 'function') {
      const entry = getEntry.call(item);
      if (entry) entries.push(entry);
    }
  }

  if (entries.length === 0) {
    return extractInputFiles(dataTransfer.files);
  }

  const collected: QueuedFileEntry[] = [];
  for (const entry of entries) {
    await traverseEntry(entry, '', collected);
  }
  return collected;
}

async function traverseEntry(entry: WebkitEntry, parentPrefix: string, out: QueuedFileEntry[]): Promise<void> {
  if (entry.isFile && entry.file) {
    const file = await new Promise<File | null>((resolve) => {
      entry.file!((f) => resolve(f), () => resolve(null));
    });
    if (file) {
      const rel = parentPrefix ? `${parentPrefix}/${file.name}` : '';
      out.push({ file, relativePath: rel });
    }
    return;
  }

  if (entry.isDirectory && entry.createReader) {
    const reader = entry.createReader();
    const nextPrefix = parentPrefix ? `${parentPrefix}/${entry.name}` : entry.name;

    // Chrome's readEntries returns up to 100 entries per call; loop until empty batch
    while (true) {
      const batch = await new Promise<WebkitEntry[]>((resolve) => {
        reader.readEntries((list) => resolve(list || []), () => resolve([]));
      });
      if (batch.length === 0) break;
      for (const child of batch) {
        await traverseEntry(child, nextPrefix, out);
      }
    }
  }
}
