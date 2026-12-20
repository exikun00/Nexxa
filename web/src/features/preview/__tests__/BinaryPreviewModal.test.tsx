import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { BinaryPreviewModal } from '../BinaryPreviewModal';
import { ToastProvider } from '../../../components/ui/Toast';
import { I18nProvider } from '../../../i18n';
import { apiClient, ApiError } from '../../../api/apiClient';
import * as filesApi from '../../files/filesApi';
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

  it('streams audio directly via preview-ticket URL without buffering Blob in RAM', async () => {
    const fetchRawSpy = vi.spyOn(apiClient, 'fetchRaw');
    const postSpy = vi.spyOn(apiClient, 'post').mockResolvedValue({
      ticket: 'audio-ticket',
      expires_in_seconds: 60,
      preview_url: '/api/v1/files/aud-1/preview?ticket=audio-ticket',
    });

    render(<BinaryPreviewModal file={makeFile('pista.mp3', 'audio/mpeg', { id: 'aud-1' })} onClose={() => {}} />);

    await waitFor(() => {
      const audio = document.querySelector('audio');
      expect(audio).not.toBeNull();
      expect(audio?.getAttribute('src')).toBe('/api/v1/files/aud-1/preview?ticket=audio-ticket');
    });
    expect(postSpy).toHaveBeenCalledWith(
      '/files/aud-1/preview-ticket',
      undefined,
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    );
    expect(fetchRawSpy).not.toHaveBeenCalled();
    expect(createObjectURLMock).not.toHaveBeenCalled();
  });

  it('streams video directly via preview-ticket URL with playsInline and draggable=false without Blob buffering', async () => {
    const fetchRawSpy = vi.spyOn(apiClient, 'fetchRaw');
    const postSpy = vi.spyOn(apiClient, 'post').mockResolvedValue({
      ticket: 'video-ticket',
      expires_in_seconds: 60,
      preview_url: '/api/v1/files/vid-1/preview?ticket=video-ticket',
    });

    render(<BinaryPreviewModal file={makeFile('clip.mp4', 'video/mp4', { id: 'vid-1' })} onClose={() => {}} />);

    await waitFor(() => {
      const video = document.querySelector('video');
      expect(video).not.toBeNull();
      expect(video?.getAttribute('src')).toBe('/api/v1/files/vid-1/preview?ticket=video-ticket');
      expect(video?.getAttribute('draggable')).toBe('false');
    });
    expect(postSpy).toHaveBeenCalledWith(
      '/files/vid-1/preview-ticket',
      undefined,
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    );
    expect(fetchRawSpy).not.toHaveBeenCalled();
    expect(createObjectURLMock).not.toHaveBeenCalled();
  });

  it('streams PDF via /trash/files/{id}/preview-ticket when customPreviewPath targets trash and never falls back to Blob on ticket error', async () => {
    const fetchRawSpy = vi.spyOn(apiClient, 'fetchRaw');
    const postSpy = vi.spyOn(apiClient, 'post').mockResolvedValue({
      ticket: 'trash-pdf-ticket',
      expires_in_seconds: 60,
      preview_url: '/api/v1/trash/files/pdf-9/preview?ticket=trash-pdf-ticket',
    });

    const { unmount } = render(
      <BinaryPreviewModal
        file={makeFile('contrato.pdf', 'application/pdf', { id: 'pdf-9' })}
        customPreviewPath="/trash/files/pdf-9/preview"
        onClose={() => {}}
      />
    );

    await waitFor(() => {
      const iframe = document.querySelector('iframe');
      expect(iframe).not.toBeNull();
      expect(iframe?.getAttribute('src')).toBe('/api/v1/trash/files/pdf-9/preview?ticket=trash-pdf-ticket');
    });
    expect(postSpy).toHaveBeenCalledWith(
      '/trash/files/pdf-9/preview-ticket',
      undefined,
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    );
    expect(fetchRawSpy).not.toHaveBeenCalled();
    expect(createObjectURLMock).not.toHaveBeenCalled();

    unmount();

    // If preview-ticket fails, show explicit error alert and NEVER fall back silently to fetchRaw/res.blob()
    postSpy.mockRejectedValueOnce(new ApiError(500, 'TICKET_ERROR', 'No se pudo emitir ticket de vista previa.'));
    render(<BinaryPreviewModal file={makeFile('pelicula.mp4', 'video/mp4', { id: 'vid-err' })} onClose={() => {}} />);

    expect(await screen.findByRole('alert')).toHaveTextContent('No se pudo emitir ticket de vista previa.');
    expect(fetchRawSpy).not.toHaveBeenCalled();
    expect(createObjectURLMock).not.toHaveBeenCalled();
  });

  it('shows an error toast instead of unhandled rejection when Download button fails inside BinaryPreviewModal', async () => {
    const user = userEvent.setup();
    vi.spyOn(apiClient, 'post').mockResolvedValue({
      ticket: 'vid-dl-err',
      expires_in_seconds: 60,
      preview_url: '/api/v1/files/vid-dl/preview?ticket=vid-dl-err',
    });
    vi.spyOn(filesApi, 'downloadAuthenticatedFile').mockRejectedValue(
      new ApiError(404, 'NOT_FOUND', 'El archivo ya no está disponible para descarga.')
    );

    render(
      <ToastProvider>
        <BinaryPreviewModal file={makeFile('demo.mp4', 'video/mp4', { id: 'vid-dl' })} onClose={() => {}} />
      </ToastProvider>
    );

    const downloadBtn = await screen.findByRole('button', { name: /descargar/i });
    await user.click(downloadBtn);

    expect(await screen.findByText('El archivo ya no está disponible para descarga.')).toBeInTheDocument();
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

  it('renews preview ticket on <video> error, restores currentTime and resumes playback on loadedmetadata, and caps retries to prevent loops', async () => {
    let now = 10_000;
    vi.spyOn(Date, 'now').mockImplementation(() => now);

    const postSpy = vi
      .spyOn(apiClient, 'post')
      .mockResolvedValueOnce({
        ticket: 'vid-tok-1',
        expires_in_seconds: 60,
        preview_url: '/api/v1/files/vid-long/preview?ticket=vid-tok-1',
      })
      .mockResolvedValueOnce({
        ticket: 'vid-tok-2',
        expires_in_seconds: 60,
        preview_url: '/api/v1/files/vid-long/preview?ticket=vid-tok-2',
      })
      .mockResolvedValueOnce({
        ticket: 'vid-tok-3',
        expires_in_seconds: 60,
        preview_url: '/api/v1/files/vid-long/preview?ticket=vid-tok-3',
      });

    render(
      <BinaryPreviewModal
        file={makeFile('pelicula.mp4', 'video/mp4', { id: 'vid-long' })}
        onClose={() => {}}
      />
    );

    let video: HTMLVideoElement | null = null;
    await waitFor(() => {
      video = document.querySelector('video');
      expect(video?.getAttribute('src')).toBe('/api/v1/files/vid-long/preview?ticket=vid-tok-1');
    });

    // Simulate active playback at 75.5s when the 60s preview ticket expires
    let storedTime = 75.5;
    const playMock = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(video!, 'currentTime', {
      configurable: true,
      get: () => storedTime,
      set: (val: number) => {
        storedTime = val;
      },
    });
    Object.defineProperty(video!, 'paused', { configurable: true, get: () => false });
    Object.defineProperty(video!, 'ended', { configurable: true, get: () => false });
    video!.play = playMock;

    fireEvent.error(video!);

    await waitFor(() => {
      expect(video!.getAttribute('src')).toBe('/api/v1/files/vid-long/preview?ticket=vid-tok-2');
    });
    expect(postSpy).toHaveBeenCalledTimes(2);

    // Browser resets currentTime to 0 when src reloads, then loadedmetadata restores 75.5 and calls play()
    storedTime = 0;
    fireEvent.loadedMetadata(video!);
    expect(storedTime).toBe(75.5);
    expect(playMock).toHaveBeenCalledTimes(1);

    // A second consecutive error (e.g. genuinely corrupt media) without canplay/playing MUST NOT loop
    now += 5_000;
    fireEvent.error(video!);
    await new Promise((r) => setTimeout(r, 30));
    expect(postSpy).toHaveBeenCalledTimes(2);

    // Once playback succeeds (onCanPlay), consecutive counter resets — but cooldown (2s) still applies
    fireEvent.canPlay(video!);
    now = 10_500; // only 500ms after first renewal at 10_000 -> blocked by 2s cooldown
    fireEvent.error(video!);
    await new Promise((r) => setTimeout(r, 30));
    expect(postSpy).toHaveBeenCalledTimes(2);

    // After cooldown (>2s) passes, another ticket expiry renews cleanly
    now = 13_000;
    fireEvent.error(video!);
    await waitFor(() => {
      expect(video!.getAttribute('src')).toBe('/api/v1/files/vid-long/preview?ticket=vid-tok-3');
    });
    expect(postSpy).toHaveBeenCalledTimes(3);
  });

  it('renews preview ticket on <audio> error preserving trashed scope and restores currentTime without auto-playing if paused', async () => {
    const postSpy = vi
      .spyOn(apiClient, 'post')
      .mockResolvedValueOnce({
        ticket: 'aud-tok-1',
        expires_in_seconds: 60,
        preview_url: '/api/v1/trash/files/aud-long/preview?ticket=aud-tok-1',
      })
      .mockResolvedValueOnce({
        ticket: 'aud-tok-2',
        expires_in_seconds: 60,
        preview_url: '/api/v1/trash/files/aud-long/preview?ticket=aud-tok-2',
      });

    render(
      <BinaryPreviewModal
        file={makeFile('podcast.mp3', 'audio/mpeg', { id: 'aud-long' })}
        customPreviewPath="/trash/files/aud-long/preview"
        onClose={() => {}}
      />
    );

    let audio: HTMLAudioElement | null = null;
    await waitFor(() => {
      audio = document.querySelector('audio');
      expect(audio?.getAttribute('src')).toBe('/api/v1/trash/files/aud-long/preview?ticket=aud-tok-1');
    });

    let storedTime = 120;
    const playMock = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(audio!, 'currentTime', {
      configurable: true,
      get: () => storedTime,
      set: (val: number) => {
        storedTime = val;
      },
    });
    Object.defineProperty(audio!, 'paused', { configurable: true, get: () => true });
    Object.defineProperty(audio!, 'ended', { configurable: true, get: () => false });
    audio!.play = playMock;

    fireEvent.error(audio!);

    await waitFor(() => {
      expect(audio!.getAttribute('src')).toBe('/api/v1/trash/files/aud-long/preview?ticket=aud-tok-2');
    });
    expect(postSpy).toHaveBeenNthCalledWith(
      2,
      '/trash/files/aud-long/preview-ticket',
      undefined,
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    );

    storedTime = 0;
    fireEvent.loadedMetadata(audio!);
    expect(storedTime).toBe(120);
    expect(playMock).not.toHaveBeenCalled();
  });

  it('opens external Markdown links in a new tab with rel="noopener noreferrer" while keeping hash links in-page', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      id: 'md-1',
      name: 'guia.md',
      mime_type: 'text/markdown',
      content: 'Visita [Nexxa Docs](https://example.com/docs) o salta a [Sección](#resumen).',
      updated_at: '2026-12-11T00:00:00Z',
    });

    render(
      <BinaryPreviewModal
        file={makeFile('guia.md', 'text/markdown', { id: 'md-1', is_plain_text: true })}
        onClose={() => {}}
      />
    );

    const externalLink = await screen.findByRole('link', { name: 'Nexxa Docs' });
    expect(externalLink).toHaveAttribute('href', 'https://example.com/docs');
    expect(externalLink).toHaveAttribute('target', '_blank');
    expect(externalLink).toHaveAttribute('rel', 'noopener noreferrer');

    const hashLink = screen.getByRole('link', { name: 'Sección' });
    expect(hashLink).toHaveAttribute('href', '#resumen');
    expect(hashLink).not.toHaveAttribute('target');
  });

  it('offers Retry button on preview-ticket failure and <img> load error, and warns before PDF ticket expiry with one-click reload', async () => {
    const user = userEvent.setup();
    const postSpy = vi
      .spyOn(apiClient, 'post')
      .mockRejectedValueOnce(new ApiError(503, 'TICKET_BUSY', 'Servicio ocupado al generar ticket.'))
      .mockResolvedValueOnce({
        ticket: 'pdf-tok-1',
        expires_in_seconds: 2, // triggers expiry banner after ~1s
        preview_url: '/api/v1/files/pdf-retry/preview?ticket=pdf-tok-1',
      })
      .mockResolvedValueOnce({
        ticket: 'pdf-tok-2',
        expires_in_seconds: 900,
        preview_url: '/api/v1/files/pdf-retry/preview?ticket=pdf-tok-2',
      });

    const { unmount } = render(
      <BinaryPreviewModal
        file={makeFile('manual.pdf', 'application/pdf', { id: 'pdf-retry' })}
        onClose={() => {}}
      />
    );

    // 1. Initial ticket error offers a Retry button that requests a fresh ticket
    expect(await screen.findByRole('alert')).toHaveTextContent('Servicio ocupado al generar ticket.');
    await user.click(screen.getByRole('button', { name: /reintentar/i }));

    await waitFor(() => {
      const iframe = document.querySelector('iframe');
      expect(iframe?.getAttribute('src')).toBe('/api/v1/files/pdf-retry/preview?ticket=pdf-tok-1');
    });

    // 2. Before ticket expires (expires_in_seconds = 2 -> warning after 1s), banner appears with reload button
    const expiringBanner = await screen.findByTestId('preview-ticket-expiring-banner', {}, { timeout: 2500 });
    expect(expiringBanner).toHaveTextContent(/expirar|caducado/i);

    await user.click(screen.getByRole('button', { name: /recargar vista previa/i }));
    await waitFor(() => {
      const iframe = document.querySelector('iframe');
      expect(iframe?.getAttribute('src')).toBe('/api/v1/files/pdf-retry/preview?ticket=pdf-tok-2');
    });
    expect(screen.queryByTestId('preview-ticket-expiring-banner')).not.toBeInTheDocument();
    expect(postSpy).toHaveBeenCalledTimes(3);
    unmount();

    // 3. <img> error displays alert + Retry button and reloads cleanly
    const fetchRawSpy = vi
      .spyOn(apiClient, 'fetchRaw')
      .mockImplementation(async () => new Response(new Blob(['img-bytes'])));
    render(<BinaryPreviewModal file={makeFile('banner.png', 'image/png', { id: 'img-retry' })} onClose={() => {}} />);

    const img = await screen.findByRole('img', { name: 'banner.png' });
    fireEvent.error(img);

    expect(await screen.findByRole('alert')).toHaveTextContent(/no se pudo cargar la previsualización/i);
    await user.click(screen.getByRole('button', { name: /reintentar/i }));
    expect(await screen.findByRole('img', { name: 'banner.png' })).toBeInTheDocument();
    expect(fetchRawSpy).toHaveBeenCalledTimes(2);
  });

  it('shows inline retry alert when <video> exhausts automatic ticket renewal and reloads with a fresh ticket on click', async () => {
    const user = userEvent.setup();
    const postSpy = vi
      .spyOn(apiClient, 'post')
      .mockResolvedValueOnce({
        ticket: 'vid-r-1',
        expires_in_seconds: 900,
        preview_url: '/api/v1/files/vid-r/preview?ticket=vid-r-1',
      })
      .mockResolvedValueOnce({
        ticket: 'vid-r-2',
        expires_in_seconds: 900,
        preview_url: '/api/v1/files/vid-r/preview?ticket=vid-r-2',
      })
      .mockResolvedValueOnce({
        ticket: 'vid-r-3',
        expires_in_seconds: 900,
        preview_url: '/api/v1/files/vid-r/preview?ticket=vid-r-3',
      });

    render(
      <BinaryPreviewModal
        file={makeFile('clip.mp4', 'video/mp4', { id: 'vid-r' })}
        onClose={() => {}}
      />
    );

    let video: HTMLVideoElement | null = null;
    await waitFor(() => {
      video = document.querySelector('video');
      expect(video?.getAttribute('src')).toBe('/api/v1/files/vid-r/preview?ticket=vid-r-1');
    });

    // 1st error -> auto-renews silently to vid-r-2
    fireEvent.error(video!);
    await waitFor(() => {
      expect(video?.getAttribute('src')).toBe('/api/v1/files/vid-r/preview?ticket=vid-r-2');
    });

    // 2nd consecutive error -> shows inline alert with Retry button
    fireEvent.error(video!);
    const mediaBanner = await screen.findByTestId('preview-media-error-banner');
    expect(mediaBanner).toHaveAttribute('role', 'alert');

    // Clicking Retry requests a fresh ticket (vid-r-3) and clears the banner
    await user.click(screen.getByRole('button', { name: /reintentar/i }));
    await waitFor(() => {
      const reloadedVideo = document.querySelector('video');
      expect(reloadedVideo?.getAttribute('src')).toBe('/api/v1/files/vid-r/preview?ticket=vid-r-3');
    });
    expect(screen.queryByTestId('preview-media-error-banner')).not.toBeInTheDocument();
    expect(postSpy).toHaveBeenCalledTimes(3);
  });
});
