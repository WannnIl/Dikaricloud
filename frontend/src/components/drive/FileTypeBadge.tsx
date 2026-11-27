import {
  Archive,
  File,
  FileCode2,
  FileSpreadsheet,
  FileText,
  Film,
  Folder,
  Image as ImageIcon,
  Music,
} from 'lucide-react';
import type { NodeType } from '../../types/api';
import { classifyNodeKind } from '../../utils/format';

interface FileTypeBadgeProps {
  type: NodeType;
  mimeType: string;
  extension: string;
  size?: 'sm' | 'md' | 'lg';
}

export function FileTypeBadge({ type, mimeType, extension, size = 'md' }: FileTypeBadgeProps) {
  const kind = classifyNodeKind(type, mimeType, extension);
  const ext = (extension || '').toLowerCase();

  const iconClass =
    size === 'lg' ? 'w-9 h-9' : size === 'sm' ? 'w-4 h-4' : 'w-5 h-5';

  if (kind === 'folder') {
    return <Folder className={`${iconClass} text-sky-600 dark:text-sky-400 fill-sky-500/15 shrink-0`} />;
  }
  if (kind === 'image') {
    return <ImageIcon className={`${iconClass} text-emerald-600 dark:text-emerald-400 shrink-0`} />;
  }
  if (kind === 'video') {
    return <Film className={`${iconClass} text-rose-600 dark:text-rose-400 shrink-0`} />;
  }
  if (kind === 'audio') {
    return <Music className={`${iconClass} text-amber-600 dark:text-amber-400 shrink-0`} />;
  }
  if (kind === 'pdf') {
    return <FileText className={`${iconClass} text-red-600 dark:text-red-400 shrink-0`} />;
  }
  if (kind === 'archive') {
    return <Archive className={`${iconClass} text-orange-600 dark:text-orange-400 shrink-0`} />;
  }
  if (ext === '.csv' || ext === '.xlsx' || ext === '.xls') {
    return <FileSpreadsheet className={`${iconClass} text-teal-600 dark:text-teal-400 shrink-0`} />;
  }
  if (kind === 'code' || kind === 'markdown') {
    return <FileCode2 className={`${iconClass} text-sky-700 dark:text-sky-300 shrink-0`} />;
  }
  return <File className={`${iconClass} text-zinc-500 dark:text-zinc-400 shrink-0`} />;
}
