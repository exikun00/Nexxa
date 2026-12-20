import React, { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import { apiClient, ApiError } from '../api/apiClient';
import { useOptionalToast } from '../components/ui/Toast';
import { getCachedLocale, translate } from '../i18n';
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

const notifiedThemeErrors = new WeakSet<object>();
let lastNotifiedNonObjectError: unknown = undefined;

export function wasThemeErrorNotified(err: unknown): boolean {
  if (err !== null && typeof err === 'object') {
    return notifiedThemeErrors.has(err);
  }
  return err !== undefined && err === lastNotifiedNonObjectError;
}

function markThemeErrorNotified(err: unknown): void {
  if (err !== null && typeof err === 'object') {
    notifiedThemeErrors.add(err);
  } else {
    lastNotifiedNonObjectError = err;
  }
}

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
  const optionalToast = useOptionalToast();
  const [themeColor, setThemeColorState] = useState<ThemeColor>(initial.color);
  const [themeMode, setThemeModeState] = useState<ThemeMode>(initial.mode);
  const themeColorRef = useRef<ThemeColor>(initial.color);
  const themeModeRef = useRef<ThemeMode>(initial.mode);
  const persistedColorRef = useRef<ThemeColor>(initial.color);
  const persistedModeRef = useRef<ThemeMode>(initial.mode);
  const colorRequestIdRef = useRef(0);
  const modeRequestIdRef = useRef(0);

  useEffect(() => {
    themeColorRef.current = themeColor;
    themeModeRef.current = themeMode;
    applyToDOM(themeColor, themeMode);
  }, [themeColor, themeMode]);

  const syncFromProfile = useCallback((color: ThemeColor, mode: ThemeMode) => {
    colorRequestIdRef.current += 1;
    modeRequestIdRef.current += 1;
    themeColorRef.current = color;
    themeModeRef.current = mode;
    persistedColorRef.current = color;
    persistedModeRef.current = mode;
    setThemeColorState(color);
    setThemeModeState(mode);
    applyToDOM(color, mode);
  }, []);

  const persistPreference = useCallback(async (payload: { theme_color?: ThemeColor; theme_mode?: ThemeMode }) => {
    if (!apiClient.getAccessToken()) return;
    await apiClient.patch('/account/preferences', payload);
  }, []);

  const setThemeColor = useCallback(
    async (color: ThemeColor, persist = true) => {
      const prevColor = persistedColorRef.current;
      const reqId = ++colorRequestIdRef.current;
      themeColorRef.current = color;
      setThemeColorState(color);
      applyToDOM(color, themeModeRef.current);

      if (!persist) {
        persistedColorRef.current = color;
        return;
      }

      try {
        await persistPreference({ theme_color: color });
        if (reqId === colorRequestIdRef.current) {
          persistedColorRef.current = color;
        }
      } catch (err) {
        if (reqId === colorRequestIdRef.current) {
          themeColorRef.current = prevColor;
          setThemeColorState(prevColor);
          applyToDOM(prevColor, themeModeRef.current);
        }
        const message =
          err instanceof ApiError ? err.message : translate(getCachedLocale(), 'settings.themeSaveError');
        if (optionalToast) {
          optionalToast.notify(message, 'danger');
          markThemeErrorNotified(err);
        }
        throw err;
      }
    },
    [persistPreference, optionalToast]
  );

  const setThemeMode = useCallback(
    async (mode: ThemeMode, persist = true) => {
      const prevMode = persistedModeRef.current;
      const reqId = ++modeRequestIdRef.current;
      themeModeRef.current = mode;
      setThemeModeState(mode);
      applyToDOM(themeColorRef.current, mode);

      if (!persist) {
        persistedModeRef.current = mode;
        return;
      }

      try {
        await persistPreference({ theme_mode: mode });
        if (reqId === modeRequestIdRef.current) {
          persistedModeRef.current = mode;
        }
      } catch (err) {
        if (reqId === modeRequestIdRef.current) {
          themeModeRef.current = prevMode;
          setThemeModeState(prevMode);
          applyToDOM(themeColorRef.current, prevMode);
        }
        const message =
          err instanceof ApiError ? err.message : translate(getCachedLocale(), 'settings.themeSaveError');
        if (optionalToast) {
          optionalToast.notify(message, 'danger');
          markThemeErrorNotified(err);
        }
        throw err;
      }
    },
    [persistPreference, optionalToast]
  );

  const toggleMode = useCallback(
    async (persist = true) => {
      const next: ThemeMode = themeModeRef.current === 'light' ? 'dark' : 'light';
      await setThemeMode(next, persist);
    },
    [setThemeMode]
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
