import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { apiClient } from '../api/apiClient';
import type { PreferencesRealtimePayload, RealtimeEventType } from '../types/api';

export type RealtimeSubscriptionKey = RealtimeEventType | 'stream.evicted';

export const EVICTED_RECONNECT_BASE_MS = 30_000;
export const EVICTED_RECONNECT_JITTER_MS = 15_000;
export const EVICTED_RECONNECT_MAX_MS = 120_000;

export interface RealtimeEvent<T = Record<string, unknown>> {
  type: RealtimeSubscriptionKey | string;
  data: T;
}

export type RealtimeEventHandler<T = Record<string, unknown>> = (event: RealtimeEvent<T>) => void;

export interface RealtimeContextValue {
  isConnected: boolean;
  subscribe: (
    eventTypes: RealtimeSubscriptionKey | RealtimeSubscriptionKey[] | '*',
    handler: RealtimeEventHandler
  ) => () => void;
}

export const RealtimeContext = createContext<RealtimeContextValue | null>(null);

interface RealtimeProviderProps {
  userId: string | null;
  tokenVersion: number;
  onSessionRevoked: (reason: string) => void;
  onPreferencesUpdated: (payload: PreferencesRealtimePayload) => void;
  children: React.ReactNode;
}

async function openEventStream(
  token: string,
  signal: AbortSignal
): Promise<Response> {
  const primary = await fetch('/api/v1/events', {
    method: 'GET',
    credentials: 'include',
    headers: {
      Accept: 'text/event-stream',
      Authorization: `Bearer ${token}`,
    },
    signal,
  });

  if (primary.status === 401) {
    return primary;
  }

  const contentType = primary.headers.get('content-type')?.toLowerCase() ?? '';
  if (primary.ok && contentType.includes('text/event-stream')) {
    return primary;
  }

  // Fallback for legacy session-events endpoint if /api/v1/events is unavailable.
  if (primary.status === 404 || (primary.ok && !contentType.includes('text/event-stream'))) {
    return fetch('/api/v1/auth/session-events', {
      method: 'GET',
      credentials: 'include',
      headers: {
        Accept: 'text/event-stream',
        Authorization: `Bearer ${token}`,
      },
      signal,
    });
  }

  return primary;
}

