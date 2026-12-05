import assert from 'node:assert/strict';
import test from 'node:test';
import { extractDroppedFiles } from './dropzone.ts';
import { planUploads } from './uploadPlan.ts';
import { transferUpload } from './transferUpload.ts';

const mib = 1024 * 1024;
const entry = (path, size = 1, directory) => ({
  relativePath: path, file: { size, name: path.split('/').at(-1) }, directory,
});
const json = (data, status = 200) => Response.json({ data }, { status });

function track() {
  const state = { committed: [], bytes: 0 };
  const options = {
    parentId: 'destination', chunkSize: 3, signal: new AbortController().signal,
    committed: ({ id }) => state.committed.push(id),
    progress: (n) => { state.bytes += n; },
  };
  return { state, options };
}

test('6,498 tiny files in nested paths produce one folder and 102 bounded requests', () => {
  const selection = Array.from({ length: 6498 }, (_, i) => entry('Photos/album-' + (i % 7) + '/' + i + '.jpg'));
  const [folder, ...rest] = planUploads(selection, 'group');
  assert.equal(rest.length, 0);
  assert.equal(folder.name, 'Photos');
  assert.equal(folder.fileCount, 6498);
  assert.equal(folder.units.length, 102);
  assert.ok(folder.units.every((unit) => unit.kind === 'batch' && unit.entries.length <= 64));
  assert.deepEqual(folder.units.flatMap((unit) => unit.entries.map((e) => e.relativePath)), selection.map((e) => e.relativePath));
  assert.equal(new Set(folder.units.flatMap((unit) => unit.entries.map((e) => e.id))).size, 6498);
});

test('batch sizes and root boundaries hold for mixed selection including empty folders', () => {
  const selection = [
    ...Array.from({ length: 5 }, (_, i) => entry('A/' + i, 2 * mib)),
    entry('A/large', 2 * mib + 1), entry('B/empty', 0, true),
    { relativePath: '', file: { name: 'A', size: 100 } },
    entry('Empty', 0, true), entry('A/zero', 0),
  ];
  const [folder, second, standalone, empty] = planUploads(selection, 'ids');
  assert.equal(folder.fileCount, 7);
  assert.equal(folder.units.filter((u) => u.kind === 'chunked').length, 1);
  const batches = folder.units.filter((u) => u.kind === 'batch');
  assert.deepEqual(batches.map((u) => u.entries.reduce((n, e) => n + e.file.size, 0)), [8 * mib, 2 * mib]);
  assert.equal(second.fileCount, 0);
  assert.equal(second.itemCount, 1);
  assert.equal(standalone.isFolder, false);
  assert.equal(standalone.units[0].kind, 'chunked');
  assert.equal(empty.isFolder, true);
  assert.equal(empty.name, 'Empty');
});

test('drop traversal reads every page and includes nested empty directories', async () => {
  const file = (name) => ({ isFile: true, name, file: (done) => done(new File(['x'], name)) });
  const folder = (name, pages) => ({
    name, isFile: false, createReader: () => {
      let next = 0;
      return { readEntries: (done) => done(pages[next++] || []) };
    },
  });
  const root = folder('Root', [Array.from({ length: 100 }, (_, i) => file(String(i))), [folder('Empty', []), file('last')]]);
  const results = await extractDroppedFiles({ items: [{ kind: 'file', webkitGetAsEntry: () => root }] });
  assert.equal(results.length, 102);
  assert.ok(results.some((e) => e.relativePath === 'Root/Empty' && e.directory));
  assert.ok(results.some((e) => e.relativePath === 'Root/last'));
});

test('partial batch success retries only failed files with the same identifiers', async (t) => {
  const selection = ['a', 'b'].map((name) => ({ relativePath: 'root/' + name, file: new File([name], name) }));
  const unit = planUploads(selection, 'stable')[0].units[0];
  const attempts = [];
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    assert.equal(url, '/api/v1/uploads/batch');
    const parts = Array.from(init.body);
    assert.equal(parts[0][0], 'manifest');
    const { parentId, files } = JSON.parse(parts[0][1]);
    assert.equal(parentId, 'destination');
    attempts.push(files.map((f) => f.id));
    assert.deepEqual(parts.slice(1).map(([key, blob]) => [key, blob.name]), files.map((f) => ['file', f.relativePath.split('/').at(-1)]));
    return json({ results: files.map((f) => attempts.length === 1 && f.id === 'stable-1'
      ? { id: f.id, error: 'quota' } : { id: f.id, nodeId: f.id + '-node' }) });
  });
  const { state, options } = track();
  await assert.rejects(transferUpload(unit, options), /root\/b.*quota/);
  assert.deepEqual(state, { committed: ['stable-0'], bytes: 1 });
  await transferUpload(unit, options);
  assert.deepEqual(attempts, [['stable-0', 'stable-1'], ['stable-1']]);
  assert.deepEqual(state, { committed: ['stable-0', 'stable-1'], bytes: 2 });
});

test('an aborted batch keeps all unacknowledged files available for an idempotent replay', async (t) => {
  const cancel = new AbortController();
  const selection = [{ relativePath: 'root/a', file: new File(['a'], 'a') }];
  const unit = planUploads(selection, 'stable')[0].units[0];
  t.mock.method(globalThis, 'fetch', async (_url, init) => {
    if (!cancel.signal.aborted) {
      cancel.abort();
      init.signal.throwIfAborted();
    }
    return json({ results: [{ id: 'stable-0', nodeId: 'x' }] });
  });
  const { state, options } = track();
  await assert.rejects(transferUpload(unit, { ...options, signal: cancel.signal }), { name: 'AbortError' });
  assert.deepEqual(state, { committed: [], bytes: 0 });
  assert.equal(unit.entries[0].id, 'stable-0');
  await transferUpload(unit, options);
  assert.deepEqual(state, { committed: ['stable-0'], bytes: 1 });
});

test('a resumed large-file transfer skips acknowledged chunks and replays a lost completion response', async (t) => {
  const file = new File(['abcdefghij'], 'large');
  const unit = planUploads([{ relativePath: '', file }], 'selected')[0].units[0];
  unit.sessionId = 'known';
  unit.uploadedBytes = 3;
  const writes = [];
  let completions = 0;
  let statusCalls = 0;
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    if (url === '/api/v1/uploads/known') {
      statusCalls++;
      return json({ uploadId: 'known', chunkSize: 3, totalChunks: 4, uploadedChunks: [0] });
    }
    if (url.includes('/chunks/')) {
      const chunkURL = new URL(url, 'https://drive.example.test');
      assert.equal(chunkURL.searchParams.get('ack'), 'compact');
      writes.push([Number(chunkURL.pathname.split('/').at(-1)), await init.body.text()]);
      return json(null);
    }
    assert.equal(url, '/api/v1/uploads/known/complete');
    if (++completions === 1) throw new TypeError('offline');
    return json({ id: 'node' });
  });
  const { options, state } = track();
  state.bytes = 3;
  await assert.rejects(transferUpload(unit, options), /offline/);
  assert.deepEqual(writes.sort(), [[1, 'def'], [2, 'ghi'], [3, 'j']]);
  assert.equal(state.bytes, file.size);
  await transferUpload(unit, options);
  assert.equal(statusCalls, 1);
  assert.equal(completions, 2);
  assert.deepEqual(state.committed, ['selected-0']);
});
