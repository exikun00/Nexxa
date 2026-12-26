import type { ApiErrorEnvelope, AuthTokenResponse, UserProfile } from '../types/api';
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

export const AUTH_SYNC_CHANNEL_NAME = 'nexxa_auth_sync';
export const AUTH_REFRESH_LOCK_NAME = 'nexxa_refresh_lock';

export type AuthSyncMessage =
  | {
      type: 'token_updated';
      accessToken: string;
      user: UserProfile;
      expiresInSeconds?: number;
      senderId: string;
    }
  | {
      type: 'logged_out';
      reason?: string;
      senderId: string;
    };

export interface ApiClientOptions {
  /** Override BroadcastChannel name or pass null to disable cross-tab sync (mainly for tests). */
  syncChannelName?: string | null;
}

/**
 * ApiClient keeps the JWT access token strictly in memory (never in localStorage/sessionStorage),
 * coordinates refresh rotation across tabs via BroadcastChannel + Web Locks API,
 * and distinguishes real 401 session invalidation from transient network/5xx errors.
 */
export class ApiClient {
  private accessToken: string | null = null;
  private refreshPromise: Promise<AuthTokenResponse | null> | null = null;
  private onUnauthorized: ((reason?: string) => void) | null = null;
  private onTokenChange: ((token: string | null) => void) | null = null;
  private onSessionSynced: ((session: AuthTokenResponse) => void) | null = null;
  private onRemoteLogout: ((reason?: string) => void) | null = null;
  private syncChannel: BroadcastChannel | null = null;
  private readonly senderId: string;
  private remoteSyncGeneration = 0;
  private remoteLogoutGeneration = 0;
  private lastSyncedSession: AuthTokenResponse | null = null;
  private lastUnauthorizedReason: string | undefined = undefined;

  constructor(options?: ApiClientOptions) {
    this.senderId =
      typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
        ? crypto.randomUUID()
        : `${Date.now()}-${Math.random().toString(36).slice(2)}`;

    const channelName =
      options?.syncChannelName === undefined ? AUTH_SYNC_CHANNEL_NAME : options.syncChannelName;
    if (channelName && typeof BroadcastChannel !== 'undefined') {
      try {
        this.syncChannel = new BroadcastChannel(channelName);
        this.syncChannel.onmessage = (event: MessageEvent<unknown>) => {
          this.handleSyncMessage(event.data);
        };
        const maybeUnref = this.syncChannel as unknown as { unref?: () => void };
        if (typeof maybeUnref.unref === 'function') {
          maybeUnref.unref();
        }
      } catch {
        this.syncChannel = null;
      }
    }
  }

  dispose(): void {
    if (this.syncChannel) {
      this.syncChannel.onmessage = null;
      try {
        this.syncChannel.close();
      } catch {
        // Ignore already-closed channel errors
      }
      this.syncChannel = null;
    }
  }

  getAccessToken(): string | null {
    return this.accessToken;
  }

  getClientId(): string {
    return this.senderId;
  }

