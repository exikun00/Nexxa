import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Copy, Check, Eye, EyeOff, Lock, Unlock, Trash2, Link2, Ban, AlertTriangle } from 'lucide-react';
import { apiClient, ApiError } from '../../api/apiClient';
import { usePreferences } from '../../hooks/useAuth';
import { useI18n } from '../../i18n';
import { useToast } from '../../components/ui/Toast';
import { Modal } from '../../components/ui/Modal';
import { Input } from '../../components/ui/Input';
import { Button } from '../../components/ui/Button';
import { Badge, Spinner } from '../../components/ui/Badge';
import { dateTimeInputToIso, formatDateTime } from '../../utils/formatDate';
import { copyTextToClipboard } from '../../utils/clipboard';
import type { ShareLink } from '../../types/api';

interface CreateShareModalProps {
  target: { type: 'file' | 'folder'; id: string; name: string } | null;
  onClose: () => void;
  onCreated?: (link: ShareLink) => void;
}

export function CreateShareModal({ target, onClose, onCreated }: CreateShareModalProps) {
  const { notify } = useToast();
  const prefs = usePreferences();
  const { t } = useI18n();

  const [existingLinks, setExistingLinks] = useState<ShareLink[]>([]);
  const [loadingLinks, setLoadingLinks] = useState(false);
  const [linksError, setLinksError] = useState<string | null>(null);
  const [revokingId, setRevokingId] = useState<string | null>(null);
  const [revokingAll, setRevokingAll] = useState(false);
  const linksRequestIdRef = useRef(0);

  const [protectWithPassword, setProtectWithPassword] = useState(false);
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [expiresLocal, setExpiresLocal] = useState('');
  const [maxDownloads, setMaxDownloads] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [createdLink, setCreatedLink] = useState<ShareLink | null>(null);
  const [copiedId, setCopiedId] = useState<string | null>(null);

  const loadExistingLinks = useCallback(
    async (shareTarget: { type: 'file' | 'folder'; id: string }) => {
      const reqId = ++linksRequestIdRef.current;
      setLoadingLinks(true);
      setLinksError(null);
      try {
        const qs = new URLSearchParams({ target_type: shareTarget.type, target_id: shareTarget.id });
        const res = await apiClient.get<{ items: ShareLink[] }>(`/shares?${qs.toString()}`);
        if (reqId !== linksRequestIdRef.current) return;
        setExistingLinks(res.items ?? []);
      } catch (err) {
        if (reqId !== linksRequestIdRef.current) return;
        setLinksError(err instanceof ApiError ? err.message : t('shares.loadError'));
      } finally {
        if (reqId === linksRequestIdRef.current) {
          setLoadingLinks(false);
        }
      }
    },
    [t]
  );

  useEffect(() => {
    if (!target) return;
    setCreatedLink(null);
    setError(null);
    setLinksError(null);
    setExistingLinks([]);
    setCopiedId(null);
    void loadExistingLinks(target);
  }, [target, loadExistingLinks]);

  const resetAndClose = () => {
    linksRequestIdRef.current += 1;
    setProtectWithPassword(false);
    setPassword('');
    setShowPassword(false);
    setExpiresLocal('');
    setMaxDownloads('');
    setError(null);
    setLinksError(null);
    setCreatedLink(null);
    setCopiedId(null);
    setExistingLinks([]);
    onClose();
  };

  const activeLinks = useMemo(
    () => existingLinks.filter((l) => !l.is_revoked),
    [existingLinks]
  );

  if (!target) return null;

  const fullUrlFor = (link: ShareLink) => `${window.location.origin}${link.url}`;

  const handleCopy = async (link: ShareLink) => {
    const ok = await copyTextToClipboard(fullUrlFor(link));
    if (ok) {
      setCopiedId(link.id);
      notify(t('shares.copiedToast'), 'success');
      window.setTimeout(() => {
        setCopiedId((cur) => (cur === link.id ? null : cur));
      }, 2500);
    } else {
      notify(t('shares.copyManualToast'), 'warning');
    }
  };

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);

    if (protectWithPassword && password.length < 4) {
      setError(t('shares.passwordMinError'));
      return;
    }

    const trimmedMaxDownloads = maxDownloads.trim();
    let maxDlNum: number | null = null;
    if (trimmedMaxDownloads !== '') {
      if (!/^\d+$/.test(trimmedMaxDownloads)) {
        setError(t('shares.maxDownloadsError'));
        return;
      }
      const parsed = Number.parseInt(trimmedMaxDownloads, 10);
      if (!Number.isSafeInteger(parsed) || parsed < 1) {
        setError(t('shares.maxDownloadsError'));
        return;
      }
      maxDlNum = parsed;
    }

    let expiresIso: string | null = null;
    if (expiresLocal.trim() !== '') {
      const iso = dateTimeInputToIso(expiresLocal, prefs.timezone_offset_min);
      if (!iso) {
        setError(t('shares.invalidExpirationError'));
        return;
      }
      expiresIso = iso;
    }

    setSubmitting(true);
    try {
      const link = await apiClient.post<ShareLink>('/shares', {
        target_type: target.type,
        target_id: target.id,
        password: protectWithPassword ? password : null,
        expires_at: expiresIso,
        max_downloads: maxDlNum,
      });
      setCreatedLink(link);
      setExistingLinks((prev) => [link, ...prev.filter((l) => l.id !== link.id)]);
      setProtectWithPassword(false);
      setPassword('');
      setExpiresLocal('');
      setMaxDownloads('');
      onCreated?.(link);
      notify(t('shares.linkCreatedToast'), 'success');
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('shares.linkCreateError'));
    } finally {
      setSubmitting(false);
    }
  };

  const handleRevokeOne = async (link: ShareLink) => {
    setRevokingId(link.id);
    try {
      await apiClient.delete(`/shares/${link.id}`);
      setExistingLinks((prev) => prev.map((l) => (l.id === link.id ? { ...l, is_revoked: true } : l)));
      if (createdLink?.id === link.id) {
        setCreatedLink(null);
      }
      notify(t('shares.revokedShortToast'), 'info');
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('shares.revokeShortError'), 'danger');
    } finally {
      setRevokingId(null);
    }
  };

  const handleStopSharingAll = async () => {
    setRevokingAll(true);
    try {
      const qs = new URLSearchParams({ target_type: target.type, target_id: target.id });
      await apiClient.delete(`/shares?${qs.toString()}`);
      setExistingLinks((prev) => prev.map((l) => ({ ...l, is_revoked: true })));
      setCreatedLink(null);
      notify(t('shares.stoppedAllForTarget', { name: target.name }), 'info');
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('shares.revokeAllError'), 'danger');
    } finally {
      setRevokingAll(false);
    }
  };

  return (
    <Modal
      open={Boolean(target)}
      onClose={resetAndClose}
      title={t('shares.createModalTitle', { name: target.name })}
      description={
        target.type === 'folder'
          ? t('shares.createModalDescFolder')
          : t('shares.createModalDescFile')
      }
    >
      <div className="flex flex-col gap-5">
        {/* Highlighted newly generated link */}
        {createdLink && !createdLink.is_revoked && (
          <div
            className="p-3.5 flex flex-col gap-2"
            style={{
              backgroundColor: 'var(--bg-canvas)',
              border: '1px solid var(--accent-solid)',
              borderRadius: 'var(--radius-control)',
            }}
          >
            <label htmlFor="share-created-url" className="text-xs font-semibold" style={{ color: 'var(--text-primary)' }}>
              {t('shares.newlyCreatedLabel')}
            </label>
            <div className="flex items-center gap-2">
              <input
                id="share-created-url"
                readOnly
                value={fullUrlFor(createdLink)}
                onFocus={(e) => e.currentTarget.select()}
                style={{
                  backgroundColor: 'var(--bg-surface)',
                  color: 'var(--text-primary)',
                  border: '1px solid var(--border-strong)',
                  borderRadius: 'var(--radius-control)',
                }}
                className="flex-1 h-9 px-3 text-xs font-mono outline-none select-text"
              />
              <Button size="sm" onClick={() => void handleCopy(createdLink)}>
                {copiedId === createdLink.id ? <Check className="h-4 w-4" /> : <Copy className="h-4 w-4" />}
                {copiedId === createdLink.id ? t('shares.copied') : t('shares.copy')}
              </Button>
            </div>
          </div>
        )}

        {/* Active links referencing this file/folder */}
        <section className="flex flex-col gap-2.5">
          <div className="flex items-center justify-between gap-2 flex-wrap">
            <h3 className="text-xs font-semibold uppercase tracking-wider m-0 flex items-center gap-1.5" style={{ color: 'var(--text-muted)' }}>
              <Link2 className="h-3.5 w-3.5" strokeWidth={1.75} />
              {linksError
                ? t('shares.activeLinksTitle')
                : t('shares.activeLinksCount', { count: activeLinks.length })}
            </h3>
            {!linksError && activeLinks.length > 0 && (
              <Button
                size="sm"
                variant="danger-ghost"
                loading={revokingAll}
                onClick={() => void handleStopSharingAll()}
              >
                <Ban className="h-3.5 w-3.5" strokeWidth={1.75} />
                {t('shares.stopSharing')}
              </Button>
            )}
          </div>

          {loadingLinks ? (
            <div className="py-4 flex justify-center">
              <Spinner />
            </div>
          ) : linksError ? (
            <div
              role="alert"
              data-testid="share-links-error"
              className="px-3.5 py-2.5 flex items-center justify-between gap-3 text-xs font-medium"
              style={{
                backgroundColor: 'var(--status-danger-bg)',
                color: 'var(--status-danger-fg)',
                borderRadius: 'var(--radius-control)',
              }}
            >
              <div className="flex items-center gap-2 min-w-0">
                <AlertTriangle className="h-4 w-4 shrink-0" strokeWidth={1.75} />
                <span>{linksError}</span>
              </div>
              <Button
                size="sm"
                variant="secondary"
                onClick={() => void loadExistingLinks(target)}
              >
                {t('common.retry')}
              </Button>
            </div>
          ) : activeLinks.length === 0 ? (
            <p className="text-xs m-0 py-2" style={{ color: 'var(--text-muted)' }}>
              {t('shares.noActiveLinks')}
            </p>
          ) : (
            <div
              className="max-h-44 overflow-y-auto flex flex-col divide-y"
              style={{
                backgroundColor: 'var(--bg-canvas)',
                border: '1px solid var(--border-subtle)',
                borderRadius: 'var(--radius-control)',
                borderColor: 'var(--border-subtle)',
              }}
            >
              {activeLinks.map((link) => {
                const isCopied = copiedId === link.id;
                return (
                  <div key={link.id} className="p-2.5 flex items-center justify-between gap-2">
                    <div className="min-w-0 flex-1 flex flex-col gap-1">
                      <span
                        className="text-xs font-mono truncate select-text"
                        title={fullUrlFor(link)}
                        style={{ color: 'var(--text-primary)' }}
                      >
                        {fullUrlFor(link)}
                      </span>
                      <div className="flex items-center gap-1.5 flex-wrap text-[11px]" style={{ color: 'var(--text-muted)' }}>
                        {link.has_password ? (
                          <Badge tone="accent">
                            <Lock className="h-2.5 w-2.5" /> {t('shares.withPassword')}
                          </Badge>
                        ) : (
                          <Badge tone="neutral">
                            <Unlock className="h-2.5 w-2.5" /> {t('shares.open')}
                          </Badge>
                        )}
                        <span>
                          {t('shares.downloadsLabel', {
                            count:
                              link.max_downloads != null
                                ? `${link.download_count}/${link.max_downloads}`
                                : link.download_count,
                          })}
                        </span>
                        {link.expires_at && (
                          <span>· {t('shares.expiresLabel', { date: formatDateTime(link.expires_at, prefs) })}</span>
                        )}
                      </div>
                    </div>

                    <div className="flex items-center gap-1 shrink-0">
                      <Button
                        size="sm"
                        variant="secondary"
                        aria-label={t('shares.copyLinkAria', { name: link.token })}
                        onClick={() => void handleCopy(link)}
                      >
                        {isCopied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                      </Button>
                      <Button
                        size="sm"
                        variant="danger-ghost"
                        loading={revokingId === link.id}
                        aria-label={t('shares.deleteLinkAria', { token: link.token })}
                        onClick={() => void handleRevokeOne(link)}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </section>

        {/* Form to create a new share link */}
        <form
          onSubmit={(e) => void handleCreate(e)}
          className="flex flex-col gap-3.5 pt-3"
          style={{ borderTop: '1px solid var(--border-subtle)' }}
          noValidate
        >
          <h3 className="text-xs font-semibold uppercase tracking-wider m-0" style={{ color: 'var(--text-muted)' }}>
            {t('shares.generateNewLink')}
          </h3>

          <label className="flex items-center gap-2.5 text-sm font-medium cursor-pointer">
            <input
              type="checkbox"
              checked={protectWithPassword}
              onChange={(e) => setProtectWithPassword(e.target.checked)}
            />
            <Lock className="h-4 w-4" style={{ color: 'var(--accent-solid)' }} strokeWidth={1.75} />
            <span>{t('shares.protectWithPassword')}</span>
          </label>

          {protectWithPassword && (
            <div className="relative">
              <Input
                label={t('shares.linkPasswordLabel')}
                type={showPassword ? 'text' : 'password'}
                placeholder={t('shares.passwordMinPlaceholder')}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                required
              />
              <button
                type="button"
                aria-label={showPassword ? t('shares.hidePassword') : t('shares.showPassword')}
                onClick={() => setShowPassword((s) => !s)}
                className="absolute right-3 top-8 cursor-pointer bg-transparent border-0"
                style={{ color: 'var(--text-muted)' }}
              >
                {showPassword ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
              </button>
            </div>
          )}

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <Input
              label={t('shares.expirationOptional')}
              type="datetime-local"
              value={expiresLocal}
              onChange={(e) => setExpiresLocal(e.target.value)}
            />
            <Input
              label={t('shares.maxDownloadsOptional')}
              type="number"
              min={1}
              placeholder={t('shares.unlimitedPlaceholder')}
              value={maxDownloads}
              onChange={(e) => setMaxDownloads(e.target.value)}
            />
          </div>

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

          <div className="flex justify-end gap-2 pt-1">
            <Button variant="secondary" onClick={resetAndClose}>
              {t('common.close')}
            </Button>
            <Button type="submit" loading={submitting}>
              {t('shares.generateLink')}
            </Button>
          </div>
        </form>
      </div>
    </Modal>
  );
}
