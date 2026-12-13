import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { BinaryPreviewModal } from '../BinaryPreviewModal';
import { I18nProvider } from '../../../i18n';
import { apiClient, ApiError } from '../../../api/apiClient';
import type { FileItem } from '../../../types/api';

function makeFile(name: string, mime: string, extra?: Partial<FileItem>): FileItem {
  return {
    id: 'bin-1',
    folder_id: null,
    name,
    mime_type: mime,
    size_bytes: 2048,
    sha256: 'hash',
    is_plain_text: false,
    is_previewable: true,
    created_at: '2026-12-08T10:00:00Z',
    updated_at: '2026-12-08T10:00:00Z',
    ...extra,
  };
}

describe('BinaryPreviewModal & Portal Modal', () => {
  const createObjectURLMock = vi.fn(() => 'blob:mock-preview-url');
  const revokeObjectURLMock = vi.fn();

  beforeEach(() => {
    window.localStorage.clear();
    document.body.style.overflow = '';
    createObjectURLMock.mockClear();
    revokeObjectURLMock.mockClear();
    Object.defineProperty(URL, 'createObjectURL', {
      writable: true,
      configurable: true,
      value: createObjectURLMock,
    });
    Object.defineProperty(URL, 'revokeObjectURL', {
      writable: true,
      configurable: true,
      value: revokeObjectURLMock,
    });
    vi.spyOn(apiClient, 'fetchRaw').mockResolvedValue(new Response(new Blob(['binary-data'])));
  });

  afterEach(() => {
    vi.restoreAllMocks();
    window.localStorage.clear();
    document.body.style.overflow = '';
  });

  it('portals to document.body, locks background scroll, hides MIME, blocks drag, toggles fullscreen maximize, and revokes Object URL', async () => {
    const user = userEvent.setup();
    const parentDragSpy = vi.fn();
    const { unmount } = render(
      <div onDragOver={parentDragSpy} onDrop={parentDragSpy}>
        <BinaryPreviewModal file={makeFile('foto.png', 'image/png')} onClose={() => {}} />
      </div>
    );

    const dialog = await screen.findByRole('dialog', { name: 'foto.png' });
    expect(dialog.parentElement).toBe(document.body);
    expect(document.body.style.overflow).toBe('hidden');

    // Header shows human Spanish label & size, never raw MIME type
    expect(screen.getByText(/imagen png/i)).toBeInTheDocument();
    expect(screen.queryByText(/image\/png/i)).not.toBeInTheDocument();

    // Image is non-draggable and stops dragstart
    const img = await screen.findByRole('img', { name: 'foto.png' });
    expect(img).toHaveAttribute('src', 'blob:mock-preview-url');
    expect(img).toHaveAttribute('draggable', 'false');
    expect(createObjectURLMock).toHaveBeenCalledTimes(1);

    const dragStartEvent = new Event('dragstart', { cancelable: true, bubbles: true });
    img.dispatchEvent(dragStartEvent);
    expect(dragStartEvent.defaultPrevented).toBe(true);

    // Drag events on modal overlay do NOT bubble to parent dropzone
    fireEvent.dragOver(dialog);
    fireEvent.drop(dialog);
    expect(parentDragSpy).not.toHaveBeenCalled();

    // Maximize / Restore toggles fullscreen dialog classes
    const panel = screen.getByTestId('modal-panel');
    expect(panel.className).not.toContain('w-screen');
    await user.click(screen.getByRole('button', { name: /maximizar/i }));
    expect(panel.className).toContain('w-screen');
    expect(panel.className).toContain('h-screen');
    expect(panel.className).toContain('rounded-none');

    await user.click(screen.getByRole('button', { name: /restaurar tamaño/i }));
    expect(panel.className).not.toContain('w-screen');

    // Zoom expands layout width inside scrollable m-auto container
    await user.click(screen.getByRole('button', { name: /acercar/i }));
    expect(img.style.width).toBe('125%');
    expect(img.style.maxWidth).toBe('none');

    unmount();
    expect(revokeObjectURLMock).toHaveBeenCalledWith('blob:mock-preview-url');
    expect(document.body.style.overflow).toBe('');
  });

  it('renders audio element with FileTypeIcon for audio files', async () => {
    render(<BinaryPreviewModal file={makeFile('pista.mp3', 'audio/mpeg')} onClose={() => {}} />);

    await waitFor(() => {
      const audio = document.querySelector('audio');
      expect(audio).not.toBeNull();
      expect(audio?.getAttribute('src')).toBe('blob:mock-preview-url');
    });
  });

  it('renders video element with playsInline and draggable=false for video files', async () => {
    render(<BinaryPreviewModal file={makeFile('clip.mp4', 'video/mp4')} onClose={() => {}} />);

    await waitFor(() => {
      const video = document.querySelector('video');
      expect(video).not.toBeNull();
      expect(video?.getAttribute('src')).toBe('blob:mock-preview-url');
      expect(video?.getAttribute('draggable')).toBe('false');
    });
  });

  it('renders CSV files as a clean read-only table', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      id: 'csv-1',
      name: 'datos.csv',
      mime_type: 'text/csv',
      content: 'Nombre,Ciudad\nÁngel,Santo Domingo\nMaría,Santiago',
      updated_at: '2026-12-11T00:00:00Z',
    });

    render(<BinaryPreviewModal file={makeFile('datos.csv', 'text/csv', { id: 'csv-1', is_plain_text: true })} onClose={() => {}} />);

    const table = await screen.findByTestId('csv-preview-table');
    expect(table).toHaveTextContent('Nombre');
    expect(table).toHaveTextContent('Santo Domingo');
    expect(table).toHaveTextContent('Santiago');
  });

  it('lists ZIP archive entries via /files/{id}/zip-entries', async () => {
    const getSpy = vi.spyOn(apiClient, 'get').mockResolvedValue({
      entries: [
        { name: 'docs/', size_bytes: 0, is_dir: true },
        { name: 'docs/manual.pdf', size_bytes: 4096, is_dir: false },
      ],
      truncated: false,
      total_entries: 2,
    });

    render(<BinaryPreviewModal file={makeFile('respaldo.zip', 'application/zip', { id: 'zip-1' })} onClose={() => {}} />);

    const zipView = await screen.findByTestId('zip-entries-preview');
    expect(getSpy).toHaveBeenCalledWith('/files/zip-1/zip-entries', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(zipView).toHaveTextContent('2 elementos en el archivo');
    expect(zipView).toHaveTextContent('docs/manual.pdf');
    expect(zipView).toHaveTextContent('4.00 KB');
  });

  it('previews web fonts using FontFace API and cleans up on unmount', async () => {
    const addedFaces: unknown[] = [];
    const deletedFaces: unknown[] = [];
    class MockFontFace {
      family: string;
      constructor(family: string) {
        this.family = family;
      }
      async load() {
        return this;
      }
    }

    const origFontFace = globalThis.FontFace;
    const origFonts = document.fonts;
    globalThis.FontFace = MockFontFace as unknown as typeof FontFace;
    Object.defineProperty(document, 'fonts', {
      configurable: true,
      value: {
        add: (f: unknown) => addedFaces.push(f),
        delete: (f: unknown) => deletedFaces.push(f),
      },
    });

    try {
      vi.spyOn(apiClient, 'fetchRaw').mockResolvedValue(
        new Response(new Uint8Array([0, 1, 2, 3]))
      );
      const { unmount } = render(
        <BinaryPreviewModal file={makeFile('Inter.woff2', 'font/woff2', { id: 'font-1' })} onClose={() => {}} />
      );

      const specimen = await screen.findByTestId('font-preview-specimen');
      expect(specimen).toHaveTextContent(/el veloz murciélago hindú/i);
      expect(addedFaces).toHaveLength(1);

      unmount();
      expect(deletedFaces).toHaveLength(1);
    } finally {
      globalThis.FontFace = origFontFace;
      Object.defineProperty(document, 'fonts', { configurable: true, value: origFonts });
    }
  });

  it('renders nothing and closes gracefully without calling /preview or showing any warning for unsupported binary formats', async () => {
    const fetchRawSpy = vi.spyOn(apiClient, 'fetchRaw');
    const onClose = vi.fn();
    render(
      <BinaryPreviewModal
        file={makeFile('instalador.exe', 'application/octet-stream', { is_previewable: false })}
        onClose={onClose}
      />
    );

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.queryByTestId('preview-unsupported-fallback')).not.toBeInTheDocument();
    expect(screen.queryByText(/vista previa segura/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/no se puede previsualizar/i)).not.toBeInTheDocument();
    expect(fetchRawSpy).not.toHaveBeenCalled();
    await waitFor(() => {
      expect(onClose).toHaveBeenCalledTimes(1);
    });
  });

  it('closes gracefully without displaying unsafe-preview warning when server returns HTTP 415 PREVIEW_NOT_SUPPORTED', async () => {
    vi.spyOn(apiClient, 'fetchRaw').mockRejectedValue(
      new ApiError(
        415,
        'PREVIEW_NOT_SUPPORTED',
        'Este tipo de archivo no admite vista previa segura en el navegador; descárgalo directamente.'
      )
    );
    const onClose = vi.fn();
    render(
      <BinaryPreviewModal
        file={makeFile('imagen.png', 'image/png', { id: 'bad-png', is_previewable: true })}
        onClose={onClose}
      />
    );

    await waitFor(() => {
      expect(onClose).toHaveBeenCalledTimes(1);
    });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.queryByText(/vista previa segura/i)).not.toBeInTheDocument();
  });

  it('renders English labels and human file type description when I18nProvider locale is en_US', async () => {
    render(
      <I18nProvider initialLocale="en_US">
        <BinaryPreviewModal file={makeFile('photo.png', 'image/png')} onClose={() => {}} />
      </I18nProvider>
    );

    await screen.findByRole('dialog', { name: 'photo.png' });
    expect(screen.getByText(/png image/i)).toBeInTheDocument();
    expect(screen.getByText('Read-only')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /download/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /maximize/i })).toBeInTheDocument();
  });
});
