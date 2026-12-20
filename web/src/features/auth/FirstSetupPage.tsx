import React, { useEffect, useRef, useState } from 'react';
import { Navigate, useNavigate } from 'react-router-dom';
import { ShieldAlert } from 'lucide-react';
import { ApiError } from '../../api/apiClient';
import { useAuth } from '../../hooks/useAuth';
import { useI18n } from '../../i18n';
import { NxaLogo } from '../../components/ui/NxaLogo';
import { Input } from '../../components/ui/Input';
import { Button } from '../../components/ui/Button';
import { Badge, Spinner } from '../../components/ui/Badge';

const USERNAME_RE = /^[a-zA-Z0-9._-]{3,32}$/;

export function FirstSetupPage() {
  const { user, isLoading, updateCredentials, logout } = useAuth();
  const { t } = useI18n();
  const navigate = useNavigate();

  const [currentPassword, setCurrentPassword] = useState('');
  const [newUsername, setNewUsername] = useState(user?.username ?? 'admin');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const usernameTouchedRef = useRef(false);

  useEffect(() => {
    if (!usernameTouchedRef.current && user?.username) {
      setNewUsername(user.username);
    }
  }, [user?.username]);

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

  if (!user) {
    return <Navigate to="/login" replace />;
  }
  if (!user.must_change_password) {
    return <Navigate to="/files" replace />;
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);

    const trimmedUser = newUsername.trim();
    if (!currentPassword) {
      setError(t('auth.tempPasswordRequired'));
      return;
    }
    if (!USERNAME_RE.test(trimmedUser)) {
      setError(t('auth.usernameInvalid'));
      return;
    }
    if (newPassword.length < 8) {
      setError(t('auth.passwordMinLength'));
      return;
    }
    if (newPassword !== confirmPassword) {
      setError(t('auth.passwordsMismatch'));
      return;
    }
    if (newPassword === currentPassword) {
      setError(t('auth.passwordMustDiffer'));
      return;
    }

    setSubmitting(true);
    try {
      await updateCredentials({
        current_password: currentPassword,
        new_username: trimmedUser,
        new_password: newPassword,
      });
      navigate('/files', { replace: true });
    } catch (err) {
      if (err instanceof ApiError) {
        setError(err.message);
      } else {
        setError(t('auth.credentialsUpdateError'));
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      className="min-h-screen flex items-center justify-center p-4"
      style={{ backgroundColor: 'var(--bg-canvas)' }}
    >
      <div
        className="w-full max-w-md p-7 flex flex-col gap-5"
        style={{
          backgroundColor: 'var(--bg-surface)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-modal)',
          boxShadow: 'var(--shadow-md)',
        }}
      >
        <div className="flex flex-col items-center text-center gap-2">
          <NxaLogo className="h-9 w-auto" />
          <Badge tone="accent">
            <ShieldAlert className="h-3.5 w-3.5" strokeWidth={1.75} />
            {t('auth.setupBadge')}
          </Badge>
          <h1 className="text-xl font-semibold m-0 mt-1" style={{ color: 'var(--text-primary)' }}>
            {t('auth.setupTitle')}
          </h1>
          <p className="text-xs m-0" style={{ color: 'var(--text-secondary)' }}>
            {t('auth.setupSubtitle')}
          </p>
        </div>

        <form onSubmit={(e) => void handleSubmit(e)} className="flex flex-col gap-3.5" noValidate>
          <Input
            label={t('auth.tempPassword')}
            type="password"
            value={currentPassword}
            onChange={(e) => setCurrentPassword(e.target.value)}
            required
          />
          <Input
            label={t('auth.newUsername')}
            value={newUsername}
            onChange={(e) => {
              usernameTouchedRef.current = true;
              setNewUsername(e.target.value);
            }}
            hint={t('auth.usernameHint')}
            required
          />
          <Input
            label={t('auth.newPassword')}
            type="password"
            value={newPassword}
            onChange={(e) => setNewPassword(e.target.value)}
            hint={t('auth.passwordHint')}
            required
          />
          <Input
            label={t('auth.confirmNewPassword')}
            type="password"
            value={confirmPassword}
            onChange={(e) => setConfirmPassword(e.target.value)}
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

          <div className="flex items-center gap-2 pt-2">
            <Button variant="secondary" onClick={() => void logout()} className="flex-1">
              {t('common.cancel')}
            </Button>
            <Button type="submit" loading={submitting} className="flex-1">
              {t('auth.saveAndContinue')}
            </Button>
          </div>
        </form>
      </div>
    </div>
  );
}
