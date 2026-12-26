import { describe, expect, it, vi, afterEach } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createMemoryRouter, Link, Outlet, RouterProvider } from 'react-router-dom';
import { LARGE_NOTE_THRESHOLD, NOTES_PAGE_SIZE, NotesPage } from '../NotesPage';
import { ToastProvider } from '../../../components/ui/Toast';
import { I18nProvider, LOCALE_STORAGE_KEY } from '../../../i18n';
import { RealtimeContext, type RealtimeEventHandler } from '../../../hooks/useRealtime';
import { apiClient, ApiError } from '../../../api/apiClient';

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

function renderNotes(initialPath = '/notes/n1', realtimeValue?: ReturnType<typeof createMockRealtime>['value']) {
  const router = createMemoryRouter(
    [
      { path: '/notes', element: <NotesPage /> },
      { path: '/notes/:noteId', element: <NotesPage /> },
      { path: '/files', element: <div>Files Destination</div> },
    ],
    { initialEntries: [initialPath] }
  );
  const tree = (
    <ToastProvider>
      <RouterProvider router={router} />
    </ToastProvider>
  );

  if (realtimeValue) {
    return {
      router,
      ...render(<RealtimeContext.Provider value={realtimeValue}>{tree}</RealtimeContext.Provider>),
    };
  }
  return { router, ...render(tree) };
}

