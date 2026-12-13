import React from 'react';
import type { FileGlyphId } from './fileTypeCatalog';

export interface FileGlyphProps {
  glyphId: FileGlyphId;
  className?: string;
}

/**
 * Minimalist geometric SVG glyphs (24x24 viewBox, uniform 1.5px stroke, currentColor).
 * Designed to adapt cleanly to light, dark, and selected theme tokens.
 */
export const FILE_GLYPH_IDS: readonly FileGlyphId[] = [
  'text',
  'markdown',
  'word',
  'mail',
  'pdf',
  'layout',
  'spreadsheet',
  'csv',
  'presentation',
  'ebook',
  'comic',
  'image',
  'gif',
  'design',
  'vector',
  'camera_raw',
  'model_3d',
  'cad',
  'audio',
  'audio_lossless',
  'midi',
  'playlist',
  'video',
  'video_project',
  'subtitle',
  'archive',
  'package',
  'web_html',
  'web_style',
  'code_js',
  'code_json',
  'code_config',
  'code_xml',
  'code_generic',
  'code_python',
  'code_go',
  'code_rust',
  'terminal',
  'container',
  'diff',
  'schema',
  'database',
  'calendar',
  'contact',
  'map_geo',
  'font',
  'executable',
  'library',
  'disk_image',
  'backup',
  'certificate',
  'key_crypto',
  'system',
  'torrent',
  'game',
  'unknown',
] as const;

