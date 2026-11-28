import test from 'node:test';
import assert from 'node:assert/strict';
import { copyToClipboard } from './clipboard.ts';

async function withMockGlobals(mocks, fn) {
  const keys = ['navigator', 'window', 'document', 'HTMLElement'];
  const originals = new Map();
  for (const key of keys) {
    originals.set(key, Object.getOwnPropertyDescriptor(globalThis, key));
  }

  try {
    for (const key of keys) {
      if (key in mocks) {
        Object.defineProperty(globalThis, key, {
          value: mocks[key],
          configurable: true,
          writable: true,
        });
      }
    }
    return await fn();
  } finally {
    for (const key of keys) {
      const desc = originals.get(key);
      if (desc) {
        Object.defineProperty(globalThis, key, desc);
      } else {
        delete globalThis[key];
      }
    }
  }
}

class MockHTMLElement {
  constructor(tagName = 'DIV') {
    this.tagName = tagName;
    this.attributes = new Map();
    this.style = {};
    this.children = [];
    this.parent = null;
    this.focusCalls = [];
    this.closestSelector = null;
    this.closestTarget = null;
  }

  setAttribute(name, value) {
    this.attributes.set(name, String(value));
  }

  getAttribute(name) {
    return this.attributes.get(name) ?? null;
  }

  appendChild(child) {
    child.parent = this;
    this.children.push(child);
    return child;
  }

  remove() {
    if (this.parent) {
      this.parent.children = this.parent.children.filter((c) => c !== this);
      this.parent = null;
    }
  }

  focus(options) {
    this.focusCalls.push(options);
  }

  closest(selector) {
    if (this.closestSelector === selector) {
      return this.closestTarget;
    }
    return null;
  }
}

function createMockDocument({ activeElement = null, execCommandResult = true, execCommandThrows = false } = {}) {
  const body = new MockHTMLElement('BODY');
  let lastCreatedTextarea = null;
  const execCalls = [];

  const document = {
    body,
    activeElement,
    createElement(tag) {
      const el = new MockHTMLElement(tag.toUpperCase());
      el.value = '';
      el.readOnly = false;
      el.selected = false;
      el.selectionRange = null;
      el.select = () => {
        el.selected = true;
      };
      el.setSelectionRange = (start, end) => {
        el.selectionRange = [start, end];
      };
      if (tag.toLowerCase() === 'textarea') {
        lastCreatedTextarea = el;
      }
      return el;
    },
    execCommand(cmd) {
      execCalls.push(cmd);
      if (execCommandThrows) {
        throw new Error('execCommand failed');
      }
      return execCommandResult;
    },
  };

  return {
    document,
    body,
    execCalls,
    getLastTextarea: () => lastCreatedTextarea,
  };
}

test('copyToClipboard returns false for empty string without invoking APIs', async () => {
  let writeCalled = false;
  let execCalled = false;

  await withMockGlobals(
    {
      window: { isSecureContext: true },
      navigator: {
        clipboard: {
          writeText: async () => {
            writeCalled = true;
          },
        },
      },
      document: {
        body: new MockHTMLElement('BODY'),
        execCommand: () => {
          execCalled = true;
          return true;
        },
      },
      HTMLElement: MockHTMLElement,
    },
    async () => {
      const result = await copyToClipboard('');
      assert.equal(result, false);
      assert.equal(writeCalled, false);
      assert.equal(execCalled, false);
    },
  );
});

test('copyToClipboard uses navigator.clipboard.writeText in secure context and returns true', async () => {
  let copiedText = null;
  let execCalled = false;

  await withMockGlobals(
    {
      window: { isSecureContext: true },
      navigator: {
        clipboard: {
          writeText: async (text) => {
            copiedText = text;
          },
        },
      },
      document: {
        body: new MockHTMLElement('BODY'),
        execCommand: () => {
          execCalled = true;
          return true;
        },
      },
      HTMLElement: MockHTMLElement,
    },
    async () => {
      const result = await copyToClipboard('https://cloud.local/s/abc123');
      assert.equal(result, true);
      assert.equal(copiedText, 'https://cloud.local/s/abc123');
      assert.equal(execCalled, false);
    },
  );
});

