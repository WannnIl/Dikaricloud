/**
 * Copies text to the system clipboard, using the async Clipboard API in secure
 * contexts and falling back to an off-screen textarea + `execCommand('copy')`
 * on plain HTTP origins or when the Clipboard API rejects. Never throws.
 */
export async function copyToClipboard(text: string): Promise<boolean> {
  if (!text) return false;

  if (
    typeof navigator !== 'undefined' &&
    navigator.clipboard &&
    typeof navigator.clipboard.writeText === 'function' &&
    (typeof window === 'undefined' || window.isSecureContext !== false)
  ) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // Fall through to legacy execCommand fallback (e.g. expired user gesture or denied permission)
    }
  }

  if (typeof document === 'undefined' || !document.body) {
    return false;
  }

  const activeEl =
    typeof HTMLElement !== 'undefined' && document.activeElement instanceof HTMLElement
      ? document.activeElement
      : null;

  const textarea = document.createElement('textarea');
  textarea.value = text;
  textarea.readOnly = true;
  textarea.setAttribute('readonly', '');
  textarea.setAttribute('aria-hidden', 'true');
  textarea.style.position = 'fixed';
  textarea.style.top = '0';
  textarea.style.left = '-9999px';
  textarea.style.width = '1px';
  textarea.style.height = '1px';
  textarea.style.opacity = '0';
  textarea.style.pointerEvents = 'none';

  const container = activeEl?.closest('dialog[open]') ?? activeEl?.closest('[role="dialog"]') ?? document.body;
  container.appendChild(textarea);

  try {
    textarea.focus({ preventScroll: true });
    textarea.select();
    textarea.setSelectionRange(0, text.length);
    const ok = typeof document.execCommand === 'function' ? document.execCommand('copy') : false;
    return Boolean(ok);
  } catch {
    return false;
  } finally {
    try {
      textarea.remove();
    } catch {
      // ignore cleanup error
    }
    try {
      activeEl?.focus({ preventScroll: true });
    } catch {
      // ignore focus restoration error
    }
  }
}
