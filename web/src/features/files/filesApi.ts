import { apiClient, ApiError } from '../../api/apiClient';
import { getCachedLocale, translate } from '../../i18n';
import { formatDateTime, type DateFormatPreferences } from '../../utils/formatDate';
import type {
  ApiErrorEnvelope,
  FileItem,
  FolderContentsResponse,
  StorageStats,
} from '../../types/api';

export type ExtendedFileItem = FileItem;
export type ExtendedFolderContentsResponse = FolderContentsResponse;
export type FilesStorageStats = StorageStats;
export type DateFormatPrefs = Partial<DateFormatPreferences>;

export interface FilesRealtimePayload {
  type: string;
  data?: Record<string, unknown>;
}

export const FILES_REALTIME_EVENT = 'nexxa:realtime';

export function dispatchFilesRealtimeEvent(type: string, data?: Record<string, unknown>): void {
  window.dispatchEvent(
    new CustomEvent<FilesRealtimePayload>(FILES_REALTIME_EVENT, {
      detail: { type, data },
    })
  );
}

export interface UploadHandle {
  promise: Promise<FileItem>;
  abort: () => void;
}

function parseXhrError(xhr: XMLHttpRequest): ApiError {
  try {
    const parsed = JSON.parse(xhr.responseText) as Partial<ApiErrorEnvelope>;
    if (parsed?.error?.code && parsed?.error?.message) {
      return new ApiError(xhr.status, parsed.error.code, parsed.error.message, parsed.error.details);
    }
  } catch {
    // Fallback below
  }
  return new ApiError(
    xhr.status,
    'UPLOAD_FAILED',
    translate(getCachedLocale(), 'files.xhrUploadFailed', { status: xhr.status })
  );
}

/**
 * Streams a multipart file upload via XMLHttpRequest to expose real percentage progress
 * and cancellation. Transparently refreshes the JWT once on HTTP 401 before failing.
 */
export function uploadFileWithProgress(
  file: File,
  folderId: string | null,
  onProgress: (percent: number) => void
): UploadHandle {
  let activeXhr: XMLHttpRequest | null = null;
  let aborted = false;
  let rejectPendingRefresh: ((err: ApiError) => void) | null = null;

  const promise = new Promise<FileItem>((resolve, reject) => {
    const sendAttempt = (hasRefreshed: boolean, hasRetriedRotated: boolean) => {
      if (aborted) {
        reject(new ApiError(0, 'ABORTED', translate(getCachedLocale(), 'files.xhrAborted')));
        return;
      }

      const xhr = new XMLHttpRequest();
      activeXhr = xhr;

      const form = new FormData();
      if (folderId) {
        form.append('folder_id', folderId);
      }
      form.append('file', file, file.name);

      xhr.open('POST', '/api/v1/files/upload', true);
      xhr.withCredentials = true;

      const tokenUsed = apiClient.getAccessToken();
      if (tokenUsed) {
        xhr.setRequestHeader('Authorization', `Bearer ${tokenUsed}`);
      }

      xhr.upload.onprogress = (ev) => {
        if (ev.lengthComputable && ev.total > 0) {
          onProgress(Math.min(100, Math.round((ev.loaded / ev.total) * 100)));
        }
      };

      xhr.onload = () => {
        activeXhr = null;
        if (xhr.status >= 200 && xhr.status < 300) {
          onProgress(100);
          try {
            resolve(JSON.parse(xhr.responseText) as FileItem);
          } catch {
            reject(new ApiError(xhr.status, 'PARSE_ERROR', translate(getCachedLocale(), 'files.xhrParseError')));
          }
          return;
        }

        if (xhr.status === 401) {
          const latestToken = apiClient.getAccessToken();
          if (!hasRetriedRotated && !hasRefreshed && latestToken && latestToken !== tokenUsed) {
            onProgress(0);
            sendAttempt(false, true);
            return;
          }

          if (!hasRefreshed) {
            const initialError = parseXhrError(xhr);
            let settledByAbort = false;
            rejectPendingRefresh = (abortErr) => {
              settledByAbort = true;
              reject(abortErr);
            };

            void apiClient.refreshSession().then(
              (refreshed) => {
                rejectPendingRefresh = null;
                if (settledByAbort) return;
                if (aborted) {
                  reject(new ApiError(0, 'ABORTED', translate(getCachedLocale(), 'files.xhrAborted')));
                  return;
                }
                if (refreshed) {
                  onProgress(0);
                  sendAttempt(true, hasRetriedRotated);
                  return;
                }
                apiClient.triggerUnauthorized(apiClient.getLastUnauthorizedReason() ?? 'session_revoked');
                reject(initialError);
              },
              (err: unknown) => {
                rejectPendingRefresh = null;
                if (settledByAbort) return;
                if (aborted) {
                  reject(new ApiError(0, 'ABORTED', translate(getCachedLocale(), 'files.xhrAborted')));
                  return;
                }
                reject(
                  err instanceof ApiError
                    ? err
                    : new ApiError(0, 'NETWORK_ERROR', translate(getCachedLocale(), 'files.xhrNetworkError'))
                );
              }
            );
            return;
          }

          apiClient.triggerUnauthorized('session_revoked');
        }

        reject(parseXhrError(xhr));
      };

      xhr.onerror = () => {
        activeXhr = null;
        reject(new ApiError(0, 'NETWORK_ERROR', translate(getCachedLocale(), 'files.xhrNetworkError')));
      };
      xhr.onabort = () => {
        activeXhr = null;
        reject(new ApiError(0, 'ABORTED', translate(getCachedLocale(), 'files.xhrAborted')));
      };

      xhr.send(form);
    };

    sendAttempt(false, false);
  });

  return {
    promise,
    abort: () => {
      aborted = true;
      if (rejectPendingRefresh) {
        const fn = rejectPendingRefresh;
        rejectPendingRefresh = null;
        fn(new ApiError(0, 'ABORTED', translate(getCachedLocale(), 'files.xhrAborted')));
      }
      activeXhr?.abort();
    },
  };
}

