import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { apiClient } from '../api/apiClient';
import { useTheme } from './useTheme';
import { RealtimeProvider } from './useRealtime';
import { useOptionalToast } from '../components/ui/Toast';
import { getCachedLocale, translate } from '../i18n';
import { DEFAULT_DATE_PREFERENCES, type DateFormatPreferences } from '../utils/formatDate';
import type {
  AuthTokenResponse,
  PreferencesRealtimePayload,
  TimeFormat,
  UserPreferenceDefaults,
  UserProfile,
} from '../types/api';

interface AuthContextValue {
  user: UserProfile | null;
  isLoading: boolean;
  login: (username: string, password: string) => Promise<UserProfile>;
  logout: () => Promise<void>;
  updateCredentials: (payload: {
    current_password: string;
    new_username?: string;
    new_password?: string;
  }) => Promise<UserProfile>;
  updateLocalPreferences: (partial: PreferencesRealtimePayload) => void;
  refreshUser: () => Promise<void>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

function revocationToastMessage(reason?: string, locale?: string): string {
  const activeLocale = locale || getCachedLocale();
  switch (reason) {
    case 'credentials_updated':
      return translate(activeLocale, 'auth.revokedCredentialsUpdated');
    case 'token_reuse_detected':
      return translate(activeLocale, 'auth.revokedTokenReuse');
    case 'logout':
      return translate(activeLocale, 'auth.revokedLogout');
    default:
      return translate(activeLocale, 'auth.revokedOtherDevice');
  }
}

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const [user, setUser] = useState<UserProfile | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const [tokenVersion, setTokenVersion] = useState(0);
  const { syncFromProfile } = useTheme();
  const toast = useOptionalToast();

  const userRef = useRef<UserProfile | null>(null);
  userRef.current = user;

  const forceLogout = useCallback(
    (reason?: string, broadcast = true) => {
      const prevUser = userRef.current;
      apiClient.setAccessToken(null);
      setUser(null);
      if (broadcast) {
        apiClient.broadcastLoggedOut(reason);
      }
      if (prevUser !== null) {
        toast?.notify(revocationToastMessage(reason, prevUser.locale), 'warning');
      }
    },
    [toast]
  );

  const handleSessionRevoked = useCallback(
    (reason: string) => {
      forceLogout(reason, true);
    },
    [forceLogout]
  );

  const updateLocalPreferences = useCallback(
    (partial: PreferencesRealtimePayload) => {
      const current = userRef.current;
      if (current) {
        const nextThemeColor = partial.theme_color ?? current.theme_color;
        const nextThemeMode = partial.theme_mode ?? current.theme_mode;
        userRef.current = {
          ...current,
          theme_color: nextThemeColor,
          theme_mode: nextThemeMode,
          locale: partial.locale ?? current.locale,
          time_format: partial.time_format ?? current.time_format,
          timezone_offset_min:
            partial.timezone_offset_min !== undefined ? partial.timezone_offset_min : current.timezone_offset_min,
          trash_retention_days:
            partial.trash_retention_days !== undefined ? partial.trash_retention_days : current.trash_retention_days,
        };
        if (partial.theme_color || partial.theme_mode) {
          syncFromProfile(nextThemeColor, nextThemeMode);
        }
      }

      setUser((prev) => {
        if (!prev) return prev;
        return {
          ...prev,
          theme_color: partial.theme_color ?? prev.theme_color,
          theme_mode: partial.theme_mode ?? prev.theme_mode,
          locale: partial.locale ?? prev.locale,
          time_format: partial.time_format ?? prev.time_format,
          timezone_offset_min:
            partial.timezone_offset_min !== undefined ? partial.timezone_offset_min : prev.timezone_offset_min,
          trash_retention_days:
            partial.trash_retention_days !== undefined ? partial.trash_retention_days : prev.trash_retention_days,
        };
      });
    },
    [syncFromProfile]
  );

  useEffect(() => {
    apiClient.setOnUnauthorized((reason) => {
      // triggerUnauthorized already broadcast logged_out across tabs.
      forceLogout(reason, false);
    });
    apiClient.setOnTokenChange(() => {
      setTokenVersion((v) => v + 1);
    });
    apiClient.setOnSessionSynced((synced) => {
      setUser(synced.user);
      syncFromProfile(synced.user.theme_color, synced.user.theme_mode);
    });
    apiClient.setOnRemoteLogout((reason) => {
      forceLogout(reason, false);
    });
    return () => {
      apiClient.setOnUnauthorized(null);
      apiClient.setOnTokenChange(null);
      apiClient.setOnSessionSynced(null);
      apiClient.setOnRemoteLogout(null);
    };
  }, [forceLogout, syncFromProfile]);

  useEffect(() => {
    let active = true;
    (async () => {
      try {
        const refreshed = await apiClient.refreshSession();
        if (active && refreshed) {
          setUser(refreshed.user);
          syncFromProfile(refreshed.user.theme_color, refreshed.user.theme_mode);
        }
      } catch {
        // Transient network / 5xx error during initial session check:
        // preserve any cross-tab synced token and do not emit a false logout toast.
      } finally {
        if (active) setIsLoading(false);
      }
    })();
    return () => {
      active = false;
    };
  }, [syncFromProfile]);

