import React, { useCallback, useEffect, useRef, useState } from 'react';
import { useBlocker, useNavigate, useParams } from 'react-router-dom';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import {
  Plus,
  Pin,
  Trash2,
  Eye,
  Columns2,
  PenLine,
  Tag,
  X,
  Calendar,
  Save,
  AlertTriangle,
  StickyNote,
  Maximize2,
  Minimize2,
} from 'lucide-react';
import { apiClient, ApiError } from '../../api/apiClient';
import { useToast } from '../../components/ui/Toast';
import { usePreferences } from '../../hooks/useAuth';
import { useOptionalRealtime } from '../../hooks/useRealtime';
import { useI18n } from '../../i18n';
import { Button } from '../../components/ui/Button';
import { Input } from '../../components/ui/Input';
import { Modal } from '../../components/ui/Modal';
import { Badge, EmptyState, Spinner } from '../../components/ui/Badge';
import { formatDateTime } from '../../utils/formatDate';
import type { NoteDetail, NoteRealtimePayload, NoteSummary, PaginatedResponse, TagCount } from '../../types/api';

type EditorView = 'write' | 'split' | 'preview';
type SaveStatus = 'idle' | 'dirty' | 'saving' | 'saved';

interface SavedNoteSnapshot {
  title: string;
  content: string;
  tags: string[];
  isPinned: boolean;
  updatedAt: string;
  version?: number;
}

function isSameNoteContent(
  a: { title: string; content: string; tags: string[]; isPinned: boolean },
  b: { title: string; content: string; tags: string[]; isPinned: boolean }
): boolean {
  return (
    a.title === b.title &&
    a.content === b.content &&
    a.isPinned === b.isPinned &&
    a.tags.length === b.tags.length &&
    a.tags.every((tag, idx) => tag === b.tags[idx])
  );
}

export const LARGE_NOTE_THRESHOLD = 500_000;
export const NOTES_PAGE_SIZE = 50;
export const KEEPALIVE_MAX_BYTES = 60 * 1024;
const NOTES_MAX_BACKEND_LIMIT = 200;
const EXCERPT_SCAN_LIMIT = 2048;

const MARKDOWN_COMPONENTS: React.ComponentProps<typeof ReactMarkdown>['components'] = {
  a: ({ node: _node, href, children, ...props }) => {
    const isHashAnchor = typeof href === 'string' && href.startsWith('#');
    if (isHashAnchor) {
      return (
        <a href={href} {...props}>
          {children}
        </a>
      );
    }
    return (
      <a href={href} target="_blank" rel="noopener noreferrer" {...props}>
        {children}
      </a>
    );
  },
};

function mergeNotesUnique(existing: NoteSummary[], incoming: NoteSummary[]): NoteSummary[] {
  const seen = new Set(existing.map((n) => n.id));
  const merged = [...existing];
  for (const item of incoming) {
    if (!seen.has(item.id)) {
      seen.add(item.id);
      merged.push(item);
    }
  }
  return merged;
}

/**
 * Strips Markdown formatting and HTML tags so unopened note cards display clean plain text.
 * Truncates to the first 2048 characters before running regexes to keep large notes instant.
 */