  getLastUnauthorizedReason(): string | undefined {
    return this.lastUnauthorizedReason;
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

  setOnSessionSynced(cb: ((session: AuthTokenResponse) => void) | null): void {
    this.onSessionSynced = cb;
  }

  setOnRemoteLogout(cb: ((reason?: string) => void) | null): void {
    this.onRemoteLogout = cb;
  }

  broadcastTokenUpdated(session: AuthTokenResponse): void {
    this.lastSyncedSession = session;
    this.lastUnauthorizedReason = undefined;
    this.postSyncMessage({
      type: 'token_updated',
      accessToken: session.access_token,
      user: session.user,
      expiresInSeconds: session.expires_in_seconds,
      senderId: this.senderId,
    });
  }

  broadcastLoggedOut(reason?: string): void {
    this.lastSyncedSession = null;
    this.postSyncMessage({
      type: 'logged_out',
      reason,
      senderId: this.senderId,
    });
  }

  triggerUnauthorized(reason?: string): void {
    const resolvedReason = reason ?? this.lastUnauthorizedReason;
    this.setAccessToken(null);
    this.broadcastLoggedOut(resolvedReason);
    this.onUnauthorized?.(resolvedReason);
  }

  private postSyncMessage(message: AuthSyncMessage): void {
    if (!this.syncChannel) return;
    try {
      this.syncChannel.postMessage(message);
    } catch {
      // Ignore postMessage failures if channel closed
    }
  }

  private handleSyncMessage(raw: unknown): void {
    if (!raw || typeof raw !== 'object') return;
    const msg = raw as Partial<AuthSyncMessage>;
    if (msg.senderId && msg.senderId === this.senderId) {
      return;
    }

    if (msg.type === 'token_updated' && typeof msg.accessToken === 'string' && msg.accessToken && msg.user) {
      const synced: AuthTokenResponse = {
        access_token: msg.accessToken,
        expires_in_seconds: typeof msg.expiresInSeconds === 'number' ? msg.expiresInSeconds : 900,
        user: msg.user,
      };
      this.lastSyncedSession = synced;
      this.lastUnauthorizedReason = undefined;
      this.remoteSyncGeneration += 1;
      this.setAccessToken(msg.accessToken);
      this.onSessionSynced?.(synced);
      return;
    }

    if (msg.type === 'logged_out') {
      const reason = typeof msg.reason === 'string' && msg.reason ? msg.reason : undefined;
      this.lastSyncedSession = null;
      this.lastUnauthorizedReason = reason;
      this.remoteLogoutGeneration += 1;
      this.setAccessToken(null);
      this.onRemoteLogout?.(reason);
    }
  }

  private async withRefreshLock<T>(fn: () => Promise<T>): Promise<T> {
    const locks = typeof navigator !== 'undefined' ? navigator.locks : undefined;
    if (locks && typeof locks.request === 'function') {
      return locks.request(AUTH_REFRESH_LOCK_NAME, async () => fn());
    }
    return fn();
  }

  /**
   * Refreshes the in-memory JWT via the HttpOnly refresh cookie.
   * - Returns AuthTokenResponse on 2xx success (or when a sibling tab already synced a fresh token).
   * - Returns null ONLY on HTTP 401 (definitive unauthorized / revoked session).
   * - Throws ApiError on transient network errors or non-401 HTTP failures (e.g. 500/502/503/504)
   *   WITHOUT clearing the current in-memory access token or triggering logout.
   */
  async refreshSession(): Promise<AuthTokenResponse | null> {
    if (this.refreshPromise) {
      return this.refreshPromise;
    }

    const tokenBeforeRefresh = this.accessToken;
    const syncGenBefore = this.remoteSyncGeneration;
    const logoutGenBefore = this.remoteLogoutGeneration;

    this.refreshPromise = (async () => {
      try {
        return await this.withRefreshLock(async () => {
          if (this.remoteLogoutGeneration > logoutGenBefore && tokenBeforeRefresh !== null) {
            return null;
          }

          if (
            this.remoteSyncGeneration > syncGenBefore &&
            this.accessToken &&
            this.accessToken !== tokenBeforeRefresh &&
            this.lastSyncedSession
          ) {
            return this.lastSyncedSession;
          }

          let res: Response;
          try {
            res = await fetch(`${API_BASE}/auth/refresh`, {
              method: 'POST',
              credentials: 'include',
              headers: { Accept: 'application/json' },
            });
          } catch {
            throw new ApiError(
              0,
              'NETWORK_ERROR',
              translate(getCachedLocale(), 'common.serverCommunicationError')
            );
          }

          if (res.status === 401) {
            const err = await parseApiError(res);
            this.lastUnauthorizedReason =
              err.code === 'TOKEN_REUSE_DETECTED' ? 'token_reuse_detected' : undefined;
            this.lastSyncedSession = null;
            this.setAccessToken(null);
            return null;
          }

          if (!res.ok) {
            throw await parseApiError(res);
          }

          let data: AuthTokenResponse;
          try {
            data = (await res.json()) as AuthTokenResponse;
          } catch {
            throw new ApiError(
              res.status,
              'PARSE_ERROR',
              translate(getCachedLocale(), 'common.serverCommunicationError')
            );
          }

          this.lastUnauthorizedReason = undefined;
          this.setAccessToken(data.access_token);
          this.broadcastTokenUpdated(data);
          return data;
        });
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
      if (!headers.has('X-Client-ID')) {
        headers.set('X-Client-ID', this.senderId);
      }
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

    const tokenUsed = this.accessToken;
    let res = await execute();

    const isAuthEndpoint = path.startsWith('/auth/login') || path.startsWith('/auth/refresh');
    if (res.status === 401 && !skipAuthRefresh && !isAuthEndpoint) {
      if (!(await isInvalidCredentialsResponse(res))) {
        if (this.accessToken && this.accessToken !== tokenUsed) {
          res = await execute();
        }
        if (res.status === 401 && !(await isInvalidCredentialsResponse(res))) {
          const refreshed = await this.refreshSession();
          if (refreshed) {
            res = await execute();
          } else {
            this.triggerUnauthorized(this.lastUnauthorizedReason);
          }
        }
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

    const tokenUsed = this.accessToken;
    let res = await execute();
    if (res.status === 401 && !(await isInvalidCredentialsResponse(res))) {
      if (this.accessToken && this.accessToken !== tokenUsed) {
        res = await execute();
      }
      if (res.status === 401 && !(await isInvalidCredentialsResponse(res))) {
        const refreshed = await this.refreshSession();
        if (refreshed) {
          res = await execute();
        } else {
          this.triggerUnauthorized(this.lastUnauthorizedReason);
        }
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

async function isInvalidCredentialsResponse(res: Response): Promise<boolean> {
  if (res.status !== 401) return false;
  try {
    const data = (await res.clone().json()) as Partial<ApiErrorEnvelope>;
    return data?.error?.code === 'INVALID_CREDENTIALS';
  } catch {
    return false;
  }
}

async function parseApiError(res: Response): Promise<ApiError> {
  try {
    const data = (await res.json()) as Partial<ApiErrorEnvelope>;
    if (data?.error?.code) {
      const message =
        data.error.message ||
        res.statusText ||
        translate(getCachedLocale(), 'common.serverCommunicationError');
      return new ApiError(res.status, data.error.code, message, data.error.details);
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
