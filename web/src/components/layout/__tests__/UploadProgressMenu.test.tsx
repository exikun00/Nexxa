import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { AppLayout } from '../AppLayout';
import { UploadProvider, useUploads } from '../../../hooks/useUploads';
import { ToastProvider } from '../../ui/Toast';
import { ThemeProvider } from '../../../hooks/useTheme';
import { AuthProvider } from '../../../hooks/useAuth';
import { apiClient } from '../../../api/apiClient';
import * as filesApi from '../../../features/files/filesApi';

function TriggerUploadButton() {
  const { enqueueFiles } = useUploads();
  return (
    <button
      type="button"
      onClick={() => {
        const f = new File(['hello'], 'demo.mp3', { type: 'audio/mpeg' });
        enqueueFiles([f], null);
      }}
    >
      Trigger Upload
    </button>
  );
}

describe('UploadProgressMenu & AppLayout', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    vi.spyOn(apiClient, 'refreshSession').mockResolvedValue({
      access_token: 'jwt-1',
      expires_in_seconds: 900,
      user: {
        id: 'u1',
        username: 'angel',
        must_change_password: false,
        theme_color: 'periwinkle',
        theme_mode: 'light',
        created_at: '2026-12-08T00:00:00Z',
        updated_at: '2026-12-08T00:00:00Z',
      },
    });
    vi.spyOn(window, 'fetch').mockResolvedValue(new Response(null, { status: 204 }));
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('renders a compact 40x40 circular SVG progress ring with centered percentage, responsive popover without technical copy, mobile-safe header, and starts empty on fresh mount', async () => {
    const callbacks: {
      progress: ((p: number) => void) | null;
      resolve: ((val: never) => void) | null;
    } = { progress: null, resolve: null };

    vi.spyOn(filesApi, 'uploadFileWithProgress').mockImplementation((_file, _folderId, onProgress) => {
      callbacks.progress = onProgress;
      const promise = new Promise<never>((resolve) => {
        callbacks.resolve = resolve;
      });
      return { promise, abort: vi.fn() };
    });

    const user = userEvent.setup();
    const { unmount } = render(
      <MemoryRouter>
        <ThemeProvider>
          <ToastProvider>
            <AuthProvider>
              <UploadProvider>
                <AppLayout>
                  <TriggerUploadButton />
                </AppLayout>
              </UploadProvider>
            </AuthProvider>
          </ToastProvider>
        </ThemeProvider>
      </MemoryRouter>
    );

    expect(await screen.findByText('angel')).toBeInTheDocument();
    // Sidebar must NOT contain theme switcher anymore
    expect(screen.queryByRole('group', { name: /selector de tema/i })).not.toBeInTheDocument();

    // Header search button and wrapper use min-w-0 to prevent horizontal overflow on mobile
    const searchBtn = screen.getByRole('button', { name: /buscar archivos y notas/i });
    expect(searchBtn.className).toContain('min-w-0');
    expect(searchBtn.parentElement?.className).toContain('min-w-0');

    // Initially empty (no upload ring)
    expect(screen.queryByRole('button', { name: /subiendo|subidas recientes/i })).not.toBeInTheDocument();

    // Start upload and report 45% progress
    await user.click(screen.getByRole('button', { name: /trigger upload/i }));
    callbacks.progress?.(45);

    const indicator = await screen.findByRole('button', { name: /subiendo 1 archivo\(s\): 45%/i });
    expect(indicator.className).toContain('h-10');
    expect(indicator.className).toContain('w-10');
    expect(indicator.className).toContain('shrink-0');
    expect(indicator).toHaveTextContent('45%');

    // Verify circular SVG progress ring with track and progress circle
    const svg = indicator.querySelector('svg');
    expect(svg).not.toBeNull();
    expect(svg?.getAttribute('viewBox')).toBe('0 0 40 40');
    const circles = svg?.querySelectorAll('circle') ?? [];
    expect(circles).toHaveLength(2);
    expect(circles[1].getAttribute('stroke-dasharray')).toBeTruthy();
    expect(circles[1].getAttribute('stroke-dashoffset')).toBeTruthy();

    // Open responsive popover to inspect uploading file
    await user.click(indicator);
    const dialog = await screen.findByRole('dialog', { name: /lista de subidas/i });
    expect(dialog.className).toContain('fixed');
    expect(dialog.className).toContain('left-3');
    expect(dialog.className).toContain('right-3');
    expect(dialog.className).toContain('sm:absolute');
    expect(dialog.className).toContain('sm:right-0');
    expect(dialog.className).toContain('sm:w-80');
    expect(screen.getByText('demo.mp3')).toBeInTheDocument();
    expect(screen.queryByText(/solo sesión actual/i)).not.toBeInTheDocument();

    // Complete upload
    callbacks.resolve?.({
      id: 'f-1',
      folder_id: null,
      name: 'demo.mp3',
      mime_type: 'audio/mpeg',
      size_bytes: 5,
      sha256: 'abc',
      is_plain_text: false,
      is_previewable: true,
      created_at: '2026-12-08T10:00:00Z',
      updated_at: '2026-12-08T10:00:00Z',
    } as never);

    await waitFor(() => {
      expect(screen.getByText('Subido')).toBeInTheDocument();
    });

    // Global window dragover/drop with Files must be prevented to block accidental tab navigation
    const dragOverEv = new Event('dragover', { cancelable: true });
    Object.defineProperty(dragOverEv, 'dataTransfer', { value: { types: ['Files'] } });
    window.dispatchEvent(dragOverEv);
    expect(dragOverEv.defaultPrevented).toBe(true);

    const dropEv = new Event('drop', { cancelable: true });
    Object.defineProperty(dropEv, 'dataTransfer', { value: { types: ['Files'] } });
    window.dispatchEvent(dropEv);
    expect(dropEv.defaultPrevented).toBe(true);

    // Simulate page reload (unmount + fresh mount) -> upload list must be empty
    unmount();
    render(
      <MemoryRouter>
        <ThemeProvider>
          <ToastProvider>
            <AuthProvider>
              <UploadProvider>
                <AppLayout />
              </UploadProvider>
            </AuthProvider>
          </ToastProvider>
        </ThemeProvider>
      </MemoryRouter>
    );

    expect(await screen.findByText('angel')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /subiendo|subidas recientes/i })).not.toBeInTheDocument();
  });

  it('rejects files exceeding max_upload_bytes immediately with a danger alert and never starts XHR upload', async () => {
    vi.spyOn(window, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof Request ? input.url : String(input);
      if (url.includes('/health')) {
        return new Response(JSON.stringify({ status: 'ok', max_upload_bytes: 512 * 1024 * 1024 }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response(null, { status: 204 });
    });

    const uploadSpy = vi.spyOn(filesApi, 'uploadFileWithProgress');

    function TriggerOversizedUploadButton() {
      const { enqueueFiles } = useUploads();
      return (
        <button
          type="button"
          onClick={() => {
            const hugeFile = new File(['x'], 'pelicula-900mb.mkv', { type: 'video/x-matroska' });
            Object.defineProperty(hugeFile, 'size', { value: 900 * 1024 * 1024 });
            enqueueFiles([hugeFile], null);
          }}
        >
          Upload Huge
        </button>
      );
    }

    const user = userEvent.setup();
    render(
      <MemoryRouter>
        <ThemeProvider>
          <ToastProvider>
            <AuthProvider>
              <UploadProvider>
                <AppLayout>
                  <TriggerOversizedUploadButton />
                </AppLayout>
              </UploadProvider>
            </AuthProvider>
          </ToastProvider>
        </ThemeProvider>
      </MemoryRouter>
    );

    expect(await screen.findByText('angel')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /upload huge/i }));

    expect(await screen.findByText(/supera el límite máximo permitido de 512\.0 MB/i)).toBeInTheDocument();
    expect(uploadSpy).not.toHaveBeenCalled();
  });
});
