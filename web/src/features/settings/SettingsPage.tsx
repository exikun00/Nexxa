import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Monitor,
  Smartphone,
  Sun,
  Moon,
  Trash2,
  ShieldCheck,
  HardDrive,
  Globe,
  AlertTriangle,
  Sparkles,
  Info,
  ExternalLink,
  Mail,
} from 'lucide-react';
import { apiClient, ApiError } from '../../api/apiClient';
import { PROJECT_META } from '../../config/projectMeta';
import { useAuth, usePreferences } from '../../hooks/useAuth';
import { useTheme, wasThemeErrorNotified } from '../../hooks/useTheme';
import { useOptionalRealtime } from '../../hooks/useRealtime';
import { useToast } from '../../components/ui/Toast';
import { translate, useI18n } from '../../i18n';
import { Input } from '../../components/ui/Input';
import { Button } from '../../components/ui/Button';
import { Modal } from '../../components/ui/Modal';
import { Badge, Spinner } from '../../components/ui/Badge';
import {
  formatDateTime,
  formatStorageSize,
  getGmtOffsetOptions,
  LOCALE_OPTIONS,
  normalizeLocale,
  type SupportedLocale,
} from '../../utils/formatDate';
import {
  THEME_OPTIONS,
  type SessionInfo,
  type StorageStats,
  type ThemeColor,
  type ThemeMode,
  type TimeFormat,
} from '../../types/api';

function isValidStorageStats(data: unknown): data is StorageStats {
  if (!data || typeof data !== 'object') return false;
  const candidate = data as Partial<StorageStats>;
  return Boolean(candidate.files && candidate.categories && candidate.thumbnails);
}

