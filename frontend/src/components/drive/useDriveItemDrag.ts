import { useRef, useState, type DragEvent, type PointerEvent, type RefObject } from 'react';
import { DRIVE_ITEM_DRAG, moveIdsForDrop } from '../../utils/driveDrop';

interface DragItem {
  id: string;
  selectionId?: string;
  parentId?: string | null;
}

export function useDriveItemDrag(
  items: readonly DragItem[],
  selectedIds: ReadonlySet<string>,
  select: (id: string) => void,
  scope: string,
  busy: RefObject<boolean>,
  move: (ids: string[], destination: string | null) => void,
) {
  const origin = useRef<EventTarget | null>(null);
  const drag = useRef<{ items: DragItem[]; scope: string } | null>(null);
  const [dropFolder, setDropFolder] = useState<string>();
  const selectionId = (item: DragItem) => item.selectionId ?? item.id;

  const end = () => {
    drag.current = null;
    origin.current = null;
    setDropFolder(undefined);
  };

  const onDragStartCapture = (event: DragEvent<HTMLDivElement>) => {
    const target = event.target;
    if (!(target instanceof Element) || !event.currentTarget.contains(target)) return;
    const source = target.closest<HTMLElement>('[data-box-select-id]');
    const id = source?.dataset.boxSelectId;
    const from = origin.current;
    const node = items.find(item => selectionId(item) === id);
    const control = from instanceof Element ? from.closest('button, a, input, select, textarea, label') : null;
    if (!node || !source || !(from instanceof Element) || !source.contains(from)
      || (control && !control.hasAttribute('data-drive-drag-handle')) || busy.current) {
      event.preventDefault();
      return;
    }

    const isSelected = selectedIds.has(selectionId(node));
    drag.current = { items: isSelected ? items.filter(item => selectedIds.has(selectionId(item))) : [node], scope };
    if (!isSelected) select(selectionId(node));
    event.dataTransfer.clearData();
    event.dataTransfer.setData(DRIVE_ITEM_DRAG, 'move');
    event.dataTransfer.effectAllowed = 'move';
  };

  const getDrop = (event: DragEvent<HTMLDivElement>) => {
    const current = drag.current;
    if (!current || current.scope !== scope || busy.current || !(event.target instanceof Element)) return null;
    const folder = event.target.closest<HTMLElement>('[data-drive-drop-folder]');
    if (!folder || !event.currentTarget.contains(folder)) return null;
    const key = folder.dataset.driveDropFolder ?? '';
    const ids = moveIdsForDrop(current.items, key || null);
    return ids.length > 0 ? { key, ids } : null;
  };

  return {
    dropFolder,
    onPointerDownCapture(event: PointerEvent<HTMLDivElement>) {
      if (event.isPrimary && event.button === 0) origin.current = event.target;
    },
    onDragStartCapture,
    onDragEnd: end,
    onDragOver(event: DragEvent<HTMLDivElement>) {
      event.preventDefault();
      if (!event.dataTransfer.types.includes(DRIVE_ITEM_DRAG)) return;
      const target = getDrop(event);
      event.dataTransfer.dropEffect = target ? 'move' : 'none';
      setDropFolder(target?.key);
    },
    leave(event: DragEvent<HTMLDivElement>) {
      if (!(event.relatedTarget instanceof Node) || !event.currentTarget.contains(event.relatedTarget)) setDropFolder(undefined);
    },
    drop(event: DragEvent<HTMLDivElement>) {
      event.preventDefault();
      if (!event.dataTransfer.types.includes(DRIVE_ITEM_DRAG)) return false;
      const target = getDrop(event);
      end();
      if (target) move(target.ids, target.key || null);
      return true;
    },
  };
}
