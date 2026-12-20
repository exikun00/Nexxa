import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { apiClient, ApiError } from '../api/apiClient';
import { useOptionalAuth } from './useAuth';
import { formatBytes, uploadFileWithProgress, type UploadHandle } from '../features/files/filesApi';
import { useOptionalToast } from '../components/ui/Toast';
import { useI18n } from '../i18n';
import type { ExtractedUploadBatch } from '../utils/droppedEntries';
import type { FileItem, Folder, FolderContentsResponse } from '../types/api';

export interface UploadTask {
  id: string;
  name: string;
  sizeBytes: number;
  folderId: string | null;
  percent: number;
  status: 'queued' | 'uploading' | 'done' | 'error' | 'aborted';
  error?: string;
  batchId: number;
}

export interface CompletedUploadEvent {
  seq: number;
  folderId: string | null;
  file: FileItem;
}

export interface FolderCreatedEvent {
  seq: number;
  parentFolderId: string | null;
  folder: Folder;
}

interface QueuedUploadItem {
  id: string;
  file: File;
  folderId: string | null;
  batchId: number;
}

interface UploadContextValue {
  tasks: UploadTask[];
  activeCount: number;
  uploadingCount: number;
  completedCount: number;
  overallPercent: number;
  maxUploadBytes: number;
  lastCompleted: CompletedUploadEvent | null;
  lastFolderCreated: FolderCreatedEvent | null;
  enqueueFiles: (files: FileList | File[], folderId: string | null) => void;
  enqueueBatch: (batch: ExtractedUploadBatch, rootFolderId: string | null) => Promise<void>;
  cancelTask: (id: string) => void;
  clearCompleted: () => void;
  clearAll: () => void;
}

const UploadContext = createContext<UploadContextValue | null>(null);

export const MAX_CONCURRENT_UPLOADS = 3;
export const MAX_RECENT_HISTORY = 40;
const PROGRESS_THROTTLE_MS = 120;
const DEFAULT_MAX_UPLOAD_BYTES = 512 * 1024 * 1024;
const QUOTA_TOAST_COOLDOWN_MS = 2000;

function isTaskActive(task: UploadTask): boolean {
  return task.status === 'uploading' || task.status === 'queued';
}

function trimFinishedHistory(list: UploadTask[]): UploadTask[] {
  let finishedCount = 0;
  return list.filter((task) => {
    if (isTaskActive(task)) {
      return true;
    }
    finishedCount += 1;
    return finishedCount <= MAX_RECENT_HISTORY;
  });
}

function isStorageQuotaError(err: unknown): boolean {
  return err instanceof ApiError && (err.status === 507 || err.code === 'STORAGE_QUOTA_EXCEEDED');
}

function splitDirPath(dirPath: string): { parentPath: string; name: string } {
  const idx = dirPath.lastIndexOf('/');
  if (idx === -1) {
    return { parentPath: '', name: dirPath };
  }
  return {
    parentPath: dirPath.slice(0, idx),
    name: dirPath.slice(idx + 1),
  };
}

/**
 * Ephemeral in-memory upload queue with bounded concurrency (max 3 active XHRs),
 * throttled progress updates, recursive folder creation orchestration, and beforeunload protection.
 */
