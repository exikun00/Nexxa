import React, { useEffect, useState } from 'react';
import { useParams } from 'react-router-dom';
import { Lock, Download, FolderArchive, AlertCircle } from 'lucide-react';
import { apiClient, ApiError } from '../../api/apiClient';
import { useI18n } from '../../i18n';
import { NxaLogo } from '../../components/ui/NxaLogo';
import { Button } from '../../components/ui/Button';
import { Input } from '../../components/ui/Input';
import { Badge, Spinner } from '../../components/ui/Badge';
import { FileTypeIcon } from '../../components/icons/FileTypeIcon';
import { getHumanFileTypeLabel } from '../../components/icons/fileTypeCatalog';
import { formatBytes } from '../files/filesApi';
import { formatDateTime } from '../../utils/formatDate';
import {
  THEME_OPTIONS,
  type PublicShareInfo,
  type ThemeColor,
  type ThemeMode,
  type UnlockShareResponse,
} from '../../types/api';

const DARK_SIDEBAR_HEX: Record<ThemeColor, string> = {
  rose: '#161418',
  sakura: '#16141A',
  mint: '#141918',
  sky: '#14191D',
  periwinkle: '#151821',
};

function isValidThemeColor(value: unknown): value is ThemeColor {
  return typeof value === 'string' && THEME_OPTIONS.some((opt) => opt.id === value);
}

function isValidThemeMode(value: unknown): value is ThemeMode {
  return value === 'light' || value === 'dark';
}

