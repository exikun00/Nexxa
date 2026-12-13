import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { render, screen } from '@testing-library/react';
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
