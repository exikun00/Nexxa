import React, { createContext, useCallback, useContext, useEffect, useState } from 'react';
import { X } from 'lucide-react';
import {
  getCachedLocale,
  LOCALE_CHANGED_EVENT,
  translate,
  useOptionalI18n,
} from '../../i18n';
import { normalizeLocale, type SupportedLocale } from '../../utils/formatDate';

type ToastTone = 'info' | 'success' | 'warning' | 'danger';

interface ToastItem {
  id: number;
  message: string;
  tone: ToastTone;
}

interface ToastContextValue {
  notify: (message: string, tone?: ToastTone) => void;
}

const ToastContext = createContext<ToastContextValue | null>(null);

let nextToastId = 1;

export function ToastProvider({ children }: { children: React.ReactNode }) {
  const i18nCtx = useOptionalI18n();
  const [cachedLocale, setCachedLocale] = useState<SupportedLocale>(() => getCachedLocale());
  const [toasts, setToasts] = useState<ToastItem[]>([]);

  useEffect(() => {
    const onLocaleChanged = (event: Event) => {
      const detail = event instanceof CustomEvent ? (event.detail as string | undefined) : undefined;
      setCachedLocale(detail ? normalizeLocale(detail) : getCachedLocale());
    };
    window.addEventListener(LOCALE_CHANGED_EVENT, onLocaleChanged);
    return () => window.removeEventListener(LOCALE_CHANGED_EVENT, onLocaleChanged);
  }, []);

  const closeNotificationLabel = i18nCtx
    ? i18nCtx.t('common.closeNotification')
    : translate(cachedLocale, 'common.closeNotification');

  const dismiss = useCallback((id: number) => {
    setToasts((prev) => prev.filter((t) => t.id !== id));
  }, []);

  const notify = useCallback(
    (message: string, tone: ToastTone = 'info') => {
      const nextLocale = getCachedLocale();
      setCachedLocale((prev) => (prev === nextLocale ? prev : nextLocale));
      const id = nextToastId++;
      setToasts((prev) => [...prev.slice(-3), { id, message, tone }]);
      window.setTimeout(() => dismiss(id), 4000);
    },
    [dismiss]
  );

  const toneStyles: Record<ToastTone, React.CSSProperties> = {
    info: {
      backgroundColor: 'var(--bg-elevated)',
      color: 'var(--text-primary)',
      border: '1px solid var(--border-strong)',
    },
    success: {
      backgroundColor: 'var(--status-success-bg)',
      color: 'var(--status-success-fg)',
      border: '1px solid transparent',
    },
    warning: {
      backgroundColor: 'var(--status-warning-bg)',
      color: 'var(--status-warning-fg)',
      border: '1px solid transparent',
    },
    danger: {
      backgroundColor: 'var(--status-danger-bg)',
      color: 'var(--status-danger-fg)',
      border: '1px solid transparent',
    },
  };

  return (
    <ToastContext.Provider value={{ notify }}>
      {children}
      <div
        aria-live="polite"
        data-selection-preserve="true"
        className="fixed top-[4.5rem] right-4 left-4 sm:left-auto z-50 flex flex-col gap-2 sm:max-w-sm sm:w-full pointer-events-none"
      >
        {toasts.map((item) => (
          <div
            key={item.id}
            style={{
              ...toneStyles[item.tone],
              borderRadius: 'var(--radius-card)',
              boxShadow: 'var(--shadow-md)',
            }}
            className="pointer-events-auto px-4 py-3 text-sm font-medium flex items-center justify-between gap-3"
          >
            <span>{item.message}</span>
            <button
              type="button"
              onClick={() => dismiss(item.id)}
              aria-label={closeNotificationLabel}
              className="opacity-70 hover:opacity-100 cursor-pointer"
            >
              <X className="h-4 w-4" strokeWidth={1.75} />
            </button>
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  );
}

export function useToast(): ToastContextValue {
  const ctx = useContext(ToastContext);
  if (!ctx) {
    throw new Error('useToast must be used within a ToastProvider');
  }
  return ctx;
}

export function useOptionalToast(): ToastContextValue | null {
  return useContext(ToastContext);
}
