import { strict as assert } from 'node:assert';
import test from 'node:test';
import { intersectsSelection, selectionBox } from './selectionBox.ts';

test('dragging in either direction forms the same selection rectangle', () => {
  const start = { x: 80, y: 30 };
  const end = { x: 12, y: 115 };
  const expected = { left: 12, top: 30, width: 68, height: 85 };
  assert.deepEqual(selectionBox(start, end), expected);
  assert.deepEqual(selectionBox(end, start), expected);
});

test('a selection rectangle hits partially covered items while excluding touching edges and hidden items', () => {
  const box = { left: 10, top: 10, width: 60, height: 80 };
  assert.equal(intersectsSelection(box, { left: 60, top: 40, width: 60, height: 60 }), true);
  assert.equal(intersectsSelection(box, { left: 70, top: 40, width: 60, height: 60 }), false);
  assert.equal(intersectsSelection(box, { left: 15, top: 90, width: 15, height: 50 }), false);
  assert.equal(intersectsSelection(box, { left: 50, top: 30, width: 0, height: 60 }), false);
  assert.equal(intersectsSelection({ ...box, width: 0 }, box), false);
});
