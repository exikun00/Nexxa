import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { FilesPage, INTERNAL_DRAG_MIME } from '../FilesPage';
import { ToastProvider } from '../../../components/ui/Toast';
import { FileClipboardProvider } from '../../../hooks/useFileClipboard';
import { FileHistoryProvider } from '../../../hooks/useFileHistory';
import { I18nProvider } from '../../../i18n';
import { UploadProvider } from '../../../hooks/useUploads';
import { apiClient, ApiError } from '../../../api/apiClient';
import * as filesApi from '../filesApi';
import { dispatchFilesRealtimeEvent } from '../filesApi';

const mockContents = {
  folder: null,
  breadcrumbs: [{ id: 'f-root', name: 'Trabajo' }],
  folders: [
    {
      id: 'f-sub',
      parent_id: null,
      name: 'Proyectos',
      created_at: '2026-12-08T10:00:00Z',
      updated_at: '2026-12-08T10:00:00Z',
    },
  ],
  files: [
    {
      id: 'file-txt',
      folder_id: null,
      name: 'notas.txt',
      mime_type: 'text/plain; charset=utf-8',
      size_bytes: 120,
      sha256: 'abc1234567890abcdef1234567890abcdef',
      is_plain_text: true,
      is_previewable: false,
      has_thumbnail: false,
      thumbnail_version: 0,
      created_at: '2026-12-08T10:00:00Z',
      updated_at: '2026-12-08T12:30:00Z',
    },
    {
      id: 'file-mp3',
      folder_id: null,
      name: 'cancion.mp3',
      mime_type: 'audio/mpeg',
      size_bytes: 4096,
      sha256: 'def1234567890abcdef1234567890abcdef',
      is_plain_text: false,
      is_previewable: true,
      has_thumbnail: false,
      thumbnail_version: 0,
      created_at: '2026-12-08T10:00:00Z',
      updated_at: '2026-12-08T11:00:00Z',
    },
    {
      id: 'file-json',
      folder_id: null,
      name: 'config.json',
      mime_type: 'application/json',
      size_bytes: 512,
      sha256: '9991234567890abcdef1234567890abcdef',
      is_plain_text: true,
      is_previewable: false,
      has_thumbnail: false,
      thumbnail_version: 0,
      created_at: '2026-12-08T10:00:00Z',
      updated_at: '2026-12-08T13:00:00Z',
    },
  ],
};

function renderFilesPage(options?: { withHistory?: boolean; locale?: string }) {
  const routes = (
    <Routes>
      <Route path="/files" element={<FilesPage />} />
      <Route path="/files/folder/:folderId" element={<FilesPage />} />
      <Route path="/files/edit/:fileId" element={<div>Editor Route</div>} />
    </Routes>
  );
  const content = options?.withHistory ? <FileHistoryProvider userId="test-user">{routes}</FileHistoryProvider> : routes;
  const wrapped = options?.locale ? <I18nProvider initialLocale={options.locale}>{content}</I18nProvider> : content;
  return render(
    <MemoryRouter initialEntries={['/files']}>
      <ToastProvider>
        <FileClipboardProvider>{wrapped}</FileClipboardProvider>
      </ToastProvider>
    </MemoryRouter>
  );
}

