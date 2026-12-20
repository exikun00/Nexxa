import { describe, expect, it, vi, afterEach } from 'vitest';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { CreateShareModal } from '../CreateShareModal';
import { PublicSharePage } from '../PublicSharePage';
import { SharesPage } from '../SharesPage';
import { ThemeProvider } from '../../../hooks/useTheme';
import { ToastProvider } from '../../../components/ui/Toast';
import { apiClient, ApiError } from '../../../api/apiClient';

class MockEventSource {
  static instances: MockEventSource[] = [];
  url: string;
  closed = false;
  listeners = new Map<string, Set<(ev: MessageEvent) => void>>();

  constructor(url: string) {
    this.url = url;
    MockEventSource.instances.push(this);
  }

  addEventListener(type: string, fn: (ev: MessageEvent) => void) {
    let bucket = this.listeners.get(type);
    if (!bucket) {
      bucket = new Set();
      this.listeners.set(type, bucket);
    }
    bucket.add(fn);
  }

  removeEventListener(type: string, fn: (ev: MessageEvent) => void) {
    this.listeners.get(type)?.delete(fn);
  }

  emit(type: string, data: unknown) {
    const bucket = this.listeners.get(type);
    if (!bucket) return;
    const ev = { data: JSON.stringify(data) } as MessageEvent;
    for (const fn of bucket) fn(ev);
  }

  close() {
    this.closed = true;
  }
}

function renderPublicShare(token = 'tok123') {
  return render(
    <MemoryRouter initialEntries={[`/s/${token}`]}>
      <ThemeProvider>
        <ToastProvider>
          <Routes>
            <Route path="/s/:token" element={<PublicSharePage />} />
          </Routes>
        </ToastProvider>
      </ThemeProvider>
    </MemoryRouter>
  );
}

