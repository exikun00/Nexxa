import React from 'react';

type ButtonVariant = 'primary' | 'secondary' | 'ghost' | 'danger-ghost' | 'danger';
type ButtonSize = 'sm' | 'md' | 'lg';

interface ButtonProps extends React.ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant;
  size?: ButtonSize;
  loading?: boolean;
}

const sizeClasses: Record<ButtonSize, string> = {
  sm: 'h-8 px-3 text-xs gap-1.5',
  md: 'h-10 px-4 text-sm gap-2',
  lg: 'h-11 px-5 text-sm gap-2',
};

const variantClasses: Record<ButtonVariant, string> = {
  primary: 'nexxa-btn-primary',
  secondary: 'nexxa-btn-secondary',
  ghost: 'nexxa-btn-ghost',
  'danger-ghost': 'nexxa-btn-danger-ghost',
  danger: 'nexxa-btn-danger',
};

export function Button({
  variant = 'primary',
  size = 'md',
  loading = false,
  disabled,
  className = '',
  style,
  children,
  ...props
}: ButtonProps) {
  return (
    <button
      type={props.type ?? 'button'}
      disabled={disabled || loading}
      style={{
        borderRadius: 'var(--radius-control)',
        transition:
          'background-color var(--transition-fast), color var(--transition-fast), border-color var(--transition-fast), filter var(--transition-fast), transform var(--transition-fast)',
        ...style,
      }}
      className={`inline-flex items-center justify-center font-medium cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed active:scale-[0.99] ${variantClasses[variant]} ${sizeClasses[size]} ${className}`}
      {...props}
    >
      {loading && (
        <span
          aria-hidden="true"
          className="inline-block h-3.5 w-3.5 rounded-full border-2 border-current border-t-transparent animate-spin"
        />
      )}
      {children}
    </button>
  );
}
