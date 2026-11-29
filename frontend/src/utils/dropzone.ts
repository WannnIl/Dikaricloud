export interface QueuedFileEntry {
  file: File;
  relativePath: string;
  directory?: boolean;
}

interface DirectoryItem {
  name: string;
  readFile?: () => Promise<File>;
  readChildren?: () => Promise<DirectoryItem[]>;
}

interface PickerHandle {
  name: string;
  kind: 'file' | 'directory';
  getFile(): Promise<File>;
  values(): AsyncIterable<PickerHandle>;
}

const READ_CONCURRENCY = 24;

async function collectTree(roots: DirectoryItem[]): Promise<QueuedFileEntry[]> {
  const collected: QueuedFileEntry[] = [];
  const pending = roots.map((item) => ({ item, parent: '' }));
  while (pending.length) {
    const group = pending.splice(Math.max(0, pending.length - READ_CONCURRENCY));
    await Promise.all(group.map(async ({ item, parent }) => {
      const path = parent ? parent + '/' + item.name : item.name;
      if (item.readFile) {
        collected.push({ file: await item.readFile(), relativePath: parent ? path : '' });
      } else if (item.readChildren) {
        const children = await item.readChildren();
        if (!children.length) {
          collected.push({ file: new File([], item.name), relativePath: path, directory: true });
        }
        for (const child of children) pending.push({ item: child, parent: path });
      }
    }));
  }
  return collected;
}

export function extractInputFiles(fileList: FileList | null): QueuedFileEntry[] {
  return Array.from(fileList || [], (file) => ({ file, relativePath: file.webkitRelativePath || '' }));
}

function fromHandle(handle: PickerHandle): DirectoryItem {
  if (handle.kind === 'file') return { name: handle.name, readFile: () => handle.getFile() };
  return {
    name: handle.name,
    readChildren: async () => {
      const children = [];
      for await (const child of handle.values()) children.push(fromHandle(child));
      return children;
    },
  };
}

// Invoke the picker synchronously while the button still has user activation.
export function pickDirectory(): Promise<QueuedFileEntry[]> | undefined {
  const picker = (window as Window & { showDirectoryPicker?: () => Promise<PickerHandle> }).showDirectoryPicker;
  if (picker && window.top === window) return picker.call(window).then((handle) => collectTree([fromHandle(handle)]));
}

function fromDropEntry(entry: FileSystemEntry): DirectoryItem {
  if (entry.isFile) {
    return {
      name: entry.name,
      readFile: () => new Promise<File>((resolve, reject) => (entry as FileSystemFileEntry).file(resolve, reject)),
    };
  }
  return {
    name: entry.name,
    readChildren: async () => {
      const reader = (entry as FileSystemDirectoryEntry).createReader();
      const children: DirectoryItem[] = [];
      // Chromium returns up to 100 children at a time.
      while (true) {
        const page = await new Promise<FileSystemEntry[]>((resolve, reject) => reader.readEntries(resolve, reject));
        if (!page.length) return children;
        for (const child of page) children.push(fromDropEntry(child));
      }
    },
  };
}

export async function extractDroppedFiles(dataTransfer: DataTransfer): Promise<QueuedFileEntry[]> {
  const roots: DirectoryItem[] = [];
  // Drop data can only be accessed synchronously during the event.
  for (const item of Array.from(dataTransfer.items || [])) {
    if (item.kind !== 'file') continue;
    const entry = item.webkitGetAsEntry?.();
    if (entry) {
      roots.push(fromDropEntry(entry));
    } else {
      const file = item.getAsFile();
      if (file) roots.push({ name: file.name, readFile: async () => file });
    }
  }
  return roots.length ? collectTree(roots) : extractInputFiles(dataTransfer.files);
}
