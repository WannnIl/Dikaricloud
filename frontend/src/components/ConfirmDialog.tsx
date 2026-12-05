import { useId, useLayoutEffect, useRef, type ReactNode } from 'react';
import { useLanguage } from '../i18n';
import { AlertTriangle, CircleHelp, LoaderCircle } from 'lucide-react';

interface ConfirmDialogProps {
  title: string;
  description: ReactNode;
  confirmLabel: string;
  onConfirm: () => void;
  onCancel: () => void;
  danger?: boolean;
  busy?: boolean;
  error?: string;
}

export function ConfirmDialog({
  title, description, confirmLabel, onConfirm, onCancel, danger, busy, error,
}: ConfirmDialogProps) {
  const { t } = useLanguage();
  const dialogRef = useRef<HTMLDialogElement>(null);
  const cancelRef = useRef<HTMLButtonElement>(null);
  const titleId = useId();
  const descriptionId = useId();

  useLayoutEffect(() => {
    const dialog = dialogRef.current!;
    dialog.showModal();
    cancelRef.current?.focus();
    return () => dialog.close();
  }, []);

  const Icon = danger ? AlertTriangle : CircleHelp;
  return (
    <dialog
      ref={dialogRef}
      role="alertdialog"
      aria-labelledby={titleId}
      aria-describedby={descriptionId}
      onCancel={(event) => {
        event.preventDefault();
        if (!busy) onCancel();
      }}
      onKeyDown={(event) => event.stopPropagation()}
      className="fixed inset-0 m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-md overflow-auto rounded-xl border border-[var(--rule)] bg-[var(--surface)] p-0 text-[var(--ink)] shadow-2xl backdrop:bg-zinc-950/60"
    >
      <div className="flex items-start gap-3 p-5">
        <span className={`shrink-0 rounded-xl p-2.5 ${danger ? 'bg-rose-100 text-rose-700 dark:bg-rose-950 dark:text-rose-300' : 'bg-[var(--accent-wash)] text-[var(--accent-text)]'}`}>
          <Icon aria-hidden className="size-5" />
        </span>
        <div className="min-w-0">
          <h2 id={titleId} className="break-words text-base font-semibold">{title}</h2>
          <div id={descriptionId} className="mt-1.5 break-words text-sm leading-relaxed text-[var(--muted)]">{description}</div>
          {error && <p role="alert" className="mt-3 text-sm text-rose-700 dark:text-rose-300">{error}</p>}
        </div>
      </div>
      <div className="flex flex-wrap justify-end gap-2 border-t border-[var(--rule)] p-4">
        <button ref={cancelRef} type="button" disabled={busy} onClick={onCancel}
          className="min-h-10 rounded-lg border border-zinc-300 px-4 text-sm font-medium hover:bg-zinc-100 disabled:opacity-50 dark:border-zinc-700 dark:hover:bg-zinc-800">
          {t('Batal', 'Cancel')}
        </button>
        <button type="button" disabled={busy} onClick={onConfirm}
          className={`inline-flex min-h-10 items-center justify-center gap-2 rounded-lg px-4 text-sm font-semibold disabled:opacity-60 ${danger ? 'bg-rose-700 text-white hover:bg-rose-600' : 'action-primary'}`}>
          {busy && <LoaderCircle aria-hidden className="size-4 motion-safe:animate-spin" />}
          {busy ? t('Memproses…', 'Working…') : confirmLabel}
        </button>
      </div>
    </dialog>
  );
}
