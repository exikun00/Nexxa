import { describe, expect, it, vi, afterEach } from 'vitest';
import { act, render, screen, waitFor, fireEvent, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createMemoryRouter, Link, Outlet, RouterProvider } from 'react-router-dom';
import { TextFileEditor } from '../TextFileEditor';
import { ToastProvider } from '../../../components/ui/Toast';
import { I18nProvider, LOCALE_STORAGE_KEY } from '../../../i18n';
import { RealtimeContext, type RealtimeEventHandler } from '../../../hooks/useRealtime';
import { apiClient, ApiError } from '../../../api/apiClient';
import * as filesApi from '../../files/filesApi';

// Harmonize jsdom's AbortSignal with Node/undici's Request used internally by React Router v7 Data Router.
const NativeRequest = globalThis.Request;
if (typeof NativeRequest === 'function' && typeof AbortController === 'function') {
  try {
    new NativeRequest('http://localhost/', { signal: new AbortController().signal });
  } catch {
    class JsdomCompatibleRequest extends NativeRequest {
      constructor(input: RequestInfo | URL, init?: RequestInit) {
        if (init?.signal) {
          const { signal, ...rest } = init;
          super(input, rest);
          Object.defineProperty(this, 'signal', { value: signal, configurable: true });
          return;
        }
        super(input, init);
      }
    }
    globalThis.Request = JsdomCompatibleRequest as typeof Request;
  }
}

function createMockRealtime() {
  const listeners = new Map<string, Set<RealtimeEventHandler>>();
  return {
    value: {
      isConnected: true,
      subscribe(types: string | string[], fn: RealtimeEventHandler) {
        const list = Array.isArray(types) ? types : [types];
        for (const t of list) {
          let set = listeners.get(t);
          if (!set) {
            set = new Set();
            listeners.set(t, set);
          }
          set.add(fn);
        }
        return () => {
          for (const t of list) {
            listeners.get(t)?.delete(fn);
          }
        };
      },
    },
    emit(type: string, data: Record<string, unknown>) {
      const set = listeners.get(type);
      if (set) {
        for (const fn of set) fn({ type, data });
      }
    },
  };
}

function renderEditor(fileId = 'f1', initialLocale?: string) {
  const router = createMemoryRouter(
    [
      { path: '/files/edit/:fileId', element: <TextFileEditor /> },
      { path: '/files', element: <div>Files Root</div> },
    ],
    {
      initialEntries: ['/files', `/files/edit/${fileId}`],
      initialIndex: 1,
    }
  );
  return {
    router,
    ...render(
      <I18nProvider initialLocale={initialLocale}>
        <ToastProvider>
          <RouterProvider router={router} />
        </ToastProvider>
      </I18nProvider>
    ),
  };
}

