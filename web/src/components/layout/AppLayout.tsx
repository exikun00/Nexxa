import React, { useEffect, useState } from 'react';
import { Outlet, useLocation, useNavigate } from 'react-router-dom';
import {
  FolderOpen,
  FileText,
  Link2,
  Trash2,
  Settings,
  Search,
  LogOut,
  Menu,
  X,
} from 'lucide-react';
import { useAuth } from '../../hooks/useAuth';
import { useI18n, type TranslationKey } from '../../i18n';
import { NxaLogo } from '../ui/NxaLogo';
import { UploadProgressMenu } from './UploadProgressMenu';
import { PROJECT_META } from '../../config/projectMeta';

const navItems: Array<{ to: string; labelKey: TranslationKey; icon: typeof FolderOpen }> = [
  { to: '/files', labelKey: 'nav.files', icon: FolderOpen },
  { to: '/notes', labelKey: 'nav.notes', icon: FileText },
  { to: '/shares', labelKey: 'nav.shares', icon: Link2 },
  { to: '/trash', labelKey: 'nav.trash', icon: Trash2 },
  { to: '/settings', labelKey: 'nav.settings', icon: Settings },
];

export function AppLayout({ children }: { children?: React.ReactNode }) {
  const { user, logout } = useAuth();
  const { t } = useI18n();
  const navigate = useNavigate();
  const location = useLocation();
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);

  // Global Cmd/Ctrl+K shortcut to jump straight to search
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        navigate('/search');
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [navigate]);

  // Prevent browser tab navigation if external files are dropped outside drop zones
  useEffect(() => {
    const hasFiles = (e: DragEvent) =>
      Boolean(e.dataTransfer && Array.from(e.dataTransfer.types ?? []).includes('Files'));

    const onDragOver = (e: DragEvent) => {
      if (hasFiles(e)) {
        e.preventDefault();
      }
    };
    const onDrop = (e: DragEvent) => {
      if (hasFiles(e)) {
        e.preventDefault();
      }
    };

    window.addEventListener('dragover', onDragOver);
    window.addEventListener('drop', onDrop);
    return () => {
      window.removeEventListener('dragover', onDragOver);
      window.removeEventListener('drop', onDrop);
    };
  }, []);

  // Auto-close mobile drawer on route change
  useEffect(() => {
    setMobileMenuOpen(false);
  }, [location.pathname]);

  // Close mobile drawer on Escape key
  useEffect(() => {
    if (!mobileMenuOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setMobileMenuOpen(false);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [mobileMenuOpen]);

  // Lock body scroll while mobile drawer is open and restore previous value on cleanup
  useEffect(() => {
    if (!mobileMenuOpen) return;
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    return () => {
      document.body.style.overflow = previousOverflow;
    };
  }, [mobileMenuOpen]);

  // Auto-close mobile drawer when viewport crosses to desktop (>= 768px)
  useEffect(() => {
    if (!mobileMenuOpen) return;

    const closeIfDesktop = () => {
      if (window.innerWidth >= 768) {
        setMobileMenuOpen(false);
      }
    };

    window.addEventListener('resize', closeIfDesktop);

    const mediaQuery =
      typeof window.matchMedia === 'function'
        ? window.matchMedia('(min-width: 768px)')
        : null;

    const onMediaChange = (e: MediaQueryListEvent) => {
      if (e.matches) {
        setMobileMenuOpen(false);
      }
    };

    mediaQuery?.addEventListener?.('change', onMediaChange);

    return () => {
      window.removeEventListener('resize', closeIfDesktop);
      mediaQuery?.removeEventListener?.('change', onMediaChange);
    };
  }, [mobileMenuOpen]);

  const handleLogout = async () => {
    await logout();
    navigate('/login', { replace: true });
  };

  const renderSidebarContent = (showCloseButton: boolean) => (
    <div className="flex flex-col h-full">
      <div className="h-16 px-5 flex items-center justify-between">
        <button
          type="button"
          className="flex items-center gap-2.5 bg-transparent border-0 p-0 cursor-pointer"
          aria-label="Nexxa"
          onClick={() => {
            setMobileMenuOpen(false);
            navigate('/files');
          }}
        >
          <NxaLogo className="h-7 w-auto" />
          <span className="text-sm font-semibold tracking-tight" style={{ color: 'var(--text-primary)' }}>
            Nexxa
          </span>
        </button>
        {showCloseButton && (
          <button
            type="button"
            className="md:hidden p-1.5 rounded-lg cursor-pointer"
            aria-label={t('nav.closeMenu')}
            onClick={() => setMobileMenuOpen(false)}
            style={{ color: 'var(--text-secondary)' }}
          >
            <X className="h-5 w-5" strokeWidth={1.75} />
          </button>
        )}
      </div>

      <nav className="flex-1 px-3 py-2 flex flex-col gap-1" aria-label={t('nav.mainNavigation')}>
        {navItems.map(({ to, labelKey, icon: Icon }) => {
          const isActive = location.pathname === to || location.pathname.startsWith(`${to}/`);
          return (
            <button
              key={to}
              type="button"
              aria-current={isActive ? 'page' : undefined}
              onClick={() => {
                setMobileMenuOpen(false);
                navigate(to);
              }}
              style={{
                backgroundColor: isActive ? 'var(--accent-surface)' : 'transparent',
                color: isActive ? 'var(--accent-on-surface)' : 'var(--text-secondary)',
                border: `1px solid ${isActive ? 'var(--accent-border)' : 'transparent'}`,
                borderRadius: 'var(--radius-control)',
              }}
              className="w-full text-left flex items-center gap-3 px-3 py-2.5 text-sm font-medium cursor-pointer transition-colors hover:opacity-90"
            >
              <Icon className="h-4 w-4 shrink-0" strokeWidth={1.75} />
              <span>{t(labelKey)}</span>
            </button>
          );
        })}
      </nav>

      <footer
        className="px-4 py-3 text-[11px] flex items-center justify-between gap-2"
        style={{
          borderTop: '1px solid var(--border-subtle)',
          color: 'var(--text-muted)',
        }}
      >
        <span className="truncate">
          {PROJECT_META.name} {PROJECT_META.version}
        </span>
        <button
          type="button"
          onClick={() => window.open(PROJECT_META.repoUrl, '_blank', 'noopener,noreferrer')}
          className="truncate bg-transparent border-0 p-0 text-[11px] cursor-pointer hover:underline"
          style={{ color: 'var(--text-secondary)' }}
          title={PROJECT_META.repoUrl}
        >
          {t('footer.byAuthor', { author: PROJECT_META.author })}
        </button>
      </footer>
    </div>
  );

  return (
    <div className="min-h-screen flex" style={{ backgroundColor: 'var(--bg-canvas)' }}>
      {/* Desktop Sidebar */}
      <aside
        className="hidden md:flex md:w-60 md:flex-col shrink-0 sticky top-0 h-screen"
        style={{
          backgroundColor: 'var(--bg-sidebar)',
          borderRight: '1px solid var(--border-subtle)',
        }}
      >
        {renderSidebarContent(false)}
      </aside>

      {/* Mobile Drawer */}
      <div
        data-testid="mobile-drawer-overlay"
        className={`fixed inset-0 z-40 md:hidden flex ${
          mobileMenuOpen ? 'pointer-events-auto' : 'pointer-events-none'
        }`}
        aria-hidden={!mobileMenuOpen}
        inert={!mobileMenuOpen}
      >
        <div
          aria-hidden="true"
          data-testid="mobile-drawer-backdrop"
          className={`absolute inset-0 transition-opacity duration-200 ease-out ${
            mobileMenuOpen ? 'opacity-100' : 'opacity-0'
          }`}
          style={{ backgroundColor: 'rgba(15, 18, 28, 0.45)' }}
          onClick={() => setMobileMenuOpen(false)}
        />
        <aside
          id="nexxa-mobile-drawer"
          role="dialog"
          aria-modal={mobileMenuOpen ? 'true' : undefined}
          aria-label={t('nav.mainNavigation')}
          aria-hidden={!mobileMenuOpen}
          className={`relative w-64 max-w-[82vw] h-full flex flex-col shadow-xl will-change-transform transition-transform duration-250 ease-[cubic-bezier(0.22,1,0.36,1)] ${
            mobileMenuOpen ? 'translate-x-0' : '-translate-x-full'
          }`}
          style={{
            backgroundColor: 'var(--bg-sidebar)',
            borderRight: '1px solid var(--border-subtle)',
          }}
        >
          {renderSidebarContent(true)}
        </aside>
      </div>

      {/* Main Column */}
      <div className="flex-1 flex flex-col min-w-0">
        <header
          className="h-16 px-3 sm:px-4 md:px-6 flex items-center justify-between gap-2 sm:gap-3 sticky top-0 z-20 min-w-0"
          style={{
            backgroundColor: 'var(--bg-canvas)',
            borderBottom: '1px solid var(--border-subtle)',
          }}
        >
          <div className="flex items-center gap-2 sm:gap-3 flex-1 min-w-0 max-w-xl">
            <button
              type="button"
              className="md:hidden p-2 rounded-lg cursor-pointer shrink-0"
              aria-label={t('nav.openMenu')}
              aria-expanded={mobileMenuOpen}
              aria-controls="nexxa-mobile-drawer"
              onClick={() => setMobileMenuOpen(true)}
              style={{ color: 'var(--text-primary)', backgroundColor: 'var(--bg-subtle)' }}
            >
              <Menu className="h-5 w-5" strokeWidth={1.75} />
            </button>

            <button
              type="button"
              onClick={() => navigate('/search')}
              aria-label={t('nav.searchAria')}
              style={{
                backgroundColor: 'var(--bg-surface)',
                color: 'var(--text-muted)',
                border: '1px solid var(--border-subtle)',
                borderRadius: 'var(--radius-control)',
              }}
              className="flex-1 min-w-0 h-9 px-3 flex items-center justify-between gap-2 text-sm cursor-pointer hover:opacity-90"
            >
              <span className="flex items-center gap-2 min-w-0 truncate">
                <Search className="h-4 w-4 shrink-0" strokeWidth={1.75} />
                <span className="truncate">{t('nav.searchPlaceholder')}</span>
              </span>
              <kbd
                className="hidden sm:inline-block px-1.5 py-0.5 text-[11px] font-mono rounded shrink-0"
                style={{ backgroundColor: 'var(--bg-subtle)', color: 'var(--text-secondary)' }}
              >
                ⌘K
              </kbd>
            </button>
          </div>

          <div className="flex items-center gap-2 sm:gap-2.5 shrink-0">
            <UploadProgressMenu />
            {user && (
              <span
                className="hidden sm:inline-flex items-center px-3 py-1 text-xs font-medium max-w-[140px] truncate"
                style={{
                  backgroundColor: 'var(--bg-subtle)',
                  color: 'var(--text-primary)',
                  borderRadius: 'var(--radius-pill)',
                }}
              >
                {user.username}
              </span>
            )}
            <button
              type="button"
              onClick={() => void handleLogout()}
              aria-label={t('nav.logout')}
              title={t('nav.logout')}
              style={{
                backgroundColor: 'var(--bg-surface)',
                color: 'var(--text-secondary)',
                border: '1px solid var(--border-subtle)',
                borderRadius: 'var(--radius-control)',
              }}
              className="h-9 px-2.5 sm:px-3 inline-flex items-center gap-1.5 text-xs font-medium cursor-pointer hover:opacity-85 shrink-0"
            >
              <LogOut className="h-4 w-4" strokeWidth={1.75} />
              <span className="hidden sm:inline">{t('nav.logoutShort')}</span>
            </button>
          </div>
        </header>

        <main className="flex-1 p-4 md:p-6 max-w-6xl w-full mx-auto">
          {children ?? <Outlet />}
        </main>
      </div>
    </div>
  );
}
