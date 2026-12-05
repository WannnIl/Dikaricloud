import { formatLocale, getLanguage, translate, type Translate } from '../language.ts';
import type { DriveNode, NodeType } from '../types/api';

export function formatBytes(bytes: number, decimals = 1): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const k = 1024;
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  const i = Math.min(sizes.length - 1, Math.floor(Math.log(bytes) / Math.log(k)));
  const val = bytes / Math.pow(k, i);
  return `${val.toFixed(i === 0 ? 0 : decimals)} ${sizes[i]}`;
}

export function formatQuota(quotaBytes: number): string {
  if (quotaBytes <= 0) return translate('Tanpa batas', 'Unlimited');
  return formatBytes(quotaBytes);
}

export function formatSpeed(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) return '—';
  return `${formatBytes(bps, 1)}/s`;
}

export function formatDateTime(iso: string | null | undefined): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return new Intl.DateTimeFormat(formatLocale(), {
    day: '2-digit',
    month: 'short',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  }).format(d);
}

export function formatShortDate(iso: string | null | undefined): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const now = new Date();
  const diffSec = Math.floor((now.getTime() - d.getTime()) / 1000);
  if (diffSec >= 0 && diffSec < 60) return translate('Baru saja', 'Just now');
  if (diffSec >= 60 && diffSec < 86400 && getLanguage() === 'en') {
    const relative = new Intl.RelativeTimeFormat('en-US', { style: 'short' });
    const unit = diffSec < 3600 ? 'minute' : 'hour';
    return relative.format(-Math.floor(diffSec / (unit === 'minute' ? 60 : 3600)), unit);
  }
  if (diffSec >= 60 && diffSec < 3600) return `${Math.floor(diffSec / 60)} mnt lalu`;
  if (diffSec >= 3600 && diffSec < 86400) return `${Math.floor(diffSec / 3600)} jam lalu`;
  return new Intl.DateTimeFormat(formatLocale(), {
    day: '2-digit',
    month: 'short',
    year: 'numeric',
  }).format(d);
}

export type FileVisualKind =
  | 'folder'
  | 'image'
  | 'video'
  | 'audio'
  | 'pdf'
  | 'markdown'
  | 'code'
  | 'archive'
  | 'file';

export function classifyNodeKind(type: NodeType, mimeType: string, extension: string): FileVisualKind {
  if (type === 'FOLDER') return 'folder';
  const ext = (extension || '').toLowerCase();
  const mime = (mimeType || '').toLowerCase();

  if (ext === '.md' || ext === '.markdown' || mime === 'text/markdown') return 'markdown';
  if (mime === 'application/pdf' || ext === '.pdf') return 'pdf';
  if (mime.startsWith('image/') && ext !== '.svg' && ext !== '.svgz') return 'image';
  if (mime.startsWith('video/')) return 'video';
  if (mime.startsWith('audio/')) return 'audio';
  if (['.zip', '.rar', '.7z', '.tar', '.gz', '.tgz', '.bz2', '.xz'].includes(ext)) return 'archive';
  if (
    mime.startsWith('text/') ||
    ['.json', '.yaml', '.yml', '.toml', '.xml', '.svg', '.html', '.htm', '.css', '.js', '.ts', '.tsx', '.jsx', '.go', '.py', '.rs', '.sh', '.sql', '.ini', '.conf', '.log', '.csv'].includes(ext)
  ) {
    return 'code';
  }
  return 'file';
}

export function getSharedOpenLabel(node: Pick<DriveNode, 'type' | 'mimeType' | 'extension' | 'isSafeStream' | 'isTextPreviewable'>): 'Buka' | 'Putar' | 'Lihat' | 'Baca' | null {
  const kind = classifyNodeKind(node.type, node.mimeType, node.extension);
  if (kind === 'folder') return 'Buka';
  if (node.isSafeStream && (kind === 'video' || kind === 'audio')) return 'Putar';
  if (node.isSafeStream && (kind === 'image' || kind === 'pdf')) return 'Lihat';
  if (node.isTextPreviewable) return 'Baca';
  return null;
}

export function sharedOpenLabel(label: NonNullable<ReturnType<typeof getSharedOpenLabel>>, t: Translate): string {
  const labels = { Buka: 'Open', Putar: 'Play', Lihat: 'View', Baca: 'Read' };
  return t(label, labels[label]);
}
