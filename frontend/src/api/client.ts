import { apiErrorMessage } from './errors.ts';
import type {
  AuditLogRecord,
  BackupInfo,
  DriveNode,
  DuplicateGroup,
  FamilyInviteRecord,
  FamilyMemberOption,
  InternalSharePermission,
  InternalShareRecord,
  InvitePublicInfo,
  InviteRedemption,
  NodeListResult,
  PaginationMeta,
  PublicShareContent,
  ServerStats,
  SessionInfo,
  SharePermission,
  ShareRecord,
  SharedWithMeBrowseResult,
  SharedWithMeItem,
  StoragePoolInfo,
  TrashItem,
  UploadSessionStatus,
  User,
  UserRole,
  UserSummary,
} from '../types/api';
import type { UploadEntry } from '../utils/uploadPlan';

export interface TransferConflict {
  sourceId: string;
  targetId: string;
  name: string;
  revision: string;
  canOverwrite: boolean;
}
export interface TransferOptions {
  conflictPolicy: 'ask' | 'rename' | 'overwrite';
  replacements?: TransferConflict[];
}

export class ApiRequestError extends Error {
  status: number;
  code: string;
  retryAfterSec?: number;
  readonly details?: unknown;
  readonly serverMessage: string;

  constructor(status: number, code: string, message: string, retryAfterSec?: number, path?: string, details?: unknown) {
    super();
    Object.defineProperty(this, 'message', { get: () => apiErrorMessage(status, code, message, path) });
    this.name = 'ApiRequestError';
    this.status = status;
    this.code = code;
    this.retryAfterSec = retryAfterSec;
    this.details = details;
    this.serverMessage = message;
  }
}

type UnauthorizedListener = () => void;
let onUnauthorized: UnauthorizedListener | null = null;

export function setUnauthorizedListener(fn: UnauthorizedListener | null) {
  onUnauthorized = fn;
}

interface RawEnvelope<T> {
  data: T;
  meta?: PaginationMeta;
  error?: {
    code?: string;
    message?: string;
    details?: unknown;
  };
}

async function requestRaw<T>(path: string, init: RequestInit = {}, skipAuthRedirect = false): Promise<{ data: T; meta?: PaginationMeta }> {
  const headers = new Headers(init.headers || {});
  headers.set('X-Requested-With', 'XMLHttpRequest');
  if (init.body && typeof init.body === 'string' && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }

  const res = await fetch(path, {
    ...init,
    credentials: 'include',
    headers,
  });

  const retryAfterHeader = res.headers.get('Retry-After');
  const retryAfterSec = retryAfterHeader ? Number.parseInt(retryAfterHeader, 10) : undefined;

  let json: RawEnvelope<T> | null = null;
  const contentType = res.headers.get('Content-Type') || '';
  if (contentType.includes('application/json')) {
    try {
      json = (await res.json()) as RawEnvelope<T>;
    } catch {
      json = null;
    }
  }

  if (!res.ok) {
    if (res.status === 401 && !skipAuthRedirect && onUnauthorized) {
      onUnauthorized();
    }
    const code = json?.error?.code || `HTTP_${res.status}`;
    const msg = json?.error?.message || `Permintaan gagal (${res.status})`;
    throw new ApiRequestError(res.status, code, msg, retryAfterSec, path, json?.error?.details);
  }

  if (!json) {
    throw new ApiRequestError(500, 'EMPTY_RESPONSE', 'Respons JSON dari server kosong.');
  }

  return { data: json.data, meta: json.meta };
}

export async function apiFetch<T>(path: string, init?: RequestInit, skipAuthRedirect = false): Promise<T> {
  const res = await requestRaw<T>(path, init, skipAuthRedirect);
  return res.data;
}

