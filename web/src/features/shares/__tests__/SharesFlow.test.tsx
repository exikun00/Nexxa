import { describe, expect, it, vi, afterEach } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { CreateShareModal } from '../CreateShareModal';
import { PublicSharePage } from '../PublicSharePage';
import { SharesPage } from '../SharesPage';
import { ThemeProvider } from '../../../hooks/useTheme';
import { AuthProvider } from '../../../hooks/useAuth';
import { ToastProvider } from '../../../components/ui/Toast';
import { RealtimeContext, type RealtimeEventHandler } from '../../../hooks/useRealtime';
import { apiClient, ApiError } from '../../../api/apiClient';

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
    await waitFor(() => {
      expect(document.documentElement.getAttribute('data-theme')).toBe('sakura');
      expect(document.documentElement.getAttribute('data-mode')).toBe('dark');
    });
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
    await waitFor(() => {
      expect(MockEventSource.instances).toHaveLength(1);
    });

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

  it('reloads SharesPage silently on SSE file.deleted, folder.deleted, file.purged, and folder.purged events', async () => {
    const rt = createMockRealtime();
    let currentItems = [
      {
        id: 'sh-file',
        token: 'tok-file',
        url: '/s/tok-file',
        target_type: 'file' as const,
        target_id: 'f-1',
        target_name: 'informe.pdf',
        has_password: false,
        max_downloads: null,
        download_count: 0,
        expires_at: null,
        is_revoked: false,
        created_at: '2026-12-08T09:00:00Z',
      },
      {
        id: 'sh-folder',
        token: 'tok-folder',
        url: '/s/tok-folder',
        target_type: 'folder' as const,
        target_id: 'dir-1',
        target_name: 'Proyectos',
        has_password: false,
        max_downloads: null,
        download_count: 0,
        expires_at: null,
        is_revoked: false,
        created_at: '2026-12-08T09:00:00Z',
      },
    ];

    const getSpy = vi.spyOn(apiClient, 'get').mockImplementation(async () => ({
      items: currentItems,
    }));

    render(
      <RealtimeContext.Provider value={rt.value}>
        <ToastProvider>
          <SharesPage />
        </ToastProvider>
      </RealtimeContext.Provider>
    );

    expect(await screen.findByText('informe.pdf')).toBeInTheDocument();
    expect(screen.getByText('Proyectos')).toBeInTheDocument();
    expect(getSpy).toHaveBeenCalledTimes(1);

    // Emit file.deleted -> silently reloads and removes informe.pdf
    currentItems = [currentItems[1]];
    act(() => {
      rt.emit('file.deleted', { file_id: 'f-1' });
    });

    await waitFor(() => {
      expect(getSpy).toHaveBeenCalledTimes(2);
      expect(screen.queryByText('informe.pdf')).not.toBeInTheDocument();
    });
    expect(screen.getByText('Proyectos')).toBeInTheDocument();

    // Emit folder.purged -> silently reloads and empties table
    currentItems = [];
    act(() => {
      rt.emit('folder.purged', { folder_id: 'dir-1' });
    });

    await waitFor(() => {
      expect(getSpy).toHaveBeenCalledTimes(3);
      expect(screen.getByText(/no hay enlaces compartidos/i)).toBeInTheDocument();
    });

    // Also reacts to folder.deleted and file.purged
    act(() => {
      rt.emit('folder.deleted', { folder_id: 'dir-2' });
      rt.emit('file.purged', { file_id: 'f-2' });
    });

    await waitFor(() => {
      expect(getSpy).toHaveBeenCalledTimes(5);
    });
  });

  it('supports editing and clearing expires_at in SharesPage edit modal via PATCH /shares/{id}', async () => {
    const initialShare = {
      id: 'sh-exp',
      token: 'tok-exp',
      url: '/s/tok-exp',
      target_type: 'file' as const,
      target_id: 'f-1',
      target_name: 'contrato.pdf',
      has_password: false,
      max_downloads: 5,
      download_count: 1,
      expires_at: null as string | null,
      is_revoked: false,
      created_at: '2026-12-08T09:00:00Z',
    };

    vi.spyOn(apiClient, 'get').mockResolvedValue({ items: [initialShare] });
    const patchSpy = vi
      .spyOn(apiClient, 'patch')
      .mockImplementationOnce(async (_path, body) => ({
        ...initialShare,
        expires_at: (body as { expires_at: string | null }).expires_at,
      }))
      .mockImplementationOnce(async () => ({
        ...initialShare,
        expires_at: null,
      }));

    const user = userEvent.setup();
    render(
      <ToastProvider>
        <SharesPage />
      </ToastProvider>
    );

    expect(await screen.findByText('contrato.pdf')).toBeInTheDocument();
    expect(screen.getByText(/sin expiración/i)).toBeInTheDocument();

    // 1. Open edit modal and set an expiration datetime
    await user.click(screen.getByRole('button', { name: /editar enlace contrato\.pdf/i }));
    const dialog = await screen.findByRole('dialog');
    const expInput = within(dialog).getByLabelText(/fecha de expiración/i);
    await user.type(expInput, '2027-06-15T14:30');
    await user.click(within(dialog).getByRole('button', { name: /guardar cambios/i }));

    // Default preferences use timezone_offset_min = -240 (GMT-04:00), so 14:30 local -> 18:30Z
    const expectedIso = '2027-06-15T18:30:00.000Z';
    await waitFor(() => {
      expect(patchSpy).toHaveBeenNthCalledWith(
        1,
        '/shares/sh-exp',
        expect.objectContaining({
          max_downloads: 5,
          expires_at: expectedIso,
        })
      );
    });
    expect(screen.queryByText(/sin expiración/i)).not.toBeInTheDocument();

    // 2. Re-open edit modal and remove expiration via checkbox -> sends expires_at: null
    await user.click(screen.getByRole('button', { name: /editar enlace contrato\.pdf/i }));
    const dialog2 = await screen.findByRole('dialog');
    await user.click(within(dialog2).getByLabelText(/quitar fecha de expiración/i));
    await user.click(within(dialog2).getByRole('button', { name: /guardar cambios/i }));

    await waitFor(() => {
      expect(patchSpy).toHaveBeenNthCalledWith(
        2,
        '/shares/sh-exp',
        expect.objectContaining({
          max_downloads: 5,
          expires_at: null,
        })
      );
    });
    expect(await screen.findByText(/sin expiración/i)).toBeInTheDocument();
  });

  it('converts expires_at using user prefs.timezone_offset_min in SharesPage edit modal and rejects invalid max_downloads', async () => {
    vi.spyOn(apiClient, 'refreshSession').mockResolvedValue({
      access_token: 'jwt-tz',
      expires_in_seconds: 900,
      user: {
        id: 'u-tz',
        username: 'angel',
        must_change_password: false,
        theme_color: 'periwinkle',
        theme_mode: 'light',
        locale: 'es_ES',
        time_format: '24h',
        timezone_offset_min: 120, // GMT+02:00
        trash_retention_days: 30,
        created_at: '2026-12-08T00:00:00Z',
        updated_at: '2026-12-08T00:00:00Z',
      },
    });

    const shareWithExpiry = {
      id: 'sh-tz',
      token: 'tok-tz',
      url: '/s/tok-tz',
      target_type: 'file' as const,
      target_id: 'f-tz',
      target_name: 'agenda.pdf',
      has_password: false,
      max_downloads: 3,
      download_count: 0,
      expires_at: '2027-06-15T12:30:00.000Z', // 14:30 in GMT+02:00
      is_revoked: false,
      created_at: '2026-12-08T09:00:00Z',
    };

    vi.spyOn(apiClient, 'get').mockResolvedValue({ items: [shareWithExpiry] });
    const patchSpy = vi.spyOn(apiClient, 'patch').mockImplementation(async (_path, body) => ({
      ...shareWithExpiry,
      ...(body as Partial<typeof shareWithExpiry>),
    }));

    const user = userEvent.setup();
    render(
      <ToastProvider>
        <ThemeProvider>
          <AuthProvider>
            <SharesPage />
          </AuthProvider>
        </ThemeProvider>
      </ToastProvider>
    );

    expect(await screen.findByText('agenda.pdf')).toBeInTheDocument();
    // Wait until AuthProvider resolves GMT+02:00 preference (table shows 14:30)
    await waitFor(() => {
      expect(screen.getByText(/14:30/)).toBeInTheDocument();
    });

    await user.click(screen.getByRole('button', { name: /editar enlace agenda\.pdf/i }));
    const dialog = await screen.findByRole('dialog');
    const expInput = within(dialog).getByLabelText(/^fecha de expiración \(opcional\)$/i) as HTMLInputElement;
    // Matches the GMT+02:00 value displayed in the table
    expect(expInput.value).toBe('2027-06-15T14:30');

    // Reject invalid max_downloads (0, negative, decimal) without calling PATCH
    const maxDlInput = within(dialog).getByLabelText(/límite máximo de descargas/i);
    await user.clear(maxDlInput);
    await user.type(maxDlInput, '0');
    await user.click(within(dialog).getByRole('button', { name: /guardar cambios/i }));

    expect(
      await screen.findByText(/el límite de descargas debe ser un número mayor o igual a 1/i)
    ).toBeInTheDocument();
    expect(patchSpy).not.toHaveBeenCalled();

    await user.clear(maxDlInput);
    await user.type(maxDlInput, '-4');
    await user.click(within(dialog).getByRole('button', { name: /guardar cambios/i }));
    expect(patchSpy).not.toHaveBeenCalled();

    await user.clear(maxDlInput);
    await user.type(maxDlInput, '2.5');
    await user.click(within(dialog).getByRole('button', { name: /guardar cambios/i }));
    expect(patchSpy).not.toHaveBeenCalled();

    // Valid integer + edited datetime in GMT+02:00 (16:45 -> 14:45Z) succeeds
    await user.clear(maxDlInput);
    await user.type(maxDlInput, '10');
    await user.clear(expInput);
    await user.type(expInput, '2027-06-15T16:45');
    await user.click(within(dialog).getByRole('button', { name: /guardar cambios/i }));

    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledWith(
        '/shares/sh-tz',
        expect.objectContaining({
          max_downloads: 10,
          expires_at: '2027-06-15T14:45:00.000Z',
        })
      );
    });
  });

  it('converts expires_at using prefs.timezone_offset_min in CreateShareModal and strictly rejects non-integer or non-positive maxDownloads', async () => {
    vi.spyOn(apiClient, 'refreshSession').mockResolvedValue({
      access_token: 'jwt-create-tz',
      expires_in_seconds: 900,
      user: {
        id: 'u-tz',
        username: 'angel',
        must_change_password: false,
        theme_color: 'periwinkle',
        theme_mode: 'light',
        locale: 'es_ES',
        time_format: '24h',
        timezone_offset_min: 120, // GMT+02:00
        trash_retention_days: 30,
        created_at: '2026-12-08T00:00:00Z',
        updated_at: '2026-12-08T00:00:00Z',
      },
    });
    vi.spyOn(apiClient, 'get').mockResolvedValue({ items: [] });
    const postSpy = vi.spyOn(apiClient, 'post').mockResolvedValue({
      id: 'sh-tz-new',
      token: 'tz-new-tok',
      url: '/s/tz-new-tok',
      target_type: 'file',
      target_id: 'f-tz-1',
      target_name: 'plan.pdf',
      has_password: false,
      max_downloads: 7,
      download_count: 0,
      expires_at: '2027-06-15T14:45:00.000Z',
      is_revoked: false,
      created_at: '2026-12-08T10:00:00Z',
    });

    const user = userEvent.setup();
    render(
      <ToastProvider>
        <ThemeProvider>
          <AuthProvider>
            <CreateShareModal target={{ type: 'file', id: 'f-tz-1', name: 'plan.pdf' }} onClose={() => {}} />
          </AuthProvider>
        </ThemeProvider>
      </ToastProvider>
    );

    const dialog = await screen.findByRole('dialog');
    // Wait for AuthProvider preferences (timezone_offset_min = 120) to settle
    await waitFor(() => {
      expect(apiClient.refreshSession).toHaveBeenCalled();
    });

    const expInput = within(dialog).getByLabelText(/fecha de expiración/i);
    const maxDlInput = within(dialog).getByLabelText(/límite de descargas/i);
    const submitBtn = within(dialog).getByRole('button', { name: /generar enlace/i });

    for (const invalidVal of ['0', '-1', '1.5', '1e2']) {
      fireEvent.change(maxDlInput, { target: { value: invalidVal } });
      await user.click(submitBtn);
      expect(await within(dialog).findByRole('alert')).toHaveTextContent(
        /el límite de descargas debe ser un número mayor o igual a 1/i
      );
      expect(postSpy).not.toHaveBeenCalled();
    }

    // Valid positive integer + datetime in GMT+02:00 (16:45 -> 14:45:00.000Z)
    fireEvent.change(maxDlInput, { target: { value: '7' } });
    fireEvent.change(expInput, { target: { value: '2027-06-15T16:45' } });
    await user.click(submitBtn);

    await waitFor(() => {
      expect(postSpy).toHaveBeenCalledWith('/shares', {
        target_type: 'file',
        target_id: 'f-tz-1',
        password: null,
        expires_at: '2027-06-15T14:45:00.000Z',
        max_downloads: 7,
      });
    });
  });

  it('pre-checks PublicSharePage before downloading, refreshes remaining_downloads after download, and handles 410/401 cleanly without navigating to raw JSON', async () => {
    const getSpy = vi
      .spyOn(apiClient, 'get')
      // 1. Initial load: 2 downloads remaining
      .mockResolvedValueOnce({
        token: 'checked-tok',
        target_type: 'file',
        requires_password: false,
        name: 'entrega.pdf',
        mime_type: 'application/pdf',
        size_bytes: 4096,
        file_count: null,
        expires_at: null,
        remaining_downloads: 2,
      })
      // 2. Pre-check before download #1: still active with 2 remaining
      .mockResolvedValueOnce({
        token: 'checked-tok',
        target_type: 'file',
        requires_password: false,
        name: 'entrega.pdf',
        mime_type: 'application/pdf',
        size_bytes: 4096,
        file_count: null,
        expires_at: null,
        remaining_downloads: 2,
      })
      // 3. Post-download refresh: server now reports 1 remaining
      .mockResolvedValueOnce({
        token: 'checked-tok',
        target_type: 'file',
        requires_password: false,
        name: 'entrega.pdf',
        mime_type: 'application/pdf',
        size_bytes: 4096,
        file_count: null,
        expires_at: null,
        remaining_downloads: 1,
      })
      // 4. Pre-check before download #2: link now exhausted (410)
      .mockRejectedValueOnce(new ApiError(410, 'SHARE_EXPIRED', 'Límite de descargas alcanzado.'));

    const clickedDownloads: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      clickedDownloads.push(this.getAttribute('href') ?? '');
    });

    const user = userEvent.setup();
    renderPublicShare('checked-tok');

    expect(await screen.findByText('entrega.pdf')).toBeInTheDocument();
    expect(screen.getByText(/descargas restantes: 2/i)).toBeInTheDocument();

    // Download #1: pre-checks, triggers download, then refreshes remaining_downloads to 1
    await user.click(screen.getByRole('button', { name: /descargar archivo/i }));
    await waitFor(() => {
      expect(clickedDownloads).toEqual(['/api/v1/public/shares/checked-tok/download']);
    });
    expect(await screen.findByText(/descargas restantes: 1/i)).toBeInTheDocument();

    // Download #2: pre-check gets 410 -> transitions cleanly to expired UI without clicking anchor
    await user.click(screen.getByRole('button', { name: /descargar archivo/i }));
    expect(await screen.findByText(/enlace no disponible/i)).toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent(/expirado o alcanzó su límite/i);
    expect(clickedDownloads).toHaveLength(1);
    expect(getSpy).toHaveBeenCalledTimes(4);
  });

  it('returns cleanly to password form in PublicSharePage when unlock expires before clicking Download', async () => {
    let now = 100_000;
    vi.spyOn(Date, 'now').mockImplementation(() => now);

    vi.spyOn(apiClient, 'get').mockResolvedValue({
      token: 'locked-exp',
      target_type: 'file',
      requires_password: true,
      name: null,
      mime_type: null,
      size_bytes: null,
      file_count: null,
      expires_at: null,
      remaining_downloads: null,
    });
    vi.spyOn(apiClient, 'post').mockResolvedValue({
      unlock_token: 'ephemeral-tok',
      expires_in_seconds: 600,
      share: {
        token: 'locked-exp',
        target_type: 'file',
        requires_password: true,
        name: 'secreto.pdf',
        mime_type: 'application/pdf',
        size_bytes: 1024,
        file_count: null,
        expires_at: null,
        remaining_downloads: 5,
      },
    });

    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});

    const user = userEvent.setup();
    renderPublicShare('locked-exp');

    await user.type(await screen.findByLabelText(/^contraseña$/i), 'clave123');
    await user.click(screen.getByRole('button', { name: /desbloquear/i }));
    expect(await screen.findByText('secreto.pdf')).toBeInTheDocument();

    // Advance past 600s unlock TTL
    now += 601_000;

    await user.click(screen.getByRole('button', { name: /descargar archivo/i }));

    // Returns cleanly to password form with clear alert and never initiates broken download
    expect(await screen.findByText(/enlace protegido con contraseña/i)).toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent(/acceso temporal expiró/i);
    expect(clickSpy).not.toHaveBeenCalled();
  });
});
