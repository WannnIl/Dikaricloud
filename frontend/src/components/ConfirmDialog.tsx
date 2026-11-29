import { useId, useLayoutEffect, useRef, type ReactNode } from 'react';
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
      className="fixed inset-0 m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-md overflow-auto rounded-2xl border border-zinc-200 bg-white p-0 text-zinc-900 shadow-2xl backdrop:bg-zinc-950/60 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-100"
    >
      <div className="flex items-start gap-3 p-5">
        <span className={`shrink-0 rounded-xl p-2.5 ${danger ? 'bg-rose-100 text-rose-700 dark:bg-rose-950 dark:text-rose-300' : 'bg-sky-100 text-sky-700 dark:bg-sky-950 dark:text-sky-300'}`}>
          <Icon aria-hidden className="size-5" />
        </span>
        <div className="min-w-0">
          <h2 id={titleId} className="break-words text-base font-semibold">{title}</h2>
          <div id={descriptionId} className="mt-1.5 break-words text-sm leading-relaxed text-zinc-600 dark:text-zinc-300">{description}</div>
          {error && <p role="alert" className="mt-3 text-sm text-rose-700 dark:text-rose-300">{error}</p>}
        </div>
      </div>
      <div className="flex flex-wrap justify-end gap-2 border-t border-zinc-200 p-4 dark:border-zinc-800">
        <button ref={cancelRef} type="button" disabled={busy} onClick={onCancel}
          className="min-h-10 rounded-lg border border-zinc-300 px-4 text-sm font-medium hover:bg-zinc-100 disabled:opacity-50 dark:border-zinc-700 dark:hover:bg-zinc-800">
          Batal
        </button>
        <button type="button" disabled={busy} onClick={onConfirm}
          className={`inline-flex min-h-10 items-center justify-center gap-2 rounded-lg px-4 text-sm font-semibold text-white disabled:opacity-60 ${danger ? 'bg-rose-700 hover:bg-rose-600' : 'bg-sky-700 hover:bg-sky-600'}`}>
          {busy && <LoaderCircle aria-hidden className="size-4 motion-safe:animate-spin" />}
          {busy ? 'Memproses…' : confirmLabel}
        </button>
      </div>
    </dialog>
  );
}
