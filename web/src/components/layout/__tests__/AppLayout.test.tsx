import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { AppLayout } from '../AppLayout';
import { UploadProvider } from '../../../hooks/useUploads';
import { ToastProvider } from '../../ui/Toast';
import { ThemeProvider } from '../../../hooks/useTheme';
import { AuthProvider } from '../../../hooks/useAuth';
import { I18nProvider, LOCALE_STORAGE_KEY, useI18n } from '../../../i18n';
import { apiClient } from '../../../api/apiClient';

function renderAppLayout(initialEntry = '/files') {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <ThemeProvider>
        <ToastProvider>
          <AuthProvider>
            <UploadProvider>
              <Routes>
                <Route element={<AppLayout />}>
                  <Route path="/files" element={<div>Vista Archivos</div>} />
                  <Route path="/files/folder/:folderId" element={<div>Subcarpeta</div>} />
                  <Route path="/notes" element={<div>Vista Notas</div>} />
                  <Route path="/notes/:noteId" element={<div>Nota Detalle</div>} />
                  <Route path="/shares" element={<div>Vista Compartidos</div>} />
                  <Route path="/trash" element={<div>Vista Papelera</div>} />
                  <Route path="/settings" element={<div>Vista Ajustes</div>} />
                  <Route path="/search" element={<div>Vista Buscar</div>} />
                </Route>
              </Routes>
            </UploadProvider>
          </AuthProvider>
        </ToastProvider>
      </ThemeProvider>
    </MemoryRouter>
  );
}

describe('AppLayout navigation without anchor href hover previews', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    vi.spyOn(apiClient, 'refreshSession').mockResolvedValue({
      access_token: 'jwt-1',
      expires_in_seconds: 900,
      user: {
        id: 'u1',
        username: 'angel',
        must_change_password: false,
        theme_color: 'periwinkle',
        theme_mode: 'light',
        created_at: '2026-12-08T00:00:00Z',
        updated_at: '2026-12-08T00:00:00Z',
      },
    });
    vi.spyOn(window, 'fetch').mockResolvedValue(new Response(null, { status: 204 }));
  });

  afterEach(() => {
    localStorage.removeItem(LOCALE_STORAGE_KEY);
    vi.restoreAllMocks();
  });

  it('renders navigation items as buttons with zero <a> tags, tracks aria-current="page", and navigates cleanly', async () => {
    const user = userEvent.setup();
    const { container } = renderAppLayout('/files/folder/dir-1');

    expect(await screen.findByText('Subcarpeta')).toBeInTheDocument();

    // Zero <a> elements anywhere in the layout shell (no browser hover URL status preview)
    expect(container.querySelectorAll('a')).toHaveLength(0);

    const filesBtn = screen.getByRole('button', { name: 'Archivos' });
    const notesBtn = screen.getByRole('button', { name: 'Notas' });
    expect(filesBtn).toHaveAttribute('aria-current', 'page');
    expect(notesBtn).not.toHaveAttribute('aria-current');

    // Navigate to Notes via button
    await user.click(notesBtn);
    expect(await screen.findByText('Vista Notas')).toBeInTheDocument();
    expect(notesBtn).toHaveAttribute('aria-current', 'page');
    expect(filesBtn).not.toHaveAttribute('aria-current');

    // Clicking brand button returns to /files
    await user.click(screen.getByRole('button', { name: 'Nexxa' }));
    expect(await screen.findByText('Vista Archivos')).toBeInTheDocument();
    expect(filesBtn).toHaveAttribute('aria-current', 'page');
  });

  it('translates shell navigation, search trigger, and sign-out button live when switching locale to en_US', async () => {
    vi.spyOn(apiClient, 'refreshSession').mockResolvedValue(null);

    function LocaleToggleHarness() {
      const { setLocale } = useI18n();
      return (
        <div>
          <button type="button" onClick={() => setLocale('en_US')}>
            Switch EN
          </button>
          <button type="button" onClick={() => setLocale('es_DO')}>
            Switch ES
          </button>
        </div>
      );
    }

    const user = userEvent.setup();
    render(
      <MemoryRouter initialEntries={['/files']}>
        <ThemeProvider>
          <ToastProvider>
            <AuthProvider>
              <I18nProvider initialLocale="es_DO">
                <UploadProvider>
                  <AppLayout>
                    <LocaleToggleHarness />
                  </AppLayout>
                </UploadProvider>
              </I18nProvider>
            </AuthProvider>
          </ToastProvider>
        </ThemeProvider>
      </MemoryRouter>
    );

    expect(await screen.findByRole('button', { name: 'Archivos' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Ajustes' })).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Switch EN' }));
    expect(screen.getByRole('button', { name: 'Files' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Notes' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Shared' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Trash' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Settings' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /search files and notes/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /sign out/i })).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Switch ES' }));
    expect(screen.getByRole('button', { name: 'Archivos' })).toBeInTheDocument();
  });
});

