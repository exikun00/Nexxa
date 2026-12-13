import type { ApiErrorEnvelope, AuthTokenResponse } from '../types/api';
import { getCachedLocale, translate } from '../i18n';

export class ApiError extends Error {
  status: number;
  code: string;
  details?: Record<string, unknown>;

  constructor(status: number, code: string, message: string, details?: Record<string, unknown>) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

export interface RequestOptions extends Omit<RequestInit, 'body'> {
  body?: unknown;
  skipAuthRefresh?: boolean;
  rawBody?: BodyInit;
}

const API_BASE = '/api/v1';

/**
 * ApiClient keeps the JWT access token strictly in memory (never in localStorage/sessionStorage)
 * and transparently deduplicates concurrent 401 refresh requests via HttpOnly refresh cookie.
 */
export class ApiClient {
  private accessToken: string | null = null;
  private refreshPromise: Promise<AuthTokenResponse | null> | null = null;
  private onUnauthorized: ((reason?: string) => void) | null = null;
  private onTokenChange: ((token: string | null) => void) | null = null;

  getAccessToken(): string | null {
    return this.accessToken;
  }

  setAccessToken(token: string | null): void {
    const changed = this.accessToken !== token;
    this.accessToken = token;
    if (changed) {
      this.onTokenChange?.(token);
    }
  }

  setOnUnauthorized(cb: ((reason?: string) => void) | null): void {
    this.onUnauthorized = cb;
  }

  setOnTokenChange(cb: ((token: string | null) => void) | null): void {
    this.onTokenChange = cb;
  }

  triggerUnauthorized(reason?: string): void {
    this.setAccessToken(null);
    this.onUnauthorized?.(reason);
  }

  async refreshSession(): Promise<AuthTokenResponse | null> {
    if (this.refreshPromise) {
      return this.refreshPromise;
    }

    this.refreshPromise = (async () => {
      try {
        const res = await fetch(`${API_BASE}/auth/refresh`, {
          method: 'POST',
          credentials: 'include',
          headers: { Accept: 'application/json' },
        });
        if (!res.ok) {
          this.setAccessToken(null);
          return null;
        }
        const data = (await res.json()) as AuthTokenResponse;
        this.setAccessToken(data.access_token);
        return data;
      } catch {
        this.setAccessToken(null);
        return null;
      } finally {
        this.refreshPromise = null;
      }
    })();

    return this.refreshPromise;
  }

  async request<T>(path: string, options: RequestOptions = {}): Promise<T> {
    const { body, rawBody, skipAuthRefresh = false, headers: customHeaders, ...rest } = options;

    const execute = async (): Promise<Response> => {
      const headers = new Headers(customHeaders);
      headers.set('Accept', 'application/json');
      if (this.accessToken && !headers.has('Authorization')) {
        headers.set('Authorization', `Bearer ${this.accessToken}`);
      }

      let payload: BodyInit | undefined = rawBody;
      if (body !== undefined && rawBody === undefined) {
        headers.set('Content-Type', 'application/json');
        payload = JSON.stringify(body);
      }

      return fetch(`${API_BASE}${path}`, {
        ...rest,
        credentials: 'include',
        headers,
        body: payload,
      });
    };

    let res = await execute();

    const isAuthEndpoint = path.startsWith('/auth/login') || path.startsWith('/auth/refresh');
    if (res.status === 401 && !skipAuthRefresh && !isAuthEndpoint) {
      const refreshed = await this.refreshSession();
      if (refreshed) {
        res = await execute();
      } else {
        this.triggerUnauthorized();
      }
    }

    if (!res.ok) {
      throw await parseApiError(res);
    }

    if (res.status === 204) {
      return undefined as T;
    }

    const ct = res.headers.get('Content-Type') ?? '';
    if (ct.includes('application/json')) {
      return (await res.json()) as T;
    }
    return undefined as T;
  }

  /**
   * Fetch raw binary Response (for authenticated preview/download blobs) with automatic 401 refresh.
   */
  async fetchRaw(path: string, options: RequestInit = {}): Promise<Response> {
    const execute = async (): Promise<Response> => {
      const headers = new Headers(options.headers);
      if (this.accessToken && !headers.has('Authorization')) {
        headers.set('Authorization', `Bearer ${this.accessToken}`);
      }
      return fetch(`${API_BASE}${path}`, {
        ...options,
        credentials: 'include',
        headers,
      });
    };

    let res = await execute();
    if (res.status === 401) {
      const refreshed = await this.refreshSession();
      if (refreshed) {
        res = await execute();
      } else {
        this.triggerUnauthorized();
      }
    }
    if (!res.ok) {
      throw await parseApiError(res);
    }
    return res;
  }

  get<T>(path: string, options?: RequestOptions): Promise<T> {
    return this.request<T>(path, { ...options, method: 'GET' });
  }

  post<T>(path: string, body?: unknown, options?: RequestOptions): Promise<T> {
    return this.request<T>(path, { ...options, method: 'POST', body });
  }

  put<T>(path: string, body?: unknown, options?: RequestOptions): Promise<T> {
    return this.request<T>(path, { ...options, method: 'PUT', body });
  }

  patch<T>(path: string, body?: unknown, options?: RequestOptions): Promise<T> {
    return this.request<T>(path, { ...options, method: 'PATCH', body });
  }

  delete<T = void>(path: string, options?: RequestOptions): Promise<T> {
    return this.request<T>(path, { ...options, method: 'DELETE' });
  }
}

async function parseApiError(res: Response): Promise<ApiError> {
  try {
    const data = (await res.json()) as Partial<ApiErrorEnvelope>;
    if (data?.error?.code && data?.error?.message) {
      return new ApiError(res.status, data.error.code, data.error.message, data.error.details);
    }
  } catch {
    // Non-JSON response fallback
  }
  return new ApiError(
    res.status,
    'HTTP_ERROR',
    res.statusText || translate(getCachedLocale(), 'common.serverCommunicationError')
  );
}

export const apiClient = new ApiClient();
