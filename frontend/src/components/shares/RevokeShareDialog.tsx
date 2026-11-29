import { useState } from 'react';
import { ApiRequestError, sharesApi } from '../../api/client';
import { useToast } from '../../contexts/ToastContext';
import type { InternalShareRecord, ShareRecord } from '../../types/api';
import { ConfirmDialog } from '../ConfirmDialog';

export type RevokeTarget =
  | { kind: 'public'; share: ShareRecord }
  | { kind: 'internal'; share: InternalShareRecord };

export function RevokeShareDialog({ target, onCancel, onRevoked }: {
  target: RevokeTarget;
  onCancel: () => void;
  onRevoked: () => void;
}) {
  const { showToast } = useToast();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const revoke = async () => {
    if (busy) return;
    setError('');
    setBusy(true);
    try {
      if (target.kind === 'public') await sharesApi.remove(target.share.id);
      else await sharesApi.deleteInternal(target.share.id);
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : 'Gagal mencabut akses. Coba lagi.');
      setBusy(false);
      return;
    }
    showToast('success', target.kind === 'public' ? 'Tautan publik dicabut' : 'Akses keluarga dicabut');
    onRevoked();
  };

  const name = <strong>“{target.share.nodeName}”</strong>;
  return <ConfirmDialog danger title={target.kind === 'public' ? 'Cabut tautan publik?' : 'Cabut akses keluarga?'}
    description={target.kind === 'public'
      ? <>Tautan berakhiran <strong>{target.share.token.slice(-8)}</strong> untuk {name} akan berhenti berfungsi bagi semua pemegang tautan ini.</>
      : <>Izin berbagi untuk {name} kepada <strong>{target.share.isFamilyWide ? 'seluruh anggota keluarga' : '@' + target.share.recipientUsername}</strong> akan dicabut.</>}
    confirmLabel={target.kind === 'public' ? 'Cabut tautan' : 'Cabut akses'}
    onCancel={onCancel} onConfirm={() => void revoke()} busy={busy} error={error} />;
}
