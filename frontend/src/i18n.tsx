import { useEffect, useSyncExternalStore } from 'react';
import { getLanguage, setLanguage, subscribeLanguage, type Translate } from './language.ts';

const indonesian: Translate = (text) => text;
const english: Translate = (_text, translation) => translation;

export function useLanguage() {
  const language = useSyncExternalStore(subscribeLanguage, getLanguage);
  return { language, t: language === 'en' ? english : indonesian };
}

export function LanguageDocument() {
  const { language, t } = useLanguage();
  useEffect(() => {
    document.documentElement.lang = language;
    document.title = t('Dikaricloud — Penyimpanan Cloud Pribadi', 'Dikaricloud — Personal Cloud Storage');
    document.querySelector('meta[name=description]')?.setAttribute('content', t(
      'Penyimpanan cloud pribadi self-hosted', 'Self-hosted personal cloud storage',
    ));
  }, [language, t]);
  return null;
}

export function LanguageMenu() {
  const { language, t } = useLanguage();
  const label = t('Bahasa', 'Language');
  return (
    <select aria-label={label} title={label} value={language}
      onChange={(event) => setLanguage(event.target.value === 'en' ? 'en' : 'id')}
      className="min-h-11 shrink-0 rounded-lg border border-[var(--rule)] bg-[var(--surface)] px-1.5 text-xs font-medium text-[var(--ink)] focus-visible:outline-2 focus-visible:outline-[var(--accent)]">
      <option value="id" lang="id">Indonesia</option>
      <option value="en" lang="en">English</option>
    </select>
  );
}
