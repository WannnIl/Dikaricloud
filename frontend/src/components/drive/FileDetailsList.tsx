import { useLanguage } from '../../i18n';
import type { DriveNode } from '../../types/api';
import { formatBytes, formatDateTime } from '../../utils/format';

export type FileDetails = Partial<Pick<DriveNode, 'relPath' | 'createdAt' | 'updatedAt' | 'isShared' | 'sha256'>>;

export function FileDetailsList({ node }: { node: Pick<DriveNode, 'type' | 'mimeType' | 'sizeBytes'> & FileDetails }) {
  const { t } = useLanguage();
  const file = node.type === 'FILE';
  const rows = [
    [t('Jenis', 'Type'), file ? node.mimeType || 'File' : 'Folder'],
    ...(node.relPath ? [[t('Lokasi', 'Location'), '/' + node.relPath]] : []),
    ...(file ? [[t('Ukuran', 'Size'), formatBytes(node.sizeBytes)]] : []),
    ...(node.createdAt ? [[t('Dibuat', 'Created'), formatDateTime(node.createdAt)]] : []),
    ...(node.updatedAt ? [[t('Terakhir diubah', 'Last modified'), formatDateTime(node.updatedAt)]] : []),
    ...(node.isShared !== undefined ? [[t('Dibagikan', 'Shared'), node.isShared ? t('Ya', 'Yes') : t('Tidak', 'No')]] : []),
    ...(file && node.sha256 ? [['SHA-256', node.sha256]] : []),
  ];
  return (
    <dl className="divide-y divide-current/10 text-sm">
      {rows.map(([label, value]) => (
        <div key={label} className="space-y-1 py-2.5">
          <dt className="text-xs opacity-75">{label}</dt>
          <dd className={'[overflow-wrap:anywhere]' + (label === 'SHA-256' ? ' font-mono text-xs' : '')}>{value}</dd>
        </div>
      ))}
    </dl>
  );
}