  // Belt-and-suspenders check when tab regains visibility/focus (e.g. waking from sleep).
  useEffect(() => {
    if (!user) return;
    let lastCheckedAt = Date.now();

    const verifySession = () => {
      if (document.visibilityState === 'hidden') return;
      const now = Date.now();
      if (now - lastCheckedAt < 5000) return;
      lastCheckedAt = now;
      if (!apiClient.getAccessToken()) return;
      void apiClient
        .get<UserProfile>('/auth/me')
        .then((profile) => {
          if (profile && profile.id) {
            setUser(profile);
            syncFromProfile(profile.theme_color, profile.theme_mode);
          }
        })
        .catch(() => {
          // 401 is handled by apiClient -> onUnauthorized -> forceLogout
        });
    };

    const onVisibility = () => {
      if (document.visibilityState === 'visible') {
        verifySession();
      }
    };

    document.addEventListener('visibilitychange', onVisibility);
    window.addEventListener('focus', verifySession);
    return () => {
      document.removeEventListener('visibilitychange', onVisibility);
      window.removeEventListener('focus', verifySession);
    };
  }, [user?.id, syncFromProfile]);

  const login = useCallback(
    async (username: string, password: string): Promise<UserProfile> => {
      const res = await apiClient.post<AuthTokenResponse>('/auth/login', {
        username,
        password,
        client_type: 'web',
      });
      apiClient.setAccessToken(res.access_token);
      apiClient.broadcastTokenUpdated(res);
      setUser(res.user);
      syncFromProfile(res.user.theme_color, res.user.theme_mode);
      return res.user;
    },
    [syncFromProfile]
  );

  const logout = useCallback(async () => {
    try {
      if (apiClient.getAccessToken()) {
        await apiClient.post('/auth/logout');
      }
    } catch {
      // Ignore logout network failures
    } finally {
      apiClient.setAccessToken(null);
      apiClient.broadcastLoggedOut('logout');
      setUser(null);
    }
  }, []);

  const updateCredentials = useCallback(
    async (payload: {
      current_password: string;
      new_username?: string;
      new_password?: string;
    }): Promise<UserProfile> => {
      const res = await apiClient.put<AuthTokenResponse>('/account/credentials', payload);
      apiClient.setAccessToken(res.access_token);
      apiClient.broadcastTokenUpdated(res);
      setUser(res.user);
      syncFromProfile(res.user.theme_color, res.user.theme_mode);
      return res.user;
    },
    [syncFromProfile]
  );

  const refreshUser = useCallback(async () => {
    const profile = await apiClient.get<UserProfile>('/auth/me');
    setUser(profile);
    syncFromProfile(profile.theme_color, profile.theme_mode);
  }, [syncFromProfile]);

  return (
    <AuthContext.Provider
      value={{
        user,
        isLoading,
        login,
        logout,
        updateCredentials,
        updateLocalPreferences,
        refreshUser,
      }}
    >
      <RealtimeProvider
        userId={user?.id ?? null}
        tokenVersion={tokenVersion}
        onSessionRevoked={handleSessionRevoked}
        onPreferencesUpdated={updateLocalPreferences}
      >
        {children}
      </RealtimeProvider>
    </AuthContext.Provider>
  );
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) {
    throw new Error('useAuth must be used within an AuthProvider');
  }
  return ctx;
}

export function useOptionalAuth(): AuthContextValue | null {
  return useContext(AuthContext);
}

export interface EffectiveUserPreferences extends Required<DateFormatPreferences> {
  trash_retention_days: number;
  defaults: UserPreferenceDefaults;
}

/**
 * Returns effective regional/time/trash preferences from the authenticated profile
 * with safe defaults when rendered outside AuthProvider (e.g. isolated tests or public links).
 */
export function usePreferences(): EffectiveUserPreferences {
  const ctx = useContext(AuthContext);
  const user = ctx?.user ?? null;

  return useMemo(() => {
    const defaults: UserPreferenceDefaults = {
      default_locale: user?.defaults?.default_locale || DEFAULT_DATE_PREFERENCES.locale,
      default_trash_retention_days: user?.defaults?.default_trash_retention_days || 30,
    };

    const timeFormat: TimeFormat = user?.time_format === '24h' ? '24h' : '12h';
    const timezoneOffsetMin =
      typeof user?.timezone_offset_min === 'number' && Number.isFinite(user.timezone_offset_min)
        ? user.timezone_offset_min
        : DEFAULT_DATE_PREFERENCES.timezone_offset_min;

    return {
      locale: user?.locale || defaults.default_locale,
      time_format: timeFormat,
      timezone_offset_min: timezoneOffsetMin,
      trash_retention_days: user?.trash_retention_days || defaults.default_trash_retention_days,
      defaults,
    };
  }, [user]);
}
