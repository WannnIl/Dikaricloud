import { strict as assert } from 'node:assert';
import test from 'node:test';
import { itemActivation } from './itemActivation.ts';
import { updateItemSelection } from './itemSelection.ts';

function click(options = {}) {
  return { detail: 1, nativeEvent: {}, preventDefault() { this.defaultPrevented = true; }, ...options };
}

function trackActivation(nativeLink = false) {
  const calls = [];
  const handlers = itemActivation(mode => calls.push(mode === 'toggle' ? 'add' : 'select'), () => calls.push('open'), nativeLink);
  return { calls, ...handlers };
}

test('a single mouse click selects and a double-click opens once', () => {
  const item = trackActivation();
  item.onClick(click());
  assert.deepEqual(item.calls, ['select']);
  item.onClick(click({ detail: 2 }));
  item.onDoubleClick(click({ detail: 2 }));
  assert.deepEqual(item.calls, ['select', 'open']);
});

test('modified clicks keep multi-selection and do not open', () => {
  const item = trackActivation();
  item.onClick(click({ ctrlKey: true }));
  item.onClick(click({ detail: 2, ctrlKey: true }));
  item.onDoubleClick(click({ detail: 2, ctrlKey: true }));
  item.onClick(click({ metaKey: true }));
  assert.deepEqual(item.calls, ['add', 'add']);
});

test('Enter and touch open directly while Space selects', () => {
  const item = trackActivation();
  item.onClick(click({ detail: 0 }));
  item.onClick(click({ nativeEvent: { pointerType: 'touch' } }));
  const currentTarget = { removeAttribute() {} };
  item.onKeyDown({ key: ' ', currentTarget, preventDefault() {} });
  item.onKeyDown({ key: ' ', currentTarget, repeat: true, preventDefault() {} });
  assert.deepEqual(item.calls, ['open', 'open', 'select']);
});

test('item links intercept mouse selection and let native keyboard and modified navigation through', () => {
  const item = trackActivation(true);
  const firstClick = click();
  const keyboard = click({ detail: 0 });
  const modified = click({ ctrlKey: true });
  for (const event of [firstClick, keyboard, modified]) item.onClick(event);
  assert.equal(firstClick.defaultPrevented, true);
  assert.equal(keyboard.defaultPrevented, undefined);
  assert.equal(modified.defaultPrevented, undefined);
  assert.deepEqual(item.calls, ['select']);
});

test("Shift+click selects a range instead of opening an item link", () => {
  const modes = [];
  const item = itemActivation(mode => modes.push(mode), () => modes.push("open"), true);
  const shifted = click({ shiftKey: true });
  item.onClick(shifted);
  item.onDoubleClick(click({ shiftKey: true, detail: 2 }));
  assert.equal(shifted.defaultPrevented, true);
  assert.deepEqual(modes, ["range"]);
});

test('Shift extends in either direction and keeps the original anchor when the range shrinks', () => {
  const order = ['c', 'a', 'b', 'd'];
  const empty = { ids: new Set(), anchor: null };
  const anchor = updateItemSelection(empty, order, 'd', 'single');
  const extended = updateItemSelection(anchor, order, 'c', 'range');
  assert.deepEqual([...extended.ids], order);
  const shortened = updateItemSelection(extended, order, 'a', 'range');
  assert.deepEqual([...shortened.ids], ['a', 'b', 'd']);
  assert.equal(shortened.anchor, 'd');
});

test('an absent anchor starts a new selection and Ctrl+Shift includes existing selections', () => {
  const order = ['a', 'b', 'c', 'd'];
  const stale = { ids: new Set(['elsewhere']), anchor: 'elsewhere' };
  const start = updateItemSelection(stale, order, 'a', 'range');
  assert.deepEqual([...start.ids], ['a']);
  const separate = updateItemSelection(start, order, 'c', 'toggle');
  const extended = updateItemSelection(separate, order, 'd', 'addRange');
  assert.deepEqual([...extended.ids], ['a', 'c', 'd']);
  assert.equal(extended.anchor, 'c');
});

test('modifier keys preserve pointer focus styling until keyboard navigation or blur', () => {
  const item = trackActivation();
  const attributes = new Map();
  const currentTarget = {
    setAttribute: (key, value) => attributes.set(key, value),
    removeAttribute: key => attributes.delete(key),
  };
  item.onPointerDown({ button: 0, currentTarget });
  item.onKeyDown({ key: 'Shift', currentTarget });
  assert.ok(attributes.has('data-item-pointer-focus'));
  item.onKeyDown({ key: 'Tab', currentTarget });
  assert.equal(attributes.size, 0);
  item.onPointerDown({ button: 0, currentTarget });
  item.onBlur({ currentTarget });
  assert.equal(attributes.size, 0);
});
