import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { apiClient, ApiError } from '../api/apiClient';
import { useAuth } from './useAuth';
import { translate, useI18n } from '../i18n';

export const MAX_FILE_HISTORY_ENTRIES = 50;

const STORAGE_KEY_PREFIX = 'nexxa:file-history:v1:';
const ANON_STORAGE_SCOPE = 'anon';

export interface CreateFolderHistoryEntry {
  type: 'create_folder';
  id: string;
  name: string;
  parentFolderId: string | null;
}

export interface CopyHistoryItem {
  itemType: 'file' | 'folder';
  createdId: string;
  name: string;
}

export interface CopyHistoryEntry {
  type: 'copy';
  items: CopyHistoryItem[];
}

export interface MoveHistoryItem {
  itemType: 'file' | 'folder';
  id: string;
  fromFolderId: string | null;
  toFolderId: string | null;
}

export interface MoveHistoryEntry {
  type: 'move';
  items: MoveHistoryItem[];
}

export interface DeleteHistoryItem {
  itemType: 'file' | 'folder';
  id: string;
}

export interface DeleteHistoryEntry {
  type: 'delete';
  items: DeleteHistoryItem[];
}

export type FileHistoryEntry =
  | CreateFolderHistoryEntry
  | CopyHistoryEntry
  | MoveHistoryEntry
  | DeleteHistoryEntry;

export interface HistoryActionResult {
  applied: boolean;
  entry?: FileHistoryEntry;
  error?: string;
}

export interface FileHistoryContextValue {
  undoStack: FileHistoryEntry[];
  redoStack: FileHistoryEntry[];
  canUndo: boolean;
  canRedo: boolean;
  isApplying: boolean;
  record: (entry: FileHistoryEntry) => void;
  undo: () => Promise<HistoryActionResult>;
  redo: () => Promise<HistoryActionResult>;
  clear: () => void;
}

interface StoredHistorySnapshot {
  undoStack: FileHistoryEntry[];
  redoStack: FileHistoryEntry[];
}

const FileHistoryContext = createContext<FileHistoryContextValue | null>(null);

const NOOP_HISTORY_CONTEXT: FileHistoryContextValue = {
  undoStack: [],
  redoStack: [],
  canUndo: false,
  canRedo: false,
  isApplying: false,
  record: () => {},
  undo: async () => ({ applied: false }),
  redo: async () => ({ applied: false }),
  clear: () => {},
};

export function getFileHistoryStorageKey(scope: string): string {
  return `${STORAGE_KEY_PREFIX}${scope}`;
}

function isValidHistoryEntry(value: unknown): value is FileHistoryEntry {
  if (!value || typeof value !== 'object') return false;
  const candidate = value as Record<string, unknown>;
  switch (candidate.type) {
    case 'create_folder':
      return (
        typeof candidate.id === 'string' &&
        candidate.id.length > 0 &&
        typeof candidate.name === 'string' &&
        (candidate.parentFolderId === null || typeof candidate.parentFolderId === 'string')
      );
    case 'copy':
      return (
        Array.isArray(candidate.items) &&
        candidate.items.length > 0 &&
        candidate.items.every(
          (item) =>
            item &&
            typeof item === 'object' &&
            ((item as CopyHistoryItem).itemType === 'file' || (item as CopyHistoryItem).itemType === 'folder') &&
            typeof (item as CopyHistoryItem).createdId === 'string' &&
            typeof (item as CopyHistoryItem).name === 'string'
        )
      );
    case 'move':
      return (
        Array.isArray(candidate.items) &&
        candidate.items.length > 0 &&
        candidate.items.every(
          (item) =>
            item &&
            typeof item === 'object' &&
            ((item as MoveHistoryItem).itemType === 'file' || (item as MoveHistoryItem).itemType === 'folder') &&
            typeof (item as MoveHistoryItem).id === 'string' &&
            ((item as MoveHistoryItem).fromFolderId === null || typeof (item as MoveHistoryItem).fromFolderId === 'string') &&
            ((item as MoveHistoryItem).toFolderId === null || typeof (item as MoveHistoryItem).toFolderId === 'string')
        )
      );
    case 'delete':
      return (
        Array.isArray(candidate.items) &&
        candidate.items.length > 0 &&
        candidate.items.every(
          (item) =>
            item &&
            typeof item === 'object' &&
            ((item as DeleteHistoryItem).itemType === 'file' || (item as DeleteHistoryItem).itemType === 'folder') &&
            typeof (item as DeleteHistoryItem).id === 'string'
        )
      );
    default:
      return false;
  }
}

