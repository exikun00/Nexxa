import { describe, expect, it, vi, afterEach } from 'vitest';
import { render, screen, waitFor, fireEvent, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { TextFileEditor } from '../TextFileEditor';
import { ToastProvider } from '../../../components/ui/Toast';
import { I18nProvider } from '../../../i18n';
import { apiClient, ApiError } from '../../../api/apiClient';
import * as filesApi from '../../files/filesApi';

function renderEditor(fileId = 'f1', initialLocale?: string) {
  return render(
    <MemoryRouter initialEntries={['/files', `/files/edit/${fileId}`]} initialIndex={1}>
      <I18nProvider initialLocale={initialLocale}>
        <ToastProvider>
          <Routes>
            <Route path="/files/edit/:fileId" element={<TextFileEditor />} />
            <Route path="/files" element={<div>Files Root</div>} />
          </Routes>
        </ToastProvider>
      </I18nProvider>
    </MemoryRouter>
  );
}

describe('TextFileEditor', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('loads plain-text content, edits it, and saves with Ctrl+S sending expected_updated_at & expected_version', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      id: 'f1',
      name: 'carta.txt',
      mime_type: 'text/plain; charset=utf-8',
      content: 'Hola Ángel',
      version: 3,
      updated_at: '2026-12-08T10:00:00.000Z',
    });
    const putSpy = vi.spyOn(apiClient, 'put').mockResolvedValue({
      id: 'f1',
      name: 'carta.txt',
      mime_type: 'text/plain; charset=utf-8',
      version: 4,
      updated_at: '2026-12-08T10:05:00.000Z',
    });

    const user = userEvent.setup();
    renderEditor('f1');

    const editor = await screen.findByLabelText(/editor de contenido de texto plano/i);
    expect(editor).toHaveValue('Hola Ángel');

    // Ctrl+S while clean does NOT send a redundant PUT request
    fireEvent.keyDown(window, { key: 's', ctrlKey: true });
    expect(putSpy).not.toHaveBeenCalled();

    await user.type(editor, ' editado');
    fireEvent.keyDown(window, { key: 's', ctrlKey: true });

    await waitFor(() => {
      expect(putSpy).toHaveBeenCalledWith('/files/f1/content', {
        content: 'Hola Ángel editado',
        expected_version: 3,
        expected_updated_at: '2026-12-08T10:00:00.000Z',
      });
    });

    // Pressing Ctrl+S again immediately after saving (saveState === 'saved') does NOT send a redundant PUT
    expect(await screen.findByText('Guardado')).toBeInTheDocument();
    fireEvent.keyDown(window, { key: 's', ctrlKey: true });
    expect(putSpy).toHaveBeenCalledTimes(1);
  });

  it('warns before leaving with unsaved changes and disables line-number DOM nodes above 5000 lines', async () => {
    const hugeText = Array.from({ length: 5005 }, (_, i) => `line ${i}`).join('\n');
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      id: 'f-big',
      name: 'grande.log',
      mime_type: 'text/plain',
      content: hugeText,
      version: 1,
      updated_at: '2026-12-08T10:00:00.000Z',
    });

    const user = userEvent.setup();
    renderEditor('f-big');

    const editor = await screen.findByLabelText(/editor de contenido de texto plano/i);
    expect(screen.queryByTestId('line-numbers-gutter')).not.toBeInTheDocument();

    fireEvent.change(editor, { target: { value: `${hugeText}\nextra` } });
    await user.click(screen.getByRole('button', { name: /volver/i }));

    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText(/tienes cambios sin guardar/i)).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: /descartar cambios y salir/i }));
    expect(await screen.findByText('Files Root')).toBeInTheDocument();
  });

  it('shows read-only warning when backend rejects binary with 415 BINARY_FILE_NOT_EDITABLE and displays error toast if download fails', async () => {
    vi.spyOn(apiClient, 'get').mockRejectedValue(
      new ApiError(415, 'BINARY_FILE_NOT_EDITABLE', 'Los archivos binarios no pueden abrirse en el editor.')
    );
    vi.spyOn(filesApi, 'downloadAuthenticatedFile').mockRejectedValue(
      new ApiError(404, 'NOT_FOUND', 'Blob faltante al descargar binario.')
    );

    const user = userEvent.setup();
    renderEditor('bin-1');

    expect(await screen.findByText(/archivo binario no editable/i)).toBeInTheDocument();
    expect(screen.getByText(/solo lectura/i)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /descargar/i }));
    expect(await screen.findByText('Blob faltante al descargar binario.')).toBeInTheDocument();
  });

  it('displays conflict recovery controls on 409 CONFLICT_MODIFIED', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      id: 'f1',
      name: 'nota.txt',
      mime_type: 'text/plain',
      content: 'Original',
      updated_at: '2026-12-08T10:00:00.000Z',
    });
    vi.spyOn(apiClient, 'put').mockRejectedValue(
      new ApiError(409, 'CONFLICT_MODIFIED', 'El archivo fue modificado en otro dispositivo.')
    );

    const user = userEvent.setup();
    renderEditor('f1');

    const editor = await screen.findByLabelText(/editor de contenido de texto plano/i);
    await user.type(editor, ' cambio');
    await user.click(screen.getByRole('button', { name: /guardar/i }));

    expect(await screen.findByRole('alert')).toHaveTextContent(/modificado en otro dispositivo/i);
    expect(screen.getByRole('button', { name: /recargar del servidor/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /sobrescribir de todos modos/i })).toBeInTheDocument();
  });

  it('renders localized English editor UI when locale is en_US', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      id: 'f-en',
      name: 'readme.txt',
      mime_type: 'text/plain',
      content: 'Hello world',
      version: 1,
      updated_at: '2026-12-08T10:00:00.000Z',
    });

    const user = userEvent.setup();
    renderEditor('f-en', 'en_US');

    const editor = await screen.findByLabelText(/plain-text content editor/i);
    expect(editor).toHaveValue('Hello world');
    expect(screen.getByText('No changes')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^save$/i })).toBeInTheDocument();

    await user.type(editor, '!');
    expect(screen.getByText('Unsaved changes')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /^back$/i }));

    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText(/you have unsaved changes/i)).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: /keep editing/i })).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: /discard changes and leave/i })).toBeInTheDocument();
  });
});
