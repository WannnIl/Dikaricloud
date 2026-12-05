export interface Point {
  x: number;
  y: number;
}

export interface SelectionBox {
  left: number;
  top: number;
  width: number;
  height: number;
}

export function selectionBox(start: Point, end: Point): SelectionBox {
  return {
    left: Math.min(start.x, end.x),
    top: Math.min(start.y, end.y),
    width: Math.abs(end.x - start.x),
    height: Math.abs(end.y - start.y),
  };
}

export function intersectsSelection(box: SelectionBox, item: SelectionBox): boolean {
  return box.width > 0 && box.height > 0 && item.width > 0 && item.height > 0
    && box.left < item.left + item.width && item.left < box.left + box.width
    && box.top < item.top + item.height && item.top < box.top + box.height;
}
