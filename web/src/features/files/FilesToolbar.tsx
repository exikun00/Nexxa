import React, { useEffect, useRef, useState } from 'react';
import {
  Home,
  ChevronRight,
  Upload,
  FolderUp,
  FolderPlus,
  FilePlus2,
  ChevronDown,
  LayoutGrid,
  List as ListIcon,
  SlidersHorizontal,
  AlertTriangle,
} from 'lucide-react';
import { Button } from '../../components/ui/Button';
import { Input } from '../../components/ui/Input';
import { useI18n } from '../../i18n';
import type { BreadcrumbItem } from '../../types/api';
import type { FilesStorageStats } from './filesApi';

export type FilesSortOrder = 'name_asc' | 'name_desc' | 'updated_desc' | 'created_desc' | 'size_desc';

interface FilesToolbarProps {
  currentFolderId: string | null;
  breadcrumbs: BreadcrumbItem[];
  storageStats: FilesStorageStats | null;
  filter: string;
  onFilterChange: (value: string) => void;
  sort: FilesSortOrder;
  onSortChange: (value: FilesSortOrder) => void;
  typeFilter: string;
  onTypeFilterChange: (value: string) => void;
  availableFileTypes: string[];
  filtersOpen: boolean;
  onToggleFilters: () => void;
  dateField: 'updated_at' | 'created_at';
  onDateFieldChange: (value: 'updated_at' | 'created_at') => void;
  dateFrom: string;
  onDateFromChange: (value: string) => void;
  dateTo: string;
  onDateToChange: (value: string) => void;
  hasActiveFilters: boolean;
  onClearFilters: () => void;
  viewMode: 'list' | 'grid';
  onViewModeChange: (mode: 'list' | 'grid') => void;
  onNavigateRoot: () => void;
  onNavigateFolder: (folderId: string) => void;
  onTriggerFileUpload: () => void;
  onTriggerFolderUpload: () => void;
  onOpenNewFolder: () => void;
  onOpenNewText: () => void;
}

