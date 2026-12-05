import type { ReactNode } from 'react';
import { X } from 'lucide-react';
import { useLanguage } from '../../i18n';

export function SelectionToolbar({ count, onClear, selectAll, children }: {
  count: number;
  onClear: () => void;
  selectAll?: ReactNode;
  children: ReactNode;
}) {
  const { t } = useLanguage();
  return (
    <div role="group" aria-label={t('Tindakan untuk item terpilih', 'Actions for selected items')} className="selection-bar">
      <div className="flex min-w-0 items-center gap-2">
        {selectAll}
        <span role="status" className="font-semibold tabular-nums">{count}{t(' dipilih', ' selected')}</span>
        <button type="button" onClick={onClear} className="selection-clear" title={t('Batalkan pilihan', 'Clear selection')}
          aria-label={t('Batalkan pilihan', 'Clear selection')}>
          <X aria-hidden="true" className="size-4" />
        </button>
      </div>
      <div className="selection-actions">{children}</div>
    </div>
  );
}
