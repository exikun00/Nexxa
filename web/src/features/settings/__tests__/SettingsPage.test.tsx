import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { SettingsPage } from '../SettingsPage';
import { ThemeProvider } from '../../../hooks/useTheme';
import { ToastProvider } from '../../../components/ui/Toast';
import { AuthProvider } from '../../../hooks/useAuth';
import { I18nProvider } from '../../../i18n';
import { apiClient, ApiError } from '../../../api/apiClient';
import type { StorageStats } from '../../../types/api';

const mockStorageStats: StorageStats = {
  files: {
    max_bytes: 15 * 1024 * 1024 * 1024,
    used_bytes: 16 * 1024 * 1024 * 1024,
    remaining_bytes: 0,
    usage_percent: 100,
    over_quota: true,
    uploads_disabled: false,
  },
  categories: {
    images_bytes: 4 * 1024 * 1024 * 1024,
    videos_bytes: 8 * 1024 * 1024 * 1024,
    text_bytes: 1024 * 1024 * 512,
    other_bytes: 3.5 * 1024 * 1024 * 1024,
  },
  thumbnails: {
    max_bytes: 256 * 1024 * 1024,
    used_bytes: 128 * 1024 * 1024,
    remaining_bytes: 128 * 1024 * 1024,
    threshold_percent: 90,
    threshold_reached: false,
    disabled: false,
  },
};

function renderSettings() {
  return render(
    <MemoryRouter>
      <ThemeProvider>
        <ToastProvider>
          <AuthProvider>
            <I18nProvider>
              <SettingsPage />
            </I18nProvider>
          </AuthProvider>
        </ToastProvider>
      </ThemeProvider>
    </MemoryRouter>
  );
}

