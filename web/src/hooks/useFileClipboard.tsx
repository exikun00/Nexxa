import React, { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import { useOptionalAuth } from './useAuth';

export interface ClipboardItemRef {
  type: 'file' | 'folder';
  id: string;
  name: string;
  sourceFolderId: string | null;
}

export interface FileClipboardState {
  mode: 'copy' | 'cut';
  items: ClipboardItemRef[];
}

interface FileClipboardContextValue {
  clipboard: FileClipboardState | null;
  setClipboard: (state: FileClipboardState | null) => void;
  clearClipboard: () => void;
}

const FileClipboardContext = createContext<FileClipboardContextValue | null>(null);

export function FileClipboardProvider({ children }: { children: React.ReactNode }) {
  const [clipboard, setClipboardState] = useState<FileClipboardState | null>(null);

  const auth = useOptionalAuth();
  const authUserId = auth ? (auth.user?.id ?? null) : undefined;
  const prevAuthUserIdRef = useRef<string | null | undefined>(authUserId);

  const setClipboard = useCallback((state: FileClipboardState | null) => {
    setClipboardState(state && state.items.length > 0 ? state : null);
  }, []);

  const clearClipboard = useCallback(() => {
    setClipboardState(null);
  }, []);

  // Clear private clipboard references immediately on logout, session revocation, or account switch
  useEffect(() => {
    if (authUserId === undefined) return;
    const prevUserId = prevAuthUserIdRef.current;
    prevAuthUserIdRef.current = authUserId;
    if (
      authUserId === null ||
      (prevUserId !== undefined && prevUserId !== null && prevUserId !== authUserId)
    ) {
      clearClipboard();
    }
  }, [authUserId, clearClipboard]);

  return (
    <FileClipboardContext.Provider value={{ clipboard, setClipboard, clearClipboard }}>
      {children}
    </FileClipboardContext.Provider>
  );
}

export function useFileClipboard(): FileClipboardContextValue {
  const ctx = useContext(FileClipboardContext);
  if (!ctx) {
    // Fallback safe object for isolated component tests rendered without FileClipboardProvider
    return {
      clipboard: null,
      setClipboard: () => {},
      clearClipboard: () => {},
    };
  }
  return ctx;
}