function readSnapshotFromSessionStorage(storageKey: string): StoredHistorySnapshot {
  if (typeof window === 'undefined' || !window.sessionStorage) {
    return { undoStack: [], redoStack: [] };
  }
  try {
    const raw = window.sessionStorage.getItem(storageKey);
    if (!raw) return { undoStack: [], redoStack: [] };
    const parsed = JSON.parse(raw) as Partial<StoredHistorySnapshot>;
    const undoStack = Array.isArray(parsed.undoStack)
      ? parsed.undoStack.filter(isValidHistoryEntry).slice(0, MAX_FILE_HISTORY_ENTRIES)
      : [];
    const redoStack = Array.isArray(parsed.redoStack)
      ? parsed.redoStack.filter(isValidHistoryEntry).slice(0, MAX_FILE_HISTORY_ENTRIES)
      : [];
    return { undoStack, redoStack };
  } catch {
    return { undoStack: [], redoStack: [] };
  }
}

function writeSnapshotToSessionStorage(storageKey: string, snapshot: StoredHistorySnapshot): void {
  if (typeof window === 'undefined' || !window.sessionStorage) return;
  try {
    if (snapshot.undoStack.length === 0 && snapshot.redoStack.length === 0) {
      window.sessionStorage.removeItem(storageKey);
      return;
    }
    window.sessionStorage.setItem(storageKey, JSON.stringify(snapshot));
  } catch {
    // Ignore sessionStorage quota or private-mode errors
  }
}

function removeSnapshotFromSessionStorage(storageKey: string): void {
  if (typeof window === 'undefined' || !window.sessionStorage) return;
  try {
    window.sessionStorage.removeItem(storageKey);
  } catch {
    // Ignore storage errors
  }
}

function extractErrorMessage(err: unknown, fallback: string): string {
  if (err instanceof ApiError) return err.message;
  if (err instanceof Error && err.message) return err.message;
  return fallback;
}

async function applyUndoEntry(
  entry: FileHistoryEntry,
  locale: string
): Promise<{ appliedCount: number; firstError: string | null }> {
  let appliedCount = 0;
  let firstError: string | null = null;

  if (entry.type === 'create_folder') {
    try {
      await apiClient.delete(`/folders/${entry.id}`);
      appliedCount += 1;
    } catch (err) {
      firstError = extractErrorMessage(err, translate(locale, 'files.undoCreateFolderError'));
    }
    return { appliedCount, firstError };
  }

  if (entry.type === 'copy') {
    // Soft-delete copied files first, then copied folders sequentially
    const ordered = [
      ...entry.items.filter((i) => i.itemType === 'file'),
      ...entry.items.filter((i) => i.itemType === 'folder'),
    ];
    for (const item of ordered) {
      try {
        const endpoint = item.itemType === 'folder' ? `/folders/${item.createdId}` : `/files/${item.createdId}`;
        await apiClient.delete(endpoint);
        appliedCount += 1;
      } catch (err) {
        if (!firstError) {
          firstError = extractErrorMessage(err, translate(locale, 'files.undoCopyError'));
        }
      }
    }
    return { appliedCount, firstError };
  }

  if (entry.type === 'move') {
    for (const item of entry.items) {
      try {
        if (item.itemType === 'folder') {
          await apiClient.patch(`/folders/${item.id}`, {
            parent_id: item.fromFolderId,
            move_to_root: item.fromFolderId === null,
          });
        } else {
          await apiClient.patch(`/files/${item.id}`, {
            folder_id: item.fromFolderId,
            move_to_root: item.fromFolderId === null,
          });
        }
        appliedCount += 1;
      } catch (err) {
        if (!firstError) {
          firstError = extractErrorMessage(err, translate(locale, 'files.undoMoveError'));
        }
      }
    }
    return { appliedCount, firstError };
  }

  // delete -> restore folders first, then files sequentially
  const ordered = [
    ...entry.items.filter((i) => i.itemType === 'folder'),
    ...entry.items.filter((i) => i.itemType === 'file'),
  ];
  for (const item of ordered) {
    try {
      await apiClient.post('/trash/restore', {
        item_type: item.itemType,
        item_id: item.id,
      });
      appliedCount += 1;
    } catch (err) {
      if (!firstError) {
        firstError = extractErrorMessage(err, translate(locale, 'files.undoDeleteError'));
      }
    }
  }
  return { appliedCount, firstError };
}

