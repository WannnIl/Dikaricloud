import { useCallback, useEffect, useRef, useState, type MouseEvent, type PointerEvent } from 'react';
import { intersectsSelection, selectionBox, type Point, type SelectionBox } from '../../utils/selectionBox';
import { isSelectionBackground } from './useItemSelection';

interface SelectionDrag {
  pointerId: number;
  canvas: HTMLDivElement;
  start: Point;
  point: Point;
  originalIds: Set<string>;
  additive: boolean;
  active: boolean;
}

export function useBoxSelection(
  enabled: boolean,
  scopeKey: string,
  selectedIds: Set<string>,
  replaceSelection: (ids: Set<string>) => void,
) {
  const [box, setBox] = useState<SelectionBox | null>(null);
  const drag = useRef<SelectionDrag | null>(null);
  const frame = useRef<number | null>(null);
  const suppressClick = useRef(false);

  const release = useCallback(() => {
    if (frame.current !== null) cancelAnimationFrame(frame.current);
    frame.current = null;

    const current = drag.current;
    drag.current = null;
    if (current?.canvas.hasPointerCapture(current.pointerId)) {
      current.canvas.releasePointerCapture(current.pointerId);
    }
  }, []);

  const cancel = useCallback(() => {
    const current = drag.current;
    if (!current) return false;
    if (current.active) suppressClick.current = true;
    release();
    setBox(null);
    return true;
  }, [release]);

  useEffect(() => {
    setBox(null);
    return release;
  }, [enabled, scopeKey, release]);

  const update = useCallback((showBox: boolean) => {
    const current = drag.current;
    if (!current?.active) return;
    const canvas = current.canvas.getBoundingClientRect();
    const rect = selectionBox({
      x: current.start.x - window.scrollX,
      y: current.start.y - window.scrollY,
    }, {
      x: Math.max(canvas.left, Math.min(canvas.right, current.point.x)),
      y: Math.max(canvas.top, Math.min(canvas.bottom, current.point.y)),
    });

    const ids = current.additive ? new Set(current.originalIds) : new Set<string>();
    for (const item of current.canvas.querySelectorAll<HTMLElement>('[data-box-select-id]')) {
      const id = item.dataset.boxSelectId;
      if (id && intersectsSelection(rect, item.getBoundingClientRect())) ids.add(id);
    }
    replaceSelection(ids);
    if (showBox) setBox(rect);
  }, [replaceSelection]);

  const scheduleUpdate = useCallback(() => {
    if (!drag.current?.active || frame.current !== null) return;
    frame.current = requestAnimationFrame(() => {
      frame.current = null;
      update(true);
    });
  }, [update]);

  useEffect(() => {
    window.addEventListener('scroll', scheduleUpdate, true);
    return () => window.removeEventListener('scroll', scheduleUpdate, true);
  }, [scheduleUpdate]);

  const onPointerDown = (event: PointerEvent<HTMLDivElement>) => {
    if (!event.isPrimary || event.button !== 0) return;
    suppressClick.current = false;
    if (!enabled || event.pointerType !== 'mouse' || !isSelectionBackground(event)) return;

    event.preventDefault();
    drag.current = {
      pointerId: event.pointerId,
      canvas: event.currentTarget,
      start: { x: event.pageX, y: event.pageY },
      point: { x: event.clientX, y: event.clientY },
      originalIds: selectedIds,
      additive: event.ctrlKey || event.metaKey,
      active: false,
    };
  };

  const onPointerMove = (event: PointerEvent<HTMLDivElement>) => {
    const current = drag.current;
    if (!current || current.pointerId !== event.pointerId || !(event.buttons & 1)) return;
    current.point = { x: event.clientX, y: event.clientY };

    if (!current.active) {
      if (Math.hypot(event.pageX - current.start.x, event.pageY - current.start.y) < 5) return;
      current.canvas.setPointerCapture(event.pointerId);
      current.active = true;
    }
    scheduleUpdate();
  };

  const onPointerUp = (event: PointerEvent<HTMLDivElement>) => {
    const current = drag.current;
    if (!current || current.pointerId !== event.pointerId || event.button !== 0) return;
    current.point = { x: event.clientX, y: event.clientY };
    update(false);
    cancel();
  };

  const onPointerCancel = (event: PointerEvent<HTMLDivElement>) => {
    const current = drag.current;
    if (!current || current.pointerId !== event.pointerId) return;
    if (current.active) replaceSelection(current.originalIds);
    cancel();
  };

  const onClickCapture = (event: MouseEvent<HTMLDivElement>) => {
    if (!suppressClick.current || event.detail === 0) return;
    suppressClick.current = false;
    event.preventDefault();
    event.stopPropagation();
  };

  return {
    box,
    cancel,
    handlers: { onPointerDown, onPointerMove, onPointerUp, onPointerCancel, onLostPointerCapture: onPointerCancel, onClickCapture },
  };
}
