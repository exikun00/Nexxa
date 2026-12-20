import type { TimeFormat } from '../types/api';

export type SupportedLocale = 'es_DO' | 'es_ES' | 'en_US';
export type SupportedLanguage = 'es' | 'en';

export const SUPPORTED_LOCALES: readonly SupportedLocale[] = ['es_DO', 'es_ES', 'en_US'] as const;

export interface DateFormatPreferences {
  locale?: string;
  time_format?: TimeFormat;
  timezone_offset_min?: number;
}

export interface LocaleOption {
  code: SupportedLocale;
  label: string;
}

export interface GmtOffsetOption {
  offsetMin: number;
  label: string;
}

export const DEFAULT_DATE_PREFERENCES: Required<DateFormatPreferences> = {
  locale: 'es_DO',
  time_format: '12h',
  timezone_offset_min: -240,
};

export const LOCALE_OPTIONS: LocaleOption[] = [
  { code: 'es_DO', label: 'Español (República Dominicana)' },
  { code: 'es_ES', label: 'Español (España)' },
  { code: 'en_US', label: 'English (United States)' },
];

export function normalizeLocale(locale?: string | null): SupportedLocale {
  const cleaned = (locale ?? '').trim().replace(/-/g, '_');
  const lower = cleaned.toLowerCase();
  if (lower === 'es_es') return 'es_ES';
  if (lower === 'en_us' || lower === 'en' || lower.startsWith('en_')) return 'en_US';
  if (lower === 'es_do') return 'es_DO';
  return 'es_DO';
}

function resolveHintsLanguage(langOrLocale?: string | null): SupportedLanguage {
  const lower = (langOrLocale ?? '').trim().replace(/-/g, '_').toLowerCase();
  if (lower === 'en' || lower.startsWith('en_')) return 'en';
  return 'es';
}

const GMT_OFFSET_HINTS: Record<SupportedLanguage, Record<number, string>> = {
  es: {
    [-720]: 'Línea internacional oeste',
    [-600]: 'Hawái',
    [-540]: 'Alaska',
    [-480]: 'Pacífico',
    [-420]: 'Montaña',
    [-360]: 'México / Centroamérica',
    [-300]: 'Colombia / Perú / Este EE. UU.',
    [-240]: 'Santo Domingo / Atlántico',
    [-180]: 'Argentina / Brasilia',
    [0]: 'UTC / Londres',
    [60]: 'Madrid / París',
    [120]: 'Atenas / El Cairo',
    [180]: 'Moscú / Riad',
    [240]: 'Dubái',
    [330]: 'India',
    [480]: 'Singapur / Pekín',
    [540]: 'Tokio / Seúl',
    [600]: 'Sídney',
    [720]: 'Auckland',
    [840]: 'Kiribati',
  },
  en: {
    [-720]: 'International Date Line West',
    [-600]: 'Hawaii',
    [-540]: 'Alaska',
    [-480]: 'Pacific',
    [-420]: 'Mountain',
    [-360]: 'Mexico / Central America',
    [-300]: 'Colombia / Peru / US Eastern',
    [-240]: 'Santo Domingo / Atlantic',
    [-180]: 'Argentina / Brasilia',
    [0]: 'UTC / London',
    [60]: 'Madrid / Paris',
    [120]: 'Athens / Cairo',
    [180]: 'Moscow / Riyadh',
    [240]: 'Dubai',
    [330]: 'India',
    [480]: 'Singapore / Beijing',
    [540]: 'Tokyo / Seoul',
    [600]: 'Sydney',
    [720]: 'Auckland',
    [840]: 'Kiribati',
  },
};

export function formatGmtOffset(offsetMin: number): string {
  const clamped = Math.max(-720, Math.min(840, Math.trunc(offsetMin)));
  const sign = clamped >= 0 ? '+' : '-';
  const abs = Math.abs(clamped);
  const hours = String(Math.floor(abs / 60)).padStart(2, '0');
  const mins = String(abs % 60).padStart(2, '0');
  return `GMT${sign}${hours}:${mins}`;
}

const GMT_OFFSET_MINUTES: readonly number[] = (() => {
  const offsets: number[] = [];
  for (let h = -12; h <= 14; h += 1) {
    offsets.push(h * 60);
    if (h === -3) offsets.push(-210); // GMT-03:30
    if (h === 3) offsets.push(210); // GMT+03:30
    if (h === 4) offsets.push(270); // GMT+04:30
    if (h === 5) {
      offsets.push(330); // GMT+05:30
      offsets.push(345); // GMT+05:45
    }
    if (h === 9) offsets.push(570); // GMT+09:30
  }
  return Array.from(new Set(offsets)).sort((a, b) => a - b);
})();

export function getGmtOffsetOptions(langOrLocale?: string | null): GmtOffsetOption[] {
  const lang = resolveHintsLanguage(langOrLocale);
  const hints = GMT_OFFSET_HINTS[lang];
  return GMT_OFFSET_MINUTES.map((offsetMin) => {
    const base = formatGmtOffset(offsetMin);
    const hint = hints[offsetMin];
    return {
      offsetMin,
      label: hint ? `${base} (${hint})` : base,
    };
  });
}

export const GMT_OFFSET_OPTIONS: GmtOffsetOption[] = getGmtOffsetOptions('es');

