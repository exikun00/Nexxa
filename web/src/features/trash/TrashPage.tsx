import { useCallback, useEffect, useState } from 'react';
import { Trash2, RotateCcw, Folder, FileText, Eye, AlertTriangle } from 'lucide-react';
import { apiClient, ApiError } from '../../api/apiClient';
import { usePreferences } from '../../hooks/useAuth';
import { useOptionalRealtime } from '../../hooks/useRealtime';
import { useI18n } from '../../i18n';
import { useToast } from '../../components/ui/Toast';
import { Button } from '../../components/ui/Button';
import { Modal } from '../../components/ui/Modal';
import { Badge, EmptyState, Spinner } from '../../components/ui/Badge';
import { FileTypeIcon } from '../../components/icons/FileTypeIcon';
import { getNativePreviewKind } from '../../components/icons/fileTypeCatalog';
import { BinaryPreviewModal, type PreviewFileTarget } from '../preview/BinaryPreviewModal';
import { daysUntil, formatBytes } from '../files/filesApi';
import { formatDateTime } from '../../utils/formatDate';
import type { TrashItem } from '../../types/api';

function canPreviewTrashItem(item: TrashItem): boolean {
  if (item.item_type !== 'file') return false;
  const nativeKind = getNativePreviewKind(item.name, item.mime_type, item.is_plain_text);
  if (nativeKind === null) return false;
  if (nativeKind === 'text') {
    return item.is_plain_text === true || item.is_previewable === true;
  }
  if (nativeKind === 'zip') {
    return true;
  }
  return item.is_previewable !== false;
}

