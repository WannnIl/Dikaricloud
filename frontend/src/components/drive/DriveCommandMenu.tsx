import { useRef, type ReactNode } from 'react';
import { ChevronDown } from 'lucide-react';

interface Props {
  label: string;
  icon: ReactNode;
  primary?: boolean;
  children: ReactNode;
}

export function DriveCommandMenu({ label, icon, primary, children }: Props) {
  const summary = useRef<HTMLElement>(null);
  const close = () => {
    summary.current?.focus();
    summary.current?.closest('details')?.removeAttribute('open');
  };
  return (
    <details className="drive-create"
      onBlur={event => { if (!event.currentTarget.contains(event.relatedTarget)) event.currentTarget.open = false; }}
      onKeyDown={event => {
        if (event.key === 'Escape' && event.currentTarget.open) {
          event.stopPropagation();
          close();
        }
      }}>
      <summary ref={summary} className={'drive-command' + (primary ? ' drive-primary' : '')}>
        {icon}{label}<ChevronDown size={13} />
      </summary>
      <div className="drive-create-menu" onClick={close}>{children}</div>
    </details>
  );
}
