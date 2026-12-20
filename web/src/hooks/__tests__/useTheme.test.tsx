import { useState } from 'react';
import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ThemeProvider, useTheme } from '../useTheme';
import { ToastProvider } from '../../components/ui/Toast';
import { apiClient, ApiError } from '../../api/apiClient';
import { THEME_OPTIONS, type ThemeColor } from '../../types/api';

const EXPECTED_DARK_SIDEBAR: Record<ThemeColor, string> = {
  rose: '#161418',
  sakura: '#16141A',
  mint: '#141918',
  sky: '#14191D',
  periwinkle: '#151821',
};

function ThemeHarness() {
  const { themeColor, themeMode, setThemeColor, toggleMode } = useTheme();
  const [lastError, setLastError] = useState<string | null>(null);

  return (
    <div>
      <span data-testid="active-theme">{themeColor}</span>
      <span data-testid="active-mode">{themeMode}</span>
      {lastError && <span data-testid="theme-error">{lastError}</span>}
      {THEME_OPTIONS.map((opt) => (
        <button
          key={opt.id}
          type="button"
          onClick={() => {
            setLastError(null);
            void setThemeColor(opt.id).catch((err: unknown) => {
              setLastError(err instanceof Error ? err.message : String(err));
            });
          }}
        >
          {opt.label}
        </button>
      ))}
      <button
        type="button"
        onClick={() => {
          setLastError(null);
          void toggleMode().catch((err: unknown) => {
            setLastError(err instanceof Error ? err.message : String(err));
          });
        }}
      >
        {themeMode === 'light' ? 'Activar modo oscuro' : 'Activar modo claro'}
      </button>
    </div>
  );
}

describe('useTheme', () => {
  let themeColorMeta: HTMLMetaElement;

  beforeEach(() => {
    localStorage.clear();
    document.documentElement.dataset.theme = 'periwinkle';
    document.documentElement.dataset.mode = 'light';
    themeColorMeta = document.createElement('meta');
    themeColorMeta.name = 'theme-color';
    themeColorMeta.content = '#DFE7FD';
    document.head.appendChild(themeColorMeta);
    apiClient.setAccessToken('valid-token');
  });

  afterEach(() => {
    themeColorMeta.remove();
    apiClient.setAccessToken(null);
    vi.restoreAllMocks();
  });

  it('applies all 5 pastel themes and light/dark mode to DOM, updates meta theme-color, and persists via PATCH /account/preferences', async () => {
    const patchSpy = vi.spyOn(apiClient, 'patch').mockResolvedValue({});
    const user = userEvent.setup();

    render(
      <ThemeProvider>
        <ThemeHarness />
      </ThemeProvider>
    );

    for (const opt of THEME_OPTIONS) {
      const btn = screen.getByRole('button', { name: new RegExp(opt.label, 'i') });
      await user.click(btn);
      await waitFor(() => {
        expect(document.documentElement.dataset.theme).toBe(opt.id);
      });
      expect(themeColorMeta.content).toBe(opt.hex);
      expect(patchSpy).toHaveBeenCalledWith('/account/preferences', { theme_color: opt.id });
    }

    const modeBtn = screen.getByRole('button', { name: /activar modo oscuro/i });
    await user.click(modeBtn);
    await waitFor(() => {
      expect(document.documentElement.dataset.mode).toBe('dark');
    });
    expect(patchSpy).toHaveBeenCalledWith('/account/preferences', { theme_mode: 'dark' });

    for (const opt of THEME_OPTIONS) {
      const btn = screen.getByRole('button', { name: new RegExp(opt.label, 'i') });
      await user.click(btn);
      await waitFor(() => {
        expect(document.documentElement.dataset.theme).toBe(opt.id);
      });
      expect(themeColorMeta.content).toBe(EXPECTED_DARK_SIDEBAR[opt.id]);
    }

    const lightBtn = screen.getByRole('button', { name: /activar modo claro/i });
    await user.click(lightBtn);
    await waitFor(() => {
      expect(document.documentElement.dataset.mode).toBe('light');
    });
    expect(patchSpy).toHaveBeenCalledWith('/account/preferences', { theme_mode: 'light' });
  });

  it('reverts theme color, theme mode, DOM attributes, meta tag, and localStorage and surfaces error when PATCH fails', async () => {
    const patchSpy = vi
      .spyOn(apiClient, 'patch')
      .mockRejectedValueOnce(new ApiError(500, 'INTERNAL_ERROR', 'No se pudo persistir el color.'))
      .mockRejectedValueOnce(new ApiError(503, 'UNAVAILABLE', 'No se pudo persistir el modo.'));

    const user = userEvent.setup();

    render(
      <ToastProvider>
        <ThemeProvider>
          <ThemeHarness />
        </ThemeProvider>
      </ToastProvider>
    );

    expect(screen.getByTestId('active-theme')).toHaveTextContent('periwinkle');
    expect(screen.getByTestId('active-mode')).toHaveTextContent('light');

    // Attempt to switch color to Rose Blush -> server rejects -> reverts cleanly to periwinkle
    await user.click(screen.getByRole('button', { name: /rose blush/i }));

    await waitFor(() => {
      expect(screen.getByTestId('theme-error')).toHaveTextContent('No se pudo persistir el color.');
    });
    expect(screen.getByTestId('active-theme')).toHaveTextContent('periwinkle');
    expect(document.documentElement.dataset.theme).toBe('periwinkle');
    expect(themeColorMeta.content).toBe('#DFE7FD');
    expect(JSON.parse(localStorage.getItem('nexxa_theme_cache') ?? '{}')).toEqual({
      color: 'periwinkle',
      mode: 'light',
    });
    expect(screen.getAllByText('No se pudo persistir el color.').length).toBe(2);
    const liveRegion = document.querySelector('[aria-live="polite"]') as HTMLElement;
    expect(liveRegion).not.toBeNull();
    expect(liveRegion.textContent?.match(/No se pudo persistir el color\./g)).toHaveLength(1);

    // Attempt to toggle dark mode -> server rejects -> reverts cleanly to light
    await user.click(screen.getByRole('button', { name: /activar modo oscuro/i }));

    await waitFor(() => {
      expect(screen.getByTestId('theme-error')).toHaveTextContent('No se pudo persistir el modo.');
    });
    expect(screen.getByTestId('active-mode')).toHaveTextContent('light');
    expect(document.documentElement.dataset.mode).toBe('light');
    expect(themeColorMeta.content).toBe('#DFE7FD');
    expect(JSON.parse(localStorage.getItem('nexxa_theme_cache') ?? '{}')).toEqual({
      color: 'periwinkle',
      mode: 'light',
    });
    expect(patchSpy).toHaveBeenCalledTimes(2);
  });
});
