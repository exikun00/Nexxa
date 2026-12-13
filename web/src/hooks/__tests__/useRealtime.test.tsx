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
});
