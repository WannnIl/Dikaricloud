import assert from 'node:assert/strict';
import test from 'node:test';
import { nodesApi } from '../api/client.ts';

test('cleanup splits 3,400 copies into bounded requests and totals stale results', async (t) => {
  let batches = 0;
  t.mock.method(globalThis, 'fetch', async (url, request) => {
    assert.equal(url, '/api/v1/nodes/trash');
    assert.ok(Buffer.byteLength(request.body) < 128 * 1024);
    const { duplicates } = JSON.parse(request.body);
    assert.ok(duplicates.length <= 250);
    assert.equal(duplicates[0].keeperId, 'k'.repeat(36));
    batches++;
    return Response.json({ data: { trashedCount: duplicates.length - 1, skippedCount: 1 } });
  });
  const copies = Array.from({ length: 3400 }, (_, i) => ({
    id: String(i).padStart(36, '0'), keeperId: 'k'.repeat(36), sha256: 'a'.repeat(64),
  }));
  assert.deepEqual(await nodesApi.trashDuplicates(copies), { trashedCount: 3386, skippedCount: 14 });
  assert.equal(batches, 14);
});