export function UploadProvider({ children }: { children: React.ReactNode }) {
  const [tasks, setTasks] = useState<UploadTask[]>([]);
  const [lastCompleted, setLastCompleted] = useState<CompletedUploadEvent | null>(null);
  const [lastFolderCreated, setLastFolderCreated] = useState<FolderCreatedEvent | null>(null);
  const [maxUploadBytes, setMaxUploadBytes] = useState<number>(DEFAULT_MAX_UPLOAD_BYTES);
  const [preparingFoldersCount, setPreparingFoldersCount] = useState(0);

  const seqRef = useRef(0);
  const folderSeqRef = useRef(0);
  const batchSeqRef = useRef(0);
  const activeBatchIdRef = useRef<number | null>(null);

  const queueRef = useRef<QueuedUploadItem[]>([]);
  const activeHandlesRef = useRef<Map<string, UploadHandle>>(new Map());
  const canceledIdsRef = useRef<Set<string>>(new Set());

  const pendingProgressRef = useRef<Map<string, number>>(new Map());
  const progressTimerRef = useRef<number | null>(null);
  const lastProgressFlushRef = useRef<number>(0);
  const lastQuotaToastAtRef = useRef<number>(0);
  const mountedRef = useRef(true);
  const sessionGenerationRef = useRef(0);

  const auth = useOptionalAuth();
  const authUserId = auth ? (auth.user?.id ?? null) : undefined;
  const prevAuthUserIdRef = useRef<string | null | undefined>(authUserId);

  const toast = useOptionalToast();
  const { t } = useI18n();
  const tRef = useRef(t);
  tRef.current = t;

  // Fetch active server upload limit once on mount so oversized files are rejected immediately
  // before transmitting any bytes over the network.
  useEffect(() => {
    let active = true;
    fetch('/api/v1/health', { headers: { Accept: 'application/json' } })
      .then((res) => (res.ok ? res.json() : null))
      .then((payload: { max_upload_bytes?: number } | null) => {
        if (active && payload && typeof payload.max_upload_bytes === 'number' && payload.max_upload_bytes > 0) {
          setMaxUploadBytes(payload.max_upload_bytes);
        }
      })
      .catch(() => {
        // Keep safe 512 MiB default
      });
    return () => {
      active = false;
    };
  }, []);

  // Cleanup timers and active XHRs on unmount
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (progressTimerRef.current !== null) {
        window.clearTimeout(progressTimerRef.current);
        progressTimerRef.current = null;
      }
      queueRef.current = [];
      for (const handle of activeHandlesRef.current.values()) {
        handle.abort();
      }
      activeHandlesRef.current.clear();
    };
  }, []);

  const flushPendingProgress = useCallback(() => {
    if (progressTimerRef.current !== null) {
      window.clearTimeout(progressTimerRef.current);
      progressTimerRef.current = null;
    }
    if (!mountedRef.current || pendingProgressRef.current.size === 0) {
      return;
    }
    const updates = new Map(pendingProgressRef.current);
    pendingProgressRef.current.clear();
    lastProgressFlushRef.current = Date.now();

    setTasks((prev) => {
      let changed = false;
      const next = prev.map((t) => {
        const pct = updates.get(t.id);
        if (pct !== undefined && t.status === 'uploading' && t.percent !== pct) {
          changed = true;
          return { ...t, percent: pct };
        }
        return t;
      });
      return changed ? next : prev;
    });
  }, []);

  const scheduleProgressUpdate = useCallback(
    (taskId: string, percent: number) => {
      pendingProgressRef.current.set(taskId, percent);
      const now = Date.now();
      const elapsed = now - lastProgressFlushRef.current;

      if (percent >= 100 || elapsed >= PROGRESS_THROTTLE_MS) {
        flushPendingProgress();
        return;
      }

      if (progressTimerRef.current === null) {
        progressTimerRef.current = window.setTimeout(() => {
          flushPendingProgress();
        }, Math.max(0, PROGRESS_THROTTLE_MS - elapsed));
      }
    },
    [flushPendingProgress]
  );

  const pumpQueueRef = useRef<() => void>(() => {});

  const pumpQueue = useCallback(() => {
    if (!mountedRef.current) return;

    while (activeHandlesRef.current.size < MAX_CONCURRENT_UPLOADS && queueRef.current.length > 0) {
      const nextItem = queueRef.current.shift();
      if (!nextItem) break;
      if (canceledIdsRef.current.has(nextItem.id)) {
        canceledIdsRef.current.delete(nextItem.id);
        continue;
      }

      const { id: taskId, file, folderId } = nextItem;
      const runGeneration = sessionGenerationRef.current;

      setTasks((prev) =>
        prev.map((t) => (t.id === taskId ? { ...t, status: 'uploading' as const } : t))
      );

      const handle = uploadFileWithProgress(file, folderId, (percent) => {
        if (sessionGenerationRef.current !== runGeneration) return;
        scheduleProgressUpdate(taskId, percent);
      });
      activeHandlesRef.current.set(taskId, handle);

      void handle.promise
        .then((uploaded) => {
          pendingProgressRef.current.delete(taskId);
          activeHandlesRef.current.delete(taskId);
          if (!mountedRef.current || sessionGenerationRef.current !== runGeneration) return;

          setTasks((prev) =>
            trimFinishedHistory(
              prev.map((t) =>
                t.id === taskId ? { ...t, percent: 100, status: 'done' as const } : t
              )
            )
          );
          seqRef.current += 1;
          setLastCompleted({ seq: seqRef.current, folderId, file: uploaded });
          pumpQueueRef.current();
        })
        .catch((err: unknown) => {
          pendingProgressRef.current.delete(taskId);
          activeHandlesRef.current.delete(taskId);
          if (!mountedRef.current || sessionGenerationRef.current !== runGeneration) return;

          const isAborted = err instanceof ApiError && err.code === 'ABORTED';
          const isQuota = isStorageQuotaError(err);
          const quotaMsg = tRef.current('uploads.quotaExceeded');
          const message = isQuota
            ? quotaMsg
            : err instanceof ApiError
              ? err.message
              : tRef.current('uploads.uploadError');

          setTasks((prev) =>
            trimFinishedHistory(
              prev.map((t) =>
                t.id === taskId
                  ? {
                      ...t,
                      status: isAborted ? ('aborted' as const) : ('error' as const),
                      error: isAborted ? tRef.current('uploads.canceled') : message,
                    }
                  : t
              )
            )
          );

          if (!isAborted) {
            if (isQuota) {
              const now = Date.now();
              if (now - lastQuotaToastAtRef.current >= QUOTA_TOAST_COOLDOWN_MS) {
                lastQuotaToastAtRef.current = now;
                toast?.notify(quotaMsg, 'danger');
              }
            } else {
              toast?.notify(
                tRef.current('uploads.uploadFileError', { name: file.name, message }),
                'danger'
              );
            }
          }

          pumpQueueRef.current();
        });
    }
  }, [scheduleProgressUpdate, toast]);

  pumpQueueRef.current = pumpQueue;

  const enqueueTargets = useCallback(
    (targets: Array<{ file: File; folderId: string | null }>) => {
      if (targets.length === 0) return;

      const hasOngoing = activeHandlesRef.current.size > 0 || queueRef.current.length > 0;
      if (!hasOngoing || activeBatchIdRef.current === null) {
        batchSeqRef.current += 1;
        activeBatchIdRef.current = batchSeqRef.current;
      }
      const batchId = activeBatchIdRef.current;

      const newTasks: UploadTask[] = [];
      const newQueueItems: QueuedUploadItem[] = [];

      for (const { file, folderId } of targets) {
        const taskId = `${Date.now()}-${Math.random().toString(36).slice(2, 9)}`;

        if (maxUploadBytes > 0 && file.size > maxUploadBytes) {
          const limitLabel = formatBytes(maxUploadBytes);
          const fileLabel = formatBytes(file.size);
          const errMsg = tRef.current('uploads.exceedsLimitShort', { limit: limitLabel });
          newTasks.push({
            id: taskId,
            name: file.name,
            sizeBytes: file.size,
            folderId,
            percent: 0,
            status: 'error',
            error: errMsg,
            batchId,
          });
          toast?.notify(
            tRef.current('uploads.exceedsLimitToast', {
              name: file.name,
              size: fileLabel,
              limit: limitLabel,
            }),
            'danger'
          );
          continue;
        }

        newTasks.push({
          id: taskId,
          name: file.name,
          sizeBytes: file.size,
          folderId,
          percent: 0,
          status: 'queued',
          batchId,
        });
        newQueueItems.push({ id: taskId, file, folderId, batchId });
      }

      if (newTasks.length > 0) {
        setTasks((prev) => trimFinishedHistory([...newTasks.reverse(), ...prev]));
      }
      if (newQueueItems.length > 0) {
        queueRef.current.push(...newQueueItems);
        pumpQueue();
      }
    },
    [maxUploadBytes, pumpQueue, toast]
  );

  const enqueueFiles = useCallback(
    (files: FileList | File[], folderId: string | null) => {
      const list = Array.from(files);
      if (list.length === 0) return;
      enqueueTargets(list.map((file) => ({ file, folderId })));
    },
    [enqueueTargets]
  );

  const enqueueBatch = useCallback(
    async (batch: ExtractedUploadBatch, rootFolderId: string | null): Promise<void> => {
      if (batch.folders.length === 0 && batch.files.length === 0) {
        return;
      }

      if (batch.folders.length === 0) {
        enqueueTargets(batch.files.map((item) => ({ file: item.file, folderId: rootFolderId })));
        return;
      }

      const runGeneration = sessionGenerationRef.current;
      setPreparingFoldersCount((c) => c + 1);
      try {
        const dirMap = new Map<string, string | null>([['', rootFolderId]]);
        const existingChildrenCache = new Map<string, Folder[]>();
        const failedDirs = new Set<string>();

        const getExistingChildren = async (parentId: string | null): Promise<Folder[]> => {
          const cacheKey = parentId ?? '__root__';
          const cached = existingChildrenCache.get(cacheKey);
          if (cached) return cached;
          const qs = parentId ? `?parent_id=${encodeURIComponent(parentId)}` : '';
          const res = await apiClient.get<FolderContentsResponse>(`/folders${qs}`);
          const list = res.folders ?? [];
          existingChildrenCache.set(cacheKey, list);
          return list;
        };

        for (const dirPath of batch.folders) {
          if (!mountedRef.current || sessionGenerationRef.current !== runGeneration) {
            return;
          }
          const { parentPath, name } = splitDirPath(dirPath);
          if (failedDirs.has(parentPath)) {
            failedDirs.add(dirPath);
            continue;
          }
          const parentId = dirMap.get(parentPath) ?? rootFolderId;

          try {
            const created = await apiClient.post<Folder>('/folders', {
              name,
              parent_id: parentId,
            });
            if (!mountedRef.current || sessionGenerationRef.current !== runGeneration) {
              return;
            }
            dirMap.set(dirPath, created.id);
            const cacheKey = parentId ?? '__root__';
            const cached = existingChildrenCache.get(cacheKey);
            if (cached) {
              cached.push(created);
            }
            folderSeqRef.current += 1;
            setLastFolderCreated({
              seq: folderSeqRef.current,
              parentFolderId: parentId,
              folder: created,
            });
          } catch (err) {
            if (!mountedRef.current || sessionGenerationRef.current !== runGeneration) {
              return;
            }
            let finalErr: unknown = err;

            if (err instanceof ApiError && (err.status === 409 || err.code === 'NAME_CONFLICT')) {
              let resolvedId: string | null = null;
              let lookupFailed = false;
              try {
                const siblings = await getExistingChildren(parentId);
                const match = siblings.find(
                  (f) => f.name.trim().toLowerCase() === name.trim().toLowerCase()
                );
                if (match) {
                  resolvedId = match.id;
                }
              } catch (lookupErr) {
                lookupFailed = true;
                finalErr = lookupErr;
              }

              if (!lookupFailed && !resolvedId) {
                for (let suffix = 1; suffix <= 5; suffix++) {
                  try {
                    const variant = await apiClient.post<Folder>('/folders', {
                      name: `${name} (${suffix})`,
                      parent_id: parentId,
                    });
                    resolvedId = variant.id;
                    if (mountedRef.current) {
                      folderSeqRef.current += 1;
                      setLastFolderCreated({
                        seq: folderSeqRef.current,
                        parentFolderId: parentId,
                        folder: variant,
                      });
                    }
                    break;
                  } catch (variantErr) {
                    if (
                      variantErr instanceof ApiError &&
                      (variantErr.status === 409 || variantErr.code === 'NAME_CONFLICT')
                    ) {
                      continue;
                    }
                    finalErr = variantErr;
                    break;
                  }
                }
              }

              if (resolvedId) {
                dirMap.set(dirPath, resolvedId);
                continue;
              }
            }

            failedDirs.add(dirPath);
            const msg =
              finalErr instanceof ApiError
                ? finalErr.message
                : finalErr instanceof Error && finalErr.message
                  ? finalErr.message
                  : tRef.current('uploads.folderCreateGenericError');
            toast?.notify(
              tRef.current('uploads.folderCreateError', { name, message: msg }),
              'danger'
            );
          }
        }

        if (!mountedRef.current || sessionGenerationRef.current !== runGeneration) return;

        const fileTargets: Array<{ file: File; folderId: string | null }> = [];
        for (const item of batch.files) {
          if (item.relativeDir && failedDirs.has(item.relativeDir)) {
            continue;
          }
          const targetFolderId = dirMap.has(item.relativeDir)
            ? (dirMap.get(item.relativeDir) ?? null)
            : rootFolderId;
          fileTargets.push({ file: item.file, folderId: targetFolderId });
        }

        if (fileTargets.length > 0) {
          enqueueTargets(fileTargets);
        }
      } finally {
        if (mountedRef.current && sessionGenerationRef.current === runGeneration) {
          setPreparingFoldersCount((c) => Math.max(0, c - 1));
        }
      }
    },
    [enqueueTargets, toast]
  );

  const cancelTask = useCallback((id: string) => {
    const activeHandle = activeHandlesRef.current.get(id);
    if (activeHandle) {
      activeHandle.abort();
      return;
    }

    const queueIdx = queueRef.current.findIndex((item) => item.id === id);
    if (queueIdx !== -1) {
      queueRef.current.splice(queueIdx, 1);
      canceledIdsRef.current.add(id);
      setTasks((prev) =>
        trimFinishedHistory(
          prev.map((t) =>
            t.id === id ? { ...t, status: 'aborted' as const, error: tRef.current('uploads.canceled') } : t
          )
        )
      );
    }
  }, []);

  const clearCompleted = useCallback(() => {
    setTasks((prev) => prev.filter((t) => isTaskActive(t)));
  }, []);

  const clearAll = useCallback(() => {
    sessionGenerationRef.current += 1;
    queueRef.current = [];
    canceledIdsRef.current.clear();
    pendingProgressRef.current.clear();
    if (progressTimerRef.current !== null) {
      window.clearTimeout(progressTimerRef.current);
      progressTimerRef.current = null;
    }
    const activeHandles = Array.from(activeHandlesRef.current.values());
    activeHandlesRef.current.clear();
    for (const handle of activeHandles) {
      handle.abort();
    }
    activeBatchIdRef.current = null;
    setPreparingFoldersCount(0);
    setLastCompleted(null);
    setLastFolderCreated(null);
    setTasks([]);
  }, []);

  // Abort active XHRs and clear all upload state immediately on logout, session revocation, or account switch
  useEffect(() => {
    if (authUserId === undefined) return;
    const prevUserId = prevAuthUserIdRef.current;
    prevAuthUserIdRef.current = authUserId;
    if (
      authUserId === null ||
      (prevUserId !== undefined && prevUserId !== null && prevUserId !== authUserId)
    ) {
      clearAll();
    }
  }, [authUserId, clearAll]);

  const activeCount = useMemo(
    () => tasks.filter((t) => isTaskActive(t)).length,
    [tasks]
  );

  // Warn user before closing or reloading tab while uploads or folder creation are active
  useEffect(() => {
    if (activeCount === 0 && preparingFoldersCount === 0) return;

    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [activeCount, preparingFoldersCount]);

  const value = useMemo<UploadContextValue>(() => {
    const uploading = tasks.filter((t) => t.status === 'uploading');
    const completed = tasks.filter((t) => t.status === 'done');

    let overallPercent = 0;
    if (activeCount > 0) {
      const currentBatchId = activeBatchIdRef.current;
      const batchTasks =
        currentBatchId !== null
          ? tasks.filter(
              (t) =>
                t.batchId === currentBatchId &&
                (t.status === 'uploading' || t.status === 'queued' || t.status === 'done')
            )
          : tasks.filter((t) => isTaskActive(t));

      if (batchTasks.length > 0) {
        let weightedSum = 0;
        let totalWeight = 0;
        for (const t of batchTasks) {
          const weight = Math.max(1, t.sizeBytes);
          const pct = t.status === 'done' ? 100 : t.status === 'uploading' ? t.percent : 0;
          weightedSum += weight * pct;
          totalWeight += weight;
        }
        overallPercent = totalWeight > 0 ? Math.round(weightedSum / totalWeight) : 0;
      }
    } else if (tasks.length > 0 && completed.length > 0) {
      overallPercent = 100;
    }

    return {
      tasks,
      activeCount,
      uploadingCount: uploading.length,
      completedCount: completed.length,
      overallPercent,
      maxUploadBytes,
      lastCompleted,
      lastFolderCreated,
      enqueueFiles,
      enqueueBatch,
      cancelTask,
      clearCompleted,
      clearAll,
    };
  }, [
    tasks,
    activeCount,
    maxUploadBytes,
    lastCompleted,
    lastFolderCreated,
    enqueueFiles,
    enqueueBatch,
    cancelTask,
    clearCompleted,
    clearAll,
  ]);

  return <UploadContext.Provider value={value}>{children}</UploadContext.Provider>;
}

export function useUploads(): UploadContextValue {
  const ctx = useContext(UploadContext);
  if (!ctx) {
    throw new Error('useUploads must be used within an UploadProvider');
  }
  return ctx;
}

export function useOptionalUploads(): UploadContextValue | null {
  return useContext(UploadContext);
}
