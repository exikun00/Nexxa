import { describe, expect, it, beforeEach, afterEach, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {
  I18nProvider,
  LOCALE_STORAGE_KEY,
  resolveLanguage,
  translate,
  useI18n,
} from './index';
import { es } from './locales/es';
import { en } from './locales/en';
import { AuthProvider, useAuth } from '../hooks/useAuth';
import { ThemeProvider } from '../hooks/useTheme';
import { ToastProvider } from '../components/ui/Toast';
import { apiClient } from '../api/apiClient';

function Probe({ showSwitch = false }: { showSwitch?: boolean }) {
  const { locale, language, bcp47, t } = useI18n();
  let updateLocale: ((next: string) => void) | null = null;
  if (showSwitch) {
    // eslint-disable-next-line react-hooks/rules-of-hooks
    const { updateLocalPreferences } = useAuth();
    updateLocale = (next: string) => updateLocalPreferences({ locale: next });
  }

  return (
    <div>
      <span data-testid="locale">{locale}</span>
      <span data-testid="language">{language}</span>
      <span data-testid="bcp47">{bcp47}</span>
      <span data-testid="label">{t('settings.languageLabel')}</span>
      <span data-testid="interp">{t('settings.thumbnailsThresholdReached', { percent: 90 })}</span>
      {updateLocale && (
        <>
          <button type="button" onClick={() => updateLocale?.('en_US')}>
            Switch EN
          </button>
          <button type="button" onClick={() => updateLocale?.('es_ES')}>
            Switch ES_ES
          </button>
        </>
      )}
    </div>
  );
}

describe('i18n core', () => {
  beforeEach(() => {
    localStorage.clear();
    document.documentElement.lang = '';
    document.title = '';
  });

  afterEach(() => {
    apiClient.setAccessToken(null);
    vi.restoreAllMocks();
  });

  it('maps es_DO and es_ES to Spanish (es) and en_US to English (en)', () => {
    expect(resolveLanguage('es_DO')).toBe('es');
    expect(resolveLanguage('es_ES')).toBe('es');
    expect(resolveLanguage('en_US')).toBe('en');
    expect(resolveLanguage('en-US')).toBe('en');
    expect(resolveLanguage('fr_FR')).toBe('es');
    expect(resolveLanguage(undefined)).toBe('es');
  });

  it('translates keys and interpolates parameters accurately for both languages', () => {
    expect(translate('es_DO', 'settings.languageLabel')).toBe('Idioma');
    expect(translate('es_ES', 'settings.languageLabel')).toBe('Idioma');
    expect(translate('en_US', 'settings.languageLabel')).toBe('Language');

    expect(translate('es_DO', 'settings.thumbnailsThresholdReached', { percent: 90 })).toBe(
      'Límite del 90% alcanzado'
    );
    expect(translate('en_US', 'settings.thumbnailsThresholdReached', { percent: 90 })).toBe(
      '90% limit reached'
    );
  });

  it('maintains complete key parity and non-empty strings across es and en dictionaries', () => {
    const esKeys = Object.keys(es).sort();
    const enKeys = Object.keys(en).sort();
    expect(enKeys).toEqual(esKeys);

    for (const key of esKeys as Array<keyof typeof es>) {
      expect(es[key].trim().length, `empty es key: ${key}`).toBeGreaterThan(0);
      expect(en[key].trim().length, `empty en key: ${key}`).toBeGreaterThan(0);
    }
  });

  it('provides a safe es_DO fallback when useI18n is called outside I18nProvider', () => {
    render(<Probe />);
    expect(screen.getByTestId('locale')).toHaveTextContent('es_DO');
    expect(screen.getByTestId('language')).toHaveTextContent('es');
    expect(screen.getByTestId('bcp47')).toHaveTextContent('es-DO');
    expect(screen.getByTestId('label')).toHaveTextContent('Idioma');
  });

  it('reads cached localStorage locale on unauthenticated renders and updates document lang', () => {
    localStorage.setItem(LOCALE_STORAGE_KEY, 'en_US');
    render(
      <I18nProvider>
        <Probe />
      </I18nProvider>
    );

    expect(screen.getByTestId('locale')).toHaveTextContent('en_US');
    expect(screen.getByTestId('language')).toHaveTextContent('en');
    expect(screen.getByTestId('label')).toHaveTextContent('Language');
    expect(document.documentElement.lang).toBe('en-US');
    expect(document.title).toBe('Nexxa — Personal File and Note Workspace');
  });

  it('syncs reactively with AuthProvider preferences, updates document.lang, and caches to localStorage', async () => {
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
        defaults: { default_locale: 'es_DO', default_trash_retention_days: 30 },
        created_at: '2026-12-08T00:00:00Z',
        updated_at: '2026-12-08T00:00:00Z',
      },
    });

    const user = userEvent.setup();
    render(
      <ThemeProvider>
        <ToastProvider>
          <AuthProvider>
            <I18nProvider>
              <Probe showSwitch />
            </I18nProvider>
          </AuthProvider>
        </ToastProvider>
      </ThemeProvider>
    );

    await waitFor(() => {
      expect(screen.getByTestId('locale')).toHaveTextContent('es_DO');
    });
    expect(document.documentElement.lang).toBe('es-DO');
    expect(document.title).toBe('Nexxa — Espacio Personal de Archivos y Notas');
    expect(screen.getByTestId('label')).toHaveTextContent('Idioma');

    // Switch live to en_US
    await user.click(screen.getByRole('button', { name: 'Switch EN' }));
    expect(screen.getByTestId('locale')).toHaveTextContent('en_US');
    expect(screen.getByTestId('language')).toHaveTextContent('en');
    expect(screen.getByTestId('label')).toHaveTextContent('Language');
    expect(document.documentElement.lang).toBe('en-US');
    expect(document.title).toBe('Nexxa — Personal File and Note Workspace');
    expect(localStorage.getItem(LOCALE_STORAGE_KEY)).toBe('en_US');

    // Switch live to es_ES
    await user.click(screen.getByRole('button', { name: 'Switch ES_ES' }));
    expect(screen.getByTestId('locale')).toHaveTextContent('es_ES');
    expect(screen.getByTestId('language')).toHaveTextContent('es');
    expect(screen.getByTestId('label')).toHaveTextContent('Idioma');
    expect(document.documentElement.lang).toBe('es-ES');
    expect(document.title).toBe('Nexxa — Espacio Personal de Archivos y Notas');
    expect(localStorage.getItem(LOCALE_STORAGE_KEY)).toBe('es_ES');
  });
});
