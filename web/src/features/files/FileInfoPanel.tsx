import React, { useEffect } from 'react';
import { X, Folder as FolderIcon, Layers, Info } from 'lucide-react';
import { Badge } from '../../components/ui/Badge';
import { FileTypeIcon } from '../../components/icons/FileTypeIcon';
import { getHumanFileTypeLabel } from '../../components/icons/fileTypeCatalog';
import { useI18n } from '../../i18n';
import {
  formatBytes,
  formatDateWithPrefs,
  getFileTypeLabel,
  type DateFormatPrefs,
  type ExtendedFileItem,
} from './filesApi';
import type { Folder } from '../../types/api';

interface FileInfoPanelProps {
  open: boolean;
  onClose: () => void;
  selectedFolders: Folder[];
  selectedFiles: ExtendedFileItem[];
  currentFolder: Folder | null;
  locationPath: string;
  totalFoldersInView: number;
  totalFilesInView: number;
  totalBytesInView: number;
  datePrefs?: DateFormatPrefs;
}

function DetailRow({ label, value }: { label: string; value: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5 py-2.5" style={{ borderBottom: '1px solid var(--border-subtle)' }}>
      <span className="text-[11px] font-medium uppercase tracking-wide" style={{ color: 'var(--text-muted)' }}>
        {label}
      </span>
      <span className="text-xs font-medium break-words select-text" style={{ color: 'var(--text-primary)' }}>
        {value}
      </span>
    </div>
  );
}

