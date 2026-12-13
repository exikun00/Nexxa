import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { Folder as FolderIcon, FolderPlus, Home } from 'lucide-react';
import { apiClient, ApiError } from '../../api/apiClient';
import { Modal } from '../../components/ui/Modal';
import { Button } from '../../components/ui/Button';
import { Input } from '../../components/ui/Input';
import { Spinner } from '../../components/ui/Badge';
import { useFileHistory } from '../../hooks/useFileHistory';
import { useI18n } from '../../i18n';
import type { Folder } from '../../types/api';

interface FolderPickerModalProps {
  open: boolean;
  onClose: () => void;
  title: string;
  confirmLabel: string;
  /** Optional folder ID (and its descendants) to disable so cycles cannot be selected. */
  disabledFolderId?: string | null;
  /** Optional list of folder IDs (and their descendants) to disable when moving multiple folders. */
  disabledFolderIds?: string[];
  onConfirm: (targetFolderId: string | null) => Promise<void>;
  onFolderCreated?: (folder: Folder) => void;
}

interface TreeRow {
  id: string;
  name: string;
  depth: number;
  disabled: boolean;
}

export function FolderPickerModal({
  open,
  onClose,
  title,
  confirmLabel,
  disabledFolderId = null,
  disabledFolderIds,
  onConfirm,
  onFolderCreated,
}: FolderPickerModalProps) {
  const { record: recordHistory } = useFileHistory();
  const { t } = useI18n();
  const [folders, setFolders] = useState<Folder[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  // Inline new folder creation inside the picker
  const [creatingFolderOpen, setCreatingFolderOpen] = useState(false);
  const [newFolderName, setNewFolderName] = useState('');
  const [creatingFolder, setCreatingFolder] = useState(false);
  const [createError, setCreateError] = useState<string | null>(null);

  const loadTree = useCallback(async () => {
    setLoadError(null);
    const res = await apiClient.get<{ items: Folder[] }>('/folders/tree');
    setFolders(res.items ?? []);
  }, []);

  useEffect(() => {
    if (!open) return;
    setSelectedId(null);
    setCreatingFolderOpen(false);
    setNewFolderName('');
    setCreateError(null);
    setLoadError(null);
    let active = true;
    setLoading(true);
    apiClient
      .get<{ items: Folder[] }>('/folders/tree')
      .then((res) => {
        if (active) setFolders(res.items ?? []);
      })
      .catch((err) => {
        if (!active) return;
        setLoadError(err instanceof ApiError ? err.message : t('files.pickerLoadError'));
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [open, t]);

  const disabledSet = useMemo(() => {
    const set = new Set<string>();
    if (disabledFolderId) set.add(disabledFolderId);
    if (disabledFolderIds) {
      for (const id of disabledFolderIds) {
        if (id) set.add(id);
      }
    }
    return set;
  }, [disabledFolderId, disabledFolderIds]);

  const rows = useMemo<TreeRow[]>(() => {
    const byParent = new Map<string | null, Folder[]>();
    for (const f of folders) {
      const key = f.parent_id ?? null;
      const list = byParent.get(key) ?? [];
      list.push(f);
      byParent.set(key, list);
    }

    const out: TreeRow[] = [];
    const visit = (parentId: string | null, depth: number, inheritedDisabled: boolean) => {
      const children = byParent.get(parentId) ?? [];
      for (const child of children) {
        const isDisabled = inheritedDisabled || disabledSet.has(child.id);
        out.push({ id: child.id, name: child.name, depth, disabled: isDisabled });
        visit(child.id, depth + 1, isDisabled);
      }
    };
    visit(null, 0, false);
    return out;
  }, [folders, disabledSet]);

  const selectedFolderName = useMemo(() => {
    if (selectedId === null) return t('files.mySpaceRoot');
    return folders.find((f) => f.id === selectedId)?.name ?? t('files.pickerSelectedFolder');
  }, [folders, selectedId, t]);

  const handleCreateInlineFolder = async (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = newFolderName.trim();
    if (!trimmed) {
      setCreateError(t('files.pickerFolderNameRequired'));
      return;
    }
    setCreatingFolder(true);
    setCreateError(null);
    try {
      const created = await apiClient.post<Folder>('/folders', {
        name: trimmed,
        parent_id: selectedId,
      });
      if (created?.id) {
        recordHistory({
          type: 'create_folder',
          id: created.id,
          name: created.name,
          parentFolderId: created.parent_id ?? selectedId ?? null,
        });
      }
      await loadTree();
      setSelectedId(created.id);
      setNewFolderName('');
      setCreatingFolderOpen(false);
      onFolderCreated?.(created);
    } catch (err) {
      setCreateError(err instanceof ApiError ? err.message : t('files.folderCreateError'));
    } finally {
      setCreatingFolder(false);
    }
  };

  const handleConfirm = async () => {
    setSubmitting(true);
    try {
      await onConfirm(selectedId);
      onClose();
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Modal open={open} onClose={onClose} title={title} description={t('files.pickerDesc')}>
      {loading ? (
        <div className="py-8 flex justify-center">
          <Spinner />
        </div>
      ) : loadError ? (
        <div className="py-6 flex flex-col items-center gap-3 text-center">
          <p role="alert" className="text-sm m-0" style={{ color: 'var(--status-danger-fg)' }}>
            {loadError}
          </p>
          <Button
            size="sm"
            variant="secondary"
            onClick={() => {
              setLoading(true);
              void loadTree()
                .catch((err) => {
                  setLoadError(err instanceof ApiError ? err.message : t('files.pickerLoadError'));
                })
                .finally(() => setLoading(false));
            }}
          >
            {t('common.retry')}
          </Button>
        </div>
      ) : (
        <div className="flex flex-col gap-3">
          <div
            className="max-h-64 overflow-y-auto p-1.5 flex flex-col gap-1"
            style={{
              backgroundColor: 'var(--bg-canvas)',
              border: '1px solid var(--border-subtle)',
              borderRadius: 'var(--radius-control)',
            }}
          >
            <button
              type="button"
              onClick={() => setSelectedId(null)}
              style={{
                backgroundColor: selectedId === null ? 'var(--accent-surface)' : 'transparent',
                color: selectedId === null ? 'var(--accent-on-surface)' : 'var(--text-primary)',
                borderRadius: '8px',
              }}
              className="w-full px-3 py-2 flex items-center gap-2 text-sm font-medium text-left cursor-pointer border-0"
            >
              <Home className="h-4 w-4 shrink-0" strokeWidth={1.75} />
              <span>{t('files.mySpaceRoot')}</span>
            </button>

            {rows.map((row) => {
              const active = selectedId === row.id;
              return (
                <button
                  key={row.id}
                  type="button"
                  disabled={row.disabled}
                  onClick={() => setSelectedId(row.id)}
                  style={{
                    paddingLeft: `${16 + row.depth * 18}px`,
                    backgroundColor: active ? 'var(--accent-surface)' : 'transparent',
                    color: active ? 'var(--accent-on-surface)' : 'var(--text-primary)',
                    borderRadius: '8px',
                  }}
                  className="w-full pr-3 py-2 flex items-center gap-2 text-sm text-left cursor-pointer border-0 disabled:opacity-40 disabled:cursor-not-allowed"
                >
                  <FolderIcon className="h-4 w-4 shrink-0" strokeWidth={1.75} />
                  <span className="truncate">{row.name}</span>
                </button>
              );
            })}
          </div>

          {creatingFolderOpen ? (
            <form
              onSubmit={(e) => void handleCreateInlineFolder(e)}
              className="p-3 flex flex-col gap-2.5"
              style={{
                backgroundColor: 'var(--bg-canvas)',
                border: '1px solid var(--border-subtle)',
                borderRadius: 'var(--radius-control)',
              }}
            >
              <p className="text-xs m-0" style={{ color: 'var(--text-secondary)' }}>
                {t('files.pickerNewFolderIn', { name: selectedFolderName })}
              </p>
              <div className="flex items-start gap-2">
                <div className="flex-1">
                  <Input
                    aria-label={t('files.pickerNewFolderAria')}
                    placeholder={t('files.pickerNewFolderPlaceholder')}
                    value={newFolderName}
                    onChange={(e) => {
                      setNewFolderName(e.target.value);
                      setCreateError(null);
                    }}
                    autoFocus
                    required
                  />
                </div>
                <Button type="submit" size="sm" loading={creatingFolder}>
                  {t('common.create')}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  onClick={() => {
                    setCreatingFolderOpen(false);
                    setNewFolderName('');
                    setCreateError(null);
                  }}
                >
                  {t('common.cancel')}
                </Button>
              </div>
              {createError && (
                <p role="alert" className="text-xs m-0" style={{ color: 'var(--status-danger-fg)' }}>
                  {createError}
                </p>
              )}
            </form>
          ) : (
            <div className="flex items-center justify-between gap-2 pt-1">
              <Button
                type="button"
                variant="secondary"
                size="sm"
                onClick={() => {
                  setCreatingFolderOpen(true);
                  setCreateError(null);
                }}
              >
                <FolderPlus className="h-4 w-4" strokeWidth={1.75} />
                {t('files.newFolder')}
              </Button>
            </div>
          )}

          <div className="flex justify-end gap-2 pt-2" style={{ borderTop: '1px solid var(--border-subtle)' }}>
            <Button variant="secondary" onClick={onClose}>
              {t('common.cancel')}
            </Button>
            <Button loading={submitting} onClick={() => void handleConfirm()}>
              {confirmLabel}
            </Button>
          </div>
        </div>
      )}
    </Modal>
  );
}
