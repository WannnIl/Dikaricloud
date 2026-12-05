import assert from 'node:assert/strict';
import test from 'node:test';
import { ApiRequestError, nodesApi } from '../api/client.ts';

const legacyShape = { nodeIds: ['file-id'], targetParentId: 'folder-id' };
const ask = { conflictPolicy: 'ask' };
const serverResult = [{ id: 'file-id', parentId: 'folder-id' }];

function invalidJSON(message = 'format JSON tidak valid: json: unknown field "conflictPolicy"') {
  return Response.json({ error: { code: 'INVALID_JSON', message } }, { status: 400 });
}

for (const operation of ['copy', 'move']) {
  test(`${operation} retries once with the legacy body when an older backend rejects the conflict-policy field`, async (t) => {
    const bodies = [];
    t.mock.method(globalThis, 'fetch', async (path, init) => {
      assert.equal(path, `/api/v1/nodes/${operation}`);
      assert.equal(init.method, 'POST');
      assert.equal(init.headers.get('Content-Type'), 'application/json');
      bodies.push(JSON.parse(init.body));
      return bodies.length === 1 ? invalidJSON() : Response.json({ data: serverResult });
    });

    assert.deepEqual(await nodesApi[operation](legacyShape.nodeIds, legacyShape.targetParentId, ask), serverResult);
    assert.deepEqual(bodies, [{ ...legacyShape, ...ask }, legacyShape]);
  });
}

test('conflict details from a current backend remain available to the chooser', async (t) => {
  const details = [{ name: 'Report.txt', sourceId: 'file-id', targetId: 'target-id', revision: 'previous', canOverwrite: true }];
  const fetch = t.mock.method(globalThis, 'fetch', async () => Response.json({
    error: { code: 'NAME_CONFLICT', message: 'Name in use', details },
  }, { status: 409 }));

  await assert.rejects(nodesApi.move(legacyShape.nodeIds, legacyShape.targetParentId, ask), error => {
    assert.ok(error instanceof ApiRequestError);
    assert.equal(error.code, 'NAME_CONFLICT');
    assert.deepEqual(error.details, details);
    return true;
  });
  assert.equal(fetch.mock.callCount(), 1);
});

test('confirmed transfers never fall back to an unconfirmed legacy request', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () => invalidJSON());
  const replacements = [{ name: 'Report.txt', sourceId: 'file-id', targetId: 'target-id', revision: 'previous', canOverwrite: true }];
  for (const options of [{ conflictPolicy: 'rename' }, { conflictPolicy: 'overwrite', replacements }]) {
    await assert.rejects(nodesApi.copy(legacyShape.nodeIds, legacyShape.targetParentId, options), { code: 'INVALID_JSON' });
  }
  assert.equal(fetch.mock.callCount(), 2);
});

test('unrelated decoding errors and ambiguous network failures are never retried', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () => invalidJSON('format JSON tidak valid: json: cannot unmarshal number into Go struct field batchMoveCopyRequest.nodeIds of type string'));
  await assert.rejects(nodesApi.copy(legacyShape.nodeIds, legacyShape.targetParentId, ask), { code: 'INVALID_JSON' });
  assert.equal(fetch.mock.callCount(), 1);

  fetch.mock.mockImplementation(async () => { throw new TypeError('Lost connection'); });
  await assert.rejects(nodesApi.move(legacyShape.nodeIds, legacyShape.targetParentId, ask), /Lost connection/);
  assert.equal(fetch.mock.callCount(), 2);
});

test('a real conflict on the legacy move API requests an update instead of retrying again', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () => invalidJSON());
  fetch.mock.mockImplementationOnce(async () => Response.json({
    error: { code: 'NAME_CONFLICT', message: 'Nama sudah digunakan' },
  }, { status: 409 }), 1);
  await assert.rejects(nodesApi.move(legacyShape.nodeIds, legacyShape.targetParentId, ask), {
    code: 'TRANSFER_CONFLICT_UNSUPPORTED',
  });
  assert.equal(fetch.mock.callCount(), 2);
});
