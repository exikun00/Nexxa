import React, { useEffect, useRef, useState } from 'react';
import { FileTypeIcon } from '../../components/icons/FileTypeIcon';
import { fetchFileThumbnailBlobUrl, type ExtendedFileItem } from './filesApi';

interface FileCardProps {
  file: ExtendedFileItem;
  itemKey: string;
  isSelected: boolean;
  isCut: boolean;
  hasActiveSelection: boolean;
  onClick: (e: React.MouseEvent) => void;
  onDoubleClick: (e: React.MouseEvent) => void;
  onContextMenu: (e: React.MouseEvent) => void;
  onOpen: () => void;
  onLongPress: (x: number, y: number) => void;
  draggable?: boolean;
  onDragStart?: (e: React.DragEvent) => void;
  onDragEnd?: (e: React.DragEvent) => void;
}

const LONG_PRESS_MS = 450;
const TOUCH_MOVE_CANCEL_PX = 10;

function isTextThumbnailFile(file: ExtendedFileItem): boolean {
  const normalized = (file.mime_type ?? '').split(';')[0].trim().toLowerCase();
  if (normalized === 'image/svg+xml') return false;
  return file.is_plain_text === true || normalized.startsWith('text/');
}

function isCoverThumbnailMime(mimeType: string | null | undefined): boolean {
  const normalized = (mimeType ?? '').split(';')[0].trim().toLowerCase();
  if (normalized === 'image/svg+xml') return false;
  return normalized.startsWith('image/') || normalized.startsWith('video/');
}