export interface DownloadTicketResponse {
  ticket: string;
  expires_in_seconds: number;
  download_url: string;
}

export interface PreviewTicketResponse {
  ticket: string;
  expires_in_seconds: number;
  preview_url: string;
}

/**
 * Requests a short-lived (60s) cryptographic preview ticket bound to scope "preview"
 * or "trash_preview" so <video>, <audio>, and <iframe> can stream directly with HTTP Range
 * without buffering the file in browser RAM.
 */
export async function requestPreviewTicket(
  fileId: string,
  options?: { trashed?: boolean; signal?: AbortSignal }
): Promise<PreviewTicketResponse> {
  const endpoint = options?.trashed
    ? `/trash/files/${encodeURIComponent(fileId)}/preview-ticket`
    : `/files/${encodeURIComponent(fileId)}/preview-ticket`;
  const data = await apiClient.post<PreviewTicketResponse>(endpoint, undefined, {
    signal: options?.signal,
  });
  if (!data?.preview_url) {
    throw new ApiError(
      500,
      'INVALID_PREVIEW_TICKET',
      translate(getCachedLocale(), 'common.serverCommunicationError')
    );
  }
  return data;
}

/**
 * Requests a short-lived (60s) cryptographic download ticket and triggers a native
 * browser streaming download without buffering the file in browser RAM.
 */
export async function downloadAuthenticatedFile(file: Pick<FileItem, 'id' | 'name'>): Promise<void> {
  const data = await apiClient.post<DownloadTicketResponse>(
    `/files/${encodeURIComponent(file.id)}/download-ticket`
  );
  if (!data?.download_url) {
    throw new ApiError(
      500,
      'INVALID_DOWNLOAD_TICKET',
      translate(getCachedLocale(), 'common.serverCommunicationError')
    );
  }

  const a = document.createElement('a');
  a.href = data.download_url;
  a.download = file.name;
  a.rel = 'noopener noreferrer';
  document.body.appendChild(a);
  try {
    a.click();
  } finally {
    a.remove();
  }
}

/**
 * Fetches an authenticated file thumbnail as a Blob URL so JWT headers travel cleanly.
 * Callers must revoke the returned object URL when unmounting or swapping versions.
 */
