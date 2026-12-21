import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { RouterProvider } from 'react-router-dom';
import { createAppRouter } from '../../../App';
import { ThemeProvider } from '../../../hooks/useTheme';
import { ToastProvider } from '../../../components/ui/Toast';
import { AuthProvider } from '../../../hooks/useAuth';
import { apiClient, ApiError, AUTH_SYNC_CHANNEL_NAME } from '../../../api/apiClient';
import type { AuthTokenResponse } from '../../../types/api';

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

function renderAt(initialPath: string) {
  const router = createAppRouter([initialPath]);
  return {
    router,
    ...render(
      <ThemeProvider>
        <ToastProvider>
          <AuthProvider>
            <RouterProvider router={router} />
          </AuthProvider>
        </ToastProvider>
      </ThemeProvider>
    ),
  };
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

    await user.type(await screen.findByLabelText(/^usuario$/i), 'admin');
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

    await user.type(await screen.findByLabelText(/^usuario$/i), 'admin');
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

  it('shows a loading spinner on /login while useAuth().isLoading is true and avoids flashing the form before redirect', async () => {
    let resolveRefresh!: (val: AuthTokenResponse | null) => void;
    vi.spyOn(apiClient, 'refreshSession').mockImplementation(
      () =>
        new Promise<AuthTokenResponse | null>((resolve) => {
          resolveRefresh = resolve;
        })
    );
    vi.spyOn(apiClient, 'get').mockResolvedValue({
      folder: null,
      breadcrumbs: [],
      folders: [],
      files: [],
    });

    renderAt('/login');

    expect(screen.getByRole('status')).toBeInTheDocument();
    expect(screen.queryByLabelText(/^usuario$/i)).not.toBeInTheDocument();

    await act(async () => {
      resolveRefresh({
        access_token: 'valid-jwt',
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
      await Promise.resolve();
    });

    expect(await screen.findByText(/mi espacio/i)).toBeInTheDocument();
    expect(screen.queryByLabelText(/^usuario$/i)).not.toBeInTheDocument();
  });

  it('shows a loading spinner on /first-setup while useAuth().isLoading is true instead of prematurely redirecting to /login', async () => {
    let resolveRefresh!: (val: AuthTokenResponse | null) => void;
    vi.spyOn(apiClient, 'refreshSession').mockImplementation(
      () =>
        new Promise<AuthTokenResponse | null>((resolve) => {
          resolveRefresh = resolve;
        })
    );

    const { router } = renderAt('/first-setup');

    expect(screen.getByRole('status')).toBeInTheDocument();
    expect(router.state.location.pathname).toBe('/first-setup');
    expect(screen.queryByText(/iniciar sesión en nexxa/i)).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/contraseña temporal actual/i)).not.toBeInTheDocument();

    await act(async () => {
      resolveRefresh({
        access_token: 'temp-jwt',
        expires_in_seconds: 900,
        user: {
          id: 'u1',
          username: 'initial-admin',
          must_change_password: true,
          theme_color: 'periwinkle',
          theme_mode: 'light',
          created_at: '2026-12-08T00:00:00Z',
          updated_at: '2026-12-08T00:00:00Z',
        },
      });
      await Promise.resolve();
    });

    expect(await screen.findByText(/personaliza tu cuenta/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/nuevo nombre de usuario/i)).toHaveValue('initial-admin');
    expect(router.state.location.pathname).toBe('/first-setup');
  });
});
