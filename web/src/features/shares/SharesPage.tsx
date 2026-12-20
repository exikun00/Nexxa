import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Link2, Lock, Unlock, Copy, Trash2, Folder, Settings2, Ban } from 'lucide-react';
import { apiClient, ApiError } from '../../api/apiClient';
import { usePreferences } from '../../hooks/useAuth';
import { useOptionalRealtime } from '../../hooks/useRealtime';
import { useI18n } from '../../i18n';
import { useToast } from '../../components/ui/Toast';
import { Button } from '../../components/ui/Button';
import { Input } from '../../components/ui/Input';
import { Modal } from '../../components/ui/Modal';
import { Badge, EmptyState, Spinner } from '../../components/ui/Badge';
import { FileTypeIcon } from '../../components/icons/FileTypeIcon';
import { DEFAULT_DATE_PREFERENCES, formatDateTime } from '../../utils/formatDate';
import { copyTextToClipboard } from '../../utils/clipboard';
import type { ShareLink } from '../../types/api';

function resolveTimezoneOffsetMin(offsetMin?: number): number {
  if (typeof offsetMin === 'number' && Number.isFinite(offsetMin)) {
    return Math.max(-720, Math.min(840, Math.trunc(offsetMin)));
  }
  return DEFAULT_DATE_PREFERENCES.timezone_offset_min;
}

