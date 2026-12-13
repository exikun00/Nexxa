import { describe, expect, it, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { I18nProvider, LOCALE_STORAGE_KEY } from '../../../i18n';
import { FilesToolbar } from '../FilesToolbar';
import { FileInfoPanel } from '../FileInfoPanel';
import { SelectionActionBar } from '../SelectionActionBar';
import { ContextMenu } from '../ContextMenu';
import { getFileTypeLabel } from '../filesApi';
import type { FileItem } from '../../../types/api';

const sampleFile: FileItem = {
  id: 'f1',
  folder_id: null,
  name: 'report.pdf',
  mime_type: 'application/pdf',
  size_bytes: 2048,
  sha256: 'abc123def456',
  is_plain_text: false,
  is_previewable: true,
  created_at: '2026-12-08T10:00:00Z',
  updated_at: '2026-12-08T12:00:00Z',
};

describe('Files sub-components i18n (Wave 2B)', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('translates FilesToolbar controls and filter panel to English under en_US', async () => {
    const user = userEvent.setup();
    render(
      <I18nProvider initialLocale="en_US">
        <FilesToolbar
          currentFolderId={null}
          breadcrumbs={[]}
          storageStats={{
            files: {
              max_bytes: 100,
              used_bytes: 120,
              remaining_bytes: 0,
              usage_percent: 100,
              over_quota: true,
              uploads_disabled: false,
            },
            categories: { images_bytes: 0, videos_bytes: 0, text_bytes: 0, other_bytes: 120 },
            thumbnails: {
              max_bytes: 100,
              used_bytes: 0,
              remaining_bytes: 100,
              threshold_percent: 90,
              threshold_reached: false,
              disabled: false,
            },
          }}
          filter=""
          onFilterChange={vi.fn()}
          sort="name_asc"
          onSortChange={vi.fn()}
          typeFilter="all"
          onTypeFilterChange={vi.fn()}
          availableFileTypes={['PDF']}
          filtersOpen
          onToggleFilters={vi.fn()}
          dateField="updated_at"
          onDateFieldChange={vi.fn()}
          dateFrom=""
          onDateFromChange={vi.fn()}
          dateTo=""
          onDateToChange={vi.fn()}
          hasActiveFilters
          onClearFilters={vi.fn()}
          viewMode="grid"
          onViewModeChange={vi.fn()}
          onNavigateRoot={vi.fn()}
          onNavigateFolder={vi.fn()}
          onTriggerFileUpload={vi.fn()}
          onTriggerFolderUpload={vi.fn()}
          onOpenNewFolder={vi.fn()}
          onOpenNewText={vi.fn()}
        />
      </I18nProvider>
    );

    expect(screen.getByTestId('storage-over-quota-banner')).toHaveTextContent(
      'Storage has exceeded the configured limit.'
    );
    expect(screen.getByRole('button', { name: /my space/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /new folder/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /new text/i })).toBeInTheDocument();
    expect(screen.getByPlaceholderText('Filter by name or extension…')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /clear filters/i })).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /^upload$/i }));
    expect(screen.getByRole('menuitem', { name: /upload files/i })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: /upload folder/i })).toBeInTheDocument();
  });

  it('translates FileInfoPanel, SelectionActionBar, ContextMenu, and filesApi fallback label to English', () => {
    localStorage.setItem(LOCALE_STORAGE_KEY, 'en_US');

    render(
      <I18nProvider initialLocale="en_US">
        <FileInfoPanel
          open
          onClose={vi.fn()}
          selectedFolders={[]}
          selectedFiles={[sampleFile]}
          currentFolder={null}
          locationPath="My Space"
          totalFoldersInView={0}
          totalFilesInView={1}
          totalBytesInView={2048}
        />
        <SelectionActionBar
          selectedItems={[
            { key: 'file:f1', type: 'file', id: 'f1', name: 'report.pdf', file: sampleFile },
          ]}
          clipboardMode="copy"
          clipboardCount={2}
          canShare
          onOpenSingle={vi.fn()}
          onShowInfo={vi.fn()}
          onDownloadSingle={vi.fn()}
          onShareSingle={vi.fn()}
          onRenameSingle={vi.fn()}
          onMoveSelected={vi.fn()}
          onCopySelected={vi.fn()}
          onDeleteSelected={vi.fn()}
          onClearSelection={vi.fn()}
          onPasteClipboard={vi.fn()}
          onClearClipboard={vi.fn()}
        />
        <ContextMenu
          x={10}
          y={10}
          items={[{ id: 'a', label: 'Open', onClick: vi.fn() }]}
          onClose={vi.fn()}
        />
      </I18nProvider>
    );

    expect(screen.getByRole('complementary', { name: /file information/i })).toBeInTheDocument();
    expect(screen.getByText('PDF document')).toBeInTheDocument();
    expect(screen.getByText('Upload date')).toBeInTheDocument();
    expect(screen.getByText('Technical details')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /paste here/i })).toBeInTheDocument();
    expect(screen.getByText(/copied: 2/i)).toBeInTheDocument();
    expect(screen.getByRole('menu', { name: /context menu/i })).toBeInTheDocument();

    expect(getFileTypeLabel({ name: 'extensionless', mime_type: 'application/octet-stream' }, 'en_US')).toBe('FILE');
    expect(getFileTypeLabel({ name: 'extensionless', mime_type: 'application/octet-stream' }, 'es_DO')).toBe('ARCHIVO');
  });
});
