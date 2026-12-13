import { describe, expect, it } from 'vitest';
import {
  formatDateOnly,
  formatDateTime,
  formatGmtOffset,
  formatStorageSize,
  getGmtOffsetOptions,
  GMT_OFFSET_OPTIONS,
  LOCALE_OPTIONS,
  normalizeLocale,
  SUPPORTED_LOCALES,
  toBcp47Locale,
} from '../formatDate';

describe('formatDate utilities', () => {
  it('restricts LOCALE_OPTIONS to es_DO, es_ES, and en_US without displaying locale codes', () => {
    expect(SUPPORTED_LOCALES).toEqual(['es_DO', 'es_ES', 'en_US']);
    expect(LOCALE_OPTIONS).toEqual([
      { code: 'es_DO', label: 'Español (República Dominicana)' },
      { code: 'es_ES', label: 'Español (España)' },
      { code: 'en_US', label: 'English (United States)' },
    ]);

    for (const option of LOCALE_OPTIONS) {
      expect(option.label).not.toMatch(/es_DO|es_ES|en_US/);
    }
  });

  it('normalizes supported and unsupported locales safely', () => {
    expect(normalizeLocale('es_DO')).toBe('es_DO');
    expect(normalizeLocale('es-DO')).toBe('es_DO');
    expect(normalizeLocale('es_ES')).toBe('es_ES');
    expect(normalizeLocale('es-ES')).toBe('es_ES');
    expect(normalizeLocale('en_US')).toBe('en_US');
    expect(normalizeLocale('en-US')).toBe('en_US');
    expect(normalizeLocale('en')).toBe('en_US');
    expect(normalizeLocale('fr_FR')).toBe('es_DO');
    expect(normalizeLocale('')).toBe('es_DO');
    expect(normalizeLocale(undefined)).toBe('es_DO');
  });

  it('converts underscore locale codes to BCP-47 tags with es-DO default', () => {
    expect(toBcp47Locale('es_DO')).toBe('es-DO');
    expect(toBcp47Locale('es_ES')).toBe('es-ES');
    expect(toBcp47Locale('en_US')).toBe('en-US');
    expect(toBcp47Locale('')).toBe('es-DO');
  });

  it('returns localized GMT offset hints for Spanish and English', () => {
    const esOpts = getGmtOffsetOptions('es');
    const enOpts = getGmtOffsetOptions('en_US');

    const esAtlantic = esOpts.find((o) => o.offsetMin === -240);
    const enAtlantic = enOpts.find((o) => o.offsetMin === -240);
    const esUtc = esOpts.find((o) => o.offsetMin === 0);
    const enUtc = enOpts.find((o) => o.offsetMin === 0);

    expect(esAtlantic?.label).toBe('GMT-04:00 (Santo Domingo / Atlántico)');
    expect(enAtlantic?.label).toBe('GMT-04:00 (Santo Domingo / Atlantic)');
    expect(esUtc?.label).toBe('GMT+00:00 (UTC / Londres)');
    expect(enUtc?.label).toBe('GMT+00:00 (UTC / London)');
    expect(GMT_OFFSET_OPTIONS.find((o) => o.offsetMin === -240)?.label).toBe(esAtlantic?.label);
  });

  it('formats 12h vs 24h hours accurately for es_DO', () => {
    // 2026-12-08T19:30:00Z -> at GMT-04:00 (Santo Domingo) = 15:30 (3:30 PM)
    const iso = '2026-12-08T19:30:00.000Z';

    const formatted24 = formatDateTime(iso, {
      locale: 'es_DO',
      time_format: '24h',
      timezone_offset_min: -240,
    });
    expect(formatted24).toContain('15:30');
    expect(formatted24).toContain('2026');

    const formatted12 = formatDateTime(iso, {
      locale: 'es_DO',
      time_format: '12h',
      timezone_offset_min: -240,
    });
    expect(formatted12).toMatch(/0?3:30/);
    expect(formatted12).not.toContain('15:30');
  });

  it('applies negative, positive, and half-hour GMT offsets including day rollovers', () => {
    // 2026-12-08T22:00:00Z
    const iso = '2026-12-08T22:00:00.000Z';

    // GMT-04:00 -> Dec 8, 18:00
    const neg = formatDateTime(iso, { locale: 'en_US', time_format: '24h', timezone_offset_min: -240 });
    expect(neg).toContain('08');
    expect(neg).toContain('18:00');

    // GMT+05:30 -> Dec 9, 03:30
    const halfPos = formatDateTime(iso, { locale: 'en_US', time_format: '24h', timezone_offset_min: 330 });
    expect(halfPos).toContain('09');
    expect(halfPos).toContain('03:30');

    // Date-only respects timezone rollover too
    expect(formatDateOnly(iso, { locale: 'en_US', timezone_offset_min: -240 })).toContain('08');
    expect(formatDateOnly(iso, { locale: 'en_US', timezone_offset_min: 330 })).toContain('09');
  });

  it('formats GMT offset labels and storage sizes cleanly', () => {
    expect(formatGmtOffset(-240)).toBe('GMT-04:00');
    expect(formatGmtOffset(0)).toBe('GMT+00:00');
    expect(formatGmtOffset(330)).toBe('GMT+05:30');
    expect(formatStorageSize(0)).toBe('0 B');
    expect(formatStorageSize(1024 * 1024 * 512)).toBe('512 MB');
    expect(formatStorageSize(1024 * 1024 * 1024 * 15)).toBe('15.00 GB');
  });
});
