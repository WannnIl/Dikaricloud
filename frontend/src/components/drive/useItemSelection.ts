import { useCallback, useEffect, useMemo, useState, type MouseEvent } from 'react';
import { updateItemSelection, type ItemSelection, type SelectionMode } from '../../utils/itemSelection';

const EMPTY_SELECTION: ItemSelection = { ids: new Set(), anchor: null };

export function isSelectionBackground({ target, currentTarget }: MouseEvent<HTMLElement>) {
  return target === currentTarget || (target instanceof Element && currentTarget.contains(target) && target.hasAttribute('data-selection-background'));
}

export function useItemSelection(items: readonly { id: string }[] | undefined, scopeKey?: string) {
  const orderedIds = useMemo(() => items?.map(item => item.id) ?? [], [items]);
  const [selection, setSelection] = useState(EMPTY_SELECTION);
  const clearSelection = useCallback(() => setSelection(EMPTY_SELECTION), []);

  useEffect(clearSelection, [clearSelection, scopeKey]);

  useEffect(() => {
    const visible = new Set(orderedIds);
    setSelection(previous => {
      const ids = new Set([...previous.ids].filter(id => visible.has(id)));
      const anchor = ids.size && previous.anchor && visible.has(previous.anchor) ? previous.anchor : null;
      return ids.size === previous.ids.size && anchor === previous.anchor ? previous : { ids, anchor };
    });
  }, [orderedIds]);

  const selectItem = (id: string, mode: SelectionMode) => {
    setSelection(previous => updateItemSelection(previous, orderedIds, id, mode));
  };
  const replaceSelection = useCallback((ids: Set<string>) => {
    const anchor = Array.from(ids).at(-1) ?? null;
    setSelection(previous => (
      anchor === previous.anchor && ids.size === previous.ids.size && [...ids].every(id => previous.ids.has(id))
        ? previous : { ids, anchor }
    ));
  }, []);
  const selectAll = useCallback(() => setSelection({ ids: new Set(orderedIds), anchor: null }), [orderedIds]);
  const allSelected = orderedIds.length > 0 && selection.ids.size === orderedIds.length;
  const toggleSelectAll = () => {
    if (allSelected) clearSelection();
    else selectAll();
  };

  const clearOnBackground = (event: MouseEvent<HTMLElement>) => {
    if (isSelectionBackground(event)) {
      clearSelection();
    }
  };

  return { selectedIds: selection.ids, selectItem, replaceSelection, selectAll, allSelected, toggleSelectAll, clearSelection, clearOnBackground };
}
