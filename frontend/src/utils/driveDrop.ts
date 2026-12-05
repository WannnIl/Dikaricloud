import type { DriveNode } from '../types/api';

export const DRIVE_ITEM_DRAG = 'application/x-dikaricloud-drive-items';

export function moveIdsForDrop(items: readonly { id: string; parentId?: DriveNode['parentId'] }[], targetParentId: string | null): string[] {
  if (items.some(item => item.id === targetParentId)) return [];
  return [...new Set(items.filter(item => item.parentId !== targetParentId).map(item => item.id))];
}
