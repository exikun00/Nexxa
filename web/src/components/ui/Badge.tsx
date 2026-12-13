import React from 'react';
import { useI18n } from '../../i18n';

type BadgeTone = 'accent' | 'neutral' | 'success' | 'warning' | 'danger';

export function Badge({
  children,
  tone = 'accent',
  className = '',
}: {
  children: React.ReactNode;
  tone?: BadgeTone;
  className?: string;
}) {
  const styles: Record<BadgeTone, React.CSSProperties> = {
    accent: { backgroundColor: 'var(--accent-surface)', color: 'var(--accent-on-surface)' },
    neutral: { backgroundColor: 'var(--bg-subtle)', color: 'var(--text-secondary)' },
    success: { backgroundColor: 'var(--status-success-bg)', color: 'var(--status-success-fg)' },
    warning: { backgroundColor: 'var(--status-warning-bg)', color: 'var(--status-warning-fg)' },
    danger: { backgroundColor: 'var(--status-danger-bg)', color: 'var(--status-danger-fg)' },
  };

  return (
    <span
      style={{ ...styles[tone], borderRadius: 'var(--radius-pill)' }}
      className={`inline-flex items-center gap-1 px-2.5 py-0.5 text-xs font-medium whitespace-nowrap ${className}`}
    >
      {children}
    </span>
  );
}

export function Spinner({ size = 'md' }: { size?: 'sm' | 'md' | 'lg' }) {
  const { t } = useI18n();
  const dims = size === 'sm' ? 'h-4 w-4' : size === 'lg' ? 'h-8 w-8' : 'h-6 w-6';
  return (
    <span
      role="status"
      aria-label={t('common.loading')}
      className={`inline-block ${dims} rounded-full border-2 border-t-transparent animate-spin`}
      style={{ borderColor: 'var(--accent-solid)', borderTopColor: 'transparent' }}
    />
  );
}

export function EmptyState({
  icon,
  title,
  description,
  action,
}: {
  icon?: React.ReactNode;
  title: string;
  description?: string;
  action?: React.ReactNode;
}) {
  return (
    <div
      className="flex flex-col items-center justify-center text-center py-14 px-6 gap-3"
      style={{
        backgroundColor: 'var(--bg-surface)',
        border: '1px dashed var(--border-strong)',
        borderRadius: 'var(--radius-card)',
      }}
    >
      {icon && (
        <div
          className="h-12 w-12 rounded-2xl flex items-center justify-center"
          style={{ backgroundColor: 'var(--accent-surface)', color: 'var(--accent-on-surface)' }}
        >
          {icon}
        </div>
      )}
      <h3 className="text-base font-semibold m-0" style={{ color: 'var(--text-primary)' }}>
        {title}
      </h3>
      {description && (
        <p className="text-sm max-w-md m-0" style={{ color: 'var(--text-secondary)' }}>
          {description}
        </p>
      )}
      {action && <div className="mt-2">{action}</div>}
    </div>
  );
}