export function RealtimeProvider({
  userId,
  tokenVersion,
  onSessionRevoked,
  onPreferencesUpdated,
  children,
}: RealtimeProviderProps) {
  const [isConnected, setIsConnected] = useState(false);
  const listenersRef = useRef<Map<string, Set<RealtimeEventHandler>>>(new Map());
  const hasConnectedOnceRef = useRef(false);
  const connectedUserIdRef = useRef<string | null>(null);

  const onSessionRevokedRef = useRef(onSessionRevoked);
  onSessionRevokedRef.current = onSessionRevoked;

  const onPreferencesUpdatedRef = useRef(onPreferencesUpdated);
  onPreferencesUpdatedRef.current = onPreferencesUpdated;

  const subscribe = useCallback(
    (eventTypes: RealtimeSubscriptionKey | RealtimeSubscriptionKey[] | '*', handler: RealtimeEventHandler) => {
      const keys = Array.isArray(eventTypes) ? eventTypes : [eventTypes];
      for (const key of keys) {
        let bucket = listenersRef.current.get(key);
        if (!bucket) {
          bucket = new Set();
          listenersRef.current.set(key, bucket);
        }
        bucket.add(handler);
      }

      return () => {
        for (const key of keys) {
          const bucket = listenersRef.current.get(key);
          if (bucket) {
            bucket.delete(handler);
            if (bucket.size === 0) {
              listenersRef.current.delete(key);
            }
          }
        }
      };
    },
    []
  );

  const emitEvent = useCallback((type: string, data: Record<string, unknown>) => {
    const event: RealtimeEvent = { type, data };
    const exact = listenersRef.current.get(type);
    if (exact) {
      for (const fn of exact) {
        try {
          fn(event);
        } catch {
          // Isolate subscriber errors
        }
      }
    }
    const wildcard = listenersRef.current.get('*');
    if (wildcard) {
      for (const fn of wildcard) {
        try {
          fn(event);
        } catch {
          // Isolate subscriber errors
        }
      }
    }
    if (typeof window !== 'undefined' && typeof CustomEvent !== 'undefined') {
      window.dispatchEvent(new CustomEvent('nexxa:realtime', { detail: { type, data } }));
    }
  }, []);

  useEffect(() => {
    if (connectedUserIdRef.current !== userId) {
      hasConnectedOnceRef.current = false;
      connectedUserIdRef.current = userId;
    }

    const token = apiClient.getAccessToken();
    if (!userId || !token) {
      if (!userId) {
        hasConnectedOnceRef.current = false;
      }
      setIsConnected(false);
      return;
    }

    let cancelled = false;
    let reconnectTimer: number | null = null;
    let clearEvictedListeners: (() => void) | null = null;
    let controller = new AbortController();
    let backoffMs = 1500;
    let evictedBackoffMs = EVICTED_RECONNECT_BASE_MS;

    const clearPendingReconnect = () => {
      if (reconnectTimer !== null) {
        window.clearTimeout(reconnectTimer);
        reconnectTimer = null;
      }
      if (clearEvictedListeners) {
        clearEvictedListeners();
        clearEvictedListeners = null;
      }
    };

    const scheduleReconnect = () => {
      if (cancelled || !apiClient.getAccessToken()) return;
      clearPendingReconnect();
      const jitter = Math.floor(Math.random() * 400);
      const delay = backoffMs + jitter;
      reconnectTimer = window.setTimeout(() => {
        reconnectTimer = null;
        backoffMs = Math.min(backoffMs * 2, 30000);
        void connect();
      }, delay);
    };

    const scheduleEvictedReconnect = () => {
      if (cancelled || !apiClient.getAccessToken()) return;
      clearPendingReconnect();

      const resumeConnection = () => {
        if (cancelled || !apiClient.getAccessToken()) return;
        clearPendingReconnect();
        evictedBackoffMs = EVICTED_RECONNECT_BASE_MS;
        backoffMs = 1500;
        void connect();
      };

      const onVisibilityChange = () => {
        if (typeof document !== 'undefined' && document.visibilityState === 'visible') {
          resumeConnection();
        }
      };

      const onFocus = () => {
        if (typeof document === 'undefined' || document.visibilityState !== 'hidden') {
          resumeConnection();
        }
      };

      if (typeof document !== 'undefined') {
        document.addEventListener('visibilitychange', onVisibilityChange);
      }
      if (typeof window !== 'undefined') {
        window.addEventListener('focus', onFocus);
      }
      clearEvictedListeners = () => {
        if (typeof document !== 'undefined') {
          document.removeEventListener('visibilitychange', onVisibilityChange);
        }
        if (typeof window !== 'undefined') {
          window.removeEventListener('focus', onFocus);
        }
      };

      const isVisible = typeof document === 'undefined' || document.visibilityState !== 'hidden';
      if (isVisible) {
        const jitter = Math.floor(Math.random() * EVICTED_RECONNECT_JITTER_MS);
        const delay = evictedBackoffMs + jitter;
        reconnectTimer = window.setTimeout(() => {
          reconnectTimer = null;
          if (clearEvictedListeners) {
            clearEvictedListeners();
            clearEvictedListeners = null;
          }
          evictedBackoffMs = Math.min(evictedBackoffMs * 2, EVICTED_RECONNECT_MAX_MS);
          void connect();
        }, delay);
      }
    };

    const connect = async () => {
      if (cancelled) return;
      const currentToken = apiClient.getAccessToken();
      if (!currentToken) return;

      controller = new AbortController();
      try {
        const res = await openEventStream(currentToken, controller.signal);
        if (cancelled) return;

        if (res.status === 401) {
          const latestToken = apiClient.getAccessToken();
          if (latestToken && latestToken !== currentToken) {
            scheduleReconnect();
            return;
          }
          try {
            const refreshed = await apiClient.refreshSession();
            if (!refreshed && !cancelled) {
              setIsConnected(false);
              onSessionRevokedRef.current(apiClient.getLastUnauthorizedReason() ?? 'session_revoked');
              return;
            }
          } catch {
            // Transient network or 5xx error during refresh: keep session alive and reconnect with backoff.
            if (!cancelled) {
              setIsConnected(false);
              scheduleReconnect();
            }
            return;
          }
          if (!cancelled) {
            scheduleReconnect();
          }
          return;
        }

        const contentType = res.headers.get('content-type')?.toLowerCase() ?? '';
        if (!res.ok || !res.body || typeof res.body.getReader !== 'function') {
          setIsConnected(false);
          scheduleReconnect();
          return;
        }
        if (contentType && !contentType.includes('text/event-stream')) {
          setIsConnected(false);
          scheduleReconnect();
          return;
        }

        backoffMs = 1500;
        setIsConnected(true);
        if (hasConnectedOnceRef.current) {
          emitEvent('resync_required', { reason: 'reconnected' });
        } else {
          hasConnectedOnceRef.current = true;
        }
        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        let buffer = '';

        while (!cancelled) {
          const { value, done } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true });

          const blocks = buffer.split(/\r?\n\r?\n/);
          buffer = blocks.pop() ?? '';

          for (const block of blocks) {
            let eventName = 'message';
            const dataLines: string[] = [];
            for (const rawLine of block.split(/\r?\n/)) {
              const line = rawLine.trimEnd();
              if (!line || line.startsWith(':')) continue;
              if (line.startsWith('event:')) {
                eventName = line.slice(6).trim();
              } else if (line.startsWith('data:')) {
                dataLines.push(line.slice(5).trim());
              }
            }

            const dataStr = dataLines.join('\n');
            let payload: Record<string, unknown> = {};
            if (dataStr) {
              try {
                const parsed = JSON.parse(dataStr);
                if (parsed && typeof parsed === 'object') {
                  payload = parsed as Record<string, unknown>;
                }
              } catch {
                // Non-JSON payload; preserve empty object
              }
            }

            if (eventName === 'session.revoked' || eventName === 'revoked') {
              const latestToken = apiClient.getAccessToken();
              if (latestToken && latestToken !== currentToken) {
                // This SSE stream belonged to a superseded token after a cross-tab rotation/update.
                setIsConnected(false);
                scheduleReconnect();
                return;
              }
              const reason = typeof payload.reason === 'string' && payload.reason ? payload.reason : 'session_revoked';
              setIsConnected(false);
              onSessionRevokedRef.current(reason);
              return;
            }

            if (eventName === 'stream.evicted') {
              setIsConnected(false);
              emitEvent(eventName, payload);
              void reader.cancel().catch(() => {});
              scheduleEvictedReconnect();
              return;
            }

            if (eventName === 'preferences.updated') {
              const originClientId =
                typeof payload.origin_client_id === 'string' ? payload.origin_client_id : '';
              if (!originClientId || originClientId !== apiClient.getClientId()) {
                onPreferencesUpdatedRef.current(payload as PreferencesRealtimePayload);
              }
            }

            emitEvent(eventName, payload);
          }
        }
      } catch (err) {
        if (cancelled || (err instanceof DOMException && err.name === 'AbortError')) {
          return;
        }
      }

      if (!cancelled) {
        setIsConnected(false);
        scheduleReconnect();
      }
    };

    void connect();

    return () => {
      cancelled = true;
      controller.abort();
      clearPendingReconnect();
      setIsConnected(false);
    };
  }, [userId, tokenVersion, emitEvent]);

  const value = useMemo<RealtimeContextValue>(
    () => ({ isConnected, subscribe }),
    [isConnected, subscribe]
  );

  return <RealtimeContext.Provider value={value}>{children}</RealtimeContext.Provider>;
}

export function useRealtime(): RealtimeContextValue {
  const ctx = useContext(RealtimeContext);
  if (!ctx) {
    throw new Error('useRealtime must be used within a RealtimeProvider');
  }
  return ctx;
}

export function useOptionalRealtime(): RealtimeContextValue | null {
  return useContext(RealtimeContext);
}
