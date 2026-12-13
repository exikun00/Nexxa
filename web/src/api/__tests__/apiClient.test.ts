import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { ApiClient } from '../apiClient';
import { LOCALE_STORAGE_KEY } from '../../i18n';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('ApiClient', () => {
  beforeEach(() => {
    localStorage.clear();
    sessionStorage.clear();
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('refreshes silently on 401 and retries with the new token kept only in memory', async () => {
    const client = new ApiClient();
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
    const client = new ApiClient();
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

  it('clears token and invokes onUnauthorized when refresh fails', async () => {
    const client = new ApiClient();
    client.setAccessToken('bad-token');
    const onUnauthorized = vi.fn();
    client.setOnUnauthorized(onUnauthorized);

    vi.spyOn(globalThis, 'fetch').mockImplementation(async () => {
      return jsonResponse({ error: { code: 'UNAUTHORIZED', message: 'revoked' } }, 401);
    });

    await expect(client.get('/files')).rejects.toThrow('revoked');
    expect(client.getAccessToken()).toBeNull();
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });

  it('uses localized fallback error message on non-JSON HTTP errors with empty statusText', async () => {
    const client = new ApiClient();
    vi.spyOn(globalThis, 'fetch').mockImplementation(async () => {
      return new Response('<html>502</html>', { status: 502, statusText: '' });
    });

    await expect(client.get('/files', { skipAuthRefresh: true })).rejects.toThrow(
      'Error de comunicación con el servidor.'
    );

    localStorage.setItem(LOCALE_STORAGE_KEY, 'en_US');
    await expect(client.get('/files', { skipAuthRefresh: true })).rejects.toThrow('Server communication error.');
  });
});
