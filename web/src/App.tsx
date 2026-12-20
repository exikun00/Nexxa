import React, { useEffect, useState } from 'react';
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom';
import { ThemeProvider } from './hooks/useTheme';
import { AuthProvider, useAuth, usePreferences } from './hooks/useAuth';
import { UploadProvider } from './hooks/useUploads';
import { FileClipboardProvider } from './hooks/useFileClipboard';
import { FileHistoryProvider } from './hooks/useFileHistory';
import { I18nProvider } from './i18n';
import { ToastProvider } from './components/ui/Toast';
import { Spinner } from './components/ui/Badge';
import { AppLayout } from './components/layout/AppLayout';
import { LoginPage } from './features/auth/LoginPage';
import { FirstSetupPage } from './features/auth/FirstSetupPage';
import { SettingsPage } from './features/settings/SettingsPage';
import { FilesPage } from './features/files/FilesPage';
import { TextFileEditor } from './features/editor/TextFileEditor';
import { TrashPage } from './features/trash/TrashPage';
import { NotesPage } from './features/notes/NotesPage';
import { SearchPage } from './features/search/SearchPage';
import { SharesPage } from './features/shares/SharesPage';
import { PublicSharePage } from './features/shares/PublicSharePage';
import { CreateShareModal } from './features/shares/CreateShareModal';

function ProtectedRoute({ children }: { children: React.ReactNode }) {
  const { user, isLoading } = useAuth();

  if (isLoading) {
    return (
      <div className="min-h-screen flex items-center justify-center" style={{ backgroundColor: 'var(--bg-canvas)' }}>
        <Spinner size="lg" />
      </div>
    );
  }
  if (!user) {
    return <Navigate to="/login" replace />;
  }
  if (user.must_change_password) {
    return <Navigate to="/first-setup" replace />;
  }
  return <>{children}</>;
}

function FilesRouteWithShare() {
  const [shareTarget, setShareTarget] = useState<{ type: 'file' | 'folder'; id: string; name: string } | null>(null);
  const prefs = usePreferences();
  return (
    <>
      <FilesPage onShareTarget={setShareTarget} datePrefs={prefs} />
      <CreateShareModal target={shareTarget} onClose={() => setShareTarget(null)} />
    </>
  );
}

export function AppRoutes() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route path="/first-setup" element={<FirstSetupPage />} />
      <Route path="/s/:token" element={<PublicSharePage />} />

      <Route
        element={
          <ProtectedRoute>
            <AppLayout />
          </ProtectedRoute>
        }
      >
        <Route path="/" element={<Navigate to="/files" replace />} />
        <Route path="/files" element={<FilesRouteWithShare />} />
        <Route path="/files/folder/:folderId" element={<FilesRouteWithShare />} />
        <Route path="/files/edit/:fileId" element={<TextFileEditor />} />
        <Route path="/notes" element={<NotesPage />} />
        <Route path="/notes/:noteId" element={<NotesPage />} />
        <Route path="/search" element={<SearchPage />} />
        <Route path="/shares" element={<SharesPage />} />
        <Route path="/trash" element={<TrashPage />} />
        <Route path="/settings" element={<SettingsPage />} />
      </Route>

      <Route path="*" element={<Navigate to="/files" replace />} />
    </Routes>
  );
}

const NATIVE_CONTEXT_MENU_SELECTOR =
  'input, textarea, [contenteditable="true"], [contenteditable=""], a[href], pre, code';

function shouldAllowNativeContextMenu(target: EventTarget | null): boolean {
  if (typeof window !== 'undefined') {
    const selectedText = window.getSelection()?.toString();
    if (selectedText && selectedText.length > 0) {
      return true;
    }
  }
  if (target instanceof Element) {
    return target.closest(NATIVE_CONTEXT_MENU_SELECTOR) !== null;
  }
  if (target instanceof Node && target.parentElement) {
    return target.parentElement.closest(NATIVE_CONTEXT_MENU_SELECTOR) !== null;
  }
  return false;
}

export function AppProviders({ children }: { children: React.ReactNode }) {
  useEffect(() => {
    const onContextMenu = (e: MouseEvent) => {
      if (e.defaultPrevented) {
        return;
      }
      if (shouldAllowNativeContextMenu(e.target)) {
        return;
      }
      e.preventDefault();
    };
    document.addEventListener('contextmenu', onContextMenu);
    return () => {
      document.removeEventListener('contextmenu', onContextMenu);
    };
  }, []);

  return (
    <ThemeProvider>
      <ToastProvider>
        <AuthProvider>
          <I18nProvider>
            <UploadProvider>
              <FileClipboardProvider>
                <FileHistoryProvider>{children}</FileHistoryProvider>
              </FileClipboardProvider>
            </UploadProvider>
          </I18nProvider>
        </AuthProvider>
      </ToastProvider>
    </ThemeProvider>
  );
}

export function App() {
  return (
    <BrowserRouter>
      <AppProviders>
        <AppRoutes />
      </AppProviders>
    </BrowserRouter>
  );
}
