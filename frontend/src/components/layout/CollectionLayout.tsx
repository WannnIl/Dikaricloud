import type { ReactNode } from 'react';

export function CollectionHeading({ title, details, children }: { title: string; details?: ReactNode; children?: ReactNode }) {
  return (
    <header className="flex flex-wrap items-end justify-between gap-4 border-b border-[var(--rule)] pb-4">
      <div className="min-w-0">
        <h1 className="page-title">{title}</h1>
        {details && <p className="mt-1.5 text-sm leading-relaxed text-[var(--muted)]">{details}</p>}
      </div>
      {children}
    </header>
  );
}

export function CollectionEmpty({ icon, title, action, children }: { icon: ReactNode; title: string; action?: ReactNode; children: ReactNode }) {
  return (
    <div className="mx-auto flex w-full max-w-md flex-col items-center px-4 py-16 text-center sm:py-24">
      <span className="mb-5 inline-flex size-14 items-center justify-center rounded-xl border border-[var(--rule)] bg-[var(--paper)] text-[var(--muted)]">{icon}</span>
      <h2 className="text-base font-semibold tracking-tight">{title}</h2>
      <p className="mt-1.5 max-w-sm text-sm leading-relaxed text-[var(--muted)]">{children}</p>
      {action && <div className="mt-4">{action}</div>}
    </div>
  );
}