async function applyRedoEntry(
  entry: FileHistoryEntry,
  locale: string
): Promise<{ appliedCount: number; firstError: string | null }> {
  let appliedCount = 0;
  let firstError: string | null = null;

  if (entry.type === 'create_folder') {
    try {
      await apiClient.post('/trash/restore', {
        item_type: 'folder',
        item_id: entry.id,
      });
      appliedCount += 1;
    } catch (err) {
      firstError = extractErrorMessage(err, translate(locale, 'files.redoCreateFolderError'));
    }
    return { appliedCount, firstError };
  }

  if (entry.type === 'copy') {
    // Restore folders first, then files sequentially so exact created IDs stay intact
    const ordered = [
      ...entry.items.filter((i) => i.itemType === 'folder'),
      ...entry.items.filter((i) => i.itemType === 'file'),
    ];
    for (const item of ordered) {
      try {
        await apiClient.post('/trash/restore', {
          item_type: item.itemType,
          item_id: item.createdId,
        });
        appliedCount += 1;
      } catch (err) {
        if (!firstError) {
          firstError = extractErrorMessage(err, translate(locale, 'files.redoCopyError'));
        }
      }
    }
    return { appliedCount, firstError };
  }

  if (entry.type === 'move') {
    for (const item of entry.items) {
      try {
        if (item.itemType === 'folder') {
          await apiClient.patch(`/folders/${item.id}`, {
            parent_id: item.toFolderId,
            move_to_root: item.toFolderId === null,
          });
        } else {
          await apiClient.patch(`/files/${item.id}`, {
            folder_id: item.toFolderId,
            move_to_root: item.toFolderId === null,
          });
        }
        appliedCount += 1;
      } catch (err) {
        if (!firstError) {
          firstError = extractErrorMessage(err, translate(locale, 'files.redoMoveError'));
        }
      }
    }
    return { appliedCount, firstError };
  }

  // delete -> soft-delete files first, then folders sequentially
  const ordered = [
    ...entry.items.filter((i) => i.itemType === 'file'),
    ...entry.items.filter((i) => i.itemType === 'folder'),
  ];
  for (const item of ordered) {
    try {
      const endpoint = item.itemType === 'folder' ? `/folders/${item.id}` : `/files/${item.id}`;
      await apiClient.delete(endpoint);
      appliedCount += 1;
    } catch (err) {
      if (!firstError) {
        firstError = extractErrorMessage(err, translate(locale, 'files.redoDeleteError'));
      }
    }
  }
  return { appliedCount, firstError };
}

function useOptionalAuthScope(): {
  hasAuthProvider: boolean;
  isLoading: boolean;
  userId: string | null;
} {
  try {
    const auth = useAuth();
    return {
      hasAuthProvider: true,
      isLoading: auth.isLoading,
      userId: auth.user?.id ?? null,
    };
  } catch {
    return {
      hasAuthProvider: false,
      isLoading: false,
      userId: null,
    };
  }
}

export interface FileHistoryProviderProps {
  children: React.ReactNode;
  /** Optional explicit user ID override (primarily for tests or custom wiring). */
  userId?: string | null;
}