export function FileCard({
  file,
  itemKey,
  isSelected,
  isCut,
  hasActiveSelection,
  onClick,
  onDoubleClick,
  onContextMenu,
  onOpen,
  onLongPress,
  draggable = false,
  onDragStart,
  onDragEnd,
}: FileCardProps) {
  const [thumbUrl, setThumbUrl] = useState<string | null>(null);
  const [thumbFailed, setThumbFailed] = useState(false);
  const [isVisible, setIsVisible] = useState<boolean>(() => typeof IntersectionObserver === 'undefined');

  const cardRef = useRef<HTMLDivElement>(null);
  const longPressTimerRef = useRef<number | null>(null);
  const touchStartRef = useRef<{ x: number; y: number } | null>(null);
  const touchMovedRef = useRef(false);
  const longPressFiredRef = useRef(false);
  const recentTouchTapRef = useRef(false);

  const hasThumb = file.has_thumbnail === true;
  const thumbVersion = file.thumbnail_version ?? 0;

  useEffect(() => {
    if (!hasThumb || isVisible) return;
    if (typeof IntersectionObserver === 'undefined') {
      setIsVisible(true);
      return;
    }
    const el = cardRef.current;
    if (!el) return;

    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setIsVisible(true);
          observer.disconnect();
        }
      },
      { rootMargin: '200px' }
    );
    observer.observe(el);

    return () => {
      observer.disconnect();
    };
  }, [hasThumb, isVisible]);

  useEffect(() => {
    if (!hasThumb) {
      setThumbUrl(null);
      setThumbFailed(false);
      return;
    }
    if (!isVisible) {
      return;
    }

    const controller = new AbortController();
    let createdUrl: string | null = null;
    let active = true;
    setThumbFailed(false);

    fetchFileThumbnailBlobUrl(file.id, thumbVersion, controller.signal)
      .then((url) => {
        if (!active) {
          URL.revokeObjectURL(url);
          return;
        }
        createdUrl = url;
        setThumbUrl(url);
      })
      .catch(() => {
        if (active && !controller.signal.aborted) {
          setThumbUrl(null);
          setThumbFailed(true);
        }
      });

    return () => {
      active = false;
      controller.abort();
      if (createdUrl) {
        URL.revokeObjectURL(createdUrl);
      }
    };
  }, [file.id, hasThumb, isVisible, thumbVersion]);

  useEffect(() => {
    return () => {
      if (longPressTimerRef.current !== null) {
        window.clearTimeout(longPressTimerRef.current);
      }
    };
  }, []);

  const clearLongPressTimer = () => {
    if (longPressTimerRef.current !== null) {
      window.clearTimeout(longPressTimerRef.current);
      longPressTimerRef.current = null;
    }
  };

  const handleTouchStart = (e: React.TouchEvent) => {
    if (e.touches.length !== 1) return;
    const touch = e.touches[0];
    touchStartRef.current = { x: touch.clientX, y: touch.clientY };
    touchMovedRef.current = false;
    longPressFiredRef.current = false;
    recentTouchTapRef.current = false;

    clearLongPressTimer();
    const pressX = touch.clientX;
    const pressY = touch.clientY;
    longPressTimerRef.current = window.setTimeout(() => {
      longPressTimerRef.current = null;
      longPressFiredRef.current = true;
      onLongPress(pressX, pressY);
    }, LONG_PRESS_MS);
  };

  const handleTouchMove = (e: React.TouchEvent) => {
    if (!touchStartRef.current || e.touches.length !== 1) return;
    const touch = e.touches[0];
    const dx = touch.clientX - touchStartRef.current.x;
    const dy = touch.clientY - touchStartRef.current.y;
    if (Math.hypot(dx, dy) > TOUCH_MOVE_CANCEL_PX) {
      touchMovedRef.current = true;
      clearLongPressTimer();
    }
  };

  const handleTouchEnd = () => {
    clearLongPressTimer();
    if (!longPressFiredRef.current && !touchMovedRef.current) {
      recentTouchTapRef.current = true;
      window.setTimeout(() => {
        recentTouchTapRef.current = false;
      }, 350);
    }
    touchStartRef.current = null;
  };

  const handleCardClick = (e: React.MouseEvent) => {
    if (longPressFiredRef.current) {
      e.preventDefault();
      e.stopPropagation();
      longPressFiredRef.current = false;
      return;
    }
    if (recentTouchTapRef.current && !hasActiveSelection) {
      recentTouchTapRef.current = false;
      e.stopPropagation();
      onOpen();
      return;
    }
    onClick(e);
  };

  const textThumb = isTextThumbnailFile(file);
  const coverFit = isCoverThumbnailMime(file.mime_type);
  const thumbClassName = textThumb
    ? 'w-full h-full object-cover object-top'
    : coverFit
      ? 'w-full h-full object-cover'
      : 'w-full h-full object-contain p-1.5';

  return (
    <div
      ref={cardRef}
      data-selectable-key={itemKey}
      data-item-hit="true"
      data-testid="file-card"
      role="option"
      aria-selected={isSelected}
      draggable={draggable}
      onDragStart={onDragStart}
      onDragEnd={onDragEnd}
      onClick={handleCardClick}
      onDoubleClick={onDoubleClick}
      onContextMenu={onContextMenu}
      onTouchStart={handleTouchStart}
      onTouchMove={handleTouchMove}
      onTouchEnd={handleTouchEnd}
      onTouchCancel={clearLongPressTimer}
      className="aspect-square w-full p-2.5 flex flex-col gap-2 overflow-hidden cursor-pointer transition-all select-none"
      style={{
        backgroundColor: isSelected ? 'var(--accent-surface)' : 'var(--bg-surface)',
        color: isSelected ? 'var(--accent-on-surface)' : 'var(--text-primary)',
        border: isCut
          ? '1.5px dashed var(--accent-border)'
          : `1.5px solid ${isSelected ? 'var(--accent-border)' : 'var(--border-subtle)'}`,
        borderRadius: 'var(--radius-card)',
        opacity: isCut ? 0.55 : 1,
      }}
    >
      {/* Visual Area: Authenticated thumbnail or minimalist SVG extension icon */}
      <div
        className="flex-1 min-h-0 w-full rounded-xl flex items-center justify-center overflow-hidden"
        style={{
          backgroundColor: isSelected ? 'var(--accent-surface-strong)' : 'var(--bg-canvas)',
          border: `1px solid ${isSelected ? 'var(--accent-border)' : 'var(--border-subtle)'}`,
        }}
      >
        {thumbUrl && !thumbFailed ? (
          <img
            src={thumbUrl}
            alt=""
            draggable={false}
            loading="lazy"
            onError={() => setThumbFailed(true)}
            className={thumbClassName}
          />
        ) : (
          <FileTypeIcon
            filename={file.name}
            mimeType={file.mime_type}
            size="lg"
            selected={isSelected}
            showBadge={false}
          />
        )}
      </div>

      {/* Footer: Clean filename only */}
      <div className="px-0.5 pt-0.5 shrink-0 min-w-0">
        <span
          className="block text-xs font-medium truncate text-center"
          title={file.name}
          style={{ color: isSelected ? 'var(--accent-on-surface)' : 'var(--text-primary)' }}
        >
          {file.name}
        </span>
      </div>
    </div>
  );
}
