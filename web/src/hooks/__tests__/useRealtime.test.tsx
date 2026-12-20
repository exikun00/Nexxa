import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { render, waitFor } from '@testing-library/react';
import { useEffect } from 'react';
import { RealtimeProvider, useRealtime } from '../useRealtime';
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
});
