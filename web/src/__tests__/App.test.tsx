import React from 'react';
import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { act, render, screen, waitFor } from '@testing-library/react';
import { RouterProvider } from 'react-router-dom';
import { App, AppProviders, createAppRouter } from '../App';
import { apiClient } from '../api/apiClient';
import { useI18n } from '../i18n';
import { useFileHistory } from '../hooks/useFileHistory';
import type { UserProfile } from '../types/api';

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

  it('allows native contextmenu inside inputs, textareas, contenteditable, links with href, code/pre blocks, and active text selections while blocking elsewhere', () => {
    vi.spyOn(apiClient, 'refreshSession').mockResolvedValue(null);

    const { unmount } = render(
      <AppProviders>
        <div data-testid="plain-div">Plain area</div>
        <input data-testid="text-input" defaultValue="hello" />
        <textarea data-testid="text-area" defaultValue="notes" />
        <div data-testid="editable-div" contentEditable={true} suppressContentEditableWarning>
          <span data-testid="editable-child">Editable text</span>
        </div>
        <div data-testid="non-editable-div" contentEditable={false}>
          Locked text
        </div>
        <a data-testid="link-with-href" href="https://example.com">
          <span data-testid="link-child">External link</span>
        </a>
        <a data-testid="link-without-href">Anchor without href</a>
        <pre data-testid="pre-block">
          <code data-testid="code-block">
            <span data-testid="code-child">const x = 1;</span>
          </code>
        </pre>
      </AppProviders>
    );

    const dispatchContextMenu = (target: EventTarget) => {
      const event = new MouseEvent('contextmenu', { bubbles: true, cancelable: true });
      target.dispatchEvent(event);
      return event;
    };

    // Allowed elements
    expect(dispatchContextMenu(screen.getByTestId('text-input')).defaultPrevented).toBe(false);
    expect(dispatchContextMenu(screen.getByTestId('text-area')).defaultPrevented).toBe(false);
    expect(dispatchContextMenu(screen.getByTestId('editable-div')).defaultPrevented).toBe(false);
    expect(dispatchContextMenu(screen.getByTestId('editable-child')).defaultPrevented).toBe(false);
    expect(dispatchContextMenu(screen.getByTestId('link-with-href')).defaultPrevented).toBe(false);
    expect(dispatchContextMenu(screen.getByTestId('link-child')).defaultPrevented).toBe(false);
    expect(dispatchContextMenu(screen.getByTestId('pre-block')).defaultPrevented).toBe(false);
    expect(dispatchContextMenu(screen.getByTestId('code-block')).defaultPrevented).toBe(false);
    expect(dispatchContextMenu(screen.getByTestId('code-child')).defaultPrevented).toBe(false);

    // Allowed on text node targets inside allowed elements
    const codeTextNode = screen.getByTestId('code-child').firstChild;
    expect(codeTextNode).not.toBeNull();
    expect(dispatchContextMenu(codeTextNode!).defaultPrevented).toBe(false);

    // Blocked elements when there is no text selection
    expect(dispatchContextMenu(screen.getByTestId('plain-div')).defaultPrevented).toBe(true);
    expect(dispatchContextMenu(screen.getByTestId('non-editable-div')).defaultPrevented).toBe(true);
    expect(dispatchContextMenu(screen.getByTestId('link-without-href')).defaultPrevented).toBe(true);

    // Allowed on ordinary element when active text selection exists
    const getSelectionSpy = vi.spyOn(window, 'getSelection').mockReturnValue({
      toString: () => 'selected text',
    } as Selection);
    expect(dispatchContextMenu(screen.getByTestId('plain-div')).defaultPrevented).toBe(false);

    // Blocked again when selection is empty
    getSelectionSpy.mockReturnValue({
      toString: () => '',
    } as Selection);
    expect(dispatchContextMenu(screen.getByTestId('plain-div')).defaultPrevented).toBe(true);

    unmount();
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

  it('creates a Data Router via createAppRouter(initialEntries) supporting RouterProvider routes', async () => {
    vi.spyOn(apiClient, 'refreshSession').mockResolvedValue(null);
    const router = createAppRouter(['/login']);

    render(
      <AppProviders>
        <RouterProvider router={router} />
      </AppProviders>
    );

    expect(await screen.findByLabelText(/^usuario$/i)).toBeInTheDocument();
  });
});