export async function fetchFileThumbnailBlobUrl(
  fileId: string,
  version?: number,
  signal?: AbortSignal
): Promise<string> {
  const qs = version !== undefined && version > 0 ? `?v=${encodeURIComponent(String(version))}` : '';
  const res = await apiClient.fetchRaw(`/files/${fileId}/thumbnail${qs}`, { signal });
  const blob = await res.blob();
  return URL.createObjectURL(blob);
}

export function formatDateWithPrefs(iso: string, prefs?: DateFormatPrefs): string {
  return formatDateTime(iso, prefs);
}

export function formatBytes(bytes: number | null | undefined): string {
  if (bytes == null || Number.isNaN(bytes)) return '—';
  if (bytes < 1024) return `${bytes} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let val = bytes / 1024;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val.toFixed(val >= 10 ? 1 : 2)} ${units[idx]}`;
}

export function daysUntil(iso: string): number {
  const diff = new Date(iso).getTime() - Date.now();
  return Math.max(0, Math.ceil(diff / (24 * 60 * 60 * 1000)));
}

const MIME_TYPE_LABELS: Record<string, string> = {
  'audio/mpeg': 'MP3',
  'audio/mp3': 'MP3',
  'audio/ogg': 'OGG',
  'audio/wav': 'WAV',
  'audio/x-wav': 'WAV',
  'audio/flac': 'FLAC',
  'audio/mp4': 'M4A',
  'audio/webm': 'WEBM',
  'video/mp4': 'MP4',
  'video/webm': 'WEBM',
  'video/quicktime': 'MOV',
  'video/x-matroska': 'MKV',
  'image/jpeg': 'JPG',
  'image/png': 'PNG',
  'image/gif': 'GIF',
  'image/webp': 'WEBP',
  'image/svg+xml': 'SVG',
  'image/avif': 'AVIF',
  'application/pdf': 'PDF',
  'application/json': 'JSON',
  'application/zip': 'ZIP',
  'application/gzip': 'GZ',
  'application/x-tar': 'TAR',
  'application/x-7z-compressed': '7Z',
  'application/vnd.rar': 'RAR',
  'application/msword': 'DOC',
  'application/vnd.openxmlformats-officedocument.wordprocessingml.document': 'DOCX',
  'application/vnd.ms-excel': 'XLS',
  'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet': 'XLSX',
  'application/vnd.ms-powerpoint': 'PPT',
  'application/vnd.openxmlformats-officedocument.presentationml.presentation': 'PPTX',
  'text/plain': 'TXT',
  'text/markdown': 'MD',
  'text/csv': 'CSV',
  'text/html': 'HTML',
  'text/css': 'CSS',
  'text/javascript': 'JS',
  'application/javascript': 'JS',
  'application/xml': 'XML',
  'text/xml': 'XML',
  'application/x-yaml': 'YAML',
  'text/yaml': 'YAML',
};

/**
 * Returns a concise human-readable file type label based on the file's extension
 * or detected MIME type (e.g. "MP3", "TXT", "JSON", "PDF", "PNG").
 */
export function getFileTypeLabel(file: { name: string; mime_type?: string | null }, locale?: string): string {
  const trimmed = (file.name ?? '').trim();
  const lastDot = trimmed.lastIndexOf('.');
  if (lastDot > 0 && lastDot < trimmed.length - 1) {
    const ext = trimmed.slice(lastDot + 1).replace(/[^a-zA-Z0-9+-]/g, '');
    if (ext.length > 0 && ext.length <= 10) {
      return ext.toUpperCase();
    }
  } else if (lastDot === 0 && trimmed.length > 1) {
    // Dotfiles like .env, .gitignore
    const dotExt = trimmed.slice(1).replace(/[^a-zA-Z0-9+-]/g, '');
    if (dotExt.length > 0 && dotExt.length <= 12) {
      return dotExt.toUpperCase();
    }
  }

  const rawMime = (file.mime_type ?? '').split(';')[0].trim().toLowerCase();
  if (rawMime && MIME_TYPE_LABELS[rawMime]) {
    return MIME_TYPE_LABELS[rawMime];
  }
  if (rawMime.includes('/')) {
    const sub = rawMime.split('/')[1].replace(/^x-/, '').split('+')[0].trim();
    if (sub && sub !== 'octet-stream' && sub.length <= 10) {
      return sub.toUpperCase();
    }
  }

  return translate(locale ?? getCachedLocale(), 'files.fallbackFileType');
}
