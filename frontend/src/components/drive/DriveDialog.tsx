import { useLayoutEffect, useRef, type ReactNode } from 'react';

interface Props {
  titleId: string;
  width: 'max-w-sm' | 'max-w-md' | 'max-w-lg' | 'max-w-2xl';
  busy?: boolean;
  onCancel: () => void;
  children: ReactNode;
}

export function DriveDialog({ titleId, width, busy, onCancel, children }: Props) {
  const ref = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const dialog = ref.current!;
    dialog.showModal();
    return () => dialog.close();
  }, []);

  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      aria-busy={busy}
      onCancel={event => {
        event.preventDefault();
        if (!busy) onCancel();
      }}
      onKeyDown={event => event.stopPropagation()}
      className={`fixed inset-0 m-auto w-[calc(100%-2rem)] ${width} max-h-[calc(100dvh-2rem)] overflow-auto rounded-xl border border-[var(--rule)] bg-[var(--surface)] p-0 text-[var(--ink)] shadow-xl backdrop:bg-zinc-950/60`}
    >
      {children}
    </dialog>
  );
}
