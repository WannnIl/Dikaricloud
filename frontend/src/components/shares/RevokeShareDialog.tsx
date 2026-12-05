import { useLanguage } from '../../i18n';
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
  const { t } = useLanguage();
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
      setError(err instanceof ApiRequestError ? err.message : t('Gagal mencabut akses. Coba lagi.', "Could not revoke access. Try again."));
      setBusy(false);
      return;
    }
    showToast('success', target.kind === 'public' ? t('Tautan publik dicabut', "Revoked public link") : t('Akses keluarga dicabut', "Revoked family access"));
    onRevoked();
  };

  const name = <strong>“{target.share.nodeName}”</strong>;
  return <ConfirmDialog danger title={target.kind === 'public' ? t('Cabut tautan publik?', "Revoke public link?") : t('Cabut akses keluarga?', "Revoke family access?")}
    description={target.kind === 'public'
      ? <>{t("Tautan berakhiran ", "The link ending in ")}<strong>{target.share.token.slice(-8)}</strong>{t(" untuk ", " for ")}{name}{t(" akan berhenti berfungsi bagi semua pemegang tautan ini.", " will stop working for anyone who has it.")}</>
      : <>{t("Izin berbagi untuk ", "Shared access to ")}{name}{t(" kepada ", " for ")}<strong>{target.share.isFamilyWide ? t('seluruh anggota keluarga', "all family members") : '@' + target.share.recipientUsername}</strong>{t(" akan dicabut.", " will be revoked.")}</>}
    confirmLabel={target.kind === 'public' ? t('Cabut tautan', "Revoke link") : t('Cabut akses', "Revoke access")}
    onCancel={onCancel} onConfirm={() => void revoke()} busy={busy} error={error} />;
}
