import { X } from 'lucide-react';
import type { DriveNode } from '../../types/api';
import { formatBytes, formatDateTime } from '../../utils/format';
import { DriveDialog } from './DriveDialog';
import { FileTypeBadge } from './FileTypeBadge';

export function ItemInfoDialog({ node, onClose }: { node: DriveNode; onClose: () => void }) {
  const file = node.type === 'FILE';
  const rows = [
    ['Jenis', file ? node.mimeType || 'File' : 'Folder'],
    ['Lokasi', '/' + node.relPath],
    ...(file ? [['Ukuran', formatBytes(node.sizeBytes)]] : []),
    ['Dibuat', formatDateTime(node.createdAt)],
    ['Terakhir diubah', formatDateTime(node.updatedAt)],
    ['Dibagikan', node.isShared ? 'Ya' : 'Tidak'],
    ...(file && node.sha256 ? [['SHA-256', node.sha256]] : []),
  ];
  return (
    <DriveDialog titleId="item-info-title" width="max-w-md" onCancel={onClose}>
      <header className="flex items-center justify-between gap-3 border-b border-[var(--rule)] px-5 py-3.5">
        <h2 id="item-info-title" className="text-base font-semibold">Informasi {file ? 'file' : 'folder'}</h2>
        <button type="button" className="rail-icon" aria-label="Tutup informasi" onClick={onClose}><X size={18} /></button>
      </header>
      <div className="p-5">
        <p className="mb-4 flex items-center gap-3 font-semibold [overflow-wrap:anywhere]">
          <FileTypeBadge type={node.type} mimeType={node.mimeType} extension={node.extension} />{node.name}
        </p>
        <dl className="divide-y divide-[var(--rule)] text-sm">
          {rows.map(([label, value]) => (
            <div key={label} className="grid grid-cols-[6.5rem_minmax(0,1fr)] gap-3 py-2.5">
              <dt className="text-[var(--muted)]">{label}</dt>
              <dd className={'[overflow-wrap:anywhere]' + (label === 'SHA-256' ? ' font-mono text-xs' : '')}>{value}</dd>
            </div>
          ))}
        </dl>
      </div>
    </DriveDialog>
  );
}
