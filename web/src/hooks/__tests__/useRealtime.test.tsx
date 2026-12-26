import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { act, render, waitFor } from '@testing-library/react';
import { useEffect } from 'react';
import {
  EVICTED_RECONNECT_BASE_MS,
  RealtimeProvider,
  useRealtime,
} from '../useRealtime';
import { apiClient } from '../../api/apiClient';
import type { PreferencesRealtimePayload } from '../../types/api';

describe('useRealtime', () => {
  beforeEach(() => {
    apiClient.setAccessToken('test-jwt');
  });

  afterEach(() => {
    apiClient.setAccessToken(null);
    vi.restoreAllMocks();
  });

  it('connects to /api/v1/events, dispatches typed events, syncs preferences, and reconnects after 503', async () => {
    const encoder = new TextEncoder();
    let streamController: ReadableStreamDefaultController<Uint8Array> | null = null;
    let attempt = 0;

    vi.spyOn(window, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof Request ? input.url : String(input);
      if (url.includes('/api/v1/events')) {
        attempt += 1;
        if (attempt === 1) {
          return new Response('Service Unavailable', { status: 503 });
        }
        const stream = new ReadableStream<Uint8Array>({
          start(controller) {
            streamController = controller;
            controller.enqueue(encoder.encode('event: connected\ndata: {"status":"active"}\n\n'));
          },
        });
        return new Response(stream, {
          status: 200,
          headers: { 'Content-Type': 'text/event-stream' },
        });
      }
      return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } });
    });

    const onRevoked = vi.fn();
    const onPrefs = vi.fn<(p: PreferencesRealtimePayload) => void>();
    const onThumbReady = vi.fn();

    function Subscriber() {
      const { subscribe } = useRealtime();
      useEffect(() => subscribe('thumbnail.ready', onThumbReady), [subscribe]);
      return null;
    }

    render(
      <RealtimeProvider
        userId="u1"
        tokenVersion={0}
        onSessionRevoked={onRevoked}
        onPreferencesUpdated={onPrefs}
      >
        <Subscriber />
      </RealtimeProvider>
    );

    // Must recover from initial 503 automatically instead of dying permanently
    await waitFor(
      () => {
        expect(attempt).toBeGreaterThanOrEqual(2);
        expect(streamController).not.toBeNull();
      },
      { timeout: 4000 }
    );

    streamController!.enqueue(
      encoder.encode('event: thumbnail.ready\ndata: {"file_id":"f1","version":2}\n\n')
    );
    streamController!.enqueue(
      encoder.encode('event: preferences.updated\ndata: {"theme_color":"mint","time_format":"24h"}\n\n')
    );
    streamController!.enqueue(
      encoder.encode('event: session.revoked\ndata: {"reason":"remote_logout"}\n\n')
    );

    await waitFor(() => {
      expect(onThumbReady).toHaveBeenCalledWith({
        type: 'thumbnail.ready',
        data: { file_id: 'f1', version: 2 },
      });
      expect(onPrefs).toHaveBeenCalledWith({ theme_color: 'mint', time_format: '24h' });
      expect(onRevoked).toHaveBeenCalledWith('remote_logout');
    });
  });

  it('reconnects with backoff instead of revoking session when 401 refresh encounters transient 502/network error', async () => {
    const encoder = new TextEncoder();
    let eventAttempts = 0;
    let refreshAttempts = 0;
    let connectedStream = false;

    vi.spyOn(window, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof Request ? input.url : String(input);
      if (url.includes('/api/v1/events')) {
        eventAttempts += 1;
        if (eventAttempts === 1) {
          return new Response(JSON.stringify({ error: { code: 'UNAUTHORIZED', message: 'expired' } }), {
            status: 401,
            headers: { 'Content-Type': 'application/json' },
          });
        }
        const stream = new ReadableStream<Uint8Array>({
          start(controller) {
            connectedStream = true;
            controller.enqueue(encoder.encode('event: connected\ndata: {"status":"active"}\n\n'));
          },
        });
        return new Response(stream, {
          status: 200,
          headers: { 'Content-Type': 'text/event-stream' },
        });
      }
      if (url.includes('/api/v1/auth/refresh')) {
        refreshAttempts += 1;
        return new Response('Bad Gateway', { status: 502, statusText: 'Bad Gateway' });
      }
      return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } });
    });

    const onRevoked = vi.fn();
    render(
      <RealtimeProvider
        userId="u1"
        tokenVersion={0}
        onSessionRevoked={onRevoked}
        onPreferencesUpdated={vi.fn()}
      >
        <div />
      </RealtimeProvider>
    );

    await waitFor(
      () => {
        expect(refreshAttempts).toBe(1);
        expect(eventAttempts).toBeGreaterThanOrEqual(2);
        expect(connectedStream).toBe(true);
      },
      { timeout: 4000 }
    );

    expect(onRevoked).not.toHaveBeenCalled();
    expect(apiClient.getAccessToken()).toBe('test-jwt');
  });

  it('invokes onSessionRevoked when 401 refresh returns a real HTTP 401', async () => {
    vi.spyOn(window, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof Request ? input.url : String(input);
      if (url.includes('/api/v1/events')) {
        return new Response(JSON.stringify({ error: { code: 'UNAUTHORIZED', message: 'expired' } }), {
          status: 401,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.includes('/api/v1/auth/refresh')) {
        return new Response(JSON.stringify({ error: { code: 'UNAUTHORIZED', message: 'revoked' } }), {
          status: 401,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response('{}', { status: 200 });
    });

    const onRevoked = vi.fn();
    render(
      <RealtimeProvider
        userId="u1"
        tokenVersion={0}
        onSessionRevoked={onRevoked}
        onPreferencesUpdated={vi.fn()}
      >
        <div />
      </RealtimeProvider>
    );

    await waitFor(() => {
      expect(onRevoked).toHaveBeenCalledWith('session_revoked');
    });
    expect(apiClient.getAccessToken()).toBeNull();
  });

  it('handles stream.evicted by marking disconnected, emitting event, skipping 1.5s reconnect storm, and reconnecting on visibility/focus', async () => {
    vi.useFakeTimers();
    const origVisibilityDescriptor = Object.getOwnPropertyDescriptor(document, 'visibilityState');

    try {
      const encoder = new TextEncoder();
      let eventAttempts = 0;
      const controllers: Array<ReadableStreamDefaultController<Uint8Array>> = [];

      vi.spyOn(window, 'fetch').mockImplementation(async (input) => {
        const url = typeof input === 'string' ? input : input instanceof Request ? input.url : String(input);
        if (url.includes('/api/v1/events')) {
          eventAttempts += 1;
          const stream = new ReadableStream<Uint8Array>({
            start(controller) {
              controllers.push(controller);
              controller.enqueue(encoder.encode('event: connected\ndata: {"status":"active"}\n\n'));
            },
          });
          return new Response(stream, {
            status: 200,
            headers: { 'Content-Type': 'text/event-stream' },
          });
        }
        return new Response('{}', { status: 200 });
      });

      const onEvicted = vi.fn();
      let latestConnected = false;

      function Monitor() {
        const { isConnected, subscribe } = useRealtime();
        latestConnected = isConnected;
        useEffect(() => subscribe('stream.evicted', onEvicted), [subscribe]);
        return null;
      }

      Object.defineProperty(document, 'visibilityState', {
        configurable: true,
        get: () => 'hidden',
      });

      render(
        <RealtimeProvider
          userId="u1"
          tokenVersion={0}
          onSessionRevoked={vi.fn()}
          onPreferencesUpdated={vi.fn()}
        >
          <Monitor />
        </RealtimeProvider>
      );

      await act(async () => {
        await Promise.resolve();
        await Promise.resolve();
      });

      expect(eventAttempts).toBe(1);
      expect(latestConnected).toBe(true);

      // Server evicts this SSE connection
      await act(async () => {
        controllers[0].enqueue(
          encoder.encode('event: stream.evicted\ndata: {"reason":"max_connections"}\n\n')
        );
        await Promise.resolve();
        await Promise.resolve();
      });

      expect(latestConnected).toBe(false);
      expect(onEvicted).toHaveBeenCalledWith({
        type: 'stream.evicted',
        data: { reason: 'max_connections' },
      });

      // Advancing past normal 1.5s reconnect and even 60s while tab is hidden MUST NOT reconnect
      await act(async () => {
        await vi.advanceTimersByTimeAsync(60_000);
      });
      expect(eventAttempts).toBe(1);

      // Tab regains visibility -> reconnects immediately
      Object.defineProperty(document, 'visibilityState', {
        configurable: true,
        get: () => 'visible',
      });
      await act(async () => {
        document.dispatchEvent(new Event('visibilitychange'));
        await Promise.resolve();
        await Promise.resolve();
      });

      expect(eventAttempts).toBe(2);
      expect(latestConnected).toBe(true);

      // Evict again while tab IS visible: must NOT reconnect in 1.5s–10s, only after focus or long backoff
      vi.spyOn(Math, 'random').mockReturnValue(0);
      await act(async () => {
        controllers[1].enqueue(
          encoder.encode('event: stream.evicted\ndata: {"reason":"max_connections"}\n\n')
        );
        await Promise.resolve();
        await Promise.resolve();
      });

      expect(latestConnected).toBe(false);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(10_000);
      });
      expect(eventAttempts).toBe(2);

      // Advancing to long backoff (30s) reconnects
      await act(async () => {
        await vi.advanceTimersByTimeAsync(EVICTED_RECONNECT_BASE_MS - 10_000);
      });
      expect(eventAttempts).toBe(3);

      // Evict a third time while visible -> window focus triggers immediate reconnect
      await act(async () => {
        controllers[2].enqueue(
          encoder.encode('event: stream.evicted\ndata: {"reason":"max_connections"}\n\n')
        );
        await Promise.resolve();
        await Promise.resolve();
      });
      expect(latestConnected).toBe(false);

      await act(async () => {
        window.dispatchEvent(new Event('focus'));
        await Promise.resolve();
        await Promise.resolve();
      });
      expect(eventAttempts).toBe(4);
      expect(latestConnected).toBe(true);
    } finally {
      if (origVisibilityDescriptor) {
        Object.defineProperty(document, 'visibilityState', origVisibilityDescriptor);
      } else {
        Object.defineProperty(document, 'visibilityState', {
          configurable: true,
          value: 'visible',
        });
      }
      vi.useRealTimers();
    }
  });

  it('does not emit resync_required on initial connect, emits it on JWT rotation and network reconnect, and resets cleanly on logout', async () => {
    const encoder = new TextEncoder();
    const controllers: Array<ReadableStreamDefaultController<Uint8Array>> = [];
    const abortSignals: AbortSignal[] = [];

    vi.spyOn(window, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input instanceof Request ? input.url : String(input);
      if (url.includes('/api/v1/events')) {
        if (init?.signal) {
          abortSignals.push(init.signal);
        }
        const stream = new ReadableStream<Uint8Array>({
          start(controller) {
            controllers.push(controller);
            controller.enqueue(encoder.encode('event: connected\ndata: {"status":"active"}\n\n'));
          },
        });
        return new Response(stream, {
          status: 200,
          headers: { 'Content-Type': 'text/event-stream' },
        });
      }
      return new Response('{}', { status: 200 });
    });

    const onResync = vi.fn();
    let latestConnected = false;

    function Subscriber() {
      const { isConnected, subscribe } = useRealtime();
      latestConnected = isConnected;
      useEffect(() => subscribe('resync_required', onResync), [subscribe]);
      return null;
    }

    const { rerender } = render(
      <RealtimeProvider
        userId="u1"
        tokenVersion={0}
        onSessionRevoked={vi.fn()}
        onPreferencesUpdated={vi.fn()}
      >
        <Subscriber />
      </RealtimeProvider>
    );

    // 1. Initial connection opens cleanly without emitting resync_required
    await waitFor(() => {
      expect(controllers).toHaveLength(1);
      expect(latestConnected).toBe(true);
    });
    expect(onResync).not.toHaveBeenCalled();

    // 2. JWT rotation (~15 min): accessToken rotates -> tokenVersion increments -> reconnect emits resync_required
    apiClient.setAccessToken('rotated-jwt-2');
    rerender(
      <RealtimeProvider
        userId="u1"
        tokenVersion={1}
        onSessionRevoked={vi.fn()}
        onPreferencesUpdated={vi.fn()}
      >
        <Subscriber />
      </RealtimeProvider>
    );

    await waitFor(() => {
      expect(controllers).toHaveLength(2);
      expect(onResync).toHaveBeenCalledTimes(1);
    });
    expect(abortSignals[0]?.aborted).toBe(true);
    expect(onResync).toHaveBeenLastCalledWith({
      type: 'resync_required',
      data: { reason: 'reconnected' },
    });

    // 3. Stream drops (EOF) and reconnects -> emits resync_required again
    act(() => {
      controllers[1].close();
    });

    await waitFor(
      () => {
        expect(controllers).toHaveLength(3);
        expect(onResync).toHaveBeenCalledTimes(2);
      },
      { timeout: 4000 }
    );

    // 4. Logout (userId -> null) aborts active stream, marks disconnected, and resets hasConnectedOnce
    apiClient.setAccessToken(null);
    rerender(
      <RealtimeProvider
        userId={null}
        tokenVersion={2}
        onSessionRevoked={vi.fn()}
        onPreferencesUpdated={vi.fn()}
      >
        <Subscriber />
      </RealtimeProvider>
    );

    await waitFor(() => {
      expect(latestConnected).toBe(false);
      expect(abortSignals[2]?.aborted).toBe(true);
    });

    // 5. Fresh login after logout must NOT emit a spurious resync_required on its first connection
    apiClient.setAccessToken('fresh-login-jwt');
    rerender(
      <RealtimeProvider
        userId="u1"
        tokenVersion={3}
        onSessionRevoked={vi.fn()}
        onPreferencesUpdated={vi.fn()}
      >
        <Subscriber />
      </RealtimeProvider>
    );

    await waitFor(() => {
      expect(controllers).toHaveLength(4);
      expect(latestConnected).toBe(true);
    });
    expect(onResync).toHaveBeenCalledTimes(2);
  });

  it('ignores self-originated preferences.updated SSE echoes matching apiClient.getClientId() while applying remote ones', async () => {
    const encoder = new TextEncoder();
    let streamController: ReadableStreamDefaultController<Uint8Array> | null = null;

    vi.spyOn(window, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof Request ? input.url : String(input);
      if (url.includes('/api/v1/events')) {
        const stream = new ReadableStream<Uint8Array>({
          start(controller) {
            streamController = controller;
            controller.enqueue(encoder.encode('event: connected\ndata: {"status":"active"}\n\n'));
          },
        });
        return new Response(stream, {
          status: 200,
          headers: { 'Content-Type': 'text/event-stream' },
        });
      }
      return new Response('{}', { status: 200 });
    });

    const onPrefs = vi.fn<(p: PreferencesRealtimePayload) => void>();
    render(
      <RealtimeProvider
        userId="u1"
        tokenVersion={0}
        onSessionRevoked={vi.fn()}
        onPreferencesUpdated={onPrefs}
      >
        <div />
      </RealtimeProvider>
    );

    await waitFor(() => {
      expect(streamController).not.toBeNull();
    });

    // Self-originated preferences.updated must NOT call onPreferencesUpdated (prevents reverting rapid optimistic clicks)
    streamController!.enqueue(
      encoder.encode(
        `event: preferences.updated\ndata: ${JSON.stringify({
          theme_color: 'rose',
          origin_client_id: apiClient.getClientId(),
        })}\n\n`
      )
    );
    // Remote preferences.updated from another tab/device MUST still apply
    streamController!.enqueue(
      encoder.encode(
        `event: preferences.updated\ndata: ${JSON.stringify({
          theme_color: 'mint',
          origin_client_id: 'other-tab-client',
        })}\n\n`
      )
    );

    await waitFor(() => {
      expect(onPrefs).toHaveBeenCalledTimes(1);
    });
    expect(onPrefs).toHaveBeenCalledWith({
      theme_color: 'mint',
      origin_client_id: 'other-tab-client',
    });
  });
});