test('copyToClipboard falls back to execCommand in non-HTTPS HTTP context, mounts inside [role="dialog"], cleans up, and restores focus', async () => {
  const dialog = new MockHTMLElement('DIV');
  dialog.setAttribute('role', 'dialog');

  const triggerBtn = new MockHTMLElement('BUTTON');
  triggerBtn.closestSelector = '[role="dialog"]';
  triggerBtn.closestTarget = dialog;

  const { document, body, execCalls, getLastTextarea } = createMockDocument({
    activeElement: triggerBtn,
    execCommandResult: true,
  });

  await withMockGlobals(
    {
      window: { isSecureContext: false },
      navigator: { clipboard: undefined },
      document,
      HTMLElement: MockHTMLElement,
    },
    async () => {
      const text = 'http://192.168.1.50:8080/s/tok99';
      let appendedInsideDialogDuringExec = false;
      const origExec = document.execCommand;
      document.execCommand = (cmd) => {
        const ta = getLastTextarea();
        appendedInsideDialogDuringExec = dialog.children.includes(ta) && !body.children.includes(ta);
        return origExec(cmd);
      };

      const result = await copyToClipboard(text);
      assert.equal(result, true);
      assert.equal(appendedInsideDialogDuringExec, true);
      assert.deepEqual(execCalls, ['copy']);

      const ta = getLastTextarea();
      assert.ok(ta);
      assert.equal(ta.value, text);
      assert.equal(ta.readOnly, true);
      assert.equal(ta.getAttribute('aria-hidden'), 'true');
      assert.equal(ta.style.position, 'fixed');
      assert.equal(ta.style.left, '-9999px');
      assert.equal(ta.selected, true);
      assert.deepEqual(ta.selectionRange, [0, text.length]);
      assert.deepEqual(ta.focusCalls, [{ preventScroll: true }]);

      // Cleaned up from dialog and focus restored to activeElement
      assert.equal(dialog.children.length, 0);
      assert.deepEqual(triggerBtn.focusCalls, [{ preventScroll: true }]);
    },
  );
});

test('copyToClipboard falls back to execCommand when navigator.clipboard.writeText rejects', async () => {
  const { document, body, execCalls, getLastTextarea } = createMockDocument({
    activeElement: null,
    execCommandResult: true,
  });

  await withMockGlobals(
    {
      window: { isSecureContext: true },
      navigator: {
        clipboard: {
          writeText: async () => {
            throw new Error('NotAllowedError');
          },
        },
      },
      document,
      HTMLElement: MockHTMLElement,
    },
    async () => {
      let appendedInsideBodyDuringExec = false;
      const origExec = document.execCommand;
      document.execCommand = (cmd) => {
        appendedInsideBodyDuringExec = body.children.includes(getLastTextarea());
        return origExec(cmd);
      };

      const result = await copyToClipboard('secret-recovery-code');
      assert.equal(result, true);
      assert.equal(appendedInsideBodyDuringExec, true);
      assert.deepEqual(execCalls, ['copy']);
      assert.equal(body.children.length, 0);
    },
  );
});

test('copyToClipboard returns false without throwing when both clipboard APIs fail or are unavailable', async () => {
  // Case 1: writeText rejects and execCommand returns false
  const mockFalse = createMockDocument({ execCommandResult: false });
  await withMockGlobals(
    {
      window: { isSecureContext: true },
      navigator: {
        clipboard: {
          writeText: async () => {
            throw new Error('Clipboard blocked');
          },
        },
      },
      document: mockFalse.document,
      HTMLElement: MockHTMLElement,
    },
    async () => {
      const result = await copyToClipboard('hello');
      assert.equal(result, false);
      assert.equal(mockFalse.body.children.length, 0);
    },
  );

  // Case 2: insecure context and execCommand throws
  const mockThrow = createMockDocument({ execCommandThrows: true });
  await withMockGlobals(
    {
      window: { isSecureContext: false },
      navigator: {},
      document: mockThrow.document,
      HTMLElement: MockHTMLElement,
    },
    async () => {
      const result = await copyToClipboard('hello');
      assert.equal(result, false);
      assert.equal(mockThrow.body.children.length, 0);
    },
  );

  // Case 3: no document or navigator at all
  await withMockGlobals(
    {
      window: undefined,
      navigator: undefined,
      document: undefined,
      HTMLElement: undefined,
    },
    async () => {
      const result = await copyToClipboard('hello');
      assert.equal(result, false);
    },
  );
});