export function FileHistoryProvider({ children, userId: explicitUserId }: FileHistoryProviderProps) {
  const auth = useOptionalAuthScope();
  const { locale } = useI18n();
  const localeRef = useRef(locale);
  localeRef.current = locale;

  const resolvedScope = useMemo<string | null>(() => {
    if (explicitUserId !== undefined) {
      return explicitUserId ? explicitUserId : null;
    }
    if (auth.hasAuthProvider) {
      if (auth.isLoading) return null;
      return auth.userId;
    }
    return ANON_STORAGE_SCOPE;
  }, [explicitUserId, auth.hasAuthProvider, auth.isLoading, auth.userId]);

  const storageKey = resolvedScope ? getFileHistoryStorageKey(resolvedScope) : null;

  const initialSnapshot = useMemo<StoredHistorySnapshot>(() => {
    if (!storageKey) return { undoStack: [], redoStack: [] };
    return readSnapshotFromSessionStorage(storageKey);
    // Initial hydration happens on first mount; subsequent scope transitions are handled in the effect below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const [undoStack, setUndoStack] = useState<FileHistoryEntry[]>(initialSnapshot.undoStack);
  const [redoStack, setRedoStack] = useState<FileHistoryEntry[]>(initialSnapshot.redoStack);
  const [isApplying, setIsApplying] = useState(false);

  const undoStackRef = useRef<FileHistoryEntry[]>(undoStack);
  undoStackRef.current = undoStack;

  const redoStackRef = useRef<FileHistoryEntry[]>(redoStack);
  redoStackRef.current = redoStack;

  const isApplyingRef = useRef(false);
  const prevStorageKeyRef = useRef<string | null>(storageKey);

  // Synchronize stacks on user login / logout / user switch
  useEffect(() => {
    const prevKey = prevStorageKeyRef.current;
    if (prevKey === storageKey) return;

    // Clear previous user's sessionStorage entry on logout or account switch
    if (prevKey) {
      removeSnapshotFromSessionStorage(prevKey);
    }
    prevStorageKeyRef.current = storageKey;

    if (!storageKey) {
      undoStackRef.current = [];
      redoStackRef.current = [];
      setUndoStack([]);
      setRedoStack([]);
      return;
    }

    const hydrated = readSnapshotFromSessionStorage(storageKey);
    undoStackRef.current = hydrated.undoStack;
    redoStackRef.current = hydrated.redoStack;
    setUndoStack(hydrated.undoStack);
    setRedoStack(hydrated.redoStack);
  }, [storageKey]);

  const commitStacks = useCallback(
    (nextUndo: FileHistoryEntry[], nextRedo: FileHistoryEntry[]) => {
      undoStackRef.current = nextUndo;
      redoStackRef.current = nextRedo;
      setUndoStack(nextUndo);
      setRedoStack(nextRedo);
      if (storageKey) {
        writeSnapshotToSessionStorage(storageKey, {
          undoStack: nextUndo,
          redoStack: nextRedo,
        });
      }
    },
    [storageKey]
  );

  const record = useCallback(
    (entry: FileHistoryEntry) => {
      if (!isValidHistoryEntry(entry)) return;
      const nextUndo = [entry, ...undoStackRef.current].slice(0, MAX_FILE_HISTORY_ENTRIES);
      commitStacks(nextUndo, []);
    },
    [commitStacks]
  );

  const clear = useCallback(() => {
    commitStacks([], []);
  }, [commitStacks]);

  const undo = useCallback(async (): Promise<HistoryActionResult> => {
    if (isApplyingRef.current) {
      return { applied: false };
    }
    const currentUndo = undoStackRef.current;
    if (currentUndo.length === 0) {
      return { applied: false };
    }

    const [entry, ...restUndo] = currentUndo;
    isApplyingRef.current = true;
    setIsApplying(true);

    try {
      const { appliedCount, firstError } = await applyUndoEntry(entry, localeRef.current);
      if (appliedCount === 0 && firstError) {
        return { applied: false, entry, error: firstError };
      }

      const nextRedo = [entry, ...redoStackRef.current].slice(0, MAX_FILE_HISTORY_ENTRIES);
      commitStacks(restUndo, nextRedo);
      return {
        applied: true,
        entry,
        error: firstError ?? undefined,
      };
    } finally {
      isApplyingRef.current = false;
      setIsApplying(false);
    }
  }, [commitStacks]);

  const redo = useCallback(async (): Promise<HistoryActionResult> => {
    if (isApplyingRef.current) {
      return { applied: false };
    }
    const currentRedo = redoStackRef.current;
    if (currentRedo.length === 0) {
      return { applied: false };
    }

    const [entry, ...restRedo] = currentRedo;
    isApplyingRef.current = true;
    setIsApplying(true);

    try {
      const { appliedCount, firstError } = await applyRedoEntry(entry, localeRef.current);
      if (appliedCount === 0 && firstError) {
        return { applied: false, entry, error: firstError };
      }

      const nextUndo = [entry, ...undoStackRef.current].slice(0, MAX_FILE_HISTORY_ENTRIES);
      commitStacks(nextUndo, restRedo);
      return {
        applied: true,
        entry,
        error: firstError ?? undefined,
      };
    } finally {
      isApplyingRef.current = false;
      setIsApplying(false);
    }
  }, [commitStacks]);

  const value = useMemo<FileHistoryContextValue>(
    () => ({
      undoStack,
      redoStack,
      canUndo: undoStack.length > 0 && !isApplying,
      canRedo: redoStack.length > 0 && !isApplying,
      isApplying,
      record,
      undo,
      redo,
      clear,
    }),
    [undoStack, redoStack, isApplying, record, undo, redo, clear]
  );

  return <FileHistoryContext.Provider value={value}>{children}</FileHistoryContext.Provider>;
}

export function useFileHistory(): FileHistoryContextValue {
  const ctx = useContext(FileHistoryContext);
  return ctx ?? NOOP_HISTORY_CONTEXT;
}
