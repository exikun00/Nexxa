import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import {
  Folder as FolderIcon,
  Upload,
  FolderUp,
  FolderPlus,
  FilePlus2,
  Download,
  Pencil,
  Copy,
  Scissors,
  ClipboardPaste,
  FolderInput,
  Trash2,
  Share2,
  Eye,
  Info,
  FolderOpen,
  AlertTriangle,
} from 'lucide-react';
import { apiClient, ApiError } from '../../api/apiClient';
import { useToast } from '../../components/ui/Toast';
import { useOptionalUploads } from '../../hooks/useUploads';
import { useFileClipboard, type ClipboardItemRef } from '../../hooks/useFileClipboard';
import {
  useFileHistory,
  type CopyHistoryItem,
  type DeleteHistoryItem,
  type FileHistoryEntry,
  type MoveHistoryItem,
} from '../../hooks/useFileHistory';
import { translate, useI18n, type TranslationKey, type TranslationParams } from '../../i18n';
import { Button } from '../../components/ui/Button';
import { Input } from '../../components/ui/Input';
import { Modal } from '../../components/ui/Modal';
import { EmptyState, Spinner } from '../../components/ui/Badge';
import { FileTypeIcon } from '../../components/icons/FileTypeIcon';
import { getNativePreviewKind } from '../../components/icons/fileTypeCatalog';
import { FolderPickerModal } from './FolderPickerModal';
import { BinaryPreviewModal } from '../preview/BinaryPreviewModal';
import { ContextMenu, type ContextMenuEntry } from './ContextMenu';
import { FileInfoPanel } from './FileInfoPanel';
import { FileCard } from './FileCard';
import { SelectionActionBar } from './SelectionActionBar';
import { FilesToolbar, type FilesSortOrder } from './FilesToolbar';
import { itemKey, useFileSelection, type SelectableItem } from './useFileSelection';
import {
  downloadAuthenticatedFile,
  FILES_REALTIME_EVENT,
  getFileTypeLabel,
  uploadFileWithProgress,
  type DateFormatPrefs,
  type ExtendedFileItem,
  type ExtendedFolderContentsResponse,
  type FilesRealtimePayload,
  type FilesStorageStats,
} from './filesApi';
import {
  extractFromDataTransfer,
  extractFromFileList,
  type ExtractedUploadBatch,
} from '../../utils/droppedEntries';
import type { FileItem, Folder } from '../../types/api';

interface FilesPageProps {
  onShareTarget?: (target: { type: 'file' | 'folder'; id: string; name: string }) => void;
  datePrefs?: DateFormatPrefs;
}

const LONG_PRESS_MS = 450;
const TOUCH_MOVE_CANCEL_PX = 10;
export const INTERNAL_DRAG_MIME = 'application/x-nexxa-items';

function canPreviewFile(file: ExtendedFileItem): boolean {
  const nativeKind = getNativePreviewKind(file.name, file.mime_type, file.is_plain_text);
  return (
    nativeKind === 'zip' ||
    (nativeKind === 'text' && Boolean(file.is_plain_text)) ||
    (nativeKind !== null && nativeKind !== 'text' && file.is_previewable !== false)
  );
}

function historyFeedbackMessage(
  direction: 'undo' | 'redo',
  entry: FileHistoryEntry,
  t: (key: TranslationKey, params?: TranslationParams) => string
): string {
  if (direction === 'undo') {
    switch (entry.type) {
      case 'create_folder':
        return t('files.undoCreateFolder', { name: entry.name });
      case 'copy':
        return entry.items.length === 1
          ? t('files.undoCopyOne')
          : t('files.undoCopyMany', { count: entry.items.length });
      case 'move':
        return entry.items.length === 1
          ? t('files.undoMoveOne')
          : t('files.undoMoveMany', { count: entry.items.length });
      case 'delete':
        return entry.items.length === 1
          ? t('files.undoDeleteOne')
          : t('files.undoDeleteMany', { count: entry.items.length });
    }
  }
  switch (entry.type) {
    case 'create_folder':
      return t('files.redoCreateFolder', { name: entry.name });
    case 'copy':
      return entry.items.length === 1
        ? t('files.redoCopyOne')
        : t('files.redoCopyMany', { count: entry.items.length });
    case 'move':
      return entry.items.length === 1
        ? t('files.redoMoveOne')
        : t('files.redoMoveMany', { count: entry.items.length });
    case 'delete':
      return entry.items.length === 1
        ? t('files.redoDeleteOne')
        : t('files.redoDeleteMany', { count: entry.items.length });
  }
}

interface FolderCardProps {
  folder: Folder;
  itemKey: string;
  isSelected: boolean;
  isCut: boolean;
  isDropTarget: boolean;
  hasActiveSelection: boolean;
  draggable?: boolean;
  onClick: (e: React.MouseEvent) => void;
  onDoubleClick: (e: React.MouseEvent) => void;
  onContextMenu: (e: React.MouseEvent) => void;
  onOpen: () => void;
  onLongPress: (x: number, y: number) => void;
  onDragStart?: (e: React.DragEvent) => void;
  onDragEnd?: (e: React.DragEvent) => void;
  onDragOver?: (e: React.DragEvent) => void;
  onDragLeave?: (e: React.DragEvent) => void;
  onDrop?: (e: React.DragEvent) => void;
}

function FolderCard({
  folder,
  itemKey: key,
  isSelected,
  isCut,
  isDropTarget,
  hasActiveSelection,
  draggable = false,
  onClick,
  onDoubleClick,
  onContextMenu,
  onOpen,
  onLongPress,
  onDragStart,
  onDragEnd,
  onDragOver,
  onDragLeave,
  onDrop,
}: FolderCardProps) {
  const timerRef = useRef<number | null>(null);
  const startRef = useRef<{ x: number; y: number } | null>(null);
  const movedRef = useRef(false);
  const longPressFiredRef = useRef(false);
  const recentTouchTapRef = useRef(false);

  const clearTimer = () => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  };

  useEffect(() => clearTimer, []);

  return (
    <div
      data-selectable-key={key}
      data-item-hit="true"
      data-testid="folder-card"
      data-drop-target={isDropTarget ? 'true' : undefined}
      role="option"
      aria-selected={isSelected}
      draggable={draggable}
      onDragStart={onDragStart}
      onDragEnd={onDragEnd}
      onDragOver={onDragOver}
      onDragLeave={onDragLeave}
      onDrop={onDrop}
      onClick={(e) => {
        if (longPressFiredRef.current) {
          e.preventDefault();
          e.stopPropagation();
          longPressFiredRef.current = false;
          return;
        }
        if (recentTouchTapRef.current && !hasActiveSelection) {
          recentTouchTapRef.current = false;
          e.stopPropagation();
          onOpen();
          return;
        }
        onClick(e);
      }}
      onDoubleClick={onDoubleClick}
      onContextMenu={onContextMenu}
      onTouchStart={(e) => {
        if (e.touches.length !== 1) return;
        const touch = e.touches[0];
        startRef.current = { x: touch.clientX, y: touch.clientY };
        movedRef.current = false;
        longPressFiredRef.current = false;
        recentTouchTapRef.current = false;
        clearTimer();
        const x = touch.clientX;
        const y = touch.clientY;
        timerRef.current = window.setTimeout(() => {
          timerRef.current = null;
          longPressFiredRef.current = true;
          onLongPress(x, y);
        }, LONG_PRESS_MS);
      }}
      onTouchMove={(e) => {
        if (!startRef.current || e.touches.length !== 1) return;
        const touch = e.touches[0];
        if (Math.hypot(touch.clientX - startRef.current.x, touch.clientY - startRef.current.y) > TOUCH_MOVE_CANCEL_PX) {
          movedRef.current = true;
          clearTimer();
        }
      }}
      onTouchEnd={() => {
        clearTimer();
        if (!longPressFiredRef.current && !movedRef.current) {
          recentTouchTapRef.current = true;
          window.setTimeout(() => {
            recentTouchTapRef.current = false;
          }, 350);
        }
        startRef.current = null;
      }}
      onTouchCancel={clearTimer}
      className="px-4 py-3 flex items-center gap-3 cursor-pointer transition-all select-none"
      style={{
        backgroundColor: isDropTarget
          ? 'var(--accent-surface-strong)'
          : isSelected
            ? 'var(--accent-surface)'
            : 'var(--bg-surface)',
        color: isDropTarget || isSelected ? 'var(--accent-on-surface)' : 'var(--text-primary)',
        border: isDropTarget
          ? '2px dashed var(--accent-solid)'
          : isCut
            ? '1.5px dashed var(--accent-border)'
            : `1.5px solid ${isSelected ? 'var(--accent-border)' : 'var(--border-subtle)'}`,
        borderRadius: 'var(--radius-card)',
        opacity: isCut ? 0.55 : 1,
      }}
    >
      <FolderIcon
        className="h-5 w-5 shrink-0"
        style={{ color: isSelected ? 'var(--accent-on-surface)' : 'var(--accent-solid)' }}
        strokeWidth={1.75}
      />
      <span className="text-sm font-medium truncate" title={folder.name}>
        {folder.name}
      </span>
    </div>
  );
}

interface ListRowItemProps {
  item: SelectableItem;
  isSelected: boolean;
  isCut: boolean;
  isDropTarget: boolean;
  hasActiveSelection: boolean;
  draggable: boolean;
  onClick: (e: React.MouseEvent) => void;
  onDoubleClick: (e: React.MouseEvent) => void;
  onContextMenu: (e: React.MouseEvent) => void;
  onOpen: () => void;
  onLongPress: (x: number, y: number) => void;
  onDragStart: (e: React.DragEvent) => void;
  onDragEnd: (e: React.DragEvent) => void;
  onDragOver?: (e: React.DragEvent) => void;
  onDragLeave?: (e: React.DragEvent) => void;
  onDrop?: (e: React.DragEvent) => void;
}

