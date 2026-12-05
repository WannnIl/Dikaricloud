import { getLanguage } from '../language.ts';

const englishErrors: Record<string, string> = {
  ACCOUNT_DISABLED: 'This account is disabled.',
  ACCOUNT_LOCKED: 'This account is temporarily locked. Try again later or contact your administrator.',
  ADMIN_REQUIRED: 'Administrator access is required.',
  ARCHIVE_BUSY: 'The server is preparing other archives. Try again shortly.',
  BAD_REQUEST: 'Check the submitted values and try again.',
  BATCH_TOO_LARGE: 'The upload batch exceeds the server limit.',
  BINARY_FILE: 'A binary file cannot be previewed as text.',
  CHUNK_READ_ERROR: 'Could not read the upload chunk.',
  CSRF_REJECTED: 'The request was blocked by cross-origin protection.',
  DUPLICATE_USER: 'That username or email is already in use.',
  EMPTY_RESPONSE: 'The server returned an empty response.',
  EMPTY_SELECTION: 'Select at least one item.',
  FORBIDDEN: 'You do not have permission to do this.',
  INTERNAL_ERROR: 'An internal server error occurred.',
  INVALID_BATCH: 'The upload batch is invalid.',
  INVALID_CHUNK_INDEX: 'The upload chunk index is invalid.',
  INVALID_DUPLICATES: 'The duplicate selection is invalid.',
  INVALID_JSON: 'The request body is invalid.',
  INVALID_MULTIPART: 'The uploaded form could not be read.',
  INVALID_TOTP: 'Enter a valid authenticator or recovery code.',
  INVITE_INVALID: 'This invitation is invalid or expired.',
  MISSING_FILE: 'Select a file to upload.',
  NAME_CONFLICT: 'An item with this name already exists.',
  NODE_CHANGED: 'This item has changed. Refresh and try again.',
  NOT_A_FILE: 'This action requires a file.',
  NOT_FOUND: 'The requested item could not be found.',
  OPERATION_DENIED: 'This action is not allowed.',
  PASSWORD_BUSY: 'The server is checking other passwords. Try again shortly.',
  PATH_DENIED: 'Access to this path was denied.',
  PATH_TRAVERSAL_BLOCKED: 'Access to this path was denied.',
  PREVIEW_FAILED: 'Could not load the text preview.',
  QUOTA_EXCEEDED: 'There is not enough storage space or quota.',
  RATE_LIMITED: 'Too many attempts. Wait a moment and try again.',
  SHARED_COPY_PARTIAL: 'Some items were copied. Try again to copy the remaining items.',
  SHARED_COPY_UNSUPPORTED: 'Update the Dikaricloud backend to copy shared items.',
  SHARE_DOWNLOAD_LIMIT_REACHED: 'This link has reached its download limit.',
  SHARE_EXPIRED: 'This share link has expired.',
  SHARE_PASSWORD_REQUIRED: 'Enter the password for this share link.',
  SHARE_PERMISSION_DENIED: 'You do not have permission to change this shared item.',
  SHARE_VIEW_ONLY: 'This link is view-only.',
  TOTP_ALREADY_ENABLED: 'Two-factor authentication is already enabled.',
  UNAUTHORIZED: 'Sign in again to continue.',
  UNSAFE_INLINE_MEDIA: 'This file cannot be opened in the browser.',
  UNSUPPORTED_TEXT_PREVIEW: 'Text preview is unavailable for this file type.',
  TRANSFER_CONFLICT_UNSUPPORTED: 'A name is already in use. Update the Dikaricloud backend to choose Keep both or Replace files.',
  UPLOAD_BUSY: 'The server is receiving other uploads. Try again shortly.',
  UPLOAD_FAILED: 'Could not upload the file.',
  VALIDATION_ERROR: 'Check the submitted values and try again.',
  WRONG_CURRENT_PASSWORD: 'The current password is incorrect.',
  WRONG_PASSWORD: 'Enter the correct current password.',
};

export function apiErrorMessage(status: number, code: string, original: string, path?: string) {
  if (getLanguage() === 'id') return original;
  if (status === 401 && path === '/api/v1/auth/login') {
    return original === 'kode 2FA atau kode pemulihan tidak valid'
      ? englishErrors.INVALID_TOTP : 'Incorrect username, email, or password.';
  }
  if (status === 401 && path?.endsWith('/unlock')) return 'The share password is incorrect.';
  if (original === 'kode 2FA atau kode pemulihan tidak valid') return englishErrors.INVALID_TOTP;
  return Object.hasOwn(englishErrors, code) ? englishErrors[code] : 'Request failed (HTTP ' + status + ').';
}
