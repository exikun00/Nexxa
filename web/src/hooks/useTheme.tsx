import React, { createContext, useCallback, useContext, useEffect, useState } from 'react';
import { apiClient } from '../api/apiClient';
import { THEME_OPTIONS, type ThemeColor, type ThemeMode } from '../types/api';

const THEME_CACHE_KEY = 'nexxa_theme_cache';

const DARK_SIDEBAR_HEX: Record<ThemeColor, string> = {
  rose: '#161418',
  sakura: '#16141A',
  mint: '#141918',
  sky: '#14191D',
  periwinkle: '#151821',
};

interface ThemeContextValue {
  themeColor: ThemeColor;
  themeMode: ThemeMode;
  setThemeColor: (color: ThemeColor, persist?: boolean) => Promise<void>;
  setThemeMode: (mode: ThemeMode, persist?: boolean) => Promise<void>;
  toggleMode: (persist?: boolean) => Promise<void>;
  syncFromProfile: (color: ThemeColor, mode: ThemeMode) => void;
}

const ThemeContext = createContext<ThemeContextValue | null>(null);

function readCachedTheme(): { color: ThemeColor; mode: ThemeMode } {
  try {
    const raw = localStorage.getItem(THEME_CACHE_KEY);
    if (raw) {
      const parsed = JSON.parse(raw) as { color?: string; mode?: string };
      const validColor = THEME_OPTIONS.some((t) => t.id === parsed.color)
        ? (parsed.color as ThemeColor)
        : 'periwinkle';
      const validMode: ThemeMode = parsed.mode === 'dark' ? 'dark' : 'light';
      return { color: validColor, mode: validMode };
    }
  } catch {
    // Ignore storage read errors
  }
  return { color: 'periwinkle', mode: 'light' };
}

function applyToDOM(color: ThemeColor, mode: ThemeMode): void {
  document.documentElement.dataset.theme = color;
  document.documentElement.dataset.mode = mode;

  const meta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
  const option = THEME_OPTIONS.find((t) => t.id === color);
  if (meta && option) {
    meta.content = mode === 'dark' ? DARK_SIDEBAR_HEX[color] : option.hex;
  }

  try {
    localStorage.setItem(THEME_CACHE_KEY, JSON.stringify({ color, mode }));
  } catch {
    // Ignore storage write errors
  }
}

export function ThemeProvider({ children }: { children: React.ReactNode }) {
  const initial = readCachedTheme();
  const [themeColor, setThemeColorState] = useState<ThemeColor>(initial.color);
  const [themeMode, setThemeModeState] = useState<ThemeMode>(initial.mode);

  useEffect(() => {
    applyToDOM(themeColor, themeMode);
  }, [themeColor, themeMode]);

  const syncFromProfile = useCallback((color: ThemeColor, mode: ThemeMode) => {
    setThemeColorState(color);
    setThemeModeState(mode);
    applyToDOM(color, mode);
  }, []);

  const persistPreference = useCallback(async (payload: { theme_color?: ThemeColor; theme_mode?: ThemeMode }) => {
    if (!apiClient.getAccessToken()) return;
    try {
      await apiClient.patch('/account/preferences', payload);
    } catch {
      // Non-fatal: UI keeps immediate local preference
    }
  }, []);

  const setThemeColor = useCallback(
    async (color: ThemeColor, persist = true) => {
      setThemeColorState(color);
      applyToDOM(color, themeMode);
      if (persist) {
        await persistPreference({ theme_color: color });
      }
    },
    [themeMode, persistPreference]
  );

  const setThemeMode = useCallback(
    async (mode: ThemeMode, persist = true) => {
      setThemeModeState(mode);
      applyToDOM(themeColor, mode);
      if (persist) {
        await persistPreference({ theme_mode: mode });
      }
    },
    [themeColor, persistPreference]
  );

  const toggleMode = useCallback(
    async (persist = true) => {
      const next: ThemeMode = themeMode === 'light' ? 'dark' : 'light';
      await setThemeMode(next, persist);
    },
    [themeMode, setThemeMode]
  );

  return (
    <ThemeContext.Provider
      value={{
        themeColor,
        themeMode,
        setThemeColor,
        setThemeMode,
        toggleMode,
        syncFromProfile,
      }}
    >
      {children}
    </ThemeContext.Provider>
  );
}

export function useTheme(): ThemeContextValue {
  const ctx = useContext(ThemeContext);
  if (!ctx) {
    throw new Error('useTheme must be used within a ThemeProvider');
  }
  return ctx;
}