export function renderGlyphPaths(glyphId: FileGlyphId): React.ReactNode {
  switch (glyphId) {
    case 'text':
      return (
        <>
          <line x1="6" y1="7" x2="18" y2="7" />
          <line x1="6" y1="11" x2="18" y2="11" />
          <line x1="6" y1="15" x2="15" y2="15" />
          <line x1="6" y1="19" x2="12" y2="19" />
        </>
      );

    case 'markdown':
      return (
        <>
          <rect x="3.5" y="5.5" width="17" height="13" rx="2.5" fill="currentColor" fillOpacity="0.08" />
          <path d="M6.5 15V9l2.5 3 2.5-3v6" />
          <path d="M16 9v6" />
          <path d="M14 13l2 2 2-2" />
        </>
      );

    case 'word':
      return (
        <>
          <rect x="4" y="4" width="16" height="16" rx="2.5" fill="currentColor" fillOpacity="0.08" />
          <path d="M7.5 8.5l1.5 7 3-5 3 5 1.5-7" />
        </>
      );

    case 'mail':
      return (
        <>
          <rect x="3.5" y="5.5" width="17" height="13" rx="2.2" fill="currentColor" fillOpacity="0.08" />
          <path d="M4.5 7l7.5 5.5L19.5 7" />
        </>
      );

    case 'pdf':
      return (
        <>
          <path d="M12 4.5c1.6 3.8 4.4 6.7 7.5 8.2-3.7.4-7.1 1.4-10.2 3-1.8.9-3.6 2-4.8 3.3 1-3.4 2.5-7.4 4.2-10.9.9-1.9 2.2-3.6 3.3-3.6Z" fill="currentColor" fillOpacity="0.1" />
          <path d="M6.5 17.5c2.5-1.5 6.8-2.8 11.5-2.8" />
        </>
      );

    case 'layout':
      return (
        <>
          <rect x="4" y="4" width="16" height="16" rx="2.2" fill="currentColor" fillOpacity="0.08" />
          <line x1="4" y1="9" x2="20" y2="9" />
          <line x1="10" y1="9" x2="10" y2="20" />
          <line x1="13" y1="13" x2="17" y2="13" />
          <line x1="13" y1="16.5" x2="17" y2="16.5" />
        </>
      );

    case 'spreadsheet':
      return (
        <>
          <rect x="4" y="4.5" width="16" height="15" rx="2" fill="currentColor" fillOpacity="0.08" />
          <line x1="4" y1="9.5" x2="20" y2="9.5" />
          <line x1="4" y1="14.5" x2="20" y2="14.5" />
          <line x1="9.5" y1="4.5" x2="9.5" y2="19.5" />
          <line x1="15" y1="4.5" x2="15" y2="19.5" />
        </>
      );

    case 'csv':
      return (
        <>
          <line x1="5" y1="7" x2="9" y2="7" />
          <line x1="13" y1="7" x2="19" y2="7" />
          <line x1="5" y1="12" x2="10" y2="12" />
          <line x1="14" y1="12" x2="19" y2="12" />
          <line x1="5" y1="17" x2="8" y2="17" />
          <line x1="12" y1="17" x2="19" y2="17" />
          <circle cx="11" cy="7" r="0.6" fill="currentColor" />
          <circle cx="12" cy="12" r="0.6" fill="currentColor" />
          <circle cx="10" cy="17" r="0.6" fill="currentColor" />
        </>
      );

    case 'presentation':
      return (
        <>
          <rect x="3.5" y="4.5" width="17" height="11.5" rx="2" fill="currentColor" fillOpacity="0.08" />
          <path d="M8 12.5l2.5-2.5 2 2 3.5-3.5" />
          <line x1="12" y1="16" x2="12" y2="19.5" />
          <path d="M8.5 19.5h7" />
        </>
      );

    case 'ebook':
      return (
        <>
          <path d="M12 6.5c-2.2-1.4-5.2-1.7-7.5-1v12c2.3-.7 5.3-.4 7.5 1 2.2-1.4 5.2-1.7 7.5-1v-12c-2.3-.7-5.3-.4-7.5 1Z" fill="currentColor" fillOpacity="0.08" />
          <line x1="12" y1="6.5" x2="12" y2="18.5" />
        </>
      );

    case 'comic':
      return (
        <>
          <rect x="4" y="4" width="16" height="16" rx="2" fill="currentColor" fillOpacity="0.08" />
          <line x1="4" y1="11.5" x2="20" y2="11.5" />
          <line x1="12.5" y1="4" x2="11" y2="11.5" />
          <line x1="9.5" y1="11.5" x2="11" y2="20" />
        </>
      );

    case 'image':
      return (
        <>
          <rect x="3.5" y="4.5" width="17" height="15" rx="2.5" fill="currentColor" fillOpacity="0.08" />
          <circle cx="8.5" cy="9" r="1.5" />
          <path d="M4.5 17l4.5-4.5 3 3 2.5-2.5 5 4" />
        </>
      );

    case 'gif':
      return (
        <>
          <rect x="5" y="6" width="15" height="13" rx="2.2" fill="currentColor" fillOpacity="0.08" />
          <path d="M3.5 15V6.5A2.5 2.5 0 0 1 6 4h9.5" />
          <path d="M10.5 10v5l4.5-2.5-4.5-2.5Z" fill="currentColor" fillOpacity="0.2" />
        </>
      );

    case 'design':
      return (
        <>
          <path d="M12 4.5L4 9l8 4.5L20 9l-8-4.5Z" fill="currentColor" fillOpacity="0.12" />
          <path d="M4 13l8 4.5L20 13" />
          <path d="M4 16.5L12 21l8-4.5" />
        </>
      );

    case 'vector':
      return (
        <>
          <path d="M5 17.5C5 10.5 19 13.5 19 6.5" />
          <line x1="5" y1="17.5" x2="12" y2="17.5" />
          <line x1="12" y1="6.5" x2="19" y2="6.5" />
          <circle cx="5" cy="17.5" r="1.6" fill="currentColor" fillOpacity="0.18" />
          <circle cx="19" cy="6.5" r="1.6" fill="currentColor" fillOpacity="0.18" />
          <rect x="10.8" y="10.8" width="2.4" height="2.4" rx="0.5" fill="currentColor" fillOpacity="0.2" />
        </>
      );

    case 'camera_raw':
      return (
        <>
          <circle cx="12" cy="12" r="8" fill="currentColor" fillOpacity="0.08" />
          <circle cx="12" cy="12" r="3" />
          <line x1="12" y1="4" x2="14.5" y2="9.5" />
          <line x1="18.9" y1="8" x2="14.6" y2="11" />
          <line x1="18.9" y1="16" x2="13.5" y2="14.6" />
          <line x1="12" y1="20" x2="9.5" y2="14.5" />
          <line x1="5.1" y1="16" x2="9.4" y2="13" />
          <line x1="5.1" y1="8" x2="10.5" y2="9.4" />
        </>
      );

    case 'model_3d':
      return (
        <>
          <path d="M12 3.5l7.5 4.2v8.6L12 20.5l-7.5-4.2V7.7L12 3.5Z" fill="currentColor" fillOpacity="0.08" />
          <path d="M4.5 7.7L12 12l7.5-4.3" />
          <line x1="12" y1="12" x2="12" y2="20.5" />
        </>
      );

    case 'cad':
      return (
        <>
          <path d="M12 4.5l-6.5 15" />
          <path d="M12 4.5l6.5 15" />
          <circle cx="12" cy="5.5" r="1.5" fill="currentColor" fillOpacity="0.15" />
          <path d="M6.5 14.5a8 8 0 0 0 11 0" />
        </>
      );

    case 'audio':
      return (
        <>
          <path d="M9.5 17V7l9-2v10" />
          <circle cx="7" cy="17" r="2.5" fill="currentColor" fillOpacity="0.12" />
          <circle cx="16" cy="15" r="2.5" fill="currentColor" fillOpacity="0.12" />
        </>
      );

    case 'audio_lossless':
      return (
        <>
          <line x1="5" y1="10" x2="5" y2="14" />
          <line x1="8.5" y1="7" x2="8.5" y2="17" />
          <line x1="12" y1="4.5" x2="12" y2="19.5" />
          <line x1="15.5" y1="7.5" x2="15.5" y2="16.5" />
          <line x1="19" y1="10" x2="19" y2="14" />
        </>
      );

    case 'midi':
      return (
        <>
          <rect x="4" y="5" width="16" height="14" rx="2" fill="currentColor" fillOpacity="0.08" />
          <line x1="9.3" y1="5" x2="9.3" y2="19" />
          <line x1="14.7" y1="5" x2="14.7" y2="19" />
          <rect x="7.8" y="5" width="3" height="8" rx="0.5" fill="currentColor" fillOpacity="0.45" />
          <rect x="13.2" y="5" width="3" height="8" rx="0.5" fill="currentColor" fillOpacity="0.45" />
        </>
      );

    case 'playlist':
      return (
        <>
          <line x1="4.5" y1="7" x2="14.5" y2="7" />
          <line x1="4.5" y1="11.5" x2="14.5" y2="11.5" />
          <line x1="4.5" y1="16" x2="10.5" y2="16" />
          <path d="M16 17v-6.5l4-1" />
          <circle cx="14.5" cy="17" r="1.5" fill="currentColor" fillOpacity="0.15" />
        </>
      );

    case 'video':
      return (
        <>
          <rect x="3.5" y="5" width="17" height="14" rx="2.5" fill="currentColor" fillOpacity="0.08" />
          <path d="M10 9l5.5 3-5.5 3V9Z" fill="currentColor" fillOpacity="0.2" />
        </>
      );

    case 'video_project':
      return (
        <>
          <rect x="4" y="5" width="16" height="14" rx="2" fill="currentColor" fillOpacity="0.08" />
          <line x1="4" y1="10" x2="20" y2="10" />
          <line x1="8" y1="5" x2="10" y2="10" />
          <line x1="13.5" y1="5" x2="15.5" y2="10" />
          <line x1="7.5" y1="14.5" x2="16.5" y2="14.5" />
        </>
      );

    case 'subtitle':
      return (
        <>
          <rect x="3.5" y="5.5" width="17" height="13" rx="2.2" fill="currentColor" fillOpacity="0.08" />
          <line x1="6.5" y1="12" x2="11" y2="12" />
          <line x1="13.5" y1="12" x2="17.5" y2="12" />
          <line x1="6.5" y1="15.5" x2="14.5" y2="15.5" />
        </>
      );

    case 'archive':
      return (
        <>
          <rect x="4.5" y="4" width="15" height="16" rx="2.2" fill="currentColor" fillOpacity="0.08" />
          <path d="M12 4v10" strokeDasharray="2 2" />
          <rect x="9.5" y="13.5" width="5" height="3.5" rx="1" fill="currentColor" fillOpacity="0.2" />
        </>
      );

    case 'package':
      return (
        <>
          <path d="M12 3.5l7.5 4v9L12 20.5l-7.5-4v-9l7.5-4Z" fill="currentColor" fillOpacity="0.08" />
          <path d="M4.5 7.5L12 11.5l7.5-4" />
          <line x1="12" y1="11.5" x2="12" y2="20.5" />
          <path d="M8.2 5.5l7.5 4" />
        </>
      );

    case 'web_html':
      return (
        <>
          <circle cx="12" cy="12" r="8" fill="currentColor" fillOpacity="0.08" />
          <ellipse cx="12" cy="12" rx="3.5" ry="8" />
          <line x1="4.5" y1="9.5" x2="19.5" y2="9.5" />
          <line x1="4.5" y1="14.5" x2="19.5" y2="14.5" />
        </>
      );

    case 'web_style':
      return (
        <>
          <path d="M8 5c-1.5 0-2 1-2 2.5V10c0 1-1 2-2 2 1 0 2 1 2 2v2.5C6 18 6.5 19 8 19" />
          <path d="M16 5c1.5 0 2 1 2 2.5V10c0 1 1 2 2 2-1 0-2 1-2 2v2.5c0 1.5-.5 2.5-2 2.5" />
          <circle cx="12" cy="12" r="1.5" fill="currentColor" fillOpacity="0.25" />
        </>
      );

    case 'code_js':
      return (
        <>
          <rect x="4" y="4" width="16" height="16" rx="2.5" fill="currentColor" fillOpacity="0.08" />
          <path d="M9.5 9v5a1.5 1.5 0 0 1-3 0" />
          <path d="M13 14.5c.6.6 1.5.9 2.3.7.9-.2 1.4-.9 1.2-1.7-.2-.7-.9-1-1.8-1.3-.9-.3-1.5-.7-1.5-1.5 0-.9.8-1.5 1.7-1.5.7 0 1.3.3 1.7.7" />
        </>
      );

    case 'code_json':
      return (
        <>
          <path d="M8.5 5.5C7 5.5 6.5 6.4 6.5 7.7v2.1c0 1-.8 1.9-1.8 2.2 1 .3 1.8 1.2 1.8 2.2v2.1c0 1.3.5 2.2 2 2.2" />
          <path d="M15.5 5.5c1.5 0 2 .9 2 2.2v2.1c0 1 .8 1.9 1.8 2.2-1 .3-1.8 1.2-1.8 2.2v2.1c0 1.3-.5 2.2-2 2.2" />
          <circle cx="12" cy="10" r="0.8" fill="currentColor" />
          <circle cx="12" cy="14" r="0.8" fill="currentColor" />
        </>
      );

    case 'code_config':
      return (
        <>
          <line x1="5" y1="7.5" x2="19" y2="7.5" />
          <line x1="5" y1="12" x2="19" y2="12" />
          <line x1="5" y1="16.5" x2="19" y2="16.5" />
          <circle cx="9.5" cy="7.5" r="1.8" fill="var(--bg-surface, currentColor)" />
          <circle cx="15" cy="12" r="1.8" fill="var(--bg-surface, currentColor)" />
          <circle cx="10.5" cy="16.5" r="1.8" fill="var(--bg-surface, currentColor)" />
        </>
      );

    case 'code_xml':
      return (
        <>
          <path d="M8.5 8L4.5 12l4 4" />
          <path d="M15.5 8l4 4-4 4" />
          <line x1="13.5" y1="6.5" x2="10.5" y2="17.5" />
        </>
      );

    case 'code_generic':
      return (
        <>
          <rect x="3.5" y="4.5" width="17" height="15" rx="2.5" fill="currentColor" fillOpacity="0.08" />
          <path d="M9.5 9.5L7 12l2.5 2.5" />
          <path d="M14.5 9.5L17 12l-2.5 2.5" />
        </>
      );

    case 'code_python':
      return (
        <>
          <path d="M9 8.5V7a2.5 2.5 0 0 1 2.5-2.5h2A2.5 2.5 0 0 1 16 7v3a2 2 0 0 1-2 2h-4a2 2 0 0 0-2 2v3a2.5 2.5 0 0 0 2.5 2.5h2A2.5 2.5 0 0 0 15 17v-1.5" />
          <circle cx="11" cy="7" r="0.7" fill="currentColor" />
          <circle cx="13" cy="17" r="0.7" fill="currentColor" />
        </>
      );

    case 'code_go':
      return (
        <>
          <line x1="4" y1="9" x2="8.5" y2="9" />
          <line x1="3" y1="12" x2="7.5" y2="12" />
          <line x1="5" y1="15" x2="8.5" y2="15" />
          <path d="M14.5 8.5a3.5 3.5 0 1 0 0 7h1.5v-3.5h-2.5" />
          <circle cx="19" cy="12" r="2" />
        </>
      );

    case 'code_rust':
      return (
        <>
          <circle cx="12" cy="12" r="5.5" fill="currentColor" fillOpacity="0.08" />
          <circle cx="12" cy="12" r="2" />
          <line x1="12" y1="4" x2="12" y2="6.5" />
          <line x1="12" y1="17.5" x2="12" y2="20" />
          <line x1="4" y1="12" x2="6.5" y2="12" />
          <line x1="17.5" y1="12" x2="20" y2="12" />
          <line x1="6.3" y1="6.3" x2="8.1" y2="8.1" />
          <line x1="15.9" y1="15.9" x2="17.7" y2="17.7" />
          <line x1="17.7" y1="6.3" x2="15.9" y2="8.1" />
          <line x1="8.1" y1="15.9" x2="6.3" y2="17.7" />
        </>
      );

    case 'terminal':
      return (
        <>
          <rect x="3.5" y="4.5" width="17" height="15" rx="2.5" fill="currentColor" fillOpacity="0.08" />
          <path d="M7.5 9.5l3 2.5-3 2.5" />
          <line x1="12.5" y1="14.5" x2="16.5" y2="14.5" />
        </>
      );

    case 'container':
      return (
        <>
          <rect x="5" y="10" width="4.5" height="4" rx="0.6" />
          <rect x="9.5" y="10" width="4.5" height="4" rx="0.6" />
          <rect x="14" y="10" width="4.5" height="4" rx="0.6" />
          <rect x="9.5" y="6" width="4.5" height="4" rx="0.6" />
          <path d="M4 14h16c-.5 3-2.5 5-6 5H9c-3 0-4.8-1.8-5-5Z" fill="currentColor" fillOpacity="0.1" />
        </>
      );

    case 'diff':
      return (
        <>
          <rect x="4" y="4" width="16" height="16" rx="2.2" fill="currentColor" fillOpacity="0.08" />
          <line x1="12" y1="4" x2="12" y2="20" />
          <line x1="6.5" y1="12" x2="9.5" y2="12" />
          <line x1="8" y1="10.5" x2="8" y2="13.5" />
          <line x1="14.5" y1="12" x2="17.5" y2="12" />
        </>
      );

    case 'schema':
      return (
        <>
          <circle cx="12" cy="5.5" r="2" fill="currentColor" fillOpacity="0.12" />
          <circle cx="6" cy="17.5" r="2" fill="currentColor" fillOpacity="0.12" />
          <circle cx="18" cy="17.5" r="2" fill="currentColor" fillOpacity="0.12" />
          <line x1="11" y1="7.3" x2="7" y2="15.7" />
          <line x1="13" y1="7.3" x2="17" y2="15.7" />
          <line x1="8" y1="17.5" x2="16" y2="17.5" />
        </>
      );

    case 'database':
      return (
        <>
          <ellipse cx="12" cy="6.5" rx="7" ry="2.5" fill="currentColor" fillOpacity="0.12" />
          <path d="M5 6.5v11c0 1.4 3.1 2.5 7 2.5s7-1.1 7-2.5v-11" />
          <path d="M5 12c0 1.4 3.1 2.5 7 2.5s7-1.1 7-2.5" />
        </>
      );

    case 'calendar':
      return (
        <>
          <rect x="4" y="5.5" width="16" height="14.5" rx="2.2" fill="currentColor" fillOpacity="0.08" />
          <line x1="4" y1="10" x2="20" y2="10" />
          <line x1="8.5" y1="3.8" x2="8.5" y2="7" />
          <line x1="15.5" y1="3.8" x2="15.5" y2="7" />
          <circle cx="9" cy="14" r="0.8" fill="currentColor" />
          <circle cx="12" cy="14" r="0.8" fill="currentColor" />
          <circle cx="15" cy="14" r="0.8" fill="currentColor" />
        </>
      );

    case 'contact':
      return (
        <>
          <rect x="4" y="4.5" width="16" height="15" rx="2.2" fill="currentColor" fillOpacity="0.08" />
          <circle cx="12" cy="10" r="2.3" />
          <path d="M7.5 16.8a4.8 4.8 0 0 1 9 0" />
        </>
      );

    case 'map_geo':
      return (
        <>
          <path d="M12 20s6-5.2 6-10a6 6 0 1 0-12 0c0 4.8 6 10 6 10Z" fill="currentColor" fillOpacity="0.1" />
          <circle cx="12" cy="10" r="2.2" />
        </>
      );

    case 'font':
      return (
        <>
          <path d="M5 18L9.5 6h1L15 18" />
          <line x1="6.7" y1="14" x2="13.3" y2="14" />
          <path d="M19.5 18v-5.5a2 2 0 0 0-3.5-1.3" />
          <circle cx="17.5" cy="16" r="2" />
        </>
      );

    case 'executable':
      return (
        <>
          <rect x="3.5" y="4.5" width="17" height="15" rx="2.5" fill="currentColor" fillOpacity="0.08" />
          <line x1="3.5" y1="8.5" x2="20.5" y2="8.5" />
          <path d="M10.5 11.5l4.5 2.5-4.5 2.5v-5Z" fill="currentColor" fillOpacity="0.2" />
        </>
      );

    case 'library':
      return (
        <>
          <rect x="4.5" y="5" width="6.5" height="6.5" rx="1.4" fill="currentColor" fillOpacity="0.1" />
          <rect x="13" y="5" width="6.5" height="6.5" rx="1.4" />
          <rect x="4.5" y="13" width="6.5" height="6.5" rx="1.4" />
          <rect x="13" y="13" width="6.5" height="6.5" rx="1.4" fill="currentColor" fillOpacity="0.1" />
        </>
      );

    case 'disk_image':
      return (
        <>
          <circle cx="12" cy="12" r="8" fill="currentColor" fillOpacity="0.08" />
          <circle cx="12" cy="12" r="2.5" />
          <path d="M12 6.8a5.2 5.2 0 0 1 4.5 2.6" />
        </>
      );

    case 'backup':
      return (
        <>
          <path d="M5.2 9.5A7.5 7.5 0 1 1 6 16.5" />
          <path d="M4.5 5.5v4h4" />
          <path d="M12 8.5V12l2.5 1.8" />
        </>
      );

    case 'certificate':
      return (
        <>
          <path d="M12 3.8l7 2.8v5c0 4.2-2.9 7.6-7 8.6-4.1-1-7-4.4-7-8.6v-5l7-2.8Z" fill="currentColor" fillOpacity="0.1" />
          <path d="M9 12l2 2 4-4" />
        </>
      );

    case 'key_crypto':
      return (
        <>
          <circle cx="8.5" cy="12" r="3.5" fill="currentColor" fillOpacity="0.1" />
          <path d="M12 12h8" />
          <path d="M17 12v2.8" />
          <path d="M20 12v2.2" />
        </>
      );

    case 'system':
      return (
        <>
          <rect x="7" y="7" width="10" height="10" rx="2" fill="currentColor" fillOpacity="0.1" />
          <rect x="10" y="10" width="4" height="4" rx="0.6" />
          <line x1="9.5" y1="4" x2="9.5" y2="7" />
          <line x1="14.5" y1="4" x2="14.5" y2="7" />
          <line x1="9.5" y1="17" x2="9.5" y2="20" />
          <line x1="14.5" y1="17" x2="14.5" y2="20" />
          <line x1="4" y1="9.5" x2="7" y2="9.5" />
          <line x1="4" y1="14.5" x2="7" y2="14.5" />
          <line x1="17" y1="9.5" x2="20" y2="9.5" />
          <line x1="17" y1="14.5" x2="20" y2="14.5" />
        </>
      );

    case 'torrent':
      return (
        <>
          <circle cx="12" cy="12" r="8" fill="currentColor" fillOpacity="0.08" />
          <path d="M12 7.5v9" />
          <path d="M8.5 13l3.5 3.5 3.5-3.5" />
          <path d="M8.5 9.5A4.8 4.8 0 0 1 15.5 9.5" />
        </>
      );

    case 'game':
      return (
        <>
          <path d="M6.5 9h11a3.5 3.5 0 0 1 3.3 4.6l-.8 2.4a2.2 2.2 0 0 1-3.8.7L14.5 15h-5l-1.7 1.7a2.2 2.2 0 0 1-3.8-.7l-.8-2.4A3.5 3.5 0 0 1 6.5 9Z" fill="currentColor" fillOpacity="0.08" />
          <line x1="7" y1="12" x2="10" y2="12" />
          <line x1="8.5" y1="10.5" x2="8.5" y2="13.5" />
          <circle cx="15" cy="11.5" r="0.7" fill="currentColor" />
          <circle cx="17" cy="13" r="0.7" fill="currentColor" />
        </>
      );

    case 'unknown':
    default:
      return (
        <>
          <circle cx="12" cy="12" r="8.5" fill="currentColor" fillOpacity="0.08" />
          <path d="M9.5 9.5a2.6 2.6 0 0 1 5.1.8c0 1.7-2.6 2.1-2.6 3.7" />
          <circle cx="12" cy="17.2" r="0.8" fill="currentColor" stroke="none" />
        </>
      );
  }
}

export function FileGlyph({ glyphId, className = 'h-6 w-6' }: FileGlyphProps) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.5}
      strokeLinecap="round"
      strokeLinejoin="round"
      className={className}
      aria-hidden="true"
    >
      {renderGlyphPaths(glyphId)}
    </svg>
  );
}
