import React, { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useI18n } from '../../i18n';

export type ContextMenuEntry =
  | { type: 'separator'; id: string }
  | {
      type?: 'action';
      id: string;
      label: string;
      icon?: React.ReactNode;
      shortcut?: string;
      danger?: boolean;
      disabled?: boolean;
      onClick: () => void;
    };

interface ContextMenuProps {
  x: number;
  y: number;
  items: ContextMenuEntry[];
  onClose: () => void;
}

export function ContextMenu({ x, y, items, onClose }: ContextMenuProps) {
  const { t } = useI18n();
  const menuRef = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState({ left: x, top: y });

  useLayoutEffect(() => {
    const el = menuRef.current;
    if (!el) {
      setPos({ left: x, top: y });
      return;
    }
    const rect = el.getBoundingClientRect();
    const pad = 8;
    const maxLeft = Math.max(pad, window.innerWidth - rect.width - pad);
    const maxTop = Math.max(pad, window.innerHeight - rect.height - pad);
    setPos({
      left: Math.min(Math.max(pad, x), maxLeft),
      top: Math.min(Math.max(pad, y), maxTop),
    });
  }, [x, y, items.length]);

  useEffect(() => {
    const onMouseDown = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        onClose();
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        onClose();
      }
    };
    const onScroll = () => onClose();
    const onResize = () => onClose();

    document.addEventListener('mousedown', onMouseDown);
    document.addEventListener('keydown', onKeyDown);
    window.addEventListener('scroll', onScroll, true);
    window.addEventListener('resize', onResize);
    return () => {
      document.removeEventListener('mousedown', onMouseDown);
      document.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('scroll', onScroll, true);
      window.removeEventListener('resize', onResize);
    };
  }, [onClose]);

  return (
    <div
      ref={menuRef}
      role="menu"
      aria-label={t('files.contextMenuAria')}
      onContextMenu={(e) => e.preventDefault()}
      style={{
        left: `${pos.left}px`,
        top: `${pos.top}px`,
        backgroundColor: 'var(--bg-elevated)',
        border: '1px solid var(--border-strong)',
        borderRadius: 'var(--radius-card)',
        boxShadow: 'var(--shadow-md)',
      }}
      className="fixed z-50 min-w-[220px] py-1.5 select-none"
    >
      {items.map((entry) => {
        if (entry.type === 'separator') {
          return (
            <div
              key={entry.id}
              role="separator"
              className="my-1 h-px"
              style={{ backgroundColor: 'var(--border-subtle)' }}
            />
          );
        }

        return (
          <button
            key={entry.id}
            type="button"
            role="menuitem"
            disabled={entry.disabled}
            onClick={() => {
              if (entry.disabled) return;
              onClose();
              entry.onClick();
            }}
            style={entry.danger ? undefined : { color: 'var(--text-primary)' }}
            className={`w-full px-3.5 py-2 text-left text-xs font-medium flex items-center justify-between gap-4 bg-transparent border-0 cursor-pointer transition-colors disabled:opacity-40 disabled:cursor-not-allowed ${
              entry.danger ? 'nexxa-menu-item-danger' : 'hover:bg-[var(--bg-subtle)]'
            }`}
          >
            <span className="flex items-center gap-2.5 min-w-0">
              {entry.icon && <span className="shrink-0 opacity-85">{entry.icon}</span>}
              <span className="truncate">{entry.label}</span>
            </span>
            {entry.shortcut && (
              <span
                className="text-[11px] font-mono shrink-0"
                style={{ color: 'var(--text-muted)' }}
              >
                {entry.shortcut}
              </span>
            )}
          </button>
        );
      })}
    </div>
  );
}
