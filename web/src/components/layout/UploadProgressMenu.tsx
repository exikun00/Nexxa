import { useEffect, useRef, useState } from 'react';
import { CheckCircle2, AlertCircle, X, Trash2, Clock } from 'lucide-react';
import { useOptionalUploads } from '../../hooks/useUploads';
import { useI18n } from '../../i18n';
import { formatBytes } from '../../features/files/filesApi';

const RING_SIZE = 40;
const RING_STROKE = 3;
const RING_RADIUS = (RING_SIZE - RING_STROKE * 2) / 2;
const RING_CIRCUMFERENCE = 2 * Math.PI * RING_RADIUS;
const AUTO_HIDE_SUCCESS_MS = 4500;

export function UploadProgressMenu() {
  const uploads = useOptionalUploads();
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [autoHidden, setAutoHidden] = useState(false);
  const containerRef = useRef<HTMLDivElement>(null);
  const prevTaskSignatureRef = useRef<string>('');

  const tasks = uploads?.tasks ?? [];
  const activeCount = uploads?.activeCount ?? 0;
  const completedCount = uploads?.completedCount ?? 0;
  const overallPercent = uploads?.overallPercent ?? 0;
  const hasErrors = tasks.some((t) => t.status === 'error');
  const isUploading = activeCount > 0;
  const allSucceeded = tasks.length > 0 && !isUploading && !hasErrors && completedCount > 0;

  // Reset auto-hidden state whenever a new upload starts or tasks change
  const taskSignature = `${tasks.length}:${tasks[0]?.id ?? ''}:${activeCount}`;
  useEffect(() => {
    if (taskSignature !== prevTaskSignatureRef.current) {
      prevTaskSignatureRef.current = taskSignature;
      if (isUploading || hasErrors || tasks.length === 0) {
        setAutoHidden(false);
      }
    }
  }, [taskSignature, isUploading, hasErrors, tasks.length]);

  // Briefly display 100% ring when all uploads finish cleanly, then auto-hide if popover is closed
  useEffect(() => {
    if (!allSucceeded || open) {
      return;
    }
    const timer = window.setTimeout(() => {
      setAutoHidden(true);
    }, AUTO_HIDE_SUCCESS_MS);
    return () => window.clearTimeout(timer);
  }, [allSucceeded, open]);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    document.addEventListener('mousedown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [open]);

  if (!uploads || tasks.length === 0 || (autoHidden && !open)) {
    return null;
  }

  const { cancelTask, clearCompleted } = uploads;
  const clampedPercent = Math.max(0, Math.min(100, overallPercent));
  const ringPercent = !isUploading && hasErrors && completedCount === 0 ? 100 : clampedPercent;
  const dashOffset = RING_CIRCUMFERENCE * (1 - ringPercent / 100);

  const ringStrokeColor = isUploading
    ? 'var(--accent-solid)'
    : hasErrors
      ? 'var(--status-danger-fg)'
      : 'var(--status-success-fg)';

  const hasFinishedTasks = tasks.some((t) => t.status !== 'uploading' && t.status !== 'queued');

  return (
    <div ref={containerRef} className="relative shrink-0">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
        aria-haspopup="dialog"
        aria-label={
          isUploading
            ? t('uploads.uploadingAria', { count: activeCount, percent: clampedPercent })
            : hasErrors
              ? t('uploads.errorsAria', { count: tasks.length })
              : t('uploads.recentAria', { count: completedCount })
        }
        style={{
          backgroundColor: 'var(--bg-surface)',
          color: 'var(--text-primary)',
          boxShadow: open ? '0 0 0 2px var(--focus-ring)' : undefined,
        }}
        className="relative h-10 w-10 shrink-0 rounded-full p-0 border-0 inline-flex items-center justify-center cursor-pointer hover:opacity-90 transition-shadow"
      >
        <svg
          viewBox={`0 0 ${RING_SIZE} ${RING_SIZE}`}
          width={RING_SIZE}
          height={RING_SIZE}
          aria-hidden="true"
          className="block h-10 w-10"
        >
          <circle
            cx={RING_SIZE / 2}
            cy={RING_SIZE / 2}
            r={RING_RADIUS}
            fill="none"
            stroke="var(--border-subtle)"
            strokeWidth={RING_STROKE}
          />
          <circle
            cx={RING_SIZE / 2}
            cy={RING_SIZE / 2}
            r={RING_RADIUS}
            fill="none"
            stroke={ringStrokeColor}
            strokeWidth={RING_STROKE}
            strokeLinecap="round"
            strokeDasharray={RING_CIRCUMFERENCE}
            strokeDashoffset={dashOffset}
            transform={`rotate(-90 ${RING_SIZE / 2} ${RING_SIZE / 2})`}
            style={{ transition: 'stroke-dashoffset 150ms ease-out, stroke 150ms ease-out' }}
          />
        </svg>

        <span
          className="absolute inset-0 flex items-center justify-center pointer-events-none select-none"
          style={{
            color:
              !isUploading && hasErrors
                ? 'var(--status-danger-fg)'
                : !isUploading && allSucceeded
                  ? 'var(--status-success-fg)'
                  : 'var(--text-primary)',
          }}
        >
          {!isUploading && hasErrors ? (
            <AlertCircle className="h-4 w-4" strokeWidth={2} aria-hidden="true" />
          ) : (
            <span className="text-[10px] font-semibold tabular-nums leading-none">
              {clampedPercent}%
            </span>
          )}
        </span>
      </button>

      {open && (
        <div
          role="dialog"
          aria-label={t('uploads.listAria')}
          style={{
            backgroundColor: 'var(--bg-elevated)',
            border: '1px solid var(--border-strong)',
            borderRadius: 'var(--radius-card)',
            boxShadow: 'var(--shadow-md)',
          }}
          className="fixed left-3 right-3 top-[4.25rem] sm:absolute sm:left-auto sm:right-0 sm:top-auto sm:mt-2 sm:w-80 z-50 overflow-hidden"
        >
          <div
            className="px-3.5 py-2.5 flex items-center justify-between gap-2"
            style={{ borderBottom: '1px solid var(--border-subtle)' }}
          >
            <div className="min-w-0">
              <p className="text-xs font-semibold m-0 truncate" style={{ color: 'var(--text-primary)' }}>
                {isUploading
                  ? activeCount === 1
                    ? t('uploads.uploadingHeaderSingular', { count: activeCount, percent: clampedPercent })
                    : t('uploads.uploadingHeaderPlural', { count: activeCount, percent: clampedPercent })
                  : t('uploads.recentHeader', { count: tasks.length })}
              </p>
            </div>
            {hasFinishedTasks && (
              <button
                type="button"
                onClick={clearCompleted}
                className="text-[11px] font-medium px-2 py-1 rounded cursor-pointer inline-flex items-center gap-1 border-0 shrink-0"
                style={{ backgroundColor: 'var(--bg-subtle)', color: 'var(--text-secondary)' }}
              >
                <Trash2 className="h-3 w-3" strokeWidth={1.75} />
                {t('common.clear')}
              </button>
            )}
          </div>

          <div className="max-h-72 overflow-y-auto divide-y" style={{ borderColor: 'var(--border-subtle)' }}>
            {tasks.map((task) => (
              <div key={task.id} className="px-3.5 py-2.5 flex flex-col gap-1.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-xs font-medium truncate" title={task.name} style={{ color: 'var(--text-primary)' }}>
                    {task.name}
                  </span>
                  <div className="flex items-center gap-1.5 shrink-0">
                    {task.status === 'queued' && (
                      <>
                        <span
                          className="text-[11px] inline-flex items-center gap-1"
                          style={{ color: 'var(--text-muted)' }}
                        >
                          <Clock className="h-3 w-3" strokeWidth={1.75} />
                          {t('uploads.queued')}
                        </span>
                        <button
                          type="button"
                          onClick={() => cancelTask(task.id)}
                          aria-label={t('uploads.cancelAria', { name: task.name })}
                          className="p-0.5 rounded cursor-pointer border-0 bg-transparent hover:opacity-80"
                          style={{ color: 'var(--text-muted)' }}
                        >
                          <X className="h-3.5 w-3.5" strokeWidth={1.75} />
                        </button>
                      </>
                    )}
                    {task.status === 'uploading' && (
                      <>
                        <span className="text-[11px] tabular-nums font-medium" style={{ color: 'var(--text-secondary)' }}>
                          {task.percent}%
                        </span>
                        <button
                          type="button"
                          onClick={() => cancelTask(task.id)}
                          aria-label={t('uploads.cancelAria', { name: task.name })}
                          className="p-0.5 rounded cursor-pointer border-0 bg-transparent hover:opacity-80"
                          style={{ color: 'var(--text-muted)' }}
                        >
                          <X className="h-3.5 w-3.5" strokeWidth={1.75} />
                        </button>
                      </>
                    )}
                    {task.status === 'done' && (
                      <CheckCircle2 className="h-4 w-4" style={{ color: 'var(--status-success-fg)' }} strokeWidth={2} />
                    )}
                    {(task.status === 'error' || task.status === 'aborted') && (
                      <AlertCircle className="h-4 w-4" style={{ color: 'var(--status-danger-fg)' }} strokeWidth={2} />
                    )}
                  </div>
                </div>

                {task.status === 'uploading' ? (
                  <div className="h-1.5 rounded-full overflow-hidden" style={{ backgroundColor: 'var(--bg-subtle)' }}>
                    <div
                      className="h-full rounded-full transition-all duration-150"
                      style={{ width: `${task.percent}%`, backgroundColor: 'var(--accent-solid)' }}
                    />
                  </div>
                ) : task.status === 'queued' ? (
                  <div className="flex items-center justify-between text-[11px]">
                    <span style={{ color: 'var(--text-muted)' }}>{formatBytes(task.sizeBytes)}</span>
                    <span style={{ color: 'var(--text-muted)' }}>{t('uploads.waitingTurn')}</span>
                  </div>
                ) : (
                  <div className="flex items-center justify-between gap-2 text-[11px]">
                    <span className="shrink-0" style={{ color: 'var(--text-muted)' }}>
                      {formatBytes(task.sizeBytes)}
                    </span>
                    <span
                      className="text-right"
                      style={{
                        color:
                          task.status === 'done'
                            ? 'var(--status-success-fg)'
                            : 'var(--status-danger-fg)',
                      }}
                    >
                      {task.status === 'done' ? t('uploads.uploaded') : task.error || t('common.error')}
                    </span>
                  </div>
                )}
              </div>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}
