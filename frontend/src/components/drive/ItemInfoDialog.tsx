import { useLanguage } from '../../i18n';
import { X } from 'lucide-react';
import type { DriveNode } from '../../types/api';
import { FileDetailsList } from './FileDetailsList';
import { DriveDialog } from './DriveDialog';
import { FileTypeBadge } from './FileTypeBadge';

export function ItemInfoDialog({ node, onClose }: { node: DriveNode; onClose: () => void }) {
  const { t } = useLanguage();
  const file = node.type === 'FILE';
  return (
    <DriveDialog titleId="item-info-title" width="max-w-md" onCancel={onClose}>
      <header className="flex items-center justify-between gap-3 border-b border-[var(--rule)] px-5 py-3.5">
        <h2 id="item-info-title" className="text-base font-semibold">{t("Informasi ", "Details ")}{file ? 'file' : 'folder'}</h2>
        <button type="button" className="rail-icon" aria-label={t("Tutup informasi", "Close details")} onClick={onClose}><X size={18} /></button>
      </header>
      <div className="p-5">
        <p className="mb-4 flex items-center gap-3 font-semibold [overflow-wrap:anywhere]">
          <FileTypeBadge type={node.type} mimeType={node.mimeType} extension={node.extension} />{node.name}
        </p>
        <FileDetailsList node={node} />
      </div>
    </DriveDialog>
  );
}
