export type UserRole = 'ADMIN' | 'USER';

export interface User {
  id: string;
  username: string;
  email: string;
  displayName: string;
  role: UserRole;
  quotaBytes: number; // 0 = unlimited
  usedBytes: number;
  isActive: boolean;
  totpEnabled: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface SessionInfo {
  id: string;
  ipAddress: string;
  userAgent: string;
  expiresAt: string;
  createdAt: string;
  isCurrent: boolean;
}

export interface PaginationMeta {
  page: number;
  pageSize: number;
  totalItems: number;
  totalPages: number;
}

export type NodeType = 'FILE' | 'FOLDER';

export interface DriveNode {
  folderCover?: {
    id: string;
    name: string;
    updatedAt: string;
    mimeType?: string;
    ready: boolean;
    isSafeStream?: boolean;
  };
  id: string;
  userId: string;
  parentId: string | null;
  name: string;
  type: NodeType;
  relPath: string;
  sizeBytes: number;
  mimeType: string;
  extension: string;
  sha256: string;
  isStarred: boolean;
  thumbStatus: 'NONE' | 'PENDING' | 'READY' | 'FAILED';
  hasThumbnail: boolean;
  isShared: boolean;
  isSafeStream: boolean;
  isTextPreviewable: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface Breadcrumb {
  id: string;
  name: string;
}

export interface NodeListResult {
  items: DriveNode[];
  breadcrumbs: Breadcrumb[];
  currentFolder: DriveNode | null;
}

export interface UploadSessionStatus {
  uploadId: string;
  fileName: string;
  targetParentId: string | null;
  totalSize: number;
  chunkSize: number;
  totalChunks: number;
  uploadedChunks: number[];
  progressPct: number;
  resumed: boolean;
  expiresAt: string;
}

export interface TrashItem {
  id: string;
  name: string;
  type: NodeType;
  sizeBytes: number;
  mimeType: string;
  extension: string;
  origParentId: string | null;
  origPath: string;
  trashedAt: string;
  updatedAt?: string;
  hasThumbnail?: boolean;
  isSafeStream?: boolean;
  isTextPreviewable?: boolean;
  folderCover?: DriveNode['folderCover'];
}

export type SharePermission = 'VIEW_ONLY' | 'ALLOW_DOWNLOAD';

export interface ShareRecord {
  id: string;
  token: string;
  nodeId: string;
  nodeName: string;
  nodeType: NodeType;
  sizeBytes: number;
  mimeType?: string;
  extension?: string;
  hasThumbnail?: boolean;
  isSafeStream?: boolean;
  isTextPreviewable?: boolean;
  nodeUpdatedAt?: string;
  folderCover?: DriveNode['folderCover'];
  hasPassword: boolean;
  permission: SharePermission;
  expiresAt: string | null;
  isExpired: boolean;
  maxDownloads: number;
  downloadCount: number;
  accessCount: number;
  isActive: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface PublicShareInfo {
  token: string;
  name: string;
  type: NodeType;
  permission: SharePermission;
  hasPassword: boolean;
  expiresAt: string | null;
  maxDownloads: number;
  downloadCount: number;
}

export interface PublicNodeItem {
  id: string;
  name: string;
  type: NodeType;
  sizeBytes: number;
  mimeType: string;
  extension: string;
  hasThumbnail: boolean;
  isSafeStream: boolean;
  isTextPreviewable: boolean;
  updatedAt: string;
}

export type PublicShareContent =
  | { requiresPassword: true; share: { hasPassword: true } }
  | {
      requiresPassword: false;
      share: PublicShareInfo;
      rootNode?: PublicNodeItem;
      currentFolder?: PublicNodeItem;
      breadcrumbs?: Breadcrumb[];
      items?: PublicNodeItem[];
    };

export interface DiskUsage {
  totalBytes: number;
  freeBytes: number;
  usedBytes: number;
}

export interface UserSummary extends User {
  isLocked: boolean;
  fileCount: number;
  folderCount: number;
  shareCount: number;
}

export interface DuplicateGroup {
  sha256: string;
  sizeBytes: number;
  count: number;
  wastedBytes: number;
  files: DriveNode[];
}

export interface BackupInfo {
  name: string;
  sizeBytes: number;
  createdAt: string;
}

export interface RecentSystemFile {
  id: string;
  name: string;
  sizeBytes: number;
  mimeType: string;
  ownerId: string;
  ownerUsername: string;
  updatedAt: string;
}

export interface ServerStats {
  disk: DiskUsage;
  totalUsers: number;
  activeUsers: number;
  totalFiles: number;
  totalFolders: number;
  trashedItems: number;
  activeShares: number;
  totalDriveUsedBytes: number;
  totalTrashBytes: number;
  totalAllocatedQuotaBytes: number;
  smartDedupEnabled: boolean;
  duplicateSavingsBytes: number;
  backups: BackupInfo[];
  users: UserSummary[];
  recentFiles: RecentSystemFile[];
}

export interface AuditLogRecord {
  id: number;
  actorUserId: string | null;
  actorUsername: string | null;
  action: string;
  targetType: string;
  targetId: string;
  ipAddress: string;
  userAgent: string;
  metadata: Record<string, unknown>;
  createdAt: string;
}

export interface StoragePoolInfo {
  diskTotalBytes: number;
  diskFreeBytes: number;
  userUsedBytes: number;
  otherMembersBytes: number;
  totalFamilyUsedBytes: number;
  userQuotaCapBytes: number;
  effectiveLimitBytes: number;
  effectiveFreeBytes: number;
}

export interface InvitePublicInfo {
  code: string;
  note: string;
  quotaBytes: number;
  expiresAt: string;
}

export interface FamilyInviteRecord {
  id: string;
  code: string;
  quotaBytes: number;
  maxUses: number;
  usedCount: number;
  expiresAt: string;
  isExpired: boolean;
  isActive: boolean;
  note: string;
  createdAt: string;
}

export interface InviteRedemption {
  userId: string;
  username: string;
  displayName: string;
  registeredAt: string;
  accountExists: boolean;
}

export interface FamilyMemberOption {
  id: string;
  username: string;
  displayName: string;
}

export type InternalSharePermission = 'VIEWER' | 'EDITOR';

export interface InternalShareRecord {
  id: string;
  nodeId: string;
  nodeName: string;
  nodeType: NodeType;
  ownerId: string;
  recipientId: string | null;
  recipientUsername: string | null;
  recipientDisplayName: string | null;
  isFamilyWide: boolean;
  permission: InternalSharePermission;
  createdAt: string;
  updatedAt: string;
}

export interface SharedWithMeItem {
  shareId: string;
  permission: InternalSharePermission;
  isFamilyWide: boolean;
  ownerId: string;
  ownerUsername: string;
  ownerDisplayName: string;
  sharedAt: string;
  node: DriveNode;
}

export interface SharedWithMeBrowseResult {
  shareId: string;
  permission: InternalSharePermission;
  ownerUsername: string;
  ownerDisplayName: string;
  rootNode: DriveNode;
  currentFolder: DriveNode;
  breadcrumbs: Breadcrumb[];
  items: DriveNode[];
}
