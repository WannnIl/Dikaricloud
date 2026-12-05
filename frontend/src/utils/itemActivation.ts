import type { FocusEvent, KeyboardEvent, MouseEvent, PointerEvent } from 'react';

import type { SelectionMode } from './itemSelection';

export type SelectItem = (mode: SelectionMode) => void;

const modifierKeys = new Set(['Shift', 'Control', 'Alt', 'Meta', 'AltGraph']);

export function itemSelectionMode(event: { shiftKey: boolean; ctrlKey: boolean; metaKey: boolean }, defaultMode: 'single' | 'toggle' = 'single'): SelectionMode {
  if (event.shiftKey) return event.ctrlKey || event.metaKey ? 'addRange' : 'range';
  return event.ctrlKey || event.metaKey ? 'toggle' : defaultMode;
}

function isDirectActivation(event: MouseEvent<HTMLElement>) {
  const pointer = event.nativeEvent as MouseEvent['nativeEvent'] & {
    pointerType?: string;
    sourceCapabilities?: { firesTouchEvents: boolean };
  };
  return event.detail === 0 || pointer.pointerType === 'touch' || pointer.pointerType === 'pen'
    || pointer.sourceCapabilities?.firesTouchEvents === true;
}

export function itemActivation(select: SelectItem, open?: () => void, nativeLink = false) {
  return {
    onClick(event: MouseEvent<HTMLElement>) {
      const mode = itemSelectionMode(event);
      const direct = isDirectActivation(event);
      if (nativeLink && (direct || mode === 'toggle' || event.altKey)) return;
      if (nativeLink) event.preventDefault();
      if (event.detail > 1 && !direct) return;
      if (open && mode === 'single' && direct) open();
      else select(mode);
    },
    onDoubleClick(event: MouseEvent<HTMLElement>) {
      if (!open || isDirectActivation(event) || itemSelectionMode(event) !== 'single' || event.altKey) return;
      event.preventDefault();
      open();
    },
    onPointerDown(event: PointerEvent<HTMLElement>) {
      if (event.button === 0) event.currentTarget.setAttribute('data-item-pointer-focus', '');
    },
    onBlur(event: FocusEvent<HTMLElement>) {
      event.currentTarget.removeAttribute('data-item-pointer-focus');
    },
    onKeyDown(event: KeyboardEvent<HTMLElement>) {
      if (!modifierKeys.has(event.key)) event.currentTarget.removeAttribute('data-item-pointer-focus');
      if (event.key !== ' ') return;
      event.preventDefault();
      if (!event.repeat) select(itemSelectionMode(event));
    },
  };
}

export function itemSurface(select: SelectItem, open?: () => void) {
  const { onClick, onDoubleClick } = itemActivation(select, open);
  const isSurface = (event: MouseEvent<HTMLElement>) =>
    event.target instanceof Element && !event.target.closest('button, a, input, select, textarea, label');
  return {
    'data-item-selectable': '',
    onClick(event: MouseEvent<HTMLElement>) {
      if (isSurface(event)) onClick(event);
    },
    onDoubleClick(event: MouseEvent<HTMLElement>) {
      if (isSurface(event)) onDoubleClick(event);
    },
  };
}