describe('SettingsPage', () => {
  beforeEach(() => {
    localStorage.clear();
    document.documentElement.lang = '';
    apiClient.setAccessToken('valid-jwt');
    vi.spyOn(apiClient, 'refreshSession').mockResolvedValue({
      access_token: 'valid-jwt',
      expires_in_seconds: 900,
      user: {
        id: 'u1',
        username: 'angel',
        must_change_password: false,
        theme_color: 'periwinkle',
        theme_mode: 'light',
        locale: 'es_DO',
        time_format: '12h',
        timezone_offset_min: -240,
        trash_retention_days: 30,
        defaults: {
          default_locale: 'es_DO',
          default_trash_retention_days: 30,
        },
        created_at: '2026-12-08T00:00:00Z',
        updated_at: '2026-12-08T00:00:00Z',
      },
    });
  });

  afterEach(() => {
    apiClient.setAccessToken(null);
    vi.restoreAllMocks();
  });

  it('shows updated session copy without Android demo labels and allows revoking remote sessions', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/storage/stats') return mockStorageStats;
      return {
        items: [
          {
            id: 's-web',
            client_type: 'web',
            device_name: 'Firefox Linux',
            ip_address: '127.0.0.1',
            is_current: true,
            last_used_at: '2026-12-08T12:00:00Z',
            created_at: '2026-12-08T10:00:00Z',
            expires_at: '2027-01-07T10:00:00Z',
          },
          {
            id: 's-remote',
            client_type: 'mobile',
            device_name: 'Pixel 9 Pro',
            ip_address: '192.168.1.44',
            is_current: false,
            last_used_at: '2026-12-08T11:30:00Z',
            created_at: '2026-12-08T09:00:00Z',
            expires_at: '2027-01-07T09:00:00Z',
          },
        ],
      };
    });
    const delSpy = vi.spyOn(apiClient, 'delete').mockResolvedValue(undefined);
    const user = userEvent.setup();

    renderSettings();

    expect(await screen.findByText('Firefox Linux')).toBeInTheDocument();
    expect(screen.getByText('Pixel 9 Pro')).toBeInTheDocument();
    expect(
      screen.getByText(/tu preferencia se guarda en el servidor y se sincronizará con todas tus sesiones\./i)
    ).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: /^sesiones activas$/i })).toBeInTheDocument();
    expect(screen.queryByText(/futura app de android/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/^android$/i)).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /revocar sesión pixel 9 pro/i }));
    await waitFor(() => {
      expect(delSpy).toHaveBeenCalledWith('/account/sessions/s-remote');
    });
    expect(screen.queryByText('Pixel 9 Pro')).not.toBeInTheDocument();
  });

  it('shows only 3 locales without codes under Idioma, applies language only on Save preferences instantaneously, and isolates Trash retention without server default hint', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/storage/stats') return mockStorageStats;
      return { items: [] };
    });
    const delSpy = vi.spyOn(apiClient, 'delete').mockResolvedValue({
      ...mockStorageStats,
      thumbnails: {
        ...mockStorageStats.thumbnails,
        used_bytes: 0,
        remaining_bytes: 256 * 1024 * 1024,
      },
    });
    const patchSpy = vi.spyOn(apiClient, 'patch').mockResolvedValue({});

    const user = userEvent.setup();
    renderSettings();

    // Over-quota banner present without remediation advice
    const overQuota = await screen.findByTestId('over-quota-banner');
    expect(overQuota).toHaveTextContent(/sobre-llenado/i);
    expect(overQuota.textContent?.toLowerCase()).not.toMatch(/elimina|borra|vacía|libera/);

    // 4 categories visible
    expect(screen.getByText('Imágenes')).toBeInTheDocument();
    expect(screen.getByText('Videos')).toBeInTheDocument();
    expect(screen.getByText('Texto')).toBeInTheDocument();
    expect(screen.getByText('Otros')).toBeInTheDocument();

    // Clear thumbnails with confirmation
    await user.click(screen.getByRole('button', { name: /limpiar miniaturas/i }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: /limpiar miniaturas/i }));
    await waitFor(() => {
      expect(delSpy).toHaveBeenCalledWith('/storage/thumbnails');
    });

    // Dedicated Language & Time section (uses "Idioma", NOT "Configuración regional")
    const languageSection = screen.getByRole('region', { name: /^idioma y hora$/i });
    const localeSelect = within(languageSection).getByLabelText(/^idioma$/i) as HTMLSelectElement;
    expect(screen.queryByText(/configuración regional/i)).not.toBeInTheDocument();

    const options = Array.from(localeSelect.options).map((opt) => ({
      value: opt.value,
      label: opt.textContent,
    }));
    expect(options).toEqual([
      { value: 'es_DO', label: 'Español (República Dominicana)' },
      { value: 'es_ES', label: 'Español (España)' },
      { value: 'en_US', label: 'English (United States)' },
    ]);
    for (const opt of options) {
      expect(opt.label).not.toMatch(/es_DO|es_ES|en_US/);
    }

    // Dedicated Trash section is separate from Language & Time and has NO server default hint
    const trashSection = screen.getByRole('region', { name: /^papelera$/i });
    expect(within(languageSection).queryByLabelText(/días en la papelera/i)).not.toBeInTheDocument();
    const daysInput = within(trashSection).getByLabelText(/días en la papelera/i);
    expect(screen.queryByText(/valor por defecto del servidor/i)).not.toBeInTheDocument();

    // Selecting English (en_US) in the dropdown does NOT apply or save before clicking "Guardar preferencias"
    await user.selectOptions(localeSelect, 'en_US');
    expect(localeSelect).toHaveValue('en_US');
    expect(patchSpy).not.toHaveBeenCalled();
    expect(screen.getByRole('heading', { name: /^ajustes$/i })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: /^idioma y hora$/i })).toBeInTheDocument();
    expect(document.documentElement.lang).toBe('es-DO');

    // Clicking "Guardar preferencias" saves locale and switches UI to English instantaneously without reload
    await user.click(within(languageSection).getByRole('button', { name: /guardar preferencias/i }));
    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledWith('/account/preferences', {
        locale: 'en_US',
        time_format: '12h',
        timezone_offset_min: -240,
      });
    });

    expect(screen.getByRole('heading', { name: /^settings$/i })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: /^appearance & palette$/i })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: /^language & time$/i })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: /^trash$/i })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: /^account & security$/i })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: /^active sessions$/i })).toBeInTheDocument();
    expect(screen.getByLabelText(/^language$/i)).toHaveValue('en_US');
    expect(document.documentElement.lang).toBe('en-US');

    // GMT offset hints also switch to English
    const timezoneSelect = screen.getByLabelText(/time offset \(gmt\)/i) as HTMLSelectElement;
    expect(Array.from(timezoneSelect.options).some((o) => o.textContent?.includes('UTC / London'))).toBe(true);

    // Save Trash retention in dedicated Trash section while in English
    const enTrashSection = screen.getByRole('region', { name: /^trash$/i });
    await user.clear(daysInput);
    await user.type(daysInput, '45');
    await user.click(within(enTrashSection).getByRole('button', { name: /save changes/i }));

    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledWith('/account/preferences', {
        trash_retention_days: 45,
      });
    });

    // Selecting Spanish (es_ES) does NOT switch UI until "Save preferences" is clicked
    const patchCallsBeforeEsSelect = patchSpy.mock.calls.length;
    await user.selectOptions(screen.getByLabelText(/^language$/i), 'es_ES');
    expect(patchSpy).toHaveBeenCalledTimes(patchCallsBeforeEsSelect);
    expect(screen.getByRole('heading', { name: /^settings$/i })).toBeInTheDocument();
    expect(document.documentElement.lang).toBe('en-US');

    await user.click(screen.getByRole('button', { name: /24-hour/i }));
    await user.selectOptions(screen.getByLabelText(/time offset \(gmt\)/i), '60');
    await user.click(screen.getByRole('button', { name: /save preferences/i }));

    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledWith('/account/preferences', {
        locale: 'es_ES',
        time_format: '24h',
        timezone_offset_min: 60,
      });
    });
    expect(screen.getByRole('heading', { name: /^ajustes$/i })).toBeInTheDocument();
    expect(document.documentElement.lang).toBe('es-ES');
  });

  it('shows real storage error with Retry button when /storage/stats fails and recovers on retry', async () => {
    let storageAttempts = 0;
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/storage/stats') {
        storageAttempts += 1;
        if (storageAttempts === 1) {
          throw new ApiError(500, 'STORAGE_ERROR', 'Fallo leyendo cuota en disco.');
        }
        return mockStorageStats;
      }
      return { items: [] };
    });

    const user = userEvent.setup();
    renderSettings();

    const errBanner = await screen.findByTestId('settings-storage-error');
    expect(errBanner).toHaveTextContent('Fallo leyendo cuota en disco.');

    await user.click(within(errBanner).getByRole('button', { name: /reintentar/i }));

    expect(await screen.findByTestId('over-quota-banner')).toBeInTheDocument();
    expect(screen.queryByTestId('settings-storage-error')).not.toBeInTheDocument();
    expect(storageAttempts).toBe(2);
  });

  it('reverts theme selection and displays danger toast when PATCH /account/preferences fails in SettingsPage', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/storage/stats') return mockStorageStats;
      return { items: [] };
    });
    vi.spyOn(apiClient, 'patch').mockRejectedValue(
      new ApiError(500, 'PREFS_ERROR', 'No se pudo guardar el tema en el servidor.')
    );

    const user = userEvent.setup();
    renderSettings();

    const periwinkleBtn = await screen.findByRole('button', { name: /periwinkle mist/i });
    const mintBtn = screen.getByRole('button', { name: /mint sage/i });
    await waitFor(() => {
      expect(periwinkleBtn).toHaveAttribute('aria-pressed', 'true');
    });

    await user.click(mintBtn);

    expect(await screen.findByText('No se pudo guardar el tema en el servidor.')).toBeInTheDocument();
    expect(screen.getAllByText('No se pudo guardar el tema en el servidor.')).toHaveLength(1);
    expect(periwinkleBtn).toHaveAttribute('aria-pressed', 'true');
    expect(mintBtn).toHaveAttribute('aria-pressed', 'false');
    expect(document.documentElement.dataset.theme).toBe('periwinkle');
  });

  it('emits strictly 1 error toast (no double toast) and rolls back when ToastProvider wraps ThemeProvider as in App', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/storage/stats') return mockStorageStats;
      return { items: [] };
    });
    vi.spyOn(apiClient, 'patch')
      .mockRejectedValueOnce(new ApiError(500, 'PREFS_ERROR', 'Fallo guardando color.'))
      .mockRejectedValueOnce(new ApiError(503, 'PREFS_ERROR', 'Fallo guardando modo.'));

    const user = userEvent.setup();
    render(
      <MemoryRouter>
        <ToastProvider>
          <ThemeProvider>
            <AuthProvider>
              <I18nProvider>
                <SettingsPage />
              </I18nProvider>
            </AuthProvider>
          </ThemeProvider>
        </ToastProvider>
      </MemoryRouter>
    );

    const periwinkleBtn = await screen.findByRole('button', { name: /periwinkle mist/i });
    const mintBtn = screen.getByRole('button', { name: /mint sage/i });
    await waitFor(() => {
      expect(periwinkleBtn).toHaveAttribute('aria-pressed', 'true');
    });

    // Failing theme color save -> strictly 1 toast and rollback to periwinkle
    await user.click(mintBtn);
    expect(await screen.findByText('Fallo guardando color.')).toBeInTheDocument();
    expect(screen.getAllByText('Fallo guardando color.')).toHaveLength(1);
    expect(periwinkleBtn).toHaveAttribute('aria-pressed', 'true');
    expect(document.documentElement.dataset.theme).toBe('periwinkle');

    // Failing theme mode save -> strictly 1 toast and rollback to light
    await user.click(screen.getByRole('button', { name: /modo oscuro/i }));
    expect(await screen.findByText('Fallo guardando modo.')).toBeInTheDocument();
    expect(screen.getAllByText('Fallo guardando modo.')).toHaveLength(1);
    expect(document.documentElement.dataset.mode).toBe('light');
  });

  it('displays real ApiError messages for session load/revoke failures and reloads sessions when revoking a single session fails', async () => {
    let sessionsGetCalls = 0;
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/storage/stats') return mockStorageStats;
      sessionsGetCalls += 1;
      if (sessionsGetCalls === 1) {
        return {
          items: [
            {
              id: 's-current',
              client_type: 'web',
              device_name: 'Chrome Desktop',
              ip_address: '127.0.0.1',
              is_current: true,
              last_used_at: '2026-12-08T12:00:00Z',
              created_at: '2026-12-08T10:00:00Z',
              expires_at: '2027-01-07T10:00:00Z',
            },
            {
              id: 's-stale',
              client_type: 'mobile',
              device_name: 'Old Phone',
              ip_address: '10.0.0.5',
              is_current: false,
              last_used_at: '2026-12-08T11:00:00Z',
              created_at: '2026-12-08T09:00:00Z',
              expires_at: '2027-01-07T09:00:00Z',
            },
          ],
        };
      }
      // Second GET after failed revoke returns updated server state (stale session gone, new tablet present)
      return {
        items: [
          {
            id: 's-current',
            client_type: 'web',
            device_name: 'Chrome Desktop',
            ip_address: '127.0.0.1',
            is_current: true,
            last_used_at: '2026-12-08T12:00:00Z',
            created_at: '2026-12-08T10:00:00Z',
            expires_at: '2027-01-07T10:00:00Z',
          },
          {
            id: 's-rotated',
            client_type: 'mobile',
            device_name: 'New Tablet',
            ip_address: '10.0.0.9',
            is_current: false,
            last_used_at: '2026-12-08T12:05:00Z',
            created_at: '2026-12-08T12:01:00Z',
            expires_at: '2027-01-07T12:01:00Z',
          },
        ],
      };
    });

    vi.spyOn(apiClient, 'delete')
      .mockRejectedValueOnce(new ApiError(404, 'SESSION_NOT_FOUND', 'La sesión ya fue revocada o rotada.'))
      .mockRejectedValueOnce(new ApiError(503, 'SESSIONS_BUSY', 'Servicio de sesiones temporalmente ocupado.'));

    const user = userEvent.setup();
    renderSettings();

    expect(await screen.findByText('Old Phone')).toBeInTheDocument();

    // Failing single-session revoke shows real ApiError message AND reloads sessions to resync
    await user.click(screen.getByRole('button', { name: /revocar sesión old phone/i }));
    expect(await screen.findByText('La sesión ya fue revocada o rotada.')).toBeInTheDocument();
    await waitFor(() => {
      expect(sessionsGetCalls).toBe(2);
      expect(screen.queryByText('Old Phone')).not.toBeInTheDocument();
      expect(screen.getByText('New Tablet')).toBeInTheDocument();
    });

    // Failing revoke-others shows real ApiError message
    await user.click(screen.getByRole('button', { name: /cerrar las demás sesiones/i }));
    expect(await screen.findByText('Servicio de sesiones temporalmente ocupado.')).toBeInTheDocument();
  });

  it('displays real ApiError message when loading active sessions fails', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/storage/stats') return mockStorageStats;
      throw new ApiError(502, 'SESSIONS_UPSTREAM', 'No se pudo consultar la tabla de sesiones.');
    });

    renderSettings();

    expect(await screen.findByText('No se pudo consultar la tabla de sesiones.')).toBeInTheDocument();
  });

  it('shows a visible alert banner in Storage section when missing_blobs > 0 and hides it when missing_blobs === 0', async () => {
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/storage/stats') {
        return {
          ...mockStorageStats,
          files: {
            ...mockStorageStats.files,
            over_quota: false,
            missing_blobs: 3,
          },
        };
      }
      return { items: [] };
    });

    const { unmount } = renderSettings();

    const missingBanner = await screen.findByTestId('missing-blobs-banner');
    expect(missingBanner).toHaveAttribute('role', 'alert');
    expect(missingBanner).toHaveTextContent(/3 archivos/i);
    expect(missingBanner).toHaveTextContent(/blob.*falta.*disco/i);
    unmount();

    // Singular count (1 missing blob)
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/storage/stats') {
        return {
          ...mockStorageStats,
          files: {
            ...mockStorageStats.files,
            over_quota: false,
            missing_blobs: 1,
          },
        };
      }
      return { items: [] };
    });

    const renderedSingular = renderSettings();
    const singularBanner = await screen.findByTestId('missing-blobs-banner');
    expect(singularBanner).toHaveAttribute('role', 'alert');
    expect(singularBanner).toHaveTextContent(/1 archivo/i);
    renderedSingular.unmount();

    // Zero missing blobs -> banner MUST NOT render
    vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/storage/stats') {
        return {
          ...mockStorageStats,
          files: {
            ...mockStorageStats.files,
            over_quota: false,
            missing_blobs: 0,
          },
        };
      }
      return { items: [] };
    });

    renderSettings();
    await screen.findByText('Imágenes');
    expect(screen.queryByTestId('missing-blobs-banner')).not.toBeInTheDocument();
  });
});