describe('TextFileEditor', () => {
  afterEach(() => {
    localStorage.removeItem(LOCALE_STORAGE_KEY);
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

  it('guards internal router Link navigation when dirty, keeping edits on cancel and navigating on confirm', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      id: 'f1',
      name: 'borrador.txt',
      mime_type: 'text/plain',
      content: 'Inicial',
      version: 1,
      updated_at: '2026-12-08T10:00:00.000Z',
    });

    const user = userEvent.setup();
    const router = createMemoryRouter(
      [
        {
          element: (
            <>
              <nav>
                <Link to="/notes">Ir a Notas</Link>
              </nav>
              <Outlet />
            </>
          ),
          children: [
            { path: '/files/edit/:fileId', element: <TextFileEditor /> },
            { path: '/notes', element: <div>Notes Destination</div> },
          ],
        },
      ],
      { initialEntries: ['/files/edit/f1'] }
    );
    render(
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    );

    const editor = await screen.findByLabelText(/editor de contenido de texto plano/i);
    await user.type(editor, ' modificado');

    // Clicking an internal router Link while dirty opens confirmation modal instead of leaving
    await user.click(screen.getByRole('link', { name: /ir a notas/i }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText(/tienes cambios sin guardar/i)).toBeInTheDocument();
    expect(screen.queryByText('Notes Destination')).not.toBeInTheDocument();

    // Choosing "Seguir editando" keeps the user on the editor with edits preserved
    await user.click(within(dialog).getByRole('button', { name: /seguir editando/i }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(editor).toHaveValue('Inicial modificado');

    // Clicking the Link again and confirming navigates to /notes
    await user.click(screen.getByRole('link', { name: /ir a notas/i }));
    const dialog2 = await screen.findByRole('dialog');
    await user.click(within(dialog2).getByRole('button', { name: /descartar cambios y salir/i }));
    expect(await screen.findByText('Notes Destination')).toBeInTheDocument();
  });

  it('subscribes to file.deleted and file.purged SSE events, shows alert & toast, and disables saving', async () => {
    const rt = createMockRealtime();
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      id: 'f-open',
      name: 'notas.txt',
      mime_type: 'text/plain',
      content: 'Texto original',
      version: 2,
      updated_at: '2026-12-08T10:00:00.000Z',
    });
    const putSpy = vi.spyOn(apiClient, 'put').mockResolvedValue({});

    const user = userEvent.setup();
    const router = createMemoryRouter(
      [
        { path: '/files/edit/:fileId', element: <TextFileEditor /> },
        { path: '/files', element: <div>Files Root</div> },
      ],
      { initialEntries: ['/files/edit/f-open'] }
    );
    render(
      <RealtimeContext.Provider value={rt.value}>
        <ToastProvider>
          <RouterProvider router={router} />
        </ToastProvider>
      </RealtimeContext.Provider>
    );

    const editor = await screen.findByLabelText(/editor de contenido de texto plano/i);
    await user.type(editor, ' + cambio');

    // Unrelated file.deleted event is ignored
    act(() => {
      rt.emit('file.deleted', { file_id: 'other-file' });
    });
    expect(screen.queryByTestId('editor-deleted-remotely-alert')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^guardar$/i })).not.toBeDisabled();

    // file.deleted for the open file triggers alert banner, toast, and disables save + Ctrl+S
    act(() => {
      rt.emit('file.deleted', { file_id: 'f-open' });
    });

    const alertBanner = await screen.findByTestId('editor-deleted-remotely-alert');
    expect(alertBanner).toHaveAttribute('role', 'alert');
    expect(alertBanner).toHaveTextContent(/eliminado desde otra sesión/i);
    expect(screen.getByRole('button', { name: /^guardar$/i })).toBeDisabled();

    fireEvent.keyDown(window, { key: 's', ctrlKey: true });
    expect(putSpy).not.toHaveBeenCalled();

    // Also handles file.purged cleanly
    act(() => {
      rt.emit('file.purged', { file_id: 'f-open' });
    });
    expect(screen.getByTestId('editor-deleted-remotely-alert')).toBeInTheDocument();
  });

  it('guards browser history Back/Forward navigation via useBlocker when dirty: preserves edits on cancel and leaves on confirm', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      id: 'f-pop',
      name: 'borrador-popstate.txt',
      mime_type: 'text/plain',
      content: 'Contenido inicial',
      version: 1,
      updated_at: '2026-12-08T10:00:00.000Z',
    });

    const user = userEvent.setup();
    const { router } = renderEditor('f-pop');

    const editor = await screen.findByLabelText(/editor de contenido de texto plano/i);

    // Dirty state: browser Back (POP navigation) is blocked by useBlocker and opens confirmation modal
    await user.type(editor, ' + cambios');
    await act(async () => {
      await router.navigate(-1);
    });

    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText(/tienes cambios sin guardar/i)).toBeInTheDocument();
    expect(router.state.location.pathname).toBe('/files/edit/f-pop');

    // Canceling calls blocker.reset() and keeps user on editor with unsaved changes intact
    await user.click(within(dialog).getByRole('button', { name: /seguir editando/i }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(editor).toHaveValue('Contenido inicial + cambios');
    expect(router.state.location.pathname).toBe('/files/edit/f-pop');

    // Triggering Back again and confirming calls blocker.proceed() and navigates back to /files
    await act(async () => {
      await router.navigate(-1);
    });
    const dialog2 = await screen.findByRole('dialog');
    await user.click(within(dialog2).getByRole('button', { name: /descartar cambios y salir/i }));
    expect(await screen.findByText('Files Root')).toBeInTheDocument();
    expect(router.state.location.pathname).toBe('/files');
  });
});
