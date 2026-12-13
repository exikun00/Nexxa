import React from 'react';
import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { act, render, renderHook } from '@testing-library/react';
import {
  FileHistoryProvider,
  MAX_FILE_HISTORY_ENTRIES,
  getFileHistoryStorageKey,
  useFileHistory,
  type FileHistoryEntry,
} from './useFileHistory';
import { apiClient } from '../api/apiClient';

describe('useFileHistory', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    window.sessionStorage.clear();
  });

  afterEach(() => {
    vi.restoreAllMocks();
    window.sessionStorage.clear();
  });

  it('returns safe no-op fallback when called outside FileHistoryProvider', async () => {
    const { result } = renderHook(() => useFileHistory());
    expect(result.current.canUndo).toBe(false);
    expect(result.current.canRedo).toBe(false);
    expect(result.current.undoStack).toEqual([]);
    expect(result.current.redoStack).toEqual([]);

    act(() => {
      result.current.record({
        type: 'create_folder',
        id: 'f-1',
        name: 'Test',
        parentFolderId: null,
      });
    });
    expect(result.current.undoStack).toEqual([]);
    await expect(result.current.undo()).resolves.toEqual({ applied: false });
    await expect(result.current.redo()).resolves.toEqual({ applied: false });
  });

  it('enforces FIFO 50-entry cap (newest at index 0, oldest evicted) and clears redo stack on new push', async () => {
    vi.spyOn(apiClient, 'delete').mockResolvedValue(undefined);
    vi.spyOn(apiClient, 'post').mockResolvedValue({ status: 'restored' });

    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <FileHistoryProvider userId="user-cap">{children}</FileHistoryProvider>
    );
    const { result } = renderHook(() => useFileHistory(), { wrapper });

    act(() => {
      for (let i = 1; i <= 55; i++) {
        result.current.record({
          type: 'create_folder',
          id: `folder-${i}`,
          name: `Carpeta ${i}`,
          parentFolderId: null,
        });
      }
    });

    expect(result.current.undoStack).toHaveLength(MAX_FILE_HISTORY_ENTRIES);
    expect(result.current.undoStack[0]).toMatchObject({ type: 'create_folder', id: 'folder-55' });
    expect(result.current.undoStack[49]).toMatchObject({ type: 'create_folder', id: 'folder-6' });

    // Undo newest entry (#55) -> moves to redoStack
    await act(async () => {
      const res = await result.current.undo();
      expect(res.applied).toBe(true);
    });
    expect(result.current.undoStack).toHaveLength(49);
    expect(result.current.undoStack[0]).toMatchObject({ id: 'folder-54' });
    expect(result.current.redoStack).toHaveLength(1);
    expect(result.current.redoStack[0]).toMatchObject({ id: 'folder-55' });

    // Pushing a new entry clears redoStack
    act(() => {
      result.current.record({
        type: 'create_folder',
        id: 'folder-56',
        name: 'Carpeta 56',
        parentFolderId: null,
      });
    });
    expect(result.current.redoStack).toHaveLength(0);
    expect(result.current.undoStack[0]).toMatchObject({ id: 'folder-56' });
  });

  it('replays atomic 100-item batch move sequentially on 1 undo and 1 redo', async () => {
    const patchOrder: string[] = [];
    const patchSpy = vi.spyOn(apiClient, 'patch').mockImplementation(async (path) => {
      patchOrder.push(path);
      return {};
    });

    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <FileHistoryProvider userId="user-batch">{children}</FileHistoryProvider>
    );
    const { result } = renderHook(() => useFileHistory(), { wrapper });

    const items = Array.from({ length: 100 }, (_, i) => ({
      itemType: 'file' as const,
      id: `file-${i + 1}`,
      fromFolderId: null,
      toFolderId: 'folder-dest',
    }));

    act(() => {
      result.current.record({ type: 'move', items });
    });

    await act(async () => {
      const res = await result.current.undo();
      expect(res.applied).toBe(true);
    });

    expect(patchSpy).toHaveBeenCalledTimes(100);
    expect(patchSpy).toHaveBeenNthCalledWith(1, '/files/file-1', {
      folder_id: null,
      move_to_root: true,
    });
    expect(patchSpy).toHaveBeenNthCalledWith(100, '/files/file-100', {
      folder_id: null,
      move_to_root: true,
    });
    expect(result.current.canUndo).toBe(false);
    expect(result.current.canRedo).toBe(true);

    patchSpy.mockClear();
    await act(async () => {
      const res = await result.current.redo();
      expect(res.applied).toBe(true);
    });

    expect(patchSpy).toHaveBeenCalledTimes(100);
    expect(patchSpy).toHaveBeenNthCalledWith(1, '/files/file-1', {
      folder_id: 'folder-dest',
      move_to_root: false,
    });
    expect(patchSpy).toHaveBeenNthCalledWith(100, '/files/file-100', {
      folder_id: 'folder-dest',
      move_to_root: false,
    });
  });

  it('handles create_folder followed by copy/move in exact LIFO undo and FIFO redo order preserving folder ID', async () => {
    const calls: string[] = [];
    vi.spyOn(apiClient, 'delete').mockImplementation(async (path) => {
      calls.push(`DELETE ${path}`);
    });
    vi.spyOn(apiClient, 'post').mockImplementation(async (path, body) => {
      calls.push(`POST ${path} ${JSON.stringify(body)}`);
      return { status: 'restored' };
    });

    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <FileHistoryProvider userId="user-order">{children}</FileHistoryProvider>
    );
    const { result } = renderHook(() => useFileHistory(), { wrapper });

    act(() => {
      result.current.record({
        type: 'create_folder',
        id: 'folder-new',
        name: 'Destino',
        parentFolderId: null,
      });
      result.current.record({
        type: 'copy',
        items: [
          { itemType: 'folder', createdId: 'copied-dir-1', name: 'Sub' },
          { itemType: 'file', createdId: 'copied-file-1', name: 'doc.txt' },
        ],
      });
    });

    // Undo #1 reverts copy (files first, then folders)
    await act(async () => {
      await result.current.undo();
    });
    expect(calls).toEqual(['DELETE /files/copied-file-1', 'DELETE /folders/copied-dir-1']);

    // Undo #2 soft-deletes created folder
    calls.length = 0;
    await act(async () => {
      await result.current.undo();
    });
    expect(calls).toEqual(['DELETE /folders/folder-new']);

    // Redo #1 restores created folder with exact same ID via /trash/restore
    calls.length = 0;
    await act(async () => {
      await result.current.redo();
    });
    expect(calls).toEqual(['POST /trash/restore {"item_type":"folder","item_id":"folder-new"}']);

    // Redo #2 restores copied items (folders first, then files)
    calls.length = 0;
    await act(async () => {
      await result.current.redo();
    });
    expect(calls).toEqual([
      'POST /trash/restore {"item_type":"folder","item_id":"copied-dir-1"}',
      'POST /trash/restore {"item_type":"file","item_id":"copied-file-1"}',
    ]);
  });

  it('restores folders before files on delete undo and soft-deletes files before folders on delete redo', async () => {
    const calls: string[] = [];
    vi.spyOn(apiClient, 'post').mockImplementation(async (path, body) => {
      calls.push(`POST ${path} ${JSON.stringify(body)}`);
      return { status: 'restored' };
    });
    vi.spyOn(apiClient, 'delete').mockImplementation(async (path) => {
      calls.push(`DELETE ${path}`);
    });

    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <FileHistoryProvider userId="user-del">{children}</FileHistoryProvider>
    );
    const { result } = renderHook(() => useFileHistory(), { wrapper });

    act(() => {
      result.current.record({
        type: 'delete',
        items: [
          { itemType: 'file', id: 'f-1' },
          { itemType: 'folder', id: 'd-1' },
        ],
      });
    });

    await act(async () => {
      await result.current.undo();
    });
    expect(calls).toEqual([
      'POST /trash/restore {"item_type":"folder","item_id":"d-1"}',
      'POST /trash/restore {"item_type":"file","item_id":"f-1"}',
    ]);

    calls.length = 0;
    await act(async () => {
      await result.current.redo();
    });
    expect(calls).toEqual(['DELETE /files/f-1', 'DELETE /folders/d-1']);
  });

  it('guards against concurrent re-entrant undo presses while a batch is still applying', async () => {
    let resolveDelete!: () => void;
    const deleteSpy = vi.spyOn(apiClient, 'delete').mockImplementation(
      () =>
        new Promise<void>((resolve) => {
          resolveDelete = resolve;
        })
    );

    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <FileHistoryProvider userId="user-guard">{children}</FileHistoryProvider>
    );
    const { result } = renderHook(() => useFileHistory(), { wrapper });

    act(() => {
      result.current.record({ type: 'create_folder', id: 'f-1', name: 'A', parentFolderId: null });
      result.current.record({ type: 'create_folder', id: 'f-2', name: 'B', parentFolderId: null });
    });

    let firstPromise!: ReturnType<typeof result.current.undo>;
    let secondResult!: Awaited<ReturnType<typeof result.current.undo>>;
    await act(async () => {
      firstPromise = result.current.undo();
      secondResult = await result.current.undo();
    });

    // Second concurrent undo is ignored while first is in flight
    expect(secondResult).toEqual({ applied: false });
    expect(deleteSpy).toHaveBeenCalledTimes(1);
    expect(deleteSpy).toHaveBeenCalledWith('/folders/f-2');

    await act(async () => {
      resolveDelete();
      const firstResult = await firstPromise;
      expect(firstResult.applied).toBe(true);
    });

    expect(result.current.undoStack).toHaveLength(1);
    expect(result.current.undoStack[0]).toMatchObject({ id: 'f-1' });
  });

  it('namespaces sessionStorage per userId, hydrates within same tab, and clears on logout or user change', () => {
    const entry: FileHistoryEntry = {
      type: 'delete',
      items: [{ itemType: 'file', id: 'file-1' }],
    };

    let latestCtx!: ReturnType<typeof useFileHistory>;
    function Consumer() {
      latestCtx = useFileHistory();
      return null;
    }

    const firstMount = render(
      <FileHistoryProvider userId="user-A">
        <Consumer />
      </FileHistoryProvider>
    );

    act(() => {
      latestCtx.record(entry);
    });

    const keyA = getFileHistoryStorageKey('user-A');
    expect(window.sessionStorage.getItem(keyA)).toContain('file-1');

    // Remounting in the same tab for user-A hydrates from sessionStorage
    firstMount.unmount();
    const secondMount = render(
      <FileHistoryProvider userId="user-A">
        <Consumer />
      </FileHistoryProvider>
    );
    expect(latestCtx.undoStack).toEqual([entry]);

    // Switching to user-B clears user-A's storage and isolates user-B's stack
    secondMount.rerender(
      <FileHistoryProvider userId="user-B">
        <Consumer />
      </FileHistoryProvider>
    );
    expect(window.sessionStorage.getItem(keyA)).toBeNull();
    expect(latestCtx.undoStack).toEqual([]);

    act(() => {
      latestCtx.record({
        type: 'create_folder',
        id: 'folder-B',
        name: 'B',
        parentFolderId: null,
      });
    });
    const keyB = getFileHistoryStorageKey('user-B');
    expect(window.sessionStorage.getItem(keyB)).toContain('folder-B');

    // Logging out (userId -> null) clears user-B's sessionStorage and in-memory history
    secondMount.rerender(
      <FileHistoryProvider userId={null}>
        <Consumer />
      </FileHistoryProvider>
    );
    expect(window.sessionStorage.getItem(keyB)).toBeNull();
    expect(latestCtx.undoStack).toEqual([]);
    expect(latestCtx.redoStack).toEqual([]);
  });
});
