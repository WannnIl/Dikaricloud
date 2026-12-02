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
  const ext = (extension || '').toLowerCase().replace(/^\./, '');

  const iconClass =
    size === 'lg' ? 'w-9 h-9' : size === 'sm' ? 'w-4 h-4' : 'w-5 h-5';

  if (kind === 'folder') {
    return (
      <Folder
        aria-hidden="true"
        strokeWidth={1.65}
        fill="currentColor"
        className={`${iconClass} shrink-0`}
        style={{ color: 'var(--ic-folder)' }}
      />
    );
  }

  if (['csv', 'xlsx', 'xls', 'ods'].includes(ext)) {
    return <FileSpreadsheet aria-hidden="true" strokeWidth={1.65} className={`${iconClass} shrink-0`} style={{ color: 'var(--ic-sheet)' }} />;
  }

  if (kind === 'pdf') {
    return <FileText aria-hidden="true" strokeWidth={1.65} className={`${iconClass} shrink-0`} style={{ color: 'var(--ic-pdf)' }} />;
  }

  if (kind === 'audio') {
    return <Music aria-hidden="true" strokeWidth={1.65} className={`${iconClass} shrink-0`} style={{ color: 'var(--ic-audio)' }} />;
  }

  if (kind === 'image' || kind === 'video') {
    const MediaIcon = kind === 'image' ? ImageIcon : Film;
    return <MediaIcon aria-hidden="true" strokeWidth={1.65} className={`${iconClass} shrink-0`} style={{ color: 'var(--ic-media)' }} />;
  }

  if (kind === 'archive') {
    return <Archive aria-hidden="true" strokeWidth={1.65} className={`${iconClass} shrink-0`} style={{ color: 'var(--ic-archive)' }} />;
  }

  if (['doc', 'docx', 'odt', 'rtf', 'txt'].includes(ext)) {
    return <FileText aria-hidden="true" strokeWidth={1.65} className={`${iconClass} shrink-0`} style={{ color: 'var(--ic-doc)' }} />;
  }

  if (kind === 'markdown' || kind === 'code') {
    return <FileCode2 aria-hidden="true" strokeWidth={1.65} className={`${iconClass} shrink-0`} style={{ color: 'var(--ic-doc)' }} />;
  }

  return <File aria-hidden="true" strokeWidth={1.65} className={`${iconClass} shrink-0`} style={{ color: 'var(--text-secondary)' }} />;
}
