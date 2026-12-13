import { lookupFileType } from './fileTypeCatalog';
import { renderGlyphPaths } from './fileGlyphs';

export type FileTypeIconSize = 'sm' | 'md' | 'lg' | 'xl';

export interface FileTypeIconProps {
  filename: string;
  mimeType?: string | null;
  size?: FileTypeIconSize;
  selected?: boolean;
  showBadge?: boolean;
  className?: string;
}

const SIZE_PRESETS: Record<
  FileTypeIconSize,
  {
    compact: boolean;
    wrapperClass: string;
    svgClass: string;
    badgeClass: string;
  }
> = {
  sm: {
    compact: true,
    wrapperClass: 'inline-flex items-center justify-center shrink-0',
    svgClass: 'h-5 w-5',
    badgeClass: '',
  },
  md: {
    compact: true,
    wrapperClass: 'inline-flex items-center justify-center shrink-0',
    svgClass: 'h-6 w-6',
    badgeClass: '',
  },
  lg: {
    compact: false,
    wrapperClass: 'inline-flex flex-col items-center justify-center shrink-0 select-none',
    svgClass: 'h-12 w-12',
    badgeClass: 'mt-1 px-1.5 py-0.5 text-[10px] font-semibold tracking-wider leading-none uppercase',
  },
  xl: {
    compact: false,
    wrapperClass: 'inline-flex flex-col items-center justify-center shrink-0 select-none',
    svgClass: 'h-14 w-14',
    badgeClass: 'mt-1.5 px-2 py-0.5 text-[11px] font-semibold tracking-wider leading-none uppercase',
  },
};

/**
 * 2-tier minimalist SVG file-type icon component.
 * - Inherits theme tokens (`--accent-on-surface` when selected, `--accent-solid` or `--text-secondary` at rest)
 *   so icons stay legible in Light, Dark, and Selected states across all 5 palettes.
 * - Renders a dedicated minimalist `?` SVG glyph for unknown or missing extensions.
 */
export function FileTypeIcon({
  filename,
  mimeType,
  size = 'sm',
  selected = false,
  showBadge,
  className = '',
}: FileTypeIconProps) {
  const { entry, ext, isUnknown, badgeText } = lookupFileType(filename, mimeType);
  const preset = SIZE_PRESETS[size];
  const shouldRenderBadge = showBadge ?? !preset.compact;

  const iconColor = selected
    ? 'var(--accent-on-surface)'
    : isUnknown
      ? 'var(--text-secondary)'
      : 'var(--accent-solid)';

  const sheetBorderColor = selected ? 'var(--accent-border)' : 'var(--border-subtle)';
  const sheetFillColor = selected ? 'var(--accent-surface-strong)' : 'var(--bg-surface)';

  if (preset.compact && !shouldRenderBadge) {
    return (
      <span
        data-testid="file-type-icon"
        data-glyph-id={entry.glyphId}
        data-file-ext={ext}
        data-file-category={entry.category}
        data-unknown={isUnknown ? 'true' : 'false'}
        style={{ color: iconColor }}
        className={`${preset.wrapperClass} ${className}`}
        aria-hidden="true"
      >
        <svg
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth={1.5}
          strokeLinecap="round"
          strokeLinejoin="round"
          className={preset.svgClass}
          aria-hidden="true"
        >
          {renderGlyphPaths(entry.glyphId)}
        </svg>
      </span>
    );
  }

  return (
    <span
      data-testid="file-type-icon"
      data-glyph-id={entry.glyphId}
      data-file-ext={ext}
      data-file-category={entry.category}
      data-unknown={isUnknown ? 'true' : 'false'}
      style={{ color: iconColor }}
      className={`${preset.wrapperClass} ${className}`}
      aria-hidden="true"
    >
      <svg
        viewBox="0 0 40 44"
        fill="none"
        className={preset.svgClass}
        aria-hidden="true"
      >
        {/* Minimalist folded document silhouette */}
        <path
          d="M8 3h16.5L33 11.5V37a4 4 0 0 1-4 4H8a4 4 0 0 1-4-4V7a4 4 0 0 1 4-4Z"
          fill={sheetFillColor}
          stroke={sheetBorderColor}
          strokeWidth={1.4}
          strokeLinejoin="round"
        />
        <path
          d="M24.5 3v6.5a2 2 0 0 0 2 2H33"
          stroke={sheetBorderColor}
          strokeWidth={1.4}
          strokeLinecap="round"
          strokeLinejoin="round"
        />
        {/* Centered family glyph */}
        <g
          transform="translate(8.5, 13.5) scale(0.95)"
          stroke="currentColor"
          strokeWidth={1.5}
          strokeLinecap="round"
          strokeLinejoin="round"
          fill="none"
        >
          {renderGlyphPaths(entry.glyphId)}
        </g>
      </svg>

      {shouldRenderBadge && (
        <span
          data-testid="file-type-badge"
          className={preset.badgeClass}
          style={{
            backgroundColor: selected ? 'var(--accent-surface-strong)' : 'var(--bg-subtle)',
            color: selected ? 'var(--accent-on-surface)' : 'var(--text-secondary)',
            border: `1px solid ${selected ? 'var(--accent-border)' : 'var(--border-subtle)'}`,
            borderRadius: 'var(--radius-pill)',
          }}
        >
          {badgeText}
        </span>
      )}
    </span>
  );
}