export const authApi = {
  login: (identifier: string, password: string, totpCode?: string) =>
    apiFetch<{ user?: User; storagePool?: StoragePoolInfo; expiresAt?: string; requiresTwoFactor?: boolean }>(
      '/api/v1/auth/login',
      { method: 'POST', body: JSON.stringify({ identifier, password, totpCode }) },
      true
    ),
  getInvite: (code: string) =>
    apiFetch<InvitePublicInfo>(`/api/v1/auth/invites/${encodeURIComponent(code)}`, { method: 'GET' }, true),
  registerInvite: (payload: {
    inviteCode: string;
    username: string;
    email: string;
    displayName: string;
    password: string;
  }) =>
    apiFetch<{ user: User; storagePool: StoragePoolInfo; expiresAt: string }>(
      '/api/v1/auth/register-invite',
      { method: 'POST', body: JSON.stringify(payload) },
      true
    ),
  logout: () => apiFetch<{ loggedOut: boolean }>('/api/v1/auth/logout', { method: 'POST' }, true),
  me: () => apiFetch<{ user: User; storagePool: StoragePoolInfo; chunkSizeBytes: number }>('/api/v1/auth/me', { method: 'GET' }, true),
  updateProfile: (profile: Pick<User, 'username' | 'email' | 'displayName'>, currentPassword: string) =>
    apiFetch<typeof profile>('/api/v1/auth/profile', { method: 'PATCH', body: JSON.stringify({ ...profile, currentPassword }) }),
  changePassword: (currentPassword: string, newPassword: string, revokeOtherSessions: boolean) =>
    apiFetch<{ updated: boolean }>('/api/v1/auth/password', {
      method: 'PATCH',
      body: JSON.stringify({ currentPassword, newPassword, revokeOtherSessions }),
    }),
  listSessions: () => apiFetch<SessionInfo[]>('/api/v1/auth/sessions'),
  revokeSession: (id: string) => apiFetch<{ revoked: boolean }>(`/api/v1/auth/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  setup2FA: () => apiFetch<{ secret: string; otpauthUrl: string }>('/api/v1/auth/2fa/setup', { method: 'POST', body: JSON.stringify({}) }),
  enable2FA: (password: string, code: string) =>
    apiFetch<{ enabled: boolean; recoveryCodes: string[] }>('/api/v1/auth/2fa/enable', {
      method: 'POST',
      body: JSON.stringify({ password, code }),
    }),
  disable2FA: (password: string, code: string) =>
    apiFetch<{ disabled: boolean }>('/api/v1/auth/2fa/disable', {
      method: 'POST',
      body: JSON.stringify({ password, code }),
    }),
};

export interface ListNodesQuery {
  scope?: 'children';
  parentId?: string | null;
  q?: string;
  type?: string;
  sortBy?: 'name' | 'size' | 'updatedAt';
  sortOrder?: 'asc' | 'desc';
  page?: number;
  pageSize?: number;
}

async function transferNodes(
  operation: 'move' | 'copy',
  nodeIds: string[],
  targetParentId: string | null,
  options?: TransferOptions,
): Promise<DriveNode[]> {
  const path = `/api/v1/nodes/${operation}`;
  const send = (policy?: TransferOptions) => apiFetch<DriveNode[]>(path, {
    method: 'POST',
    body: JSON.stringify({ nodeIds, targetParentId, ...policy }),
  });

  try {
    return await send(options);
  } catch (error) {
    // A legacy decoder rejects the added field before changing any files.
    if (options?.conflictPolicy !== 'ask' || options.replacements !== undefined
      || !(error instanceof ApiRequestError) || error.status !== 400 || error.code !== 'INVALID_JSON'
      || !error.serverMessage.endsWith('json: unknown field "conflictPolicy"')) {
      throw error;
    }
  }

  try {
    return await send();
  } catch (error) {
    if (operation === 'move' && error instanceof ApiRequestError && error.code === 'NAME_CONFLICT') {
      throw new ApiRequestError(error.status, 'TRANSFER_CONFLICT_UNSUPPORTED',
        'Nama sudah dipakai. Perbarui backend Dikaricloud untuk memilih Simpan keduanya atau Timpa file.');
    }
    throw error;
  }
}

export const nodesApi = {
  get: (id: string, signal?: AbortSignal) => apiFetch<DriveNode>(`/api/v1/nodes/${encodeURIComponent(id)}`, { signal }),
  list: async (query: ListNodesQuery, signal?: AbortSignal) => {
    const params = new URLSearchParams();
    if (query.scope) params.set('scope', query.scope);
    if (query.parentId) params.set('parentId', query.parentId);
    if (query.q) params.set('q', query.q);
    if (query.type) params.set('type', query.type);
    if (query.sortBy) params.set('sortBy', query.sortBy);
    if (query.sortOrder) params.set('sortOrder', query.sortOrder);
    if (query.page) params.set('page', String(query.page));
    if (query.pageSize) params.set('pageSize', String(query.pageSize));
    const qs = params.toString();
    return requestRaw<NodeListResult>(`/api/v1/nodes${qs ? `?${qs}` : ''}`, { signal });
  },
  recent: (limit = 12) => apiFetch<DriveNode[]>(`/api/v1/nodes/recent?limit=${limit}`),
  duplicates: (signal: AbortSignal) => apiFetch<{ groups: DuplicateGroup[]; totalWastedBytes: number }>('/api/v1/nodes/duplicates', { signal }),
  createFolder: (parentId: string | null, name: string) =>
    apiFetch<DriveNode>('/api/v1/nodes/folders', {
      method: 'POST',
      body: JSON.stringify({ parentId, name }),
    }),
  createFile: (parentId: string | null, name: string, content = '') =>
    apiFetch<DriveNode>('/api/v1/nodes/files', {
      method: 'POST',
      body: JSON.stringify({ parentId, name, content }),
    }),
  rename: (id: string, name: string) =>
    apiFetch<DriveNode>(`/api/v1/nodes/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ name }),
    }),
  toggleStar: (id: string, starred: boolean) =>
    apiFetch<DriveNode>(`/api/v1/nodes/${encodeURIComponent(id)}/star`, {
      method: 'PATCH',
      body: JSON.stringify({ starred }),
    }),
  updateContent: (id: string, content: string, expectedSha256: string) =>
    apiFetch<DriveNode>(`/api/v1/nodes/${encodeURIComponent(id)}/content`, {
      method: 'PUT',
      body: JSON.stringify({ content, expectedSha256 }),
    }),
  move: (nodeIds: string[], targetParentId: string | null, options?: TransferOptions) =>
    transferNodes('move', nodeIds, targetParentId, options),
  copy: (nodeIds: string[], targetParentId: string | null, options?: TransferOptions) =>
    transferNodes('copy', nodeIds, targetParentId, options),
  trash: (nodeIds: string[]) =>
    apiFetch<{ trashedCount: number }>('/api/v1/nodes/trash', {
      method: 'POST',
      body: JSON.stringify({ nodeIds }),
    }),
  downloadUrl: (id: string) => `/api/v1/nodes/${encodeURIComponent(id)}/download`,
  trashDuplicates: async (duplicates: { id: string; keeperId: string; sha256: string }[]) => {
    const total = { trashedCount: 0, skippedCount: 0 };
    for (let start = 0; start < duplicates.length; start += 250) {
      const result = await apiFetch<typeof total>('/api/v1/nodes/trash', {
        method: 'POST', body: JSON.stringify({ duplicates: duplicates.slice(start, start + 250) }),
      });
      total.trashedCount += result.trashedCount;
      total.skippedCount += result.skippedCount;
    }
    return total;
  },
  archiveUrl: (ids: string[]) => `/api/v1/nodes/archive?ids=${encodeURIComponent(ids.join(','))}`,
  streamUrl: (id: string) => `/api/v1/nodes/${encodeURIComponent(id)}/stream`,
  thumbnailUrl: (id: string, updatedAt?: string) =>
    `/api/v1/nodes/${encodeURIComponent(id)}/thumbnail${updatedAt ? `?v=${encodeURIComponent(updatedAt)}` : ''}`,
  fetchPreviewText: async (id: string, options?: { excerpt?: boolean; signal?: AbortSignal }) => {
    const res = await fetch(`/api/v1/nodes/${encodeURIComponent(id)}/preview-text${options?.excerpt ? '?excerpt=1' : ''}`, {
      signal: options?.signal,
      credentials: 'include',
      headers: { 'X-Requested-With': 'XMLHttpRequest' },
    });
    if (!res.ok) {
      throw new ApiRequestError(res.status, 'PREVIEW_FAILED', 'Tidak dapat memuat pratinjau teks untuk file ini.');
    }
    const text = await res.text();
    const truncated = res.headers.get('X-Preview-Truncated') === 'true';
    return { text, truncated, sha256: res.headers.get('X-Content-SHA256') };
  },
};

