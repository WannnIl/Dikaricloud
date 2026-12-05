import assert from 'node:assert/strict';
import test from 'node:test';
import { sharedWithMeApi } from '../api/client.ts';

test('detects ZIP and copy support independently for current and older shared backends', async (t) => {
  const fixtures = [
    [Response.json({ data: { supported: true, archiveSupported: true } }), { copy: true, archive: true }],
    [Response.json({ data: { supported: true } }), { copy: true, archive: false }],
    [new Response(null, { status: 405, headers: { Allow: 'POST' } }), { copy: true, archive: false }],
    [new Response(null, { status: 404 }), { copy: false, archive: false }],
    [new Response(null, { status: 405, headers: { Allow: 'GET' } }), { copy: false, archive: false }],
    [new Response(null, { status: 502 }), null],
  ];
  let nextResponse = 0;
  const fetch = t.mock.method(globalThis, 'fetch', async (route, init) => {
    assert.equal(route, '/api/v1/shared-with-me/copy');
    assert.equal(init.method, undefined);
    assert.equal(init.credentials, 'include');
    return fixtures[nextResponse++][0];
  });
  for (const [, expected] of fixtures) {
    assert.deepEqual(await sharedWithMeApi.capabilities(new AbortController().signal), expected);
  }
  assert.equal(fetch.mock.callCount(), fixtures.length);
});

test('shared copy retry excludes every reference to a completed source', async () => {
  const { ApiRequestError, remainingSharedCopyItems } = await import('../api/client.ts');
  const items = [
    { shareId: 'one', nodeId: 'completed' },
    { shareId: 'two', nodeId: 'completed' },
    { shareId: 'three', nodeId: 'pending' },
  ];
  const partial = new ApiRequestError(409, 'SHARED_COPY_PARTIAL', 'Copy interrupted', undefined, undefined, {
    completedSourceIds: ['completed'],
  });
  assert.deepEqual(remainingSharedCopyItems(items, partial), [items[2]]);
  assert.equal(remainingSharedCopyItems(items, new TypeError('network disconnected')), undefined);
});
