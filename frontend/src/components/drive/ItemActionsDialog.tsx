import { DriveDialog } from './DriveDialog';
import { Copy, Download, FolderInput, Link2, Pencil, Trash2, X } from 'lucide-react';
import { nodesApi } from '../../api/client';
import type { DriveNode } from '../../types/api';

interface Props {
  node: DriveNode;
  onClose: () => void;
  onRename: () => void;
  onShare: () => void;
  onTransfer: (mode: 'copy' | 'move') => void;
  onTrash: () => void;
}

export function ItemActionsDialog({ node, onClose, onRename, onShare, onTransfer, onTrash }: Props) {
  const choose = (action: () => void) => {
    onClose();
    action();
  };
  const row = 'flex w-full items-center gap-3 rounded-lg px-3 py-2.5 text-left text-sm hover:bg-zinc-100 dark:hover:bg-zinc-800';

  return (
    <DriveDialog titleId="item-actions-title" width="max-w-sm" onCancel={onClose}>
      <div className="p-3">
        <header className="mb-1 flex items-center justify-between gap-2 border-b border-zinc-200 px-3 pb-3 pt-1 dark:border-zinc-800">
          <h2 id="item-actions-title" className="min-w-0 break-all text-sm font-semibold">{node.name}</h2>
          <button type="button" onClick={onClose} autoFocus aria-label="Tutup tindakan" className="shrink-0 rounded-md p-2 hover:bg-zinc-100 dark:hover:bg-zinc-800">
            <X size={16} />
          </button>
        </header>
        <a href={nodesApi.downloadUrl(node.id)} onClick={onClose} className={row}><Download size={16} />Unduh</a>
        <button type="button" className={row} onClick={() => choose(onShare)}><Link2 size={16} />Bagikan</button>
        <button type="button" className={row} onClick={() => choose(onRename)}><Pencil size={16} />Ganti nama</button>
        <button type="button" className={row} onClick={() => choose(() => onTransfer('move'))}><FolderInput size={16} />Pindahkan</button>
        <button type="button" className={row} onClick={() => choose(() => onTransfer('copy'))}><Copy size={16} />Salin</button>
        <button type="button" className={`${row} text-rose-700 dark:text-rose-400`} onClick={() => choose(onTrash)}><Trash2 size={16} />Pindahkan ke Sampah</button>
      </div>
    </DriveDialog>
  );
}
