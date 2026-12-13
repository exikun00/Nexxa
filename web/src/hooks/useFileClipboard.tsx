import React, { createContext, useCallback, useContext, useState } from 'react';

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

  const setClipboard = useCallback((state: FileClipboardState | null) => {
    setClipboardState(state && state.items.length > 0 ? state : null);
  }, []);

  const clearClipboard = useCallback(() => {
    setClipboardState(null);
  }, []);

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