export function toBcp47Locale(locale?: string): string {
  const raw = (locale || DEFAULT_DATE_PREFERENCES.locale).trim();
  if (!raw) return 'es-DO';
  return raw.replace(/_/g, '-');
}

function parseDateInput(value: string | Date | null | undefined): Date | null {
  if (!value) return null;
  const date = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(date.getTime())) return null;
  return date;
}

/**
 * Formats an ISO timestamp or Date using user locale, 12h/24h preference, and GMT offset in minutes.
 * Applies the GMT offset deterministically via UTC shifting so all offsets (including half-hour zones)
 * behave consistently across browsers and test runtimes.
 */
export function formatDateTime(
  value: string | Date | null | undefined,
  prefs?: DateFormatPreferences
): string {
  const date = parseDateInput(value);
  if (!date) return typeof value === 'string' ? value : '';

  const locale = toBcp47Locale(prefs?.locale);
  const timeFormat: TimeFormat = prefs?.time_format === '24h' ? '24h' : '12h';
  const offsetMin =
    typeof prefs?.timezone_offset_min === 'number' && Number.isFinite(prefs.timezone_offset_min)
      ? Math.max(-720, Math.min(840, Math.trunc(prefs.timezone_offset_min)))
      : DEFAULT_DATE_PREFERENCES.timezone_offset_min;

  const shifted = new Date(date.getTime() + offsetMin * 60_000);

  try {
    return new Intl.DateTimeFormat(locale, {
      timeZone: 'UTC',
      day: '2-digit',
      month: 'short',
      year: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
      hour12: timeFormat === '12h',
    }).format(shifted);
  } catch {
    return new Intl.DateTimeFormat('es-DO', {
      timeZone: 'UTC',
      day: '2-digit',
      month: 'short',
      year: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
      hour12: timeFormat === '12h',
    }).format(shifted);
  }
}

export function formatDateOnly(
  value: string | Date | null | undefined,
  prefs?: DateFormatPreferences
): string {
  const date = parseDateInput(value);
  if (!date) return typeof value === 'string' ? value : '';

  const locale = toBcp47Locale(prefs?.locale);
  const offsetMin =
    typeof prefs?.timezone_offset_min === 'number' && Number.isFinite(prefs.timezone_offset_min)
      ? Math.max(-720, Math.min(840, Math.trunc(prefs.timezone_offset_min)))
      : DEFAULT_DATE_PREFERENCES.timezone_offset_min;

  const shifted = new Date(date.getTime() + offsetMin * 60_000);

  try {
    return new Intl.DateTimeFormat(locale, {
      timeZone: 'UTC',
      day: '2-digit',
      month: 'short',
      year: 'numeric',
    }).format(shifted);
  } catch {
    return new Intl.DateTimeFormat('es-DO', {
      timeZone: 'UTC',
      day: '2-digit',
      month: 'short',
      year: 'numeric',
    }).format(shifted);
  }
}

export function resolveTimezoneOffsetMin(offsetMin?: number): number {
  if (typeof offsetMin === 'number' && Number.isFinite(offsetMin)) {
    return Math.max(-720, Math.min(840, Math.trunc(offsetMin)));
  }
  return DEFAULT_DATE_PREFERENCES.timezone_offset_min;
}

/**
 * Formats an ISO-8601 UTC timestamp as a `YYYY-MM-DDTHH:mm` value for `<input type="datetime-local">`
 * in the specified GMT offset (in minutes), independent of the browser's local timezone.
 */
export function isoToDateTimeInput(
  iso: string | null | undefined,
  tzOffsetMin?: number
): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const shifted = new Date(d.getTime() + resolveTimezoneOffsetMin(tzOffsetMin) * 60_000);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${shifted.getUTCFullYear()}-${pad(shifted.getUTCMonth() + 1)}-${pad(shifted.getUTCDate())}T${pad(shifted.getUTCHours())}:${pad(shifted.getUTCMinutes())}`;
}

/**
 * Parses a `YYYY-MM-DDTHH:mm[:ss]` value from `<input type="datetime-local">` interpreted in
 * the specified GMT offset (in minutes) and converts it to a UTC ISO-8601 string.
 * Returns null for malformed or impossible calendar dates.
 */
export function dateTimeInputToIso(
  input: string,
  tzOffsetMin?: number
): string | null {
  const match = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?$/.exec(input.trim());
  if (!match) return null;
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  const hour = Number(match[4]);
  const minute = Number(match[5]);
  const second = match[6] ? Number(match[6]) : 0;

  const utcMs = Date.UTC(year, month - 1, day, hour, minute, second);
  const check = new Date(utcMs);
  if (
    Number.isNaN(utcMs) ||
    check.getUTCFullYear() !== year ||
    check.getUTCMonth() !== month - 1 ||
    check.getUTCDate() !== day ||
    check.getUTCHours() !== hour ||
    check.getUTCMinutes() !== minute ||
    check.getUTCSeconds() !== second
  ) {
    return null;
  }

  return new Date(utcMs - resolveTimezoneOffsetMin(tzOffsetMin) * 60_000).toISOString();
}

export function formatStorageSize(bytes: number | null | undefined): string {
  if (bytes == null || !Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let idx = 0;
  let val = bytes;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx += 1;
  }
  const decimals = idx === 0 ? 0 : idx >= 3 ? 2 : val >= 100 ? 0 : 1;
  return `${val.toFixed(decimals)} ${units[idx]}`;
}