export function PublicSharePage() {
  const { token } = useParams<{ token: string }>();
  const { t, locale, language } = useI18n();

  const [share, setShare] = useState<PublicShareInfo | null>(null);
  const [unlocked, setUnlocked] = useState(false);
  const [password, setPassword] = useState('');
  const [loading, setLoading] = useState(true);
  const [unlocking, setUnlocking] = useState(false);
  const [fatalError, setFatalError] = useState<string | null>(null);
  const [unlockError, setUnlockError] = useState<string | null>(null);

  const [liveThemeColor, setLiveThemeColor] = useState<ThemeColor | undefined>(undefined);
  const [liveThemeMode, setLiveThemeMode] = useState<ThemeMode | undefined>(undefined);

  useEffect(() => {
    if (!token) return;
    let active = true;
    setLoading(true);
    setFatalError(null);
    setUnlocked(false);

    apiClient
      .get<PublicShareInfo>(`/public/shares/${token}`, { skipAuthRefresh: true })
      .then((info) => {
        if (!active) return;
        setShare(info);
        if (isValidThemeColor(info.theme_color)) setLiveThemeColor(info.theme_color);
        if (isValidThemeMode(info.theme_mode)) setLiveThemeMode(info.theme_mode);
      })
      .catch((err) => {
        if (!active) return;
        if (err instanceof ApiError && err.status === 410) {
          setFatalError(t('shares.publicExpiredError'));
        } else {
          setFatalError(t('shares.publicUnavailableError'));
        }
      })
      .finally(() => {
        if (active) setLoading(false);
      });

    return () => {
      active = false;
    };
  }, [token, t]);

  // Apply the share owner's configured palette and light/dark mode using standard data-theme / data-mode attributes.
  useEffect(() => {
    if (!liveThemeColor && !liveThemeMode) return;
    const root = document.documentElement;
    const prevTheme = root.getAttribute('data-theme');
    const prevMode = root.getAttribute('data-mode');
    const meta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
    const prevMeta = meta?.content ?? null;

    const effectiveColor = liveThemeColor ?? (isValidThemeColor(prevTheme) ? prevTheme : 'periwinkle');
    const effectiveMode = liveThemeMode ?? (isValidThemeMode(prevMode) ? prevMode : 'light');

    root.setAttribute('data-theme', effectiveColor);
    root.setAttribute('data-mode', effectiveMode);

    if (meta) {
      const opt = THEME_OPTIONS.find((t) => t.id === effectiveColor);
      meta.content = effectiveMode === 'dark' ? DARK_SIDEBAR_HEX[effectiveColor] : (opt?.hex ?? '#DFE7FD');
    }

    return () => {
      if (prevTheme) {
        root.setAttribute('data-theme', prevTheme);
      }
      if (prevMode) {
        root.setAttribute('data-mode', prevMode);
      }
      if (meta && prevMeta !== null) {
        meta.content = prevMeta;
      }
    };
  }, [liveThemeColor, liveThemeMode]);

  const hasShare = Boolean(share);

  // Real-time public SSE stream: updates owner theme instantaneously and reflects share revocation live.
  useEffect(() => {
    if (!token || !hasShare || fatalError || typeof EventSource === 'undefined') return;

    const es = new EventSource(`/api/v1/public/shares/${encodeURIComponent(token)}/events`);

    const onThemeUpdated = (event: MessageEvent<string>) => {
      try {
        const parsed = JSON.parse(event.data) as { theme_color?: unknown; theme_mode?: unknown };
        if (isValidThemeColor(parsed.theme_color)) {
          setLiveThemeColor(parsed.theme_color);
        }
        if (isValidThemeMode(parsed.theme_mode)) {
          setLiveThemeMode(parsed.theme_mode);
        }
      } catch {
        // Ignore malformed SSE event payload
      }
    };

    const onShareRevoked = () => {
      setShare(null);
      setFatalError(t('shares.publicRevokedLiveError'));
      es.close();
    };

    es.addEventListener('theme.updated', onThemeUpdated as EventListener);
    es.addEventListener('share.revoked', onShareRevoked as EventListener);

    return () => {
      es.removeEventListener('theme.updated', onThemeUpdated as EventListener);
      es.removeEventListener('share.revoked', onShareRevoked as EventListener);
      es.close();
    };
  }, [token, hasShare, fatalError, t]);

  const handleUnlock = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!token || !password) return;
    setUnlockError(null);
    setUnlocking(true);
    try {
      const res = await apiClient.post<UnlockShareResponse>(
        `/public/shares/${token}/unlock`,
        { password },
        { skipAuthRefresh: true }
      );
      setUnlocked(true);
      setShare(res.share);
      if (isValidThemeColor(res.share.theme_color)) setLiveThemeColor(res.share.theme_color);
      if (isValidThemeMode(res.share.theme_mode)) setLiveThemeMode(res.share.theme_mode);
      setPassword('');
    } catch (err) {
      if (err instanceof ApiError) {
        setUnlockError(err.message);
      } else {
        setUnlockError(t('shares.publicUnlockError'));
      }
    } finally {
      setUnlocking(false);
    }
  };

  const isUnlocked = share != null && (!share.requires_password || unlocked);

  const handleDownload = () => {
    if (!token) return;
    // Relies on the HttpOnly cookie `nexxa_share_unlock` issued by POST /public/shares/{token}/unlock
    // so the unlock JWT is never leaked in URLs, logs, or browser history.
    const downloadUrl = `/api/v1/public/shares/${encodeURIComponent(token)}/download`;
    const anchor = document.createElement('a');
    anchor.href = downloadUrl;
    anchor.setAttribute('download', '');
    anchor.rel = 'noopener noreferrer';
    anchor.style.display = 'none';
    document.body.appendChild(anchor);
    anchor.click();
    anchor.remove();
  };

  return (
    <div
      className="min-h-screen flex flex-col items-center justify-center p-4"
      style={{ backgroundColor: 'var(--bg-canvas)' }}
    >
      <div
        className="w-full max-w-md p-7 flex flex-col gap-6"
        style={{
          backgroundColor: 'var(--bg-surface)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-modal)',
          boxShadow: 'var(--shadow-md)',
        }}
      >
        <div className="flex flex-col items-center gap-2 text-center">
          <NxaLogo className="h-9 w-auto" />
          <span className="text-xs font-medium" style={{ color: 'var(--text-muted)' }}>
            {t('shares.publicSecureDownload')}
          </span>
        </div>

        {loading ? (
          <div className="py-10 flex justify-center">
            <Spinner size="lg" />
          </div>
        ) : fatalError || !share ? (
          <div className="flex flex-col items-center text-center gap-3 py-4">
            <div
              className="h-12 w-12 rounded-2xl flex items-center justify-center"
              style={{ backgroundColor: 'var(--status-danger-bg)', color: 'var(--status-danger-fg)' }}
            >
              <AlertCircle className="h-6 w-6" strokeWidth={1.75} />
            </div>
            <h1 className="text-lg font-semibold m-0">{t('shares.publicUnavailableTitle')}</h1>
            <p role="alert" className="text-sm m-0" style={{ color: 'var(--text-secondary)' }}>
              {fatalError}
            </p>
          </div>
        ) : !isUnlocked ? (
          <form onSubmit={(e) => void handleUnlock(e)} className="flex flex-col gap-4" noValidate>
            <div className="flex flex-col items-center text-center gap-2">
              <div
                className="h-12 w-12 rounded-2xl flex items-center justify-center"
                style={{ backgroundColor: 'var(--accent-surface)', color: 'var(--accent-on-surface)' }}
              >
                <Lock className="h-6 w-6" strokeWidth={1.75} />
              </div>
              <h1 className="text-lg font-semibold m-0">{t('shares.publicProtectedTitle')}</h1>
              <p className="text-xs m-0" style={{ color: 'var(--text-secondary)' }}>
                {share.target_type === 'folder'
                  ? t('shares.publicProtectedDescFolder')
                  : t('shares.publicProtectedDescFile')}
              </p>
            </div>

            <Input
              label={t('auth.password')}
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder={t('shares.publicPasswordPlaceholder')}
              autoFocus
              required
            />

            {unlockError && (
              <div
                role="alert"
                className="px-3.5 py-2.5 text-xs font-medium"
                style={{
                  backgroundColor: 'var(--status-danger-bg)',
                  color: 'var(--status-danger-fg)',
                  borderRadius: 'var(--radius-control)',
                }}
              >
                {unlockError}
              </div>
            )}

            <Button type="submit" loading={unlocking} className="w-full">
              {t('shares.publicUnlock')}
            </Button>
          </form>
        ) : (
          <div className="flex flex-col items-center text-center gap-4">
            <div
              className="h-16 w-16 rounded-2xl flex items-center justify-center"
              style={{ backgroundColor: 'var(--accent-surface)', color: 'var(--accent-on-surface)' }}
            >
              {share.target_type === 'folder' ? (
                <FolderArchive className="h-7 w-7" strokeWidth={1.75} />
              ) : (
                <FileTypeIcon filename={share.name || ''} mimeType={share.mime_type} size="md" selected />
              )}
            </div>

            <div className="flex flex-col gap-1">
              <h1 className="text-lg font-semibold m-0 break-all">{share.name}</h1>
              <p className="text-xs m-0" style={{ color: 'var(--text-secondary)' }}>
                {share.target_type === 'folder'
                  ? t('shares.publicFolderSummary', {
                      count: share.file_count ?? 0,
                      size: formatBytes(share.size_bytes),
                    })
                  : `${formatBytes(share.size_bytes)} · ${getHumanFileTypeLabel(share.name || '', share.mime_type, undefined, language)}`}
              </p>
            </div>

            <div className="flex items-center justify-center gap-2 flex-wrap">
              {share.remaining_downloads != null && (
                <Badge tone="neutral">
                  {t('shares.publicRemainingDownloads', { count: share.remaining_downloads })}
                </Badge>
              )}
              {share.expires_at && (
                <Badge tone="neutral">
                  {t('shares.expiresLabel', { date: formatDateTime(share.expires_at, { locale }) })}
                </Badge>
              )}
            </div>

            <Button size="lg" className="w-full" onClick={handleDownload}>
              <Download className="h-4 w-4" strokeWidth={1.75} />
              {share.target_type === 'folder'
                ? t('shares.publicDownloadFolder')
                : t('shares.publicDownloadFile')}
            </Button>
          </div>
        )}
      </div>
    </div>
  );
}
