export type SelectionMode = 'single' | 'toggle' | 'range' | 'addRange';

export interface ItemSelection {
  ids: Set<string>;
  anchor: string | null;
}

export function updateItemSelection(previous: ItemSelection, orderedIds: readonly string[], id: string, mode: SelectionMode): ItemSelection {
  if (mode === 'range' || mode === 'addRange') {
    const anchorIndex = previous.anchor === null ? -1 : orderedIds.indexOf(previous.anchor);
    const endIndex = orderedIds.indexOf(id);
    if (anchorIndex !== -1 && endIndex !== -1) {
      const range = orderedIds.slice(Math.min(anchorIndex, endIndex), Math.max(anchorIndex, endIndex) + 1);
      const ids = mode === 'addRange' ? new Set([...previous.ids, ...range]) : new Set(range);
      return { ids, anchor: previous.anchor };
    }
  }

  if (mode === 'toggle') {
    const ids = new Set(previous.ids);
    if (!ids.delete(id)) ids.add(id);
    return { ids, anchor: ids.size > 0 ? id : null };
  }

  return { ids: new Set([id]), anchor: id };
}