describe('NotesPage', () => {
  afterEach(() => {
    localStorage.removeItem(LOCALE_STORAGE_KEY);
    vi.restoreAllMocks();
  });

  it('edits Markdown note with safe XSS neutralization, debounced autosave, pin, tags and date filter', async () => {
    const noteDetail = {
      id: 'n1',
      title: 'Ideas de Ángel',
      content: '# Plan\n\n<script>alert(1)</script>\n\n- [x] Listo',
      is_pinned: false,
      tags: ['personal'],
      version: 1,
      created_at: '2026-12-08T10:00:00.000Z',
      updated_at: '2026-12-08T10:00:00.000Z',
    };

    const getSpy = vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [{ tag: 'personal', count: 1 }] };
      if (path === '/notes/n1') return noteDetail;
      return {
        items: [
          {
            id: 'n1',
            title: noteDetail.title,
            excerpt: 'Plan Listo',
            is_pinned: false,
            tags: ['personal'],
            version: 1,
            created_at: noteDetail.created_at,
            updated_at: noteDetail.updated_at,
          },
        ],
        total: 1,
        limit: 100,
        offset: 0,
      };
    });

    const patchSpy = vi.spyOn(apiClient, 'patch').mockResolvedValue({
      ...noteDetail,
      version: 2,
      updated_at: '2026-12-08T10:05:00.000Z',
    });

    const user = userEvent.setup();
    renderNotes('/notes/n1');

    // Verify Markdown preview renders heading and neutralizes <script>
    const preview = await screen.findByTestId('markdown-preview');
    expect(preview.querySelector('h1')).toHaveTextContent('Plan');
    expect(preview.querySelector('script')).toBeNull();

    // Edit content and wait for debounced autosave sending expected_version
    const textarea = screen.getByLabelText(/contenido markdown de la nota/i);
    await user.type(textarea, '\nNueva línea');

    await waitFor(
      () => {
        expect(patchSpy).toHaveBeenCalledWith(
          '/notes/n1',
          expect.objectContaining({
            content: expect.stringContaining('Nueva línea'),
            expected_version: 1,
          })
        );
      },
      { timeout: 2500 }
    );

    // Add a tag with Enter
    const tagInput = screen.getByLabelText(/añadir etiqueta/i);
    await user.type(tagInput, 'nexxa{Enter}');
    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledWith(
        '/notes/n1',
        expect.objectContaining({ tags: ['personal', 'nexxa'] })
      );
    });

    // Pin note
    await user.click(screen.getByRole('button', { name: /fijar nota/i }));
    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledWith('/notes/n1', expect.objectContaining({ is_pinned: true }));
    });

    // Date filter sends date_from
    await user.click(screen.getByRole('button', { name: /filtrar notas por fecha/i }));
    await user.type(screen.getByLabelText(/desde/i), '2026-12-01');
    await waitFor(() => {
      const urls = getSpy.mock.calls.map((c) => c[0]);
      expect(urls.some((u) => u.includes('/notes?') && u.includes('date_from=2026-12-01'))).toBe(true);
    });
  });

  it('requires explicit confirmation modal before deleting a note', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [] };
      if (path === '/notes/n1') {
        return {
          id: 'n1',
          title: 'Nota importante',
          content: 'No borrar por accidente',
          is_pinned: false,
          tags: [],
          version: 1,
          created_at: '2026-12-08T10:00:00.000Z',
          updated_at: '2026-12-08T10:00:00.000Z',
        };
      }
      return { items: [], total: 0, limit: 100, offset: 0 };
    });
    const deleteSpy = vi.spyOn(apiClient, 'delete').mockResolvedValue(undefined);

    const user = userEvent.setup();
    renderNotes('/notes/n1');

    expect(await screen.findByDisplayValue('Nota importante')).toBeInTheDocument();

    // Clicking toolbar delete opens confirmation modal without deleting yet
    await user.click(screen.getByRole('button', { name: /eliminar nota/i }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText(/¿eliminar esta nota\?/i)).toBeInTheDocument();
    expect(deleteSpy).not.toHaveBeenCalled();

    // Confirming inside modal sends DELETE
    await user.click(within(dialog).getByRole('button', { name: /eliminar nota/i }));
    await waitFor(() => {
      expect(deleteSpy).toHaveBeenCalledWith('/notes/n1');
    });
  });

  it('auto-syncs clean notes on SSE note.updated and opens 3-option conflict dialog when local edits are dirty', async () => {
    const rt = createMockRealtime();
    let serverVersion = 1;
    let serverContent = 'Versión inicial';

    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [] };
      if (path === '/notes/n1') {
        return {
          id: 'n1',
          title: 'Compartida',
          content: serverContent,
          is_pinned: false,
          tags: [],
          version: serverVersion,
          created_at: '2026-12-08T10:00:00.000Z',
          updated_at: '2026-12-08T10:00:00.000Z',
        };
      }
      return { items: [], total: 0, limit: 100, offset: 0 };
    });

    const user = userEvent.setup();
    renderNotes('/notes/n1', rt.value);

    const textarea = await screen.findByLabelText(/contenido markdown de la nota/i);
    expect(textarea).toHaveValue('Versión inicial');

    // Clean state -> remote SSE update reloads content seamlessly
    serverVersion = 2;
    serverContent = 'Actualizada en remoto';
    act(() => {
      rt.emit('note.updated', { note_id: 'n1', version: 2 });
    });

    await waitFor(() => {
      expect(textarea).toHaveValue('Actualizada en remoto');
    });

    // Make local dirty edit -> remote SSE update opens 3-option conflict modal without losing local edits
    await user.type(textarea, ' + local');
    serverVersion = 3;
    serverContent = 'Otra edición remota';
    act(() => {
      rt.emit('note.updated', { note_id: 'n1', version: 3 });
    });

    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByRole('heading', { name: /modificada desde otro dispositivo/i })).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: /cargar la versión más reciente/i })).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: /guardar mi versión como nota nueva/i })).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: /sobrescribir con mi versión/i })).toBeInTheDocument();
  });

  it('pauses live Markdown preview automatically for large notes (>500KB) and flushes dirty edits before note switch without leaking onto target note', async () => {
    const bigBody = 'A'.repeat(LARGE_NOTE_THRESHOLD + 200);
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [] };
      if (path === '/notes/big') {
        return {
          id: 'big',
          title: 'Nota gigante',
          content: bigBody,
          is_pinned: false,
          tags: [],
          version: 1,
          created_at: '2026-12-08T10:00:00.000Z',
          updated_at: '2026-12-08T10:00:00.000Z',
        };
      }
      if (path === '/notes/n2') {
        return {
          id: 'n2',
          title: 'Segunda nota',
          content: 'Corta',
          is_pinned: false,
          tags: [],
          version: 1,
          created_at: '2026-12-08T10:00:00.000Z',
          updated_at: '2026-12-08T10:00:00.000Z',
        };
      }
      return {
        items: [
          {
            id: 'big',
            title: 'Nota gigante',
            excerpt: 'AAAA',
            is_pinned: false,
            tags: [],
            created_at: '2026-12-08T10:00:00.000Z',
            updated_at: '2026-12-08T10:00:00.000Z',
          },
          {
            id: 'n2',
            title: 'Segunda nota',
            excerpt: 'Corta',
            is_pinned: false,
            tags: [],
            created_at: '2026-12-08T10:00:00.000Z',
            updated_at: '2026-12-08T10:00:00.000Z',
          },
        ],
        total: 2,
        limit: 100,
        offset: 0,
      };
    });
    const patchSpy = vi.spyOn(apiClient, 'patch').mockResolvedValue({
      id: 'big',
      title: 'Nota gigante X',
      content: bigBody,
      is_pinned: false,
      tags: [],
      version: 2,
      created_at: '2026-12-08T10:00:00.000Z',
      updated_at: '2026-12-08T10:05:00.000Z',
    });

    const user = userEvent.setup();
    renderNotes('/notes/big');

    expect(await screen.findByTestId('large-note-notice')).toBeInTheDocument();
    expect(screen.queryByTestId('markdown-preview')).not.toBeInTheDocument();

    // Edit title of big note, then immediately switch to n2 before debounce fires
    const titleInput = screen.getByLabelText(/título de la nota/i);
    await user.type(titleInput, ' X');
    await user.click(screen.getByText('Segunda nota'));

    // Flushes 'big' BEFORE switching to 'n2'
    expect(await screen.findByDisplayValue('Segunda nota')).toBeInTheDocument();
    expect(patchSpy).toHaveBeenCalledTimes(1);
    expect(patchSpy).toHaveBeenCalledWith(
      '/notes/big',
      expect.objectContaining({ title: 'Nota gigante X' })
    );

    // Wait briefly to confirm debounced autosave was cleared and never fires onto 'n2'
    await new Promise((r) => setTimeout(r, 950));
    expect(patchSpy).toHaveBeenCalledTimes(1);
    expect(patchSpy).not.toHaveBeenCalledWith('/notes/n2', expect.anything());
  });

  it('strips Markdown syntax and HTML tags in unopened note list previews', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [] };
      return {
        items: [
          {
            id: 'n2',
            title: 'Nota cerrada',
            excerpt: '# Encabezado **hola** _mundo_ `codigo` [link](https://example.com)',
            is_pinned: false,
            tags: [],
            created_at: '2026-12-08T10:00:00.000Z',
            updated_at: '2026-12-08T10:00:00.000Z',
          },
        ],
        total: 1,
        limit: 100,
        offset: 0,
      };
    });

    renderNotes('/notes');

    expect(await screen.findByText('Nota cerrada')).toBeInTheDocument();
    expect(screen.getByText('Encabezado hola mundo codigo link')).toBeInTheDocument();
    expect(screen.queryByText(/\*\*hola\*\*/)).not.toBeInTheDocument();
  });

  it('toggles expand/collapse mode to hide/show notes sidebar and expand editor + preview to full width', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [] };
      if (path === '/notes/n1') {
        return {
          id: 'n1',
          title: 'Nota expandible',
          content: '# Encabezado\n\nTexto de prueba',
          is_pinned: false,
          tags: [],
          version: 1,
          created_at: '2026-12-08T10:00:00.000Z',
          updated_at: '2026-12-08T10:00:00.000Z',
        };
      }
      return {
        items: [
          {
            id: 'n1',
            title: 'Nota expandible',
            excerpt: 'Encabezado Texto de prueba',
            is_pinned: false,
            tags: [],
            created_at: '2026-12-08T10:00:00.000Z',
            updated_at: '2026-12-08T10:00:00.000Z',
          },
        ],
        total: 1,
        limit: 100,
        offset: 0,
      };
    });

    const user = userEvent.setup();
    renderNotes('/notes/n1');

    expect(await screen.findByDisplayValue('Nota expandible')).toBeInTheDocument();
    expect(screen.getByTestId('notes-list-pane')).toBeInTheDocument();
    const editorPane = screen.getByTestId('notes-editor-pane');
    expect(editorPane.className).toContain('lg:col-span-8');
    expect(editorPane.className).not.toContain('lg:col-span-12');

    // Expand editor + preview
    const expandBtn = screen.getByRole('button', { name: /expandir editor/i });
    expect(expandBtn).toHaveAttribute('aria-pressed', 'false');
    await user.click(expandBtn);

    expect(screen.queryByTestId('notes-list-pane')).not.toBeInTheDocument();
    expect(editorPane.className).toContain('lg:col-span-12');
    expect(editorPane.className).not.toContain('lg:col-span-8');
    expect(screen.getByTestId('markdown-preview')).toBeInTheDocument();

    // Collapse back to sidebar + editor layout
    const collapseBtn = screen.getByRole('button', { name: /contraer editor/i });
    expect(collapseBtn).toHaveAttribute('aria-pressed', 'true');
    await user.click(collapseBtn);

    expect(screen.getByTestId('notes-list-pane')).toBeInTheDocument();
    expect(editorPane.className).toContain('lg:col-span-8');
    expect(editorPane.className).not.toContain('lg:col-span-12');
  });

  it('renders NotesPage labels and editor controls in English when locale is en_US', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [] };
      if (path === '/notes/n1') {
        return {
          id: 'n1',
          title: 'English Note',
          content: 'Hello world',
          is_pinned: false,
          tags: [],
          version: 1,
          created_at: '2026-12-08T10:00:00.000Z',
          updated_at: '2026-12-08T10:00:00.000Z',
        };
      }
      return { items: [], total: 0, limit: 100, offset: 0 };
    });

    const router = createMemoryRouter(
      [{ path: '/notes/:noteId', element: <NotesPage /> }],
      { initialEntries: ['/notes/n1'] }
    );
    render(
      <I18nProvider initialLocale="en_US">
        <ToastProvider>
          <RouterProvider router={router} />
        </ToastProvider>
      </I18nProvider>
    );

    expect(await screen.findByRole('heading', { name: 'Notes' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /new note/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /expand editor/i })).toBeInTheDocument();
    expect(screen.getByLabelText(/note markdown content/i)).toBeInTheDocument();
  });

  it('paginates notes beyond 100 items with Load more, deduplicates by id, preserves loaded window on SSE refresh, and resets offset on filter change', async () => {
    const allNotes = Array.from({ length: 120 }, (_, i) => ({
      id: `note-${i + 1}`,
      title: `Nota #${i + 1}`,
      excerpt: `Contenido ${i + 1}`,
      is_pinned: false,
      tags: i % 2 === 0 ? ['trabajo'] : ['personal'],
      version: 1,
      created_at: '2026-12-08T10:00:00.000Z',
      updated_at: '2026-12-08T10:00:00.000Z',
    }));

    const rt = createMockRealtime();
    const getSpy = vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') {
        return {
          items: [
            { tag: 'trabajo', count: 60 },
            { tag: 'personal', count: 60 },
          ],
        };
      }
      if (path.startsWith('/notes?')) {
        const qs = new URLSearchParams(path.split('?')[1] ?? '');
        const tag = qs.get('tag');
        const limit = Number.parseInt(qs.get('limit') ?? String(NOTES_PAGE_SIZE), 10);
        const offset = Number.parseInt(qs.get('offset') ?? '0', 10);
        const pool = tag ? allNotes.filter((n) => n.tags.includes(tag)) : allNotes;
        let slice = pool.slice(offset, offset + limit);
        // Simulate an overlapping item on page 2 to verify deduplication by id
        if (!tag && offset === 50 && slice.length > 0) {
          slice = [pool[49], ...slice];
        }
        return {
          items: slice,
          total: pool.length,
          limit,
          offset,
        };
      }
      return { items: [], total: 0, limit: NOTES_PAGE_SIZE, offset: 0 };
    });

    const user = userEvent.setup();
    renderNotes('/notes', rt.value);

    // Page 1: 50 of 120
    expect(await screen.findByText('Nota #1')).toBeInTheDocument();
    expect(screen.getByText('Nota #50')).toBeInTheDocument();
    expect(screen.queryByText('Nota #51')).not.toBeInTheDocument();
    const footer = screen.getByTestId('notes-pagination-footer');
    expect(footer).toHaveTextContent(/mostrando 50 de 120 notas/i);

    const loadMoreBtn = within(footer).getByRole('button', { name: /cargar más/i });
    expect(loadMoreBtn).toBeInTheDocument();

    // Load page 2 -> 100 of 120 (deduplicates overlapping Nota #50)
    await user.click(loadMoreBtn);
    expect(await screen.findByText('Nota #100')).toBeInTheDocument();
    expect(screen.getAllByText('Nota #50')).toHaveLength(1);
    expect(screen.getByTestId('notes-pagination-footer')).toHaveTextContent(/mostrando 100 de 120 notas/i);

    // Load page 3 -> all 120 notes including #101..#120, Load more button disappears
    await user.click(within(screen.getByTestId('notes-pagination-footer')).getByRole('button', { name: /cargar más/i }));
    expect(await screen.findByText('Nota #101')).toBeInTheDocument();
    expect(screen.getByText('Nota #120')).toBeInTheDocument();
    expect(screen.getByTestId('notes-pagination-footer')).toHaveTextContent(/mostrando 120 de 120 notas/i);
    expect(within(screen.getByTestId('notes-pagination-footer')).queryByRole('button', { name: /cargar más/i })).not.toBeInTheDocument();

    // Silent SSE refresh preserves all 120 loaded notes (limit=120, offset=0)
    act(() => {
      rt.emit('note.updated', { note_id: 'note-1', version: 2 });
    });

    await waitFor(() => {
      const urls = getSpy.mock.calls.map((c) => c[0]);
      expect(urls.some((u) => u === '/notes?limit=120&offset=0')).toBe(true);
    });
    expect(screen.getByText('Nota #120')).toBeInTheDocument();

    // Switching tag filter resets pagination back to offset=0, limit=50
    await user.click(screen.getByText('#trabajo (60)'));

    await waitFor(() => {
      const urls = getSpy.mock.calls.map((c) => c[0]);
      expect(urls.some((u) => u === '/notes?tag=trabajo&limit=50&offset=0')).toBe(true);
    });
    const filteredFooter = await screen.findByTestId('notes-pagination-footer');
    expect(filteredFooter).toHaveTextContent(/mostrando 50 de 60 notas/i);
    expect(within(filteredFooter).getByRole('button', { name: /cargar más/i })).toBeInTheDocument();
  }, 15_000);

  it('stays on active note showing error or 409 conflict when flush fails on note switch or external navigation', async () => {
    const note1 = {
      id: 'n1',
      title: 'Nota uno',
      content: 'Contenido uno',
      is_pinned: false,
      tags: [],
      version: 1,
      created_at: '2026-12-08T10:00:00.000Z',
      updated_at: '2026-12-08T10:00:00.000Z',
    };
    const note2 = {
      id: 'n2',
      title: 'Nota dos',
      content: 'Contenido dos',
      is_pinned: false,
      tags: [],
      version: 1,
      created_at: '2026-12-08T10:00:00.000Z',
      updated_at: '2026-12-08T10:00:00.000Z',
    };

    const getSpy = vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [] };
      if (path === '/notes/n1') return note1;
      if (path === '/notes/n2') return note2;
      return {
        items: [
          { ...note1, excerpt: note1.content },
          { ...note2, excerpt: note2.content },
        ],
        total: 2,
        limit: 50,
        offset: 0,
      };
    });

    const patchSpy = vi
      .spyOn(apiClient, 'patch')
      .mockRejectedValueOnce(new ApiError(500, 'SAVE_ERROR', 'Fallo guardando en disco.'))
      .mockRejectedValueOnce(new ApiError(409, 'CONFLICT_MODIFIED', 'Conflicto de versión.'))
      .mockResolvedValueOnce({
        ...note1,
        content: 'Contenido uno editado',
        version: 2,
        updated_at: '2026-12-08T10:05:00.000Z',
      });

    const user = userEvent.setup();
    const router = createMemoryRouter(
      [
        {
          element: (
            <>
              <nav>
                <Link to="/files">Ir a Archivos</Link>
              </nav>
              <Outlet />
            </>
          ),
          children: [
            { path: '/notes', element: <NotesPage /> },
            { path: '/notes/:noteId', element: <NotesPage /> },
            { path: '/files', element: <div>Files Destination</div> },
          ],
        },
      ],
      { initialEntries: ['/notes/n1'] }
    );
    render(
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    );

    const textarea = await screen.findByLabelText(/contenido markdown de la nota/i);
    await user.type(textarea, ' editado');

    // 1. Switching to n2 when PATCH fails with 500 keeps user on n1 and shows error toast
    await user.click(screen.getByText('Nota dos'));
    expect(await screen.findByText('Fallo guardando en disco.')).toBeInTheDocument();
    expect(screen.getByDisplayValue('Nota uno')).toBeInTheDocument();
    expect(textarea).toHaveValue('Contenido uno editado');
    expect(getSpy).not.toHaveBeenCalledWith('/notes/n2');

    // 2. Switching to n2 when PATCH returns 409 stays on n1 and opens conflict dialog
    await user.click(screen.getByText('Nota dos'));
    const conflictDialog = await screen.findByRole('dialog');
    expect(within(conflictDialog).getByRole('heading', { name: /modificada desde otro dispositivo/i })).toBeInTheDocument();
    expect(screen.getByDisplayValue('Nota uno')).toBeInTheDocument();
    await user.click(within(conflictDialog).getByRole('button', { name: /cerrar/i }));

    // 3. Clicking external route link flushes PATCH first, then navigates when save succeeds
    await user.click(screen.getByRole('link', { name: /ir a archivos/i }));
    expect(await screen.findByText('Files Destination')).toBeInTheDocument();
    expect(patchSpy).toHaveBeenCalledTimes(3);
    expect(patchSpy).toHaveBeenLastCalledWith(
      '/notes/n1',
      expect.objectContaining({ content: 'Contenido uno editado' })
    );
  });

  it('reverts pin, add tag, and remove tag automatically when persistNote fails or returns 409', async () => {
    const noteDetail = {
      id: 'n1',
      title: 'Nota con etiquetas',
      content: 'Texto base',
      is_pinned: false,
      tags: ['trabajo'],
      version: 1,
      created_at: '2026-12-08T10:00:00.000Z',
      updated_at: '2026-12-08T10:00:00.000Z',
    };

    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [{ tag: 'trabajo', count: 1 }] };
      if (path === '/notes/n1') return noteDetail;
      return {
        items: [{ ...noteDetail, excerpt: 'Texto base' }],
        total: 1,
        limit: 50,
        offset: 0,
      };
    });

    vi.spyOn(apiClient, 'patch')
      .mockRejectedValueOnce(new ApiError(500, 'PIN_ERROR', 'Error al fijar nota.'))
      .mockRejectedValueOnce(new ApiError(409, 'CONFLICT_MODIFIED', 'Conflicto agregando etiqueta.'))
      .mockRejectedValueOnce(new ApiError(500, 'TAG_REMOVE_ERROR', 'Error quitando etiqueta.'));

    const user = userEvent.setup();
    renderNotes('/notes/n1');

    expect(await screen.findByDisplayValue('Nota con etiquetas')).toBeInTheDocument();

    // 1. Toggle pin fails with 500 -> reverts back to unpinned ("Fijar nota")
    await user.click(screen.getByRole('button', { name: /^fijar nota$/i }));
    expect(await screen.findByText('Error al fijar nota.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^fijar nota$/i })).toBeInTheDocument();

    // 2. Add tag fails with 409 -> reverts tags (new tag removed) and shows conflict modal
    const tagInput = screen.getByLabelText(/añadir etiqueta/i);
    await user.type(tagInput, 'urgente{Enter}');
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByRole('heading', { name: /modificada desde otro dispositivo/i })).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: /cerrar/i }));
    expect(screen.queryByRole('button', { name: /quitar etiqueta urgente/i })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /quitar etiqueta trabajo/i })).toBeInTheDocument();

    // 3. Remove tag fails with 500 -> restores removed tag chip
    await user.click(screen.getByRole('button', { name: /quitar etiqueta trabajo/i }));
    expect(await screen.findByText('Error quitando etiqueta.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /quitar etiqueta trabajo/i })).toBeInTheDocument();
  });

  it('serializes in-flight autosave with concurrent Ctrl+S, Pin, and Tag edits using the new version without self-409', async () => {
    const noteDetail = {
      id: 'n1',
      title: 'Nota serializada',
      content: 'Base',
      is_pinned: false,
      tags: ['uno'],
      version: 1,
      created_at: '2026-12-08T10:00:00.000Z',
      updated_at: '2026-12-08T10:00:00.000Z',
    };

    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [{ tag: 'uno', count: 1 }] };
      if (path === '/notes/n1') return noteDetail;
      return {
        items: [{ ...noteDetail, excerpt: 'Base' }],
        total: 1,
        limit: 50,
        offset: 0,
      };
    });

    let resolveFirstPatch!: (val: unknown) => void;
    const firstPatchPromise = new Promise((resolve) => {
      resolveFirstPatch = resolve;
    });

    const sentPayloads: Array<Record<string, unknown>> = [];
    const patchSpy = vi.spyOn(apiClient, 'patch').mockImplementation(async (_path, body) => {
      const payload = { ...(body as Record<string, unknown>) };
      sentPayloads.push(payload);
      if (sentPayloads.length === 1) {
        return firstPatchPromise;
      }
      const nextVersion = Number(payload.expected_version ?? 1) + 1;
      return {
        ...noteDetail,
        title: String(payload.title),
        content: String(payload.content),
        tags: payload.tags as string[],
        is_pinned: Boolean(payload.is_pinned),
        version: nextVersion,
        updated_at: `2026-12-08T10:0${nextVersion}:00.000Z`,
      };
    });

    const user = userEvent.setup();
    renderNotes('/notes/n1');

    const textarea = await screen.findByLabelText(/contenido markdown de la nota/i);
    await user.type(textarea, ' + texto');

    // Wait for debounced autosave (#1) to be in flight with expected_version: 1
    await waitFor(
      () => {
        expect(patchSpy).toHaveBeenCalledTimes(1);
      },
      { timeout: 2500 }
    );
    expect(sentPayloads[0]).toMatchObject({
      content: 'Base + texto',
      expected_version: 1,
      expected_updated_at: '2026-12-08T10:00:00.000Z',
    });

    // While autosave #1 is STILL in flight, trigger Pin, Add Tag, and Ctrl+S
    await user.click(screen.getByRole('button', { name: /^fijar nota$/i }));
    const tagInput = screen.getByLabelText(/añadir etiqueta/i);
    await user.type(tagInput, 'dos{Enter}');
    fireEvent.keyDown(window, { key: 's', ctrlKey: true });

    // None of the follow-up writes should have fired in parallel while #1 is in flight!
    expect(patchSpy).toHaveBeenCalledTimes(1);

    // Resolve autosave #1 returning version: 2
    await act(async () => {
      resolveFirstPatch({
        ...noteDetail,
        content: 'Base + texto',
        version: 2,
        updated_at: '2026-12-08T10:02:00.000Z',
      });
      await Promise.resolve();
    });

    // Chained writes execute sequentially with monotonically increasing expected_version (2 -> 3 -> 4)
    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledTimes(4);
    });

    expect(sentPayloads[1]).toMatchObject({
      is_pinned: true,
      expected_version: 2,
      expected_updated_at: '2026-12-08T10:02:00.000Z',
    });
    expect(sentPayloads[2]).toMatchObject({
      is_pinned: true,
      tags: ['uno', 'dos'],
      expected_version: 3,
      expected_updated_at: '2026-12-08T10:03:00.000Z',
    });
    expect(sentPayloads[3]).toMatchObject({
      expected_version: 4,
      expected_updated_at: '2026-12-08T10:04:00.000Z',
    });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('aborts queued chained writes and reverts optimistic pin when the in-flight save fails with a real 409', async () => {
    const noteDetail = {
      id: 'n1',
      title: 'Nota conflicto',
      content: 'Original',
      is_pinned: false,
      tags: [],
      version: 1,
      created_at: '2026-12-08T10:00:00.000Z',
      updated_at: '2026-12-08T10:00:00.000Z',
    };

    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [] };
      if (path === '/notes/n1') return noteDetail;
      return { items: [{ ...noteDetail, excerpt: 'Original' }], total: 1, limit: 50, offset: 0 };
    });

    let rejectFirstPatch!: (err: unknown) => void;
    const firstPatchPromise = new Promise((_resolve, reject) => {
      rejectFirstPatch = reject;
    });

    const patchSpy = vi.spyOn(apiClient, 'patch').mockImplementationOnce(() => firstPatchPromise);

    const user = userEvent.setup();
    renderNotes('/notes/n1');

    const textarea = await screen.findByLabelText(/contenido markdown de la nota/i);
    await user.type(textarea, ' editado');

    await waitFor(
      () => {
        expect(patchSpy).toHaveBeenCalledTimes(1);
      },
      { timeout: 2500 }
    );

    // Click Pin while autosave #1 is still in flight
    await user.click(screen.getByRole('button', { name: /^fijar nota$/i }));
    expect(patchSpy).toHaveBeenCalledTimes(1);

    // Autosave #1 fails with a real 409 conflict
    await act(async () => {
      rejectFirstPatch(new ApiError(409, 'CONFLICT_MODIFIED', 'Editada en otro dispositivo.'));
      await Promise.resolve();
    });

    // Conflict dialog opens, chained Pin PATCH is aborted (still only 1 PATCH), and Pin reverts to unpinned
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByRole('heading', { name: /modificada desde otro dispositivo/i })).toBeInTheDocument();
    expect(patchSpy).toHaveBeenCalledTimes(1);

    await user.click(within(dialog).getByRole('button', { name: /cerrar/i }));
    expect(screen.getByRole('button', { name: /^fijar nota$/i })).toBeInTheDocument();
    expect(screen.getByText(/cambios sin guardar/i)).toBeInTheDocument();
  });

  it('flushes small dirty changes (<= 60 KiB) with keepalive on pagehide and unmount without duplicate PATCH', async () => {
    const noteDetail = {
      id: 'n1',
      title: 'Nota pagehide',
      content: 'Inicial',
      is_pinned: false,
      tags: [],
      version: 1,
      created_at: '2026-12-08T10:00:00.000Z',
      updated_at: '2026-12-08T10:00:00.000Z',
    };

    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [] };
      if (path === '/notes/n1') return noteDetail;
      return { items: [{ ...noteDetail, excerpt: 'Inicial' }], total: 1, limit: 50, offset: 0 };
    });

    const patchSpy = vi.spyOn(apiClient, 'patch').mockResolvedValue({
      ...noteDetail,
      content: 'Inicial + pagehide',
      version: 2,
      updated_at: '2026-12-08T10:05:00.000Z',
    });

    const user = userEvent.setup();
    const { unmount } = renderNotes('/notes/n1');

    const textarea = await screen.findByLabelText(/contenido markdown de la nota/i);
    await user.type(textarea, ' + pagehide');

    // Fire pagehide BEFORE debounce expires, then immediately unmount
    act(() => {
      window.dispatchEvent(new Event('pagehide'));
    });
    unmount();

    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledTimes(1);
    });
    expect(patchSpy).toHaveBeenCalledWith(
      '/notes/n1',
      expect.objectContaining({
        content: 'Inicial + pagehide',
        expected_version: 1,
      }),
      { keepalive: true }
    );
  });

  it('does not use keepalive on pagehide/unmount when dirty note exceeds 60 KiB', async () => {
    const largeContent = 'X'.repeat(80 * 1024);
    const noteDetail = {
      id: 'n-big-exit',
      title: 'Nota grande exit',
      content: largeContent,
      is_pinned: false,
      tags: [],
      version: 1,
      created_at: '2026-12-08T10:00:00.000Z',
      updated_at: '2026-12-08T10:00:00.000Z',
    };

    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [] };
      if (path === '/notes/n-big-exit') return noteDetail;
      return { items: [{ ...noteDetail, excerpt: 'XXX' }], total: 1, limit: 50, offset: 0 };
    });

    const patchSpy = vi.spyOn(apiClient, 'patch').mockResolvedValue({
      ...noteDetail,
      content: `${largeContent}Z`,
      version: 2,
      updated_at: '2026-12-08T10:05:00.000Z',
    });

    const { unmount } = renderNotes('/notes/n-big-exit');
    const textarea = await screen.findByLabelText(/contenido markdown de la nota/i);
    fireEvent.change(textarea, { target: { value: `${largeContent}Z` } });

    act(() => {
      window.dispatchEvent(new Event('pagehide'));
    });
    unmount();

    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledTimes(1);
    });
    // Must NOT pass { keepalive: true } because payload exceeds 60 KiB
    expect(patchSpy).toHaveBeenCalledWith(
      '/notes/n-big-exit',
      expect.objectContaining({
        content: `${largeContent}Z`,
        expected_version: 1,
      })
    );
    expect(patchSpy.mock.calls[0]?.[2]).toBeUndefined();
  });

  it('saves dirty notes > 100 KiB via normal fetch (no keepalive) on useBlocker navigation, blocks until confirmed, and resets on failure preserving content', async () => {
    const content120KiB = 'N'.repeat(120 * 1024);
    const edited120KiB = `${content120KiB}\nFinal paragraph`;
    const noteDetail = {
      id: 'n-120k',
      title: 'Nota de 120 KiB',
      content: content120KiB,
      is_pinned: false,
      tags: [],
      version: 1,
      created_at: '2026-12-08T10:00:00.000Z',
      updated_at: '2026-12-08T10:00:00.000Z',
    };

    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [] };
      if (path === '/notes/n-120k') return noteDetail;
      return { items: [{ ...noteDetail, excerpt: 'NNN' }], total: 1, limit: 50, offset: 0 };
    });

    let resolveSecondPatch!: (value: unknown) => void;
    const secondPatchPromise = new Promise((resolve) => {
      resolveSecondPatch = resolve;
    });

    const patchSpy = vi
      .spyOn(apiClient, 'patch')
      .mockRejectedValueOnce(new ApiError(507, 'STORAGE_QUOTA_EXCEEDED', 'Cuota de almacenamiento llena.'))
      .mockImplementationOnce(() => secondPatchPromise);

    const user = userEvent.setup();
    const router = createMemoryRouter(
      [
        {
          element: (
            <>
              <nav>
                <Link to="/files">Ir a Archivos</Link>
              </nav>
              <Outlet />
            </>
          ),
          children: [
            { path: '/files', element: <div>Files Destination</div> },
            { path: '/notes/:noteId', element: <NotesPage /> },
          ],
        },
      ],
      { initialEntries: ['/files', '/notes/n-120k'], initialIndex: 1 }
    );

    render(
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    );

    const textarea = await screen.findByLabelText(/contenido markdown de la nota/i);
    fireEvent.change(textarea, { target: { value: edited120KiB } });

    // 1. Attempt to navigate away via browser Back (-1) when PATCH fails -> blocker resets, stays on note, shows error toast, preserves 120 KiB content
    await act(async () => {
      await router.navigate(-1);
    });

    expect(await screen.findByText('Cuota de almacenamiento llena.')).toBeInTheDocument();
    expect(router.state.location.pathname).toBe('/notes/n-120k');
    expect(textarea).toHaveValue(edited120KiB);
    expect(patchSpy).toHaveBeenCalledTimes(1);
    expect(patchSpy.mock.calls[0]?.[2]).toBeUndefined();

    // 2. Attempt to navigate via Link -> blocker waits for normal PATCH (no keepalive), does NOT navigate before save resolves
    await user.click(screen.getByRole('link', { name: /ir a archivos/i }));

    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledTimes(2);
    });
    expect(patchSpy).toHaveBeenLastCalledWith(
      '/notes/n-120k',
      expect.objectContaining({
        content: edited120KiB,
        expected_version: 1,
      })
    );
    expect(patchSpy.mock.calls[1]?.[2]).toBeUndefined();
    expect(router.state.location.pathname).toBe('/notes/n-120k');
    expect(screen.queryByText('Files Destination')).not.toBeInTheDocument();

    // 3. Once PATCH confirms save, blocker.proceed() completes navigation cleanly
    await act(async () => {
      resolveSecondPatch({
        ...noteDetail,
        content: edited120KiB,
        version: 2,
        updated_at: '2026-12-08T10:05:00.000Z',
      });
      await Promise.resolve();
    });

    expect(await screen.findByText('Files Destination')).toBeInTheDocument();
    expect(router.state.location.pathname).toBe('/files');
    expect(patchSpy).toHaveBeenCalledTimes(2);
  }, 15_000);

  it('renders external Markdown links with target="_blank" and rel="noopener noreferrer" while keeping hash anchors in-page', async () => {
    const noteDetail = {
      id: 'n-links',
      title: 'Nota con enlaces',
      content: 'Visita [Ejemplo](https://example.com) o salta a [Sección](#seccion).',
      is_pinned: false,
      tags: [],
      version: 1,
      created_at: '2026-12-08T10:00:00.000Z',
      updated_at: '2026-12-08T10:00:00.000Z',
    };

    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [] };
      if (path === '/notes/n-links') return noteDetail;
      return { items: [{ ...noteDetail, excerpt: 'Visita Ejemplo' }], total: 1, limit: 50, offset: 0 };
    });

    renderNotes('/notes/n-links');

    const preview = await screen.findByTestId('markdown-preview');
    const externalLink = within(preview).getByRole('link', { name: 'Ejemplo' });
    expect(externalLink).toHaveAttribute('href', 'https://example.com');
    expect(externalLink).toHaveAttribute('target', '_blank');
    expect(externalLink).toHaveAttribute('rel', 'noopener noreferrer');

    const hashLink = within(preview).getByRole('link', { name: 'Sección' });
    expect(hashLink).toHaveAttribute('href', '#seccion');
    expect(hashLink).not.toHaveAttribute('target');
  });

  it('does not trigger a false conflict when own SSE note.updated arrives while user keeps typing during an in-flight PATCH (with or without origin_client_id)', async () => {
    const rt = createMockRealtime();
    const initialNote = {
      id: 'n-race',
      title: 'Nueva nota',
      content: 'Linea 1',
      is_pinned: false,
      tags: [],
      version: 1,
      created_at: '2026-12-08T10:00:00.000Z',
      updated_at: '2026-12-08T10:00:00.000Z',
    };

    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [] };
      if (path === '/notes/n-race') return initialNote;
      return {
        items: [{ ...initialNote, excerpt: 'Linea 1' }],
        total: 1,
        limit: 50,
        offset: 0,
      };
    });

    let resolveFirstPatch!: (value: unknown) => void;
    let resolveSecondPatch!: (value: unknown) => void;
    let patchCount = 0;

    const patchSpy = vi.spyOn(apiClient, 'patch').mockImplementation(() => {
      patchCount += 1;
      if (patchCount === 1) {
        return new Promise((resolve) => {
          resolveFirstPatch = resolve;
        });
      }
      return new Promise((resolve) => {
        resolveSecondPatch = resolve;
      });
    });

    const user = userEvent.setup();
    renderNotes('/notes/n-race', rt.value);

    const textarea = await screen.findByLabelText(/contenido markdown de la nota/i);
    await user.type(textarea, ' A');

    // Wait for debounced autosave #1 (expected_version: 1) to be in flight
    await waitFor(
      () => {
        expect(patchSpy).toHaveBeenCalledTimes(1);
      },
      { timeout: 2500 }
    );
    expect(patchSpy).toHaveBeenNthCalledWith(
      1,
      '/notes/n-race',
      expect.objectContaining({
        content: 'Linea 1 A',
        expected_version: 1,
      })
    );

    // User keeps typing while PATCH #1 is still in flight -> editor becomes dirty again
    await user.type(textarea, ' B');

    // Server broadcasts our OWN note.updated (v2) over SSE BEFORE PATCH #1's HTTP response resolves
    // (tested WITHOUT origin_client_id to verify client-side defense-in-depth as well)
    act(() => {
      rt.emit('note.updated', { note_id: 'n-race', version: 2 });
    });

    // Must NOT open conflict modal!
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    // Now PATCH #1 resolves with version 2
    await act(async () => {
      resolveFirstPatch({
        ...initialNote,
        content: 'Linea 1 A',
        version: 2,
        updated_at: '2026-12-08T10:01:00.000Z',
      });
      await Promise.resolve();
    });

    // Must STILL have no conflict modal AND must NOT falsely show "Guardado" while " B" is unsaved
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.getByText(/cambios sin guardar/i)).toBeInTheDocument();

    // Debounced autosave #2 MUST still fire (was not cancelled) with expected_version: 2
    await waitFor(
      () => {
        expect(patchSpy).toHaveBeenCalledTimes(2);
      },
      { timeout: 2500 }
    );
    expect(patchSpy).toHaveBeenNthCalledWith(
      2,
      '/notes/n-race',
      expect.objectContaining({
        content: 'Linea 1 A B',
        expected_version: 2,
      })
    );

    // Own SSE with origin_client_id arriving during PATCH #2 is also ignored
    act(() => {
      rt.emit('note.updated', {
        note_id: 'n-race',
        version: 3,
        origin_client_id: apiClient.getClientId(),
      });
    });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    await act(async () => {
      resolveSecondPatch({
        ...initialNote,
        content: 'Linea 1 A B',
        version: 3,
        updated_at: '2026-12-08T10:02:00.000Z',
      });
      await Promise.resolve();
    });

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.getByText(/^guardado$/i)).toBeInTheDocument();
  });

  it('still opens conflict modal when a genuine remote version > our resolved PATCH version arrives while PATCH is in flight', async () => {
    const rt = createMockRealtime();
    const initialNote = {
      id: 'n-real-conflict',
      title: 'Compartida',
      content: 'Base',
      is_pinned: false,
      tags: [],
      version: 1,
      created_at: '2026-12-08T10:00:00.000Z',
      updated_at: '2026-12-08T10:00:00.000Z',
    };

    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [] };
      if (path === '/notes/n-real-conflict') return initialNote;
      return { items: [{ ...initialNote, excerpt: 'Base' }], total: 1, limit: 50, offset: 0 };
    });

    let resolveFirstPatch!: (value: unknown) => void;
    const patchSpy = vi.spyOn(apiClient, 'patch').mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveFirstPatch = resolve;
        })
    );

    const user = userEvent.setup();
    renderNotes('/notes/n-real-conflict', rt.value);

    const textarea = await screen.findByLabelText(/contenido markdown de la nota/i);
    await user.type(textarea, ' local1');

    await waitFor(
      () => {
        expect(patchSpy).toHaveBeenCalledTimes(1);
      },
      { timeout: 2500 }
    );

    // User types more locally while PATCH #1 (v1 -> v2) is in flight
    await user.type(textarea, ' local2');

    // Another device saves v3 before PATCH #1's response returns
    act(() => {
      rt.emit('note.updated', {
        note_id: 'n-real-conflict',
        version: 3,
        origin_client_id: 'other-device-client',
      });
    });

    await act(async () => {
      resolveFirstPatch({
        ...initialNote,
        content: 'Base local1',
        version: 2,
        updated_at: '2026-12-08T10:01:00.000Z',
      });
      await Promise.resolve();
    });

    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByRole('heading', { name: /modificada desde otro dispositivo/i })).toBeInTheDocument();
  });

  it('does not show a false "deleted from another device" toast when own SSE note.deleted arrives before DELETE resolves', async () => {
    const rt = createMockRealtime();
    const initialNote = {
      id: 'n-self-del',
      title: 'Para borrar',
      content: 'Hola',
      is_pinned: false,
      tags: [],
      version: 1,
      created_at: '2026-12-08T10:00:00.000Z',
      updated_at: '2026-12-08T10:00:00.000Z',
    };

    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') return { items: [] };
      if (path === '/notes/n-self-del') return initialNote;
      return { items: [{ ...initialNote, excerpt: 'Hola' }], total: 1, limit: 50, offset: 0 };
    });

    let resolveDelete!: () => void;
    vi.spyOn(apiClient, 'delete').mockImplementation(
      () =>
        new Promise<void>((resolve) => {
          resolveDelete = resolve;
        })
    );

    const user = userEvent.setup();
    renderNotes('/notes/n-self-del', rt.value);

    await screen.findByLabelText(/contenido markdown de la nota/i);
    await user.click(screen.getByRole('button', { name: /eliminar nota/i }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: /eliminar nota/i }));

    // Own note.deleted SSE arrives BEFORE DELETE HTTP 204 returns
    act(() => {
      rt.emit('note.deleted', { note_id: 'n-self-del' });
    });

    expect(screen.queryByText(/eliminada desde otro dispositivo/i)).not.toBeInTheDocument();

    await act(async () => {
      resolveDelete();
      await Promise.resolve();
    });

    expect(await screen.findByText(/nota enviada a la papelera/i)).toBeInTheDocument();
    expect(screen.queryByText(/eliminada desde otro dispositivo/i)).not.toBeInTheDocument();
  });
});