describe('AppLayout mobile drawer smooth animation and accessibility', () => {
  const originalInnerWidth = window.innerWidth;

  beforeEach(() => {
    vi.restoreAllMocks();
    document.body.style.overflow = '';
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      writable: true,
      value: 390,
    });
    vi.spyOn(apiClient, 'refreshSession').mockResolvedValue({
      access_token: 'jwt-1',
      expires_in_seconds: 900,
      user: {
        id: 'u1',
        username: 'angel',
        must_change_password: false,
        theme_color: 'periwinkle',
        theme_mode: 'light',
        created_at: '2026-12-08T00:00:00Z',
        updated_at: '2026-12-08T00:00:00Z',
      },
    });
    vi.spyOn(window, 'fetch').mockResolvedValue(new Response(null, { status: 204 }));
  });

  afterEach(() => {
    document.body.style.overflow = '';
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      writable: true,
      value: originalInnerWidth,
    });
    localStorage.removeItem(LOCALE_STORAGE_KEY);
    vi.restoreAllMocks();
  });

  it('keeps the mobile drawer continuously mounted and toggles GPU drawer classes, data-open, shadow-xl, and scroll lock on open and close via X button, backdrop click, and Escape', async () => {
    const user = userEvent.setup();
    document.body.style.overflow = 'auto';
    renderAppLayout('/files');

    expect(await screen.findByText('Vista Archivos')).toBeInTheDocument();

    const openBtn = screen.getByRole('button', { name: 'Abrir menú' });
    const overlay = screen.getByTestId('mobile-drawer-overlay');
    const backdrop = screen.getByTestId('mobile-drawer-backdrop');
    const drawer = document.getElementById('nexxa-mobile-drawer');

    expect(drawer).not.toBeNull();
    expect(openBtn).toHaveAttribute('aria-expanded', 'false');
    expect(openBtn).toHaveAttribute('aria-controls', 'nexxa-mobile-drawer');

    // Closed state: continuously mounted with GPU CSS classes, data-open="false", no shadow-xl, inert & aria-hidden
    expect(overlay).toHaveClass('pointer-events-none');
    expect(overlay).toHaveAttribute('aria-hidden', 'true');
    expect(overlay).toHaveAttribute('inert');
    expect(overlay.style.overscrollBehavior).toBe('contain');
    expect(backdrop).toHaveClass('nexxa-mobile-drawer-backdrop');
    expect(backdrop).toHaveAttribute('data-open', 'false');
    expect(drawer).toHaveClass('nexxa-mobile-drawer-panel');
    expect(drawer).toHaveAttribute('data-open', 'false');
    expect(drawer).not.toHaveClass('shadow-xl', '-translate-x-full', 'translate-x-0');
    expect(drawer!.style.overscrollBehavior).toBe('contain');
    expect(drawer).toHaveAttribute('role', 'dialog');
    expect(drawer).not.toHaveAttribute('aria-modal');
    expect(drawer).toHaveAttribute('aria-hidden', 'true');
    expect(document.body.style.overflow).toBe('auto');

    // Open mobile drawer
    await user.click(openBtn);

    expect(openBtn).toHaveAttribute('aria-expanded', 'true');
    expect(overlay).toHaveClass('pointer-events-auto');
    expect(overlay).not.toHaveClass('pointer-events-none');
    expect(overlay).toHaveAttribute('aria-hidden', 'false');
    expect(overlay).not.toHaveAttribute('inert');
    expect(backdrop).toHaveClass('nexxa-mobile-drawer-backdrop');
    expect(backdrop).toHaveAttribute('data-open', 'true');
    expect(drawer).toHaveClass('nexxa-mobile-drawer-panel', 'shadow-xl');
    expect(drawer).toHaveAttribute('data-open', 'true');
    expect(drawer).not.toHaveClass('-translate-x-full', 'translate-x-0');
    expect(drawer).toHaveAttribute('aria-modal', 'true');
    expect(drawer).toHaveAttribute('aria-hidden', 'false');
    expect(document.body.style.overflow).toBe('hidden');

    // 1. Close via X button — node stays mounted and animates back to closed state
    const closeBtn = within(drawer!).getByRole('button', { name: 'Cerrar menú' });
    await user.click(closeBtn);

    expect(document.getElementById('nexxa-mobile-drawer')).toBe(drawer);
    expect(openBtn).toHaveAttribute('aria-expanded', 'false');
    expect(overlay).toHaveClass('pointer-events-none');
    expect(overlay).toHaveAttribute('aria-hidden', 'true');
    expect(overlay).toHaveAttribute('inert');
    expect(backdrop).toHaveAttribute('data-open', 'false');
    expect(drawer).toHaveAttribute('data-open', 'false');
    expect(drawer).not.toHaveClass('shadow-xl');
    expect(drawer).toHaveAttribute('aria-hidden', 'true');
    expect(drawer).not.toHaveAttribute('aria-modal');
    expect(document.body.style.overflow).toBe('auto');

    // 2. Re-open and close via backdrop click
    await user.click(openBtn);
    expect(drawer).toHaveAttribute('data-open', 'true');
    expect(drawer).toHaveClass('shadow-xl');
    expect(document.body.style.overflow).toBe('hidden');

    await user.click(backdrop);
    expect(document.getElementById('nexxa-mobile-drawer')).toBe(drawer);
    expect(drawer).toHaveAttribute('data-open', 'false');
    expect(drawer).not.toHaveClass('shadow-xl');
    expect(overlay).toHaveAttribute('aria-hidden', 'true');
    expect(overlay).toHaveAttribute('inert');
    expect(backdrop).toHaveAttribute('data-open', 'false');
    expect(document.body.style.overflow).toBe('auto');

    // 3. Re-open and close via Escape key
    await user.click(openBtn);
    expect(drawer).toHaveAttribute('data-open', 'true');
    expect(document.body.style.overflow).toBe('hidden');

    await user.keyboard('{Escape}');
    expect(document.getElementById('nexxa-mobile-drawer')).toBe(drawer);
    expect(drawer).toHaveAttribute('data-open', 'false');
    expect(drawer).not.toHaveClass('shadow-xl');
    expect(overlay).toHaveAttribute('aria-hidden', 'true');
    expect(overlay).toHaveAttribute('inert');
    expect(backdrop).toHaveAttribute('data-open', 'false');
    expect(document.body.style.overflow).toBe('auto');
  });

  it('auto-closes the mobile drawer and restores body overflow on desktop resize, route navigation, and unmount', async () => {
    const user = userEvent.setup();
    const { unmount } = renderAppLayout('/files');

    expect(await screen.findByText('Vista Archivos')).toBeInTheDocument();

    const openBtn = screen.getByRole('button', { name: 'Abrir menú' });
    const overlay = screen.getByTestId('mobile-drawer-overlay');
    const drawer = document.getElementById('nexxa-mobile-drawer')!;

    // Open and navigate via drawer item (route change auto-closes drawer)
    await user.click(openBtn);
    expect(drawer).toHaveAttribute('data-open', 'true');
    expect(document.body.style.overflow).toBe('hidden');

    await user.click(within(drawer).getByRole('button', { name: 'Notas' }));
    expect(await screen.findByText('Vista Notas')).toBeInTheDocument();
    expect(drawer).toHaveAttribute('data-open', 'false');
    expect(overlay).toHaveAttribute('aria-hidden', 'true');
    expect(document.body.style.overflow).toBe('');

    // Open and trigger route change via Ctrl+K (exercises location.pathname effect directly)
    await user.click(openBtn);
    expect(drawer).toHaveAttribute('data-open', 'true');
    expect(document.body.style.overflow).toBe('hidden');

    await user.keyboard('{Control>}k{/Control}');
    expect(await screen.findByText('Vista Buscar')).toBeInTheDocument();
    expect(drawer).toHaveAttribute('data-open', 'false');
    expect(overlay).toHaveAttribute('aria-hidden', 'true');
    expect(document.body.style.overflow).toBe('');

    // Open and resize viewport to desktop (>= 768px)
    await user.click(openBtn);
    expect(drawer).toHaveAttribute('data-open', 'true');
    expect(document.body.style.overflow).toBe('hidden');

    act(() => {
      Object.defineProperty(window, 'innerWidth', {
        configurable: true,
        writable: true,
        value: 1024,
      });
      fireEvent(window, new Event('resize'));
    });

    expect(drawer).toHaveAttribute('data-open', 'false');
    expect(overlay).toHaveAttribute('aria-hidden', 'true');
    expect(document.body.style.overflow).toBe('');

    // Open and unmount while open -> body overflow must still be restored
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      writable: true,
      value: 390,
    });
    document.body.style.overflow = 'scroll';
    await user.click(openBtn);
    expect(document.body.style.overflow).toBe('hidden');

    unmount();
    expect(document.body.style.overflow).toBe('scroll');
  });
});