function ListRowItem({
  item,
  isSelected,
  isCut,
  isDropTarget,
  hasActiveSelection,
  draggable,
  onClick,
  onDoubleClick,
  onContextMenu,
  onOpen,
  onLongPress,
  onDragStart,
  onDragEnd,
  onDragOver,
  onDragLeave,
  onDrop,
}: ListRowItemProps) {
  const timerRef = useRef<number | null>(null);
  const startRef = useRef<{ x: number; y: number } | null>(null);
  const movedRef = useRef(false);
  const longPressFiredRef = useRef(false);
  const recentTouchTapRef = useRef(false);

  const clearTimer = () => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  };

  useEffect(() => clearTimer, []);

  const isFolder = item.type === 'folder';

  return (
    <tr
      data-selectable-key={item.key}
      data-drop-target={isDropTarget ? 'true' : undefined}
      aria-selected={isSelected}
      onDragOver={onDragOver}
      onDragLeave={onDragLeave}
      onDrop={onDrop}
      className="text-sm transition-colors"
      style={{
        borderBottom: '1px solid var(--border-subtle)',
        backgroundColor: isDropTarget
          ? 'var(--accent-surface-strong)'
          : isSelected
            ? 'var(--accent-surface)'
            : 'transparent',
        color: isDropTarget || isSelected ? 'var(--accent-on-surface)' : 'var(--text-primary)',
        outline: isDropTarget ? '2px dashed var(--accent-solid)' : undefined,
        outlineOffset: isDropTarget ? '-2px' : undefined,
        opacity: isCut ? 0.55 : 1,
      }}
    >
      <td className="py-2.5 px-4">
        <div
          data-item-hit="true"
          draggable={draggable}
          onDragStart={onDragStart}
          onDragEnd={onDragEnd}
          onClick={(e) => {
            if (longPressFiredRef.current) {
              e.preventDefault();
              e.stopPropagation();
              longPressFiredRef.current = false;
              return;
            }
            if (recentTouchTapRef.current && !hasActiveSelection) {
              recentTouchTapRef.current = false;
              e.stopPropagation();
              onOpen();
              return;
            }
            onClick(e);
          }}
          onDoubleClick={onDoubleClick}
          onContextMenu={onContextMenu}
          onTouchStart={(e) => {
            if (e.touches.length !== 1) return;
            const touch = e.touches[0];
            startRef.current = { x: touch.clientX, y: touch.clientY };
            movedRef.current = false;
            longPressFiredRef.current = false;
            recentTouchTapRef.current = false;
            clearTimer();
            const x = touch.clientX;
            const y = touch.clientY;
            timerRef.current = window.setTimeout(() => {
              timerRef.current = null;
              longPressFiredRef.current = true;
              onLongPress(x, y);
            }, LONG_PRESS_MS);
          }}
          onTouchMove={(e) => {
            if (!startRef.current || e.touches.length !== 1) return;
            const touch = e.touches[0];
            if (
              Math.hypot(touch.clientX - startRef.current.x, touch.clientY - startRef.current.y) >
              TOUCH_MOVE_CANCEL_PX
            ) {
              movedRef.current = true;
              clearTimer();
            }
          }}
          onTouchEnd={() => {
            clearTimer();
            if (!longPressFiredRef.current && !movedRef.current) {
              recentTouchTapRef.current = true;
              window.setTimeout(() => {
                recentTouchTapRef.current = false;
              }, 350);
            }
            startRef.current = null;
          }}
          onTouchCancel={clearTimer}
          className="inline-flex items-center gap-3 font-medium max-w-full cursor-pointer py-0.5 pr-3 rounded"
        >
          {isFolder ? (
            <FolderIcon
              className="h-5 w-5 shrink-0"
              style={{ color: isSelected ? 'var(--accent-on-surface)' : 'var(--accent-solid)' }}
              strokeWidth={1.75}
            />
          ) : (
            <FileTypeIcon
              filename={item.file.name}
              mimeType={item.file.mime_type}
              size="sm"
              selected={isSelected}
              showBadge={false}
            />
          )}
          <span className="truncate max-w-[260px] sm:max-w-[440px]" title={item.name}>
            {item.name}
          </span>
        </div>
      </td>
    </tr>
  );
}

