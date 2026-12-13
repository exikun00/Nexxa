import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ThemeProvider, useTheme } from '../useTheme';
import { apiClient } from '../../api/apiClient';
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
  return (
    <div>
      <span data-testid="active-theme">{themeColor}</span>
      <span data-testid="active-mode">{themeMode}</span>
      {THEME_OPTIONS.map((opt) => (
        <button key={opt.id} type="button" onClick={() => void setThemeColor(opt.id)}>
          {opt.label}
        </button>
      ))}
      <button type="button" onClick={() => void toggleMode()}>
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
});
