import React, { useState } from 'react';
import { Navigate, useNavigate } from 'react-router-dom';
import { ApiError } from '../../api/apiClient';
import { useAuth } from '../../hooks/useAuth';
import { useI18n } from '../../i18n';
import { NxaLogo } from '../../components/ui/NxaLogo';
import { Input } from '../../components/ui/Input';
import { Button } from '../../components/ui/Button';
import { Spinner } from '../../components/ui/Badge';
import { PROJECT_META } from '../../config/projectMeta';

export function LoginPage() {
  const { user, isLoading, login } = useAuth();
  const { t } = useI18n();
  const navigate = useNavigate();

  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  if (isLoading) {
    return (
      <div
        className="min-h-screen flex items-center justify-center"
        style={{ backgroundColor: 'var(--bg-canvas)' }}
      >
        <Spinner size="lg" />
      </div>
    );
  }

  if (user) {
    return <Navigate to={user.must_change_password ? '/first-setup' : '/files'} replace />;
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    if (!username.trim() || !password) {
      setError(t('auth.enterCredentials'));
      return;
    }

    setSubmitting(true);
    try {
      const loggedUser = await login(username.trim(), password);
      navigate(loggedUser.must_change_password ? '/first-setup' : '/files', { replace: true });
    } catch (err) {
      if (err instanceof ApiError) {
        setError(err.message);
      } else {
        setError(t('auth.serverConnectionError'));
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      className="min-h-screen flex flex-col items-center justify-center p-4"
      style={{ backgroundColor: 'var(--bg-canvas)' }}
    >
      <div
        className="w-full max-w-sm p-7 flex flex-col gap-6"
        style={{
          backgroundColor: 'var(--bg-surface)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-modal)',
          boxShadow: 'var(--shadow-md)',
        }}
      >
        <div className="flex flex-col items-center text-center gap-2">
          <NxaLogo className="h-10 w-auto" />
          <h1 className="text-xl font-semibold m-0 tracking-[-0.02em]" style={{ color: 'var(--text-primary)' }}>
            {t('auth.loginTitle')}
          </h1>
          <p className="text-xs m-0" style={{ color: 'var(--text-secondary)' }}>
            {t('auth.loginSubtitle')}
          </p>
        </div>

        <form onSubmit={(e) => void handleSubmit(e)} className="flex flex-col gap-4" noValidate>
          <Input
            label={t('auth.username')}
            name="username"
            autoComplete="username"
            placeholder={t('auth.usernamePlaceholder')}
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            required
          />
          <Input
            label={t('auth.password')}
            name="password"
            type="password"
            autoComplete="current-password"
            placeholder={t('auth.passwordPlaceholder')}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            required
          />

          {error && (
            <div
              role="alert"
              className="px-3.5 py-2.5 text-xs font-medium"
              style={{
                backgroundColor: 'var(--status-danger-bg)',
                color: 'var(--status-danger-fg)',
                borderRadius: 'var(--radius-control)',
              }}
            >
              {error}
            </div>
          )}

          <Button type="submit" loading={submitting} className="w-full mt-1">
            {t('auth.signIn')}
          </Button>
        </form>
      </div>

      <footer className="mt-5 text-[11px] text-center" style={{ color: 'var(--text-muted)' }}>
        <span>
          {PROJECT_META.name} {PROJECT_META.version} · {t('footer.byAuthor', { author: PROJECT_META.author })} ·{' '}
        </span>
        <a
          href={PROJECT_META.repoUrl}
          target="_blank"
          rel="noopener noreferrer"
          className="hover:underline"
          style={{ color: 'var(--text-secondary)' }}
        >
          GitHub
        </a>
        <span> · {PROJECT_META.license}</span>
      </footer>
    </div>
  );
}