export function FilesPage({ onShareTarget, datePrefs }: FilesPageProps) {
  const { folderId } = useParams<{ folderId?: string }>();
  const currentFolderId = folderId ?? null;
  const navigate = useNavigate();
  const { notify } = useToast();
  const { t, locale } = useI18n();
  const localeRef = useRef(locale);
  localeRef.current = locale;
  const uploads = useOptionalUploads();
  const { clipboard, setClipboard, clearClipboard } = useFileClipboard();
  const {
    record: recordHistory,
    undo: undoHistory,
    redo: redoHistory,
    canUndo,
    canRedo,
  } = useFileHistory();

  const [data, setData] = useState<ExtendedFolderContentsResponse>({
    folder: null,
    breadcrumbs: [],
    folders: [],
    files: [],
  });
  const [storageStats, setStorageStats] = useState<FilesStorageStats | null>(null);
  const [storageStatsError, setStorageStatsError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [viewMode, setViewModeState] = useState<'list' | 'grid'>('grid');
  const [filter, setFilter] = useState('');
  const [sort, setSort] = useState<FilesSortOrder>('name_asc');
  const [typeFilter, setTypeFilter] = useState<string>('all');
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [dateField, setDateField] = useState<'updated_at' | 'created_at'>('updated_at');
  const [dateFrom, setDateFrom] = useState('');
  const [dateTo, setDateTo] = useState('');
  const [dragOver, setDragOver] = useState(false);
  const [dropTargetFolderId, setDropTargetFolderId] = useState<string | null>(null);
  const [infoPanelOpen, setInfoPanelOpen] = useState(false);

  const workspaceRef = useRef<HTMLDivElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const folderInputRef = useRef<HTMLInputElement>(null);
  const dragDepthRef = useRef(0);
  const internalDragItemsRef = useRef<ClipboardItemRef[] | null>(null);
  const silentRefreshTimerRef = useRef<number | null>(null);
  const loadAbortRef = useRef<AbortController | null>(null);
  const loadRequestIdRef = useRef(0);
  const storageAbortRef = useRef<AbortController | null>(null);

  // Context menu state
  const [contextMenu, setContextMenu] = useState<{
    x: number;
    y: number;
    kind: 'items' | 'empty';
  } | null>(null);

  // Modals state
  const [newFolderOpen, setNewFolderOpen] = useState(false);
  const [newFolderName, setNewFolderName] = useState('');
  const [newTextOpen, setNewTextOpen] = useState(false);
  const [newTextName, setNewTextName] = useState('');
  const [newTextContent, setNewTextContent] = useState('');
  const [renameTarget, setRenameTarget] = useState<{ type: 'file' | 'folder'; id: string; name: string } | null>(null);
  const [renameValue, setRenameValue] = useState('');
  const [pickerAction, setPickerAction] = useState<{
    mode: 'move' | 'copy';
    items: ClipboardItemRef[];
  } | null>(null);
  const [confirmDeleteTargets, setConfirmDeleteTargets] = useState<ClipboardItemRef[] | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [previewFile, setPreviewFile] = useState<ExtendedFileItem | null>(null);
  const [creating, setCreating] = useState(false);

  const anyModalOpen =
    newFolderOpen ||
    newTextOpen ||
    Boolean(renameTarget) ||
    Boolean(pickerAction) ||
    Boolean(confirmDeleteTargets) ||
    Boolean(previewFile);

  const closeContextMenu = useCallback(() => setContextMenu(null), []);

  // Enable directory selection attribute on folder picker input without React DOM warnings
  useEffect(() => {
    const input = folderInputRef.current;
    if (!input) return;
    input.setAttribute('webkitdirectory', '');
    input.setAttribute('directory', '');
  }, []);

  // Reset drag state whenever a modal/preview opens or drag ends / window blurs
  useEffect(() => {
    if (anyModalOpen) {
      dragDepthRef.current = 0;
      setDragOver(false);
      internalDragItemsRef.current = null;
      setDropTargetFolderId(null);
    }
  }, [anyModalOpen]);

  useEffect(() => {
    const resetDrag = () => {
      dragDepthRef.current = 0;
      setDragOver(false);
      internalDragItemsRef.current = null;
      setDropTargetFolderId(null);
    };
    window.addEventListener('dragend', resetDrag);
    window.addEventListener('blur', resetDrag);
    return () => {
      window.removeEventListener('dragend', resetDrag);
      window.removeEventListener('blur', resetDrag);
    };
  }, []);

  const loadStorageStats = useCallback(async () => {
    storageAbortRef.current?.abort();
    const controller = new AbortController();
    storageAbortRef.current = controller;
    setStorageStatsError(null);
    try {
      const res = await apiClient.get<FilesStorageStats>('/storage/stats', { signal: controller.signal });
      if (controller.signal.aborted) return;
      if (res && typeof res === 'object' && 'files' in res && res.files && typeof res.files.over_quota === 'boolean') {
        setStorageStats(res);
      }
    } catch (err) {
      if (
        controller.signal.aborted ||
        (err instanceof DOMException && err.name === 'AbortError') ||
        (err instanceof Error && err.name === 'AbortError')
      ) {
        return;
      }
      setStorageStatsError(
        err instanceof ApiError ? err.message : translate(localeRef.current, 'files.storageStatsLoadError')
      );
    }
  }, []);

  useEffect(() => {
    void loadStorageStats();
    return () => {
      storageAbortRef.current?.abort();
    };
  }, [loadStorageStats]);

  const loadContents = useCallback(
    async (options?: { silent?: boolean }) => {
      const silent = options?.silent ?? false;
      loadAbortRef.current?.abort();
      const controller = new AbortController();
      loadAbortRef.current = controller;
      const reqId = ++loadRequestIdRef.current;

      if (!silent) {
        setLoading(true);
      }
      try {
        const params = new URLSearchParams();
        if (currentFolderId) params.set('parent_id', currentFolderId);
        if (sort !== 'name_asc') params.set('sort', sort);
        if (dateFrom || dateTo) {
          params.set('date_field', dateField);
          if (dateFrom) params.set('date_from', dateFrom);
          if (dateTo) params.set('date_to', dateTo);
        }
        const qs = params.toString();
        const res = await apiClient.get<ExtendedFolderContentsResponse>(
          `/folders${qs ? `?${qs}` : ''}`,
          { signal: controller.signal }
        );
        if (controller.signal.aborted || reqId !== loadRequestIdRef.current) return;
        setData({
          folder: res.folder ?? null,
          breadcrumbs: res.breadcrumbs ?? [],
          folders: res.folders ?? [],
          files: res.files ?? [],
        });
      } catch (err) {
        if (controller.signal.aborted || (err instanceof DOMException && err.name === 'AbortError')) {
          return;
        }
        if (reqId !== loadRequestIdRef.current) return;
        notify(err instanceof ApiError ? err.message : translate(localeRef.current, 'files.loadError'), 'danger');
      } finally {
        if (!silent && !controller.signal.aborted && reqId === loadRequestIdRef.current) {
          setLoading(false);
        }
      }
    },
    [currentFolderId, sort, dateField, dateFrom, dateTo, notify]
  );

  useEffect(() => {
    return () => {
      loadAbortRef.current?.abort();
    };
  }, []);

  const scheduleSilentRefresh = useCallback(() => {
    if (silentRefreshTimerRef.current !== null) {
      window.clearTimeout(silentRefreshTimerRef.current);
    }
    silentRefreshTimerRef.current = window.setTimeout(() => {
      silentRefreshTimerRef.current = null;
      void loadContents({ silent: true });
    }, 300);
  }, [loadContents]);

  useEffect(() => {
    return () => {
      if (silentRefreshTimerRef.current !== null) {
        window.clearTimeout(silentRefreshTimerRef.current);
        silentRefreshTimerRef.current = null;
      }
    };
  }, [currentFolderId]);

  // Listen for live SSE events (thumbnail.ready, thumbnail.cleared, file.*, folder.*, storage.updated)
  useEffect(() => {
    const onRealtime = (event: Event) => {
      const detail = (event as CustomEvent<FilesRealtimePayload>).detail;
      if (!detail || !detail.type) return;

      if (detail.type === 'thumbnail.ready') {
        const fileId = typeof detail.data?.file_id === 'string' ? detail.data.file_id : null;
        const version = typeof detail.data?.version === 'number' ? detail.data.version : 1;
        if (!fileId) return;
        setData((prev) => {
          let matched = false;
          const nextFiles = prev.files.map((f) => {
            if (f.id === fileId) {
              matched = true;
              return { ...f, has_thumbnail: true, thumbnail_version: version };
            }
            return f;
          });
          return matched ? { ...prev, files: nextFiles } : prev;
        });
        return;
      }

      if (detail.type === 'thumbnail.cleared') {
        setData((prev) => ({
          ...prev,
          files: prev.files.map((f) =>
            f.has_thumbnail ? { ...f, has_thumbnail: false, thumbnail_version: 0 } : f
          ),
        }));
        return;
      }

      if (detail.type === 'storage.updated') {
        void loadStorageStats();
        return;
      }

      if (
        detail.type.startsWith('file.') ||
        detail.type.startsWith('folder.') ||
        detail.type === 'resync_required'
      ) {
        scheduleSilentRefresh();
      }
    };

    window.addEventListener(FILES_REALTIME_EVENT, onRealtime);
    return () => window.removeEventListener(FILES_REALTIME_EVENT, onRealtime);
  }, [loadStorageStats, scheduleSilentRefresh]);

  const availableFileTypes = useMemo(() => {
    const set = new Set<string>();
    for (const f of data.files) {
      set.add(getFileTypeLabel(f, locale));
    }
    return Array.from(set).sort((a, b) => a.localeCompare(b));
  }, [data.files, locale]);

  const displayedFolders = useMemo(() => {
    if (typeFilter !== 'all' && typeFilter !== 'folders') {
      return [];
    }
    const q = filter.trim().toLowerCase();
    if (!q) return data.folders;
    return data.folders.filter((f) => f.name.toLowerCase().includes(q));
  }, [data.folders, filter, typeFilter]);

  const displayedFiles = useMemo(() => {
    if (typeFilter === 'folders') {
      return [];
    }
    const q = filter.trim().toLowerCase();
    return data.files.filter((f) => {
      const label = getFileTypeLabel(f, locale);
      if (typeFilter !== 'all' && typeFilter !== 'files' && label !== typeFilter) {
        return false;
      }
      if (!q) return true;
      return f.name.toLowerCase().includes(q) || label.toLowerCase().includes(q);
    });
  }, [data.files, filter, typeFilter, locale]);

  const orderedItems = useMemo<SelectableItem[]>(() => {
    const out: SelectableItem[] = [];
    for (const folder of displayedFolders) {
      out.push({ key: itemKey('folder', folder.id), type: 'folder', id: folder.id, name: folder.name, folder });
    }
    for (const file of displayedFiles) {
      out.push({ key: itemKey('file', file.id), type: 'file', id: file.id, name: file.name, file });
    }
    return out;
  }, [displayedFolders, displayedFiles]);

  const {
    selectedKeys,
    marqueeRect,
    clearSelection,
    selectAll,
    selectSingleIfUnselected,
    handleItemClick,
  } = useFileSelection({
    orderedItems,
    containerRef: workspaceRef,
    disabled: anyModalOpen,
    onContextMenuClose: closeContextMenu,
  });

  const setViewMode = useCallback(
    (next: 'list' | 'grid') => {
      if (next !== viewMode) {
        clearSelection();
        setViewModeState(next);
      }
    },
    [viewMode, clearSelection]
  );

  useEffect(() => {
    clearSelection();
    setTypeFilter('all');
  }, [currentFolderId, clearSelection]);

  useEffect(() => {
    clearSelection();
    void loadContents();
  }, [loadContents, clearSelection]);

  // Silently refresh contents (debounced, no spinner flash) when uploads or folder creations land here
  const lastCompletedSeq = uploads?.lastCompleted?.seq ?? 0;
  const lastCompletedFolderId = uploads?.lastCompleted?.folderId ?? null;
  useEffect(() => {
    if (lastCompletedSeq > 0) {
      void loadStorageStats();
      if (lastCompletedFolderId === currentFolderId) {
        scheduleSilentRefresh();
      }
    }
  }, [lastCompletedSeq, lastCompletedFolderId, currentFolderId, scheduleSilentRefresh, loadStorageStats]);

  const lastFolderCreatedSeq = uploads?.lastFolderCreated?.seq ?? 0;
  const lastFolderCreatedParentId = uploads?.lastFolderCreated?.parentFolderId ?? null;
  useEffect(() => {
    if (lastFolderCreatedSeq > 0 && lastFolderCreatedParentId === currentFolderId) {
      scheduleSilentRefresh();
    }
  }, [lastFolderCreatedSeq, lastFolderCreatedParentId, currentFolderId, scheduleSilentRefresh]);

  const selectedItems = useMemo(
    () => orderedItems.filter((item) => selectedKeys.has(item.key)),
    [orderedItems, selectedKeys]
  );

  // Auto-close FileInfoPanel when selection is cleared
  useEffect(() => {
    if (selectedItems.length === 0 && infoPanelOpen) {
      setInfoPanelOpen(false);
    }
  }, [selectedItems.length, infoPanelOpen]);

  const selectedFolders = useMemo(
    () =>
      selectedItems
        .filter((i): i is Extract<SelectableItem, { type: 'folder' }> => i.type === 'folder')
        .map((i) => i.folder),
    [selectedItems]
  );

  const selectedFiles = useMemo(
    () =>
      selectedItems
        .filter((i): i is Extract<SelectableItem, { type: 'file' }> => i.type === 'file')
        .map((i) => i.file),
    [selectedItems]
  );

  const cutKeySet = useMemo(() => {
    if (!clipboard || clipboard.mode !== 'cut') return new Set<string>();
    return new Set(clipboard.items.map((i) => itemKey(i.type, i.id)));
  }, [clipboard]);

  const locationPath = useMemo(() => {
    const rootLabel = t('files.mySpace');
    if (data.breadcrumbs.length === 0) return rootLabel;
    return [rootLabel, ...data.breadcrumbs.map((b) => b.name)].join(' / ');
  }, [data.breadcrumbs, t]);

  const totalBytesInView = useMemo(
    () => data.files.reduce((sum, f) => sum + (f.size_bytes ?? 0), 0),
    [data.files]
  );

  const hasActiveFilters = Boolean(dateFrom || dateTo || typeFilter !== 'all' || sort !== 'name_asc');

  const toClipboardRefs = useCallback(
    (items: SelectableItem[]): ClipboardItemRef[] =>
      items.map((i) => ({
        type: i.type,
        id: i.id,
        name: i.name,
        sourceFolderId: currentFolderId,
      })),
    [currentFolderId]
  );

  // Upload queueing (delegates to global topbar UploadProvider; falls back safely in isolated tests)
  const enqueueBatchUpload = useCallback(
    async (batch: ExtractedUploadBatch) => {
      if (batch.folders.length === 0 && batch.files.length === 0) return;

      if (uploads) {
        await uploads.enqueueBatch(batch, currentFolderId);
        return;
      }

      const dirMap = new Map<string, string | null>([['', currentFolderId]]);
      for (const dirPath of batch.folders) {
        const idx = dirPath.lastIndexOf('/');
        const parentPath = idx === -1 ? '' : dirPath.slice(0, idx);
        const name = idx === -1 ? dirPath : dirPath.slice(idx + 1);
        const parentId = dirMap.get(parentPath) ?? currentFolderId;
        try {
          const created = await apiClient.post<Folder>('/folders', { name, parent_id: parentId });
          dirMap.set(dirPath, created.id);
        } catch (err) {
          notify(
            err instanceof ApiError ? err.message : translate(localeRef.current, 'files.folderCreateNamedError', { name }),
            'danger'
          );
        }
      }

      for (const entry of batch.files) {
        const targetFolderId = dirMap.get(entry.relativeDir) ?? currentFolderId;
        const handle = uploadFileWithProgress(entry.file, targetFolderId, () => {});
        void handle.promise
          .then(() => scheduleSilentRefresh())
          .catch((err) => {
            notify(
              err instanceof ApiError ? err.message : translate(localeRef.current, 'files.uploadFileError'),
              'danger'
            );
          });
      }
      if (batch.folders.length > 0 && batch.files.length === 0) {
        scheduleSilentRefresh();
      }
    },
    [uploads, currentFolderId, scheduleSilentRefresh, notify]
  );

  const handleFileInputChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    if (e.target.files && e.target.files.length > 0) {
      void enqueueBatchUpload(extractFromFileList(e.target.files));
    }
    e.target.value = '';
  };

  const handleFolderInputChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    if (e.target.files && e.target.files.length > 0) {
      void enqueueBatchUpload(extractFromFileList(e.target.files));
    }
    e.target.value = '';
  };

  const isInternalDrag = useCallback((dt: DataTransfer | null | undefined): boolean => {
    if (internalDragItemsRef.current && internalDragItemsRef.current.length > 0) {
      return true;
    }
    return Boolean(dt && Array.from(dt.types ?? []).includes(INTERNAL_DRAG_MIME));
  }, []);

  const isExternalFileDrag = useCallback(
    (dt: DataTransfer | null | undefined): boolean => {
      if (isInternalDrag(dt)) return false;
      return Boolean(dt && Array.from(dt.types ?? []).includes('Files'));
    },
    [isInternalDrag]
  );

  const clearInternalDrag = useCallback(() => {
    internalDragItemsRef.current = null;
    setDropTargetFolderId(null);
  }, []);

  const readInternalDragItems = useCallback((dt: DataTransfer | null | undefined): ClipboardItemRef[] | null => {
    if (internalDragItemsRef.current && internalDragItemsRef.current.length > 0) {
      return internalDragItemsRef.current;
    }
    if (dt && typeof dt.getData === 'function') {
      try {
        const raw = dt.getData(INTERNAL_DRAG_MIME);
        if (raw) {
          const parsed = JSON.parse(raw) as ClipboardItemRef[];
          if (Array.isArray(parsed) && parsed.length > 0) {
            return parsed;
          }
        }
      } catch {
        // Ignore malformed internal drag data
      }
    }
    return null;
  }, []);

  const handleItemDragStart = useCallback(
    (e: React.DragEvent, item: SelectableItem) => {
      if (anyModalOpen) {
        e.preventDefault();
        return;
      }
      closeContextMenu();
      const itemsToDrag = selectedKeys.has(item.key) ? selectedItems : [item];
      const refs = toClipboardRefs(itemsToDrag);
      internalDragItemsRef.current = refs;

      if (e.dataTransfer) {
        e.dataTransfer.effectAllowed = 'move';
        try {
          e.dataTransfer.setData(INTERNAL_DRAG_MIME, JSON.stringify(refs));
          e.dataTransfer.setData('text/plain', refs.map((r) => r.name).join(', '));
        } catch {
          // Some synthetic test DataTransfer stubs may not support setData
        }
      }
    },
    [anyModalOpen, closeContextMenu, selectedKeys, selectedItems, toClipboardRefs]
  );

  const handleDragEnter = (e: React.DragEvent) => {
    if (anyModalOpen || !isExternalFileDrag(e.dataTransfer)) return;
    e.preventDefault();
    dragDepthRef.current += 1;
    if (dragDepthRef.current === 1) {
      setDragOver(true);
    }
  };

  const handleDragOver = (e: React.DragEvent) => {
    if (anyModalOpen || !isExternalFileDrag(e.dataTransfer)) return;
    e.preventDefault();
    if (e.dataTransfer) {
      e.dataTransfer.dropEffect = 'copy';
    }
  };

  const handleDragLeave = (e: React.DragEvent) => {
    if (anyModalOpen || !isExternalFileDrag(e.dataTransfer)) return;
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
    if (dragDepthRef.current === 0) {
      setDragOver(false);
    }
  };

  const handleDropFiles = (e: React.DragEvent) => {
    dragDepthRef.current = 0;
    setDragOver(false);
    if (anyModalOpen) return;
    if (isInternalDrag(e.dataTransfer)) {
      clearInternalDrag();
      return;
    }
    if (!isExternalFileDrag(e.dataTransfer) && (!e.dataTransfer?.files || e.dataTransfer.files.length === 0)) {
      return;
    }
    e.preventDefault();
    e.stopPropagation();
    const extraction = extractFromDataTransfer(e.dataTransfer);
    void extraction.then((batch) => {
      if (batch.skippedCount && batch.skippedCount > 0) {
        notify(
          batch.skippedCount === 1
            ? t('files.droppedSkippedOne')
            : t('files.droppedSkippedMany', { count: batch.skippedCount }),
          'warning'
        );
      }
      if (batch.folders.length > 0 || batch.files.length > 0) {
        void enqueueBatchUpload(batch);
      }
    });
  };

  const handleDownloadFile = useCallback(
    (file: Pick<FileItem, 'id' | 'name'>) => {
      void downloadAuthenticatedFile(file).catch((err) => {
        notify(
          err instanceof ApiError ? err.message : t('common.serverCommunicationError'),
          'danger'
        );
      });
    },
    [notify, t]
  );

  // Primary open / preview action
  const handleOpenItem = useCallback(
    (item: SelectableItem) => {
      if (item.type === 'folder') {
        navigate(`/files/folder/${item.id}`);
        return;
      }
      const file = item.file;
      const nativeKind = getNativePreviewKind(file.name, file.mime_type, file.is_plain_text);
      if (nativeKind === 'svg' && file.is_previewable !== false) {
        setPreviewFile(file);
      } else if (file.is_plain_text) {
        navigate(`/files/edit/${file.id}`);
      } else if (canPreviewFile(file)) {
        setPreviewFile(file);
      } else {
        handleDownloadFile(file);
      }
    },
    [navigate, handleDownloadFile]
  );

  // Right-click or touch long-press on an item
  const handleItemContextMenu = useCallback(
    (e: React.MouseEvent, item: SelectableItem) => {
      e.preventDefault();
      e.stopPropagation();
      selectSingleIfUnselected(item.key);
      setContextMenu({ x: e.clientX, y: e.clientY, kind: 'items' });
    },
    [selectSingleIfUnselected]
  );

  const handleItemLongPress = useCallback(
    (item: SelectableItem, x: number, y: number) => {
      selectSingleIfUnselected(item.key);
      setContextMenu({ x, y, kind: 'items' });
    },
    [selectSingleIfUnselected]
  );

  // Right-click on empty workspace
  const handleWorkspaceContextMenu = useCallback((e: React.MouseEvent) => {
    const target = e.target as HTMLElement;
    if (target.closest('[data-item-hit="true"]')) return;
    e.preventDefault();
    setContextMenu({ x: e.clientX, y: e.clientY, kind: 'empty' });
  }, []);

  // CRUD handlers
  const handleCreateFolder = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newFolderName.trim()) return;
    setCreating(true);
    try {
      const created = await apiClient.post<Folder>('/folders', {
        name: newFolderName.trim(),
        parent_id: currentFolderId,
      });
      if (created?.id) {
        recordHistory({
          type: 'create_folder',
          id: created.id,
          name: created.name,
          parentFolderId: created.parent_id ?? currentFolderId,
        });
      }
      setNewFolderName('');
      setNewFolderOpen(false);
      notify(t('files.folderCreated'), 'success');
      await loadContents({ silent: true });
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('files.folderCreateError'), 'danger');
    } finally {
      setCreating(false);
    }
  };

  const handleCreateTextFile = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newTextName.trim()) return;
    setCreating(true);
    try {
      const created = await apiClient.post<FileItem>('/files/text', {
        name: newTextName.trim(),
        folder_id: currentFolderId,
        content: newTextContent,
      });
      setNewTextName('');
      setNewTextContent('');
      setNewTextOpen(false);
      notify(t('files.textCreated'), 'success');
      navigate(`/files/edit/${created.id}`);
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('files.textCreateError'), 'danger');
    } finally {
      setCreating(false);
    }
  };

  const handleRenameSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!renameTarget || !renameValue.trim()) return;
    setCreating(true);
    try {
      const endpoint = renameTarget.type === 'folder' ? `/folders/${renameTarget.id}` : `/files/${renameTarget.id}`;
      await apiClient.patch(endpoint, { name: renameValue.trim() });
      setRenameTarget(null);
      notify(t('files.renamed'), 'success');
      await loadContents({ silent: true });
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('files.renameError'), 'danger');
    } finally {
      setCreating(false);
    }
  };

  const executeBatchTransfer = useCallback(
    async (
      mode: 'move' | 'copy',
      items: ClipboardItemRef[],
      targetFolderId: string | null
    ): Promise<{ okCount: number; succeededKeys: Set<string> }> => {
      let okCount = 0;
      const succeededKeys = new Set<string>();
      let firstError: string | null = null;
      const movedItems: MoveHistoryItem[] = [];
      const copiedItems: CopyHistoryItem[] = [];

      for (const item of items) {
        try {
          if (mode === 'move') {
            if (item.sourceFolderId === targetFolderId) {
              okCount += 1;
              succeededKeys.add(itemKey(item.type, item.id));
              continue;
            }
            if (item.type === 'folder') {
              if (item.id === targetFolderId) {
                throw new Error(t('files.moveIntoSelfError', { name: item.name }));
              }
              await apiClient.patch(`/folders/${item.id}`, {
                parent_id: targetFolderId,
                move_to_root: targetFolderId === null,
              });
            } else {
              await apiClient.patch(`/files/${item.id}`, {
                folder_id: targetFolderId,
                move_to_root: targetFolderId === null,
              });
            }
            movedItems.push({
              itemType: item.type,
              id: item.id,
              fromFolderId: item.sourceFolderId,
              toFolderId: targetFolderId,
            });
          } else if (item.type === 'folder') {
            const created = await apiClient.post<Folder>(`/folders/${item.id}/copy`, {
              target_parent_id: targetFolderId,
            });
            if (created?.id) {
              copiedItems.push({
                itemType: 'folder',
                createdId: created.id,
                name: created.name ?? item.name,
              });
            }
          } else {
            const created = await apiClient.post<FileItem>(`/files/${item.id}/copy`, {
              target_folder_id: targetFolderId,
            });
            if (created?.id) {
              copiedItems.push({
                itemType: 'file',
                createdId: created.id,
                name: created.name ?? item.name,
              });
            }
          }
          okCount += 1;
          succeededKeys.add(itemKey(item.type, item.id));
        } catch (err) {
          const msg =
            err instanceof ApiError ? err.message : err instanceof Error ? err.message : t('files.operationFailed');
          if (!firstError) firstError = msg;
        }
      }

      if (mode === 'move' && movedItems.length > 0) {
        recordHistory({ type: 'move', items: movedItems });
      } else if (mode === 'copy' && copiedItems.length > 0) {
        recordHistory({ type: 'copy', items: copiedItems });
      }

      if (firstError) {
        notify(firstError, 'danger');
      } else if (okCount > 0) {
        if (mode === 'move') {
          notify(
            okCount === 1 ? t('files.movedOne') : t('files.movedMany', { count: okCount }),
            'success'
          );
        } else {
          notify(
            okCount === 1 ? t('files.copiedOne') : t('files.copiedMany', { count: okCount }),
            'success'
          );
        }
      }

      await loadContents({ silent: true });
      return { okCount, succeededKeys };
    },
    [loadContents, notify, recordHistory, t]
  );

  const handleFolderDragOver = useCallback(
    (e: React.DragEvent, targetFolderId: string) => {
      if (anyModalOpen || !isInternalDrag(e.dataTransfer)) return;
      e.preventDefault();
      e.stopPropagation();

      const targetKey = itemKey('folder', targetFolderId);
      const draggedItems = readInternalDragItems(e.dataTransfer);
      const isBlockedTarget =
        selectedKeys.has(targetKey) ||
        Boolean(draggedItems?.some((item) => item.type === 'folder' && item.id === targetFolderId));

      if (isBlockedTarget) {
        if (e.dataTransfer) {
          e.dataTransfer.dropEffect = 'none';
        }
        setDropTargetFolderId((prev) => (prev === targetFolderId ? null : prev));
        return;
      }

      if (e.dataTransfer) {
        e.dataTransfer.dropEffect = 'move';
      }
      setDropTargetFolderId(targetFolderId);
    },
    [anyModalOpen, isInternalDrag, readInternalDragItems, selectedKeys]
  );

  const handleFolderDragLeave = useCallback(
    (e: React.DragEvent, targetFolderId: string) => {
      if (!isInternalDrag(e.dataTransfer)) return;
      const related = e.relatedTarget as Node | null;
      if (related && e.currentTarget.contains(related)) return;
      setDropTargetFolderId((prev) => (prev === targetFolderId ? null : prev));
    },
    [isInternalDrag]
  );

  const handleFolderDrop = useCallback(
    (e: React.DragEvent, targetFolder: Folder) => {
      if (anyModalOpen || !isInternalDrag(e.dataTransfer)) return;
      e.preventDefault();
      e.stopPropagation();

      const draggedItems = readInternalDragItems(e.dataTransfer);
      clearInternalDrag();

      const targetKey = itemKey('folder', targetFolder.id);
      const isBlockedTarget =
        selectedKeys.has(targetKey) ||
        !draggedItems ||
        draggedItems.length === 0 ||
        draggedItems.some((item) => item.type === 'folder' && item.id === targetFolder.id);

      if (isBlockedTarget) {
        // Target folder is in selection or is one of the dragged items -> no-op, keep selection intact
        return;
      }

      const draggedWasSelected = draggedItems.some((item) =>
        selectedKeys.has(itemKey(item.type, item.id))
      );

      void executeBatchTransfer('move', draggedItems, targetFolder.id).then(({ okCount }) => {
        if (okCount > 0 && draggedWasSelected) {
          clearSelection();
        }
      });
    },
    [
      anyModalOpen,
      isInternalDrag,
      readInternalDragItems,
      clearInternalDrag,
      selectedKeys,
      executeBatchTransfer,
      clearSelection,
    ]
  );

  const handlePickerConfirm = async (targetFolderId: string | null) => {
    if (!pickerAction) return;
    await executeBatchTransfer(pickerAction.mode, pickerAction.items, targetFolderId);
    clearSelection();
  };

  const handleConfirmDelete = async () => {
    if (!confirmDeleteTargets || confirmDeleteTargets.length === 0) return;
    setDeleting(true);
    let okCount = 0;
    let firstError: string | null = null;
    const deletedItems: DeleteHistoryItem[] = [];

    try {
      for (const item of confirmDeleteTargets) {
        try {
          const endpoint = item.type === 'folder' ? `/folders/${item.id}` : `/files/${item.id}`;
          await apiClient.delete(endpoint);
          okCount += 1;
          deletedItems.push({ itemType: item.type, id: item.id });
        } catch (err) {
          if (!firstError) {
            firstError = err instanceof ApiError ? err.message : t('files.trashError');
          }
        }
      }

      if (deletedItems.length > 0) {
        recordHistory({ type: 'delete', items: deletedItems });
      }

      if (firstError) {
        notify(firstError, 'danger');
      } else if (okCount > 0) {
        notify(
          okCount === 1
            ? t('files.sentToTrashOne', { name: confirmDeleteTargets[0].name })
            : t('files.sentToTrashMany', { count: okCount }),
          'info'
        );
      }

      setConfirmDeleteTargets(null);
      clearSelection();
      await loadContents({ silent: true });
      void loadStorageStats();
    } finally {
      setDeleting(false);
    }
  };

  // Clipboard shortcuts actions
  const handleCopySelection = useCallback(() => {
    if (selectedItems.length === 0) return;
    const refs = toClipboardRefs(selectedItems);
    setClipboard({ mode: 'copy', items: refs });
    notify(
      refs.length === 1
        ? t('files.copiedToClipboardOne', { name: refs[0].name })
        : t('files.copiedToClipboardMany', { count: refs.length }),
      'info'
    );
  }, [selectedItems, toClipboardRefs, setClipboard, notify, t]);

  const handleCutSelection = useCallback(() => {
    if (selectedItems.length === 0) return;
    const refs = toClipboardRefs(selectedItems);
    setClipboard({ mode: 'cut', items: refs });
    notify(
      refs.length === 1
        ? t('files.cutToClipboardOne', { name: refs[0].name })
        : t('files.cutToClipboardMany', { count: refs.length }),
      'info'
    );
  }, [selectedItems, toClipboardRefs, setClipboard, notify, t]);

  const handlePasteClipboard = useCallback(async () => {
    if (!clipboard || clipboard.items.length === 0) return;
    const mode = clipboard.mode === 'cut' ? 'move' : 'copy';
    const items = clipboard.items;
    const { succeededKeys } = await executeBatchTransfer(mode, items, currentFolderId);
    if (clipboard.mode === 'cut' && succeededKeys.size > 0) {
      const remaining = items.filter((item) => !succeededKeys.has(itemKey(item.type, item.id)));
      if (remaining.length === 0) {
        clearClipboard();
      } else {
        setClipboard({ mode: 'cut', items: remaining });
      }
    }
  }, [clipboard, currentFolderId, executeBatchTransfer, clearClipboard, setClipboard]);

  const requestDeleteSelection = useCallback(() => {
    if (selectedItems.length === 0) return;
    setConfirmDeleteTargets(toClipboardRefs(selectedItems));
  }, [selectedItems, toClipboardRefs]);

  const handleUndo = useCallback(async () => {
    const result = await undoHistory();
    if (result.applied && result.entry) {
      await loadContents({ silent: true });
      void loadStorageStats();
      if (result.error) {
        notify(result.error, 'warning');
      } else {
        notify(historyFeedbackMessage('undo', result.entry, t), 'info');
      }
    } else if (result.error) {
      notify(result.error, 'danger');
    }
  }, [undoHistory, loadContents, loadStorageStats, notify, t]);

  const handleRedo = useCallback(async () => {
    const result = await redoHistory();
    if (result.applied && result.entry) {
      await loadContents({ silent: true });
      void loadStorageStats();
      if (result.error) {
        notify(result.error, 'warning');
      } else {
        notify(historyFeedbackMessage('redo', result.entry, t), 'info');
      }
    } else if (result.error) {
      notify(result.error, 'danger');
    }
  }, [redoHistory, loadContents, loadStorageStats, notify, t]);

  // Global keyboard shortcuts scoped to FilesPage
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (anyModalOpen || Boolean(document.querySelector('[role="dialog"][aria-modal="true"]'))) return;

      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === 'INPUT' ||
          target.tagName === 'TEXTAREA' ||
          target.tagName === 'SELECT' ||
          target.isContentEditable)
      ) {
        return;
      }

      const mod = e.ctrlKey || e.metaKey;
      const key = e.key.toLowerCase();

      if (mod && !e.altKey && ((key === 'z' && e.shiftKey) || (key === 'y' && !e.shiftKey))) {
        if (canRedo) {
          e.preventDefault();
          void handleRedo();
        }
        return;
      }
      if (mod && !e.altKey && key === 'z' && !e.shiftKey) {
        if (canUndo) {
          e.preventDefault();
          void handleUndo();
        }
        return;
      }

      // Never hijack Ctrl+C / Ctrl+X when the user has highlighted UI text to copy natively.
      if (mod && (key === 'c' || key === 'x')) {
        const textSel = window.getSelection();
        if (textSel && !textSel.isCollapsed && textSel.toString().trim().length > 0) {
          return;
        }
      }

      if (mod && key === 'c' && selectedItems.length > 0) {
        e.preventDefault();
        handleCopySelection();
        return;
      }
      if (mod && key === 'x' && selectedItems.length > 0) {
        e.preventDefault();
        handleCutSelection();
        return;
      }
      if (mod && key === 'v' && clipboard && clipboard.items.length > 0) {
        e.preventDefault();
        void handlePasteClipboard();
        return;
      }
      if (mod && key === 'a' && orderedItems.length > 0) {
        e.preventDefault();
        selectAll();
        return;
      }
      if ((e.key === 'Delete' || e.key === 'Del') && selectedItems.length > 0) {
        e.preventDefault();
        requestDeleteSelection();
        return;
      }
      if (e.key === 'Escape') {
        if (contextMenu) {
          setContextMenu(null);
        } else if (infoPanelOpen) {
          setInfoPanelOpen(false);
        } else if (selectedKeys.size > 0) {
          clearSelection();
        }
      }
    };

    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    anyModalOpen,
    selectedItems,
    orderedItems.length,
    clipboard,
    contextMenu,
    infoPanelOpen,
    selectedKeys.size,
    canUndo,
    canRedo,
    handleUndo,
    handleRedo,
    handleCopySelection,
    handleCutSelection,
    handlePasteClipboard,
    selectAll,
    requestDeleteSelection,
    clearSelection,
  ]);

  // Context menu entries
  const contextMenuEntries = useMemo<ContextMenuEntry[]>(() => {
    if (!contextMenu) return [];

    if (contextMenu.kind === 'empty') {
      return [
        {
          id: 'new-folder',
          label: t('files.newFolder'),
          icon: <FolderPlus className="h-4 w-4" strokeWidth={1.75} />,
          onClick: () => setNewFolderOpen(true),
        },
        {
          id: 'new-text',
          label: t('files.newTextFile'),
          icon: <FilePlus2 className="h-4 w-4" strokeWidth={1.75} />,
          onClick: () => setNewTextOpen(true),
        },
        {
          id: 'upload',
          label: t('files.uploadFiles'),
          icon: <Upload className="h-4 w-4" strokeWidth={1.75} />,
          onClick: () => fileInputRef.current?.click(),
        },
        {
          id: 'upload-folder',
          label: t('files.uploadFolder'),
          icon: <FolderUp className="h-4 w-4" strokeWidth={1.75} />,
          onClick: () => folderInputRef.current?.click(),
        },
        { type: 'separator', id: 'sep-empty' },
        {
          id: 'paste',
          label:
            clipboard && clipboard.items.length > 0
              ? t('files.pasteCount', { count: clipboard.items.length })
              : t('files.paste'),
          icon: <ClipboardPaste className="h-4 w-4" strokeWidth={1.75} />,
          shortcut: 'Ctrl+V',
          disabled: !clipboard || clipboard.items.length === 0,
          onClick: () => void handlePasteClipboard(),
        },
      ];
    }

    const count = selectedItems.length;
    if (count === 0) return [];

    const refs = toClipboardRefs(selectedItems);

    if (count === 1) {
      const single = selectedItems[0];
      const entries: ContextMenuEntry[] = [];

      if (single.type === 'folder') {
        entries.push({
          id: 'open-folder',
          label: t('files.openFolder'),
          icon: <FolderOpen className="h-4 w-4" strokeWidth={1.75} />,
          onClick: () => navigate(`/files/folder/${single.id}`),
        });
      } else {
        if (canPreviewFile(single.file)) {
          entries.push({
            id: 'preview-file',
            label: t('files.preview'),
            icon: <Eye className="h-4 w-4" strokeWidth={1.75} />,
            onClick: () => setPreviewFile(single.file),
          });
        }
        if (single.file.is_plain_text) {
          entries.push({
            id: 'edit-file',
            label: t('files.openInEditor'),
            icon: <Pencil className="h-4 w-4" strokeWidth={1.75} />,
            onClick: () => navigate(`/files/edit/${single.id}`),
          });
        }
        entries.push({
          id: 'download-file',
          label: t('files.download'),
          icon: <Download className="h-4 w-4" strokeWidth={1.75} />,
          onClick: () => handleDownloadFile(single.file),
        });
      }

      entries.push(
        { type: 'separator', id: 'sep-1' },
        {
          id: 'rename',
          label: t('files.rename'),
          icon: <Pencil className="h-4 w-4" strokeWidth={1.75} />,
          onClick: () => {
            setRenameTarget({ type: single.type, id: single.id, name: single.name });
            setRenameValue(single.name);
          },
        },
        {
          id: 'copy-clip',
          label: t('files.copy'),
          icon: <Copy className="h-4 w-4" strokeWidth={1.75} />,
          shortcut: 'Ctrl+C',
          onClick: handleCopySelection,
        },
        {
          id: 'cut-clip',
          label: t('files.cut'),
          icon: <Scissors className="h-4 w-4" strokeWidth={1.75} />,
          shortcut: 'Ctrl+X',
          onClick: handleCutSelection,
        },
        {
          id: 'copy-to',
          label: t('files.copyTo'),
          icon: <Copy className="h-4 w-4" strokeWidth={1.75} />,
          onClick: () => setPickerAction({ mode: 'copy', items: refs }),
        },
        {
          id: 'move-to',
          label: t('files.moveTo'),
          icon: <FolderInput className="h-4 w-4" strokeWidth={1.75} />,
          onClick: () => setPickerAction({ mode: 'move', items: refs }),
        }
      );

      if (onShareTarget) {
        entries.push({
          id: 'share',
          label: t('files.shareLink'),
          icon: <Share2 className="h-4 w-4" strokeWidth={1.75} />,
          onClick: () => onShareTarget({ type: single.type, id: single.id, name: single.name }),
        });
      }

      entries.push(
        {
          id: 'info',
          label: t('files.info'),
          icon: <Info className="h-4 w-4" strokeWidth={1.75} />,
          onClick: () => setInfoPanelOpen(true),
        },
        { type: 'separator', id: 'sep-2' },
        {
          id: 'delete',
          label: t('files.delete'),
          icon: <Trash2 className="h-4 w-4" strokeWidth={1.75} />,
          shortcut: 'Del',
          danger: true,
          onClick: requestDeleteSelection,
        }
      );

      return entries;
    }

    return [
      {
        id: 'copy-clip-multi',
        label: t('files.copyMany', { count }),
        icon: <Copy className="h-4 w-4" strokeWidth={1.75} />,
        shortcut: 'Ctrl+C',
        onClick: handleCopySelection,
      },
      {
        id: 'cut-clip-multi',
        label: t('files.cutMany', { count }),
        icon: <Scissors className="h-4 w-4" strokeWidth={1.75} />,
        shortcut: 'Ctrl+X',
        onClick: handleCutSelection,
      },
      {
        id: 'copy-to-multi',
        label: t('files.copyManyTo', { count }),
        icon: <Copy className="h-4 w-4" strokeWidth={1.75} />,
        onClick: () => setPickerAction({ mode: 'copy', items: refs }),
      },
      {
        id: 'move-to-multi',
        label: t('files.moveManyTo', { count }),
        icon: <FolderInput className="h-4 w-4" strokeWidth={1.75} />,
        onClick: () => setPickerAction({ mode: 'move', items: refs }),
      },
      { type: 'separator', id: 'sep-multi' },
      {
        id: 'delete-multi',
        label: t('files.deleteMany', { count }),
        icon: <Trash2 className="h-4 w-4" strokeWidth={1.75} />,
        shortcut: 'Del',
        danger: true,
        onClick: requestDeleteSelection,
      },
    ];
  }, [
    contextMenu,
    clipboard,
    selectedItems,
    toClipboardRefs,
    navigate,
    onShareTarget,
    handleCopySelection,
    handleCutSelection,
    handlePasteClipboard,
    handleDownloadFile,
    requestDeleteSelection,
    t,
  ]);

  const disabledMoveFolderIds = useMemo(() => {
    if (!pickerAction || pickerAction.mode !== 'move') return undefined;
    return pickerAction.items.filter((i) => i.type === 'folder').map((i) => i.id);
  }, [pickerAction]);

  const pickerTitle = useMemo(() => {
    if (!pickerAction) return '';
    if (pickerAction.mode === 'move') {
      return pickerAction.items.length === 1
        ? t('files.pickerMoveTitleOne', { name: pickerAction.items[0].name })
        : t('files.pickerMoveTitleMany', { count: pickerAction.items.length });
    }
    return pickerAction.items.length === 1
      ? t('files.pickerCopyTitleOne', { name: pickerAction.items[0].name })
      : t('files.pickerCopyTitleMany', { count: pickerAction.items.length });
  }, [pickerAction, t]);

  const isEmpty = displayedFolders.length === 0 && displayedFiles.length === 0;
  const hasActiveSelection = selectedKeys.size > 0;

  return (
    <div
      className="flex flex-col gap-4"
      onDragEnter={handleDragEnter}
      onDragOver={handleDragOver}
      onDragLeave={handleDragLeave}
      onDrop={handleDropFiles}
    >
      <input
        ref={fileInputRef}
        type="file"
        multiple
        className="hidden"
        onChange={handleFileInputChange}
        aria-label={t('files.selectFilesAria')}
      />
      <input
        ref={folderInputRef}
        type="file"
        multiple
        className="hidden"
        onChange={handleFolderInputChange}
        aria-label={t('files.selectFolderAria')}
      />

      {storageStatsError && (
        <div
          role="alert"
          data-testid="files-storage-stats-error"
          className="px-3.5 py-2.5 flex items-center justify-between gap-3 text-xs font-medium"
          style={{
            backgroundColor: 'var(--status-danger-bg)',
            color: 'var(--status-danger-fg)',
            borderRadius: 'var(--radius-card)',
          }}
        >
          <div className="flex items-center gap-2 min-w-0">
            <AlertTriangle className="h-4 w-4 shrink-0" strokeWidth={1.75} />
            <span>{storageStatsError}</span>
          </div>
          <Button size="sm" variant="secondary" onClick={() => void loadStorageStats()}>
            {t('common.retry')}
          </Button>
        </div>
      )}

      <FilesToolbar
        currentFolderId={currentFolderId}
        breadcrumbs={data.breadcrumbs}
        storageStats={storageStats}
        filter={filter}
        onFilterChange={setFilter}
        sort={sort}
        onSortChange={setSort}
        typeFilter={typeFilter}
        onTypeFilterChange={setTypeFilter}
        availableFileTypes={availableFileTypes}
        filtersOpen={filtersOpen}
        onToggleFilters={() => setFiltersOpen((v) => !v)}
        dateField={dateField}
        onDateFieldChange={setDateField}
        dateFrom={dateFrom}
        onDateFromChange={setDateFrom}
        dateTo={dateTo}
        onDateToChange={setDateTo}
        hasActiveFilters={hasActiveFilters}
        onClearFilters={() => {
          setDateFrom('');
          setDateTo('');
          setDateField('updated_at');
          setTypeFilter('all');
          setSort('name_asc');
          setFilter('');
        }}
        viewMode={viewMode}
        onViewModeChange={setViewMode}
        onNavigateRoot={() => navigate('/files')}
        onNavigateFolder={(id) => navigate(`/files/folder/${id}`)}
        onTriggerFileUpload={() => fileInputRef.current?.click()}
        onTriggerFolderUpload={() => folderInputRef.current?.click()}
        onOpenNewFolder={() => setNewFolderOpen(true)}
        onOpenNewText={() => setNewTextOpen(true)}
      />

      {/* Drag & Drop External Files Overlay (fixed out-of-flow: zero layout shift) */}
      {dragOver && !anyModalOpen && (
        <div
          data-testid="files-drop-overlay"
          className="fixed inset-0 z-40 pointer-events-none flex items-center justify-center p-6"
          style={{ backgroundColor: 'rgba(15, 18, 28, 0.18)', backdropFilter: 'blur(2px)' }}
        >
          <div
            className="px-8 py-6 text-center flex flex-col items-center gap-2 max-w-md"
            style={{
              backgroundColor: 'var(--bg-elevated)',
              color: 'var(--text-primary)',
              border: '2px dashed var(--accent-border)',
              borderRadius: 'var(--radius-card)',
              boxShadow: 'var(--shadow-md)',
            }}
          >
            <Upload className="h-7 w-7" style={{ color: 'var(--accent-solid)' }} strokeWidth={1.75} />
            <p className="m-0 text-sm font-semibold" style={{ color: 'var(--text-primary)' }}>
              {t('files.dropTitle')}
            </p>
            <p className="m-0 text-xs" style={{ color: 'var(--text-secondary)' }}>
              {t('files.dropSubtitle')}
            </p>
          </div>
        </div>
      )}

      {/* Main Workspace Area (never compressed when FileInfoPanel opens) */}
      <div
        ref={workspaceRef}
        data-testid="files-workspace"
        onContextMenu={handleWorkspaceContextMenu}
        className="w-full min-w-0 relative select-none min-h-[380px] pb-20"
      >
        {/* Rubber-band marquee rectangle */}
        {marqueeRect && (
          <div
            data-testid="selection-marquee"
            className="pointer-events-none absolute z-30 rounded-md"
            style={{
              left: `${marqueeRect.left}px`,
              top: `${marqueeRect.top}px`,
              width: `${marqueeRect.width}px`,
              height: `${marqueeRect.height}px`,
              backgroundColor: 'var(--accent-surface)',
              opacity: 0.45,
              border: '1.5px solid var(--accent-border)',
            }}
          />
        )}

        {loading ? (
          <div className="py-16 flex justify-center">
            <Spinner size="lg" />
          </div>
        ) : isEmpty ? (
          <EmptyState
            icon={<FolderIcon className="h-6 w-6" strokeWidth={1.75} />}
            title={filter ? t('files.emptyFilteredTitle') : t('files.emptyFolderTitle')}
            description={
              filter
                ? t('files.emptyFilteredDesc')
                : t('files.emptyFolderDesc')
            }
          />
        ) : viewMode === 'list' ? (
          /* Clean List View: icon + filename only; empty right area stays free for marquee/deselect */
          <div
            className="overflow-x-auto"
            style={{
              backgroundColor: 'var(--bg-surface)',
              border: '1px solid var(--border-subtle)',
              borderRadius: 'var(--radius-card)',
            }}
          >
            <table className="w-full text-left border-collapse">
              <thead>
                <tr
                  className="text-xs font-medium"
                  style={{
                    color: 'var(--text-muted)',
                    borderBottom: '1px solid var(--border-subtle)',
                  }}
                >
                  <th className="py-2.5 px-4">{t('files.colName')}</th>
                </tr>
              </thead>
              <tbody>
                {orderedItems.map((item) => {
                  const isFolder = item.type === 'folder';
                  return (
                    <ListRowItem
                      key={item.key}
                      item={item}
                      isSelected={selectedKeys.has(item.key)}
                      isCut={cutKeySet.has(item.key)}
                      isDropTarget={isFolder && dropTargetFolderId === item.id}
                      hasActiveSelection={hasActiveSelection}
                      draggable={!anyModalOpen}
                      onClick={(e) => handleItemClick(e, item)}
                      onDoubleClick={(e) => {
                        e.stopPropagation();
                        handleOpenItem(item);
                      }}
                      onContextMenu={(e) => handleItemContextMenu(e, item)}
                      onOpen={() => handleOpenItem(item)}
                      onLongPress={(x, y) => handleItemLongPress(item, x, y)}
                      onDragStart={(e) => handleItemDragStart(e, item)}
                      onDragEnd={clearInternalDrag}
                      onDragOver={isFolder ? (e) => handleFolderDragOver(e, item.id) : undefined}
                      onDragLeave={isFolder ? (e) => handleFolderDragLeave(e, item.id) : undefined}
                      onDrop={isFolder ? (e) => handleFolderDrop(e, item.folder) : undefined}
                    />
                  );
                })}
              </tbody>
            </table>
          </div>
        ) : (
          /* Grid View: Compact horizontal Folders + Strictly Square File Cards */
          <div className="flex flex-col gap-6">
            {displayedFolders.length > 0 && (
              <section className="flex flex-col gap-2.5" aria-label={t('files.foldersSection')}>
                <h2
                  className="text-xs font-semibold uppercase tracking-wider m-0 px-0.5"
                  style={{ color: 'var(--text-muted)' }}
                >
                  {t('files.foldersSection')}
                </h2>
                <div className="grid grid-cols-1 sm:grid-cols-2 md:grid-cols-3 xl:grid-cols-4 gap-3">
                  {displayedFolders.map((folder) => {
                    const key = itemKey('folder', folder.id);
                    const item: SelectableItem = { key, type: 'folder', id: folder.id, name: folder.name, folder };
                    return (
                      <FolderCard
                        key={key}
                        folder={folder}
                        itemKey={key}
                        isSelected={selectedKeys.has(key)}
                        isCut={cutKeySet.has(key)}
                        isDropTarget={dropTargetFolderId === folder.id}
                        hasActiveSelection={hasActiveSelection}
                        draggable={!anyModalOpen}
                        onClick={(e) => handleItemClick(e, item)}
                        onDoubleClick={(e) => {
                          e.stopPropagation();
                          handleOpenItem(item);
                        }}
                        onContextMenu={(e) => handleItemContextMenu(e, item)}
                        onOpen={() => handleOpenItem(item)}
                        onLongPress={(x, y) => handleItemLongPress(item, x, y)}
                        onDragStart={(e) => handleItemDragStart(e, item)}
                        onDragEnd={clearInternalDrag}
                        onDragOver={(e) => handleFolderDragOver(e, folder.id)}
                        onDragLeave={(e) => handleFolderDragLeave(e, folder.id)}
                        onDrop={(e) => handleFolderDrop(e, folder)}
                      />
                    );
                  })}
                </div>
              </section>
            )}

            {displayedFiles.length > 0 && (
              <section className="flex flex-col gap-2.5" aria-label={t('files.filesSection')}>
                <h2
                  className="text-xs font-semibold uppercase tracking-wider m-0 px-0.5"
                  style={{ color: 'var(--text-muted)' }}
                >
                  {t('files.filesSection')}
                </h2>
                <div className="grid grid-cols-2 sm:grid-cols-3 md:grid-cols-4 xl:grid-cols-5 gap-3.5">
                  {displayedFiles.map((file) => {
                    const key = itemKey('file', file.id);
                    const item: SelectableItem = { key, type: 'file', id: file.id, name: file.name, file };
                    return (
                      <FileCard
                        key={key}
                        file={file}
                        itemKey={key}
                        isSelected={selectedKeys.has(key)}
                        isCut={cutKeySet.has(key)}
                        hasActiveSelection={hasActiveSelection}
                        draggable={!anyModalOpen}
                        onClick={(e) => handleItemClick(e, item)}
                        onDoubleClick={(e) => {
                          e.stopPropagation();
                          handleOpenItem(item);
                        }}
                        onContextMenu={(e) => handleItemContextMenu(e, item)}
                        onOpen={() => handleOpenItem(item)}
                        onLongPress={(x, y) => handleItemLongPress(item, x, y)}
                        onDragStart={(e) => handleItemDragStart(e, item)}
                        onDragEnd={clearInternalDrag}
                      />
                    );
                  })}
                </div>
              </section>
            )}
          </div>
        )}
      </div>

      {/* Floating Desktop / Overlay Mobile Info Panel (decoupled from grid flow) */}
      <FileInfoPanel
        open={infoPanelOpen}
        onClose={() => setInfoPanelOpen(false)}
        selectedFolders={selectedFolders}
        selectedFiles={selectedFiles}
        currentFolder={data.folder}
        locationPath={locationPath}
        totalFoldersInView={data.folders.length}
        totalFilesInView={data.files.length}
        totalBytesInView={totalBytesInView}
        datePrefs={datePrefs}
      />

      {/* Floating Contextual Selection & Clipboard Action Bar */}
      <SelectionActionBar
        selectedItems={selectedItems}
        clipboardMode={clipboard?.mode ?? null}
        clipboardCount={clipboard?.items.length ?? 0}
        canShare={Boolean(onShareTarget)}
        onOpenSingle={handleOpenItem}
        onShowInfo={() => setInfoPanelOpen(true)}
        onDownloadSingle={(item) => handleDownloadFile(item.file)}
        onShareSingle={(item) => onShareTarget?.({ type: item.type, id: item.id, name: item.name })}
        onRenameSingle={(item) => {
          setRenameTarget({ type: item.type, id: item.id, name: item.name });
          setRenameValue(item.name);
        }}
        onMoveSelected={() => setPickerAction({ mode: 'move', items: toClipboardRefs(selectedItems) })}
        onCopySelected={() => setPickerAction({ mode: 'copy', items: toClipboardRefs(selectedItems) })}
        onDeleteSelected={requestDeleteSelection}
        onClearSelection={clearSelection}
        onPasteClipboard={() => void handlePasteClipboard()}
        onClearClipboard={clearClipboard}
      />

      {/* Right-Click / Long-Press Context Menu */}
      {contextMenu && contextMenuEntries.length > 0 && (
        <ContextMenu
          x={contextMenu.x}
          y={contextMenu.y}
          items={contextMenuEntries}
          onClose={closeContextMenu}
        />
      )}

      {/* New Folder Modal */}
      <Modal open={newFolderOpen} onClose={() => setNewFolderOpen(false)} title={t('files.modalNewFolderTitle')}>
        <form onSubmit={(e) => void handleCreateFolder(e)} className="flex flex-col gap-4">
          <Input
            label={t('files.folderNameLabel')}
            placeholder={t('files.folderNamePlaceholder')}
            value={newFolderName}
            onChange={(e) => setNewFolderName(e.target.value)}
            autoFocus
            required
          />
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setNewFolderOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" loading={creating}>
              {t('files.createFolderBtn')}
            </Button>
          </div>
        </form>
      </Modal>

      {/* New Plain-Text File Modal */}
      <Modal
        open={newTextOpen}
        onClose={() => setNewTextOpen(false)}
        title={t('files.modalNewTextTitle')}
        description={t('files.modalNewTextDesc')}
      >
        <form onSubmit={(e) => void handleCreateTextFile(e)} className="flex flex-col gap-4">
          <Input
            label={t('files.fileNameLabel')}
            placeholder={t('files.fileNamePlaceholder')}
            value={newTextName}
            onChange={(e) => setNewTextName(e.target.value)}
            autoFocus
            required
          />
          <div className="flex flex-col gap-1.5">
            <label htmlFor="new-text-content" className="text-xs font-medium" style={{ color: 'var(--text-secondary)' }}>
              {t('files.initialContentLabel')}
            </label>
            <textarea
              id="new-text-content"
              rows={5}
              value={newTextContent}
              onChange={(e) => setNewTextContent(e.target.value)}
              style={{
                backgroundColor: 'var(--bg-canvas)',
                color: 'var(--text-primary)',
                border: '1px solid var(--border-subtle)',
                borderRadius: 'var(--radius-control)',
              }}
              className="w-full p-3 text-sm font-mono outline-none"
            />
          </div>
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setNewTextOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" loading={creating}>
              {t('files.createAndOpenEditor')}
            </Button>
          </div>
        </form>
      </Modal>

      {/* Rename Modal */}
      <Modal open={Boolean(renameTarget)} onClose={() => setRenameTarget(null)} title={t('files.modalRenameTitle')}>
        <form onSubmit={(e) => void handleRenameSubmit(e)} className="flex flex-col gap-4">
          <Input
            label={t('files.newNameLabel')}
            value={renameValue}
            onChange={(e) => setRenameValue(e.target.value)}
            autoFocus
            required
          />
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setRenameTarget(null)}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" loading={creating}>
              {t('common.save')}
            </Button>
          </div>
        </form>
      </Modal>

      {/* Delete Confirmation Modal */}
      <Modal
        open={Boolean(confirmDeleteTargets)}
        onClose={() => setConfirmDeleteTargets(null)}
        title={
          confirmDeleteTargets && confirmDeleteTargets.length === 1
            ? t('files.modalDeleteTitleOne')
            : t('files.modalDeleteTitleMany', { count: confirmDeleteTargets?.length ?? 0 })
        }
      >
        <div className="flex flex-col gap-4">
          <div
            className="p-3.5 flex items-start gap-3 text-sm"
            style={{
              backgroundColor: 'var(--status-danger-bg)',
              color: 'var(--status-danger-fg)',
              borderRadius: 'var(--radius-control)',
            }}
          >
            <AlertTriangle className="h-5 w-5 shrink-0 mt-0.5" strokeWidth={1.75} />
            <div className="flex flex-col gap-1 min-w-0">
              {confirmDeleteTargets && confirmDeleteTargets.length === 1 ? (
                <p className="m-0 font-medium break-all">
                  {t('files.modalDeleteBodyOne', { name: confirmDeleteTargets[0].name })}
                </p>
              ) : (
                <>
                  <p className="m-0 font-medium">
                    {t('files.modalDeleteBodyMany', { count: confirmDeleteTargets?.length ?? 0 })}
                  </p>
                  <ul className="m-0 pl-4 text-xs">
                    {confirmDeleteTargets?.slice(0, 5).map((tItem) => (
                      <li key={itemKey(tItem.type, tItem.id)} className="truncate">
                        {tItem.name}
                      </li>
                    ))}
                    {confirmDeleteTargets && confirmDeleteTargets.length > 5 && (
                      <li>{t('files.modalDeleteMore', { count: confirmDeleteTargets.length - 5 })}</li>
                    )}
                  </ul>
                </>
              )}
              <span className="text-xs opacity-90">
                {t('files.modalDeleteRestoreHint')}
              </span>
            </div>
          </div>

          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setConfirmDeleteTargets(null)}>
              {t('common.cancel')}
            </Button>
            <Button variant="danger" loading={deleting} onClick={() => void handleConfirmDelete()}>
              {t('files.moveToTrashBtn')}
            </Button>
          </div>
        </div>
      </Modal>

      {/* Folder Picker for Move / Copy */}
      <FolderPickerModal
        open={Boolean(pickerAction)}
        onClose={() => setPickerAction(null)}
        title={pickerTitle}
        confirmLabel={pickerAction?.mode === 'move' ? t('files.pickerMoveHere') : t('files.pickerCopyHere')}
        disabledFolderIds={disabledMoveFolderIds}
        onConfirm={handlePickerConfirm}
        onFolderCreated={(created) => {
          if ((created.parent_id ?? null) === currentFolderId) {
            void loadContents({ silent: true });
          }
        }}
      />

      {/* Binary Read-Only Preview Modal */}
      <BinaryPreviewModal file={previewFile} onClose={() => setPreviewFile(null)} />
    </div>
  );
}