export function stripMarkdownExcerpt(content: string, maxChars = 200): string {
  const sample = content.length > EXCERPT_SCAN_LIMIT ? content.slice(0, EXCERPT_SCAN_LIMIT) : content;
  const cleaned = sample
    .replace(/\r\n/g, '\n')
    .replace(/^[ \t]*```[a-zA-Z0-9_+-]*[ \t]*$/gm, '')
    .replace(/^[ \t]*\|?(?:[ \t]*:?-{3,}:?[ \t]*\|)+[ \t]*:?-{3,}:?[ \t]*\|?[ \t]*$/gm, '')
    .replace(/^[ \t]*(?:[-*_][ \t]*){3,}$/gm, '')
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]+)\]\[[^\]]*\]/g, '$1')
    .replace(/`+([^`]+)`+/g, '$1')
    .replace(/^[ \t]*#{1,6}[ \t]+/gm, '')
    .replace(/^[ \t]*(?:>[ \t]?)+/gm, '')
    .replace(/^[ \t]*[-*+][ \t]+\[[ xX]\][ \t]+/gm, '')
    .replace(/^[ \t]*(?:[-*+]|\d+[.)])[ \t]+/gm, '')
    .replace(/<[^>]+>/g, ' ')
    .replace(/\*\*\*([^*]+)\*\*\*|___([^_]+)___/g, '$1$2')
    .replace(/\*\*([^*]+)\*\*|__([^_]+)__/g, '$1$2')
    .replace(/~~([^~]+)~~/g, '$1')
    .replace(/\*([^*\n]+)\*/g, '$1')
    .replace(/(^|[^a-zA-Z0-9\u00C0-\u024F])_([^_\n]+)_(?=[^a-zA-Z0-9\u00C0-\u024F]|$)/g, '$1$2')
    .replace(/\\([\\`*_{}[\]()#+\-.!~>|])/g, '$1')
    .replace(/\|/g, ' ')
    .replace(/\s+/g, ' ')
    .trim();

  if (cleaned.length <= maxChars) return cleaned;
  return `${cleaned.slice(0, maxChars - 1)}…`;
}

export function NotesPage() {
  const { noteId } = useParams<{ noteId?: string }>();
  const navigate = useNavigate();
  const { notify } = useToast();
  const prefs = usePreferences();
  const realtime = useOptionalRealtime();
  const { t } = useI18n();

  // List & filter state
  const [notes, setNotes] = useState<NoteSummary[]>([]);
  const [totalNotes, setTotalNotes] = useState(0);
  const [allTags, setAllTags] = useState<TagCount[]>([]);
  const [loadingList, setLoadingList] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [selectedTag, setSelectedTag] = useState('');
  const [showDateFilter, setShowDateFilter] = useState(false);
  const [dateFrom, setDateFrom] = useState('');
  const [dateTo, setDateTo] = useState('');

  // Active note editor state
  const [activeNote, setActiveNote] = useState<NoteDetail | null>(null);
  const [loadingNote, setLoadingNote] = useState(false);
  const [title, setTitle] = useState('');
  const [content, setContent] = useState('');
  const [tags, setTags] = useState<string[]>([]);
  const [isPinned, setIsPinned] = useState(false);
  const [tagInput, setTagInput] = useState('');
  const [editorView, setEditorView] = useState<EditorView>('split');
  const [isExpanded, setIsExpanded] = useState(false);
  const [forceLargePreview, setForceLargePreview] = useState(false);
  const [saveStatus, setSaveStatus] = useState<SaveStatus>('idle');
  const [conflictOpen, setConflictOpen] = useState(false);
  const [conflictMessage, setConflictMessage] = useState<string | null>(null);
  const [savingConflictCopy, setSavingConflictCopy] = useState(false);
  const [confirmDeleteOpen, setConfirmDeleteOpen] = useState(false);
  const [deleting, setDeleting] = useState(false);

  const isMountedRef = useRef(true);
  const autosaveTimer = useRef<number | null>(null);
  const listRefreshTimer = useRef<number | null>(null);
  const activeNoteIdRef = useRef<string | null>(null);
  const activeNoteRef = useRef<NoteDetail | null>(null);
  const titleRef = useRef('');
  const contentRef = useRef('');
  const tagsRef = useRef<string[]>([]);
  const isPinnedRef = useRef(false);
  const saveStatusRef = useRef<SaveStatus>('idle');
  const conflictOpenRef = useRef(false);
  const inFlightSaveRef = useRef<Promise<boolean> | null>(null);
  const inFlightSavesRef = useRef<Map<string, Promise<boolean>>>(new Map());
  const pendingRemoteVersionByNoteRef = useRef<Map<string, number>>(new Map());
  const deletingNoteIdsRef = useRef<Set<string>>(new Set());
  const bypassNavigationGuardRef = useRef(false);
  const flushingNavigationRef = useRef(false);
  const loadedNotesCountRef = useRef(0);
  const listRequestIdRef = useRef(0);
  const lastSavedRef = useRef<SavedNoteSnapshot | null>(null);
  const lastSavedByNoteRef = useRef<Map<string, SavedNoteSnapshot>>(new Map());
  const lastExitFlushRef = useRef<{
    id: string;
    title: string;
    content: string;
    tags: string[];
    isPinned: boolean;
  } | null>(null);

  activeNoteIdRef.current = noteId ?? activeNote?.id ?? null;
  activeNoteRef.current = activeNote;
  titleRef.current = title;
  contentRef.current = content;
  tagsRef.current = tags;
  isPinnedRef.current = isPinned;
  saveStatusRef.current = saveStatus;
  conflictOpenRef.current = conflictOpen;
  loadedNotesCountRef.current = notes.length;

  const hasUnsavedChanges = useCallback((): boolean => {
    if (!activeNoteRef.current) return false;
    if (saveStatusRef.current === 'dirty') return true;
    const saved = lastSavedRef.current;
    if (!saved) return false;
    if (
      titleRef.current !== saved.title ||
      contentRef.current !== saved.content ||
      isPinnedRef.current !== saved.isPinned
    ) {
      return true;
    }
    if (
      tagsRef.current.length !== saved.tags.length ||
      tagsRef.current.some((tag, idx) => tag !== saved.tags[idx])
    ) {
      return true;
    }
    return false;
  }, []);

  const isLargeNote = content.length > LARGE_NOTE_THRESHOLD;
  const effectiveEditorView: EditorView =
    isLargeNote && !forceLargePreview && editorView !== 'write' ? 'write' : editorView;

  const clearAutosaveTimer = useCallback(() => {
    if (autosaveTimer.current !== null) {
      window.clearTimeout(autosaveTimer.current);
      autosaveTimer.current = null;
    }
  }, []);

  const buildNotesQuery = useCallback(
    (limit: number, offset: number) => {
      const params = new URLSearchParams();
      if (selectedTag) params.set('tag', selectedTag);
      if (dateFrom) params.set('date_from', dateFrom);
      if (dateTo) params.set('date_to', dateTo);
      params.set('limit', String(limit));
      params.set('offset', String(offset));
      return params.toString();
    },
    [selectedTag, dateFrom, dateTo]
  );

  const loadList = useCallback(
    async (silent = false) => {
      const reqId = ++listRequestIdRef.current;
      if (!silent) {
        loadedNotesCountRef.current = 0;
        setLoadingList(true);
        setLoadingMore(false);
      }
      try {
        const targetCount = silent ? Math.max(NOTES_PAGE_SIZE, loadedNotesCountRef.current) : NOTES_PAGE_SIZE;
        const firstLimit = Math.min(targetCount, NOTES_MAX_BACKEND_LIMIT);

        const [firstNotesRes, tagsRes] = await Promise.all([
          apiClient.get<PaginatedResponse<NoteSummary>>(`/notes?${buildNotesQuery(firstLimit, 0)}`),
          apiClient.get<{ items: TagCount[] }>('/notes/tags'),
        ]);
        if (reqId !== listRequestIdRef.current) return;

        let collected = mergeNotesUnique([], firstNotesRes.items ?? []);
        let total = typeof firstNotesRes.total === 'number' ? firstNotesRes.total : collected.length;

        while (silent && collected.length < targetCount && collected.length < total) {
          const remaining = targetCount - collected.length;
          const chunkLimit = Math.min(remaining, NOTES_MAX_BACKEND_LIMIT);
          const nextRes = await apiClient.get<PaginatedResponse<NoteSummary>>(
            `/notes?${buildNotesQuery(chunkLimit, collected.length)}`
          );
          if (reqId !== listRequestIdRef.current) return;
          const nextItems = nextRes.items ?? [];
          if (typeof nextRes.total === 'number') {
            total = nextRes.total;
          }
          if (nextItems.length === 0) break;
          const prevLen = collected.length;
          collected = mergeNotesUnique(collected, nextItems);
          if (collected.length === prevLen) break;
        }

        setNotes(collected);
        setTotalNotes(total);
        setAllTags(tagsRes.items ?? []);
      } catch (err) {
        if (reqId !== listRequestIdRef.current) return;
        if (!silent) {
          notify(err instanceof ApiError ? err.message : t('notes.loadListError'), 'danger');
        }
      } finally {
        if (!silent && reqId === listRequestIdRef.current) {
          setLoadingList(false);
        }
      }
    },
    [buildNotesQuery, notify, t]
  );

  const handleLoadMore = useCallback(async () => {
    if (loadingMore || loadingList || notes.length >= totalNotes) return;
    const reqId = listRequestIdRef.current;
    const nextOffset = notes.length;
    setLoadingMore(true);
    try {
      const res = await apiClient.get<PaginatedResponse<NoteSummary>>(
        `/notes?${buildNotesQuery(NOTES_PAGE_SIZE, nextOffset)}`
      );
      if (reqId !== listRequestIdRef.current) return;
      const incoming = res.items ?? [];
      setNotes((prev) => mergeNotesUnique(prev, incoming));
      setTotalNotes((prevTotal) =>
        typeof res.total === 'number' ? res.total : Math.max(prevTotal, nextOffset + incoming.length)
      );
    } catch (err) {
      if (reqId !== listRequestIdRef.current) return;
      notify(err instanceof ApiError ? err.message : t('notes.loadListError'), 'danger');
    } finally {
      if (reqId === listRequestIdRef.current) {
        setLoadingMore(false);
      }
    }
  }, [loadingMore, loadingList, notes.length, totalNotes, buildNotesQuery, notify, t]);

  useEffect(() => {
    void loadList(false);
  }, [loadList]);

  const scheduleSilentListRefresh = useCallback(() => {
    if (listRefreshTimer.current !== null) {
      window.clearTimeout(listRefreshTimer.current);
    }
    listRefreshTimer.current = window.setTimeout(() => {
      listRefreshTimer.current = null;
      void loadList(true);
    }, 250);
  }, [loadList]);

  const loadNoteDetail = useCallback(
    async (id: string, silent = false) => {
      if (!silent) setLoadingNote(true);
      setConflictOpen(false);
      setConflictMessage(null);
      setForceLargePreview(false);
      try {
        const detail = await apiClient.get<NoteDetail>(`/notes/${id}`);
        if (activeNoteIdRef.current && activeNoteIdRef.current !== id) {
          return;
        }
        setActiveNote(detail);
        setTitle(detail.title);
        setContent(detail.content);
        setTags(detail.tags ?? []);
        setIsPinned(detail.is_pinned);
        setSaveStatus('idle');
        const snapshot: SavedNoteSnapshot = {
          title: detail.title,
          content: detail.content,
          tags: detail.tags ?? [],
          isPinned: detail.is_pinned,
          updatedAt: detail.updated_at,
          version: detail.version,
        };
        lastSavedRef.current = snapshot;
        lastSavedByNoteRef.current.set(detail.id, snapshot);
        pendingRemoteVersionByNoteRef.current.delete(detail.id);
        if (lastExitFlushRef.current?.id === detail.id) {
          lastExitFlushRef.current = null;
        }
      } catch (err) {
        if (!silent) {
          notify(err instanceof ApiError ? err.message : t('notes.notFound'), 'danger');
          setActiveNote(null);
        }
      } finally {
        if (!silent) setLoadingNote(false);
      }
    },
    [notify, t]
  );

  // Cancel pending autosave immediately when switching notes so old edits never overwrite another note.
  useEffect(() => {
    clearAutosaveTimer();
    setConfirmDeleteOpen(false);
    setConflictOpen(false);
    setConflictMessage(null);
    if (noteId) {
      activeNoteIdRef.current = noteId;
      void loadNoteDetail(noteId, false);
    } else {
      activeNoteIdRef.current = null;
      setActiveNote(null);
      setIsExpanded(false);
    }
  }, [noteId, clearAutosaveTimer, loadNoteDetail]);

  // Live SSE sync for notes across devices
  useEffect(() => {
    if (!realtime) return;
    return realtime.subscribe(
      ['note.created', 'note.updated', 'note.deleted', 'note.restored', 'note.purged', 'resync_required'],
      (event) => {
        scheduleSilentListRefresh();

        const payload = event.data as NoteRealtimePayload;
        const currentId = activeNoteIdRef.current;

        if (payload.origin_client_id && payload.origin_client_id === apiClient.getClientId()) {
          return;
        }

        if (event.type === 'note.updated' && currentId && payload.note_id === currentId) {
          const savedVersion = lastSavedRef.current?.version;
          if (typeof payload.version === 'number' && typeof savedVersion === 'number' && payload.version <= savedVersion) {
            return;
          }
          if (inFlightSavesRef.current.has(currentId)) {
            const incomingVersion =
              typeof payload.version === 'number' ? payload.version : Number.MAX_SAFE_INTEGER;
            const prevPending = pendingRemoteVersionByNoteRef.current.get(currentId) ?? 0;
            if (incomingVersion > prevPending) {
              pendingRemoteVersionByNoteRef.current.set(currentId, incomingVersion);
            }
            return;
          }
          if (saveStatusRef.current === 'dirty' || hasUnsavedChanges()) {
            clearAutosaveTimer();
            setConflictMessage(t('notes.conflictEditedWhileEditing'));
            setConflictOpen(true);
            return;
          }
          if (saveStatusRef.current !== 'saving') {
            void loadNoteDetail(currentId, true);
          }
        } else if (
          (event.type === 'note.deleted' || event.type === 'note.purged') &&
          currentId &&
          payload.note_id === currentId
        ) {
          if (deletingNoteIdsRef.current.has(currentId)) {
            return;
          }
          clearAutosaveTimer();
          setActiveNote(null);
          notify(t('notes.deletedRemotely'), 'info');
          bypassNavigationGuardRef.current = true;
          try {
            navigate('/notes', { replace: true });
          } finally {
            bypassNavigationGuardRef.current = false;
          }
        }
      }
    );
  }, [realtime, scheduleSilentListRefresh, clearAutosaveTimer, hasUnsavedChanges, loadNoteDetail, navigate, notify, t]);

  const persistNote = useCallback(
    async (
      id: string,
      nextTitle: string,
      nextContent: string,
      nextTags: string[],
      nextPinned: boolean,
      forceOverwrite = false,
      options?: { keepalive?: boolean; bestEffort?: boolean }
    ): Promise<boolean> => {
      const keepalive = Boolean(options?.keepalive);
      const bestEffort = Boolean(options?.bestEffort || options?.keepalive);
      if (!bestEffort && activeNoteIdRef.current && activeNoteIdRef.current !== id) {
        return false;
      }

      const previousTask = inFlightSavesRef.current.get(id) ?? null;
      const cleanTitle = nextTitle.trim() || t('notes.untitled');

      let task: Promise<boolean> | null = null;
      task = (async (): Promise<boolean> => {
        if (previousTask) {
          const prevOk = await previousTask;
          if (!prevOk && !forceOverwrite) {
            return false;
          }
        }

        if (!bestEffort && activeNoteIdRef.current && activeNoteIdRef.current !== id) {
          return false;
        }

        const savedBaseline =
          lastSavedByNoteRef.current.get(id) ??
          (activeNoteIdRef.current === id ? lastSavedRef.current : null);

        if (
          bestEffort &&
          !forceOverwrite &&
          savedBaseline &&
          isSameNoteContent(savedBaseline, {
            title: cleanTitle,
            content: nextContent,
            tags: nextTags,
            isPinned: nextPinned,
          })
        ) {
          return true;
        }

        if (isMountedRef.current && activeNoteIdRef.current === id) {
          saveStatusRef.current = 'saving';
          setSaveStatus('saving');
          setConflictOpen(false);
          setConflictMessage(null);
        }

        try {
          const body: Record<string, unknown> = {
            title: cleanTitle,
            content: nextContent,
            tags: nextTags,
            is_pinned: nextPinned,
          };
          if (!forceOverwrite && savedBaseline) {
            if (typeof savedBaseline.version === 'number') {
              body.expected_version = savedBaseline.version;
            }
            if (savedBaseline.updatedAt) {
              body.expected_updated_at = savedBaseline.updatedAt;
            }
          }

          const updated = keepalive
            ? await apiClient.patch<NoteDetail>(`/notes/${id}`, body, { keepalive: true })
            : await apiClient.patch<NoteDetail>(`/notes/${id}`, body);

          const resolvedTitle = typeof updated?.title === 'string' ? updated.title : cleanTitle;
          const resolvedContent = typeof updated?.content === 'string' ? updated.content : nextContent;
          const resolvedTags = Array.isArray(updated?.tags) ? updated.tags : nextTags;
          const resolvedPinned = typeof updated?.is_pinned === 'boolean' ? updated.is_pinned : nextPinned;
          const resolvedUpdatedAt =
            typeof updated?.updated_at === 'string'
              ? updated.updated_at
              : (savedBaseline?.updatedAt ?? new Date().toISOString());
          const resolvedVersion =
            typeof updated?.version === 'number' ? updated.version : savedBaseline?.version;

          const nextSnapshot: SavedNoteSnapshot = {
            title: resolvedTitle,
            content: resolvedContent,
            tags: resolvedTags,
            isPinned: resolvedPinned,
            updatedAt: resolvedUpdatedAt,
            version: resolvedVersion,
          };
          lastSavedByNoteRef.current.set(id, nextSnapshot);
          if (activeNoteIdRef.current === id) {
            lastSavedRef.current = nextSnapshot;
          }

          if (!isMountedRef.current || activeNoteIdRef.current !== id) {
            return true;
          }

          const normalizedUpdated: NoteDetail = {
            id: updated?.id ?? id,
            title: resolvedTitle,
            content: resolvedContent,
            tags: resolvedTags,
            is_pinned: resolvedPinned,
            version: resolvedVersion,
            created_at: updated?.created_at ?? activeNoteRef.current?.created_at ?? resolvedUpdatedAt,
            updated_at: resolvedUpdatedAt,
          };

          setActiveNote(normalizedUpdated);
          const editedWhileInFlight = !isSameNoteContent(
            { title: nextTitle, content: nextContent, tags: nextTags, isPinned: nextPinned },
            {
              title: titleRef.current,
              content: contentRef.current,
              tags: tagsRef.current,
              isPinned: isPinnedRef.current,
            }
          );
          const isLatestTask = inFlightSavesRef.current.get(id) === task;
          if (isLatestTask) {
            const nextStatus: SaveStatus = editedWhileInFlight ? 'dirty' : 'saved';
            saveStatusRef.current = nextStatus;
            setSaveStatus(nextStatus);
          }
          setNotes((prev) =>
            prev.map((n) =>
              n.id === normalizedUpdated.id
                ? {
                    ...n,
                    title: normalizedUpdated.title,
                    excerpt: stripMarkdownExcerpt(normalizedUpdated.content, 200),
                    is_pinned: normalizedUpdated.is_pinned,
                    tags: normalizedUpdated.tags,
                    version: normalizedUpdated.version,
                    updated_at: normalizedUpdated.updated_at,
                  }
                : n
            )
          );

          if (isLatestTask) {
            const pendingRemoteVer = pendingRemoteVersionByNoteRef.current.get(id);
            pendingRemoteVersionByNoteRef.current.delete(id);
            if (
              pendingRemoteVer !== undefined &&
              (typeof resolvedVersion !== 'number' || pendingRemoteVer > resolvedVersion)
            ) {
              if (editedWhileInFlight || hasUnsavedChanges()) {
                clearAutosaveTimer();
                setConflictMessage(t('notes.conflictEditedWhileEditing'));
                setConflictOpen(true);
              } else {
                void loadNoteDetail(id, true);
              }
            }
          }
          return true;
        } catch (err) {
          pendingRemoteVersionByNoteRef.current.delete(id);
          if (lastExitFlushRef.current?.id === id) {
            lastExitFlushRef.current = null;
          }
          if (!isMountedRef.current || activeNoteIdRef.current !== id) {
            return false;
          }
          saveStatusRef.current = 'dirty';
          setSaveStatus('dirty');
          if (err instanceof ApiError && (err.status === 409 || err.code === 'CONFLICT_MODIFIED')) {
            setConflictMessage(t('notes.conflictEditedRemotely'));
            setConflictOpen(true);
          } else {
            notify(err instanceof ApiError ? err.message : t('notes.saveError'), 'danger');
          }
          return false;
        }
      })();

      inFlightSavesRef.current.set(id, task);
      inFlightSaveRef.current = task;
      try {
        return await task;
      } finally {
        if (inFlightSavesRef.current.get(id) === task) {
          inFlightSavesRef.current.delete(id);
        }
        if (inFlightSaveRef.current === task) {
          inFlightSaveRef.current = null;
        }
      }
    },
    [clearAutosaveTimer, hasUnsavedChanges, loadNoteDetail, notify, t]
  );

  const flushActiveNote = useCallback(async (): Promise<boolean> => {
    const currentNote = activeNoteRef.current;
    if (!currentNote) return true;
    clearAutosaveTimer();

    const currentInFlight = inFlightSavesRef.current.get(currentNote.id) ?? inFlightSaveRef.current;
    if (currentInFlight) {
      const inFlightOk = await currentInFlight;
      if (!inFlightOk) return false;
    }

    if (!activeNoteRef.current || activeNoteRef.current.id !== currentNote.id) return true;
    if (!hasUnsavedChanges()) return true;

    return persistNote(
      activeNoteRef.current.id,
      titleRef.current,
      contentRef.current,
      tagsRef.current,
      isPinnedRef.current,
      false
    );
  }, [clearAutosaveTimer, hasUnsavedChanges, persistNote]);

  const flushDirtyForPageExit = useCallback(() => {
    const note = activeNoteRef.current;
    if (!note || conflictOpenRef.current || !hasUnsavedChanges()) return;

    const cleanTitle = titleRef.current.trim() || t('notes.untitled');
    const currentContent = contentRef.current;
    const currentTags = [...tagsRef.current];
    const currentPinned = isPinnedRef.current;

    const lastFlushed = lastExitFlushRef.current;
    if (
      lastFlushed &&
      lastFlushed.id === note.id &&
      isSameNoteContent(lastFlushed, {
        title: cleanTitle,
        content: currentContent,
        tags: currentTags,
        isPinned: currentPinned,
      })
    ) {
      return;
    }

    lastExitFlushRef.current = {
      id: note.id,
      title: cleanTitle,
      content: currentContent,
      tags: currentTags,
      isPinned: currentPinned,
    };

    const savedBaseline =
      lastSavedByNoteRef.current.get(note.id) ??
      (activeNoteIdRef.current === note.id ? lastSavedRef.current : null);
    const bodyForSize: Record<string, unknown> = {
      title: cleanTitle,
      content: currentContent,
      tags: currentTags,
      is_pinned: currentPinned,
    };
    if (savedBaseline) {
      if (typeof savedBaseline.version === 'number') {
        bodyForSize.expected_version = savedBaseline.version;
      }
      if (savedBaseline.updatedAt) {
        bodyForSize.expected_updated_at = savedBaseline.updatedAt;
      }
    }

    const payloadBytes = new TextEncoder().encode(JSON.stringify(bodyForSize)).byteLength;
    const useKeepalive = payloadBytes <= KEEPALIVE_MAX_BYTES;

    clearAutosaveTimer();
    void persistNote(note.id, titleRef.current, currentContent, currentTags, currentPinned, false, {
      keepalive: useKeepalive,
      bestEffort: true,
    });
  }, [clearAutosaveTimer, hasUnsavedChanges, persistNote, t]);

  const flushDirtyForPageExitRef = useRef(flushDirtyForPageExit);
  flushDirtyForPageExitRef.current = flushDirtyForPageExit;

  const navigateWithFlush = useCallback(
    async (to: string, options?: { replace?: boolean }) => {
      if (flushingNavigationRef.current) return;
      if (activeNoteRef.current && to === `/notes/${activeNoteRef.current.id}`) return;

      if (activeNoteRef.current && (hasUnsavedChanges() || saveStatusRef.current === 'saving')) {
        flushingNavigationRef.current = true;
        try {
          const ok = await flushActiveNote();
          if (!ok) return;
        } finally {
          flushingNavigationRef.current = false;
        }
      }

      bypassNavigationGuardRef.current = true;
      try {
        navigate(to, options);
      } finally {
        bypassNavigationGuardRef.current = false;
      }
    },
    [flushActiveNote, hasUnsavedChanges, navigate]
  );

  // Flush dirty edits via normal fetch (no 64 KiB keepalive limit) before allowing Data Router navigation
  const shouldBlockNavigation = useCallback(
    ({
      currentLocation,
      nextLocation,
    }: {
      currentLocation: { pathname: string; search: string; hash: string };
      nextLocation: { pathname: string; search: string; hash: string };
    }) => {
      if (bypassNavigationGuardRef.current) return false;
      if (
        currentLocation.pathname === nextLocation.pathname &&
        currentLocation.search === nextLocation.search &&
        currentLocation.hash === nextLocation.hash
      ) {
        return false;
      }
      if (!activeNoteRef.current) return false;
      return hasUnsavedChanges() || saveStatusRef.current === 'saving';
    },
    [hasUnsavedChanges]
  );

  const blocker = useBlocker(shouldBlockNavigation);
  const blockerRef = useRef(blocker);
  blockerRef.current = blocker;

  useEffect(() => {
    if (blocker.state !== 'blocked') return;
    if (flushingNavigationRef.current) return;
    flushingNavigationRef.current = true;
    void flushActiveNote()
      .then((ok) => {
        const currentBlocker = blockerRef.current;
        if (!isMountedRef.current || currentBlocker.state !== 'blocked') return;
        if (ok) {
          currentBlocker.proceed();
        } else {
          currentBlocker.reset();
        }
      })
      .finally(() => {
        flushingNavigationRef.current = false;
      });
  }, [blocker.state, flushActiveNote]);

  // Best-effort flush on tab close / pagehide (keepalive ONLY when UTF-8 payload <= 60 KiB)
  useEffect(() => {
    const onPageHide = () => {
      flushDirtyForPageExitRef.current();
    };
    window.addEventListener('pagehide', onPageHide);
    return () => window.removeEventListener('pagehide', onPageHide);
  }, []);

  // Warn before closing tab with unsaved note changes
  useEffect(() => {
    if (saveStatus !== 'dirty' && saveStatus !== 'saving') return;
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [saveStatus]);

  const scheduleAutosave = useCallback(
    (id: string, nextTitle: string, nextContent: string, nextTags: string[], nextPinned: boolean) => {
      saveStatusRef.current = 'dirty';
      setSaveStatus('dirty');
      clearAutosaveTimer();
      const debounceMs = nextContent.length > LARGE_NOTE_THRESHOLD ? 2000 : 800;
      autosaveTimer.current = window.setTimeout(() => {
        autosaveTimer.current = null;
        void persistNote(id, nextTitle, nextContent, nextTags, nextPinned, false);
      }, debounceMs);
    },
    [clearAutosaveTimer, persistNote]
  );

  useEffect(() => {
    isMountedRef.current = true;
    return () => {
      isMountedRef.current = false;
      clearAutosaveTimer();
      if (listRefreshTimer.current !== null) {
        window.clearTimeout(listRefreshTimer.current);
        listRefreshTimer.current = null;
      }
      flushDirtyForPageExitRef.current();
    };
  }, [clearAutosaveTimer]);

  // Ctrl/Cmd+S immediate save
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's' && activeNote) {
        e.preventDefault();
        clearAutosaveTimer();
        void persistNote(activeNote.id, title, content, tags, isPinned, false);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [activeNote, title, content, tags, isPinned, clearAutosaveTimer, persistNote]);

  const handleCreateNote = async () => {
    if (activeNoteRef.current && (hasUnsavedChanges() || saveStatusRef.current === 'saving')) {
      const ok = await flushActiveNote();
      if (!ok) return;
    }
    try {
      const created = await apiClient.post<NoteDetail>('/notes', {
        title: t('notes.newNote'),
        content: '',
        is_pinned: false,
        tags: selectedTag ? [selectedTag] : [],
      });
      await loadList(true);
      bypassNavigationGuardRef.current = true;
      try {
        navigate(`/notes/${created.id}`);
      } finally {
        bypassNavigationGuardRef.current = false;
      }
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('notes.createError'), 'danger');
    }
  };

  const handleSaveAsNewNote = async () => {
    setSavingConflictCopy(true);
    try {
      const copyTitle = t('notes.copySuffix', { title: title.trim() || t('notes.untitled') });
      const created = await apiClient.post<NoteDetail>('/notes', {
        title: copyTitle,
        content,
        is_pinned: false,
        tags,
      });
      setConflictOpen(false);
      setConflictMessage(null);
      notify(t('notes.conflictCopySaved'), 'success');
      await loadList(true);
      bypassNavigationGuardRef.current = true;
      try {
        navigate(`/notes/${created.id}`);
      } finally {
        bypassNavigationGuardRef.current = false;
      }
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('notes.conflictCopyError'), 'danger');
    } finally {
      setSavingConflictCopy(false);
    }
  };

  const handleConfirmDeleteNote = async () => {
    if (!activeNote) return;
    const noteIdToDelete = activeNote.id;
    deletingNoteIdsRef.current.add(noteIdToDelete);
    setDeleting(true);
    clearAutosaveTimer();
    try {
      await apiClient.delete(`/notes/${noteIdToDelete}`);
      setConfirmDeleteOpen(false);
      notify(t('notes.deletedToast'), 'info');
      setActiveNote(null);
      bypassNavigationGuardRef.current = true;
      try {
        navigate('/notes', { replace: true });
      } finally {
        bypassNavigationGuardRef.current = false;
      }
      void loadList(true);
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('notes.deleteError'), 'danger');
    } finally {
      deletingNoteIdsRef.current.delete(noteIdToDelete);
      setDeleting(false);
    }
  };

  const handleTogglePin = async () => {
    if (!activeNote) return;
    const currentId = activeNote.id;
    const prevPinned = isPinned;
    const prevSaveStatus = saveStatus;
    const nextPinned = !isPinned;
    isPinnedRef.current = nextPinned;
    setIsPinned(nextPinned);
    clearAutosaveTimer();
    const ok = await persistNote(
      currentId,
      titleRef.current,
      contentRef.current,
      tagsRef.current,
      nextPinned,
      false
    );
    if (!isMountedRef.current || activeNoteIdRef.current !== currentId) return;
    if (!ok) {
      isPinnedRef.current = prevPinned;
      setIsPinned(prevPinned);
      if (prevSaveStatus !== 'dirty' && prevSaveStatus !== 'saving' && !hasUnsavedChanges()) {
        saveStatusRef.current = prevSaveStatus;
        setSaveStatus(prevSaveStatus);
      }
      return;
    }
    void loadList(true);
  };

  const handleAddTag = async (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key !== 'Enter' || !activeNote) return;
    e.preventDefault();
    const clean = tagInput.trim().toLowerCase();
    if (!clean || tags.includes(clean)) {
      setTagInput('');
      return;
    }
    const currentId = activeNote.id;
    const prevTags = tags;
    const prevSaveStatus = saveStatus;
    const nextTags = [...tags, clean];
    tagsRef.current = nextTags;
    setTags(nextTags);
    setTagInput('');
    clearAutosaveTimer();
    const ok = await persistNote(
      currentId,
      titleRef.current,
      contentRef.current,
      nextTags,
      isPinnedRef.current,
      false
    );
    if (!isMountedRef.current || activeNoteIdRef.current !== currentId) return;
    if (!ok) {
      tagsRef.current = prevTags;
      setTags(prevTags);
      if (prevSaveStatus !== 'dirty' && prevSaveStatus !== 'saving' && !hasUnsavedChanges()) {
        saveStatusRef.current = prevSaveStatus;
        setSaveStatus(prevSaveStatus);
      }
      return;
    }
    void loadList(true);
  };

  const handleRemoveTag = async (tagToRemove: string) => {
    if (!activeNote) return;
    const currentId = activeNote.id;
    const prevTags = tags;
    const prevSaveStatus = saveStatus;
    const nextTags = tags.filter((item) => item !== tagToRemove);
    tagsRef.current = nextTags;
    setTags(nextTags);
    clearAutosaveTimer();
    const ok = await persistNote(
      currentId,
      titleRef.current,
      contentRef.current,
      nextTags,
      isPinnedRef.current,
      false
    );
    if (!isMountedRef.current || activeNoteIdRef.current !== currentId) return;
    if (!ok) {
      tagsRef.current = prevTags;
      setTags(prevTags);
      if (prevSaveStatus !== 'dirty' && prevSaveStatus !== 'saving' && !hasUnsavedChanges()) {
        saveStatusRef.current = prevSaveStatus;
        setSaveStatus(prevSaveStatus);
      }
      return;
    }
    void loadList(true);
  };

  const effectiveExpanded = isExpanded && Boolean(activeNote);

  return (
    <div className="grid grid-cols-1 lg:grid-cols-12 gap-5 min-h-[75vh]">
      {/* Left Pane: Notes List */}
      {!effectiveExpanded && (
        <section
          data-testid="notes-list-pane"
          className={`lg:col-span-4 flex flex-col gap-3 ${activeNote ? 'hidden lg:flex' : 'flex'}`}
        >
        <div className="flex items-center justify-between gap-2">
          <h1 className="text-xl font-semibold m-0 tracking-[-0.02em]">{t('notes.title')}</h1>
          <div className="flex items-center gap-1.5">
            <Button
              size="sm"
              variant={showDateFilter || dateFrom || dateTo ? 'primary' : 'secondary'}
              aria-label={t('notes.filterByDateAria')}
              onClick={() => setShowDateFilter((s) => !s)}
            >
              <Calendar className="h-3.5 w-3.5" strokeWidth={1.75} />
            </Button>
            <Button size="sm" onClick={() => void handleCreateNote()}>
              <Plus className="h-4 w-4" strokeWidth={1.75} />
              {t('notes.newNote')}
            </Button>
          </div>
        </div>

        {/* Date Filters */}
        {showDateFilter && (
          <div
            className="p-3 flex flex-col gap-2"
            style={{
              backgroundColor: 'var(--bg-surface)',
              border: '1px solid var(--border-subtle)',
              borderRadius: 'var(--radius-card)',
            }}
          >
            <div className="grid grid-cols-2 gap-2">
              <Input label={t('common.from')} type="date" value={dateFrom} onChange={(e) => setDateFrom(e.target.value)} />
              <Input label={t('common.to')} type="date" value={dateTo} onChange={(e) => setDateTo(e.target.value)} />
            </div>
            {(dateFrom || dateTo) && (
              <Button
                size="sm"
                variant="ghost"
                onClick={() => {
                  setDateFrom('');
                  setDateTo('');
                }}
              >
                {t('notes.clearDates')}
              </Button>
            )}
          </div>
        )}

        {/* Tags Filter Strip */}
        {allTags.length > 0 && (
          <div className="flex items-center gap-1.5 flex-wrap">
            <button
              type="button"
              onClick={() => setSelectedTag('')}
              style={{
                backgroundColor: selectedTag === '' ? 'var(--accent-solid)' : 'var(--bg-subtle)',
                color: selectedTag === '' ? 'var(--accent-on-solid)' : 'var(--text-secondary)',
                borderRadius: 'var(--radius-pill)',
              }}
              className="px-2.5 py-1 text-xs font-medium cursor-pointer border-0"
            >
              {t('notes.allTags')}
            </button>
            {allTags.map((t) => {
              const active = selectedTag === t.tag;
              return (
                <button
                  key={t.tag}
                  type="button"
                  onClick={() => setSelectedTag(active ? '' : t.tag)}
                  style={{
                    backgroundColor: active ? 'var(--accent-solid)' : 'var(--bg-subtle)',
                    color: active ? 'var(--accent-on-solid)' : 'var(--text-secondary)',
                    borderRadius: 'var(--radius-pill)',
                  }}
                  className="px-2.5 py-1 text-xs font-medium cursor-pointer border-0"
                >
                  #{t.tag} ({t.count})
                </button>
              );
            })}
          </div>
        )}

        {/* Notes Cards */}
        {loadingList ? (
          <div className="py-12 flex justify-center">
            <Spinner />
          </div>
        ) : notes.length === 0 ? (
          <EmptyState
            icon={<StickyNote className="h-5 w-5" strokeWidth={1.75} />}
            title={t('notes.emptyListTitle')}
            description={t('notes.emptyListDesc')}
          />
        ) : (
          <div className="flex flex-col gap-2">
            {notes.map((n) => {
              const selected = activeNote?.id === n.id;
              return (
                <button
                  key={n.id}
                  type="button"
                  onClick={() => void navigateWithFlush(`/notes/${n.id}`)}
                  style={{
                    backgroundColor: selected ? 'var(--accent-surface)' : 'var(--bg-surface)',
                    border: `1px solid ${selected ? 'var(--accent-border)' : 'var(--border-subtle)'}`,
                    borderRadius: 'var(--radius-card)',
                    color: selected ? 'var(--accent-on-surface)' : 'var(--text-primary)',
                  }}
                  className="p-3.5 text-left flex flex-col gap-1.5 cursor-pointer transition-colors"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-sm font-semibold truncate">{n.title}</span>
                    {n.is_pinned && (
                      <Pin
                        className="h-3.5 w-3.5 shrink-0"
                        style={{ color: selected ? 'var(--accent-on-surface)' : 'var(--accent-solid)' }}
                        strokeWidth={2}
                      />
                    )}
                  </div>
                  {n.excerpt && (
                    <p
                      className="text-xs m-0 line-clamp-2"
                      style={{ color: selected ? 'var(--accent-on-surface)' : 'var(--text-secondary)' }}
                    >
                      {stripMarkdownExcerpt(n.excerpt, 200)}
                    </p>
                  )}
                  <div className="flex items-center justify-between gap-2 pt-0.5 flex-wrap">
                    <div className="flex items-center gap-1 flex-wrap">
                      {n.tags.slice(0, 3).map((tag) => (
                        <Badge key={tag} tone={selected ? 'neutral' : 'accent'}>
                          #{tag}
                        </Badge>
                      ))}
                    </div>
                    <span
                      className="text-[11px]"
                      style={{ color: selected ? 'var(--accent-on-surface)' : 'var(--text-muted)' }}
                    >
                      {formatDateTime(n.updated_at, prefs)}
                    </span>
                  </div>
                </button>
              );
            })}

            {totalNotes > 0 && (
              <div
                data-testid="notes-pagination-footer"
                className="pt-2 flex flex-col items-center gap-2"
              >
                <p className="text-xs m-0" style={{ color: 'var(--text-muted)' }}>
                  {totalNotes === 1
                    ? t('notes.showingCountSingular', { shown: notes.length, total: totalNotes })
                    : t('notes.showingCount', { shown: notes.length, total: totalNotes })}
                </p>
                {notes.length < totalNotes && (
                  <Button
                    size="sm"
                    variant="secondary"
                    loading={loadingMore}
                    onClick={() => void handleLoadMore()}
                    className="w-full"
                  >
                    {t('notes.loadMore')}
                  </Button>
                )}
              </div>
            )}
          </div>
        )}
        </section>
      )}

      {/* Right Pane: Markdown Editor & Safe Live Preview */}
      <section
        key="notes-editor-pane"
        data-testid="notes-editor-pane"
        className={`${effectiveExpanded ? 'lg:col-span-12' : 'lg:col-span-8'} flex flex-col gap-3 ${activeNote ? 'flex' : 'hidden lg:flex'}`}
      >
        {loadingNote ? (
          <div className="py-20 flex justify-center">
            <Spinner size="lg" />
          </div>
        ) : !activeNote ? (
          <EmptyState
            icon={<PenLine className="h-6 w-6" strokeWidth={1.75} />}
            title={t('notes.selectOrCreateTitle')}
            description={t('notes.selectOrCreateDesc')}
            action={
              <Button size="sm" onClick={() => void handleCreateNote()}>
                <Plus className="h-4 w-4" />
                {t('notes.createNewNote')}
              </Button>
            }
          />
        ) : (
          <div
            className="flex flex-col flex-1 overflow-hidden"
            style={{
              backgroundColor: 'var(--bg-surface)',
              border: '1px solid var(--border-subtle)',
              borderRadius: 'var(--radius-card)',
            }}
          >
            {/* Editor Header */}
            <div className="p-4 flex flex-col gap-3" style={{ borderBottom: '1px solid var(--border-subtle)' }}>
              <div className="flex items-center justify-between gap-2 flex-wrap">
                <div className="flex items-center gap-2">
                  <Button size="sm" variant="secondary" className="lg:hidden" onClick={() => void navigateWithFlush('/notes')}>
                    {t('notes.backToList')}
                  </Button>
                  {saveStatus === 'saving' && <Badge tone="neutral">{t('common.saving')}</Badge>}
                  {saveStatus === 'saved' && <Badge tone="success">{t('common.saved')}</Badge>}
                  {saveStatus === 'dirty' && <Badge tone="accent">{t('common.unsavedChanges')}</Badge>}
                </div>

                <div className="flex items-center gap-1.5 flex-wrap">
                  <Button
                    size="sm"
                    variant={effectiveEditorView === 'write' ? 'primary' : 'ghost'}
                    aria-label={t('notes.writeModeAria')}
                    onClick={() => setEditorView('write')}
                  >
                    <PenLine className="h-3.5 w-3.5" />
                  </Button>
                  <Button
                    size="sm"
                    variant={effectiveEditorView === 'split' ? 'primary' : 'ghost'}
                    aria-label={t('notes.splitModeAria')}
                    onClick={() => {
                      setEditorView('split');
                      if (isLargeNote) setForceLargePreview(true);
                    }}
                  >
                    <Columns2 className="h-3.5 w-3.5" />
                  </Button>
                  <Button
                    size="sm"
                    variant={effectiveEditorView === 'preview' ? 'primary' : 'ghost'}
                    aria-label={t('notes.previewModeAria')}
                    onClick={() => {
                      setEditorView('preview');
                      if (isLargeNote) setForceLargePreview(true);
                    }}
                  >
                    <Eye className="h-3.5 w-3.5" />
                  </Button>
                  <Button
                    size="sm"
                    variant={isExpanded ? 'primary' : 'secondary'}
                    aria-label={isExpanded ? t('notes.collapseEditorAria') : t('notes.expandEditorAria')}
                    title={isExpanded ? t('notes.collapseEditorAria') : t('notes.expandEditorAria')}
                    aria-pressed={isExpanded}
                    className="hidden lg:inline-flex"
                    onClick={() => setIsExpanded((v) => !v)}
                  >
                    {isExpanded ? <Minimize2 className="h-3.5 w-3.5" /> : <Maximize2 className="h-3.5 w-3.5" />}
                  </Button>
                  <Button
                    size="sm"
                    variant={isPinned ? 'primary' : 'secondary'}
                    aria-label={isPinned ? t('notes.unpinNoteAria') : t('notes.pinNoteAria')}
                    onClick={() => void handleTogglePin()}
                  >
                    <Pin className="h-3.5 w-3.5" />
                  </Button>
                  <Button
                    size="sm"
                    variant="secondary"
                    aria-label={t('notes.saveNoteAria')}
                    onClick={() => {
                      clearAutosaveTimer();
                      void persistNote(activeNote.id, title, content, tags, isPinned, false);
                    }}
                  >
                    <Save className="h-3.5 w-3.5" />
                  </Button>
                  <Button
                    size="sm"
                    variant="danger-ghost"
                    aria-label={t('notes.deleteNoteAria')}
                    onClick={() => setConfirmDeleteOpen(true)}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </Button>
                </div>
              </div>

              <input
                aria-label={t('notes.titleAria')}
                value={title}
                onChange={(e) => {
                  const val = e.target.value;
                  titleRef.current = val;
                  setTitle(val);
                  scheduleAutosave(activeNote.id, val, content, tags, isPinned);
                }}
                placeholder={t('notes.titlePlaceholder')}
                className="w-full text-xl font-semibold outline-none bg-transparent border-0"
                style={{ color: 'var(--text-primary)' }}
              />

              {/* Inline Tags */}
              <div className="flex items-center gap-1.5 flex-wrap">
                <Tag className="h-3.5 w-3.5" style={{ color: 'var(--text-muted)' }} />
                {tags.map((tagItem) => (
                  <span
                    key={tagItem}
                    style={{
                      backgroundColor: 'var(--accent-surface)',
                      color: 'var(--accent-on-surface)',
                      borderRadius: 'var(--radius-pill)',
                    }}
                    className="inline-flex items-center gap-1 px-2.5 py-0.5 text-xs font-medium"
                  >
                    #{tagItem}
                    <button
                      type="button"
                      aria-label={t('notes.removeTagAria', { tag: tagItem })}
                      onClick={() => void handleRemoveTag(tagItem)}
                      className="cursor-pointer bg-transparent border-0 p-0 inline-flex"
                    >
                      <X className="h-3 w-3" />
                    </button>
                  </span>
                ))}
                <input
                  aria-label={t('notes.addTagAria')}
                  value={tagInput}
                  onChange={(e) => setTagInput(e.target.value)}
                  onKeyDown={(e) => void handleAddTag(e)}
                  placeholder={t('notes.addTagPlaceholder')}
                  className="text-xs px-2 py-1 bg-transparent border-0 outline-none w-32"
                  style={{ color: 'var(--text-secondary)' }}
                />
              </div>
            </div>

            {isLargeNote && (
              <div
                data-testid="large-note-notice"
                className="px-4 py-2.5 flex flex-wrap items-center justify-between gap-2 text-xs"
                style={{
                  backgroundColor: 'var(--bg-subtle)',
                  color: 'var(--text-secondary)',
                  borderBottom: '1px solid var(--border-subtle)',
                }}
              >
                <span>
                  {t('notes.largeNoteNotice', { kb: Math.round(content.length / 1024) })}
                </span>
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() => {
                    const next = !forceLargePreview;
                    setForceLargePreview(next);
                    if (next && editorView === 'write') {
                      setEditorView('split');
                    }
                  }}
                >
                  {forceLargePreview ? t('notes.pausePreview') : t('notes.showPreview')}
                </Button>
              </div>
            )}

            {/* Editor / Split / Safe Preview Body */}
            <div
              className={`flex-1 grid ${effectiveEditorView === 'split' ? 'grid-cols-1 md:grid-cols-2' : 'grid-cols-1'} min-h-[52vh]`}
            >
              {(effectiveEditorView === 'write' || effectiveEditorView === 'split') && (
                <textarea
                  aria-label={t('notes.contentAria')}
                  value={content}
                  onChange={(e) => {
                    const val = e.target.value;
                    contentRef.current = val;
                    setContent(val);
                    scheduleAutosave(activeNote.id, title, val, tags, isPinned);
                  }}
                  placeholder={t('notes.contentPlaceholder')}
                  className="w-full h-full min-h-[52vh] p-4 font-mono text-sm leading-6 outline-none resize-none border-0"
                  style={{
                    backgroundColor: 'var(--bg-surface)',
                    color: 'var(--text-primary)',
                    borderRight: effectiveEditorView === 'split' ? '1px solid var(--border-subtle)' : 'none',
                  }}
                />
              )}

              {(effectiveEditorView === 'preview' || effectiveEditorView === 'split') && (
                <div
                  data-testid="markdown-preview"
                  className="p-5 overflow-auto text-sm leading-7 prose-nexxa"
                  style={{
                    backgroundColor: 'var(--bg-canvas)',
                    color: 'var(--text-primary)',
                  }}
                >
                  {content.trim() ? (
                    <ReactMarkdown remarkPlugins={[remarkGfm]} components={MARKDOWN_COMPONENTS}>
                      {content}
                    </ReactMarkdown>
                  ) : (
                    <p className="text-xs italic m-0" style={{ color: 'var(--text-muted)' }}>
                      {t('notes.previewPlaceholder')}
                    </p>
                  )}
                </div>
              )}
            </div>
          </div>
        )}
      </section>

      {/* Mandatory Confirmation Modal Before Deleting Note */}
      <Modal
        open={confirmDeleteOpen}
        onClose={() => setConfirmDeleteOpen(false)}
        title={t('notes.deleteModalTitle')}
        description={t('notes.deleteModalDesc')}
      >
        <div className="flex flex-col gap-4">
          <p className="text-sm m-0" style={{ color: 'var(--text-secondary)' }}>
            {t('notes.deleteModalBody', { title: activeNote?.title || t('notes.untitled') })}
          </p>
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setConfirmDeleteOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button variant="danger" loading={deleting} onClick={() => void handleConfirmDeleteNote()}>
              {t('notes.deleteConfirmBtn')}
            </Button>
          </div>
        </div>
      </Modal>

      {/* Friendly 3-Option Conflict Resolution Modal */}
      <Modal
        open={conflictOpen}
        onClose={() => setConflictOpen(false)}
        title={t('notes.conflictTitle')}
        description={conflictMessage || t('notes.conflictDescDefault')}
      >
        <div className="flex flex-col gap-3 pt-1">
          <div
            role="alert"
            className="p-3 flex items-center gap-2 text-xs font-medium"
            style={{
              backgroundColor: 'var(--status-warning-bg)',
              color: 'var(--status-warning-fg)',
              borderRadius: 'var(--radius-control)',
            }}
          >
            <AlertTriangle className="h-4 w-4 shrink-0" />
            <span>{t('notes.conflictWarning')}</span>
          </div>

          <div className="flex flex-col gap-2">
            <Button
              variant="secondary"
              onClick={() => {
                if (activeNote) void loadNoteDetail(activeNote.id, false);
              }}
            >
              {t('notes.conflictLoadLatest')}
            </Button>
            <Button
              variant="secondary"
              loading={savingConflictCopy}
              onClick={() => void handleSaveAsNewNote()}
            >
              {t('notes.conflictSaveAsNew')}
            </Button>
            <Button
              variant="danger"
              onClick={() => {
                if (activeNote) {
                  void persistNote(activeNote.id, title, content, tags, isPinned, true);
                }
              }}
            >
              {t('notes.conflictOverwrite')}
            </Button>
          </div>
        </div>
      </Modal>
    </div>
  );
}