export const uploadsApi = {
  batch: (parentId: string | null, entries: UploadEntry[], signal: AbortSignal) => {
    const body = new FormData();
    const files = entries.map(({ id, relativePath, file, directory }) => ({ id, relativePath, size: file.size, directory }));
    body.append('manifest', JSON.stringify({ parentId, files }));
    for (const { file } of entries) body.append('file', file, file.name);
    return apiFetch<{ results: { id: string; nodeId?: string; error?: string }[] }>('/api/v1/uploads/batch', {
      method: 'POST', body, signal,
    });
  },
  init: (payload: {
    fileName: string;
    relativePath?: string;
    parentId?: string | null;
    totalSize: number;
    mimeType?: string;
    chunkSize?: number;
    resume?: boolean;
  }) =>
    apiFetch<UploadSessionStatus>('/api/v1/uploads/init', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  status: (uploadId: string) => apiFetch<UploadSessionStatus>(`/api/v1/uploads/${encodeURIComponent(uploadId)}`),
  uploadChunk: async (
    uploadId: string,
    index: number,
    blob: Blob,
    signal?: AbortSignal,
    sha256Hex?: string
  ): Promise<void> => {
    const headers: Record<string, string> = {
      'Content-Type': 'application/octet-stream',
      'X-Requested-With': 'XMLHttpRequest',
    };
    if (sha256Hex) {
      headers['X-Chunk-SHA256'] = sha256Hex;
    }
    await apiFetch<unknown>(`/api/v1/uploads/${encodeURIComponent(uploadId)}/chunks/${index}?ack=compact`, {
      method: 'PUT', headers, body: blob, signal,
    });
  },
  complete: (uploadId: string, conflictPolicy: 'rename' | 'overwrite' = 'rename') =>
    apiFetch<DriveNode>(`/api/v1/uploads/${encodeURIComponent(uploadId)}/complete`, {
      method: 'POST',
      body: JSON.stringify({ conflictPolicy }),
    }),
  cancel: (uploadId: string) =>
    apiFetch<{ cancelled: boolean }>(`/api/v1/uploads/${encodeURIComponent(uploadId)}`, {
      method: 'DELETE',
    }),
};

export const trashApi = {
  list: () => apiFetch<TrashItem[]>('/api/v1/trash'),
  restore: async (nodeIds: string[]) => {
    const restored: DriveNode[] = [];
    // Keep each JSON body within the server limit and preserve parent-first ordering.
    for (let start = 0; start < nodeIds.length; start += 500) {
      const batch = await apiFetch<DriveNode[]>('/api/v1/trash/restore', {
        method: 'POST',
        body: JSON.stringify({ nodeIds: nodeIds.slice(start, start + 500) }),
      });
      restored.push(...batch);
    }
    return restored;
  },
  deletePermanent: async (ids: string[]) => {
    const total = { deletedCount: 0, freedBytes: 0 };
    // The deployed DELETE endpoint takes IDs in the URL. Keep each URL under 4 KiB.
    for (let start = 0; start < ids.length; start += 80) {
      const query = new URLSearchParams({ ids: ids.slice(start, start + 80).join(',') });
      const result = await apiFetch<typeof total>(`/api/v1/trash?${query}`, { method: 'DELETE' });
      total.deletedCount += result.deletedCount;
      total.freedBytes += result.freedBytes;
    }
    return total;
  },
  emptyTrash: () =>
    apiFetch<{ deletedCount: number; freedBytes: number }>('/api/v1/trash?all=true', {
      method: 'DELETE',
    }),
  streamUrl: (id: string) => `/api/v1/trash/${encodeURIComponent(id)}/stream`,
  thumbnailUrl: (id: string, updatedAt?: string) =>
    `/api/v1/trash/${encodeURIComponent(id)}/thumbnail${updatedAt ? `?v=${encodeURIComponent(updatedAt)}` : ''}`,
  fetchPreviewText: async (id: string, options?: { excerpt?: boolean; signal?: AbortSignal }): Promise<{ text: string; truncated: boolean }> => {
    const res = await fetch(`/api/v1/trash/${encodeURIComponent(id)}/preview-text${options?.excerpt ? '?excerpt=1' : ''}`, {
      signal: options?.signal,
      credentials: 'include',
      headers: { 'X-Requested-With': 'XMLHttpRequest' },
    });
    if (!res.ok) {
      throw new ApiRequestError(res.status, 'PREVIEW_FAILED', 'Tidak dapat memuat pratinjau teks untuk item Sampah.');
    }
    return {
      text: await res.text(),
      truncated: res.headers.get('X-Preview-Truncated') === 'true',
    };
  },
};

export const sharesApi = {
  list: () => apiFetch<ShareRecord[]>('/api/v1/shares'),
  create: (payload: {
    nodeId: string;
    password?: string;
    expiresAt?: string | null;
    permission: SharePermission;
    maxDownloads?: number;
  }) =>
    apiFetch<ShareRecord>('/api/v1/shares', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  update: (
    id: string,
    payload: {
      password?: string;
      clearPassword?: boolean;
      expiresAt?: string;
      clearExpiry?: boolean;
      permission?: SharePermission;
      maxDownloads?: number;
      isActive?: boolean;
    }
  ) =>
    apiFetch<ShareRecord>(`/api/v1/shares/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  remove: (id: string) =>
    apiFetch<{ deleted: boolean }>(`/api/v1/shares/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  members: () => apiFetch<FamilyMemberOption[]>('/api/v1/shares/members'),
  listInternal: (nodeId?: string) =>
    apiFetch<InternalShareRecord[]>(
      `/api/v1/shares/internal${nodeId ? `?nodeId=${encodeURIComponent(nodeId)}` : ''}`
    ),
  createInternal: (payload: {
    nodeId: string;
    recipientUsername?: string;
    isFamilyWide: boolean;
    permission: InternalSharePermission;
  }) =>
    apiFetch<InternalShareRecord>('/api/v1/shares/internal', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  deleteInternal: (id: string) =>
    apiFetch<{ deleted: boolean }>(`/api/v1/shares/internal/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
};

export interface SharedCopyItem {
  shareId: string;
  nodeId: string;
}


export function remainingSharedCopyItems(items: SharedCopyItem[], error: unknown): SharedCopyItem[] | undefined {
  if (!(error instanceof ApiRequestError) || error.code !== 'SHARED_COPY_PARTIAL'
    || !error.details || typeof error.details !== 'object' || !('completedSourceIds' in error.details)
    || !Array.isArray(error.details.completedSourceIds)) return undefined;
  const completed = new Set(error.details.completedSourceIds);
  return items.filter(item => !completed.has(item.nodeId));
}

export const sharedWithMeApi = {
  archiveAction: '/api/v1/shared-with-me/archive',
  capabilities: async (signal: AbortSignal): Promise<{ copy: boolean; archive: boolean } | null> => {
    const response = await fetch('/api/v1/shared-with-me/copy', {
      credentials: 'include',
      signal,
      headers: { 'X-Requested-With': 'XMLHttpRequest' },
    });
    if (response.status === 404) return { copy: false, archive: false };
    // Earlier copy-capable servers advertised POST via the router's 405 response.
    if (response.status === 405) {
      const copy = response.headers.get('Allow')?.split(',').some(method => method.trim() === 'POST') ?? false;
      return { copy, archive: false };
    }
    if (!response.ok) return null;
    const payload: { data?: { supported?: boolean; archiveSupported?: boolean } } = await response.json();
    if (typeof payload.data?.supported !== "boolean") return null;
    return { copy: payload.data.supported, archive: payload.data.archiveSupported === true };
  },
  copy: async (items: SharedCopyItem[], targetParentId: string | null, options?: TransferOptions) => {
    try {
      return await apiFetch<DriveNode[]>('/api/v1/shared-with-me/copy', {
        method: 'POST',
        body: JSON.stringify({ items, targetParentId, ...options }),
      });
    } catch (error) {
      if (error instanceof ApiRequestError && error.status === 404 && error.serverMessage === 'Endpoint API tidak ditemukan.') {
        throw new ApiRequestError(404, 'SHARED_COPY_UNSUPPORTED', 'Perbarui backend Dikaricloud untuk menyalin item yang dibagikan.');
      }
      throw error;
    }
  },
  list: () => apiFetch<SharedWithMeItem[]>('/api/v1/shared-with-me'),
  browse: (shareId: string, folderId?: string | null) =>
    apiFetch<SharedWithMeBrowseResult>(
      `/api/v1/shared-with-me/${encodeURIComponent(shareId)}/browse${
        folderId ? `?folderId=${encodeURIComponent(folderId)}` : ''
      }`
    ),
  streamUrl: (shareId: string, nodeId?: string) =>
    `/api/v1/shared-with-me/${encodeURIComponent(shareId)}/stream${
      nodeId ? `?nodeId=${encodeURIComponent(nodeId)}` : ''
    }`,
  thumbnailUrl: (shareId: string, nodeId?: string, updatedAt?: string) => {
    const qs = new URLSearchParams();
    if (nodeId) qs.set('nodeId', nodeId);
    if (updatedAt) qs.set('v', updatedAt);
    const query = qs.toString();
    return `/api/v1/shared-with-me/${encodeURIComponent(shareId)}/thumbnail${query ? `?${query}` : ''}`;
  },
  downloadUrl: (shareId: string, nodeId?: string) =>
    `/api/v1/shared-with-me/${encodeURIComponent(shareId)}/download${
      nodeId ? `?nodeId=${encodeURIComponent(nodeId)}` : ''
    }`,
  fetchPreviewText: async (
    shareId: string,
    nodeId?: string,
    options?: { excerpt?: boolean; signal?: AbortSignal }
  ) => {
    const qs = new URLSearchParams();
    if (nodeId) qs.set('nodeId', nodeId);
    if (options?.excerpt) qs.set('excerpt', '1');
    const query = qs.toString();
    const res = await fetch(`/api/v1/shared-with-me/${encodeURIComponent(shareId)}/preview-text${query ? `?${query}` : ''}`, {
      signal: options?.signal,
      credentials: 'include',
      headers: { 'X-Requested-With': 'XMLHttpRequest' },
    });
    if (!res.ok) {
      throw new ApiRequestError(res.status, 'PREVIEW_FAILED', 'Tidak dapat memuat pratinjau teks.');
    }
    return {
      text: await res.text(),
      truncated: res.headers.get('X-Preview-Truncated') === 'true',
      sha256: res.headers.get('X-Content-SHA256'),
    };
  },
  updateContent: (shareId: string, nodeId: string, content: string, expectedSha256: string) =>
    apiFetch<DriveNode>(`/api/v1/shared-with-me/${encodeURIComponent(shareId)}/content`, {
      method: 'PUT',
      body: JSON.stringify({ nodeId, content, expectedSha256 }),
    }),
  createFolder: (shareId: string, parentId: string, name: string) =>
    apiFetch<DriveNode>(`/api/v1/shared-with-me/${encodeURIComponent(shareId)}/folders`, {
      method: 'POST',
      body: JSON.stringify({ parentId, name }),
    }),
  createFile: (shareId: string, parentId: string, name: string, content = '') =>
    apiFetch<DriveNode>(`/api/v1/shared-with-me/${encodeURIComponent(shareId)}/files`, {
      method: 'POST',
      body: JSON.stringify({ parentId, name, content }),
    }),
  uploadFile: async (shareId: string, parentId: string, file: File): Promise<DriveNode> => {
    const form = new FormData();
    form.append('parentId', parentId);
    form.append('file', file);
    const res = await fetch(`/api/v1/shared-with-me/${encodeURIComponent(shareId)}/upload`, {
      method: 'POST',
      credentials: 'include',
      headers: { 'X-Requested-With': 'XMLHttpRequest' },
      body: form,
    });
    const json = (await res.json().catch(() => null)) as RawEnvelope<DriveNode> | null;
    if (!res.ok || !json) {
      throw new ApiRequestError(res.status, json?.error?.code || 'UPLOAD_FAILED', json?.error?.message || 'Gagal mengunggah file');
    }
    return json.data;
  },
};

export const publicSharesApi = {
  get: (token: string, folderId?: string | null) => {
    const qs = folderId ? `?folderId=${encodeURIComponent(folderId)}` : '';
    return apiFetch<PublicShareContent>(`/api/v1/public/shares/${encodeURIComponent(token)}${qs}`, undefined, true);
  },
  unlock: (token: string, password: string) =>
    apiFetch<{ unlocked: boolean; expiresAt: string }>(
      `/api/v1/public/shares/${encodeURIComponent(token)}/unlock`,
      { method: 'POST', body: JSON.stringify({ password }) },
      true
    ),
  streamUrl: (token: string, nodeId?: string) =>
    `/api/v1/public/shares/${encodeURIComponent(token)}/stream${nodeId ? `?nodeId=${encodeURIComponent(nodeId)}` : ''}`,
  thumbnailUrl: (token: string, nodeId?: string) =>
    `/api/v1/public/shares/${encodeURIComponent(token)}/thumbnail${nodeId ? `?nodeId=${encodeURIComponent(nodeId)}` : ''}`,
  downloadUrl: (token: string, nodeId?: string) =>
    `/api/v1/public/shares/${encodeURIComponent(token)}/download${nodeId ? `?nodeId=${encodeURIComponent(nodeId)}` : ''}`,
  fetchPreviewText: async (token: string, nodeId?: string): Promise<{ text: string; truncated: boolean }> => {
    const qs = nodeId ? `?nodeId=${encodeURIComponent(nodeId)}` : '';
    const res = await fetch(`/api/v1/public/shares/${encodeURIComponent(token)}/preview-text${qs}`, {
      credentials: 'include',
      headers: { 'X-Requested-With': 'XMLHttpRequest' },
    });
    if (!res.ok) {
      throw new ApiRequestError(res.status, 'PREVIEW_FAILED', 'Tidak dapat memuat pratinjau teks.');
    }
    const text = await res.text();
    const truncated = res.headers.get('X-Preview-Truncated') === 'true';
    return { text, truncated };
  },
};

export const adminApi = {
  stats: () => apiFetch<ServerStats>('/api/v1/admin/stats'),
  listUsers: () => apiFetch<UserSummary[]>('/api/v1/admin/users'),
  createUser: (payload: {
    username: string;
    email: string;
    displayName: string;
    password: string;
    role: UserRole;
    quotaBytes: number;
  }) =>
    apiFetch<UserSummary>('/api/v1/admin/users', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateUser: (
    id: string,
    payload: {
      email?: string;
      displayName?: string;
      password?: string;
      role?: UserRole;
      quotaBytes?: number;
      isActive?: boolean;
      unlockAccount?: boolean;
    }
  ) =>
    apiFetch<UserSummary>(`/api/v1/admin/users/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteUser: (id: string) =>
    apiFetch<{ deleted: boolean }>(`/api/v1/admin/users/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  optimizeDatabase: () =>
    apiFetch<Record<string, unknown>>('/api/v1/admin/maintenance/optimize', {
      method: 'POST',
      body: JSON.stringify({}),
    }),
  backupDatabase: () =>
    apiFetch<BackupInfo>('/api/v1/admin/maintenance/backup', {
      method: 'POST',
      body: JSON.stringify({}),
    }),
  listInvites: () => apiFetch<FamilyInviteRecord[]>('/api/v1/admin/invites'),
  createInvite: (payload: { quotaBytes: number; maxUses: number; expiresInDays: number; note: string }) =>
    apiFetch<FamilyInviteRecord>('/api/v1/admin/invites', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateInvite: (id: string, payload: Partial<Pick<FamilyInviteRecord, 'quotaBytes' | 'maxUses' | 'expiresAt' | 'note' | 'isActive'>>) =>
    apiFetch<FamilyInviteRecord>(`/api/v1/admin/invites/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  listInviteRedemptions: (id: string) =>
    apiFetch<InviteRedemption[]>(`/api/v1/admin/invites/${encodeURIComponent(id)}/redemptions`),
  deleteInvite: (id: string) =>
    apiFetch<{ deleted: boolean }>(`/api/v1/admin/invites/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  listAuditLogs: (params: { action?: string; userId?: string; ip?: string; page?: number; pageSize?: number }) => {
    const sp = new URLSearchParams();
    if (params.action) sp.set('action', params.action);
    if (params.userId) sp.set('userId', params.userId);
    if (params.ip) sp.set('ip', params.ip);
    if (params.page) sp.set('page', String(params.page));
    if (params.pageSize) sp.set('pageSize', String(params.pageSize));
    const qs = sp.toString();
    return requestRaw<AuditLogRecord[]>(`/api/v1/admin/audit-logs${qs ? `?${qs}` : ''}`);
  },
};
