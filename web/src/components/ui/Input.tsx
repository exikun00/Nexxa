import React, { useId } from 'react';

interface InputProps extends React.InputHTMLAttributes<HTMLInputElement> {
  label?: string;
  error?: string;
  hint?: string;
}

export function Input({ label, error, hint, id, className = '', style, ...props }: InputProps) {
  const autoId = useId();
  const inputId = id ?? autoId;

  return (
    <div className="flex flex-col gap-1.5 w-full">
      {label && (
        <label htmlFor={inputId} className="text-xs font-medium" style={{ color: 'var(--text-secondary)' }}>
          {label}
        </label>
      )}
      <input
        id={inputId}
        style={{
          backgroundColor: 'var(--bg-surface)',
          color: 'var(--text-primary)',
          border: `1px solid ${error ? 'var(--status-danger-fg)' : 'var(--border-subtle)'}`,
          borderRadius: 'var(--radius-control)',
          transition: 'border-color var(--transition-fast), box-shadow var(--transition-fast)',
          ...style,
        }}
        className={`h-10 w-full px-3 text-sm outline-none placeholder:opacity-60 ${className}`}
        aria-invalid={error ? 'true' : undefined}
        {...props}
      />
      {error && (
        <p role="alert" className="text-xs m-0" style={{ color: 'var(--status-danger-fg)' }}>
          {error}
        </p>
      )}
      {!error && hint && (
        <p className="text-xs m-0" style={{ color: 'var(--text-muted)' }}>
          {hint}
        </p>
      )}
    </div>
  );
}
