import { useCallback, useEffect, useRef, useState } from 'react';
import { useBlocker, useNavigate, useParams } from 'react-router-dom';
import { ArrowLeft, Save, Download, AlertTriangle, Hash } from 'lucide-react';
import { apiClient, ApiError } from '../../api/apiClient';
import { useToast } from '../../components/ui/Toast';
import { useOptionalRealtime } from '../../hooks/useRealtime';
import { useI18n } from '../../i18n';
import { Button } from '../../components/ui/Button';
import { Modal } from '../../components/ui/Modal';
import { Badge, Spinner } from '../../components/ui/Badge';
import { downloadAuthenticatedFile } from '../files/filesApi';
import type { FileContentResponse, FileItem, FileRealtimePayload } from '../../types/api';

type SaveState = 'clean' | 'dirty' | 'saving' | 'saved';

const MAX_GUTTER_LINES = 5000;

export function TextFileEditor() {
  const { fileId } = useParams<{ fileId: string }>();
  const navigate = useNavigate();
  const { notify } = useToast();
  const realtime = useOptionalRealtime();
  const { t } = useI18n();

  const [fileMeta, setFileMeta] = useState<{
    id: string;
    name: string;
    mime_type: string;
    updated_at: string;
    version?: number;
  } | null>(null);
  const [content, setContent] = useState('');
  const [originalContent, setOriginalContent] = useState('');
  const [loading, setLoading] = useState(true);
  const [saveState, setSaveState] = useState<SaveState>('clean');
  const [showLineNumbers, setShowLineNumbers] = useState(true);

  const [binaryError, setBinaryError] = useState<string | null>(null);
  const [binaryFilename, setBinaryFilename] = useState<string>(() => t('editor.binaryDefaultFilename'));
  const [loadError, setLoadError] = useState<string | null>(null);
  const [conflictError, setConflictError] = useState<string | null>(null);
  const [deletedRemotely, setDeletedRemotely] = useState(false);

  const gutterRef = useRef<HTMLDivElement>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const loadAbortRef = useRef<AbortController | null>(null);
  const contentRef = useRef('');
  const originalContentRef = useRef('');
  const isDirtyRef = useRef(false);
  const isSavingRef = useRef(false);
  const deletedRemotelyRef = useRef(false);
  const versionRef = useRef<number | undefined>(undefined);
  const pendingRemoteVersionRef = useRef<number | null>(null);

  const isDirty = content !== originalContent;
  contentRef.current = content;
  originalContentRef.current = originalContent;
  isDirtyRef.current = isDirty;
  deletedRemotelyRef.current = deletedRemotely;
  if (!isSavingRef.current) {
    versionRef.current = fileMeta?.version;
  }

  const loadContent = useCallback(async () => {
    if (!fileId) return;
    loadAbortRef.current?.abort();
    const controller = new AbortController();
    loadAbortRef.current = controller;

    setLoading(true);
    setBinaryError(null);
    setLoadError(null);
    setConflictError(null);
    setDeletedRemotely(false);

    try {
      const data = await apiClient.get<FileContentResponse>(`/files/${fileId}/content`, {
        signal: controller.signal,
      });
      if (controller.signal.aborted) return;
      versionRef.current = data.version;
      contentRef.current = data.content;
      originalContentRef.current = data.content;
      isDirtyRef.current = false;
      pendingRemoteVersionRef.current = null;
      setFileMeta({
        id: data.id,
        name: data.name,
        mime_type: data.mime_type,
        updated_at: data.updated_at,
        version: data.version,
      });
      setContent(data.content);
      setOriginalContent(data.content);
      setSaveState('clean');
    } catch (err) {
      if (controller.signal.aborted || (err instanceof DOMException && err.name === 'AbortError')) {
        return;
      }
      if (err instanceof ApiError && (err.status === 415 || err.code === 'BINARY_FILE_NOT_EDITABLE')) {
        setBinaryError(err.message || t('editor.binaryFallbackError'));
        const detailName = typeof err.details?.name === 'string' ? err.details.name : null;
        if (detailName) {
          setBinaryFilename(detailName);
        } else {
          void apiClient
            .get<FileItem>(`/files/${fileId}`, { signal: controller.signal })
            .then((meta) => {
              if (!controller.signal.aborted && meta?.name) setBinaryFilename(meta.name);
            })
            .catch(() => {
              // Keep fallback name if metadata endpoint is unavailable
            });
        }
      } else if (err instanceof ApiError) {
        setLoadError(err.message);
      } else {
        setLoadError(t('editor.loadError'));
      }
    } finally {
      if (!controller.signal.aborted) {
        setLoading(false);
      }
    }
  }, [fileId, t]);

  useEffect(() => {
    void loadContent();
    return () => {
      loadAbortRef.current?.abort();
    };
  }, [loadContent]);

  // Live SSE sync for remote edits and deletions of the open text file
  useEffect(() => {
    if (!realtime || !fileId) return;
    return realtime.subscribe(['file.updated', 'file.deleted', 'file.purged'], (event) => {
      const payload = event.data as FileRealtimePayload;
      if (payload.file_id !== fileId) return;

      if (payload.origin_client_id && payload.origin_client_id === apiClient.getClientId()) {
        return;
      }

      if (event.type === 'file.deleted' || event.type === 'file.purged') {
        setDeletedRemotely(true);
        notify(t('editor.deletedRemotely'), 'warning');
        return;
      }

      if (
        typeof payload.version === 'number' &&
        typeof versionRef.current === 'number' &&
        payload.version <= versionRef.current
      ) {
        return;
      }

      if (isSavingRef.current) {
        const incomingVersion =
          typeof payload.version === 'number' ? payload.version : Number.MAX_SAFE_INTEGER;
        if (pendingRemoteVersionRef.current === null || incomingVersion > pendingRemoteVersionRef.current) {
          pendingRemoteVersionRef.current = incomingVersion;
        }
        return;
      }

      if (isDirtyRef.current) {
        setConflictError(t('editor.conflictRemoteWhileEditing'));
      } else {
        void loadContent();
      }
    });
  }, [realtime, fileId, loadContent, notify, t]);

  const handleSave = useCallback(
    async (forceOverwrite = false) => {
      if (!fileId || !fileMeta || isSavingRef.current || saveState === 'saving') return;
      if (deletedRemotelyRef.current) {
        notify(t('editor.deletedRemotely'), 'warning');
        return;
      }
      const contentToSave = contentRef.current;
      isSavingRef.current = true;
      pendingRemoteVersionRef.current = null;
      setSaveState('saving');
      setConflictError(null);
      try {
        const body: Record<string, unknown> = { content: contentToSave };
        if (!forceOverwrite) {
          if (typeof fileMeta.version === 'number') {
            body.expected_version = fileMeta.version;
          }
          body.expected_updated_at = fileMeta.updated_at;
        }
        const updated = await apiClient.put<FileItem>(`/files/${fileId}/content`, body);
        versionRef.current = updated.version;
        originalContentRef.current = contentToSave;
        const stillDirty = contentRef.current !== contentToSave;
        isDirtyRef.current = stillDirty;

        setFileMeta({
          id: updated.id,
          name: updated.name,
          mime_type: updated.mime_type,
          updated_at: updated.updated_at,
          version: updated.version,
        });
        setOriginalContent(contentToSave);
        setSaveState(stillDirty ? 'dirty' : 'saved');
        notify(t('editor.savedToast'), 'success');

        const pendingRemoteVer = pendingRemoteVersionRef.current;
        pendingRemoteVersionRef.current = null;
        if (
          pendingRemoteVer !== null &&
          (typeof updated.version !== 'number' || pendingRemoteVer > updated.version)
        ) {
          if (stillDirty) {
            setConflictError(t('editor.conflictRemoteWhileEditing'));
          } else {
            void loadContent();
          }
        }
      } catch (err) {
        pendingRemoteVersionRef.current = null;
        setSaveState(contentRef.current !== originalContentRef.current ? 'dirty' : 'clean');
        if (err instanceof ApiError && (err.status === 409 || err.code === 'CONFLICT_MODIFIED')) {
          setConflictError(err.message || t('editor.conflictRemoteEdit'));
        } else {
          notify(err instanceof ApiError ? err.message : t('editor.saveError'), 'danger');
        }
      } finally {
        isSavingRef.current = false;
      }
    },
    [fileId, fileMeta, saveState, loadContent, notify, t]
  );

  // Ctrl/Cmd + S shortcut (skips redundant PUT when document has no unsaved edits or was deleted remotely)
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        if (!isDirty || deletedRemotelyRef.current) return;
        void handleSave(false);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [handleSave, isDirty]);

  // Guard all in-app and browser history navigation via Data Router useBlocker when dirty
  const shouldBlockNavigation = useCallback(
    ({
      currentLocation,
      nextLocation,
    }: {
      currentLocation: { pathname: string; search: string; hash: string };
      nextLocation: { pathname: string; search: string; hash: string };
    }) =>
      isDirtyRef.current &&
      (currentLocation.pathname !== nextLocation.pathname ||
        currentLocation.search !== nextLocation.search ||
        currentLocation.hash !== nextLocation.hash),
    []
  );

  const blocker = useBlocker(shouldBlockNavigation);

  useEffect(() => {
    if (blocker.state === 'blocked' && !isDirty) {
      blocker.proceed();
    }
  }, [blocker, isDirty]);

  // Warn before closing tab with unsaved changes
  useEffect(() => {
    if (!isDirty) return;
    const handler = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('beforeunload', handler);
    return () => window.removeEventListener('beforeunload', handler);
  }, [isDirty]);

  const handleBack = () => {
    navigate(-1);
  };

  const handleCancelLeave = () => {
    if (blocker.state === 'blocked') {
      blocker.reset();
    }
  };

  const handleConfirmLeave = () => {
    if (blocker.state === 'blocked') {
      blocker.proceed();
    }
  };

  if (loading) {
    return (
      <div className="py-20 flex justify-center">
        <Spinner size="lg" />
      </div>
    );
  }

  if (binaryError) {
    return (
      <div
        className="p-8 max-w-lg mx-auto flex flex-col items-center text-center gap-4"
        style={{
          backgroundColor: 'var(--bg-surface)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-card)',
        }}
      >
        <Badge tone="neutral">{t('editor.readOnly')}</Badge>
        <h1 className="text-lg font-semibold m-0">{t('editor.binaryTitle')}</h1>
        <p className="text-sm m-0" style={{ color: 'var(--text-secondary)' }}>
          {binaryError}
        </p>
        <div className="flex items-center gap-2 pt-2">
          <Button variant="secondary" onClick={() => navigate(-1)}>
            <ArrowLeft className="h-4 w-4" strokeWidth={1.75} />
            {t('common.back')}
          </Button>
          {fileId && (
            <Button
              onClick={() => {
                void downloadAuthenticatedFile({ id: fileId, name: binaryFilename }).catch((err) => {
                  notify(
                    err instanceof ApiError ? err.message : t('common.serverCommunicationError'),
                    'danger'
                  );
                });
              }}
            >
              <Download className="h-4 w-4" strokeWidth={1.75} />
              {t('files.download')}
            </Button>
          )}
        </div>
      </div>
    );
  }

  if (loadError || !fileMeta) {
    return (
      <div className="p-8 text-center flex flex-col items-center gap-3">
        <p role="alert" className="text-sm" style={{ color: 'var(--status-danger-fg)' }}>
          {loadError || t('editor.notFound')}
        </p>
        <Button variant="secondary" onClick={() => navigate('/files')}>
          {t('editor.backToFiles')}
        </Button>
      </div>
    );
  }

  const lineCount = Math.max(1, content.split('\n').length);
  const gutterDisabledBySize = lineCount > MAX_GUTTER_LINES;
  const renderGutter = showLineNumbers && !gutterDisabledBySize;

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-3 min-w-0">
          <Button variant="secondary" size="sm" onClick={handleBack} aria-label={t('common.back')}>
            <ArrowLeft className="h-4 w-4" strokeWidth={1.75} />
          </Button>
          <div className="min-w-0">
            <h1 className="text-lg font-semibold m-0 truncate">{fileMeta.name}</h1>
          </div>
        </div>

        <div className="flex items-center gap-2 flex-wrap">
          {saveState === 'dirty' && <Badge tone="accent">{t('common.unsavedChanges')}</Badge>}
          {saveState === 'saving' && <Badge tone="neutral">{t('common.saving')}</Badge>}
          {saveState === 'saved' && <Badge tone="success">{t('common.saved')}</Badge>}
          {saveState === 'clean' && <Badge tone="neutral">{t('common.noChanges')}</Badge>}

          <Button
            size="sm"
            variant={renderGutter ? 'secondary' : 'ghost'}
            disabled={gutterDisabledBySize}
            onClick={() => setShowLineNumbers((v) => !v)}
            title={
              gutterDisabledBySize
                ? t('editor.lineNumbersDisabledTooltip')
                : t('editor.lineNumbersTooltip')
            }
          >
            <Hash className="h-3.5 w-3.5" strokeWidth={1.75} />
          </Button>

          <Button
            size="sm"
            loading={saveState === 'saving'}
            disabled={deletedRemotely}
            onClick={() => void handleSave(false)}
          >
            <Save className="h-4 w-4" strokeWidth={1.75} />
            {t('common.save')}
          </Button>
        </div>
      </div>

      {deletedRemotely && (
        <div
          role="alert"
          data-testid="editor-deleted-remotely-alert"
          className="p-4 flex flex-wrap items-center justify-between gap-3"
          style={{
            backgroundColor: 'var(--status-danger-bg)',
            color: 'var(--status-danger-fg)',
            borderRadius: 'var(--radius-card)',
          }}
        >
          <div className="flex items-center gap-2 text-sm font-medium">
            <AlertTriangle className="h-4 w-4 shrink-0" strokeWidth={1.75} />
            <span>{t('editor.deletedRemotely')}</span>
          </div>
          <Button
            size="sm"
            variant="secondary"
            onClick={() => navigate('/files')}
          >
            {t('editor.backToFiles')}
          </Button>
        </div>
      )}

      {conflictError && !deletedRemotely && (
        <div
          role="alert"
          className="p-4 flex flex-wrap items-center justify-between gap-3"
          style={{
            backgroundColor: 'var(--status-warning-bg)',
            color: 'var(--status-warning-fg)',
            borderRadius: 'var(--radius-card)',
          }}
        >
          <div className="flex items-center gap-2 text-sm font-medium">
            <AlertTriangle className="h-4 w-4 shrink-0" strokeWidth={1.75} />
            <span>{conflictError}</span>
          </div>
          <div className="flex items-center gap-2">
            <Button size="sm" variant="secondary" onClick={() => void loadContent()}>
              {t('editor.reloadFromServer')}
            </Button>
            <Button size="sm" variant="danger" onClick={() => void handleSave(true)}>
              {t('editor.overwriteAnyway')}
            </Button>
          </div>
        </div>
      )}

      <div
        className="flex overflow-hidden h-[68vh]"
        style={{
          backgroundColor: 'var(--bg-surface)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-card)',
        }}
      >
        {renderGutter && (
          <div
            ref={gutterRef}
            data-testid="line-numbers-gutter"
            aria-hidden="true"
            className="py-4 px-3 text-right font-mono text-xs select-none shrink-0 leading-6 overflow-hidden"
            style={{
              backgroundColor: 'var(--bg-sidebar)',
              color: 'var(--text-muted)',
              borderRight: '1px solid var(--border-subtle)',
              minWidth: '3rem',
            }}
          >
            {Array.from({ length: lineCount }, (_, i) => (
              <div key={i + 1}>{i + 1}</div>
            ))}
          </div>
        )}
        <textarea
          ref={textareaRef}
          aria-label={t('editor.textareaAria')}
          value={content}
          onScroll={(e) => {
            if (gutterRef.current) {
              gutterRef.current.scrollTop = e.currentTarget.scrollTop;
            }
          }}
          onChange={(e) => {
            const nextVal = e.target.value;
            contentRef.current = nextVal;
            const dirty = nextVal !== originalContentRef.current;
            isDirtyRef.current = dirty;
            setContent(nextVal);
            if (!isSavingRef.current) {
              setSaveState(dirty ? 'dirty' : 'clean');
            }
          }}
          spellCheck={false}
          className="flex-1 w-full h-full p-4 font-mono text-sm leading-6 outline-none resize-none border-0 overflow-y-auto"
          style={{
            backgroundColor: 'var(--bg-surface)',
            color: 'var(--text-primary)',
          }}
        />
      </div>

      <Modal
        open={blocker.state === 'blocked'}
        onClose={handleCancelLeave}
        title={t('editor.leaveTitle')}
        description={t('editor.leaveDesc')}
      >
        <div className="flex justify-end gap-2 pt-2">
          <Button variant="secondary" onClick={handleCancelLeave}>
            {t('editor.keepEditing')}
          </Button>
          <Button variant="danger" onClick={handleConfirmLeave}>
            {t('editor.discardAndLeave')}
          </Button>
        </div>
      </Modal>
    </div>
  );
}
