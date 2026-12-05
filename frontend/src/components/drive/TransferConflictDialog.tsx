import { useLanguage } from '../../i18n';
import type { TransferConflict, TransferOptions } from '../../api/client';
import { DriveDialog } from './DriveDialog';

export function TransferConflictDialog({ conflicts: transferConflicts, onChoice: chooseConflict }: {
  conflicts: TransferConflict[];
  onChoice: (options: TransferOptions | null) => void;
}) {
  const { t } = useLanguage();
  const canOverwrite = transferConflicts.every(conflict => conflict.canOverwrite);
  return <DriveDialog titleId="transfer-conflicts" width="max-w-md" onCancel={() => chooseConflict(null)}>
    <div className="space-y-3 p-5">
      <h2 id="transfer-conflicts" className="text-base font-semibold">{t("Nama sudah digunakan", "Names already in use")}</h2>
      <p className="text-sm text-[var(--muted)]">{t("Simpan keduanya untuk memberi nama baru pada item yang masuk.", "Keep both to give the incoming items new names.")}</p>
      <ul className="max-h-40 space-y-1 overflow-auto break-all rounded-lg border border-[var(--rule)] p-3 text-sm">
        {transferConflicts.map(conflict => <li key={conflict.sourceId}>{conflict.name}</li>)}
      </ul>
      {canOverwrite && (
        <p className="text-sm text-[var(--muted)]">{t("Jika ditimpa, file lama dipindahkan ke Sampah dan bisa dipulihkan.", "Replacing sends the old files to Trash so they can be restored.")}</p>
      )}
    </div>
    <div className="flex flex-wrap justify-end gap-2 border-t border-[var(--rule)] p-4">
      <button type="button" autoFocus className="selection-action" onClick={() => chooseConflict(null)}>{t("Batal", "Cancel")}</button>
      {canOverwrite && <button type="button" className="selection-action selection-danger"
        onClick={() => chooseConflict({ conflictPolicy: 'overwrite', replacements: transferConflicts })}>{t("Timpa file", "Replace files")}</button>}
      <button type="button" className="selection-action action-primary" onClick={() => chooseConflict({ conflictPolicy: 'rename' })}>{t("Simpan keduanya", "Keep both")}</button>
    </div>
  </DriveDialog>;
}
