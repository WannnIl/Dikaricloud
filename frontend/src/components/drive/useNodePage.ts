import { useLanguage } from '../../i18n';
import { useCallback, useEffect, useState } from 'react';
import { nodesApi, type ListNodesQuery } from '../../api/client';
import type { Breadcrumb, DriveNode } from '../../types/api';

export function useNodePage(query: ListNodesQuery) {
  const { t } = useLanguage();
  const { parentId, q, scope, type, sortBy, sortOrder } = query;
  const key = JSON.stringify([parentId, q, scope, type, sortBy, sortOrder]);
  const [position, setPosition] = useState({ key, page: 1 });
  const page = position.key === key ? position.page : 1;
  const [totalPages, setTotalPages] = useState(1);
  const [totalItems, setTotalItems] = useState(0);
  const [items, setItems] = useState<DriveNode[]>([]);
  const [breadcrumbs, setBreadcrumbs] = useState<Breadcrumb[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<Error | true | null>(null);
  const [revision, setRevision] = useState(0);
  const refresh = useCallback(() => setRevision(n => n + 1), []);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError(null);
    nodesApi.list({ parentId, q, scope, type, sortBy, sortOrder, page, pageSize: 100 }, controller.signal)
      .then(({ data, meta }) => {
        if (controller.signal.aborted) return;
        const last = Math.max(1, meta?.totalPages ?? 1);
        setTotalPages(last);
        setTotalItems(meta?.totalItems ?? data.items.length);
        if (page > last) {
          setPosition({ key, page: last });
          return;
        }
        setPosition({ key, page });
        setItems(data.items);
        setBreadcrumbs(data.breadcrumbs);
        setLoading(false);
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return;
        setError(err instanceof Error ? err : true);
        setLoading(false);
      });
    return () => controller.abort();
  }, [key, page, parentId, q, scope, type, sortBy, sortOrder, revision]);

  const setPage = (next: number) => setPosition({ key, page: next });
  const errorMessage = error instanceof Error ? error.message : error ? t('Gagal memuat isi folder', 'Could not load the folder') : '';
  return { items, setItems, breadcrumbs, loading, error: errorMessage, refresh, page, totalPages, totalItems, setPage };
}
