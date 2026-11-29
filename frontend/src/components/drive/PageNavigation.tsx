interface PageNavigationProps {
  page: number;
  totalPages: number;
  onChange: (page: number) => void;
}

export function PageNavigation({ page, totalPages, onChange }: PageNavigationProps) {
  if (totalPages <= 1) return null;
  const buttonClass = 'px-3 py-1.5 rounded-lg border border-zinc-300 dark:border-zinc-700 disabled:opacity-40';
  return (
    <nav aria-label="Halaman daftar item" className="flex justify-center items-center gap-3 text-xs">
      <button type="button" disabled={page <= 1} onClick={() => onChange(page - 1)} className={buttonClass}>Sebelumnya</button>
      <span>Halaman {page} dari {totalPages}</span>
      <button type="button" disabled={page >= totalPages} onClick={() => onChange(page + 1)} className={buttonClass}>Berikutnya</button>
    </nav>
  );
}
