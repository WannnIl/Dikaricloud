import { useEffect, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { nodesApi } from '../api/client';
import { PreviewModal } from '../components/preview/PreviewModal';
import type { DriveNode } from '../types/api';

export function DriveVideoPage({ id }: { id: string }) {
  const navigate = useNavigate();
  const [item, setItem] = useState<DriveNode | null>(null);
  const [error, setError] = useState('');

  useEffect(() => {
    const controller = new AbortController();
    nodesApi.get(id, controller.signal).then(node => {
      if (controller.signal.aborted) return;
      if (node.type === 'FILE' && node.mimeType.startsWith('video/') && node.isSafeStream) {
        setItem(node);
      } else {
        setError('File ini tidak dapat diputar sebagai video.');
      }
    }).catch(cause => {
      if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : 'Video gagal dibuka.');
    });
    return () => controller.abort();
  }, [id]);

  if (!item) return <section className="p-6">
    <p role={error ? 'alert' : 'status'}>{error || 'Memuat video…'}</p>
    {error && <Link className="mt-3 inline-block underline" to="/drive">Kembali ke Drive</Link>}
  </section>;
  return <PreviewModal item={item} streamUrl={nodesApi.streamUrl(id)}
    loadTextPreview={() => nodesApi.fetchPreviewText(id)}
    onClose={() => navigate('/drive', { replace: true })} />;
}