function isoToDateTimeInput(iso: string | null, offsetMin?: number): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const shifted = new Date(d.getTime() + resolveTimezoneOffsetMin(offsetMin) * 60_000);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${shifted.getUTCFullYear()}-${pad(shifted.getUTCMonth() + 1)}-${pad(shifted.getUTCDate())}T${pad(shifted.getUTCHours())}:${pad(shifted.getUTCMinutes())}`;
}

function dateTimeInputToIso(value: string, offsetMin?: number): string | null {
  const match = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?$/.exec(value.trim());
  if (!match) return null;
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  const hour = Number(match[4]);
  const minute = Number(match[5]);
  const second = match[6] ? Number(match[6]) : 0;

  const utcMs = Date.UTC(year, month - 1, day, hour, minute, second);
  const check = new Date(utcMs);
  if (
    Number.isNaN(utcMs) ||
    check.getUTCFullYear() !== year ||
    check.getUTCMonth() !== month - 1 ||
    check.getUTCDate() !== day ||
    check.getUTCHours() !== hour ||
    check.getUTCMinutes() !== minute ||
    check.getUTCSeconds() !== second
  ) {
    return null;
  }

  return new Date(utcMs - resolveTimezoneOffsetMin(offsetMin) * 60_000).toISOString();
}

export function SharesPage() {
  const { notify } = useToast();
  const prefs = usePreferences();
  const realtime = useOptionalRealtime();
  const { t } = useI18n();

  const [shares, setShares] = useState<ShareLink[]>([]);
  const [loading, setLoading] = useState(true);
  const loadRequestIdRef = useRef(0);

  const [editLink, setEditLink] = useState<ShareLink | null>(null);
  const [newPassword, setNewPassword] = useState('');
  const [clearPassword, setClearPassword] = useState(false);
  const [expiresLocal, setExpiresLocal] = useState('');
  const [initialExpiresLocal, setInitialExpiresLocal] = useState('');
  const [clearExpiration, setClearExpiration] = useState(false);
  const [maxDownloads, setMaxDownloads] = useState('');
  const [saving, setSaving] = useState(false);
  const [confirmRevokeAllOpen, setConfirmRevokeAllOpen] = useState(false);
  const [revokingAll, setRevokingAll] = useState(false);

  const loadShares = useCallback(
    async (silent = false) => {
      const reqId = ++loadRequestIdRef.current;
      if (!silent) {
        setLoading(true);
      }
      try {
        const res = await apiClient.get<{ items: ShareLink[] }>('/shares');
        if (reqId !== loadRequestIdRef.current) return;
        const active = (res.items ?? []).filter((s) => !s.is_revoked);
        setShares(active);
        setEditLink((prev) => (prev && !active.some((s) => s.id === prev.id) ? null : prev));
      } catch (err) {
        if (reqId !== loadRequestIdRef.current) return;
        if (!silent) {
          notify(err instanceof ApiError ? err.message : t('shares.loadError'), 'danger');
        }
      } finally {
        if (!silent && reqId === loadRequestIdRef.current) {
          setLoading(false);
        }
      }
    },
    [notify, t]
  );

  useEffect(() => {
    void loadShares(false);
  }, [loadShares]);

  // Live SSE reload when a shared file or folder is deleted or purged
  useEffect(() => {
    if (!realtime) return;
    return realtime.subscribe(
      ['file.deleted', 'folder.deleted', 'file.purged', 'folder.purged'],
      () => {
        void loadShares(true);
      }
    );
  }, [realtime, loadShares]);

  const copyShareUrl = async (link: ShareLink) => {
    const full = `${window.location.origin}${link.url}`;
    const ok = await copyTextToClipboard(full);
    if (ok) {
      notify(t('shares.copiedToast'), 'success');
    } else {
      notify(t('shares.copyFallbackToast', { url: full }), 'warning');
    }
  };

  const handleRevokeAll = async () => {
    setRevokingAll(true);
    try {
      await apiClient.delete('/shares');
      setShares([]);
      setConfirmRevokeAllOpen(false);
      notify(t('shares.revokedAllToast'), 'info');
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('shares.revokeAllError'), 'danger');
    } finally {
      setRevokingAll(false);
    }
  };

  const handleRevoke = async (link: ShareLink) => {
    try {
      await apiClient.delete(`/shares/${link.id}`);
      setShares((prev) => prev.filter((s) => s.id !== link.id));
      notify(t('shares.revokedToast'), 'info');
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('shares.revokeError'), 'danger');
    }
  };

  const openEdit = (link: ShareLink) => {
    const formattedExpires = isoToDateTimeInput(link.expires_at, prefs.timezone_offset_min);
    setEditLink(link);
    setNewPassword('');
    setClearPassword(false);
    setExpiresLocal(formattedExpires);
    setInitialExpiresLocal(formattedExpires);
    setClearExpiration(false);
    setMaxDownloads(link.max_downloads != null ? String(link.max_downloads) : '');
  };

  const handleSaveEdit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!editLink) return;

    const trimmedMaxDownloads = maxDownloads.trim();
    let parsedMaxDownloads: number | null = null;
    if (trimmedMaxDownloads !== '') {
      const parsed = Number.parseInt(trimmedMaxDownloads, 10);
      if (!/^\d+$/.test(trimmedMaxDownloads) || !Number.isFinite(parsed) || parsed < 1) {
        notify(t('shares.maxDownloadsError'), 'danger');
        return;
      }
      parsedMaxDownloads = parsed;
    }

    const payload: Record<string, unknown> = {
      max_downloads: parsedMaxDownloads,
    };
    if (clearPassword) {
      payload.clear_password = true;
    } else if (newPassword.trim()) {
      payload.password = newPassword;
    }

    const trimmedExpires = expiresLocal.trim();
    if (clearExpiration || (editLink.expires_at !== null && trimmedExpires === '')) {
      payload.expires_at = null;
    } else if (trimmedExpires !== initialExpiresLocal) {
      if (trimmedExpires === '') {
        payload.expires_at = null;
      } else {
        const iso = dateTimeInputToIso(trimmedExpires, prefs.timezone_offset_min);
        if (!iso) {
          notify(t('shares.invalidExpirationError'), 'danger');
          return;
        }
        payload.expires_at = iso;
      }
    }

    setSaving(true);
    try {
      const updated = await apiClient.patch<ShareLink>(`/shares/${editLink.id}`, payload);
      setShares((prev) => prev.map((s) => (s.id === updated.id ? updated : s)));
      setEditLink(null);
      notify(t('shares.updatedToast'), 'success');
    } catch (err) {
      notify(err instanceof ApiError ? err.message : t('shares.updateError'), 'danger');
    } finally {
      setSaving(false);
    }
  };

  const getStatusBadge = (s: ShareLink) => {
    if (s.expires_at && new Date(s.expires_at).getTime() <= Date.now()) {
      return <Badge tone="neutral">{t('shares.statusExpired')}</Badge>;
    }
    if (s.max_downloads != null && s.download_count >= s.max_downloads) {
      return <Badge tone="neutral">{t('shares.statusLimitReached')}</Badge>;
    }
    return <Badge tone="success">{t('shares.statusActive')}</Badge>;
  };

  return (
    <div className="flex flex-col gap-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold m-0 tracking-[-0.02em]">{t('shares.title')}</h1>
          <p className="text-sm mt-1 mb-0" style={{ color: 'var(--text-secondary)' }}>
            {t('shares.subtitle')}
          </p>
        </div>
        {shares.length > 0 && (
          <Button variant="danger-ghost" size="sm" onClick={() => setConfirmRevokeAllOpen(true)}>
            <Ban className="h-4 w-4" strokeWidth={1.75} />
            {t('shares.stopSharingAllCount', { count: shares.length })}
          </Button>
        )}
      </div>

      {loading ? (
        <div className="py-16 flex justify-center">
          <Spinner size="lg" />
        </div>
      ) : shares.length === 0 ? (
        <EmptyState
          icon={<Link2 className="h-6 w-6" strokeWidth={1.75} />}
          title={t('shares.emptyTitle')}
          description={t('shares.emptyDesc')}
        />
      ) : (
        <div
          className="overflow-x-auto"
          style={{
            backgroundColor: 'var(--bg-surface)',
            border: '1px solid var(--border-subtle)',
            borderRadius: 'var(--radius-card)',
          }}
        >
          <table className="w-full text-left border-collapse text-sm">
            <thead>
              <tr style={{ borderBottom: '1px solid var(--border-subtle)', color: 'var(--text-muted)' }} className="text-xs">
                <th className="py-3 px-4 font-medium">{t('shares.colResource')}</th>
                <th className="py-3 px-3 font-medium">{t('shares.colStatus')}</th>
                <th className="py-3 px-3 font-medium hidden sm:table-cell">{t('shares.colSecurity')}</th>
                <th className="py-3 px-3 font-medium hidden md:table-cell">{t('shares.colDownloads')}</th>
                <th className="py-3 px-3 font-medium hidden lg:table-cell">{t('shares.colExpires')}</th>
                <th className="py-3 px-4 font-medium text-right">{t('shares.colActions')}</th>
              </tr>
            </thead>
            <tbody>
              {shares.map((s) => (
                <tr key={s.id} style={{ borderBottom: '1px solid var(--border-subtle)' }}>
                  <td className="py-3 px-4">
                    <div className="flex items-center gap-2.5 font-medium">
                      {s.target_type === 'folder' ? (
                        <Folder className="h-4 w-4 shrink-0" style={{ color: 'var(--accent-solid)' }} strokeWidth={1.75} />
                      ) : (
                        <FileTypeIcon filename={s.target_name} size="sm" />
                      )}
                      <span className="truncate max-w-xs">{s.target_name}</span>
                      {s.target_type === 'folder' && <Badge tone="neutral">.zip</Badge>}
                    </div>
                  </td>
                  <td className="py-3 px-3">{getStatusBadge(s)}</td>
                  <td className="py-3 px-3 hidden sm:table-cell">
                    {s.has_password ? (
                      <Badge tone="accent">
                        <Lock className="h-3 w-3" /> {t('shares.withPassword')}
                      </Badge>
                    ) : (
                      <Badge tone="neutral">
                        <Unlock className="h-3 w-3" /> {t('shares.open')}
                      </Badge>
                    )}
                  </td>
                  <td className="py-3 px-3 text-xs hidden md:table-cell" style={{ color: 'var(--text-secondary)' }}>
                    {s.download_count} {s.max_downloads != null ? `/ ${s.max_downloads}` : ''}
                  </td>
                  <td className="py-3 px-3 text-xs hidden lg:table-cell" style={{ color: 'var(--text-muted)' }}>
                    {s.expires_at ? formatDateTime(s.expires_at, prefs) : t('shares.noExpiration')}
                  </td>
                  <td className="py-3 px-4">
                    <div className="flex items-center justify-end gap-1">
                      <Button
                        size="sm"
                        variant="ghost"
                        aria-label={t('shares.copyLinkAria', { name: s.target_name })}
                        onClick={() => void copyShareUrl(s)}
                      >
                        <Copy className="h-3.5 w-3.5" />
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        aria-label={t('shares.editLinkAria', { name: s.target_name })}
                        onClick={() => openEdit(s)}
                      >
                        <Settings2 className="h-3.5 w-3.5" />
                      </Button>
                      <Button
                        size="sm"
                        variant="danger-ghost"
                        aria-label={t('shares.revokeLinkAria', { name: s.target_name })}
                        onClick={() => void handleRevoke(s)}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <Modal open={Boolean(editLink)} onClose={() => setEditLink(null)} title={t('shares.editModalTitle')}>
        <form noValidate onSubmit={(e) => void handleSaveEdit(e)} className="flex flex-col gap-4">
          {editLink?.has_password && (
            <label className="flex items-center gap-2 text-sm cursor-pointer">
              <input
                type="checkbox"
                checked={clearPassword}
                onChange={(e) => setClearPassword(e.target.checked)}
              />
              {t('shares.removePasswordProtection')}
            </label>
          )}
          {!clearPassword && (
            <Input
              label={editLink?.has_password ? t('shares.newPasswordOptional') : t('shares.addPasswordOptional')}
              type="password"
              value={newPassword}
              onChange={(e) => setNewPassword(e.target.value)}
              placeholder={t('shares.passwordMinPlaceholder')}
            />
          )}
          {editLink?.expires_at && (
            <label className="flex items-center gap-2 text-sm cursor-pointer">
              <input
                type="checkbox"
                checked={clearExpiration}
                onChange={(e) => {
                  setClearExpiration(e.target.checked);
                  if (e.target.checked) {
                    setExpiresLocal('');
                  }
                }}
              />
              {t('shares.removeExpiration')}
            </label>
          )}
          {!clearExpiration && (
            <div className="flex flex-col gap-1.5">
              <Input
                label={t('shares.expirationOptional')}
                type="datetime-local"
                value={expiresLocal}
                onChange={(e) => setExpiresLocal(e.target.value)}
              />
              {expiresLocal && (
                <div className="flex justify-end">
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={() => {
                      setExpiresLocal('');
                      if (editLink?.expires_at) {
                        setClearExpiration(true);
                      }
                    }}
                  >
                    {t('shares.clearExpiration')}
                  </Button>
                </div>
              )}
            </div>
          )}
          <Input
            label={t('shares.maxDownloadsLabel')}
            type="number"
            min={1}
            value={maxDownloads}
            onChange={(e) => setMaxDownloads(e.target.value)}
          />
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setEditLink(null)}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" loading={saving}>
              {t('common.saveChanges')}
            </Button>
          </div>
        </form>
      </Modal>

      <Modal
        open={confirmRevokeAllOpen}
        onClose={() => setConfirmRevokeAllOpen(false)}
        title={t('shares.stopSharingAllModalTitle')}
        description={t('shares.stopSharingAllModalDesc')}
      >
        <div className="flex justify-end gap-2 pt-2">
          <Button variant="secondary" onClick={() => setConfirmRevokeAllOpen(false)}>
            {t('common.cancel')}
          </Button>
          <Button variant="danger" loading={revokingAll} onClick={() => void handleRevokeAll()}>
            {t('shares.stopSharingAll')}
          </Button>
        </div>
      </Modal>
    </div>
  );
}
