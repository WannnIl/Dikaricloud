import { ApiRequestError, authApi } from '../api/client.ts';
import assert from 'node:assert/strict';
import test from 'node:test';
import { getLanguage, setLanguage, subscribeLanguage, translate } from '../language.ts';

test('defaults to Indonesian and persists and broadcasts an English selection', (t) => {
  const preference = new Map();
  const original = Object.getOwnPropertyDescriptor(globalThis, 'window');
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { localStorage: {
    getItem: (key) => preference.get(key) ?? null,
    setItem: (key, value) => preference.set(key, value),
  } } });
  t.after(() => {
    setLanguage('id');
    if (original) Object.defineProperty(globalThis, 'window', original);
    else delete globalThis.window;
  });
  const observed = [];
  const unsubscribe = subscribeLanguage(() => observed.push(getLanguage()));
  assert.equal(translate('Sampah', 'Trash'), 'Sampah');
  setLanguage('en');
  assert.equal(translate('Sampah', 'Trash'), 'Trash');
  assert.equal(preference.get('dikaricloud_language'), 'en');
  assert.deepEqual(observed, ['en']);
  unsubscribe();
  setLanguage('id');
  assert.deepEqual(observed, ['en']);
});

test('a sign-in error follows the active language without retrying the request', async (t) => {
  t.after(() => setLanguage('id'));
  const fetch = t.mock.method(globalThis, 'fetch', async () => Response.json({
    error: { code: 'UNAUTHORIZED', message: 'username/email atau password salah' },
  }, { status: 401 }));
  await assert.rejects(authApi.login('member', 'test'), (error) => {
    assert.ok(error instanceof ApiRequestError);
    assert.equal(error.message, 'username/email atau password salah');
    setLanguage('en');
    assert.equal(error.message, 'Incorrect username, email, or password.');
    assert.equal(error.status, 401);
    return true;
  });
  assert.equal(fetch.mock.callCount(), 1);
});
