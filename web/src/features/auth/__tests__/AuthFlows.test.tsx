import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { AppRoutes } from '../../../App';
import { ThemeProvider } from '../../../hooks/useTheme';
import { ToastProvider } from '../../../components/ui/Toast';
import { AuthProvider } from '../../../hooks/useAuth';
import { apiClient, ApiError, AUTH_SYNC_CHANNEL_NAME } from '../../../api/apiClient';

function renderAt(initialPath: string) {
  return render(
    <MemoryRouter initialEntries={[initialPath]}>
      <ThemeProvider>
        <ToastProvider>
          <AuthProvider>
            <AppRoutes />
          </AuthProvider>
        </ToastProvider>
      </ThemeProvider>
    </MemoryRouter>
  );
}

describe('Authentication & First-Boot Flows', () => {
  beforeEach(() => {
    localStorage.clear();
    apiClient.setAccessToken(null);
    vi.spyOn(apiClient, 'refreshSession').mockResolvedValue(null);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('shows server error on invalid credentials', async () => {
    vi.spyOn(apiClient, 'post').mockRejectedValue(
      new ApiError(401, 'INVALID_CREDENTIALS', 'Usuario o contraseña incorrectos.')
    );
    const user = userEvent.setup();

    renderAt('/login');

    await user.type(screen.getByLabelText(/^usuario$/i), 'admin');
    await user.type(screen.getByLabelText(/^contraseña$/i), 'wrongpass');
    await user.click(screen.getByRole('button', { name: /entrar/i }));

    expect(await screen.findByRole('alert')).toHaveTextContent('Usuario o contraseña incorrectos.');
  });

  it('redirects must_change_password=true to /first-setup, validates form, and unlocks /files on completion', async () => {
    const postSpy = vi.spyOn(apiClient, 'post').mockResolvedValue({
      access_token: 'temp-jwt',
      expires_in_seconds: 900,
      user: {
        id: 'u1',
        username: 'admin',
        must_change_password: true,
        theme_color: 'periwinkle',
        theme_mode: 'light',
        created_at: '2026-12-08T00:00:00Z',
        updated_at: '2026-12-08T00:00:00Z',
      },
    });
    const putSpy = vi.spyOn(apiClient, 'put').mockResolvedValue({
      access_token: 'final-jwt',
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

    vi.spyOn(apiClient, 'get').mockResolvedValue({
      folder: null,
      breadcrumbs: [],
      folders: [],
      files: [],
    });

    const user = userEvent.setup();
    renderAt('/login');

    await user.type(screen.getByLabelText(/^usuario$/i), 'admin');
    await user.type(screen.getByLabelText(/^contraseña$/i), 'TempPass12345678');
    await user.click(screen.getByRole('button', { name: /entrar/i }));

    expect(await screen.findByText(/personaliza tu cuenta/i)).toBeInTheDocument();
    expect(postSpy).toHaveBeenCalledWith('/auth/login', {
      username: 'admin',
      password: 'TempPass12345678',
      client_type: 'web',
    });

    // Validation error when passwords do not match
    await user.type(screen.getByLabelText(/contraseña temporal actual/i), 'TempPass12345678');
    const userInput = screen.getByLabelText(/nuevo nombre de usuario/i);
    await user.clear(userInput);
    await user.type(userInput, 'angel');
    await user.type(screen.getByLabelText(/^nueva contraseña$/i), 'StrongPass#2026');
    await user.type(screen.getByLabelText(/confirmar nueva contraseña/i), 'Different#2026');
    await user.click(screen.getByRole('button', { name: /guardar y continuar/i }));

    expect(await screen.findByRole('alert')).toHaveTextContent(/no coinciden/i);

    // Fix confirm password and submit
    const confirmInput = screen.getByLabelText(/confirmar nueva contraseña/i);
    await user.clear(confirmInput);
    await user.type(confirmInput, 'StrongPass#2026');
    await user.click(screen.getByRole('button', { name: /guardar y continuar/i }));

    await waitFor(() => {
      expect(putSpy).toHaveBeenCalledWith('/account/credentials', {
        current_password: 'TempPass12345678',
        new_username: 'angel',
        new_password: 'StrongPass#2026',
      });
    });

    expect(await screen.findByText(/mi espacio/i)).toBeInTheDocument();
  });

  it('hides theme switcher on login and settings removes hex color codes', async () => {
    renderAt('/login');

    expect(await screen.findByText(/iniciar sesión en nexxa/i)).toBeInTheDocument();
    expect(screen.queryByRole('group', { name: /selector de tema/i })).not.toBeInTheDocument();
    expect(screen.queryByText(/#FDE2E4/i)).not.toBeInTheDocument();
  });

  it('automatically logs out and redirects to /login when SSE pushes a session revoked event', async () => {
    const encoder = new TextEncoder();
    const sseRef: { push: ((chunk: string) => void) | null } = { push: null };

    const sseStream = new ReadableStream<Uint8Array>({
      start(controller) {
        sseRef.push = (chunk: string) => {
          controller.enqueue(encoder.encode(chunk));
        };
        controller.enqueue(encoder.encode('event: connected\ndata: {"status":"active"}\n\n'));
      },
    });

    vi.spyOn(apiClient, 'refreshSession').mockImplementation(async () => {
      apiClient.setAccessToken('active-jwt-token');
      return {
        access_token: 'active-jwt-token',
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
      };
    });

    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/account/sessions') return { items: [] };
      return { folder: null, breadcrumbs: [], folders: [], files: [] };
    });

    vi.spyOn(window, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof Request ? input.url : String(input);
      if (url.includes('/auth/session-events')) {
        return new Response(sseStream, {
          status: 200,
          headers: { 'Content-Type': 'text/event-stream' },
        });
      }
      return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } });
    });

    renderAt('/settings');

    // Settings renders palettes without hex color codes
    expect(await screen.findByText('Rose Blush')).toBeInTheDocument();
    expect(screen.queryByText('#FDE2E4')).not.toBeInTheDocument();

    // Remote device revokes this session -> SSE pushes revoked event
    sseRef.push?.('event: revoked\ndata: {"reason":"session_revoked"}\n\n');

    // Client is automatically kicked back to /login without page reload
    expect(await screen.findByText(/iniciar sesión en nexxa/i)).toBeInTheDocument();
    expect(apiClient.getAccessToken()).toBeNull();
  });

  it('syncs token_updated and logged_out across tabs via BroadcastChannel without storing JWT in storage', async () => {
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      folder: null,
      breadcrumbs: [],
      folders: [],
      files: [],
    });

    const siblingChannel = new BroadcastChannel(AUTH_SYNC_CHANNEL_NAME);
    try {
      renderAt('/login');
      expect(await screen.findByText(/iniciar sesión en nexxa/i)).toBeInTheDocument();

      // Sibling tab logs in / rotates session and broadcasts token_updated.
      siblingChannel.postMessage({
        type: 'token_updated',
        accessToken: 'synced-cross-tab-jwt',
        expiresInSeconds: 900,
        senderId: 'sibling-tab-1',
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

      expect(await screen.findByText(/mi espacio/i)).toBeInTheDocument();
      expect(apiClient.getAccessToken()).toBe('synced-cross-tab-jwt');
      expect(localStorage.getItem('access_token')).toBeNull();
      expect(sessionStorage.length).toBe(0);

      // Sibling tab logs out and broadcasts logged_out.
      siblingChannel.postMessage({
        type: 'logged_out',
        reason: 'logout',
        senderId: 'sibling-tab-1',
      });

      expect(await screen.findByText(/iniciar sesión en nexxa/i)).toBeInTheDocument();
      expect(apiClient.getAccessToken()).toBeNull();
    } finally {
      siblingChannel.close();
    }
  });
});
