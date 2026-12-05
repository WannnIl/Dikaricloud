import { strict as assert } from 'node:assert';
import test from 'node:test';
import { moveIdsForDrop } from './driveDrop.ts';

const items = [{ id: 'folder', parentId: 'source' }, { id: 'file', parentId: 'source' }];

test('drop in the current parent is a no-op and drop into a selected folder is invalid', () => {
  assert.deepEqual(moveIdsForDrop(items, 'source'), []);
  assert.deepEqual(moveIdsForDrop(items, 'folder'), []);
});

test('drop moves all selected items into another folder or back to the root', () => {
  assert.deepEqual(moveIdsForDrop(items, 'destination'), ['folder', 'file']);
  assert.deepEqual(moveIdsForDrop(items, null), ['folder', 'file']);
});

test('a mixed search selection skips items already in the destination', () => {
  assert.deepEqual(moveIdsForDrop([...items, { id: 'already there', parentId: 'destination' }], 'destination'), ['folder', 'file']);
});

test('multiple links to one underlying file move it only once', () => {
  assert.deepEqual(moveIdsForDrop([{ id: 'file' }, { id: 'file' }], 'folder'), ['file']);
});