describe('SharesFlow (CreateShareModal, SharesPage & PublicSharePage)', () => {
  const originalEventSource = globalThis.EventSource;

  afterEach(() => {
    MockEventSource.instances = [];
    globalThis.EventSource = originalEventSource;
    vi.restoreAllMocks();
  });

  it('creates a password-protected share link, lists existing links, copies via fallback, and supports stop-sharing', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      items: [
        {
          id: 'sh-existing',
          token: 'oldtoken',
          url: '/s/oldtoken',
          target_type: 'folder',
          target_id: 'f-1',
          target_name: 'Documentos',
          has_password: false,
          max_downloads: null,
          download_count: 2,
          expires_at: null,
          is_revoked: false,
          created_at: '2026-12-08T09:00:00Z',
        },
      ],
    });
    const postSpy = vi.spyOn(apiClient, 'post').mockResolvedValue({
      id: 'sh-1',
      token: 'abc123token',
      url: '/s/abc123token',
      target_type: 'folder',
      target_id: 'f-1',
      target_name: 'Documentos',
      has_password: true,
      max_downloads: 5,
      download_count: 0,
      expires_at: null,
      is_revoked: false,
      created_at: '2026-12-08T10:00:00Z',
    });
    const deleteSpy = vi.spyOn(apiClient, 'delete').mockResolvedValue({ revoked: 2 });

    const user = userEvent.setup();

    const origClipboard = navigator.clipboard;
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true });
    const execSpy = vi.fn().mockReturnValue(true);
    document.execCommand = execSpy;

    try {
      render(
        <ToastProvider>
          <CreateShareModal target={{ type: 'folder', id: 'f-1', name: 'Documentos' }} onClose={() => {}} />
        </ToastProvider>
      );

      expect(await screen.findByText(/\/s\/oldtoken/)).toBeInTheDocument();

      await user.click(screen.getByLabelText(/proteger con contraseña/i));
      await user.type(screen.getByLabelText(/contraseña del enlace/i), 'Clave2026');
      await user.type(screen.getByLabelText(/límite de descargas/i), '5');
      await user.click(screen.getByRole('button', { name: /generar enlace/i }));

      await waitFor(() => {
        expect(postSpy).toHaveBeenCalledWith('/shares', {
          target_type: 'folder',
          target_id: 'f-1',
          password: 'Clave2026',
          expires_at: null,
          max_downloads: 5,
        });
      });

      const urlInput = await screen.findByLabelText(/enlace recién generado/i);
      expect((urlInput as HTMLInputElement).value).toContain('/s/abc123token');

      await user.click(screen.getByRole('button', { name: /^copiar$/i }));
      await waitFor(() => {
        expect(execSpy).toHaveBeenCalledWith('copy');
      });

      await user.click(screen.getByRole('button', { name: /dejar de compartir/i }));
      await waitFor(() => {
        expect(deleteSpy).toHaveBeenCalledWith('/shares?target_type=folder&target_id=f-1');
      });
    } finally {
      Object.defineProperty(navigator, 'clipboard', { value: origClipboard, configurable: true });
    }
  });

  it('permanently removes revoked rows in SharesPage without showing Revocado badges', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      items: [
        {
          id: 'sh-1',
          token: 'tok-1',
          url: '/s/tok-1',
          target_type: 'file',
          target_id: 'f-1',
          target_name: 'manual.pdf',
          has_password: false,
          max_downloads: null,
          download_count: 1,
          expires_at: null,
          is_revoked: false,
          created_at: '2026-12-08T09:00:00Z',
        },
        {
          id: 'sh-2',
          token: 'tok-2',
          url: '/s/tok-2',
          target_type: 'folder',
          target_id: 'dir-2',
          target_name: 'Fotos',
          has_password: true,
          max_downloads: 5,
          download_count: 0,
          expires_at: null,
          is_revoked: false,
          created_at: '2026-12-08T10:00:00Z',
        },
      ],
    });
    const delSpy = vi.spyOn(apiClient, 'delete').mockResolvedValue({});
    const user = userEvent.setup();

    render(
      <ToastProvider>
        <SharesPage />
      </ToastProvider>
    );

    expect(await screen.findByText('manual.pdf')).toBeInTheDocument();
    expect(screen.getByText('Fotos')).toBeInTheDocument();

    // Revoking single link removes the row completely (never shows "Revocado")
    await user.click(screen.getByRole('button', { name: /revocar enlace manual\.pdf/i }));
    await waitFor(() => {
      expect(delSpy).toHaveBeenCalledWith('/shares/sh-1');
    });
    expect(screen.queryByText('manual.pdf')).not.toBeInTheDocument();
    expect(screen.queryByText(/revocado/i)).not.toBeInTheDocument();

    // Stop sharing all requires confirmation and clears list
    await user.click(screen.getByRole('button', { name: /dejar de compartir todo/i }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: /dejar de compartir todo/i }));
    await waitFor(() => {
      expect(delSpy).toHaveBeenCalledWith('/shares');
    });
    expect(await screen.findByText(/no hay enlaces compartidos/i)).toBeInTheDocument();
  });

  it('renders open folder share with .zip download link, applies data-theme/data-mode, and reacts live to SSE theme.updated and share.revoked', async () => {
    globalThis.EventSource = MockEventSource as unknown as typeof EventSource;
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      token: 'open-folder',
      target_type: 'folder',
      requires_password: false,
      name: 'FotosViaje',
      mime_type: 'application/zip',
      size_bytes: 10240,
      file_count: 4,
      expires_at: null,
      remaining_downloads: 3,
      theme_color: 'sakura',
      theme_mode: 'dark',
    });

    const clickedDownloads: Array<{ href: string; download: string | null }> = [];
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      clickedDownloads.push({
        href: this.getAttribute('href') ?? '',
        download: this.getAttribute('download'),
      });
    });

    const user = userEvent.setup();
    const { container } = renderPublicShare('open-folder');

    expect(await screen.findByText('FotosViaje')).toBeInTheDocument();
    expect(document.documentElement.getAttribute('data-theme')).toBe('sakura');
    expect(document.documentElement.getAttribute('data-mode')).toBe('dark');
    // Must use a Button (zero <a> tags in DOM so browser hover URL preview never appears)
    expect(container.querySelectorAll('a')).toHaveLength(0);
    const dlButton = screen.getByRole('button', { name: /descargar carpeta \(\.zip\)/i });
    await user.click(dlButton);
    expect(clickedDownloads).toEqual([
      { href: '/api/v1/public/shares/open-folder/download', download: '' },
    ]);

    // Public EventSource connected
    expect(MockEventSource.instances).toHaveLength(1);
    expect(MockEventSource.instances[0].url).toBe('/api/v1/public/shares/open-folder/events');

    // Live theme.updated event changes data-theme and data-mode without page reload
    act(() => {
      MockEventSource.instances[0].emit('theme.updated', { theme_color: 'mint', theme_mode: 'light' });
    });

    await waitFor(() => {
      expect(document.documentElement.getAttribute('data-theme')).toBe('mint');
      expect(document.documentElement.getAttribute('data-mode')).toBe('light');
    });

    // Live share.revoked event immediately shows unavailable state
    act(() => {
      MockEventSource.instances[0].emit('share.revoked', {});
    });

    expect(await screen.findByText(/enlace no disponible/i)).toBeInTheDocument();
    expect(MockEventSource.instances[0].closed).toBe(true);
  });

  it('handles password-protected public share: hides name, shows 401 error, then unlocks and reveals download without reconnecting EventSource', async () => {
    globalThis.EventSource = MockEventSource as unknown as typeof EventSource;
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      token: 'locked-1',
      target_type: 'file',
      requires_password: true,
      name: null,
      mime_type: null,
      size_bytes: null,
      file_count: null,
      expires_at: null,
      remaining_downloads: null,
    });

    const postSpy = vi
      .spyOn(apiClient, 'post')
      .mockRejectedValueOnce(new ApiError(401, 'INVALID_CREDENTIALS', 'Contraseña incorrecta.'))
      .mockResolvedValueOnce({
        unlock_token: 'ephemeral-unlock-tok',
        expires_in_seconds: 600,
        share: {
          token: 'locked-1',
          target_type: 'file',
          requires_password: true,
          name: 'contrato.pdf',
          mime_type: 'application/pdf',
          size_bytes: 20480,
          file_count: null,
          expires_at: null,
          remaining_downloads: 2,
        },
      });

    const clickedDownloads: Array<{ href: string; download: string | null }> = [];
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      clickedDownloads.push({
        href: this.getAttribute('href') ?? '',
        download: this.getAttribute('download'),
      });
    });

    const user = userEvent.setup();
    const { container } = renderPublicShare('locked-1');

    expect(await screen.findByText(/enlace protegido con contraseña/i)).toBeInTheDocument();
    expect(screen.queryByText('contrato.pdf')).not.toBeInTheDocument();
    expect(MockEventSource.instances).toHaveLength(1);

    const pwInput = screen.getByLabelText(/^contraseña$/i);
    await user.type(pwInput, 'mala');
    await user.click(screen.getByRole('button', { name: /desbloquear/i }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Contraseña incorrecta.');

    await user.clear(pwInput);
    await user.type(pwInput, 'buena');
    await user.click(screen.getByRole('button', { name: /desbloquear/i }));

    expect(await screen.findByText('contrato.pdf')).toBeInTheDocument();
    expect(postSpy).toHaveBeenCalledTimes(2);
    expect(MockEventSource.instances).toHaveLength(1);
    expect(MockEventSource.instances[0].closed).toBe(false);
    expect(container.querySelectorAll('a')).toHaveLength(0);
    const dlButton = screen.getByRole('button', { name: /descargar archivo/i });
    await user.click(dlButton);
    expect(clickedDownloads).toEqual([
      { href: '/api/v1/public/shares/locked-1/download', download: '' },
    ]);
    expect(clickedDownloads[0].href).not.toContain('unlock=');
    expect(clickedDownloads[0].href).not.toContain('ephemeral-unlock-tok');
  });

  it('displays clean expired message on 410 SHARE_EXPIRED', async () => {
    vi.spyOn(apiClient, 'get').mockRejectedValue(
      new ApiError(410, 'SHARE_EXPIRED', 'Enlace expirado.')
    );

    renderPublicShare('expired-1');

    expect(await screen.findByRole('alert')).toHaveTextContent(/expirado o alcanzó su límite/i);
  });

  it('shows inline error with Retry in CreateShareModal instead of pretending 0 active links when GET /shares fails', async () => {
    const getSpy = vi
      .spyOn(apiClient, 'get')
      .mockRejectedValueOnce(new ApiError(500, 'INTERNAL_ERROR', 'Error consultando enlaces en el servidor.'))
      .mockResolvedValueOnce({
        items: [
          {
            id: 'sh-recovered',
            token: 'recovered-tok',
            url: '/s/recovered-tok',
            target_type: 'file',
            target_id: 'f-99',
            target_name: 'reporte.pdf',
            has_password: false,
            max_downloads: null,
            download_count: 1,
            expires_at: null,
            is_revoked: false,
            created_at: '2026-12-08T10:00:00Z',
          },
        ],
      });

    const user = userEvent.setup();
    render(
      <ToastProvider>
        <CreateShareModal target={{ type: 'file', id: 'f-99', name: 'reporte.pdf' }} onClose={() => {}} />
      </ToastProvider>
    );

    const errBanner = await screen.findByTestId('share-links-error');
    expect(errBanner).toHaveTextContent('Error consultando enlaces en el servidor.');
    expect(screen.queryByText(/todavía no tiene enlaces activos/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/enlaces activos \(0\)/i)).not.toBeInTheDocument();

    await user.click(within(errBanner).getByRole('button', { name: /reintentar/i }));

    expect(await screen.findByText(/\/s\/recovered-tok/)).toBeInTheDocument();
    expect(screen.queryByTestId('share-links-error')).not.toBeInTheDocument();
    expect(getSpy).toHaveBeenCalledTimes(2);
  });
});
