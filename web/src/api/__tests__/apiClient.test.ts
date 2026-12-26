import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { ApiClient, ApiError, AUTH_REFRESH_LOCK_NAME } from '../apiClient';
import { LOCALE_STORAGE_KEY } from '../../i18n';
import type { UserProfile } from '../../types/api';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

const sampleUser: UserProfile = {
  id: 'u1',
  username: 'angel',
  must_change_password: false,
  theme_color: 'periwinkle',
  theme_mode: 'light',
  created_at: '2026-12-08T00:00:00Z',
  updated_at: '2026-12-08T00:00:00Z',
};

describe('ApiClient', () => {
  const createdClients: ApiClient[] = [];

  function makeClient(channelName: string | null = null): ApiClient {
    const client = new ApiClient({ syncChannelName: channelName });
    createdClients.push(client);
    return client;
  }

  beforeEach(() => {
    localStorage.clear();
    sessionStorage.clear();
  });

  afterEach(() => {
    while (createdClients.length > 0) {
      createdClients.pop()?.dispose();
    }
    vi.restoreAllMocks();
  });

  it('refreshes silently on 401 and retries with the new token kept only in memory', async () => {
    const client = makeClient();
    client.setAccessToken('expired-jwt');

    let meCalls = 0;
    let refreshCalls = 0;

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/auth/refresh')) {
        refreshCalls++;
        return jsonResponse({
          access_token: 'fresh-jwt',
          expires_in_seconds: 900,
          user: { id: 'u1', username: 'angel', must_change_password: false, theme_color: 'rose', theme_mode: 'light' },
        });
      }
      if (url.endsWith('/auth/me')) {
        meCalls++;
        const auth = new Headers(init?.headers).get('Authorization');
        if (auth === 'Bearer expired-jwt') {
          return jsonResponse({ error: { code: 'UNAUTHORIZED', message: 'expired' } }, 401);
        }
        return jsonResponse({ id: 'u1', username: 'angel' });
      }
      return jsonResponse({}, 404);
    });

    const res = await client.get<{ username: string }>('/auth/me');
    expect(res.username).toBe('angel');
    expect(refreshCalls).toBe(1);
    expect(meCalls).toBe(2);
    expect(client.getAccessToken()).toBe('fresh-jwt');
    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
  });

  it('deduplicates concurrent 401 refresh calls so 3 parallel requests trigger exactly 1 refresh', async () => {
    const client = makeClient();
    client.setAccessToken('old-token');

    let refreshCalls = 0;

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/auth/refresh')) {
        refreshCalls++;
        await new Promise((r) => setTimeout(r, 25));
        return jsonResponse({
          access_token: 'new-token',
          expires_in_seconds: 900,
          user: { id: 'u1', username: 'angel', must_change_password: false, theme_color: 'mint', theme_mode: 'dark' },
        });
      }
      const auth = new Headers(init?.headers).get('Authorization');
      if (auth === 'Bearer old-token') {
        return jsonResponse({ error: { code: 'UNAUTHORIZED', message: 'expired' } }, 401);
      }
      return jsonResponse({ ok: url });
    });

    const results = await Promise.all([
      client.get<{ ok: string }>('/files'),
      client.get<{ ok: string }>('/notes'),
      client.get<{ ok: string }>('/shares'),
    ]);

    expect(refreshCalls).toBe(1);
    expect(results.map((r) => r.ok)).toEqual(['/api/v1/files', '/api/v1/notes', '/api/v1/shares']);
  });

  it('clears token and invokes onUnauthorized when refresh fails with HTTP 401', async () => {
    const client = makeClient();
    client.setAccessToken('bad-token');
    const onUnauthorized = vi.fn();
    client.setOnUnauthorized(onUnauthorized);

    vi.spyOn(globalThis, 'fetch').mockImplementation(async () => {
      return jsonResponse({ error: { code: 'TOKEN_REUSE_DETECTED', message: 'revoked' } }, 401);
    });

    await expect(client.get('/files')).rejects.toThrow('revoked');
    expect(client.getAccessToken()).toBeNull();
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
    expect(onUnauthorized).toHaveBeenCalledWith('token_reuse_detected');
  });

  it('does NOT clear token or invoke onUnauthorized when refresh returns 502/503', async () => {
    for (const status of [502, 503]) {
      const client = makeClient();
      client.setAccessToken('still-in-memory-jwt');
      const onUnauthorized = vi.fn();
      client.setOnUnauthorized(onUnauthorized);

      vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
        const url = String(input);
        if (url.endsWith('/auth/refresh')) {
          return new Response('Bad Gateway', { status, statusText: 'Bad Gateway' });
        }
        return jsonResponse({ error: { code: 'UNAUTHORIZED', message: 'expired' } }, 401);
      });

      await expect(client.get('/files')).rejects.toMatchObject({
        name: 'ApiError',
        status,
      });
      expect(client.getAccessToken()).toBe('still-in-memory-jwt');
      expect(onUnauthorized).not.toHaveBeenCalled();
      expect(localStorage.length).toBe(0);
      expect(sessionStorage.length).toBe(0);
      vi.restoreAllMocks();
    }
  });

  it('does NOT clear token or invoke onUnauthorized when refresh fails with a network TypeError', async () => {
    const client = makeClient();
    client.setAccessToken('still-in-memory-jwt');
    const onUnauthorized = vi.fn();
    client.setOnUnauthorized(onUnauthorized);

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input);
      if (url.endsWith('/auth/refresh')) {
        throw new TypeError('Failed to fetch');
      }
      return jsonResponse({ error: { code: 'UNAUTHORIZED', message: 'expired' } }, 401);
    });

    let caught: unknown;
    try {
      await client.get('/files');
    } catch (err) {
      caught = err;
    }

    expect(caught).toBeInstanceOf(ApiError);
    expect((caught as ApiError).status).toBe(0);
    expect((caught as ApiError).code).toBe('NETWORK_ERROR');
    expect(client.getAccessToken()).toBe('still-in-memory-jwt');
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it('coordinates cross-tab refresh via BroadcastChannel and navigator.locks without storing JWT in Web Storage', async () => {
    const channelName = `nexxa_auth_sync_test_${Date.now()}_${Math.random().toString(36).slice(2)}`;
    const tabA = makeClient(channelName);
    const tabB = makeClient(channelName);

    tabA.setAccessToken('shared-old-jwt');
    tabB.setAccessToken('shared-old-jwt');

    const tabBSynced = vi.fn();
    const tabBRemoteLogout = vi.fn();
    tabB.setOnSessionSynced(tabBSynced);
    tabB.setOnRemoteLogout(tabBRemoteLogout);

    // Serialize lock acquisitions across tabs just like browser navigator.locks.
    let lockChain: Promise<unknown> = Promise.resolve();
    const lockNames: string[] = [];
    const mockLocks = {
      request: <T,>(name: string, cb: () => Promise<T>): Promise<T> => {
        lockNames.push(name);
        const next = lockChain.then(async () => {
          // Give BroadcastChannel message delivery a macrotask turn between lock holders,
          // matching cross-tab message propagation in browsers.
          await new Promise((r) => setTimeout(r, 15));
          return cb();
        });
        lockChain = next.catch(() => {});
        return next;
      },
    };
    const originalLocks = (navigator as unknown as { locks?: unknown }).locks;
    Object.defineProperty(navigator, 'locks', {
      value: mockLocks,
      configurable: true,
    });

    try {
      let refreshCalls = 0;
      vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
        const url = String(input);
        if (url.endsWith('/auth/refresh')) {
          refreshCalls += 1;
          await new Promise((r) => setTimeout(r, 10));
          return jsonResponse({
            access_token: 'coordinated-new-jwt',
            expires_in_seconds: 900,
            user: sampleUser,
          });
        }
        return jsonResponse({}, 404);
      });

      const [resA, resB] = await Promise.all([tabA.refreshSession(), tabB.refreshSession()]);

      expect(refreshCalls).toBe(1);
      expect(lockNames).toEqual([AUTH_REFRESH_LOCK_NAME, AUTH_REFRESH_LOCK_NAME]);
      expect(resA?.access_token).toBe('coordinated-new-jwt');
      expect(resB?.access_token).toBe('coordinated-new-jwt');
      expect(tabA.getAccessToken()).toBe('coordinated-new-jwt');
      expect(tabB.getAccessToken()).toBe('coordinated-new-jwt');
      expect(tabBSynced).toHaveBeenCalledTimes(1);
      expect(localStorage.length).toBe(0);
      expect(sessionStorage.length).toBe(0);

      // Logout broadcast from Tab A propagates cleanly to Tab B.
      tabA.broadcastLoggedOut('logout');
      await vi.waitFor(() => {
        expect(tabB.getAccessToken()).toBeNull();
        expect(tabBRemoteLogout).toHaveBeenCalledWith('logout');
      });
    } finally {
      Object.defineProperty(navigator, 'locks', {
        value: originalLocks,
        configurable: true,
      });
    }
  });

  it('uses localized fallback error message on non-JSON HTTP errors with empty statusText', async () => {
    const client = makeClient();
    vi.spyOn(globalThis, 'fetch').mockImplementation(async () => {
      return new Response('<html>502</html>', { status: 502, statusText: '' });
    });

    await expect(client.get('/files', { skipAuthRefresh: true })).rejects.toThrow(
      'Error de comunicación con el servidor.'
    );

    localStorage.setItem(LOCALE_STORAGE_KEY, 'en_US');
    await expect(client.get('/files', { skipAuthRefresh: true })).rejects.toThrow('Server communication error.');
  });

  it('preserves error.code and details even when error.message is empty or omitted', async () => {
    const client = makeClient();
    vi.spyOn(globalThis, 'fetch').mockImplementationOnce(async () => {
      return new Response(
        JSON.stringify({
          error: {
            code: 'PREVIEW_NOT_SUPPORTED',
            message: '',
            details: { mime: 'application/zip' },
          },
        }),
        {
          status: 415,
          statusText: 'Unsupported Media Type',
          headers: { 'Content-Type': 'application/json' },
        }
      );
    });

    let caught: unknown;
    try {
      await client.get('/files/f1/preview', { skipAuthRefresh: true });
    } catch (err) {
      caught = err;
    }

    expect(caught).toBeInstanceOf(ApiError);
    expect((caught as ApiError).status).toBe(415);
    expect((caught as ApiError).code).toBe('PREVIEW_NOT_SUPPORTED');
    expect((caught as ApiError).message).toBe('Unsupported Media Type');
    expect((caught as ApiError).details).toEqual({ mime: 'application/zip' });

    // When both message and statusText are empty, still preserve error.code with localized fallback message.
    vi.spyOn(globalThis, 'fetch').mockImplementationOnce(async () => {
      return new Response(
        JSON.stringify({
          error: {
            code: 'PREVIEW_NOT_SUPPORTED',
          },
        }),
        {
          status: 415,
          statusText: '',
          headers: { 'Content-Type': 'application/json' },
        }
      );
    });

    let caughtNoStatusText: unknown;
    try {
      await client.get('/files/f2/preview', { skipAuthRefresh: true });
    } catch (err) {
      caughtNoStatusText = err;
    }

    expect(caughtNoStatusText).toBeInstanceOf(ApiError);
    expect((caughtNoStatusText as ApiError).code).toBe('PREVIEW_NOT_SUPPORTED');
    expect((caughtNoStatusText as ApiError).message).toBe('Error de comunicación con el servidor.');
  });

  it('does NOT call /auth/refresh, triggerUnauthorized, or retry on 401 INVALID_CREDENTIALS (e.g. PUT /account/credentials)', async () => {
    const client = makeClient();
    client.setAccessToken('valid-jwt');
    const onUnauthorized = vi.fn();
    client.setOnUnauthorized(onUnauthorized);

    let credentialsCalls = 0;
    let refreshCalls = 0;

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input);
      if (url.endsWith('/auth/refresh')) {
        refreshCalls += 1;
        return jsonResponse({
          access_token: 'should-not-rotate',
          expires_in_seconds: 900,
          user: sampleUser,
        });
      }
      if (url.endsWith('/account/credentials')) {
        credentialsCalls += 1;
        return jsonResponse(
          {
            error: {
              code: 'INVALID_CREDENTIALS',
              message: 'La contraseña actual es incorrecta.',
              details: { field: 'current_password' },
            },
          },
          401
        );
      }
      return jsonResponse({}, 404);
    });

    let caught: unknown;
    try {
      await client.put('/account/credentials', {
        current_password: 'wrong-password',
        new_password: 'new-strong-password',
      });
    } catch (err) {
      caught = err;
    }

    expect(caught).toBeInstanceOf(ApiError);
    expect((caught as ApiError).status).toBe(401);
    expect((caught as ApiError).code).toBe('INVALID_CREDENTIALS');
    expect((caught as ApiError).message).toBe('La contraseña actual es incorrecta.');
    expect((caught as ApiError).details).toEqual({ field: 'current_password' });
    expect(credentialsCalls).toBe(1);
    expect(refreshCalls).toBe(0);
    expect(onUnauthorized).not.toHaveBeenCalled();
    expect(client.getAccessToken()).toBe('valid-jwt');
  });

  it('still refreshes and retries PUT /account/credentials when 401 is UNAUTHORIZED (expired JWT)', async () => {
    const client = makeClient();
    client.setAccessToken('expired-jwt');

    let credentialsCalls = 0;
    let refreshCalls = 0;

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/auth/refresh')) {
        refreshCalls += 1;
        return jsonResponse({
          access_token: 'fresh-jwt',
          expires_in_seconds: 900,
          user: sampleUser,
        });
      }
      if (url.endsWith('/account/credentials')) {
        credentialsCalls += 1;
        const auth = new Headers(init?.headers).get('Authorization');
        if (auth === 'Bearer expired-jwt') {
          return jsonResponse({ error: { code: 'UNAUTHORIZED', message: 'token expired' } }, 401);
        }
        return jsonResponse({
          access_token: 'updated-jwt',
          expires_in_seconds: 900,
          user: sampleUser,
        });
      }
      return jsonResponse({}, 404);
    });

    const res = await client.put<{ access_token: string }>('/account/credentials', {
      current_password: 'correct-password',
      new_username: 'angel2',
    });

    expect(res.access_token).toBe('updated-jwt');
    expect(refreshCalls).toBe(1);
    expect(credentialsCalls).toBe(2);
  });

  it('does NOT call /auth/refresh or retry in fetchRaw on 401 INVALID_CREDENTIALS', async () => {
    const client = makeClient();
    client.setAccessToken('valid-jwt');
    const onUnauthorized = vi.fn();
    client.setOnUnauthorized(onUnauthorized);

    let rawCalls = 0;
    let refreshCalls = 0;

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = String(input);
      if (url.endsWith('/auth/refresh')) {
        refreshCalls += 1;
        return jsonResponse({}, 200);
      }
      rawCalls += 1;
      return jsonResponse(
        { error: { code: 'INVALID_CREDENTIALS', message: 'Credenciales inválidas.' } },
        401
      );
    });

    await expect(client.fetchRaw('/protected/raw')).rejects.toMatchObject({
      name: 'ApiError',
      status: 401,
      code: 'INVALID_CREDENTIALS',
    });
    expect(rawCalls).toBe(1);
    expect(refreshCalls).toBe(0);
    expect(onUnauthorized).not.toHaveBeenCalled();
    expect(client.getAccessToken()).toBe('valid-jwt');
  });

  it('exposes a unique per-instance clientId and attaches X-Client-ID header on requests', async () => {
    const clientA = makeClient();
    const clientB = makeClient();
    expect(clientA.getClientId()).toBeTruthy();
    expect(clientB.getClientId()).toBeTruthy();
    expect(clientA.getClientId()).not.toBe(clientB.getClientId());

    let seenHeader: string | null = null;
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (_input, init) => {
      seenHeader = new Headers(init?.headers).get('X-Client-ID');
      return jsonResponse({ ok: true });
    });

    await clientA.patch('/notes/n1', { content: 'hola' });
    expect(seenHeader).toBe(clientA.getClientId());
  });
});
