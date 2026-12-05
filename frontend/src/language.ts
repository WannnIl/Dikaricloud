export type Language = 'id' | 'en';
export type Translate = (indonesian: string, english: string) => string;

const STORAGE_KEY = 'dikaricloud_language';
const listeners = new Set<() => void>();

function readLanguage(): Language {
  try {
    return globalThis.window?.localStorage.getItem(STORAGE_KEY) === 'en' ? 'en' : 'id';
  } catch {
    return 'id';
  }
}

let language = readLanguage();

export function getLanguage(): Language {
  return language;
}

export function setLanguage(next: Language) {
  if (next === language) return;
  try {
    globalThis.window?.localStorage.setItem(STORAGE_KEY, next);
  } catch {
    // A browser that blocks storage can still change the language for this page.
  }
  language = next;
  listeners.forEach((notify) => notify());
}

export function subscribeLanguage(notify: () => void): () => void {
  listeners.add(notify);
  return () => { listeners.delete(notify); };
}

export const translate: Translate = (indonesian, english) => language === 'en' ? english : indonesian;

export function formatLocale() {
  return translate('id-ID', 'en-US');
}
