import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiRequestError, type TransferConflict, type TransferOptions } from '../../api/client';

export function useTransferConflicts() {
  const [conflicts, setConflicts] = useState<TransferConflict[] | null>(null);
  const pending = useRef<((choice: TransferOptions | null) => void) | null>(null);
  const active = useRef(false);

  useEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
      pending.current?.(null);
      pending.current = null;
    };
  }, []);

  const chooseConflict = (choice: TransferOptions | null) => {
    const resolve = pending.current;
    pending.current = null;
    setConflicts(null);
    resolve?.(choice);
  };

  const requestTransfer = useCallback(async (request: (options: TransferOptions) => Promise<unknown>) => {
    let options: TransferOptions = { conflictPolicy: 'ask' };
    while (active.current) {
      try {
        await request(options);
        return true;
      } catch (error) {
        if (!(error instanceof ApiRequestError) || error.code !== 'NAME_CONFLICT' || !Array.isArray(error.details) || error.details.length === 0) throw error;
        if (!active.current) return false;
        const list = error.details as TransferConflict[];
        const choice = await new Promise<TransferOptions | null>(resolve => {
          pending.current = resolve;
          setConflicts(list);
        });
        if (!choice) return false;
        options = choice;
      }
    }
    return false;
  }, []);

  return { conflicts, chooseConflict, requestTransfer };
}