export function SettingsPage() {
  const { user, updateCredentials, updateLocalPreferences } = useAuth();
  const prefs = usePreferences();
  const { themeColor, themeMode, setThemeColor, setThemeMode } = useTheme();
  const { language, t, setLocale: setI18nLocale } = useI18n();
  const realtime = useOptionalRealtime();
  const { notify } = useToast();

  // Credentials form state
  const [currentPassword, setCurrentPassword] = useState('');
  const [newUsername, setNewUsername] = useState(user?.username ?? '');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [credError, setCredError] = useState<string | null>(null);
  const [savingCreds, setSavingCreds] = useState(false);

  // Sync username when user profile changes from another session or refresh
  useEffect(() => {
    if (user?.username !== undefined) {
      setNewUsername(user.username);
    }
  }, [user?.username]);

  // Storage stats state
  const [storageStats, setStorageStats] = useState<StorageStats | null>(null);
  const [loadingStorage, setLoadingStorage] = useState(true);
  const [storageError, setStorageError] = useState<string | null>(null);
  const [confirmClearThumbs, setConfirmClearThumbs] = useState(false);
  const [clearingThumbs, setClearingThumbs] = useState(false);
  const storageAbortRef = useRef<AbortController | null>(null);

  // Language & Time preferences form state
  const [locale, setLocale] = useState<SupportedLocale>(() => normalizeLocale(prefs.locale));
  const [timeFormat, setTimeFormat] = useState<TimeFormat>(prefs.time_format);
  const [timezoneOffsetMin, setTimezoneOffsetMin] = useState<number>(prefs.timezone_offset_min);
  const [savingRegionalPrefs, setSavingRegionalPrefs] = useState(false);

  // Dedicated Trash retention preferences form state
  const [trashDays, setTrashDays] = useState<string>(String(prefs.trash_retention_days));
  const [savingTrash, setSavingTrash] = useState(false);

  useEffect(() => {
    setLocale(normalizeLocale(prefs.locale));
  }, [prefs.locale]);

  useEffect(() => {
    setTimeFormat(prefs.time_format);
  }, [prefs.time_format]);

  useEffect(() => {
    setTimezoneOffsetMin(prefs.timezone_offset_min);
  }, [prefs.timezone_offset_min]);

  useEffect(() => {
    setTrashDays(String(prefs.trash_retention_days));
  }, [prefs.trash_retention_days]);

  const gmtOffsetOptions = useMemo(() => getGmtOffsetOptions(language), [language]);

  // Active sessions state
  const [sessions, setSessions] = useState<SessionInfo[]>([]);
  const [loadingSessions, setLoadingSessions] = useState(true);

  const loadStorage = useCallback(
    async (silent = false) => {
      storageAbortRef.current?.abort();
      const controller = new AbortController();
      storageAbortRef.current = controller;

      if (!silent) {
        setLoadingStorage(true);
        setStorageError(null);
      }
      try {
        const data = await apiClient.get<StorageStats>('/storage/stats', { signal: controller.signal });
        if (controller.signal.aborted) return;
        if (isValidStorageStats(data)) {
          setStorageStats(data);
          setStorageError(null);
        } else {
          setStorageError(t('settings.storageLoadError'));
        }
      } catch (err) {
        if (
          controller.signal.aborted ||
          (err instanceof DOMException && err.name === 'AbortError') ||
          (err instanceof Error && err.name === 'AbortError')
        ) {
          return;
        }
        setStorageError(err instanceof ApiError ? err.message : t('settings.storageLoadError'));
      } finally {
        if (!silent && !controller.signal.aborted) {
          setLoadingStorage(false);
        }
      }
    },
    [t]
  );

  useEffect(() => {
    return () => {
      storageAbortRef.current?.abort();
    };
  }, []);

  const loadSessions = useCallback(async () => {
    setLoadingSessions(true);
    try {
      const data = await apiClient.get<{ items: SessionInfo[] }>('/account/sessions');
      setSessions(data.items ?? []);
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('settings.sessionsLoadError'), 'danger');
    } finally {
      setLoadingSessions(false);
    }
  }, [notify, t]);

  useEffect(() => {
    void loadStorage(false);
    void loadSessions();
  }, [loadStorage, loadSessions]);

  // Live SSE refresh for storage & thumbnail counters
  useEffect(() => {
    if (!realtime) return;
    return realtime.subscribe(
      ['storage.updated', 'thumbnail.cleared', 'thumbnail.ready', 'file.created', 'file.deleted', 'file.purged'],
      () => {
        void loadStorage(true);
      }
    );
  }, [realtime, loadStorage]);

  const handleSelectThemeColor = async (color: ThemeColor) => {
    try {
      await setThemeColor(color);
    } catch (err) {
      if (!wasThemeErrorNotified(err)) {
        notify(err instanceof ApiError ? err.message : t('settings.themeSaveError'), 'danger');
      }
    }
  };

  const handleSelectThemeMode = async (mode: ThemeMode) => {
    try {
      await setThemeMode(mode);
    } catch (err) {
      if (!wasThemeErrorNotified(err)) {
        notify(err instanceof ApiError ? err.message : t('settings.themeSaveError'), 'danger');
      }
    }
  };

  const handleSaveRegionalPreferences = async (e: React.FormEvent) => {
    e.preventDefault();
    setSavingRegionalPrefs(true);
    try {
      const payload = {
        locale,
        time_format: timeFormat,
        timezone_offset_min: timezoneOffsetMin,
      };
      await apiClient.patch('/account/preferences', payload);
      updateLocalPreferences(payload);
      setI18nLocale(locale);
      notify(translate(locale, 'settings.preferencesSaved'), 'success');
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('settings.preferencesSaveError'), 'danger');
    } finally {
      setSavingRegionalPrefs(false);
    }
  };

  const handleSaveTrashRetention = async (e: React.FormEvent) => {
    e.preventDefault();
    const parsedDays = Number.parseInt(trashDays, 10);
    if (!Number.isFinite(parsedDays) || parsedDays < 1 || parsedDays > 3650) {
      notify(t('settings.trashRetentionInvalid'), 'danger');
      return;
    }

    setSavingTrash(true);
    try {
      const payload = { trash_retention_days: parsedDays };
      await apiClient.patch('/account/preferences', payload);
      updateLocalPreferences(payload);
      notify(t('settings.trashSaved'), 'success');
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('settings.trashSaveError'), 'danger');
    } finally {
      setSavingTrash(false);
    }
  };

  const handleClearThumbnails = async () => {
    setClearingThumbs(true);
    try {
      const updated = await apiClient.delete<StorageStats>('/storage/thumbnails');
      if (isValidStorageStats(updated)) {
        setStorageStats(updated);
      } else {
        await loadStorage(true);
      }
      setConfirmClearThumbs(false);
      notify(t('settings.thumbnailsCleared'), 'success');
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('settings.thumbnailsClearError'), 'danger');
    } finally {
      setClearingThumbs(false);
    }
  };

  const handleUpdateCredentials = async (e: React.FormEvent) => {
    e.preventDefault();
    setCredError(null);

    if (!currentPassword) {
      setCredError(t('settings.currentPasswordRequired'));
      return;
    }
    if (newPassword && newPassword.length < 8) {
      setCredError(t('auth.passwordMinLength'));
      return;
    }
    if (newPassword && newPassword !== confirmPassword) {
      setCredError(t('auth.passwordsMismatch'));
      return;
    }

    const trimmedUser = newUsername.trim();
    const changingUsername = trimmedUser !== '' && trimmedUser !== user?.username;
    if (!changingUsername && !newPassword) {
      setCredError(t('settings.newUserOrPasswordRequired'));
      return;
    }

    setSavingCreds(true);
    try {
      await updateCredentials({
        current_password: currentPassword,
        new_username: changingUsername ? trimmedUser : undefined,
        new_password: newPassword || undefined,
      });
      setCurrentPassword('');
      setNewPassword('');
      setConfirmPassword('');
      notify(t('settings.credentialsUpdated'), 'success');
      void loadSessions();
    } catch (err) {
      setCredError(err instanceof ApiError ? err.message : t('settings.credentialsUpdateError'));
    } finally {
      setSavingCreds(false);
    }
  };

  const handleRevokeSession = async (id: string) => {
    try {
      await apiClient.delete(`/account/sessions/${id}`);
      setSessions((prev) => prev.filter((s) => s.id !== id));
      notify(t('settings.sessionRevoked'), 'success');
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('settings.sessionRevokeError'), 'danger');
      void loadSessions();
    }
  };

  const handleRevokeOthers = async () => {
    try {
      await apiClient.delete('/account/sessions');
      setSessions((prev) => prev.filter((s) => s.is_current));
      notify(t('settings.otherSessionsRevoked'), 'success');
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('settings.otherSessionsRevokeError'), 'danger');
    }
  };

  const fileUsagePercent = storageStats
    ? Math.min(100, Math.max(0, storageStats.files.usage_percent))
    : 0;

  const missingBlobsCount = Math.max(
    0,
    storageStats?.files.missing_blobs ?? storageStats?.missing_blobs ?? 0
  );

  const thumbUsagePercent =
    storageStats && storageStats.thumbnails.max_bytes > 0
      ? Math.min(100, Math.round((storageStats.thumbnails.used_bytes / storageStats.thumbnails.max_bytes) * 100))
      : 0;

  return (
    <div className="flex flex-col gap-6 max-w-3xl">
      <div>
        <h1 className="text-2xl font-semibold m-0 tracking-[-0.02em]">{t('settings.title')}</h1>
        <p className="text-sm mt-1 mb-0" style={{ color: 'var(--text-secondary)' }}>
          {t('settings.subtitle')}
        </p>
      </div>

      {/* Appearance Section */}
      <section
        className="p-6 flex flex-col gap-5"
        style={{
          backgroundColor: 'var(--bg-surface)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-card)',
        }}
      >
        <div>
          <h2 className="text-base font-semibold m-0">{t('settings.appearanceTitle')}</h2>
          <p className="text-xs mt-1 mb-0" style={{ color: 'var(--text-secondary)' }}>
            {t('settings.appearanceDesc')}
          </p>
        </div>

        <div className="grid grid-cols-2 sm:grid-cols-5 gap-3">
          {THEME_OPTIONS.map((opt) => {
            const active = opt.id === themeColor;
            return (
              <button
                key={opt.id}
                type="button"
                onClick={() => void handleSelectThemeColor(opt.id)}
                aria-pressed={active}
                style={{
                  backgroundColor: active ? 'var(--accent-surface)' : 'var(--bg-canvas)',
                  border: `2px solid ${active ? 'var(--accent-border)' : 'var(--border-subtle)'}`,
                  borderRadius: 'var(--radius-card)',
                }}
                className="p-3 flex flex-col items-center gap-2 cursor-pointer transition-transform hover:scale-[1.02]"
              >
                <span
                  className="h-9 w-9 rounded-full"
                  style={{
                    backgroundColor: opt.hex,
                    border: '1px solid var(--border-strong)',
                  }}
                />
                <span
                  className="text-xs font-semibold"
                  style={{ color: active ? 'var(--accent-on-surface)' : 'var(--text-primary)' }}
                >
                  {opt.label}
                </span>
              </button>
            );
          })}
        </div>

        <div className="flex items-center gap-3">
          <Button
            variant={themeMode === 'light' ? 'primary' : 'secondary'}
            size="sm"
            onClick={() => void handleSelectThemeMode('light')}
          >
            <Sun className="h-4 w-4" strokeWidth={1.75} />
            {t('settings.lightMode')}
          </Button>
          <Button
            variant={themeMode === 'dark' ? 'primary' : 'secondary'}
            size="sm"
            onClick={() => void handleSelectThemeMode('dark')}
          >
            <Moon className="h-4 w-4" strokeWidth={1.75} />
            {t('settings.darkMode')}
          </Button>
        </div>
      </section>

      {/* Storage Section */}
      <section
        aria-label={t('settings.storageTitle')}
        className="p-6 flex flex-col gap-5"
        style={{
          backgroundColor: 'var(--bg-surface)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-card)',
        }}
      >
        <div className="flex items-center gap-2">
          <HardDrive className="h-5 w-5" style={{ color: 'var(--accent-solid)' }} strokeWidth={1.75} />
          <h2 className="text-base font-semibold m-0">{t('settings.storageTitle')}</h2>
        </div>

        {loadingStorage ? (
          <div className="py-6 flex justify-center">
            <Spinner />
          </div>
        ) : storageError && !storageStats ? (
          <div
            role="alert"
            data-testid="settings-storage-error"
            className="px-3.5 py-2.5 flex items-center justify-between gap-3 text-xs font-medium"
            style={{
              backgroundColor: 'var(--status-danger-bg)',
              color: 'var(--status-danger-fg)',
              borderRadius: 'var(--radius-control)',
            }}
          >
            <div className="flex items-center gap-2 min-w-0">
              <AlertTriangle className="h-4 w-4 shrink-0" strokeWidth={1.75} />
              <span>{storageError}</span>
            </div>
            <Button size="sm" variant="secondary" onClick={() => void loadStorage(false)}>
              {t('common.retry')}
            </Button>
          </div>
        ) : !storageStats ? (
          <div className="flex items-center justify-between gap-3">
            <p className="text-xs m-0" style={{ color: 'var(--text-muted)' }}>
              {t('settings.storageUnavailable')}
            </p>
            <Button size="sm" variant="secondary" onClick={() => void loadStorage(false)}>
              {t('common.retry')}
            </Button>
          </div>
        ) : (
          <div className="flex flex-col gap-5">
            {storageError && (
              <div
                role="alert"
                data-testid="settings-storage-error"
                className="px-3.5 py-2.5 flex items-center justify-between gap-3 text-xs font-medium"
                style={{
                  backgroundColor: 'var(--status-danger-bg)',
                  color: 'var(--status-danger-fg)',
                  borderRadius: 'var(--radius-control)',
                }}
              >
                <div className="flex items-center gap-2 min-w-0">
                  <AlertTriangle className="h-4 w-4 shrink-0" strokeWidth={1.75} />
                  <span>{storageError}</span>
                </div>
                <Button size="sm" variant="secondary" onClick={() => void loadStorage(false)}>
                  {t('common.retry')}
                </Button>
              </div>
            )}
            {/* Missing blobs integrity alert */}
            {missingBlobsCount > 0 && (
              <div
                role="alert"
                data-testid="missing-blobs-banner"
                className="p-3.5 flex items-center gap-2.5 text-xs font-medium"
                style={{
                  backgroundColor: 'var(--status-danger-bg)',
                  color: 'var(--status-danger-fg)',
                  borderRadius: 'var(--radius-control)',
                }}
              >
                <AlertTriangle className="h-4 w-4 shrink-0" strokeWidth={1.75} />
                <span>
                  {missingBlobsCount === 1
                    ? t('settings.missingBlobsWarningSingular')
                    : t('settings.missingBlobsWarningPlural', { count: missingBlobsCount })}
                </span>
              </div>
            )}

            {/* Over-quota warning ONLY (no remediation advice) */}
            {storageStats.files.over_quota && (
              <div
                role="alert"
                data-testid="over-quota-banner"
                className="p-3.5 flex items-center gap-2.5 text-xs font-medium"
                style={{
                  backgroundColor: 'var(--status-warning-bg)',
                  color: 'var(--status-warning-fg)',
                  borderRadius: 'var(--radius-control)',
                }}
              >
                <AlertTriangle className="h-4 w-4 shrink-0" strokeWidth={1.75} />
                <span>{t('settings.overQuotaWarning')}</span>
              </div>
            )}

            {/* Files quota summary */}
            <div className="flex flex-col gap-2.5">
              <div className="flex items-center justify-between gap-2 flex-wrap">
                <span className="text-sm font-medium" style={{ color: 'var(--text-primary)' }}>
                  {t('settings.filesLabel')}
                </span>
                {storageStats.files.uploads_disabled && (
                  <Badge tone="neutral">{t('settings.uploadsDisabled')}</Badge>
                )}
              </div>

              <div
                className="h-2.5 w-full overflow-hidden"
                style={{
                  backgroundColor: 'var(--bg-subtle)',
                  borderRadius: 'var(--radius-pill)',
                }}
              >
                <div
                  className="h-full transition-all"
                  style={{
                    width: `${fileUsagePercent}%`,
                    backgroundColor: storageStats.files.over_quota
                      ? 'var(--status-warning-fg)'
                      : 'var(--accent-solid)',
                    borderRadius: 'var(--radius-pill)',
                  }}
                />
              </div>

              <div className="grid grid-cols-3 gap-3 text-xs">
                <div
                  className="p-3 flex flex-col gap-0.5"
                  style={{ backgroundColor: 'var(--bg-canvas)', borderRadius: 'var(--radius-control)' }}
                >
                  <span style={{ color: 'var(--text-muted)' }}>{t('settings.quotaMax')}</span>
                  <strong className="tabular-nums">{formatStorageSize(storageStats.files.max_bytes)}</strong>
                </div>
                <div
                  className="p-3 flex flex-col gap-0.5"
                  style={{ backgroundColor: 'var(--bg-canvas)', borderRadius: 'var(--radius-control)' }}
                >
                  <span style={{ color: 'var(--text-muted)' }}>{t('settings.quotaUsed')}</span>
                  <strong className="tabular-nums">{formatStorageSize(storageStats.files.used_bytes)}</strong>
                </div>
                <div
                  className="p-3 flex flex-col gap-0.5"
                  style={{ backgroundColor: 'var(--bg-canvas)', borderRadius: 'var(--radius-control)' }}
                >
                  <span style={{ color: 'var(--text-muted)' }}>{t('settings.quotaRemaining')}</span>
                  <strong className="tabular-nums">{formatStorageSize(storageStats.files.remaining_bytes)}</strong>
                </div>
              </div>

              {/* 4-Category Breakdown */}
              <div className="grid grid-cols-2 sm:grid-cols-4 gap-2.5 pt-1 text-xs">
                {[
                  { id: 'images', label: t('settings.categoryImages'), bytes: storageStats.categories.images_bytes },
                  { id: 'videos', label: t('settings.categoryVideos'), bytes: storageStats.categories.videos_bytes },
                  { id: 'text', label: t('settings.categoryText'), bytes: storageStats.categories.text_bytes },
                  { id: 'other', label: t('settings.categoryOther'), bytes: storageStats.categories.other_bytes },
                ].map((cat) => (
                  <div
                    key={cat.id}
                    className="px-3 py-2 flex items-center justify-between gap-2"
                    style={{
                      backgroundColor: 'var(--bg-subtle)',
                      borderRadius: 'var(--radius-control)',
                    }}
                  >
                    <span style={{ color: 'var(--text-secondary)' }}>{cat.label}</span>
                    <span className="font-semibold tabular-nums" style={{ color: 'var(--text-primary)' }}>
                      {formatStorageSize(cat.bytes)}
                    </span>
                  </div>
                ))}
              </div>
            </div>

            {/* Thumbnails Storage */}
            <div
              className="pt-4 flex flex-col gap-3"
              style={{ borderTop: '1px solid var(--border-subtle)' }}
            >
              <div className="flex items-center justify-between gap-3 flex-wrap">
                <div className="flex items-center gap-2 flex-wrap">
                  <span className="text-sm font-medium" style={{ color: 'var(--text-primary)' }}>
                    {t('settings.thumbnailsLabel')}
                  </span>
                  {storageStats.thumbnails.disabled && (
                    <Badge tone="neutral">{t('settings.thumbnailsDisabled')}</Badge>
                  )}
                  {!storageStats.thumbnails.disabled && storageStats.thumbnails.threshold_reached && (
                    <Badge tone="neutral">
                      {t('settings.thumbnailsThresholdReached', {
                        percent: storageStats.thumbnails.threshold_percent,
                      })}
                    </Badge>
                  )}
                </div>

                {!storageStats.thumbnails.disabled && (
                  <Button
                    size="sm"
                    variant="secondary"
                    onClick={() => setConfirmClearThumbs(true)}
                  >
                    <Sparkles className="h-3.5 w-3.5" strokeWidth={1.75} />
                    {t('settings.clearThumbnails')}
                  </Button>
                )}
              </div>

              {!storageStats.thumbnails.disabled && (
                <>
                  <div
                    className="h-2 w-full overflow-hidden"
                    style={{
                      backgroundColor: 'var(--bg-subtle)',
                      borderRadius: 'var(--radius-pill)',
                    }}
                  >
                    <div
                      className="h-full transition-all"
                      style={{
                        width: `${thumbUsagePercent}%`,
                        backgroundColor: 'var(--accent-solid)',
                        borderRadius: 'var(--radius-pill)',
                      }}
                    />
                  </div>
                  <div className="grid grid-cols-3 gap-3 text-xs">
                    <div
                      className="p-2.5 flex flex-col gap-0.5"
                      style={{ backgroundColor: 'var(--bg-canvas)', borderRadius: 'var(--radius-control)' }}
                    >
                      <span style={{ color: 'var(--text-muted)' }}>{t('settings.quotaMax')}</span>
                      <strong className="tabular-nums">{formatStorageSize(storageStats.thumbnails.max_bytes)}</strong>
                    </div>
                    <div
                      className="p-2.5 flex flex-col gap-0.5"
                      style={{ backgroundColor: 'var(--bg-canvas)', borderRadius: 'var(--radius-control)' }}
                    >
                      <span style={{ color: 'var(--text-muted)' }}>{t('settings.quotaUsed')}</span>
                      <strong className="tabular-nums">{formatStorageSize(storageStats.thumbnails.used_bytes)}</strong>
                    </div>
                    <div
                      className="p-2.5 flex flex-col gap-0.5"
                      style={{ backgroundColor: 'var(--bg-canvas)', borderRadius: 'var(--radius-control)' }}
                    >
                      <span style={{ color: 'var(--text-muted)' }}>{t('settings.quotaRemaining')}</span>
                      <strong className="tabular-nums">
                        {formatStorageSize(storageStats.thumbnails.remaining_bytes)}
                      </strong>
                    </div>
                  </div>
                </>
              )}
            </div>
          </div>
        )}
      </section>

      {/* Language & Time Section */}
      <section
        aria-label={t('settings.languageAndTimeTitle')}
        className="p-6 flex flex-col gap-4"
        style={{
          backgroundColor: 'var(--bg-surface)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-card)',
        }}
      >
        <div className="flex items-center gap-2">
          <Globe className="h-5 w-5" style={{ color: 'var(--accent-solid)' }} strokeWidth={1.75} />
          <h2 className="text-base font-semibold m-0">{t('settings.languageAndTimeTitle')}</h2>
        </div>

        <form onSubmit={(e) => void handleSaveRegionalPreferences(e)} className="grid grid-cols-1 sm:grid-cols-2 gap-4">
          <div className="flex flex-col gap-1.5">
            <label htmlFor="pref-locale" className="text-xs font-medium" style={{ color: 'var(--text-secondary)' }}>
              {t('settings.languageLabel')}
            </label>
            <select
              id="pref-locale"
              value={locale}
              onChange={(e) => setLocale(normalizeLocale(e.target.value))}
              style={{
                backgroundColor: 'var(--bg-canvas)',
                color: 'var(--text-primary)',
                border: '1px solid var(--border-subtle)',
                borderRadius: 'var(--radius-control)',
              }}
              className="h-10 px-3 text-sm outline-none cursor-pointer"
            >
              {LOCALE_OPTIONS.map((opt) => (
                <option key={opt.code} value={opt.code}>
                  {opt.label}
                </option>
              ))}
            </select>
          </div>

          <div className="flex flex-col gap-1.5">
            <span className="text-xs font-medium" style={{ color: 'var(--text-secondary)' }}>
              {t('settings.timeFormatLabel')}
            </span>
            <div className="flex items-center gap-2 h-10">
              <Button
                type="button"
                size="sm"
                variant={timeFormat === '12h' ? 'primary' : 'secondary'}
                aria-pressed={timeFormat === '12h'}
                onClick={() => setTimeFormat('12h')}
                className="flex-1 h-10"
              >
                {t('settings.timeFormat12h')}
              </Button>
              <Button
                type="button"
                size="sm"
                variant={timeFormat === '24h' ? 'primary' : 'secondary'}
                aria-pressed={timeFormat === '24h'}
                onClick={() => setTimeFormat('24h')}
                className="flex-1 h-10"
              >
                {t('settings.timeFormat24h')}
              </Button>
            </div>
          </div>

          <div className="flex flex-col gap-1.5 sm:col-span-2">
            <label htmlFor="pref-timezone" className="text-xs font-medium" style={{ color: 'var(--text-secondary)' }}>
              {t('settings.timezoneLabel')}
            </label>
            <select
              id="pref-timezone"
              value={timezoneOffsetMin}
              onChange={(e) => setTimezoneOffsetMin(Number(e.target.value))}
              style={{
                backgroundColor: 'var(--bg-canvas)',
                color: 'var(--text-primary)',
                border: '1px solid var(--border-subtle)',
                borderRadius: 'var(--radius-control)',
              }}
              className="h-10 px-3 text-sm outline-none cursor-pointer"
            >
              {gmtOffsetOptions.map((opt) => (
                <option key={opt.offsetMin} value={opt.offsetMin}>
                  {opt.label}
                </option>
              ))}
            </select>
          </div>

          <div className="sm:col-span-2 flex justify-end">
            <Button type="submit" loading={savingRegionalPrefs}>
              {t('settings.savePreferences')}
            </Button>
          </div>
        </form>
      </section>

      {/* Dedicated Trash Section */}
      <section
        aria-label={t('settings.trashSectionTitle')}
        className="p-6 flex flex-col gap-4"
        style={{
          backgroundColor: 'var(--bg-surface)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-card)',
        }}
      >
        <div className="flex flex-col gap-1">
          <div className="flex items-center gap-2">
            <Trash2 className="h-5 w-5" style={{ color: 'var(--accent-solid)' }} strokeWidth={1.75} />
            <h2 className="text-base font-semibold m-0">{t('settings.trashSectionTitle')}</h2>
          </div>
          <p className="text-xs m-0" style={{ color: 'var(--text-secondary)' }}>
            {t('settings.trashSectionDesc')}
          </p>
        </div>

        <form onSubmit={(e) => void handleSaveTrashRetention(e)} className="flex flex-col sm:flex-row sm:items-end gap-4">
          <div className="flex-1 max-w-xs">
            <Input
              id="pref-trash-days"
              label={t('settings.trashRetentionLabel')}
              type="number"
              min={1}
              max={3650}
              value={trashDays}
              onChange={(e) => setTrashDays(e.target.value)}
            />
          </div>
          <div className="flex justify-end sm:ml-auto">
            <Button type="submit" loading={savingTrash}>
              {t('common.saveChanges')}
            </Button>
          </div>
        </form>
      </section>

      {/* Credentials Section */}
      <section
        className="p-6 flex flex-col gap-4"
        style={{
          backgroundColor: 'var(--bg-surface)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-card)',
        }}
      >
        <div className="flex items-center gap-2">
          <ShieldCheck className="h-5 w-5" style={{ color: 'var(--accent-solid)' }} strokeWidth={1.75} />
          <h2 className="text-base font-semibold m-0">{t('settings.accountSecurityTitle')}</h2>
        </div>

        <form onSubmit={(e) => void handleUpdateCredentials(e)} className="grid grid-cols-1 sm:grid-cols-2 gap-4" noValidate>
          <Input
            label={t('settings.usernameLabel')}
            value={newUsername}
            onChange={(e) => setNewUsername(e.target.value)}
          />
          <Input
            label={t('settings.currentPasswordLabel')}
            type="password"
            value={currentPassword}
            onChange={(e) => setCurrentPassword(e.target.value)}
            required
          />
          <Input
            label={t('settings.newPasswordOptionalLabel')}
            type="password"
            value={newPassword}
            onChange={(e) => setNewPassword(e.target.value)}
            hint={t('auth.passwordHint')}
          />
          <Input
            label={t('settings.confirmNewPasswordLabel')}
            type="password"
            value={confirmPassword}
            onChange={(e) => setConfirmPassword(e.target.value)}
          />

          {credError && (
            <div
              role="alert"
              className="sm:col-span-2 px-3.5 py-2.5 text-xs font-medium"
              style={{
                backgroundColor: 'var(--status-danger-bg)',
                color: 'var(--status-danger-fg)',
                borderRadius: 'var(--radius-control)',
              }}
            >
              {credError}
            </div>
          )}

          <div className="sm:col-span-2 flex justify-end">
            <Button type="submit" loading={savingCreds}>
              {t('settings.updateCredentials')}
            </Button>
          </div>
        </form>
      </section>

      {/* Active Sessions Section */}
      <section
        className="p-6 flex flex-col gap-4"
        style={{
          backgroundColor: 'var(--bg-surface)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-card)',
        }}
      >
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 className="text-base font-semibold m-0">{t('settings.activeSessionsTitle')}</h2>
            <p className="text-xs mt-1 mb-0" style={{ color: 'var(--text-secondary)' }}>
              {t('settings.activeSessionsDesc')}
            </p>
          </div>
          {sessions.length > 1 && (
            <Button variant="danger-ghost" size="sm" onClick={() => void handleRevokeOthers()}>
              {t('settings.revokeOtherSessions')}
            </Button>
          )}
        </div>

        {loadingSessions ? (
          <div className="py-6 flex justify-center">
            <Spinner />
          </div>
        ) : (
          <div className="flex flex-col divide-y" style={{ borderColor: 'var(--border-subtle)' }}>
            {sessions.map((s) => {
              const deviceLabel =
                s.device_name || (s.client_type === 'mobile' ? t('settings.mobileDevice') : t('settings.webBrowser'));
              return (
                <div
                  key={s.id}
                  className="py-3 flex items-center justify-between gap-3"
                  style={{ borderColor: 'var(--border-subtle)' }}
                >
                  <div className="flex items-center gap-3 min-w-0">
                    <div
                      className="h-9 w-9 rounded-xl flex items-center justify-center shrink-0"
                      style={{ backgroundColor: 'var(--bg-subtle)', color: 'var(--accent-solid)' }}
                    >
                      {s.client_type === 'mobile' ? (
                        <Smartphone className="h-4 w-4" strokeWidth={1.75} />
                      ) : (
                        <Monitor className="h-4 w-4" strokeWidth={1.75} />
                      )}
                    </div>
                    <div className="min-w-0">
                      <div className="flex items-center gap-2 flex-wrap">
                        <span className="text-sm font-medium truncate">{deviceLabel}</span>
                        {s.is_current && <Badge tone="success">{t('settings.currentSession')}</Badge>}
                      </div>
                      <p className="text-xs m-0 mt-0.5" style={{ color: 'var(--text-muted)' }}>
                        {t('settings.sessionMeta', {
                          ip: s.ip_address || 'local',
                          date: formatDateTime(s.last_used_at, prefs),
                        })}
                      </p>
                    </div>
                  </div>

                  {!s.is_current && (
                    <Button
                      variant="danger-ghost"
                      size="sm"
                      aria-label={t('settings.revokeSessionAria', { device: s.device_name || s.id })}
                      onClick={() => void handleRevokeSession(s.id)}
                    >
                      <Trash2 className="h-3.5 w-3.5" strokeWidth={1.75} />
                      {t('settings.revoke')}
                    </Button>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </section>

      {/* About Nexxa Section */}
      <section
        className="p-6 flex flex-col gap-4"
        style={{
          backgroundColor: 'var(--bg-surface)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-card)',
        }}
      >
        <div className="flex items-start gap-3">
          <div
            className="h-9 w-9 rounded-xl flex items-center justify-center shrink-0"
            style={{ backgroundColor: 'var(--bg-subtle)', color: 'var(--accent-solid)' }}
          >
            <Info className="h-4 w-4" strokeWidth={1.75} />
          </div>
          <div>
            <h2 className="text-base font-semibold m-0">{t('settings.aboutTitle')}</h2>
            <p className="text-xs mt-1 mb-0" style={{ color: 'var(--text-secondary)' }}>
              {t('settings.aboutDesc')}
            </p>
          </div>
        </div>

        <dl className="grid grid-cols-1 sm:grid-cols-2 gap-3 m-0">
          <div
            className="p-3 flex flex-col gap-1"
            style={{
              backgroundColor: 'var(--bg-subtle)',
              borderRadius: 'var(--radius-control)',
            }}
          >
            <dt className="text-xs" style={{ color: 'var(--text-muted)' }}>
              {t('settings.aboutVersion')}
            </dt>
            <dd className="text-sm font-medium m-0" style={{ color: 'var(--text-primary)' }}>
              {PROJECT_META.name} {PROJECT_META.version}
            </dd>
          </div>

          <div
            className="p-3 flex flex-col gap-1"
            style={{
              backgroundColor: 'var(--bg-subtle)',
              borderRadius: 'var(--radius-control)',
            }}
          >
            <dt className="text-xs" style={{ color: 'var(--text-muted)' }}>
              {t('settings.aboutLicense')}
            </dt>
            <dd className="text-sm font-medium m-0" style={{ color: 'var(--text-primary)' }}>
              {PROJECT_META.license}
            </dd>
          </div>

          <div
            className="p-3 flex flex-col gap-1"
            style={{
              backgroundColor: 'var(--bg-subtle)',
              borderRadius: 'var(--radius-control)',
            }}
          >
            <dt className="text-xs" style={{ color: 'var(--text-muted)' }}>
              {t('settings.aboutAuthor')}
            </dt>
            <dd className="text-sm font-medium m-0" style={{ color: 'var(--text-primary)' }}>
              {PROJECT_META.author}
            </dd>
          </div>

          <div
            className="p-3 flex flex-col gap-1"
            style={{
              backgroundColor: 'var(--bg-subtle)',
              borderRadius: 'var(--radius-control)',
            }}
          >
            <dt className="text-xs" style={{ color: 'var(--text-muted)' }}>
              {t('settings.aboutContact')}
            </dt>
            <dd className="text-sm font-medium m-0 truncate">
              <a
                href={`mailto:${PROJECT_META.email}`}
                className="inline-flex items-center gap-1.5 hover:underline"
                style={{ color: 'var(--accent-on-surface)' }}
              >
                <Mail className="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} />
                <span className="truncate">{PROJECT_META.email}</span>
              </a>
            </dd>
          </div>

          <div
            className="p-3 sm:col-span-2 flex flex-col gap-1"
            style={{
              backgroundColor: 'var(--bg-subtle)',
              borderRadius: 'var(--radius-control)',
            }}
          >
            <dt className="text-xs" style={{ color: 'var(--text-muted)' }}>
              {t('settings.aboutRepository')}
            </dt>
            <dd className="text-sm font-medium m-0 truncate">
              <a
                href={PROJECT_META.repoUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1.5 hover:underline"
                style={{ color: 'var(--accent-on-surface)' }}
              >
                <span className="truncate">{PROJECT_META.repoUrl}</span>
                <ExternalLink className="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} />
              </a>
            </dd>
          </div>
        </dl>
      </section>

      {/* Confirm Clear Thumbnails Modal */}
      <Modal
        open={confirmClearThumbs}
        onClose={() => setConfirmClearThumbs(false)}
        title={t('settings.clearThumbnailsModalTitle')}
        description={t('settings.clearThumbnailsModalDesc')}
      >
        <div className="flex justify-end gap-2 pt-2">
          <Button variant="secondary" onClick={() => setConfirmClearThumbs(false)}>
            {t('common.cancel')}
          </Button>
          <Button variant="danger" loading={clearingThumbs} onClick={() => void handleClearThumbnails()}>
            {t('settings.clearThumbnails')}
          </Button>
        </div>
      </Modal>
    </div>
  );
}
