import React, { useEffect, useRef } from 'react';
import { createPortal } from 'react-dom';
import { X } from 'lucide-react';
import { useI18n } from '../../i18n';
import { lockBodyScroll } from '../../utils/bodyScrollLock';

const FOCUSABLE_SELECTOR =
  'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

interface ModalProps {
  open: boolean;
  onClose: () => void;
  title: string;
  description?: string;
  maxWidth?: string;
  fullScreen?: boolean;
  headerActions?: React.ReactNode;
  children: React.ReactNode;
}

export function Modal({
  open,
  onClose,
  title,
  description,
  maxWidth = 'max-w-lg',
  fullScreen = false,
  headerActions,
  children,
}: ModalProps) {
  const { t } = useI18n();
  const panelRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const previousActive =
      typeof document !== 'undefined' && document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;

    const releaseBodyScrollLock = lockBodyScroll();

    const panel = panelRef.current;
    if (panel && typeof document !== 'undefined' && !panel.contains(document.activeElement)) {
      panel.focus({ preventScroll: true });
    }

    return () => {
      releaseBodyScrollLock();
      if (previousActive && previousActive.isConnected) {
        previousActive.focus({ preventScroll: true });
      }
    };
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      const panel = panelRef.current;
      if (panel && typeof document !== 'undefined') {
        const dialogs = document.querySelectorAll('[role="dialog"]');
        if (dialogs.length > 1) {
          const topDialog = dialogs[dialogs.length - 1];
          if (!topDialog.contains(panel)) return;
        }
      }

      if (e.key === 'Escape') {
        onClose();
        return;
      }

      if (e.key === 'Tab' && panel) {
        const focusables = Array.from(panel.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)).filter(
          (el) => !el.hidden && el.getAttribute('aria-hidden') !== 'true'
        );

        if (focusables.length === 0) {
          e.preventDefault();
          panel.focus({ preventScroll: true });
          return;
        }

        const first = focusables[0];
        const last = focusables[focusables.length - 1];
        const active = document.activeElement instanceof HTMLElement ? document.activeElement : null;

        if (e.shiftKey) {
          if (!active || active === first || active === panel || !panel.contains(active)) {
            e.preventDefault();
            last.focus({ preventScroll: true });
          }
        } else {
          if (!active || active === last || active === panel || !panel.contains(active)) {
            e.preventDefault();
            first.focus({ preventScroll: true });
          }
        }
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, onClose]);

  if (!open) return null;

  const stopDragPropagation = (e: React.DragEvent) => {
    e.preventDefault();
    e.stopPropagation();
  };

  const content = (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={title}
      data-selection-preserve="true"
      className={`fixed inset-0 z-50 flex items-center justify-center ${fullScreen ? 'p-0' : 'p-4'}`}
      style={{
        backgroundColor: 'rgba(15, 18, 28, 0.45)',
        backdropFilter: 'blur(4px)',
        overscrollBehavior: 'contain',
      }}
      onClick={onClose}
      onDragEnter={stopDragPropagation}
      onDragOver={stopDragPropagation}
      onDrop={stopDragPropagation}
    >
      <div
        ref={panelRef}
        tabIndex={-1}
        data-testid="modal-panel"
        className={
          fullScreen
            ? 'w-screen h-screen max-w-none max-h-none rounded-none p-4 sm:p-6 flex flex-col gap-4 overflow-hidden outline-none'
            : `w-full ${maxWidth} p-6 flex flex-col gap-4 max-h-[90vh] overflow-y-auto outline-none`
        }
        style={{
          backgroundColor: 'var(--bg-elevated)',
          border: fullScreen ? 'none' : '1px solid var(--border-subtle)',
          borderRadius: fullScreen ? '0px' : 'var(--radius-modal)',
          boxShadow: 'var(--shadow-modal)',
          color: 'var(--text-primary)',
          overscrollBehavior: 'contain',
        }}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-start justify-between gap-4 shrink-0">
          <div className="min-w-0">
            <h2 className="text-lg font-semibold m-0 tracking-[-0.01em] truncate" title={title}>
              {title}
            </h2>
            {description && (
              <p className="text-xs mt-1 mb-0 truncate" style={{ color: 'var(--text-secondary)' }}>
                {description}
              </p>
            )}
          </div>
          <div className="flex items-center gap-1.5 shrink-0">
            {headerActions}
            <button
              type="button"
              onClick={onClose}
              aria-label={t('common.close')}
              title={t('common.close')}
              className="p-1.5 rounded-lg cursor-pointer hover:opacity-80 border-0"
              style={{ color: 'var(--text-muted)', backgroundColor: 'var(--bg-subtle)' }}
            >
              <X className="h-4 w-4" strokeWidth={1.75} />
            </button>
          </div>
        </div>
        <div className={fullScreen ? 'flex-1 min-h-0 flex flex-col' : ''}>{children}</div>
      </div>
    </div>
  );

  if (typeof document !== 'undefined' && document.body) {
    return createPortal(content, document.body);
  }
  return content;
}
