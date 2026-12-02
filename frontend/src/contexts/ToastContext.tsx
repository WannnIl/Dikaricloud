import { createContext, useCallback, useContext, useLayoutEffect, useRef, useState, type ReactNode } from 'react';

export type ToastKind = 'success' | 'error' | 'info';

interface ToastItem {
  id: string;
  kind: ToastKind;
  message: string;
}

interface ToastContextValue {
  showToast: (kind: ToastKind, message: string) => void;
}

const ToastContext = createContext<ToastContextValue | null>(null);

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const trayRef = useRef<HTMLDivElement>(null);

  const dismiss = useCallback((id: string) => {
    setToasts((prev) => prev.filter((t) => t.id !== id));
  }, []);

  const showToast = useCallback(
    (kind: ToastKind, message: string) => {
      const id = `${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
      setToasts((prev) => [...prev.slice(-3), { id, kind, message }]);
      window.setTimeout(() => dismiss(id), kind === 'error' ? 5000 : 3200);
    },
    [dismiss]
  );

  useLayoutEffect(() => {
    const el = trayRef.current;
    if (!el || typeof el.showPopover !== 'function') return;
    if (toasts.length > 0) {
      try {
        if (el.matches(':popover-open')) el.hidePopover();
        el.showPopover();
      } catch { /* ignore unsupported/disconnected states */ }
    } else {
      try {
        if (el.matches(':popover-open')) el.hidePopover();
      } catch { /* ignore */ }
    }
  }, [toasts]);

  return (
    <ToastContext.Provider value={{ showToast }}>
      {children}
      <div
        ref={trayRef}
        popover="manual"
        aria-live="polite"
        className="fixed top-auto left-auto right-4 bottom-4 z-50 m-0 border-0 bg-transparent p-0 overflow-visible flex flex-col gap-2 w-[calc(100vw-2rem)] max-w-xs sm:max-w-sm pointer-events-none"
      >
        {toasts.map((t) => (
          <button
            key={t.id}
            type="button"
            role={t.kind === 'error' ? 'alert' : 'status'}
            onClick={() => dismiss(t.id)}
            title={t.message}
            style={{ boxShadow: 'var(--shadow-popover)' }}
            className="toast-in pointer-events-auto flex w-full items-center gap-2.5 rounded-xl border border-[var(--rule)] bg-[var(--surface)] px-3.5 py-2.5 text-left text-[13px] text-[var(--ink)] transition-colors hover:border-[var(--border-strong)]"
          >
            <span
              aria-hidden="true"
              className="size-2 shrink-0 rounded-full"
              style={{ backgroundColor: t.kind === 'error' ? 'var(--danger)' : 'var(--accent)' }}
            />
            <span className={t.kind === 'error' ? 'min-w-0 flex-1 leading-snug break-words' : 'min-w-0 flex-1 truncate'}>
              {t.message}
            </span>
          </button>
        ))}
      </div>
    </ToastContext.Provider>
  );
}

export function useToast() {
  const ctx = useContext(ToastContext);
  if (!ctx) throw new Error('useToast must be used within ToastProvider');
  return ctx;
}
