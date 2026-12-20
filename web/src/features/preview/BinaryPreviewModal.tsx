import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import {
  Download,
  ZoomIn,
  ZoomOut,
  RotateCcw,
  RefreshCw,
  Maximize2,
  Minimize2,
  Folder as FolderIcon,
  Archive,
  AlertTriangle,
} from 'lucide-react';
import { apiClient, ApiError } from '../../api/apiClient';
import { Modal } from '../../components/ui/Modal';
import { Button } from '../../components/ui/Button';
import { Badge, Spinner } from '../../components/ui/Badge';
import { useOptionalToast } from '../../components/ui/Toast';
import { FileTypeIcon } from '../../components/icons/FileTypeIcon';
import {
  extractExtension,
  getHumanFileTypeLabel,
  getNativePreviewKind,
} from '../../components/icons/fileTypeCatalog';
import { downloadAuthenticatedFile, formatBytes, requestPreviewTicket } from '../files/filesApi';
import { translate, useI18n } from '../../i18n';
import type { FileContentResponse, FileItem, ZipEntriesResponse } from '../../types/api';

export interface PreviewFileTarget {
  id: string;
  name: string;
  mime_type: string;
  size_bytes: number;
  is_plain_text?: boolean;
  is_previewable?: boolean;
}

interface BinaryPreviewModalProps {
  file: (FileItem | PreviewFileTarget) | null;
  onClose: () => void;
  customPreviewPath?: string;
  customContentPath?: string;
  hideDownload?: boolean;
}

const MAX_MARKDOWN_PREVIEW_BYTES = 500 * 1024;
const MAX_CSV_PREVIEW_ROWS = 500;
const MAX_CONSECUTIVE_MEDIA_RETRIES = 1;
const MEDIA_TICKET_RENEW_COOLDOWN_MS = 2000;

interface ParsedDelimitedTable {
  rows: string[][];
  truncated: boolean;
}

function parseDelimitedText(input: string, delimiter: ',' | '\t'): ParsedDelimitedTable {
  const rows: string[][] = [];
  let row: string[] = [];
  let cell = '';
  let inQuotes = false;
  let truncated = false;

  for (let i = 0; i < input.length; i++) {
    const ch = input[i];
    if (inQuotes) {
      if (ch === '"') {
        if (input[i + 1] === '"') {
          cell += '"';
          i += 1;
        } else {
          inQuotes = false;
        }
      } else {
        cell += ch;
      }
      continue;
    }

    if (ch === '"') {
      inQuotes = true;
    } else if (ch === delimiter) {
      row.push(cell);
      cell = '';
    } else if (ch === '\r' || ch === '\n') {
      if (ch === '\r' && input[i + 1] === '\n') {
        i += 1;
      }
      row.push(cell);
      cell = '';
      if (row.some((c) => c.length > 0)) {
        rows.push(row);
        if (rows.length >= MAX_CSV_PREVIEW_ROWS) {
          truncated = i < input.length - 1;
          row = [];
          break;
        }
      }
      row = [];
    } else {
      cell += ch;
    }
  }

  if (!truncated && (cell.length > 0 || row.length > 0)) {
    row.push(cell);
    if (row.some((c) => c.length > 0)) {
      rows.push(row);
    }
  }

  return { rows, truncated };
}