export function FileInfoPanel({
  open,
  onClose,
  selectedFolders,
  selectedFiles,
  currentFolder,
  locationPath,
  totalFoldersInView,
  totalFilesInView,
  totalBytesInView,
  datePrefs,
}: FileInfoPanelProps) {
  const { language, locale, t } = useI18n();

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown);
    return () => document.removeEventListener('keydown', onKeyDown);
  }, [open, onClose]);

  if (!open) return null;

  const totalSelected = selectedFolders.length + selectedFiles.length;
  const singleFile = totalSelected === 1 && selectedFiles.length === 1 ? selectedFiles[0] : null;
  const singleFolder = totalSelected === 1 && selectedFolders.length === 1 ? selectedFolders[0] : null;
  const selectedBytes = selectedFiles.reduce((sum, f) => sum + (f.size_bytes ?? 0), 0);

  const headerTitle = singleFile
    ? singleFile.name
    : singleFolder
      ? singleFolder.name
      : totalSelected > 1
        ? t('files.infoMultiSelectTitle', { count: totalSelected })
        : currentFolder?.name ?? t('files.mySpace');

  const humanFileType = singleFile
    ? getHumanFileTypeLabel(singleFile.name, singleFile.mime_type, singleFile.is_plain_text, language)
    : null;

  return (
    <>
      {/* Mobile / Tablet overlay backdrop */}
      <div
        data-testid="file-info-backdrop"
        data-selection-preserve="true"
        className="fixed inset-0 z-40 lg:hidden"
        style={{ backgroundColor: 'rgba(15, 18, 28, 0.45)' }}
        onClick={onClose}
        aria-hidden="true"
      />

      {/* Desktop: fixed floating right panel (zero grid reflow); Mobile: fixed bottom sheet overlay */}
      <aside
        data-testid="file-info-panel"
        data-selection-preserve="true"
        aria-label={t('files.infoPanelAria')}
        style={{
          backgroundColor: 'var(--bg-elevated)',
          border: '1px solid var(--border-strong)',
          boxShadow: 'var(--shadow-md)',
        }}
        className="fixed inset-x-0 bottom-0 max-h-[85vh] z-50 rounded-t-2xl lg:rounded-[var(--radius-card)] lg:inset-x-auto lg:right-4 lg:top-20 lg:bottom-4 lg:max-h-none lg:w-80 lg:z-30 flex flex-col overflow-hidden"
      >
        {/* Header */}
        <div
          className="px-4 py-3.5 flex items-center justify-between gap-2 shrink-0"
          style={{ borderBottom: '1px solid var(--border-subtle)' }}
        >
          <div className="flex items-center gap-2 min-w-0">
            <Info className="h-4 w-4 shrink-0" style={{ color: 'var(--accent-solid)' }} strokeWidth={1.75} />
            <h2 className="text-sm font-semibold m-0 truncate" title={headerTitle} style={{ color: 'var(--text-primary)' }}>
              {headerTitle}
            </h2>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label={t('files.infoCloseAria')}
            className="p-1.5 rounded-lg cursor-pointer border-0 bg-transparent hover:bg-[var(--bg-subtle)] shrink-0"
            style={{ color: 'var(--text-muted)' }}
          >
            <X className="h-4 w-4" strokeWidth={1.75} />
          </button>
        </div>

        {/* Scrollable Content */}
        <div className="flex-1 overflow-y-auto">
          {/* Hero Visual */}
          <div
            className="px-4 py-5 flex flex-col items-center justify-center gap-2.5 text-center"
            style={{ backgroundColor: 'var(--bg-canvas)', borderBottom: '1px solid var(--border-subtle)' }}
          >
            {singleFile ? (
              <>
                <div
                  className="h-16 w-16 rounded-2xl flex items-center justify-center"
                  style={{ backgroundColor: 'var(--bg-surface)', border: '1px solid var(--border-subtle)' }}
                >
                  <FileTypeIcon
                    filename={singleFile.name}
                    mimeType={singleFile.mime_type}
                    size="lg"
                    showBadge={false}
                  />
                </div>
                <Badge tone="accent">{getFileTypeLabel(singleFile, locale)}</Badge>
              </>
            ) : singleFolder ? (
              <>
                <div
                  className="h-16 w-16 rounded-2xl flex items-center justify-center"
                  style={{
                    backgroundColor: 'var(--accent-surface)',
                    color: 'var(--accent-on-surface)',
                    border: '1px solid var(--accent-border)',
                  }}
                >
                  <FolderIcon className="h-9 w-9" strokeWidth={1.6} />
                </div>
                <Badge tone="neutral">{t('files.infoFolderBadge')}</Badge>
              </>
            ) : totalSelected > 1 ? (
              <>
                <div
                  className="h-16 w-16 rounded-2xl flex items-center justify-center"
                  style={{
                    backgroundColor: 'var(--accent-surface)',
                    color: 'var(--accent-on-surface)',
                    border: '1px solid var(--accent-border)',
                  }}
                >
                  <Layers className="h-8 w-8" strokeWidth={1.6} />
                </div>
                <span className="text-xs font-medium" style={{ color: 'var(--text-secondary)' }}>
                  {t('files.infoMultiSelectBadge')}
                </span>
              </>
            ) : (
              <>
                <div
                  className="h-16 w-16 rounded-2xl flex items-center justify-center"
                  style={{
                    backgroundColor: 'var(--accent-surface)',
                    color: 'var(--accent-on-surface)',
                    border: '1px solid var(--accent-border)',
                  }}
                >
                  <FolderIcon className="h-9 w-9" strokeWidth={1.6} />
                </div>
                <span className="text-xs font-medium" style={{ color: 'var(--text-secondary)' }}>
                  {t('files.infoEmptyHint')}
                </span>
              </>
            )}
          </div>

          {/* Details Body */}
          <div className="px-4 py-2 flex flex-col">
            {singleFile && (
              <>
                <DetailRow label={t('files.infoType')} value={humanFileType} />
                <DetailRow label={t('files.infoSize')} value={formatBytes(singleFile.size_bytes)} />
                <DetailRow label={t('files.infoLocation')} value={locationPath} />
                <DetailRow label={t('files.infoUploadDate')} value={formatDateWithPrefs(singleFile.created_at, datePrefs)} />
                <DetailRow label={t('files.infoLastModified')} value={formatDateWithPrefs(singleFile.updated_at, datePrefs)} />

                {singleFile.sha256 && (
                  <details className="py-2.5 text-xs" style={{ color: 'var(--text-secondary)' }}>
                    <summary className="cursor-pointer font-medium select-none">
                      {t('files.infoTechnicalDetails')}
                    </summary>
                    <div className="mt-2 flex flex-col gap-2">
                      <div>
                        <span className="block text-[11px] uppercase" style={{ color: 'var(--text-muted)' }}>
                          MIME
                        </span>
                        <span className="font-mono break-all select-text" style={{ color: 'var(--text-primary)' }}>
                          {singleFile.mime_type || 'application/octet-stream'}
                        </span>
                      </div>
                      <div>
                        <span className="block text-[11px] uppercase" style={{ color: 'var(--text-muted)' }}>
                          SHA-256
                        </span>
                        <span
                          className="font-mono break-all select-text"
                          title={singleFile.sha256}
                          style={{ color: 'var(--text-primary)' }}
                        >
                          {singleFile.sha256}
                        </span>
                      </div>
                    </div>
                  </details>
                )}
              </>
            )}

            {singleFolder && (
              <>
                <DetailRow label={t('files.infoType')} value={t('files.infoFolderBadge')} />
                <DetailRow label={t('files.infoLocation')} value={locationPath} />
                <DetailRow label={t('files.infoCreatedDate')} value={formatDateWithPrefs(singleFolder.created_at, datePrefs)} />
                <DetailRow label={t('files.infoLastModified')} value={formatDateWithPrefs(singleFolder.updated_at, datePrefs)} />
              </>
            )}

            {totalSelected > 1 && (
              <>
                <DetailRow
                  label={t('files.infoSelectedItems')}
                  value={t('files.infoSelectedItemsCount', { count: totalSelected })}
                />
                <DetailRow
                  label={t('files.infoBreakdown')}
                  value={t('files.infoBreakdownValue', {
                    folders: selectedFolders.length,
                    files: selectedFiles.length,
                  })}
                />
                {selectedFiles.length > 0 && (
                  <DetailRow label={t('files.infoTotalSize')} value={formatBytes(selectedBytes)} />
                )}
                <DetailRow label={t('files.infoLocation')} value={locationPath} />
              </>
            )}

            {totalSelected === 0 && (
              <>
                <DetailRow label={t('files.infoCurrentLocation')} value={locationPath} />
                <DetailRow
                  label={t('files.infoContents')}
                  value={t('files.infoBreakdownValue', {
                    folders: totalFoldersInView,
                    files: totalFilesInView,
                  })}
                />
                <DetailRow label={t('files.infoTotalFolderSize')} value={formatBytes(totalBytesInView)} />
                {currentFolder && (
                  <>
                    <DetailRow
                      label={t('files.infoCreatedDate')}
                      value={formatDateWithPrefs(currentFolder.created_at, datePrefs)}
                    />
                    <DetailRow
                      label={t('files.infoLastModified')}
                      value={formatDateWithPrefs(currentFolder.updated_at, datePrefs)}
                    />
                  </>
                )}
              </>
            )}
          </div>
        </div>
      </aside>
    </>
  );
}