export function TrashPage() {
  const { notify } = useToast();
  const prefs = usePreferences();
  const realtime = useOptionalRealtime();
  const { t } = useI18n();

  const [items, setItems] = useState<TrashItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [confirmEmptyOpen, setConfirmEmptyOpen] = useState(false);
  const [confirmPurgeItem, setConfirmPurgeItem] = useState<TrashItem | null>(null);
  const [previewItem, setPreviewItem] = useState<TrashItem | null>(null);
  const [busy, setBusy] = useState(false);
  const [restoringAll, setRestoringAll] = useState(false);

  const loadTrash = useCallback(
    async (silent = false) => {
      if (!silent) setLoading(true);
      try {
        const data = await apiClient.get<{ items: TrashItem[] }>('/trash');
        setItems(data.items ?? []);
      } catch (err) {
        if (!silent) {
          notify(err instanceof ApiError ? err.message : t('trash.loadError'), 'danger');
        }
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [notify, t]
  );

  useEffect(() => {
    void loadTrash(false);
  }, [loadTrash]);

  useEffect(() => {
    if (!realtime) return;
    return realtime.subscribe(
      [
        'file.deleted',
        'file.restored',
        'file.purged',
        'folder.deleted',
        'folder.restored',
        'folder.purged',
        'note.deleted',
        'note.restored',
        'note.purged',
        'resync_required',
      ],
      () => {
        void loadTrash(true);
      }
    );
  }, [realtime, loadTrash]);

  const handleRestore = async (item: TrashItem) => {
    try {
      await apiClient.post('/trash/restore', {
        item_type: item.item_type,
        item_id: item.item_id,
      });
      setItems((prev) => prev.filter((i) => !(i.item_id === item.item_id && i.item_type === item.item_type)));
      notify(t('trash.restoredToast', { name: item.name }), 'success');
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('trash.restoreError'), 'danger');
    }
  };

  const handlePurgeOne = async () => {
    if (!confirmPurgeItem) return;
    setBusy(true);
    try {
      await apiClient.delete(`/trash/${confirmPurgeItem.item_type}/${confirmPurgeItem.item_id}`);
      setItems((prev) =>
        prev.filter((i) => !(i.item_id === confirmPurgeItem.item_id && i.item_type === confirmPurgeItem.item_type))
      );
      setConfirmPurgeItem(null);
      notify(t('trash.purgedToast'), 'info');
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('trash.purgeError'), 'danger');
    } finally {
      setBusy(false);
    }
  };

  const handleEmptyTrash = async () => {
    setBusy(true);
    try {
      await apiClient.delete('/trash');
      setItems([]);
      setConfirmEmptyOpen(false);
      notify(t('trash.emptiedToast'), 'info');
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('trash.emptyError'), 'danger');
    } finally {
      setBusy(false);
    }
  };

  const handleRestoreAll = async () => {
    if (items.length === 0 || restoringAll || busy) return;
    setRestoringAll(true);
    try {
      await apiClient.post('/trash/restore-all');
      setItems([]);
      setPreviewItem(null);
      notify(t('trash.restoreAllSuccess'), 'success');
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('trash.restoreAllError'), 'danger');
    } finally {
      setRestoringAll(false);
    }
  };

  const renderIcon = (item: TrashItem) => {
    if (item.item_type === 'folder') {
      return <Folder className="h-4 w-4 shrink-0" style={{ color: 'var(--accent-solid)' }} strokeWidth={1.75} />;
    }
    if (item.item_type === 'note') {
      return <FileText className="h-4 w-4 shrink-0" style={{ color: 'var(--accent-solid)' }} strokeWidth={1.75} />;
    }
    return <FileTypeIcon filename={item.name} mimeType={item.mime_type} size="sm" />;
  };

  const typeLabel: Record<TrashItem['item_type'], string> = {
    folder: t('trash.typeFolder'),
    file: t('trash.typeFile'),
    note: t('trash.typeNote'),
  };

  const previewTarget: PreviewFileTarget | null = previewItem
    ? {
        id: previewItem.item_id,
        name: previewItem.name,
        mime_type: previewItem.mime_type || '',
        size_bytes: previewItem.size_bytes ?? 0,
        is_plain_text: previewItem.is_plain_text,
      }
    : null;

  return (
    <div className="flex flex-col gap-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold m-0 tracking-[-0.02em]">{t('trash.title')}</h1>
          <p className="text-sm mt-1 mb-0" style={{ color: 'var(--text-secondary)' }}>
            {prefs.trash_retention_days === 1
              ? t('trash.retentionNoticeSingular', { days: prefs.trash_retention_days })
              : t('trash.retentionNoticePlural', { days: prefs.trash_retention_days })}
          </p>
        </div>

        {items.length > 0 && (
          <div className="flex items-center gap-2 flex-wrap">
            <Button
              variant="secondary"
              size="sm"
              loading={restoringAll}
              disabled={busy || items.length === 0}
              onClick={() => void handleRestoreAll()}
            >
              <RotateCcw className="h-4 w-4" strokeWidth={1.75} />
              {t('trash.restoreAll')}
            </Button>
            <Button
              variant="danger-ghost"
              size="sm"
              disabled={busy || restoringAll}
              onClick={() => setConfirmEmptyOpen(true)}
            >
              <Trash2 className="h-4 w-4" strokeWidth={1.75} />
              {t('trash.emptyTrash')}
            </Button>
          </div>
        )}
      </div>

      {loading ? (
        <div className="py-16 flex justify-center">
          <Spinner size="lg" />
        </div>
      ) : items.length === 0 ? (
        <EmptyState
          icon={<Trash2 className="h-6 w-6" strokeWidth={1.75} />}
          title={t('trash.emptyStateTitle')}
          description={t('trash.emptyStateDesc', { days: prefs.trash_retention_days })}
        />
      ) : (
        <div
          className="overflow-x-auto"
          style={{
            backgroundColor: 'var(--bg-surface)',
            border: '1px solid var(--border-subtle)',
            borderRadius: 'var(--radius-card)',
          }}
        >
          <table className="w-full text-left border-collapse text-sm">
            <thead>
              <tr
                style={{ borderBottom: '1px solid var(--border-subtle)', color: 'var(--text-muted)' }}
                className="text-xs"
              >
                <th className="py-3 px-4 font-medium">{t('trash.colName')}</th>
                <th className="py-3 px-3 font-medium hidden sm:table-cell">{t('trash.colType')}</th>
                <th className="py-3 px-3 font-medium hidden md:table-cell">{t('trash.colSize')}</th>
                <th className="py-3 px-3 font-medium hidden lg:table-cell">{t('trash.colDeleted')}</th>
                <th className="py-3 px-3 font-medium">{t('trash.colPurge')}</th>
                <th className="py-3 px-4 font-medium text-right">{t('trash.colActions')}</th>
              </tr>
            </thead>
            <tbody>
              {items.map((item) => {
                const daysLeft = daysUntil(item.purge_at);
                return (
                  <tr key={`${item.item_type}:${item.item_id}`} style={{ borderBottom: '1px solid var(--border-subtle)' }}>
                    <td className="py-3 px-4">
                      <div className="flex items-center gap-2.5 font-medium">
                        {renderIcon(item)}
                        <span className="truncate max-w-xs">{item.name}</span>
                      </div>
                    </td>
                    <td className="py-3 px-3 text-xs hidden sm:table-cell">
                      <Badge tone="neutral">{typeLabel[item.item_type]}</Badge>
                    </td>
                    <td className="py-3 px-3 text-xs hidden md:table-cell" style={{ color: 'var(--text-secondary)' }}>
                      {formatBytes(item.size_bytes)}
                    </td>
                    <td className="py-3 px-3 text-xs hidden lg:table-cell" style={{ color: 'var(--text-muted)' }}>
                      {formatDateTime(item.deleted_at, prefs)}
                    </td>
                    <td className="py-3 px-3 text-xs">
                      <Badge tone="neutral">
                        {daysLeft === 1
                          ? t('trash.purgeInDay', { days: daysLeft })
                          : t('trash.purgeInDays', { days: daysLeft })}
                      </Badge>
                    </td>
                    <td className="py-3 px-4">
                      <div className="flex items-center justify-end gap-1.5">
                        {canPreviewTrashItem(item) && (
                          <Button
                            size="sm"
                            variant="ghost"
                            aria-label={t('trash.previewAria', { name: item.name })}
                            onClick={() => setPreviewItem(item)}
                          >
                            <Eye className="h-3.5 w-3.5" strokeWidth={1.75} />
                            <span className="hidden sm:inline">{t('trash.preview')}</span>
                          </Button>
                        )}
                        <Button
                          size="sm"
                          variant="secondary"
                          disabled={busy || restoringAll}
                          aria-label={t('trash.restoreAria', { name: item.name })}
                          onClick={() => void handleRestore(item)}
                        >
                          <RotateCcw className="h-3.5 w-3.5" strokeWidth={1.75} />
                          {t('trash.restore')}
                        </Button>
                        <Button
                          size="sm"
                          variant="danger-ghost"
                          disabled={busy || restoringAll}
                          aria-label={t('trash.purgeAria', { name: item.name })}
                          onClick={() => setConfirmPurgeItem(item)}
                        >
                          <Trash2 className="h-3.5 w-3.5" strokeWidth={1.75} />
                        </Button>
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}

      {/* Read-only preview modal for trashed files */}
      <BinaryPreviewModal
        file={previewTarget}
        onClose={() => setPreviewItem(null)}
        customPreviewPath={previewItem ? `/trash/files/${previewItem.item_id}/preview` : undefined}
        customContentPath={previewItem ? `/trash/files/${previewItem.item_id}/content` : undefined}
        hideDownload
      />

      {/* Confirm Purge Single Item Modal */}
      <Modal
        open={Boolean(confirmPurgeItem)}
        onClose={() => setConfirmPurgeItem(null)}
        title={t('trash.purgeModalTitle')}
        description={t('trash.purgeModalDesc')}
      >
        <div className="flex flex-col gap-4">
          <div className="flex items-center gap-2 text-sm" style={{ color: 'var(--status-danger-fg)' }}>
            <AlertTriangle className="h-4 w-4 shrink-0" />
            <span>{t('trash.purgeModalBody', { name: confirmPurgeItem?.name ?? '' })}</span>
          </div>
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setConfirmPurgeItem(null)}>
              {t('common.cancel')}
            </Button>
            <Button variant="danger" loading={busy} onClick={() => void handlePurgeOne()}>
              {t('trash.purgeConfirmBtn')}
            </Button>
          </div>
        </div>
      </Modal>

      {/* Confirm Empty Trash Modal */}
      <Modal
        open={confirmEmptyOpen}
        onClose={() => setConfirmEmptyOpen(false)}
        title={t('trash.emptyModalTitle')}
        description={t('trash.emptyModalDesc')}
      >
        <div className="flex flex-col gap-4">
          <div className="flex items-center gap-2 text-sm" style={{ color: 'var(--status-danger-fg)' }}>
            <AlertTriangle className="h-4 w-4 shrink-0" />
            <span>{t('trash.emptyModalBody', { count: items.length })}</span>
          </div>
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setConfirmEmptyOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button variant="danger" loading={busy} onClick={() => void handleEmptyTrash()}>
              {t('trash.emptyConfirmBtn')}
            </Button>
          </div>
        </div>
      </Modal>
    </div>
  );
}
