import { describe, expect, it, vi, afterEach } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TrashPage } from '../TrashPage';
import { ToastProvider } from '../../../components/ui/Toast';
import { I18nProvider, LOCALE_STORAGE_KEY } from '../../../i18n';
import { apiClient } from '../../../api/apiClient';

describe('TrashPage', () => {
  afterEach(() => {
    localStorage.removeItem(LOCALE_STORAGE_KEY);
    vi.restoreAllMocks();
  });

  it('lists trashed items, previews trashed files read-only without MIME, restores an item, and empties trash after confirmation', async () => {
    const getSpy = vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/trash/files/f-del-1/content') {
        return {
          id: 'f-del-1',
          name: 'borrador.txt',
          mime_type: 'text/plain; charset=utf-8',
          content: 'Contenido archivado en papelera',
          updated_at: '2026-12-08T10:00:00Z',
        };
      }
      return {
        items: [
          {
            item_type: 'file',
            item_id: 'f-del-1',
            name: 'borrador.txt',
            mime_type: 'text/plain; charset=utf-8',
            is_plain_text: true,
            size_bytes: 512,
            deleted_at: '2026-12-08T10:00:00Z',
            purge_at: '2027-01-07T10:00:00Z',
          },
          {
            item_type: 'folder',
            item_id: 'dir-del-1',
            name: 'Carpeta vieja',
            size_bytes: null,
            deleted_at: '2026-12-07T10:00:00Z',
            purge_at: '2027-01-06T10:00:00Z',
          },
          {
            item_type: 'note',
            item_id: 'n-del-1',
            name: 'Nota vieja',
            size_bytes: null,
            deleted_at: '2026-12-07T10:00:00Z',
            purge_at: '2027-01-06T10:00:00Z',
          },
        ],
      };
    });
    const postSpy = vi.spyOn(apiClient, 'post').mockResolvedValue({ status: 'restored' });
    const delSpy = vi.spyOn(apiClient, 'delete').mockResolvedValue(undefined);

    const user = userEvent.setup();
    render(
      <ToastProvider>
        <TrashPage />
      </ToastProvider>
    );

    expect(await screen.findByText('borrador.txt')).toBeInTheDocument();
    expect(screen.getByText('Nota vieja')).toBeInTheDocument();

    // Preview button exists ONLY on files, not folders
    expect(screen.queryByRole('button', { name: /previsualizar carpeta vieja/i })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /previsualizar borrador\.txt/i }));

    const previewDialog = await screen.findByRole('dialog');
    expect(await within(previewDialog).findByTestId('readonly-text-preview')).toHaveTextContent(
      'Contenido archivado en papelera'
    );
    expect(within(previewDialog).getByText(/solo lectura/i)).toBeInTheDocument();
    expect(within(previewDialog).queryByText(/text\/plain/i)).not.toBeInTheDocument();
    expect(within(previewDialog).queryByRole('button', { name: /descargar/i })).not.toBeInTheDocument();
    expect(getSpy).toHaveBeenCalledWith(
      '/trash/files/f-del-1/content',
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    );

    // Close preview modal
    await user.click(within(previewDialog).getByRole('button', { name: /cerrar/i }));

    // Restore file
    await user.click(screen.getByRole('button', { name: /restaurar borrador\.txt/i }));
    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/trash/restore', {
        item_type: 'file',
        item_id: 'f-del-1',
      });
    });
    expect(screen.queryByText('borrador.txt')).not.toBeInTheDocument();

    // Empty remaining trash with confirmation modal
    await user.click(screen.getByRole('button', { name: /vaciar papelera/i }));
    await user.click(screen.getByRole('button', { name: /confirmar vaciado/i }));
    await waitFor(() => {
      expect(delSpy).toHaveBeenCalledWith('/trash');
    });
    expect(await screen.findByText(/la papelera está vacía/i)).toBeInTheDocument();
  });

  it('hides preview button for non-previewable trashed files and restores all items via POST /trash/restore-all', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      items: [
        {
          item_type: 'file',
          item_id: 'f-exe-1',
          name: 'instalador.exe',
          mime_type: 'application/octet-stream',
          is_plain_text: false,
          is_previewable: false,
          size_bytes: 102400,
          deleted_at: '2026-12-08T10:00:00Z',
          purge_at: '2027-01-07T10:00:00Z',
        },
        {
          item_type: 'file',
          item_id: 'f-png-1',
          name: 'foto.png',
          mime_type: 'image/png',
          is_plain_text: false,
          is_previewable: true,
          size_bytes: 4096,
          deleted_at: '2026-12-08T10:00:00Z',
          purge_at: '2027-01-07T10:00:00Z',
        },
        {
          item_type: 'file',
          item_id: 'f-zip-1',
          name: 'respaldo.zip',
          mime_type: 'application/zip',
          is_plain_text: false,
          is_previewable: false,
          size_bytes: 8192,
          deleted_at: '2026-12-08T10:00:00Z',
          purge_at: '2027-01-07T10:00:00Z',
        },
        {
          item_type: 'folder',
          item_id: 'dir-del-2',
          name: 'Proyectos',
          size_bytes: null,
          deleted_at: '2026-12-07T10:00:00Z',
          purge_at: '2027-01-06T10:00:00Z',
        },
      ],
    });
    const postSpy = vi.spyOn(apiClient, 'post').mockResolvedValue({ restored: 4 });

    const user = userEvent.setup();
    render(
      <ToastProvider>
        <TrashPage />
      </ToastProvider>
    );

    expect(await screen.findByText('instalador.exe')).toBeInTheDocument();
    expect(screen.getByText('foto.png')).toBeInTheDocument();
    expect(screen.getByText('respaldo.zip')).toBeInTheDocument();

    // Non-previewable binary file must NOT show Previsualizar button
    expect(screen.queryByRole('button', { name: /previsualizar instalador\.exe/i })).not.toBeInTheDocument();
    // Previewable image and ZIP files DO show Previsualizar button
    expect(screen.getByRole('button', { name: /previsualizar foto\.png/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /previsualizar respaldo\.zip/i })).toBeInTheDocument();

    // Click "Restaurar todo"
    await user.click(screen.getByRole('button', { name: /restaurar todo/i }));
    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/trash/restore-all');
    });
    expect(await screen.findByText(/la papelera está vacía/i)).toBeInTheDocument();
  });

  it('renders TrashPage UI in English when locale is en_US', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      items: [
        {
          item_type: 'file',
          item_id: 'f-en-1',
          name: 'photo.png',
          mime_type: 'image/png',
          is_plain_text: false,
          is_previewable: true,
          size_bytes: 2048,
          deleted_at: '2026-12-08T10:00:00Z',
          purge_at: '2027-01-07T10:00:00Z',
        },
      ],
    });

    render(
      <I18nProvider initialLocale="en_US">
        <ToastProvider>
          <TrashPage />
        </ToastProvider>
      </I18nProvider>
    );

    expect(await screen.findByRole('heading', { name: 'Trash' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /restore all/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /empty trash/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /preview photo\.png/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /restore photo\.png/i })).toBeInTheDocument();
  });
});