export function FilesToolbar({
  currentFolderId,
  breadcrumbs,
  storageStats,
  filter,
  onFilterChange,
  sort,
  onSortChange,
  typeFilter,
  onTypeFilterChange,
  availableFileTypes,
  filtersOpen,
  onToggleFilters,
  dateField,
  onDateFieldChange,
  dateFrom,
  onDateFromChange,
  dateTo,
  onDateToChange,
  hasActiveFilters,
  onClearFilters,
  viewMode,
  onViewModeChange,
  onNavigateRoot,
  onNavigateFolder,
  onTriggerFileUpload,
  onTriggerFolderUpload,
  onOpenNewFolder,
  onOpenNewText,
}: FilesToolbarProps) {
  const { t } = useI18n();
  const [uploadMenuOpen, setUploadMenuOpen] = useState(false);
  const uploadMenuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!uploadMenuOpen) return;
    const onPointerDown = (e: MouseEvent) => {
      if (uploadMenuRef.current && !uploadMenuRef.current.contains(e.target as Node)) {
        setUploadMenuOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setUploadMenuOpen(false);
    };
    document.addEventListener('mousedown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [uploadMenuOpen]);

  const isOverQuota = storageStats?.files?.over_quota === true;

  return (
    <div className="flex flex-col gap-3">
      {/* Over-quota warning banner (warning only, no remediation advice) */}
      {isOverQuota && (
        <div
          role="alert"
          data-testid="storage-over-quota-banner"
          className="px-3.5 py-2.5 flex items-center gap-2.5 text-xs font-medium"
          style={{
            backgroundColor: 'var(--status-warning-bg)',
            color: 'var(--status-warning-fg)',
            borderRadius: 'var(--radius-card)',
          }}
        >
          <AlertTriangle className="h-4 w-4 shrink-0" strokeWidth={1.75} />
          <span>{t('files.overQuotaBanner')}</span>
        </div>
      )}

      {/* Breadcrumbs & Primary Creation/Upload Actions */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-col gap-1 min-w-0">
          <nav aria-label={t('files.breadcrumbsAria')} className="flex items-center gap-1 flex-wrap text-sm">
            <button
              type="button"
              onClick={onNavigateRoot}
              className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg font-semibold cursor-pointer bg-transparent border-0 hover:bg-[var(--bg-subtle)]"
              style={{ color: currentFolderId ? 'var(--text-secondary)' : 'var(--text-primary)' }}
            >
              <Home className="h-4 w-4" strokeWidth={1.75} />
              {t('files.mySpace')}
            </button>
            {breadcrumbs.map((bc, idx) => (
              <React.Fragment key={bc.id}>
                <ChevronRight className="h-4 w-4 shrink-0" style={{ color: 'var(--text-muted)' }} />
                <button
                  type="button"
                  onClick={() => onNavigateFolder(bc.id)}
                  className="px-2.5 py-1 rounded-lg font-semibold cursor-pointer bg-transparent border-0 truncate max-w-[200px] hover:bg-[var(--bg-subtle)]"
                  style={{
                    color: idx === breadcrumbs.length - 1 ? 'var(--text-primary)' : 'var(--text-secondary)',
                  }}
                >
                  {bc.name}
                </button>
              </React.Fragment>
            ))}
          </nav>
        </div>

        <div className="flex items-center gap-2 flex-wrap">
          <div ref={uploadMenuRef} className="relative">
            <Button
              size="sm"
              onClick={() => setUploadMenuOpen((v) => !v)}
              aria-haspopup="menu"
              aria-expanded={uploadMenuOpen}
            >
              <Upload className="h-4 w-4" strokeWidth={1.75} />
              {t('files.upload')}
              <ChevronDown className="h-3.5 w-3.5" strokeWidth={1.75} />
            </Button>
            {uploadMenuOpen && (
              <div
                role="menu"
                aria-label={t('files.uploadOptionsAria')}
                className="absolute left-0 sm:left-auto sm:right-0 mt-1.5 w-48 py-1 z-30"
                style={{
                  backgroundColor: 'var(--bg-elevated)',
                  border: '1px solid var(--border-strong)',
                  borderRadius: 'var(--radius-card)',
                  boxShadow: 'var(--shadow-md)',
                }}
              >
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setUploadMenuOpen(false);
                    onTriggerFileUpload();
                  }}
                  className="w-full px-3 py-2 text-left text-xs font-medium flex items-center gap-2.5 bg-transparent border-0 cursor-pointer hover:bg-[var(--bg-subtle)]"
                  style={{ color: 'var(--text-primary)' }}
                >
                  <Upload className="h-4 w-4 shrink-0" style={{ color: 'var(--accent-solid)' }} strokeWidth={1.75} />
                  {t('files.uploadFiles')}
                </button>
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setUploadMenuOpen(false);
                    onTriggerFolderUpload();
                  }}
                  className="w-full px-3 py-2 text-left text-xs font-medium flex items-center gap-2.5 bg-transparent border-0 cursor-pointer hover:bg-[var(--bg-subtle)]"
                  style={{ color: 'var(--text-primary)' }}
                >
                  <FolderUp className="h-4 w-4 shrink-0" style={{ color: 'var(--accent-solid)' }} strokeWidth={1.75} />
                  {t('files.uploadFolder')}
                </button>
              </div>
            )}
          </div>
          <Button size="sm" variant="secondary" onClick={onOpenNewFolder}>
            <FolderPlus className="h-4 w-4" strokeWidth={1.75} />
            {t('files.newFolder')}
          </Button>
          <Button size="sm" variant="secondary" onClick={onOpenNewText}>
            <FilePlus2 className="h-4 w-4" strokeWidth={1.75} />
            {t('files.newText')}
          </Button>
        </div>
      </div>

      {/* Responsive Search + View Switcher (Row 1 mobile) and Compact Filters (Row 2 mobile) */}
      <div className="flex flex-col lg:flex-row lg:items-center gap-2">
        {/* Row 1 on mobile: Search input + List/Grid toggle side-by-side */}
        <div
          data-testid="files-search-view-row"
          className="flex items-center gap-2 w-full lg:flex-1 lg:max-w-sm min-w-0"
        >
          <div className="flex-1 min-w-0">
            <Input
              placeholder={t('files.filterPlaceholder')}
              value={filter}
              onChange={(e) => onFilterChange(e.target.value)}
              aria-label={t('files.filterAria')}
              className="h-9"
            />
          </div>

          <div
            className="inline-flex h-9 items-center p-0.5 shrink-0"
            style={{
              backgroundColor: 'var(--bg-surface)',
              border: '1px solid var(--border-subtle)',
              borderRadius: 'var(--radius-control)',
            }}
          >
            <button
              type="button"
              onClick={() => onViewModeChange('list')}
              aria-label={t('files.listViewAria')}
              aria-pressed={viewMode === 'list'}
              className="h-7 w-8 inline-flex items-center justify-center rounded-md cursor-pointer border-0"
              style={{
                backgroundColor: viewMode === 'list' ? 'var(--accent-surface)' : 'transparent',
                color: viewMode === 'list' ? 'var(--accent-on-surface)' : 'var(--text-secondary)',
              }}
            >
              <ListIcon className="h-4 w-4" strokeWidth={1.75} />
            </button>
            <button
              type="button"
              onClick={() => onViewModeChange('grid')}
              aria-label={t('files.gridViewAria')}
              aria-pressed={viewMode === 'grid'}
              className="h-7 w-8 inline-flex items-center justify-center rounded-md cursor-pointer border-0"
              style={{
                backgroundColor: viewMode === 'grid' ? 'var(--accent-surface)' : 'transparent',
                color: viewMode === 'grid' ? 'var(--accent-on-surface)' : 'var(--text-secondary)',
              }}
            >
              <LayoutGrid className="h-4 w-4" strokeWidth={1.75} />
            </button>
          </div>
        </div>

        {/* Row 2 on mobile: Sort + Type filter + Filtros button in ONE single horizontal line */}
        <div
          data-testid="files-filters-row"
          className="flex items-center gap-1.5 flex-nowrap w-full lg:w-auto lg:ml-auto min-w-0"
        >
          <select
            aria-label={t('files.sortByAria')}
            value={sort}
            onChange={(e) => onSortChange(e.target.value as FilesSortOrder)}
            style={{
              backgroundColor: 'var(--bg-surface)',
              color: 'var(--text-primary)',
              border: '1px solid var(--border-subtle)',
              borderRadius: 'var(--radius-control)',
            }}
            className="h-9 px-2 text-xs font-medium outline-none cursor-pointer flex-1 min-w-0 lg:flex-none truncate"
          >
            <option value="name_asc">{t('files.sortNameAsc')}</option>
            <option value="name_desc">{t('files.sortNameDesc')}</option>
            <option value="updated_desc">{t('files.sortUpdated')}</option>
            <option value="created_desc">{t('files.sortCreated')}</option>
            <option value="size_desc">{t('files.sortSize')}</option>
          </select>

          <select
            aria-label={t('files.filterByTypeAria')}
            value={typeFilter}
            onChange={(e) => onTypeFilterChange(e.target.value)}
            style={{
              backgroundColor: 'var(--bg-surface)',
              color: 'var(--text-primary)',
              border: '1px solid var(--border-subtle)',
              borderRadius: 'var(--radius-control)',
            }}
            className="h-9 px-2 text-xs font-medium outline-none cursor-pointer flex-1 min-w-0 lg:flex-none truncate"
          >
            <option value="all">{t('files.typeAll')}</option>
            <option value="folders">{t('files.typeFolders')}</option>
            <option value="files">{t('files.typeFiles')}</option>
            {availableFileTypes.map((ext) => (
              <option key={ext} value={ext}>
                {ext}
              </option>
            ))}
          </select>

          <Button
            size="sm"
            variant={filtersOpen || dateFrom || dateTo ? 'primary' : 'secondary'}
            onClick={onToggleFilters}
            aria-expanded={filtersOpen}
            className="h-9 shrink-0 px-2.5"
          >
            <SlidersHorizontal className="h-3.5 w-3.5" strokeWidth={1.75} />
            {t('files.filtersBtn')}
          </Button>
        </div>
      </div>

      {/* Collapsible Date Filter Panel */}
      {filtersOpen && (
        <div
          className="p-3.5 flex flex-wrap items-end gap-3"
          style={{
            backgroundColor: 'var(--bg-surface)',
            border: '1px solid var(--border-subtle)',
            borderRadius: 'var(--radius-card)',
          }}
        >
          <div className="flex flex-col gap-1">
            <label htmlFor="files-date-field" className="text-xs font-medium" style={{ color: 'var(--text-secondary)' }}>
              {t('files.dateFieldLabel')}
            </label>
            <select
              id="files-date-field"
              value={dateField}
              onChange={(e) => onDateFieldChange(e.target.value as 'updated_at' | 'created_at')}
              style={{
                backgroundColor: 'var(--bg-canvas)',
                color: 'var(--text-primary)',
                border: '1px solid var(--border-subtle)',
                borderRadius: 'var(--radius-control)',
              }}
              className="h-9 px-2.5 text-xs outline-none cursor-pointer"
            >
              <option value="updated_at">{t('files.dateModified')}</option>
              <option value="created_at">{t('files.dateCreated')}</option>
            </select>
          </div>

          <div className="w-40">
            <Input
              label={t('common.from')}
              type="date"
              value={dateFrom}
              onChange={(e) => onDateFromChange(e.target.value)}
            />
          </div>

          <div className="w-40">
            <Input
              label={t('common.to')}
              type="date"
              value={dateTo}
              onChange={(e) => onDateToChange(e.target.value)}
            />
          </div>

          {hasActiveFilters && (
            <Button size="sm" variant="ghost" onClick={onClearFilters}>
              {t('files.clearFilters')}
            </Button>
          )}
        </div>
      )}
    </div>
  );
}
