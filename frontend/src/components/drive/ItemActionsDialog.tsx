import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { nodesApi } from '../../api/client';
import { useToast } from '../../contexts/ToastContext';
import type { DriveNode } from '../../types/api';

interface Props {
  node: DriveNode;
  anchorRect?: DOMRect | null;
  onClose: () => void;
  onInfo: () => void;
  onRename: () => void;
  onShare: () => void;
  onTransfer: (mode: 'copy' | 'move') => void;
  onTrash: () => void;
}

const VIEWPORT_MARGIN = 12;
const ANCHOR_GAP = 6;

export function ItemActionsDialog({
  node,
  anchorRect,
  onClose,
  onInfo,
  onRename,
  onShare,
  onTransfer,
  onTrash,
}: Props) {
  const { showToast } = useToast();
  const menuRef = useRef<HTMLDivElement>(null);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;
  const previousFocusRef = useRef<HTMLElement | null>(null);
  const shouldRestoreFocusRef = useRef(true);
  const [position, setPosition] = useState<{ top: number; left: number } | null>(null);

  useLayoutEffect(() => {
    const el = menuRef.current;
    if (!el) return;

    const { width: menuWidth, height: menuHeight } = el.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;

    let left: number;
    let top: number;

    if (anchorRect) {
      left = anchorRect.right - menuWidth;
      top = anchorRect.bottom + ANCHOR_GAP;
      if (top + menuHeight > vh - VIEWPORT_MARGIN) {
        top = anchorRect.top - menuHeight - ANCHOR_GAP;
      }
      left = Math.min(Math.max(left, VIEWPORT_MARGIN), Math.max(VIEWPORT_MARGIN, vw - menuWidth - VIEWPORT_MARGIN));
      top = Math.min(Math.max(top, VIEWPORT_MARGIN), Math.max(VIEWPORT_MARGIN, vh - menuHeight - VIEWPORT_MARGIN));
    } else {
      left = Math.max(VIEWPORT_MARGIN, (vw - menuWidth) / 2);
      top = Math.max(VIEWPORT_MARGIN, (vh - menuHeight) / 2);
    }

    setPosition({ top: Math.round(top), left: Math.round(left) });
  }, [anchorRect, node.id]);

  useEffect(() => {
    if (!previousFocusRef.current) {
      const active = document.activeElement;
      if (active instanceof HTMLElement && !menuRef.current?.contains(active)) {
        previousFocusRef.current = active;
      }
    }

    const onPointerDown = (e: PointerEvent) => {
      if (e.target instanceof Element && e.target.closest('[aria-haspopup="menu"][aria-expanded="true"]')) {
        return;
      }
      if (!menuRef.current || !(e.target instanceof Node) || !menuRef.current.contains(e.target)) {
        onCloseRef.current();
      }
    };

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onCloseRef.current();
        return;
      }
      if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp' && e.key !== 'Home' && e.key !== 'End') return;
      const items = Array.from(menuRef.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? []);
      if (items.length === 0) return;
      e.preventDefault();
      const index = items.indexOf(document.activeElement as HTMLElement);
      if (e.key === 'Home') {
        items[0].focus();
      } else if (e.key === 'End') {
        items[items.length - 1].focus();
      } else {
        const delta = e.key === 'ArrowDown' ? 1 : -1;
        const next = index === -1 ? (delta > 0 ? 0 : items.length - 1) : (index + delta + items.length) % items.length;
        items[next].focus();
      }
    };

    const onResize = () => onCloseRef.current();
    const onScroll = (e: Event) => {
      if (e.target instanceof Node && menuRef.current?.contains(e.target)) return;
      onCloseRef.current();
    };

    window.addEventListener('pointerdown', onPointerDown, true);
    window.addEventListener('keydown', onKeyDown, true);
    window.addEventListener('resize', onResize);
    window.addEventListener('scroll', onScroll, true);

    return () => {
      window.removeEventListener('pointerdown', onPointerDown, true);
      window.removeEventListener('keydown', onKeyDown, true);
      window.removeEventListener('resize', onResize);
      window.removeEventListener('scroll', onScroll, true);
      const previousFocus = previousFocusRef.current;
      if (
        shouldRestoreFocusRef.current &&
        previousFocus?.isConnected &&
        (!document.activeElement || document.activeElement === document.body)
      ) {
        previousFocus.focus({ preventScroll: true });
      }
    };
  }, []);

  useEffect(() => {
    menuRef.current?.querySelector<HTMLElement>('[role="menuitem"]')?.focus({ preventScroll: true });
  }, [node.id]);

  const choose = (action: () => void) => {
    shouldRestoreFocusRef.current = false;
    onClose();
    action();
  };

  const itemClass =
    'flex w-full items-center gap-2.5 rounded-lg px-2.5 py-1.5 text-left text-[13px] text-[var(--ink)] transition-colors hover:bg-[var(--bg-hover)] focus-visible:bg-[var(--bg-hover)]';

  return createPortal(
    <div
      ref={menuRef}
      role="menu"
      aria-labelledby="item-actions-title"
      className="fixed z-50 w-52 max-w-[calc(100vw-24px)] max-h-[calc(100dvh-24px)] overflow-y-auto rounded-xl border border-[var(--rule)] bg-[var(--surface)] p-1.5 text-[var(--ink)]"
      style={{
        top: position?.top ?? 0,
        left: position?.left ?? 0,
        opacity: position ? 1 : 0,
        boxShadow: 'var(--shadow-popover)',
      }}
    >
      <div
        id="item-actions-title"
        title={node.name}
        className="mb-1 truncate border-b border-[var(--rule)] px-2.5 py-1.5 text-[11.5px] font-semibold text-[var(--muted)]"
      >
        {node.name}
      </div>
      <a
        role="menuitem"
        href={nodesApi.downloadUrl(node.id)}
        onClick={() => {
          showToast('info', `Mengunduh "${node.name}"…`);
          onClose();
        }}
        className={itemClass}
      >
        Unduh
      </a>
      <button type="button" role="menuitem" className={itemClass} onClick={() => choose(onShare)}>
        Bagikan
      </button>
      <button type="button" role="menuitem" className={itemClass} onClick={() => choose(onRename)}>
        Ganti nama
      </button>
      <button type="button" role="menuitem" className={itemClass} onClick={() => choose(() => onTransfer('move'))}>
        Pindahkan
      </button>
      <button type="button" role="menuitem" className={itemClass} onClick={() => choose(() => onTransfer('copy'))}>
        Salin
      </button>
      <button type="button" role="menuitem" className={itemClass} onClick={() => choose(onInfo)}>
        Informasi {node.type === 'FILE' ? 'file' : 'folder'}
      </button>
      <div role="separator" className="my-1 border-t border-[var(--rule)]" />
      <button
        type="button"
        role="menuitem"
        className="flex w-full items-center gap-2.5 rounded-lg px-2.5 py-1.5 text-left text-[13px] text-[var(--danger)] transition-colors hover:bg-[var(--danger-bg)] focus-visible:bg-[var(--danger-bg)]"
        onClick={() => choose(onTrash)}
      >
        Pindahkan ke Sampah
      </button>
    </div>,
    document.body,
  );
}
