import React from 'react';
import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { act, render, screen, waitFor } from '@testing-library/react';
import { App, AppProviders } from '../App';
import { apiClient } from '../api/apiClient';
import { useI18n } from '../i18n';
import { useFileHistory } from '../hooks/useFileHistory';
import type { UserProfile } from '../types/api';

const mockUser: UserProfile = {
  id: 'user-app-1',
  username: 'admin',
  must_change_password: false,
  theme_color: 'rose',
  theme_mode: 'light',
  locale: 'en_US',
  time_format: '24h',
  timezone_offset_min: -240,
  trash_retention_days: 30,
  created_at: '2026-12-11T00:00:00Z',
  updated_at: '2026-12-11T00:00:00Z',
};

describe('App providers & global contextmenu suppression', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    window.sessionStorage.clear();
    window.localStorage.clear();
    document.documentElement.lang = '';
    vi.spyOn(window, 'fetch').mockResolvedValue(
      new Response(JSON.stringify({ status: 'ok', max_upload_bytes: 512 * 1024 * 1024 }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    );
  });

  afterEach(() => {
    vi.restoreAllMocks();
    window.sessionStorage.clear();
    window.localStorage.clear();
  });

  it('mounts I18nProvider and FileHistoryProvider inside AuthProvider and syncs user locale and undo history', async () => {
    vi.spyOn(apiClient, 'refreshSession').mockResolvedValue({
      access_token: 'mock-jwt',
      expires_in_seconds: 900,
      user: mockUser,
    });

    let capturedHistory!: ReturnType<typeof useFileHistory>;
    function Probe() {
      const { locale, language } = useI18n();
      capturedHistory = useFileHistory();
      return (
        <div>
          <span data-testid="probe-locale">{`${locale}:${language}`}</span>
          <span data-testid="probe-history-len">{capturedHistory.undoStack.length}</span>
        </div>
      );
    }

    render(
      <AppProviders>
        <Probe />
      </AppProviders>
    );

    await waitFor(() => {
      expect(screen.getByTestId('probe-locale')).toHaveTextContent('en_US:en');
      expect(document.documentElement.lang).toBe('en-US');
    });

    // FileHistoryProvider is actively mounted (not no-op fallback) and records entries
    act(() => {
      capturedHistory.record({
        type: 'create_folder',
        id: 'folder-1',
        name: 'Docs',
        parentFolderId: null,
      });
    });

    expect(screen.getByTestId('probe-history-len')).toHaveTextContent('1');
  });

  it('suppresses native browser contextmenu globally while preserving dedicated React onContextMenu handlers', async () => {
    vi.spyOn(apiClient, 'refreshSession').mockResolvedValue(null);
    const dedicatedHandler = vi.fn((e: React.MouseEvent) => {
      e.preventDefault();
    });

    const { unmount } = render(
      <AppProviders>
        <div data-testid="ordinary-element">Plain area</div>
        <div data-testid="custom-menu-element" onContextMenu={dedicatedHandler}>
          Custom context area
        </div>
      </AppProviders>
    );

    const ordinary = screen.getByTestId('ordinary-element');
    const ordinaryEvent = new MouseEvent('contextmenu', { bubbles: true, cancelable: true });
    ordinary.dispatchEvent(ordinaryEvent);
    expect(ordinaryEvent.defaultPrevented).toBe(true);

    const custom = screen.getByTestId('custom-menu-element');
    const customEvent = new MouseEvent('contextmenu', { bubbles: true, cancelable: true });
    custom.dispatchEvent(customEvent);
    expect(dedicatedHandler).toHaveBeenCalledTimes(1);
    expect(customEvent.defaultPrevented).toBe(true);

    // Listener is cleanly removed on unmount
    unmount();
    const afterUnmountEvent = new MouseEvent('contextmenu', { bubbles: true, cancelable: true });
    document.body.dispatchEvent(afterUnmountEvent);
    expect(afterUnmountEvent.defaultPrevented).toBe(false);
  });

  it('renders App root with global contextmenu suppression active', async () => {
    vi.spyOn(apiClient, 'refreshSession').mockResolvedValue(null);
    window.history.pushState({}, '', '/login');

    render(<App />);

    await waitFor(() => {
      expect(document.body.textContent?.length).toBeGreaterThan(0);
    });

    const event = new MouseEvent('contextmenu', { bubbles: true, cancelable: true });
    document.body.dispatchEvent(event);
    expect(event.defaultPrevented).toBe(true);
  });
});
