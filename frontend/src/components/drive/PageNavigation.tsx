import { useLanguage } from '../../i18n';
interface PageNavigationProps {
  page: number;
  totalPages: number;
  onChange: (page: number) => void;
}

export function PageNavigation({ page, totalPages, onChange }: PageNavigationProps) {
  const { t } = useLanguage();
  if (totalPages <= 1) return null;
  const buttonClass = 'min-h-9 px-3 py-1.5 rounded-lg border border-zinc-300 dark:border-zinc-700 font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800 disabled:opacity-40';
  return (
    <nav aria-label={t("Halaman daftar item", "Item list pages")} className="flex justify-center items-center gap-3 text-xs">
      <button type="button" disabled={page <= 1} onClick={() => onChange(page - 1)} className={buttonClass}>{t("Sebelumnya", "Previous")}</button>
      <span className="tabular-nums text-[var(--muted)]">{t("Halaman ", "Page ")}{page}{t(" dari ", " of ")}{totalPages}</span>
      <button type="button" disabled={page >= totalPages} onClick={() => onChange(page + 1)} className={buttonClass}>{t("Berikutnya", "Next")}</button>
    </nav>
  );
}