function formatJsonPretty(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

function preventDragStart(e: React.DragEvent): void {
  e.preventDefault();
}

function isPreviewNotSupportedError(err: unknown): boolean {
  return err instanceof ApiError && (err.status === 415 || err.code === 'PREVIEW_NOT_SUPPORTED');
}

export function BinaryPreviewModal({
  file,
  onClose,
  customPreviewPath,
  customContentPath,
  hideDownload = false,
}: BinaryPreviewModalProps) {
  const [objectUrl, setObjectUrl] = useState<string | null>(null);
  const [streamUrl, setStreamUrl] = useState<string | null>(null);
  const [textContent, setTextContent] = useState<string | null>(null);
  const [fontFamily, setFontFamily] = useState<string | null>(null);
  const [zipData, setZipData] = useState<ZipEntriesResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [unsupportedByServer, setUnsupportedByServer] = useState(false);
  const [zoom, setZoom] = useState(1);
  const [maximized, setMaximized] = useState(false);
  const [reloadNonce, setReloadNonce] = useState(0);
  const [ticketExpiring, setTicketExpiring] = useState(false);
  const [mediaLoadFailed, setMediaLoadFailed] = useState(false);
  const { t, locale, language } = useI18n();
  const toast = useOptionalToast();

  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  const localeRef = useRef(locale);
  localeRef.current = locale;

  const activeFileIdRef = useRef<string | null>(file?.id ?? null);
  activeFileIdRef.current = file?.id ?? null;

  const mediaRetryCountRef = useRef(0);
  const mediaLastRenewAtRef = useRef(0);
  const mediaRenewingRef = useRef(false);
  const mediaRenewAbortRef = useRef<AbortController | null>(null);
  const pendingMediaRestoreRef = useRef<{ currentTime: number; wasPlaying: boolean } | null>(null);
  const ticketExpiryTimerRef = useRef<number | null>(null);

  const clearTicketExpiryTimer = useCallback(() => {
    if (ticketExpiryTimerRef.current !== null) {
      window.clearTimeout(ticketExpiryTimerRef.current);
      ticketExpiryTimerRef.current = null;
    }
  }, []);

  const scheduleTicketExpiryWarning = useCallback(
    (expiresInSeconds?: number) => {
      clearTicketExpiryTimer();
      setTicketExpiring(false);
      if (
        typeof expiresInSeconds !== 'number' ||
        !Number.isFinite(expiresInSeconds) ||
        expiresInSeconds <= 0
      ) {
        return;
      }
      const leadSeconds = Math.min(60, Math.max(1, Math.floor(expiresInSeconds * 0.1)));
      const delayMs = Math.max(1000, Math.round((expiresInSeconds - leadSeconds) * 1000));
      ticketExpiryTimerRef.current = window.setTimeout(() => {
        ticketExpiryTimerRef.current = null;
        setTicketExpiring(true);
      }, delayMs);
    },
    [clearTicketExpiryTimer]
  );

  const handleRetry = useCallback(() => {
    clearTicketExpiryTimer();
    mediaRenewAbortRef.current?.abort();
    mediaRenewAbortRef.current = null;
    mediaRetryCountRef.current = 0;
    mediaLastRenewAtRef.current = 0;
    mediaRenewingRef.current = false;
    pendingMediaRestoreRef.current = null;
    setTicketExpiring(false);
    setMediaLoadFailed(false);
    setError(null);
    setReloadNonce((n) => n + 1);
  }, [clearTicketExpiryTimer]);

  const previewKind = file ? getNativePreviewKind(file.name, file.mime_type, file.is_plain_text) : null;
  const isTrashed = Boolean(customPreviewPath?.startsWith('/trash/files/'));
  const canPreview = Boolean(
    file &&
      (previewKind === 'zip' ||
        (previewKind === 'text' && file.is_plain_text !== false) ||
        (previewKind !== null && previewKind !== 'text' && file.is_previewable !== false))
  );
  const ext = file ? extractExtension(file.name) : '';

  useEffect(() => {
    setMaximized(false);
    setZoom(1);
    setUnsupportedByServer(false);
    setTicketExpiring(false);
    setMediaLoadFailed(false);
    clearTicketExpiryTimer();
    mediaRenewAbortRef.current?.abort();
    mediaRenewAbortRef.current = null;
    mediaRetryCountRef.current = 0;
    mediaLastRenewAtRef.current = 0;
    mediaRenewingRef.current = false;
    pendingMediaRestoreRef.current = null;
  }, [file?.id, clearTicketExpiryTimer]);

  useEffect(() => {
    return () => {
      clearTicketExpiryTimer();
      mediaRenewAbortRef.current?.abort();
      mediaRenewAbortRef.current = null;
    };
  }, [clearTicketExpiryTimer]);

  useEffect(() => {
    if (!file) {
      setObjectUrl(null);
      setStreamUrl(null);
      setTextContent(null);
      setFontFamily(null);
      setZipData(null);
      setError(null);
      setUnsupportedByServer(false);
      setLoading(false);
      return;
    }

    const controller = new AbortController();
    let cancelled = false;
    let createdUrl: string | null = null;
    let loadedFontFace: FontFace | null = null;

    setLoading(true);
    setError(null);
    setUnsupportedByServer(false);
    setObjectUrl(null);
    setStreamUrl(null);
    setTextContent(null);
    setFontFamily(null);
    setZipData(null);
    setZoom(1);

    if (!canPreview || previewKind === null) {
      setLoading(false);
      onCloseRef.current();
      return () => {
        cancelled = true;
        controller.abort();
      };
    }

    if (previewKind === 'text') {
      const contentPath = customContentPath ?? `/files/${file.id}/content`;
      apiClient
        .get<FileContentResponse>(contentPath, { signal: controller.signal })
        .then((res) => {
          if (cancelled) return;
          setTextContent(res.content ?? '');
        })
        .catch((err) => {
          if (cancelled || controller.signal.aborted) return;
          if (isPreviewNotSupportedError(err)) {
            setUnsupportedByServer(true);
            onCloseRef.current();
            return;
          }
          setError(err instanceof ApiError ? err.message : translate(localeRef.current, 'preview.loadError'));
        })
        .finally(() => {
          if (!cancelled) setLoading(false);
        });

      return () => {
        cancelled = true;
        controller.abort();
      };
    }

    if (previewKind === 'zip') {
      const zipPath = customPreviewPath?.startsWith('/trash/files/')
        ? `/trash/files/${file.id}/zip-entries`
        : `/files/${file.id}/zip-entries`;
      apiClient
        .get<ZipEntriesResponse>(zipPath, { signal: controller.signal })
        .then((res) => {
          if (cancelled) return;
          setZipData({
            entries: res.entries ?? [],
            truncated: Boolean(res.truncated),
            total_entries: typeof res.total_entries === 'number' ? res.total_entries : (res.entries?.length ?? 0),
          });
        })
        .catch((err) => {
          if (cancelled || controller.signal.aborted) return;
          if (isPreviewNotSupportedError(err)) {
            setUnsupportedByServer(true);
            onCloseRef.current();
            return;
          }
          setError(err instanceof ApiError ? err.message : translate(localeRef.current, 'preview.zipReadError'));
        })
        .finally(() => {
          if (!cancelled) setLoading(false);
        });

      return () => {
        cancelled = true;
        controller.abort();
      };
    }

    const previewPath = customPreviewPath ?? `/files/${file.id}/preview`;

    if (previewKind === 'font') {
      apiClient
        .fetchRaw(previewPath, { signal: controller.signal })
        .then((res) => res.arrayBuffer())
        .then(async (buffer) => {
          if (cancelled) return;
          if (typeof FontFace !== 'function' || !document.fonts) {
            setError(translate(localeRef.current, 'preview.fontUnsupported'));
            return;
          }
          const family = `NexxaPreviewFont_${file.id.replace(/[^a-zA-Z0-9]/g, '')}_${Date.now()}`;
          const face = new FontFace(family, buffer);
          const loaded = await face.load();
          if (cancelled) return;
          loadedFontFace = loaded;
          document.fonts.add(loaded);
          setFontFamily(family);
        })
        .catch((err) => {
          if (cancelled || controller.signal.aborted) return;
          if (isPreviewNotSupportedError(err)) {
            setUnsupportedByServer(true);
            onCloseRef.current();
            return;
          }
          setError(err instanceof ApiError ? err.message : translate(localeRef.current, 'preview.fontLoadError'));
        })
        .finally(() => {
          if (!cancelled) setLoading(false);
        });

      return () => {
        cancelled = true;
        controller.abort();
        if (loadedFontFace && document.fonts) {
          document.fonts.delete(loadedFontFace);
        }
      };
    }

    // Real HTTP streaming (Range 206) for video, audio, and PDF via short-lived scoped preview tickets.
    // Never buffers the file in browser RAM via res.blob() or falls back silently.
    if (previewKind === 'video' || previewKind === 'audio' || previewKind === 'pdf') {
      requestPreviewTicket(file.id, { trashed: isTrashed, signal: controller.signal })
        .then((res) => {
          if (cancelled) return;
          setStreamUrl(res.preview_url);
          setMediaLoadFailed(false);
          scheduleTicketExpiryWarning(res.expires_in_seconds);
        })
        .catch((err) => {
          if (cancelled || controller.signal.aborted) return;
          if (isPreviewNotSupportedError(err)) {
            setUnsupportedByServer(true);
            onCloseRef.current();
            return;
          }
          setError(err instanceof ApiError ? err.message : translate(localeRef.current, 'preview.loadError'));
        })
        .finally(() => {
          if (!cancelled) setLoading(false);
        });

      return () => {
        cancelled = true;
        controller.abort();
        clearTicketExpiryTimer();
        mediaRenewAbortRef.current?.abort();
        mediaRenewAbortRef.current = null;
        mediaRenewingRef.current = false;
        pendingMediaRestoreRef.current = null;
      };
    }

    // Native blob previews: image, svg
    apiClient
      .fetchRaw(previewPath, { signal: controller.signal })
      .then((res) => res.blob())
      .then((blob) => {
        if (cancelled) return;
        createdUrl = URL.createObjectURL(blob);
        setObjectUrl(createdUrl);
      })
      .catch((err) => {
        if (cancelled || controller.signal.aborted) return;
        if (isPreviewNotSupportedError(err)) {
          setUnsupportedByServer(true);
          onCloseRef.current();
          return;
        }
        setError(err instanceof ApiError ? err.message : translate(localeRef.current, 'preview.loadError'));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
      controller.abort();
      if (createdUrl) {
        URL.revokeObjectURL(createdUrl);
      }
    };
  }, [
    file,
    customPreviewPath,
    customContentPath,
    previewKind,
    canPreview,
    isTrashed,
    reloadNonce,
    scheduleTicketExpiryWarning,
    clearTicketExpiryTimer,
  ]);

  const handleMediaError = useCallback(
    (e: React.SyntheticEvent<HTMLMediaElement>) => {
      if (!file || (previewKind !== 'video' && previewKind !== 'audio')) return;
      if (mediaRenewingRef.current) return;
      if (mediaRetryCountRef.current >= MAX_CONSECUTIVE_MEDIA_RETRIES) {
        setMediaLoadFailed(true);
        return;
      }

      const now = Date.now();
      if (
        mediaLastRenewAtRef.current > 0 &&
        now - mediaLastRenewAtRef.current < MEDIA_TICKET_RENEW_COOLDOWN_MS
      ) {
        return;
      }

      const el = e.currentTarget;
      const savedTime = Number.isFinite(el.currentTime) ? el.currentTime : 0;
      const wasPlaying = !el.paused && !el.ended;
      const targetFileId = file.id;

      mediaRetryCountRef.current += 1;
      mediaLastRenewAtRef.current = now;
      mediaRenewingRef.current = true;
      pendingMediaRestoreRef.current = { currentTime: savedTime, wasPlaying };

      mediaRenewAbortRef.current?.abort();
      const controller = new AbortController();
      mediaRenewAbortRef.current = controller;

      void requestPreviewTicket(targetFileId, { trashed: isTrashed, signal: controller.signal })
        .then((res) => {
          if (controller.signal.aborted || activeFileIdRef.current !== targetFileId) return;
          setStreamUrl(res.preview_url);
          setMediaLoadFailed(false);
          scheduleTicketExpiryWarning(res.expires_in_seconds);
        })
        .catch((err) => {
          if (controller.signal.aborted || activeFileIdRef.current !== targetFileId) return;
          pendingMediaRestoreRef.current = null;
          if (isPreviewNotSupportedError(err)) {
            setUnsupportedByServer(true);
            onCloseRef.current();
            return;
          }
          setError(err instanceof ApiError ? err.message : translate(localeRef.current, 'preview.loadError'));
        })
        .finally(() => {
          if (mediaRenewAbortRef.current === controller) {
            mediaRenewAbortRef.current = null;
          }
          mediaRenewingRef.current = false;
        });
    },
    [file, previewKind, isTrashed, scheduleTicketExpiryWarning]
  );

  const handleMediaLoadedMetadata = useCallback((e: React.SyntheticEvent<HTMLMediaElement>) => {
    const pending = pendingMediaRestoreRef.current;
    if (!pending) return;
    pendingMediaRestoreRef.current = null;

    const el = e.currentTarget;
    if (pending.currentTime > 0) {
      try {
        el.currentTime = pending.currentTime;
      } catch {
        // Ignore seek failures if duration/seekable range isn't available yet
      }
    }
    if (pending.wasPlaying) {
      try {
        const playPromise = el.play?.();
        if (playPromise && typeof playPromise.catch === 'function') {
          void playPromise.catch(() => {
            // Ignore autoplay policy rejections
          });
        }
      } catch {
        // Ignore play() errors in environments without media playback
      }
    }
  }, []);

  const handleMediaPlaybackReady = useCallback(() => {
    mediaRetryCountRef.current = 0;
    setMediaLoadFailed(false);
  }, []);

  const parsedCsv = useMemo(() => {
    if (previewKind !== 'text' || textContent === null) return null;
    if (ext !== 'csv' && ext !== 'tsv') return null;
    return parseDelimitedText(textContent, ext === 'tsv' ? '\t' : ',');
  }, [previewKind, textContent, ext]);

  const formattedJson = useMemo(() => {
    if (previewKind !== 'text' || textContent === null || ext !== 'json') return null;
    return formatJsonPretty(textContent);
  }, [previewKind, textContent, ext]);

  if (!file || !canPreview || unsupportedByServer) return null;

  const isImage = previewKind === 'image' || previewKind === 'svg';
  const isPdf = previewKind === 'pdf';
  const isAudio = previewKind === 'audio';
  const isVideo = previewKind === 'video';
  const isText = previewKind === 'text' && textContent !== null;
  const isFont = previewKind === 'font' && fontFamily !== null;
  const isZip = previewKind === 'zip' && zipData !== null;
  const isMarkdown = isText && (ext === 'md' || ext === 'markdown');
  const isMarkdownTooLarge = isMarkdown && (textContent?.length ?? 0) > MAX_MARKDOWN_PREVIEW_BYTES;

  const humanType = getHumanFileTypeLabel(file.name, file.mime_type, file.is_plain_text, language);
  const description = `${humanType} · ${formatBytes(file.size_bytes)}`;

  const maximizeButton = (
    <button
      type="button"
      onClick={() => setMaximized((v) => !v)}
      aria-label={maximized ? t('preview.restoreSize') : t('preview.maximize')}
      title={maximized ? t('preview.restoreSize') : t('preview.maximize')}
      className="p-1.5 rounded-lg cursor-pointer hover:opacity-80 border-0"
      style={{ color: 'var(--text-muted)', backgroundColor: 'var(--bg-subtle)' }}
    >
      {maximized ? (
        <Minimize2 className="h-4 w-4" strokeWidth={1.75} />
      ) : (
        <Maximize2 className="h-4 w-4" strokeWidth={1.75} />
      )}
    </button>
  );

  return (
    <Modal
      open={Boolean(file)}
      onClose={onClose}
      title={file.name}
      description={description}
      maxWidth="max-w-4xl"
      fullScreen={maximized}
      headerActions={maximizeButton}
    >
      <div className={`flex flex-col gap-3 ${maximized ? 'flex-1 min-h-0 h-full' : ''}`}>
        <div className="flex flex-wrap items-center justify-between gap-2 shrink-0">
          <div className="flex items-center gap-2">
            <Badge tone="neutral">{t('preview.readOnly')}</Badge>
            {isImage && objectUrl && (
              <div className="flex items-center gap-1">
                <Button
                  variant="secondary"
                  size="sm"
                  aria-label={t('preview.zoomOut')}
                  onClick={() => setZoom((z) => Math.max(0.5, Number((z - 0.25).toFixed(2))))}
                >
                  <ZoomOut className="h-3.5 w-3.5" strokeWidth={1.75} />
                </Button>
                <span className="text-xs px-1.5 font-mono tabular-nums" style={{ color: 'var(--text-secondary)' }}>
                  {Math.round(zoom * 100)}%
                </span>
                <Button
                  variant="secondary"
                  size="sm"
                  aria-label={t('preview.zoomIn')}
                  onClick={() => setZoom((z) => Math.min(3, Number((z + 0.25).toFixed(2))))}
                >
                  <ZoomIn className="h-3.5 w-3.5" strokeWidth={1.75} />
                </Button>
                {zoom !== 1 && (
                  <Button variant="ghost" size="sm" aria-label={t('preview.resetZoom')} onClick={() => setZoom(1)}>
                    <RotateCcw className="h-3.5 w-3.5" strokeWidth={1.75} />
                  </Button>
                )}
              </div>
            )}
          </div>

          {!hideDownload && (
            <Button
              size="sm"
              onClick={() => {
                void downloadAuthenticatedFile(file).catch((err) => {
                  const message =
                    err instanceof ApiError ? err.message : t('common.serverCommunicationError');
                  if (toast) {
                    toast.notify(message, 'danger');
                  } else {
                    setError(message);
                  }
                });
              }}
            >
              <Download className="h-4 w-4" strokeWidth={1.75} />
              {t('preview.download')}
            </Button>
          )}
        </div>

        {ticketExpiring && !loading && !error && (isPdf || isAudio || isVideo) && (
          <div
            role="status"
            data-testid="preview-ticket-expiring-banner"
            className="px-3.5 py-2.5 flex items-center justify-between gap-3 text-xs font-medium shrink-0"
            style={{
              backgroundColor: 'var(--status-warning-bg)',
              color: 'var(--status-warning-fg)',
              borderRadius: 'var(--radius-control)',
            }}
          >
            <div className="flex items-center gap-2 min-w-0">
              <AlertTriangle className="h-4 w-4 shrink-0" strokeWidth={1.75} />
              <span>{t('preview.ticketExpiringNotice')}</span>
            </div>
            <Button size="sm" variant="secondary" onClick={handleRetry}>
              <RefreshCw className="h-3.5 w-3.5" strokeWidth={1.75} />
              {t('preview.renewPreview')}
            </Button>
          </div>
        )}

        {mediaLoadFailed && !loading && !error && (isAudio || isVideo) && (
          <div
            role="alert"
            data-testid="preview-media-error-banner"
            className="px-3.5 py-2.5 flex items-center justify-between gap-3 text-xs font-medium shrink-0"
            style={{
              backgroundColor: 'var(--status-danger-bg)',
              color: 'var(--status-danger-fg)',
              borderRadius: 'var(--radius-control)',
            }}
          >
            <div className="flex items-center gap-2 min-w-0">
              <AlertTriangle className="h-4 w-4 shrink-0" strokeWidth={1.75} />
              <span>{t('preview.mediaLoadError')}</span>
            </div>
            <Button size="sm" variant="secondary" onClick={handleRetry}>
              <RefreshCw className="h-3.5 w-3.5" strokeWidth={1.75} />
              {t('common.retry')}
            </Button>
          </div>
        )}

        <div
          data-testid="preview-viewport"
          onDragStart={preventDragStart}
          className={`overflow-auto flex p-4 ${
            maximized ? 'flex-1 min-h-0 max-h-none h-full' : 'min-h-[300px] max-h-[65vh]'
          }`}
          style={{
            backgroundColor: 'var(--bg-canvas)',
            border: '1px solid var(--border-subtle)',
            borderRadius: 'var(--radius-card)',
            overscrollBehavior: 'contain',
          }}
        >
          {loading && (
            <div className="m-auto">
              <Spinner size="lg" />
            </div>
          )}

          {!loading && error && (
            <div className="m-auto flex flex-col items-center gap-3 text-center max-w-md">
              <p role="alert" className="text-sm m-0" style={{ color: 'var(--status-danger-fg)' }}>
                {error}
              </p>
              <Button size="sm" variant="secondary" onClick={handleRetry}>
                <RefreshCw className="h-3.5 w-3.5" strokeWidth={1.75} />
                {t('common.retry')}
              </Button>
            </div>
          )}

          {/* Raster Image & Safe SVG (always rendered inside <img>, never inline SVG) */}
          {!loading && !error && objectUrl && isImage && (
            <div className="m-auto shrink-0 flex items-center justify-center">
              <img
                src={objectUrl}
                alt={file.name}
                draggable={false}
                onDragStart={preventDragStart}
                onError={() => setError(t('preview.loadError'))}
                style={{
                  width: zoom === 1 ? undefined : `${Math.round(zoom * 100)}%`,
                  maxWidth: zoom === 1 ? '100%' : 'none',
                  maxHeight:
                    zoom === 1 ? (maximized ? 'calc(100vh - 11rem)' : '58vh') : 'none',
                }}
                className="block object-contain rounded-lg select-none"
              />
            </div>
          )}

          {/* PDF Native Viewer (streaming via scoped preview ticket) */}
          {!loading && !error && streamUrl && isPdf && (
            <iframe
              src={streamUrl}
              title={file.name}
              onError={() => setError(t('preview.loadError'))}
              className={`w-full border-0 rounded-lg ${maximized ? 'h-full min-h-[75vh]' : 'h-[60vh]'}`}
            />
          )}

          {/* Audio Player with centered FileTypeIcon (streaming via scoped preview ticket) */}
          {!loading && !error && streamUrl && isAudio && (
            <div className="m-auto w-full max-w-md flex flex-col items-center gap-4 py-6">
              <FileTypeIcon filename={file.name} mimeType={file.mime_type} size="xl" />
              <audio
                controls
                src={streamUrl}
                className="w-full"
                aria-label={file.name}
                draggable={false}
                onDragStart={preventDragStart}
                onError={handleMediaError}
                onLoadedMetadata={handleMediaLoadedMetadata}
                onCanPlay={handleMediaPlaybackReady}
                onPlaying={handleMediaPlaybackReady}
              />
            </div>
          )}

          {/* Video Player (streaming via scoped preview ticket) */}
          {!loading && !error && streamUrl && isVideo && (
            <div className="m-auto w-full h-full flex items-center justify-center">
              <video
                controls
                playsInline
                src={streamUrl}
                draggable={false}
                onDragStart={preventDragStart}
                onError={handleMediaError}
                onLoadedMetadata={handleMediaLoadedMetadata}
                onCanPlay={handleMediaPlaybackReady}
                onPlaying={handleMediaPlaybackReady}
                className={
                  maximized
                    ? 'w-full h-full max-h-[calc(100vh-11rem)] object-contain rounded-lg'
                    : 'max-h-[58vh] max-w-full rounded-lg'
                }
                aria-label={file.name}
              />
            </div>
          )}

          {/* Text / Code / CSV / JSON / Markdown Read-Only Preview */}
          {!loading && !error && isText && (
            parsedCsv && parsedCsv.rows.length > 0 ? (
              <div className="w-full self-start flex flex-col gap-2">
                {parsedCsv.truncated && (
                  <p className="text-xs m-0" style={{ color: 'var(--text-muted)' }}>
                    {t('preview.csvTruncated', { rows: MAX_CSV_PREVIEW_ROWS })}
                  </p>
                )}
                <div className="overflow-auto">
                  <table
                    data-testid="csv-preview-table"
                    className="w-full text-left border-collapse text-xs"
                    style={{ color: 'var(--text-primary)' }}
                  >
                    <thead>
                      <tr style={{ backgroundColor: 'var(--bg-subtle)' }}>
                        {parsedCsv.rows[0].map((header, colIdx) => (
                          <th
                            key={colIdx}
                            className="px-3 py-2 font-semibold whitespace-nowrap"
                            style={{ borderBottom: '1px solid var(--border-strong)' }}
                          >
                            {header}
                          </th>
                        ))}
                      </tr>
                    </thead>
                    <tbody>
                      {parsedCsv.rows.slice(1).map((row, rowIdx) => (
                        <tr key={rowIdx} style={{ borderBottom: '1px solid var(--border-subtle)' }}>
                          {row.map((cell, colIdx) => (
                            <td key={colIdx} className="px-3 py-1.5 whitespace-nowrap">
                              {cell}
                            </td>
                          ))}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            ) : isMarkdown && !isMarkdownTooLarge ? (
              <div
                data-testid="markdown-readonly-preview"
                className="w-full self-start p-3 prose-sm text-sm leading-relaxed break-words"
                style={{ color: 'var(--text-primary)' }}
              >
                <ReactMarkdown
                  remarkPlugins={[remarkGfm]}
                  components={{
                    a: ({ node: _node, href, children, ...props }) => {
                      const isHashLink = typeof href === 'string' && href.startsWith('#');
                      return (
                        <a
                          {...props}
                          href={href}
                          target={isHashLink ? undefined : '_blank'}
                          rel={isHashLink ? undefined : 'noopener noreferrer'}
                        >
                          {children}
                        </a>
                      );
                    },
                  }}
                >
                  {textContent}
                </ReactMarkdown>
              </div>
            ) : (
              <div className="w-full self-start flex flex-col gap-2">
                {isMarkdownTooLarge && (
                  <p className="text-xs m-0" style={{ color: 'var(--text-muted)' }}>
                    {t('preview.markdownTooLarge')}
                  </p>
                )}
                <pre
                  data-testid="readonly-text-preview"
                  className="w-full m-0 p-3 font-mono text-xs leading-6 whitespace-pre-wrap break-words"
                  style={{ color: 'var(--text-primary)' }}
                >
                  {formattedJson ?? textContent}
                </pre>
              </div>
            )
          )}

          {/* Native Font Specimen Preview */}
          {!loading && !error && isFont && (
            <div
              data-testid="font-preview-specimen"
              className="w-full self-start p-4 flex flex-col gap-4"
              style={{ fontFamily: `"${fontFamily}", sans-serif`, color: 'var(--text-primary)' }}
            >
              <p className="m-0 text-4xl leading-tight">
                {t('preview.fontSpecimenSentence')}
              </p>
              <p className="m-0 text-2xl leading-snug">
                ABCDEFGHIJKLMNOPQRSTUVWXYZ · abcdefghijklmnopqrstuvwxyz
              </p>
              <p className="m-0 text-base leading-relaxed">
                ÁÉÍÓÚÑ áéíóúñ · 0123456789 · ¡¿.,;:()[]{}+-*/=@#$%&amp;
              </p>
              <p className="m-0 text-xs leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
                {t('preview.fontSpecimenNote')}
              </p>
            </div>
          )}

          {/* ZIP Archive Contents Listing */}
          {!loading && !error && isZip && (
            <div data-testid="zip-entries-preview" className="w-full self-start flex flex-col gap-2.5">
              <div className="flex flex-wrap items-center justify-between gap-2 px-1">
                <span className="text-xs font-medium inline-flex items-center gap-1.5" style={{ color: 'var(--text-secondary)' }}>
                  <Archive className="h-3.5 w-3.5" strokeWidth={1.75} />
                  {zipData.total_entries === 1
                    ? t('preview.zipItemCountSingular', { count: zipData.total_entries })
                    : t('preview.zipItemCountPlural', { count: zipData.total_entries })}
                </span>
                {zipData.truncated && (
                  <span className="text-xs" style={{ color: 'var(--text-muted)' }}>
                    {t('preview.zipTruncated', {
                      shown: zipData.entries.length,
                      total: zipData.total_entries,
                    })}
                  </span>
                )}
              </div>

              {zipData.entries.length === 0 ? (
                <p className="text-xs m-0 py-6 text-center" style={{ color: 'var(--text-muted)' }}>
                  {t('preview.zipEmpty')}
                </p>
              ) : (
                <div
                  className="overflow-hidden"
                  style={{
                    backgroundColor: 'var(--bg-surface)',
                    border: '1px solid var(--border-subtle)',
                    borderRadius: 'var(--radius-control)',
                  }}
                >
                  <table className="w-full text-left border-collapse text-xs">
                    <thead>
                      <tr style={{ borderBottom: '1px solid var(--border-subtle)', color: 'var(--text-muted)' }}>
                        <th className="py-2 px-3 font-medium">{t('preview.zipColPath')}</th>
                        <th className="py-2 px-3 font-medium text-right">{t('preview.zipColSize')}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {zipData.entries.map((entry) => (
                        <tr key={entry.name} style={{ borderBottom: '1px solid var(--border-subtle)' }}>
                          <td className="py-2 px-3">
                            <div className="flex items-center gap-2 min-w-0">
                              {entry.is_dir ? (
                                <FolderIcon
                                  className="h-4 w-4 shrink-0"
                                  style={{ color: 'var(--accent-solid)' }}
                                  strokeWidth={1.75}
                                />
                              ) : (
                                <FileTypeIcon filename={entry.name} size="sm" />
                              )}
                              <span className="truncate font-mono" title={entry.name}>
                                {entry.name}
                              </span>
                            </div>
                          </td>
                          <td className="py-2 px-3 text-right tabular-nums whitespace-nowrap" style={{ color: 'var(--text-secondary)' }}>
                            {entry.is_dir ? '—' : formatBytes(entry.size_bytes)}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          )}
        </div>
      </div>
    </Modal>
  );
}