describe('FilesPage (Square Cards, Floating Info Panel, Mobile Toolbar, Selection, Drag & Uploads)', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    window.sessionStorage.clear();
    window.localStorage.clear();
  });

  afterEach(() => {
    vi.restoreAllMocks();
    window.sessionStorage.clear();
    window.localStorage.clear();
  });

  it('renders strictly square clean file cards (no size/date/kebab), removes static toolbar info button, and opens floating/overlay FileInfoPanel from SelectionActionBar', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path.startsWith('/folders/tree')) {
        return { items: mockContents.folders };
      }
      if (path.startsWith('/storage/stats')) {
        return {
          files: { max_bytes: 1000, used_bytes: 100, remaining_bytes: 900, usage_percent: 10, over_quota: false, uploads_disabled: false },
          categories: { images_bytes: 0, videos_bytes: 0, text_bytes: 100, other_bytes: 0 },
          thumbnails: { max_bytes: 100, used_bytes: 0, remaining_bytes: 100, threshold_percent: 90, threshold_reached: false, disabled: false },
        };
      }
      return mockContents;
    });

    const user = userEvent.setup();
    renderFilesPage();

    expect(await screen.findByText('notas.txt')).toBeInTheDocument();
    expect(screen.getByText('cancion.mp3')).toBeInTheDocument();
    expect(screen.getByText('config.json')).toBeInTheDocument();
    expect(screen.getByText('Proyectos')).toBeInTheDocument();

    // File cards are strictly square (aspect-square) and omit size, date/time, and kebab buttons
    const fileCards = screen.getAllByTestId('file-card');
    expect(fileCards).toHaveLength(3);
    for (const card of fileCards) {
      expect(card.className).toContain('aspect-square');
      expect(within(card).queryByRole('button')).not.toBeInTheDocument();
    }

    const workspace = screen.getByTestId('files-workspace');
    expect(within(workspace).queryByText('120 B')).not.toBeInTheDocument();
    expect(within(workspace).queryByText('4.00 KB')).not.toBeInTheDocument();

    // Folder cards keep their compact horizontal format (NOT aspect-square)
    const folderCard = screen.getByTestId('folder-card');
    expect(folderCard.className).not.toContain('aspect-square');

    // Global toolbar Info button must NOT exist when nothing is selected
    expect(screen.queryByRole('button', { name: /información/i })).not.toBeInTheDocument();

    // Mobile toolbar structure: Row 1 has search + view toggles, Row 2 has filters in flex-nowrap
    const searchViewRow = screen.getByTestId('files-search-view-row');
    expect(within(searchViewRow).getByLabelText(/filtrar archivos/i)).toBeInTheDocument();
    expect(within(searchViewRow).getByRole('button', { name: /vista lista/i })).toBeInTheDocument();
    expect(within(searchViewRow).getByRole('button', { name: /vista cuadrícula/i })).toBeInTheDocument();

    const filtersRow = screen.getByTestId('files-filters-row');
    expect(filtersRow.className).toContain('flex-nowrap');
    expect(within(filtersRow).getByLabelText(/ordenar por/i)).toBeInTheDocument();
    expect(within(filtersRow).getByLabelText(/filtrar por tipo/i)).toBeInTheDocument();
    expect(within(filtersRow).getByRole('button', { name: /filtros/i })).toBeInTheDocument();

    // Single click selects file -> SelectionActionBar exposes "Información" button
    await user.click(screen.getByText('notas.txt'));
    const bar = await screen.findByTestId('floating-selection-bar');
    await user.click(within(bar).getByRole('button', { name: /información/i }));

    // FileInfoPanel opens as fixed floating panel on desktop & fixed sheet overlay on mobile (zero grid reflow)
    const infoPanel = await screen.findByRole('complementary', { name: /información del archivo/i });
    expect(infoPanel.className).toContain('fixed');
    expect(infoPanel.className).toContain('lg:right-4');
    expect(screen.getByTestId('file-info-backdrop').className).toContain('lg:hidden');

    // Clean metadata: human Spanish type, size, single upload date (no duplicate "Subida"+"Fecha de creación")
    expect(within(infoPanel).getByText('notas.txt')).toBeInTheDocument();
    expect(within(infoPanel).getByText('Documento de texto')).toBeInTheDocument();
    expect(within(infoPanel).getByText('120 B')).toBeInTheDocument();
    expect(within(infoPanel).getByText(/^fecha de subida$/i)).toBeInTheDocument();
    expect(within(infoPanel).queryByText(/^subida$/i)).not.toBeInTheDocument();
    expect(within(infoPanel).queryByText(/^fecha de creación$/i)).not.toBeInTheDocument();
    expect(within(infoPanel).getByText(/^última modificación$/i)).toBeInTheDocument();

    // Right-click on plain-text file shows "Abrir en editor"
    fireEvent.contextMenu(within(workspace).getByText('notas.txt'));
    const txtMenu = await screen.findByRole('menu');
    expect(within(txtMenu).getByRole('menuitem', { name: /abrir en editor/i })).toBeInTheDocument();
    expect(within(txtMenu).getByRole('menuitem', { name: /copiar a/i })).toBeInTheDocument();

    // Right-click on previewable binary shows "Previsualizar" and NOT "Abrir en editor"
    fireEvent.contextMenu(within(workspace).getByText('cancion.mp3'));
    const mp3Menu = await screen.findByRole('menu');
    expect(within(mp3Menu).getByRole('menuitem', { name: /previsualizar/i })).toBeInTheDocument();
    expect(within(mp3Menu).queryByRole('menuitem', { name: /abrir en editor/i })).not.toBeInTheDocument();

    // Switching to List view also omits file size and date/time columns
    await user.click(screen.getByRole('button', { name: /vista lista/i }));
    expect(within(workspace).queryByText('120 B')).not.toBeInTheDocument();
    expect(within(workspace).queryByText(/última modificación/i)).not.toBeInTheDocument();
  });

  it('updates FileCard live with authenticated thumbnail on SSE thumbnail.ready without reloading folder contents', async () => {
    let folderGetCount = 0;
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path.startsWith('/storage/stats')) {
        return {
          files: { max_bytes: 1000, used_bytes: 1200, remaining_bytes: 0, usage_percent: 120, over_quota: true, uploads_disabled: true },
          categories: { images_bytes: 1200, videos_bytes: 0, text_bytes: 0, other_bytes: 0 },
          thumbnails: { max_bytes: 100, used_bytes: 0, remaining_bytes: 100, threshold_percent: 90, threshold_reached: false, disabled: false },
        };
      }
      folderGetCount += 1;
      return {
        ...mockContents,
        files: [
          {
            id: 'file-jpg',
            folder_id: null,
            name: 'paisaje.jpg',
            mime_type: 'image/jpeg',
            size_bytes: 2048,
            sha256: 'img123',
            is_plain_text: false,
            is_previewable: true,
            has_thumbnail: false,
            thumbnail_version: 0,
            created_at: '2026-12-11T10:00:00Z',
            updated_at: '2026-12-11T10:00:00Z',
          },
        ],
      };
    });

    const fetchRawSpy = vi.spyOn(apiClient, 'fetchRaw').mockResolvedValue(
      new Response(new Blob(['jpeg-bytes'], { type: 'image/jpeg' }), { status: 200 })
    );
    if (!URL.createObjectURL) {
      URL.createObjectURL = vi.fn(() => 'blob:thumb-v2');
    } else {
      vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:thumb-v2');
    }
    if (!URL.revokeObjectURL) {
      URL.revokeObjectURL = vi.fn();
    } else {
      vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
    }

    renderFilesPage();

    const card = await screen.findByTestId('file-card');
    expect(within(card).getByText('paisaje.jpg')).toBeInTheDocument();
    expect(card.querySelector('img')).toBeNull();
    expect(within(card).getByTestId('file-type-icon')).toBeInTheDocument();

    // Over-quota warning banner is rendered with warning only (no remediation suggestions)
    const overQuotaBanner = await screen.findByTestId('storage-over-quota-banner');
    expect(overQuotaBanner).toHaveTextContent(/superado el límite configurado/i);
    expect(overQuotaBanner.textContent).not.toMatch(/borra|elimina|vacía/i);

    const getsBeforeSse = folderGetCount;

    // Emit SSE thumbnail.ready event -> card fetches thumbnail and renders <img> without folder reload
    act(() => {
      dispatchFilesRealtimeEvent('thumbnail.ready', { file_id: 'file-jpg', version: 2 });
    });

    await waitFor(() => {
      expect(fetchRawSpy).toHaveBeenCalledWith(
        '/files/file-jpg/thumbnail?v=2',
        expect.objectContaining({ signal: expect.any(AbortSignal) })
      );
      const img = card.querySelector('img');
      expect(img).not.toBeNull();
      expect(img?.getAttribute('src')).toBe('blob:thumb-v2');
    });

    expect(folderGetCount).toBe(getsBeforeSse);
  });

  it('supports copy via FolderPickerModal with inline folder creation, double-click open, and delete confirmation via Del key', async () => {
    const foldersTree = [...mockContents.folders];
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path.startsWith('/folders/tree')) {
        return { items: foldersTree };
      }
      return mockContents;
    });
    const postSpy = vi.spyOn(apiClient, 'post').mockImplementation(async (path, body) => {
      if (path === '/folders') {
        const name = (body as { name: string; parent_id: string | null }).name;
        const created = {
          id: 'f-new',
          parent_id: null,
          name,
          created_at: '2026-12-08T14:00:00Z',
          updated_at: '2026-12-08T14:00:00Z',
        };
        foldersTree.push(created);
        return created;
      }
      return {};
    });
    const deleteSpy = vi.spyOn(apiClient, 'delete').mockResolvedValue(undefined);

    const user = userEvent.setup();
    renderFilesPage();

    expect(await screen.findByText('notas.txt')).toBeInTheDocument();

    // Right-click -> Copiar a... -> create new folder inside modal -> Copiar aquí
    fireEvent.contextMenu(screen.getByText('notas.txt'));
    const menu = await screen.findByRole('menu');
    await user.click(within(menu).getByRole('menuitem', { name: /copiar a/i }));

    const dialog = await screen.findByRole('dialog');
    await within(dialog).findByText(/mi espacio \(raíz\)/i);
    await user.click(within(dialog).getByRole('button', { name: /nueva carpeta/i }));
    await user.type(within(dialog).getByLabelText(/nombre de la nueva carpeta/i), 'Respaldo');
    await user.click(within(dialog).getByRole('button', { name: /^crear$/i }));

    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/folders', { name: 'Respaldo', parent_id: null });
    });

    await user.click(within(dialog).getByRole('button', { name: /copiar aquí/i }));
    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/files/file-txt/copy', { target_folder_id: 'f-new' });
    });

    // Select item and press Delete -> must show confirmation modal before calling DELETE
    await user.click(screen.getByText('cancion.mp3'));
    fireEvent.keyDown(window, { key: 'Delete' });

    const confirmDialog = await screen.findByRole('dialog');
    expect(within(confirmDialog).getByRole('heading', { name: /mover a la papelera/i })).toBeInTheDocument();
    expect(deleteSpy).not.toHaveBeenCalled();

    await user.click(within(confirmDialog).getByRole('button', { name: /mover a la papelera/i }));
    await waitFor(() => {
      expect(deleteSpy).toHaveBeenCalledWith('/files/file-mp3');
    });

    // Double-click plain-text file opens editor route
    await user.dblClick(screen.getByText('notas.txt'));
    expect(await screen.findByText('Editor Route')).toBeInTheDocument();
  });

  it('supports Ctrl+Click, Shift+Click, Ctrl+C/Ctrl+V shortcuts, and clears selection when switching Grid/List view', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue(mockContents);
    const postSpy = vi.spyOn(apiClient, 'post').mockResolvedValue({});

    const user = userEvent.setup();
    renderFilesPage();

    expect(await screen.findByText('notas.txt')).toBeInTheDocument();

    // Click first file, Shift+Click third file -> selects range (notas.txt, cancion.mp3, config.json)
    await user.click(screen.getByText('notas.txt'));
    fireEvent.click(screen.getByText('config.json'), { shiftKey: true });

    expect(screen.getByText(/3 seleccionados/i)).toBeInTheDocument();

    // Ctrl+C then Ctrl+V copies all 3 selected items
    fireEvent.keyDown(window, { key: 'c', ctrlKey: true });
    fireEvent.keyDown(window, { key: 'v', ctrlKey: true });

    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/files/file-txt/copy', { target_folder_id: null });
      expect(postSpy).toHaveBeenCalledWith('/files/file-mp3/copy', { target_folder_id: null });
      expect(postSpy).toHaveBeenCalledWith('/files/file-json/copy', { target_folder_id: null });
    });

    // Switching view from Grid to List automatically deselects items (clipboard pill remains)
    await user.click(screen.getByRole('button', { name: /vista lista/i }));
    expect(screen.queryByText(/3 seleccionados/i)).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /deseleccionar/i })).not.toBeInTheDocument();
  });

  it('supports sort, type, and date filters, renders fixed floating selection bar, and preserves native Ctrl+C when UI text is selected', async () => {
    const getSpy = vi.spyOn(apiClient, 'get').mockResolvedValue(mockContents);
    const postSpy = vi.spyOn(apiClient, 'post').mockResolvedValue({});

    const user = userEvent.setup();
    renderFilesPage();

    expect(await screen.findByText('notas.txt')).toBeInTheDocument();

    // Selecting an item renders the fixed floating selection bar (zero vertical shift)
    await user.click(screen.getByText('notas.txt'));
    const bar = await screen.findByTestId('floating-selection-bar');
    expect(bar.className).toContain('fixed');

    // When browser text selection is active, Ctrl+C MUST NOT copy the selected file
    const getSelectionSpy = vi.spyOn(window, 'getSelection').mockReturnValue({
      isCollapsed: false,
      toString: () => 'palabra seleccionada',
    } as unknown as Selection);
    fireEvent.keyDown(window, { key: 'c', ctrlKey: true });
    getSelectionSpy.mockRestore();

    // Clipboard was NOT populated with the file, so Ctrl+V must not call /copy
    fireEvent.keyDown(window, { key: 'v', ctrlKey: true });
    expect(postSpy).not.toHaveBeenCalled();

    // Filter by file extension (MP3) hides TXT and folders
    await user.selectOptions(screen.getByLabelText(/filtrar por tipo/i), 'MP3');
    expect(screen.getByText('cancion.mp3')).toBeInTheDocument();
    expect(screen.queryByText('notas.txt')).not.toBeInTheDocument();
    expect(screen.queryByText('Proyectos')).not.toBeInTheDocument();

    // Sort by updated_desc & apply date range filter -> queries backend /folders with params
    await user.selectOptions(screen.getByLabelText(/ordenar por/i), 'updated_desc');
    await user.click(screen.getByRole('button', { name: /filtros/i }));
    await user.type(screen.getByLabelText(/^desde$/i), '2026-12-01');
    await user.type(screen.getByLabelText(/^hasta$/i), '2026-12-31');

    await waitFor(() => {
      const urls = getSpy.mock.calls.map((c) => c[0]);
      expect(
        urls.some(
          (u) =>
            u.includes('sort=updated_desc') &&
            u.includes('date_from=2026-12-01') &&
            u.includes('date_to=2026-12-31')
        )
      ).toBe(true);
    });
  });

  it('prevents drag flicker on nested dragenter/dragleave, renders pointer-events-none fixed overlay, and ignores drag while preview modal is open', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue(mockContents);
    vi.spyOn(apiClient, 'post').mockResolvedValue({
      ticket: 'mock-audio-ticket',
      expires_in_seconds: 60,
      preview_url: '/api/v1/files/file-2/preview?ticket=mock-audio-ticket',
    });

    const user = userEvent.setup();
    renderFilesPage();

    const workspace = await screen.findByTestId('files-workspace');
    const fileCard = await screen.findByText('notas.txt');

    // Nested dragEnter (root -> child) + dragLeave (child) must keep overlay visible without flicker
    fireEvent.dragEnter(workspace, { dataTransfer: { types: ['Files'] } });
    const overlay = await screen.findByTestId('files-drop-overlay');
    expect(overlay.className).toContain('fixed');
    expect(overlay.className).toContain('inset-0');
    expect(overlay.className).toContain('pointer-events-none');

    fireEvent.dragEnter(fileCard, { dataTransfer: { types: ['Files'] } });
    fireEvent.dragLeave(fileCard, { dataTransfer: { types: ['Files'] } });
    expect(screen.getByTestId('files-drop-overlay')).toBeInTheDocument();

    // Leaving outermost container returns depth to 0 -> hides overlay
    fireEvent.dragLeave(workspace, { dataTransfer: { types: ['Files'] } });
    expect(screen.queryByTestId('files-drop-overlay')).not.toBeInTheDocument();

    // Window blur also clears active drag state
    fireEvent.dragEnter(workspace, { dataTransfer: { types: ['Files'] } });
    expect(screen.getByTestId('files-drop-overlay')).toBeInTheDocument();
    fireEvent.blur(window);
    expect(screen.queryByTestId('files-drop-overlay')).not.toBeInTheDocument();

    // Open BinaryPreviewModal via double-click on cancion.mp3 -> drag must be completely ignored
    await user.dblClick(screen.getByText('cancion.mp3'));
    await screen.findByRole('dialog');

    fireEvent.dragEnter(workspace, { dataTransfer: { types: ['Files'] } });
    expect(screen.queryByTestId('files-drop-overlay')).not.toBeInTheDocument();
  });

  it('offers Subir archivos and Subir carpeta options, uploads folder hierarchy via webkitdirectory, and refreshes silently without unmounting grid', async () => {
    let getCount = 0;
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path.startsWith('/folders')) {
        getCount += 1;
      }
      return mockContents;
    });
    vi.spyOn(window, 'fetch').mockResolvedValue(
      new Response(JSON.stringify({ status: 'ok', max_upload_bytes: 512 * 1024 * 1024 }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    );
    const postSpy = vi.spyOn(apiClient, 'post').mockResolvedValue({
      id: 'dir-vacaciones',
      parent_id: null,
      name: 'Vacaciones',
      created_at: '2026-12-11T00:00:00Z',
      updated_at: '2026-12-11T00:00:00Z',
    });
    const uploadSpy = vi.spyOn(filesApi, 'uploadFileWithProgress').mockImplementation((file, folderId) => ({
      promise: Promise.resolve({
        id: 'file-uploaded-1',
        folder_id: folderId,
        name: file.name,
        mime_type: 'image/jpeg',
        size_bytes: 12,
        sha256: 'abc',
        is_plain_text: false,
        is_previewable: true,
        created_at: '2026-12-11T00:00:00Z',
        updated_at: '2026-12-11T00:00:00Z',
      }),
      abort: vi.fn(),
    }));

    const user = userEvent.setup();
    render(
      <MemoryRouter initialEntries={['/files']}>
        <ToastProvider>
          <UploadProvider>
            <FileClipboardProvider>
              <Routes>
                <Route path="/files" element={<FilesPage />} />
              </Routes>
            </FileClipboardProvider>
          </UploadProvider>
        </ToastProvider>
      </MemoryRouter>
    );

    expect(await screen.findByText('notas.txt')).toBeInTheDocument();
    const initialGets = getCount;

    // Open "Subir" dropdown menu and confirm both options exist
    await user.click(screen.getByRole('button', { name: /^subir$/i }));
    const uploadMenu = await screen.findByRole('menu', { name: /opciones de subida/i });
    expect(within(uploadMenu).getByRole('menuitem', { name: /subir archivos/i })).toBeInTheDocument();
    expect(within(uploadMenu).getByRole('menuitem', { name: /subir carpeta/i })).toBeInTheDocument();

    // Folder input has webkitdirectory enabled
    const folderInput = screen.getByLabelText(/seleccionar carpeta para subir/i) as HTMLInputElement;
    expect(folderInput.hasAttribute('webkitdirectory')).toBe(true);

    // Simulate folder selection via webkitRelativePath
    const photo = new File(['img-data'], 'playa.jpg', { type: 'image/jpeg' });
    Object.defineProperty(photo, 'webkitRelativePath', { value: 'Vacaciones/playa.jpg' });
    fireEvent.change(folderInput, { target: { files: [photo] } });

    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/folders', { name: 'Vacaciones', parent_id: null });
      expect(uploadSpy).toHaveBeenCalledWith(photo, 'dir-vacaciones', expect.any(Function));
    });

    // Debounced silent refresh fires without unmounting existing file items
    await waitFor(() => {
      expect(getCount).toBeGreaterThan(initialGets);
    });
    expect(screen.getByText('notas.txt')).toBeInTheDocument();
  });

  it('opens BinaryPreviewModal for .zip (is_previewable=false) and .svg (is_plain_text=true), and shows expected context menu options', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/files/file-zip/zip-entries') {
        return {
          entries: [{ name: 'hola.txt', size_bytes: 12, is_dir: false }],
          truncated: false,
          total_entries: 1,
        };
      }
      if (path.startsWith('/storage/stats')) {
        return {
          files: { max_bytes: 1000, used_bytes: 100, remaining_bytes: 900, usage_percent: 10, over_quota: false, uploads_disabled: false },
          categories: { images_bytes: 0, videos_bytes: 0, text_bytes: 0, other_bytes: 100 },
          thumbnails: { max_bytes: 100, used_bytes: 0, remaining_bytes: 100, threshold_percent: 90, threshold_reached: false, disabled: false },
        };
      }
      return {
        ...mockContents,
        files: [
          {
            id: 'file-zip',
            folder_id: null,
            name: 'paquete.zip',
            mime_type: 'application/zip',
            size_bytes: 1024,
            sha256: 'zipsha',
            is_plain_text: false,
            is_previewable: false,
            created_at: '2026-12-11T00:00:00Z',
            updated_at: '2026-12-11T00:00:00Z',
          },
          {
            id: 'file-svg',
            folder_id: null,
            name: 'logo.svg',
            mime_type: 'image/svg+xml',
            size_bytes: 256,
            sha256: 'svgsha',
            is_plain_text: true,
            is_previewable: true,
            created_at: '2026-12-11T00:00:00Z',
            updated_at: '2026-12-11T00:00:00Z',
          },
        ],
      };
    });

    vi.spyOn(apiClient, 'fetchRaw').mockResolvedValue(
      new Response(new Blob(['<svg></svg>'], { type: 'image/svg+xml' }), { status: 200 })
    );
    if (!URL.createObjectURL) {
      URL.createObjectURL = vi.fn(() => 'blob:svg-preview');
    } else {
      vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:svg-preview');
    }
    if (!URL.revokeObjectURL) {
      URL.revokeObjectURL = vi.fn();
    } else {
      vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
    }

    const user = userEvent.setup();
    renderFilesPage();

    expect(await screen.findByText('paquete.zip')).toBeInTheDocument();
    expect(screen.getByText('logo.svg')).toBeInTheDocument();

    // Right-click on .zip offers Previsualizar
    fireEvent.contextMenu(screen.getByText('paquete.zip'));
    const zipMenu = await screen.findByRole('menu');
    expect(within(zipMenu).getByRole('menuitem', { name: /previsualizar/i })).toBeInTheDocument();

    // Double-click on .zip opens BinaryPreviewModal with ZIP entries listing
    await user.dblClick(screen.getByText('paquete.zip'));
    const zipDialog = await screen.findByRole('dialog', { name: 'paquete.zip' });
    expect(await within(zipDialog).findByTestId('zip-entries-preview')).toHaveTextContent('hola.txt');
    await user.click(within(zipDialog).getByRole('button', { name: /cerrar/i }));

    // Right-click on .svg offers BOTH Previsualizar and Abrir en editor
    fireEvent.contextMenu(screen.getByText('logo.svg'));
    const svgMenu = await screen.findByRole('menu');
    expect(within(svgMenu).getByRole('menuitem', { name: /previsualizar/i })).toBeInTheDocument();
    expect(within(svgMenu).getByRole('menuitem', { name: /abrir en editor/i })).toBeInTheDocument();

    // Double-click on .svg opens visual preview in BinaryPreviewModal (not text editor)
    await user.dblClick(screen.getByText('logo.svg'));
    const svgDialog = await screen.findByRole('dialog', { name: 'logo.svg' });
    const svgImg = await within(svgDialog).findByRole('img', { name: 'logo.svg' });
    expect(svgImg).toHaveAttribute('src', 'blob:svg-preview');
  });

  it('hides Previsualizar for non-previewable files and triggers download instead of opening BinaryPreviewModal', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path.startsWith('/storage/stats')) {
        return {
          files: { max_bytes: 1000, used_bytes: 100, remaining_bytes: 900, usage_percent: 10, over_quota: false, uploads_disabled: false },
          categories: { images_bytes: 0, videos_bytes: 0, text_bytes: 0, other_bytes: 100 },
          thumbnails: { max_bytes: 100, used_bytes: 0, remaining_bytes: 100, threshold_percent: 90, threshold_reached: false, disabled: false },
        };
      }
      return {
        ...mockContents,
        files: [
          {
            id: 'file-exe',
            folder_id: null,
            name: 'instalador.exe',
            mime_type: 'application/octet-stream',
            size_bytes: 8192,
            sha256: 'exesha',
            is_plain_text: false,
            is_previewable: false,
            created_at: '2026-12-11T00:00:00Z',
            updated_at: '2026-12-11T00:00:00Z',
          },
          {
            id: 'file-corrupt-png',
            folder_id: null,
            name: 'corrupto.png',
            mime_type: 'image/png',
            size_bytes: 512,
            sha256: 'pngsha',
            is_plain_text: false,
            is_previewable: false,
            created_at: '2026-12-11T00:00:00Z',
            updated_at: '2026-12-11T00:00:00Z',
          },
        ],
      };
    });
    const downloadSpy = vi.spyOn(filesApi, 'downloadAuthenticatedFile').mockResolvedValue(undefined);

    const user = userEvent.setup();
    renderFilesPage();

    expect(await screen.findByText('instalador.exe')).toBeInTheDocument();
    expect(screen.getByText('corrupto.png')).toBeInTheDocument();

    // Context menu for .exe must NOT show "Previsualizar"
    fireEvent.contextMenu(screen.getByText('instalador.exe'));
    const exeMenu = await screen.findByRole('menu');
    expect(within(exeMenu).queryByRole('menuitem', { name: /previsualizar/i })).not.toBeInTheDocument();
    expect(within(exeMenu).getByRole('menuitem', { name: /descargar/i })).toBeInTheDocument();

    // Context menu for image flagged is_previewable=false must NOT show "Previsualizar"
    fireEvent.contextMenu(screen.getByText('corrupto.png'));
    const pngMenu = await screen.findByRole('menu');
    expect(within(pngMenu).queryByRole('menuitem', { name: /previsualizar/i })).not.toBeInTheDocument();

    // Double-click non-previewable file downloads directly without opening BinaryPreviewModal
    await user.dblClick(screen.getByText('instalador.exe'));
    await waitFor(() => {
      expect(downloadSpy).toHaveBeenCalledWith(expect.objectContaining({ id: 'file-exe', name: 'instalador.exe' }));
    });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.queryByText(/vista previa segura/i)).not.toBeInTheDocument();
  });

  it('renders text file thumbnails edge-to-edge covering 100% width and height with object-cover object-top and zero padding', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      ...mockContents,
      folders: [],
      files: [
        {
          id: 'file-txt-thumb',
          folder_id: null,
          name: 'readme.txt',
          mime_type: 'text/plain; charset=utf-8',
          size_bytes: 256,
          sha256: 'txtsha',
          is_plain_text: true,
          is_previewable: false,
          has_thumbnail: true,
          thumbnail_version: 1,
          created_at: '2026-12-11T00:00:00Z',
          updated_at: '2026-12-11T00:00:00Z',
        },
      ],
    });
    vi.spyOn(apiClient, 'fetchRaw').mockResolvedValue(
      new Response(new Blob(['<svg></svg>'], { type: 'image/svg+xml' }), { status: 200 })
    );
    if (!URL.createObjectURL) {
      URL.createObjectURL = vi.fn(() => 'blob:text-thumb');
    } else {
      vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:text-thumb');
    }
    if (!URL.revokeObjectURL) {
      URL.revokeObjectURL = vi.fn();
    } else {
      vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
    }

    renderFilesPage();

    const card = await screen.findByTestId('file-card');
    await waitFor(() => {
      const img = card.querySelector('img');
      expect(img).not.toBeNull();
      expect(img?.className).toContain('w-full');
      expect(img?.className).toContain('h-full');
      expect(img?.className).toContain('object-cover');
      expect(img?.className).toContain('object-top');
      expect(img?.className).not.toContain('p-1.5');
      expect(img?.className).not.toContain('object-contain');
    });
  });

  it('supports Ctrl+Z / Ctrl+Y undo and redo for FolderPicker inline folder creation + copy, clipboard new folder + paste, and ignores shortcuts in inputs', async () => {
    const foldersTree: Array<{
      id: string;
      parent_id: string | null;
      name: string;
      created_at: string;
      updated_at: string;
    }> = [...mockContents.folders];
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path.startsWith('/folders/tree')) {
        return { items: foldersTree };
      }
      if (path.startsWith('/storage/stats')) {
        return {
          files: { max_bytes: 1000, used_bytes: 100, remaining_bytes: 900, usage_percent: 10, over_quota: false, uploads_disabled: false },
          categories: { images_bytes: 0, videos_bytes: 0, text_bytes: 100, other_bytes: 0 },
          thumbnails: { max_bytes: 100, used_bytes: 0, remaining_bytes: 100, threshold_percent: 90, threshold_reached: false, disabled: false },
        };
      }
      return mockContents;
    });

    const postSpy = vi.spyOn(apiClient, 'post').mockImplementation(async (path, body) => {
      if (path === '/folders') {
        const payload = body as { name: string; parent_id: string | null };
        const created = {
          id: payload.name === 'InlineDestino' ? 'f-inline' : 'f-clip-target',
          parent_id: payload.parent_id,
          name: payload.name,
          created_at: '2026-12-11T00:00:00Z',
          updated_at: '2026-12-11T00:00:00Z',
        };
        foldersTree.push(created);
        return created;
      }
      if (path === '/files/file-txt/copy') {
        return {
          ...mockContents.files[0],
          id: 'file-txt-copy-1',
          name: 'notas.txt',
        };
      }
      if (path === '/trash/restore') {
        return { status: 'restored' };
      }
      return {};
    });
    const deleteSpy = vi.spyOn(apiClient, 'delete').mockResolvedValue(undefined);

    const user = userEvent.setup();
    renderFilesPage({ withHistory: true });

    expect(await screen.findByText('notas.txt')).toBeInTheDocument();

    // 1. Copy via FolderPickerModal creating an inline folder first
    fireEvent.contextMenu(screen.getByText('notas.txt'));
    const menu = await screen.findByRole('menu');
    await user.click(within(menu).getByRole('menuitem', { name: /copiar a/i }));

    const dialog = await screen.findByRole('dialog');
    await within(dialog).findByText(/mi espacio \(raíz\)/i);
    await user.click(within(dialog).getByRole('button', { name: /nueva carpeta/i }));
    await user.type(within(dialog).getByLabelText(/nombre de la nueva carpeta/i), 'InlineDestino');
    await user.click(within(dialog).getByRole('button', { name: /^crear$/i }));
    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/folders', { name: 'InlineDestino', parent_id: null });
    });

    await user.click(within(dialog).getByRole('button', { name: /copiar aquí/i }));
    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/files/file-txt/copy', { target_folder_id: 'f-inline' });
    });
    await screen.findByText(/elemento copiado correctamente/i);

    // Shortcuts must be ignored while focused inside an <input>
    const filterInput = screen.getByLabelText(/filtrar archivos/i);
    filterInput.focus();
    fireEvent.keyDown(filterInput, { key: 'z', ctrlKey: true });
    expect(deleteSpy).not.toHaveBeenCalled();

    // Shortcuts must also be ignored when a sibling modal dialog (e.g. CreateShareModal) is open
    filterInput.blur();
    const siblingDialog = document.createElement('div');
    siblingDialog.setAttribute('role', 'dialog');
    siblingDialog.setAttribute('aria-modal', 'true');
    document.body.appendChild(siblingDialog);
    fireEvent.keyDown(window, { key: 'z', ctrlKey: true });
    expect(deleteSpy).not.toHaveBeenCalled();
    siblingDialog.remove();

    // After closing sibling modal -> Ctrl+Z #1 undoes the copy (soft-deletes created copy ID)
    fireEvent.keyDown(window, { key: 'z', ctrlKey: true });
    await waitFor(() => {
      expect(deleteSpy).toHaveBeenCalledWith('/files/file-txt-copy-1');
    });
    await screen.findByText(/copia deshecha/i);

    // Ctrl+Z #2 undoes the inline folder creation (soft-deletes created folder ID)
    fireEvent.keyDown(window, { key: 'z', ctrlKey: true });
    await waitFor(() => {
      expect(deleteSpy).toHaveBeenCalledWith('/folders/f-inline');
    });
    await screen.findByText(/carpeta "InlineDestino" deshecha/i);

    // Ctrl+Y #1 restores the created folder (exact same ID)
    fireEvent.keyDown(window, { key: 'y', ctrlKey: true });
    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/trash/restore', { item_type: 'folder', item_id: 'f-inline' });
    });
    await screen.findByText(/carpeta "InlineDestino" restaurada/i);

    // Ctrl+Shift+Z (#2 redo) restores the copied file
    fireEvent.keyDown(window, { key: 'z', ctrlKey: true, shiftKey: true });
    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/trash/restore', { item_type: 'file', item_id: 'file-txt-copy-1' });
    });
    await screen.findByText(/copia rehecha/i);

    // 2. Active clipboard + New Folder modal -> records create_folder before paste
    deleteSpy.mockClear();
    await user.click(screen.getByText('notas.txt'));
    fireEvent.keyDown(window, { key: 'c', ctrlKey: true });
    await user.click(screen.getByRole('button', { name: /nueva carpeta/i }));
    const newFolderDialog = await screen.findByRole('dialog');
    await user.type(within(newFolderDialog).getByLabelText(/nombre de la carpeta/i), 'CarpetaClip');
    await user.click(within(newFolderDialog).getByRole('button', { name: /crear carpeta/i }));

    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/folders', { name: 'CarpetaClip', parent_id: null });
    });
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    });

    fireEvent.keyDown(window, { key: 'v', ctrlKey: true });
    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/files/file-txt/copy', { target_folder_id: null });
    });
    await waitFor(() => {
      expect(screen.getAllByText(/elemento copiado correctamente/i).length).toBeGreaterThanOrEqual(1);
    });

    // Undo #1 reverts paste, Undo #2 reverts CarpetaClip
    fireEvent.keyDown(window, { key: 'z', ctrlKey: true });
    await waitFor(() => {
      expect(deleteSpy).toHaveBeenCalledWith('/files/file-txt-copy-1');
    });
    await waitFor(() => {
      expect(screen.getAllByText(/copia deshecha/i).length).toBeGreaterThanOrEqual(1);
    });
    fireEvent.keyDown(window, { key: 'z', ctrlKey: true });
    await waitFor(() => {
      expect(deleteSpy).toHaveBeenCalledWith('/folders/f-clip-target');
    });
  });

  it('supports internal drag-and-drop (single, multi-select, list view), blocks drop onto selected folder while keeping selection intact, and integrates with Undo', async () => {
    const multiFolderContents = {
      ...mockContents,
      folders: [
        ...mockContents.folders,
        {
          id: 'f-dest',
          parent_id: null,
          name: 'ArchivoDestino',
          created_at: '2026-12-08T10:00:00Z',
          updated_at: '2026-12-08T10:00:00Z',
        },
      ],
    };

    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path.startsWith('/storage/stats')) {
        return {
          files: { max_bytes: 1000, used_bytes: 100, remaining_bytes: 900, usage_percent: 10, over_quota: false, uploads_disabled: false },
          categories: { images_bytes: 0, videos_bytes: 0, text_bytes: 100, other_bytes: 0 },
          thumbnails: { max_bytes: 100, used_bytes: 0, remaining_bytes: 100, threshold_percent: 90, threshold_reached: false, disabled: false },
        };
      }
      return multiFolderContents;
    });
    const patchSpy = vi.spyOn(apiClient, 'patch').mockResolvedValue({});

    const createDataTransfer = () => {
      const store = new Map<string, string>();
      return {
        types: [] as string[],
        effectAllowed: 'none',
        dropEffect: 'none',
        setData(type: string, val: string) {
          store.set(type, val);
          if (!this.types.includes(type)) {
            this.types.push(type);
          }
        },
        getData(type: string) {
          return store.get(type) ?? '';
        },
      };
    };

    const user = userEvent.setup();
    renderFilesPage({ withHistory: true });

    expect(await screen.findByText('notas.txt')).toBeInTheDocument();
    const workspace = screen.getByTestId('files-workspace');

    const getFolderCard = (name: string) =>
      screen.getByText(name).closest('[data-testid="folder-card"]') as HTMLElement;
    const getFileCard = (name: string) =>
      screen.getByText(name).closest('[data-testid="file-card"]') as HTMLElement;

    // 1. Single unselected item drag onto folder in Grid view (must NOT trigger external drop overlay)
    const dt1 = createDataTransfer();
    fireEvent.dragStart(getFileCard('notas.txt'), { dataTransfer: dt1 });
    expect(dt1.types).toContain(INTERNAL_DRAG_MIME);

    fireEvent.dragEnter(workspace, { dataTransfer: dt1 });
    expect(screen.queryByTestId('files-drop-overlay')).not.toBeInTheDocument();

    const destFolderCard = getFolderCard('ArchivoDestino');
    fireEvent.dragOver(destFolderCard, { dataTransfer: dt1 });
    expect(destFolderCard).toHaveAttribute('data-drop-target', 'true');

    fireEvent.drop(destFolderCard, { dataTransfer: dt1 });
    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledWith('/files/file-txt', {
        folder_id: 'f-dest',
        move_to_root: false,
      });
    });
    await screen.findByText(/elemento movido correctamente/i);

    // Ctrl+Z undoes the drag-and-drop move back to root
    patchSpy.mockClear();
    fireEvent.keyDown(window, { key: 'z', ctrlKey: true });
    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledWith('/files/file-txt', {
        folder_id: null,
        move_to_root: true,
      });
    });
    await screen.findByText(/movimiento deshecho/i);

    // 2. CRITICAL RULE: Multi-select folder "Proyectos" + file "notas.txt", then drop onto selected folder "Proyectos"
    // Must DO NOTHING (preventDefault, zero PATCH calls, no error toast, selection completely intact!)
    patchSpy.mockClear();
    await user.click(screen.getByText('Proyectos'));
    fireEvent.click(screen.getByText('notas.txt'), { ctrlKey: true });
    expect(screen.getByText(/2 seleccionados/i)).toBeInTheDocument();

    const proyectosCard = getFolderCard('Proyectos');
    const dtBlocked = createDataTransfer();
    fireEvent.dragStart(getFileCard('notas.txt'), { dataTransfer: dtBlocked });
    fireEvent.dragOver(proyectosCard, { dataTransfer: dtBlocked });
    expect(proyectosCard).not.toHaveAttribute('data-drop-target', 'true');

    const dropEvent = new Event('drop', { bubbles: true, cancelable: true });
    Object.defineProperty(dropEvent, 'dataTransfer', { value: dtBlocked });
    proyectosCard.dispatchEvent(dropEvent);

    expect(dropEvent.defaultPrevented).toBe(true);
    expect(patchSpy).not.toHaveBeenCalled();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    // Selection remains completely intact!
    expect(screen.getByText(/2 seleccionados/i)).toBeInTheDocument();
    expect(proyectosCard).toHaveAttribute('aria-selected', 'true');
    expect(getFileCard('notas.txt')).toHaveAttribute('aria-selected', 'true');

    // 3. Multi-selected items dropped onto an UNSELECTED folder ("ArchivoDestino") moves ALL selected items in 1 atomic batch
    const dtMulti = createDataTransfer();
    fireEvent.dragStart(getFileCard('notas.txt'), { dataTransfer: dtMulti });
    fireEvent.dragOver(destFolderCard, { dataTransfer: dtMulti });
    fireEvent.drop(destFolderCard, { dataTransfer: dtMulti });

    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledWith('/folders/f-sub', {
        parent_id: 'f-dest',
        move_to_root: false,
      });
      expect(patchSpy).toHaveBeenCalledWith('/files/file-txt', {
        folder_id: 'f-dest',
        move_to_root: false,
      });
    });
    await screen.findByText(/2 elementos movidos correctamente/i);

    // 1 single Ctrl+Z reverts BOTH moved items atomically
    patchSpy.mockClear();
    fireEvent.keyDown(window, { key: 'z', ctrlKey: true });
    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledWith('/folders/f-sub', {
        parent_id: null,
        move_to_root: true,
      });
      expect(patchSpy).toHaveBeenCalledWith('/files/file-txt', {
        folder_id: null,
        move_to_root: true,
      });
    });
    await screen.findByText(/movimiento de 2 elementos deshecho/i);

    // 4. Drag-and-drop works in List view too
    patchSpy.mockClear();
    await user.click(screen.getByRole('button', { name: /vista lista/i }));
    const listFileHit = screen.getByText('cancion.mp3').closest('[data-item-hit="true"]') as HTMLElement;
    const listDestRow = screen.getByText('ArchivoDestino').closest('tr') as HTMLElement;
    expect(listFileHit).toHaveAttribute('draggable', 'true');

    const dtList = createDataTransfer();
    fireEvent.dragStart(listFileHit, { dataTransfer: dtList });
    fireEvent.dragOver(listDestRow, { dataTransfer: dtList });
    expect(listDestRow).toHaveAttribute('data-drop-target', 'true');
    fireEvent.drop(listDestRow, { dataTransfer: dtList });

    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledWith('/files/file-mp3', {
        folder_id: 'f-dest',
        move_to_root: false,
      });
    });
  });

  it('renders FilesPage, context menus, and FolderPickerModal in English when locale is en_US', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path.startsWith('/folders/tree')) {
        return { items: mockContents.folders };
      }
      if (path.startsWith('/storage/stats')) {
        return {
          files: { max_bytes: 1000, used_bytes: 100, remaining_bytes: 900, usage_percent: 10, over_quota: false, uploads_disabled: false },
          categories: { images_bytes: 0, videos_bytes: 0, text_bytes: 100, other_bytes: 0 },
          thumbnails: { max_bytes: 100, used_bytes: 0, remaining_bytes: 100, threshold_percent: 90, threshold_reached: false, disabled: false },
        };
      }
      return mockContents;
    });

    const user = userEvent.setup();
    renderFilesPage({ locale: 'en_US' });

    expect(await screen.findByText('notas.txt')).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Folders' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Files' })).toBeInTheDocument();

    // Context menu shows English labels
    fireEvent.contextMenu(screen.getByText('notas.txt'));
    const menu = await screen.findByRole('menu');
    expect(within(menu).getByRole('menuitem', { name: /open in editor/i })).toBeInTheDocument();
    await user.click(within(menu).getByRole('menuitem', { name: /copy to/i }));

    // FolderPickerModal shows English labels
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText(/my space \(root\)/i)).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: /new folder/i })).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: /copy here/i })).toBeInTheDocument();
  });

  it('shows storage stats error banner with Retry when /storage/stats fails, recovers on retry, and ignores AbortError', async () => {
    let statsCalls = 0;
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path.startsWith('/storage/stats')) {
        statsCalls += 1;
        if (statsCalls === 1) {
          throw new ApiError(500, 'STORAGE_STATS_ERROR', 'Error consultando cuota de archivos.');
        }
        return {
          files: { max_bytes: 1000, used_bytes: 100, remaining_bytes: 900, usage_percent: 10, over_quota: false, uploads_disabled: false },
          categories: { images_bytes: 0, videos_bytes: 0, text_bytes: 100, other_bytes: 0 },
          thumbnails: { max_bytes: 100, used_bytes: 0, remaining_bytes: 100, threshold_percent: 90, threshold_reached: false, disabled: false },
        };
      }
      return mockContents;
    });

    const user = userEvent.setup();
    const { unmount } = renderFilesPage();

    const errBanner = await screen.findByTestId('files-storage-stats-error');
    expect(errBanner).toHaveTextContent('Error consultando cuota de archivos.');

    await user.click(within(errBanner).getByRole('button', { name: /reintentar/i }));

    await waitFor(() => {
      expect(screen.queryByTestId('files-storage-stats-error')).not.toBeInTheDocument();
    });
    expect(statsCalls).toBe(2);

    unmount();

    // AbortError must be ignored silently without displaying an error banner
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path.startsWith('/storage/stats')) {
        throw new DOMException('Aborted', 'AbortError');
      }
      return mockContents;
    });

    renderFilesPage();
    expect(await screen.findByText('notas.txt')).toBeInTheDocument();
    expect(screen.queryByTestId('files-storage-stats-error')).not.toBeInTheDocument();
  });

  it('shows an error toast when authenticated file download fails from FilesPage context menu', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue(mockContents);
    vi.spyOn(filesApi, 'downloadAuthenticatedFile').mockRejectedValue(
      new ApiError(500, 'DOWNLOAD_TICKET_FAILED', 'No se pudo iniciar la descarga del archivo.')
    );

    const user = userEvent.setup();
    renderFilesPage();

    const fileEl = await screen.findByText('notas.txt');
    fireEvent.contextMenu(fileEl);
    const menu = await screen.findByRole('menu');
    await user.click(within(menu).getByRole('menuitem', { name: /descargar/i }));

    expect(await screen.findByText('No se pudo iniciar la descarga del archivo.')).toBeInTheDocument();
  });

  it('always records create_folder in Undo history even when clipboard is empty', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue(mockContents);
    const postSpy = vi.spyOn(apiClient, 'post').mockImplementation(async (path, body) => {
      if (path === '/folders') {
        const payload = body as { name: string; parent_id: string | null };
        return {
          id: 'f-no-clipboard',
          parent_id: payload.parent_id,
          name: payload.name,
          created_at: '2026-12-11T00:00:00Z',
          updated_at: '2026-12-11T00:00:00Z',
        };
      }
      if (path === '/trash/restore') {
        return { status: 'restored' };
      }
      return {};
    });
    const deleteSpy = vi.spyOn(apiClient, 'delete').mockResolvedValue(undefined);

    const user = userEvent.setup();
    renderFilesPage({ withHistory: true });

    expect(await screen.findByText('notas.txt')).toBeInTheDocument();

    // Create a folder with EMPTY clipboard
    await user.click(screen.getByRole('button', { name: /nueva carpeta/i }));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText(/nombre de la carpeta/i), 'SinPortapapeles');
    await user.click(within(dialog).getByRole('button', { name: /crear carpeta/i }));

    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/folders', { name: 'SinPortapapeles', parent_id: null });
    });
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    });

    // Ctrl+Z immediately undoes folder creation
    fireEvent.keyDown(window, { key: 'z', ctrlKey: true });
    await waitFor(() => {
      expect(deleteSpy).toHaveBeenCalledWith('/folders/f-no-clipboard');
    });
    await screen.findByText(/carpeta "SinPortapapeles" deshecha/i);

    // Ctrl+Y restores it
    fireEvent.keyDown(window, { key: 'y', ctrlKey: true });
    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/trash/restore', { item_type: 'folder', item_id: 'f-no-clipboard' });
    });
  });

  it('supports touch long-press in List view to open context menu and cancels when finger moves', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue(mockContents);

    const user = userEvent.setup();
    renderFilesPage();

    expect(await screen.findByText('notas.txt')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /vista lista/i }));

    const rowHit = screen.getByText('notas.txt').closest('[data-item-hit="true"]') as HTMLElement;
    expect(rowHit).not.toBeNull();

    // Moving finger >10px cancels long-press and does not open menu
    fireEvent.touchStart(rowHit, { touches: [{ clientX: 50, clientY: 60 }] });
    fireEvent.touchMove(rowHit, { touches: [{ clientX: 80, clientY: 60 }] });
    await new Promise((r) => setTimeout(r, 520));
    fireEvent.touchEnd(rowHit);
    expect(screen.queryByRole('menu')).not.toBeInTheDocument();

    // Holding finger >=450ms opens the context menu for the item
    fireEvent.touchStart(rowHit, { touches: [{ clientX: 50, clientY: 60 }] });
    const menu = await screen.findByRole('menu', {}, { timeout: 1500 });
    expect(within(menu).getByRole('menuitem', { name: /abrir en editor/i })).toBeInTheDocument();
    fireEvent.touchEnd(rowHit);
  });

  it('defers FileCard thumbnail fetch until IntersectionObserver reports card in viewport with rootMargin 200px', async () => {
    const observed: Array<{
      el: Element;
      cb: IntersectionObserverCallback;
      options?: IntersectionObserverInit;
      disconnected: boolean;
    }> = [];

    class MockIntersectionObserver {
      private record: (typeof observed)[number] | null = null;
      private cb: IntersectionObserverCallback;
      private options?: IntersectionObserverInit;

      constructor(cb: IntersectionObserverCallback, options?: IntersectionObserverInit) {
        this.cb = cb;
        this.options = options;
      }

      observe(el: Element) {
        this.record = { el, cb: this.cb, options: this.options, disconnected: false };
        observed.push(this.record);
      }

      unobserve() {}

      disconnect() {
        if (this.record) {
          this.record.disconnected = true;
        }
      }

      takeRecords() {
        return [];
      }
    }

    const originalIO = globalThis.IntersectionObserver;
    globalThis.IntersectionObserver = MockIntersectionObserver as unknown as typeof IntersectionObserver;

    try {
      vi.spyOn(apiClient, 'get').mockResolvedValue({
        ...mockContents,
        folders: [],
        files: [
          {
            id: 'file-lazy-thumb',
            folder_id: null,
            name: 'foto.jpg',
            mime_type: 'image/jpeg',
            size_bytes: 2048,
            sha256: 'lazysha',
            is_plain_text: false,
            is_previewable: true,
            has_thumbnail: true,
            thumbnail_version: 3,
            created_at: '2026-12-11T00:00:00Z',
            updated_at: '2026-12-11T00:00:00Z',
          },
        ],
      });

      const fetchRawSpy = vi.spyOn(apiClient, 'fetchRaw').mockResolvedValue(
        new Response(new Blob(['jpeg'], { type: 'image/jpeg' }), { status: 200 })
      );
      if (!URL.createObjectURL) {
        URL.createObjectURL = vi.fn(() => 'blob:lazy-thumb');
      } else {
        vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:lazy-thumb');
      }
      if (!URL.revokeObjectURL) {
        URL.revokeObjectURL = vi.fn();
      } else {
        vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
      }

      renderFilesPage();

      const card = await screen.findByTestId('file-card');
      expect(observed).toHaveLength(1);
      expect(observed[0].options).toEqual({ rootMargin: '200px' });

      // Not intersecting yet -> MUST NOT fetch thumbnail
      expect(fetchRawSpy).not.toHaveBeenCalled();
      expect(card.querySelector('img')).toBeNull();

      // Trigger non-intersecting observation -> still does not fetch
      act(() => {
        observed[0].cb(
          [{ isIntersecting: false, target: observed[0].el } as IntersectionObserverEntry],
          {} as IntersectionObserver
        );
      });
      expect(fetchRawSpy).not.toHaveBeenCalled();

      // Card enters viewport -> fetches thumbnail and disconnects observer
      act(() => {
        observed[0].cb(
          [{ isIntersecting: true, target: observed[0].el } as IntersectionObserverEntry],
          {} as IntersectionObserver
        );
      });

      await waitFor(() => {
        expect(fetchRawSpy).toHaveBeenCalledWith(
          '/files/file-lazy-thumb/thumbnail?v=3',
          expect.objectContaining({ signal: expect.any(AbortSignal) })
        );
        expect(card.querySelector('img')).toHaveAttribute('src', 'blob:lazy-thumb');
      });
      expect(observed[0].disconnected).toBe(true);
    } finally {
      globalThis.IntersectionObserver = originalIO;
    }
  });

  it('preserves failed items in the cut clipboard on partial move failure and clears only once remaining items succeed', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path.startsWith('/storage/stats')) {
        return {
          files: { max_bytes: 1000, used_bytes: 100, remaining_bytes: 900, usage_percent: 10, over_quota: false, uploads_disabled: false },
          categories: { images_bytes: 0, videos_bytes: 0, text_bytes: 100, other_bytes: 0 },
          thumbnails: { max_bytes: 100, used_bytes: 0, remaining_bytes: 100, threshold_percent: 90, threshold_reached: false, disabled: false },
        };
      }
      if (path.includes('folder_id=f-sub')) {
        return {
          folder: mockContents.folders[0],
          breadcrumbs: [mockContents.folders[0]],
          folders: [],
          files: [],
        };
      }
      return mockContents;
    });

    let failMp3 = true;
    const patchSpy = vi.spyOn(apiClient, 'patch').mockImplementation(async (path) => {
      if (path === '/files/file-mp3' && failMp3) {
        throw new ApiError(409, 'NAME_CONFLICT', 'Ya existe cancion.mp3 en destino.');
      }
      return {};
    });

    const user = userEvent.setup();
    renderFilesPage();

    expect(await screen.findByText('notas.txt')).toBeInTheDocument();

    // Select both notas.txt and cancion.mp3 using Ctrl+click
    await user.click(screen.getByText('notas.txt'));
    await user.keyboard('{Control>}');
    await user.click(screen.getByText('cancion.mp3'));
    await user.keyboard('{/Control}');

    // Cut the 2 selected files via Ctrl+X
    await screen.findByTestId('floating-selection-bar');
    await user.keyboard('{Control>}x{/Control}');
    expect(await screen.findByText(/2 elementos cortados/i)).toBeInTheDocument();

    // Navigate into Proyectos (f-sub)
    await user.dblClick(screen.getByText('Proyectos'));
    await waitFor(() => {
      expect(screen.getByText(/cortados:\s*2/i)).toBeInTheDocument();
      expect(screen.getByRole('button', { name: /pegar aquí/i })).toBeInTheDocument();
    });

    // Paste: file-txt succeeds, file-mp3 fails -> clipboard keeps ONLY the 1 failed item
    await user.click(screen.getByRole('button', { name: /pegar aquí/i }));

    expect(await screen.findByText('Ya existe cancion.mp3 en destino.')).toBeInTheDocument();
    expect(patchSpy).toHaveBeenCalledWith('/files/file-txt', { folder_id: 'f-sub', move_to_root: false });
    expect(patchSpy).toHaveBeenCalledWith('/files/file-mp3', { folder_id: 'f-sub', move_to_root: false });

    await waitFor(() => {
      expect(screen.getByText(/cortados:\s*1/i)).toBeInTheDocument();
      expect(screen.getByRole('button', { name: /pegar aquí/i })).toBeInTheDocument();
    });

    // Retry paste now that file-mp3 succeeds -> only file-mp3 is retried, and clipboard clears completely
    patchSpy.mockClear();
    failMp3 = false;
    await user.click(screen.getByRole('button', { name: /pegar aquí/i }));

    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledTimes(1);
      expect(patchSpy).toHaveBeenCalledWith('/files/file-mp3', { folder_id: 'f-sub', move_to_root: false });
      expect(screen.queryByRole('button', { name: /pegar aquí/i })).not.toBeInTheDocument();
      expect(screen.queryByText(/cortados:/i)).not.toBeInTheDocument();
    });
  });

  it('shows a warning toast when dropped entries contain unreadable items while still uploading valid files', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path.startsWith('/storage/stats')) {
        return {
          files: { max_bytes: 1000, used_bytes: 100, remaining_bytes: 900, usage_percent: 10, over_quota: false, uploads_disabled: false },
          categories: { images_bytes: 0, videos_bytes: 0, text_bytes: 100, other_bytes: 0 },
          thumbnails: { max_bytes: 100, used_bytes: 0, remaining_bytes: 100, threshold_percent: 90, threshold_reached: false, disabled: false },
        };
      }
      return mockContents;
    });

    const uploadSpy = vi.spyOn(filesApi, 'uploadFileWithProgress').mockImplementation((file, folderId) => ({
      promise: Promise.resolve({
        id: 'uploaded-1',
        folder_id: folderId,
        name: file.name,
        mime_type: 'text/plain',
        size_bytes: 2,
        sha256: 'abc',
        is_plain_text: true,
        is_previewable: false,
        has_thumbnail: false,
        thumbnail_version: 0,
        created_at: '2026-12-11T00:00:00Z',
        updated_at: '2026-12-11T00:00:00Z',
      }),
      abort: vi.fn(),
    }));

    render(
      <MemoryRouter initialEntries={['/files']}>
        <ToastProvider>
          <UploadProvider>
            <FileClipboardProvider>
              <Routes>
                <Route path="/files" element={<FilesPage />} />
              </Routes>
            </FileClipboardProvider>
          </UploadProvider>
        </ToastProvider>
      </MemoryRouter>
    );

    expect(await screen.findByText('notas.txt')).toBeInTheDocument();

    const validFile = new File(['ok'], 'ok.txt', { type: 'text/plain' });
    const dataTransfer = {
      types: ['Files'],
      files: [] as unknown as FileList,
      items: [
        {
          kind: 'file',
          webkitGetAsEntry: () => ({
            isFile: true,
            isDirectory: false,
            name: 'ok.txt',
            file: (success: (f: File) => void) => success(validFile),
          }),
        },
        {
          kind: 'file',
          webkitGetAsEntry: () => ({
            isFile: true,
            isDirectory: false,
            name: 'broken.bin',
            file: (_success: (f: File) => void, error?: (err: DOMException) => void) =>
              error?.(new DOMException('Permission denied', 'NotReadableError')),
          }),
        },
      ],
    };

    const workspace = screen.getByTestId('files-workspace');
    fireEvent.drop(workspace, { dataTransfer });

    expect(
      await screen.findByText('1 elemento no pudo leerse al arrastrar y fue omitido.')
    ).toBeInTheDocument();

    await waitFor(() => {
      expect(uploadSpy).toHaveBeenCalledTimes(1);
    });
  });
});
