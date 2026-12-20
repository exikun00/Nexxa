import React, { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import { useAuth, usePreferences } from '../hooks/useAuth';
import {
  DEFAULT_DATE_PREFERENCES,
  normalizeLocale,
  toBcp47Locale,
  type SupportedLocale,
} from '../utils/formatDate';
import type { UserProfile } from '../types/api';
import { es } from './locales/es';
import { en } from './locales/en';

export type LanguageCode = 'es' | 'en';
export type TranslationKey = keyof typeof es;
export type TranslationParams = Record<string, string | number>;

export const LOCALE_STORAGE_KEY = 'nexxa_locale_cache';
export const LOCALE_CHANGED_EVENT = 'nexxa:locale-changed';

const DICTIONARIES: Record<LanguageCode, Record<TranslationKey, string>> = {
  es,
  en,
};

/**
 * Maps a supported locale (es_DO, es_ES, en_US) or BCP-47 tag to the active UI language dictionary.
 * Both es_DO and es_ES share the Spanish dictionary ('es'); en_US uses English ('en').
 */
export function resolveLanguage(locale?: string | null): LanguageCode {
  const normalized = normalizeLocale(locale);
  return normalized === 'en_US' ? 'en' : 'es';
}

/**
 * Translates a key for the given locale with optional `{placeholder}` interpolation.
 */
export function translate(
  locale: string | undefined | null,
  key: TranslationKey,
  params?: TranslationParams
): string {
  const lang = resolveLanguage(locale);
  const template = DICTIONARIES[lang][key] ?? DICTIONARIES.es[key] ?? key;
  if (!params) return template;

  return template.replace(/\{(\w+)\}/g, (match, name: string) => {
    const value = params[name];
    return value === undefined ? match : String(value);
  });
}

export function getCachedLocale(): SupportedLocale {
  try {
    if (typeof localStorage !== 'undefined') {
      const stored = localStorage.getItem(LOCALE_STORAGE_KEY);
      if (stored) {
        return normalizeLocale(stored);
      }
    }
  } catch {
    // Ignore storage read errors
  }
  return normalizeLocale(DEFAULT_DATE_PREFERENCES.locale);
}

function writeCachedLocale(locale: SupportedLocale): void {
  try {
    if (typeof localStorage !== 'undefined') {
      localStorage.setItem(LOCALE_STORAGE_KEY, locale);
    }
  } catch {
    // Ignore storage write errors
  }
}

function applyDocumentLocale(locale: SupportedLocale): void {
  if (typeof document !== 'undefined') {
    if (document.documentElement) {
      document.documentElement.lang = toBcp47Locale(locale);
    }
    document.title = translate(locale, 'app.documentTitle');
  }
}

function dispatchLocaleChanged(locale: SupportedLocale): void {
  if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
    window.dispatchEvent(new CustomEvent<SupportedLocale>(LOCALE_CHANGED_EVENT, { detail: locale }));
  }
}

function useSafeAuthUser(): UserProfile | null {
  try {
    return useAuth().user;
  } catch {
    return null;
  }
}

export interface I18nContextValue {
  locale: SupportedLocale;
  language: LanguageCode;
  bcp47: string;
  t: (key: TranslationKey, params?: TranslationParams) => string;
  setLocale: (nextLocale: string) => void;
}

const I18nContext = createContext<I18nContextValue | null>(null);

export interface I18nProviderProps {
  children: React.ReactNode;
  initialLocale?: string;
}

export function I18nProvider({ children, initialLocale }: I18nProviderProps) {
  const prefs = usePreferences();
  const authUser = useSafeAuthUser();

  const [unauthenticatedLocale, setUnauthenticatedLocale] = useState<SupportedLocale>(() =>
    initialLocale ? normalizeLocale(initialLocale) : getCachedLocale()
  );

  const activeLocale: SupportedLocale = authUser
    ? normalizeLocale(prefs.locale)
    : unauthenticatedLocale;

  useEffect(() => {
    applyDocumentLocale(activeLocale);
    writeCachedLocale(activeLocale);
    dispatchLocaleChanged(activeLocale);
    if (authUser) {
      setUnauthenticatedLocale(activeLocale);
    }
  }, [activeLocale, authUser]);

  const setLocale = useCallback((nextLocale: string) => {
    const normalized = normalizeLocale(nextLocale);
    setUnauthenticatedLocale(normalized);
    writeCachedLocale(normalized);
    applyDocumentLocale(normalized);
    dispatchLocaleChanged(normalized);
  }, []);

  const value = useMemo<I18nContextValue>(() => {
    const language = resolveLanguage(activeLocale);
    const bcp47 = toBcp47Locale(activeLocale);
    return {
      locale: activeLocale,
      language,
      bcp47,
      t: (key, params) => translate(activeLocale, key, params),
      setLocale,
    };
  }, [activeLocale, setLocale]);

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useOptionalI18n(): I18nContextValue | null {
  return useContext(I18nContext);
}

/**
 * Returns active locale, language ('es' | 'en'), BCP-47 tag, and `t(key, params?)`.
 * Works safely with a fallback (authenticated preference, cached locale, or default `es_DO`)
 * even if rendered outside `I18nProvider` (e.g. in isolated component unit tests).
 */
export function useI18n(): I18nContextValue {
  const ctx = useContext(I18nContext);
  const prefs = usePreferences();
  const authUser = useSafeAuthUser();

  const fallbackLocale: SupportedLocale = authUser
    ? normalizeLocale(prefs.locale)
    : getCachedLocale();

  const fallbackValue = useMemo<I18nContextValue>(() => {
    const language = resolveLanguage(fallbackLocale);
    const bcp47 = toBcp47Locale(fallbackLocale);
    return {
      locale: fallbackLocale,
      language,
      bcp47,
      t: (key, params) => translate(fallbackLocale, key, params),
      setLocale: (nextLocale: string) => {
        const normalized = normalizeLocale(nextLocale);
        writeCachedLocale(normalized);
        applyDocumentLocale(normalized);
        dispatchLocaleChanged(normalized);
      },
    };
  }, [fallbackLocale]);

  return ctx ?? fallbackValue;
}
