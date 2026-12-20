import { describe, expect, it } from 'vitest';
import { render } from '@testing-library/react';
import { FileTypeIcon } from '../FileTypeIcon';
import { FILE_GLYPH_IDS } from '../fileGlyphs';
import {
  FILE_TYPE_CATALOG,
  extractExtension,
  getHumanFileTypeLabel,
  getNativePreviewKind,
  lookupFileType,
  type FileTypeCategory,
} from '../fileTypeCatalog';

describe('FileTypeCatalog & FileTypeIcon', () => {
  it('covers 350+ FileInfo.com extensions mapped to 45-60 minimalist glyphs with Spanish labels', () => {
    expect(FILE_TYPE_CATALOG.size).toBeGreaterThanOrEqual(350);
    expect(FILE_GLYPH_IDS.length).toBeGreaterThanOrEqual(45);
    expect(FILE_GLYPH_IDS.length).toBeLessThanOrEqual(60);

    const glyphSet = new Set(FILE_GLYPH_IDS);
    const spanishLeakRe = /\b(archivo|documento|hoja|presentaci[oó]n|imagen|c[oó]digo|fuente|paquete|subt[ií]tulos|copia|certificado|clave|configuraci[oó]n|malla|escena|proyecto|dibujo|dise[nñ]o|modelo|plantilla|comprimido|desconocido|binario|binaria)\b/i;
    for (const entry of FILE_TYPE_CATALOG.values()) {
      expect(glyphSet.has(entry.glyphId)).toBe(true);
      expect(entry.labelEs.trim().length).toBeGreaterThan(0);
      expect(entry.labelEn.trim().length).toBeGreaterThan(0);
      expect(entry.labelEn, `Spanish word leaked in labelEn for .${entry.ext}: ${entry.labelEn}`).not.toMatch(spanishLeakRe);
    }
  });

  it('renders clean SVGs across all FileInfo.com categories with extension badges in large size', () => {
    const samples: Array<{ file: string; category: FileTypeCategory; badge: string }> = [
      { file: 'notas.txt', category: 'text', badge: 'TXT' },
      { file: 'guia.md', category: 'text', badge: 'MD' },
      { file: 'contrato.docx', category: 'text', badge: 'DOCX' },
      { file: 'factura.pdf', category: 'page_layout', badge: 'PDF' },
      { file: 'finanzas.xlsx', category: 'spreadsheet', badge: 'XLSX' },
      { file: 'datos.csv', category: 'spreadsheet', badge: 'CSV' },
      { file: 'charla.pptx', category: 'presentation', badge: 'PPTX' },
      { file: 'novela.epub', category: 'ebook', badge: 'EPUB' },
      { file: 'foto.png', category: 'raster_image', badge: 'PNG' },
      { file: 'arte.psd', category: 'raster_image', badge: 'PSD' },
      { file: 'logo.svg', category: 'vector_image', badge: 'SVG' },
      { file: 'camara.cr2', category: 'camera_raw', badge: 'CR2' },
      { file: 'escena.blend', category: 'cad_3d', badge: 'BLEND' },
      { file: 'plano.dwg', category: 'cad_3d', badge: 'DWG' },
      { file: 'cancion.mp3', category: 'audio', badge: 'MP3' },
      { file: 'master.flac', category: 'audio', badge: 'FLAC' },
      { file: 'clip.mp4', category: 'video', badge: 'MP4' },
      { file: 'subs.srt', category: 'video', badge: 'SRT' },
      { file: 'respaldo.zip', category: 'archive', badge: 'ZIP' },
      { file: 'paquete.tar', category: 'archive', badge: 'TAR' },
      { file: 'app.tsx', category: 'code', badge: 'TSX' },
      { file: 'script.py', category: 'code', badge: 'PY' },
      { file: 'main.go', category: 'code', badge: 'GO' },
      { file: 'lib.rs', category: 'code', badge: 'RS' },
      { file: 'schema.sql', category: 'database', badge: 'SQL' },
      { file: 'nexxa.sqlite3', category: 'database', badge: 'SQLIT' },
      { file: 'inter.woff2', category: 'font', badge: 'WOFF2' },
      { file: 'setup.exe', category: 'executable', badge: 'EXE' },
      { file: 'ubuntu.iso', category: 'disk_image', badge: 'ISO' },
      { file: 'config.bak', category: 'backup', badge: 'BAK' },
      { file: '.env', category: 'system', badge: 'ENV' },
      { file: 'cert.pem', category: 'security', badge: 'PEM' },
      { file: 'distro.torrent', category: 'misc', badge: 'TORRE' },
      { file: 'zelda.gba', category: 'misc', badge: 'GBA' },
    ];

    for (const sample of samples) {
      const { container, unmount } = render(<FileTypeIcon filename={sample.file} size="lg" />);
      const wrapper = container.querySelector('[data-testid="file-type-icon"]');
      expect(wrapper).not.toBeNull();
      expect(wrapper?.getAttribute('data-file-category')).toBe(sample.category);
      expect(wrapper?.getAttribute('data-unknown')).toBe('false');
      expect(wrapper?.querySelector('svg')).not.toBeNull();
      const badge = container.querySelector('[data-testid="file-type-badge"]');
      expect(badge?.textContent).toBe(sample.badge);
      unmount();
    }
  });

  it('renders dedicated ? SVG icon for unknown extensions and extensionless files', () => {
    for (const filename of ['desconocido.xyz123', 'archivo_raro', 'README', 'sin_extension']) {
      const { container, unmount } = render(<FileTypeIcon filename={filename} size="lg" />);
      const wrapper = container.querySelector('[data-testid="file-type-icon"]');
      expect(wrapper).not.toBeNull();
      expect(wrapper?.getAttribute('data-glyph-id')).toBe('unknown');
      expect(wrapper?.getAttribute('data-unknown')).toBe('true');
      expect(wrapper?.querySelector('svg')).not.toBeNull();
      const badge = container.querySelector('[data-testid="file-type-badge"]');
      expect(badge?.textContent).toBe('?');
      unmount();
    }

    expect(extractExtension('archivo_raro')).toBe('');
    expect(extractExtension('README')).toBe('');
    expect(extractExtension('desconocido.xyz123')).toBe('xyz123');
    expect(lookupFileType('desconocido.xyz123').isUnknown).toBe(true);
    expect(getHumanFileTypeLabel('archivo.pdf')).toBe('Documento PDF');
    expect(getHumanFileTypeLabel('archivo_raro')).toBe('Archivo desconocido');
    expect(getHumanFileTypeLabel('archivo.pdf', null, false, 'en')).toBe('PDF document');
    expect(getHumanFileTypeLabel('foto.png', null, false, 'en')).toBe('PNG image');
    expect(getHumanFileTypeLabel('archivo_raro', null, false, 'en')).toBe('Unknown file');
    expect(getHumanFileTypeLabel('archivo_raro', null, true, 'en')).toBe('Text document');
    expect(getHumanFileTypeLabel('desconocido.xyz123', null, false, 'en')).toBe('.XYZ123 file');
  });

  it('uses --accent-on-surface token when selected so dark-mode selected file icons stay visible', () => {
    const { container } = render(<FileTypeIcon filename="foto.png" size="lg" selected />);
    const wrapper = container.querySelector<HTMLElement>('[data-testid="file-type-icon"]');
    expect(wrapper?.style.color).toBe('var(--accent-on-surface)');
  });

  it('omits extension badge in compact sm size by default', () => {
    const { container } = render(<FileTypeIcon filename="notas.txt" size="sm" />);
    expect(container.querySelector('[data-testid="file-type-badge"]')).toBeNull();
    expect(container.querySelector('svg')).not.toBeNull();
  });

  it('disambiguates .ts video/mp2t from TypeScript using MIME type', () => {
    const videoTs = lookupFileType('stream.ts', 'video/mp2t');
    expect(videoTs.entry.category).toBe('video');
    expect(getNativePreviewKind('stream.ts', 'video/mp2t')).toBeNull();

    const codeTs = lookupFileType('index.ts', 'text/typescript');
    expect(codeTs.entry.category).toBe('code');
    expect(getNativePreviewKind('index.ts', 'text/typescript')).toBe('text');
  });

  it('classifies native browser preview kinds accurately vs non-native formats', () => {
    // Native image
    for (const ext of ['jpg', 'jpeg', 'png', 'gif', 'webp', 'avif', 'bmp', 'ico']) {
      expect(getNativePreviewKind(`photo.${ext}`)).toBe('image');
      expect(getNativePreviewKind(ext)).toBe('image');
    }

    // Isolated SVG
    expect(getNativePreviewKind('logo.svg')).toBe('svg');
    expect(getNativePreviewKind('svg')).toBe('svg');

    // Native video (strictly aligned with backend previewableMIMEs: mp4, webm, ogv; mov/m4v excluded)
    for (const ext of ['mp4', 'webm', 'ogv']) {
      expect(getNativePreviewKind(`movie.${ext}`)).toBe('video');
    }

    // Native audio (aligned with backend previewableMIMEs including opus & aac)
    for (const ext of ['mp3', 'wav', 'ogg', 'oga', 'm4a', 'aac', 'flac', 'opus']) {
      expect(getNativePreviewKind(`track.${ext}`)).toBe('audio');
    }
    expect(getNativePreviewKind('photo.bmp', 'image/bmp')).toBe('image');
    expect(getNativePreviewKind('favicon.ico', 'image/x-icon')).toBe('image');
    expect(getNativePreviewKind('voice.opus', 'audio/opus')).toBe('audio');
    expect(getNativePreviewKind('clip.ogv', 'video/ogg')).toBe('video');

    // Native PDF, font, zip, text
    expect(getNativePreviewKind('report.pdf')).toBe('pdf');
    expect(getNativePreviewKind('archive.zip')).toBe('zip');
    for (const ext of ['woff', 'woff2', 'ttf', 'otf']) {
      expect(getNativePreviewKind(`font.${ext}`)).toBe('font');
    }
    for (const ext of ['txt', 'md', 'json', 'csv', 'ts', 'go', 'py', 'yaml']) {
      expect(getNativePreviewKind(`file.${ext}`)).toBe('text');
    }
    expect(getNativePreviewKind('archivo_raro', 'application/octet-stream', true)).toBe('text');
    expect(getNativePreviewKind('archivo_raro', 'text/plain; charset=utf-8')).toBe('text');

    // Non-native formats -> null (including mov & m4v which backend rejects with 415)
    for (const file of [
      'doc.docx',
      'design.psd',
      'installer.exe',
      'movie.mov',
      'movie.m4v',
      'movie.mkv',
      'movie.avi',
      'bundle.rar',
      'archive.7z',
      'photo.heic',
      'photo.tiff',
      'model.blend',
      'disk.dmg',
      'unknown.xyz123',
      'archivo_raro',
    ]) {
      expect(getNativePreviewKind(file)).toBeNull();
    }
    expect(getNativePreviewKind('clip.mov', 'video/quicktime')).toBeNull();
    expect(getNativePreviewKind('clip.m4v', 'video/x-m4v')).toBeNull();
    expect(getNativePreviewKind('noext', 'video/quicktime')).toBeNull();
    expect(getNativePreviewKind('noext', 'video/x-m4v')).toBeNull();
  });
});
