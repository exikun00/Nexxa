import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { act, render, screen, waitFor } from '@testing-library/react';
import { MAX_CONCURRENT_UPLOADS, MAX_RECENT_HISTORY, UploadProvider, useUploads } from '../useUploads';
import { FileClipboardProvider, useFileClipboard } from '../useFileClipboard';
import { AuthProvider, useAuth } from '../useAuth';
import { ThemeProvider } from '../useTheme';
import { ToastProvider } from '../../components/ui/Toast';
import { apiClient, ApiError } from '../../api/apiClient';
import * as filesApi from '../../features/files/filesApi';
import type { FileItem, UserProfile } from '../../types/api';

function makeFileItem(id: string, name: string, folderId: string | null = null): FileItem {
  return {
    id,
    folder_id: folderId,
    name,
    mime_type: 'text/plain',
    size_bytes: 10,
    sha256: `sha-${id}`,
    is_plain_text: true,
    is_previewable: false,
    created_at: '2026-12-11T00:00:00Z',
    updated_at: '2026-12-11T00:00:00Z',
  };
}

describe('useUploads & uploadFileWithProgress stability', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    vi.spyOn(window, 'fetch').mockResolvedValue(
      new Response(JSON.stringify({ status: 'ok', max_upload_bytes: 512 * 1024 * 1024 }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    );
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('enforces max 3 concurrent uploads for 50 queued files, never truncates active/queued tasks, trims only finished history >40, and manages beforeunload', async () => {
    type DeferredUpload = {
      file: File;
      resolve: (item: FileItem) => void;
      reject: (err: Error) => void;
    };

    const inFlight: DeferredUpload[] = [];
    let maxObservedConcurrency = 0;

    vi.spyOn(filesApi, 'uploadFileWithProgress').mockImplementation((file, _folderId) => {
      let resolveFn!: (item: FileItem) => void;
      let rejectFn!: (err: Error) => void;
      const promise = new Promise<FileItem>((resolve, reject) => {
        resolveFn = resolve;
        rejectFn = reject;
      });
      const entry: DeferredUpload = {
        file,
        resolve: (item) => {
          const idx = inFlight.indexOf(entry);
          if (idx !== -1) inFlight.splice(idx, 1);
          resolveFn(item);
        },
        reject: (err) => {
          const idx = inFlight.indexOf(entry);
          if (idx !== -1) inFlight.splice(idx, 1);
          rejectFn(err);
        },
      };
      inFlight.push(entry);
      if (inFlight.length > maxObservedConcurrency) {
        maxObservedConcurrency = inFlight.length;
      }
      return {
        promise,
        abort: () => entry.reject(new ApiError(0, 'ABORTED', 'Subida cancelada.')),
      };
    });

    const addEventSpy = vi.spyOn(window, 'addEventListener');
    const removeEventSpy = vi.spyOn(window, 'removeEventListener');

    let latestCtx!: ReturnType<typeof useUploads>;
    function Harness() {
      latestCtx = useUploads();
      return (
        <div>
          <span data-testid="total">{latestCtx.tasks.length}</span>
          <span data-testid="active">{latestCtx.activeCount}</span>
          <span data-testid="uploading">{latestCtx.uploadingCount}</span>
          <span data-testid="completed">{latestCtx.completedCount}</span>
        </div>
      );
    }

    render(
      <ToastProvider>
        <UploadProvider>
          <Harness />
        </UploadProvider>
      </ToastProvider>
    );

    const fiftyFiles = Array.from({ length: 50 }, (_, i) => new File(['abc'], `doc-${i + 1}.txt`));

    act(() => {
      latestCtx.enqueueFiles(fiftyFiles, null);
    });

    // Max 3 active XHRs at once, all 50 tasks preserved (no truncation of active/queued)
    expect(inFlight).toHaveLength(MAX_CONCURRENT_UPLOADS);
    expect(maxObservedConcurrency).toBe(MAX_CONCURRENT_UPLOADS);
    expect(screen.getByTestId('total')).toHaveTextContent('50');
    expect(screen.getByTestId('active')).toHaveTextContent('50');
    expect(screen.getByTestId('uploading')).toHaveTextContent('3');
    expect(addEventSpy).toHaveBeenCalledWith('beforeunload', expect.any(Function));

    // Resolve all 50 uploads wave by wave
    let counter = 0;
    while (inFlight.length > 0) {
      const batch = [...inFlight];
      await act(async () => {
        for (const item of batch) {
          counter += 1;
          item.resolve(makeFileItem(`f-${counter}`, item.file.name));
        }
        await Promise.resolve();
      });
      expect(inFlight.length).toBeLessThanOrEqual(MAX_CONCURRENT_UPLOADS);
    }

    expect(counter).toBe(50);
    expect(maxObservedConcurrency).toBe(MAX_CONCURRENT_UPLOADS);

    await waitFor(() => {
      expect(screen.getByTestId('active')).toHaveTextContent('0');
      // Only finished history trimmed to MAX_RECENT_HISTORY (40)
      expect(screen.getByTestId('total')).toHaveTextContent(String(MAX_RECENT_HISTORY));
      expect(screen.getByTestId('completed')).toHaveTextContent(String(MAX_RECENT_HISTORY));
    });

    expect(removeEventSpy).toHaveBeenCalledWith('beforeunload', expect.any(Function));
  });

  it('refreshes JWT once on XHR 401 and retries transparently without calling triggerUnauthorized', async () => {
    const sentAuthHeaders: Array<string | undefined> = [];
    let attempt = 0;

    class MockXMLHttpRequest {
      status = 0;
      responseText = '';
      withCredentials = false;
      upload: { onprogress: ((ev: ProgressEvent) => void) | null } = { onprogress: null };
      onload: (() => void) | null = null;
      onerror: (() => void) | null = null;
      onabort: (() => void) | null = null;
      private headers: Record<string, string> = {};

      open() {}
      setRequestHeader(key: string, value: string) {
        this.headers[key] = value;
      }
      send() {
        attempt += 1;
        sentAuthHeaders.push(this.headers['Authorization']);
        queueMicrotask(() => {
          if (attempt === 1) {
            this.status = 401;
            this.responseText = JSON.stringify({
              error: { code: 'UNAUTHORIZED', message: 'Token expirado.' },
            });
          } else {
            this.status = 201;
            this.responseText = JSON.stringify(makeFileItem('ok-1', 'video.mp4'));
          }
          this.onload?.();
        });
      }
      abort() {
        this.onabort?.();
      }
    }

    const originalXHR = globalThis.XMLHttpRequest;
    globalThis.XMLHttpRequest = MockXMLHttpRequest as unknown as typeof XMLHttpRequest;

    try {
      apiClient.setAccessToken('expired-jwt');
      const unauthorizedSpy = vi.spyOn(apiClient, 'triggerUnauthorized').mockImplementation(() => {});
      const refreshSpy = vi.spyOn(apiClient, 'refreshSession').mockImplementation(async () => {
        apiClient.setAccessToken('fresh-jwt');
        return {
          access_token: 'fresh-jwt',
          expires_in_seconds: 900,
          user: {
            id: 'u1',
            username: 'angel',
            must_change_password: false,
            theme_color: 'periwinkle',
            theme_mode: 'light',
            created_at: '2026-12-11T00:00:00Z',
            updated_at: '2026-12-11T00:00:00Z',
          },
        };
      });

      const file = new File(['data'], 'video.mp4', { type: 'video/mp4' });
      const handle = filesApi.uploadFileWithProgress(file, null, () => {});
      const uploaded = await handle.promise;

      expect(uploaded.id).toBe('ok-1');
      expect(refreshSpy).toHaveBeenCalledTimes(1);
      expect(unauthorizedSpy).not.toHaveBeenCalled();
      expect(sentAuthHeaders).toEqual(['Bearer expired-jwt', 'Bearer fresh-jwt']);
    } finally {
      globalThis.XMLHttpRequest = originalXHR;
    }
  });

  it('calls triggerUnauthorized when XHR 401 refresh fails definitively', async () => {
    class Always401XHR {
      status = 401;
      responseText = JSON.stringify({
        error: { code: 'UNAUTHORIZED', message: 'Sesión expirada.' },
      });
      withCredentials = false;
      upload: { onprogress: ((ev: ProgressEvent) => void) | null } = { onprogress: null };
      onload: (() => void) | null = null;
      onerror: (() => void) | null = null;
      onabort: (() => void) | null = null;
      open() {}
      setRequestHeader() {}
      send() {
        queueMicrotask(() => this.onload?.());
      }
      abort() {}
    }

    const originalXHR = globalThis.XMLHttpRequest;
    globalThis.XMLHttpRequest = Always401XHR as unknown as typeof XMLHttpRequest;

    try {
      const unauthorizedSpy = vi.spyOn(apiClient, 'triggerUnauthorized').mockImplementation(() => {});
      const refreshSpy = vi.spyOn(apiClient, 'refreshSession').mockResolvedValue(null);

      const handle = filesApi.uploadFileWithProgress(new File(['x'], 'doc.txt'), null, () => {});
      await expect(handle.promise).rejects.toThrow(/sesión expirada/i);

      expect(refreshSpy).toHaveBeenCalledTimes(1);
      expect(unauthorizedSpy).toHaveBeenCalledWith('session_revoked');
    } finally {
      globalThis.XMLHttpRequest = originalXHR;
    }
  });

  it('propagates transient 503 refresh errors on XHR 401 without calling triggerUnauthorized', async () => {
    class Always401XHR {
      status = 401;
      responseText = JSON.stringify({
        error: { code: 'UNAUTHORIZED', message: 'Token expirado.' },
      });
      withCredentials = false;
      upload: { onprogress: ((ev: ProgressEvent) => void) | null } = { onprogress: null };
      onload: (() => void) | null = null;
      onerror: (() => void) | null = null;
      onabort: (() => void) | null = null;
      open() {}
      setRequestHeader() {}
      send() {
        queueMicrotask(() => this.onload?.());
      }
      abort() {}
    }

    const originalXHR = globalThis.XMLHttpRequest;
    globalThis.XMLHttpRequest = Always401XHR as unknown as typeof XMLHttpRequest;

    try {
      apiClient.setAccessToken('still-valid-memory-jwt');
      const unauthorizedSpy = vi.spyOn(apiClient, 'triggerUnauthorized').mockImplementation(() => {});
      const refreshSpy = vi
        .spyOn(apiClient, 'refreshSession')
        .mockRejectedValue(new ApiError(503, 'HTTP_ERROR', 'Service Unavailable'));

      const handle = filesApi.uploadFileWithProgress(new File(['x'], 'doc.txt'), null, () => {});
      await expect(handle.promise).rejects.toMatchObject({
        name: 'ApiError',
        status: 503,
      });

      expect(refreshSpy).toHaveBeenCalledTimes(1);
      expect(unauthorizedSpy).not.toHaveBeenCalled();
      expect(apiClient.getAccessToken()).toBe('still-valid-memory-jwt');
    } finally {
      apiClient.setAccessToken(null);
      globalThis.XMLHttpRequest = originalXHR;
    }
  });

  it('shows a clear human alert on 507 STORAGE_QUOTA_EXCEEDED and marks task as error without retrying', async () => {
    const uploadSpy = vi.spyOn(filesApi, 'uploadFileWithProgress').mockImplementation(() => ({
      promise: Promise.reject(
        new ApiError(507, 'STORAGE_QUOTA_EXCEEDED', 'Cuota de almacenamiento excedida.')
      ),
      abort: vi.fn(),
    }));

    let latestCtx!: ReturnType<typeof useUploads>;
    function Harness() {
      latestCtx = useUploads();
      return (
        <div>
          {latestCtx.tasks.map((t) => (
            <div key={t.id} data-testid={`task-${t.name}`}>
              {t.status}:{t.error}
            </div>
          ))}
        </div>
      );
    }

    render(
      <ToastProvider>
        <UploadProvider>
          <Harness />
        </UploadProvider>
      </ToastProvider>
    );

    act(() => {
      latestCtx.enqueueFiles([new File(['big'], 'archivo.zip')], null);
    });

    expect(
      await screen.findByText(/^no hay suficiente espacio disponible para subir este archivo\.$/i)
    ).toBeInTheDocument();

    await waitFor(() => {
      expect(screen.getByTestId('task-archivo.zip')).toHaveTextContent(
        'error:No hay suficiente espacio disponible para subir este archivo.'
      );
    });
    expect(uploadSpy).toHaveBeenCalledTimes(1);
  });

  it('orchestrates parent-to-child folder creation, reuses existing folders on 409 conflict, and uploads child files into resolved folder_id', async () => {
    const postSpy = vi.spyOn(apiClient, 'post').mockImplementation(async (path, body) => {
      if (path === '/folders') {
        const { name, parent_id } = body as { name: string; parent_id: string | null };
        if (name === 'Existente' && parent_id === 'root-1') {
          throw new ApiError(409, 'CONFLICT', 'Ya existe una carpeta con ese nombre.');
        }
        return {
          id: `dir-${name}`,
          parent_id,
          name,
          created_at: '2026-12-11T00:00:00Z',
          updated_at: '2026-12-11T00:00:00Z',
        };
      }
      return {};
    });

    vi.spyOn(apiClient, 'get').mockResolvedValue({
      folder: null,
      breadcrumbs: [],
      folders: [
        {
          id: 'existing-id-1',
          parent_id: 'root-1',
          name: 'Existente',
          created_at: '2026-12-11T00:00:00Z',
          updated_at: '2026-12-11T00:00:00Z',
        },
      ],
      files: [],
    });

    const uploadCalls: Array<{ name: string; folderId: string | null }> = [];
    vi.spyOn(filesApi, 'uploadFileWithProgress').mockImplementation((file, folderId) => {
      uploadCalls.push({ name: file.name, folderId });
      return {
        promise: Promise.resolve(makeFileItem(`f-${file.name}`, file.name, folderId)),
        abort: vi.fn(),
      };
    });

    let latestCtx!: ReturnType<typeof useUploads>;
    function Harness() {
      latestCtx = useUploads();
      return null;
    }

    render(
      <ToastProvider>
        <UploadProvider>
          <Harness />
        </UploadProvider>
      </ToastProvider>
    );

    const childFile = new File(['hello'], 'foto.jpg', { type: 'image/jpeg' });
    await act(async () => {
      await latestCtx.enqueueBatch(
        {
          folders: ['Existente', 'Existente/Sub'],
          files: [{ file: childFile, relativeDir: 'Existente/Sub' }],
        },
        'root-1'
      );
    });

    expect(postSpy).toHaveBeenNthCalledWith(1, '/folders', { name: 'Existente', parent_id: 'root-1' });
    expect(postSpy).toHaveBeenNthCalledWith(2, '/folders', { name: 'Sub', parent_id: 'existing-id-1' });

    await waitFor(() => {
      expect(uploadCalls).toEqual([{ name: 'foto.jpg', folderId: 'dir-Sub' }]);
    });
  });

  it('reuses existing folder on NAME_CONFLICT code and fails cleanly without creating (1)..(5) variants when getExistingChildren fails', async () => {
    const postSpy = vi.spyOn(apiClient, 'post').mockImplementation(async (path, body) => {
      if (path === '/folders') {
        const { name, parent_id } = body as { name: string; parent_id: string | null };
        if (name === 'Duplicada') {
          throw new ApiError(409, 'NAME_CONFLICT', 'Ya existe una carpeta con ese nombre.');
        }
        return {
          id: `dir-${name}`,
          parent_id,
          name,
          created_at: '2026-12-11T00:00:00Z',
          updated_at: '2026-12-11T00:00:00Z',
        };
      }
      return {};
    });

    vi.spyOn(apiClient, 'get').mockRejectedValue(
      new ApiError(500, 'CHILDREN_FETCH_ERROR', 'No se pudo listar el directorio padre.')
    );

    const uploadSpy = vi.spyOn(filesApi, 'uploadFileWithProgress').mockImplementation((file, folderId) => ({
      promise: Promise.resolve(makeFileItem(`f-${file.name}`, file.name, folderId)),
      abort: vi.fn(),
    }));

    let latestCtx!: ReturnType<typeof useUploads>;
    function Harness() {
      latestCtx = useUploads();
      return null;
    }

    render(
      <ToastProvider>
        <UploadProvider>
          <Harness />
        </UploadProvider>
      </ToastProvider>
    );

    const childFile = new File(['hello'], 'doc.txt', { type: 'text/plain' });
    await act(async () => {
      await latestCtx.enqueueBatch(
        {
          folders: ['Duplicada', 'Duplicada/Hija'],
          files: [{ file: childFile, relativeDir: 'Duplicada/Hija' }],
        },
        'root-1'
      );
    });

    // Must NOT create "Duplicada (1)".."(5)" variants or attempt to create child folder or upload child file
    expect(postSpy).toHaveBeenCalledTimes(1);
    expect(postSpy).toHaveBeenCalledWith('/folders', { name: 'Duplicada', parent_id: 'root-1' });
    expect(uploadSpy).not.toHaveBeenCalled();

    // Must surface the real lookup error to the user
    expect(await screen.findByText(/no se pudo listar el directorio padre/i)).toBeInTheDocument();
  });

  it('matches NAME_CONFLICT error code even without status 409 to resolve existing folder', async () => {
    const postSpy = vi.spyOn(apiClient, 'post').mockImplementation(async (path, body) => {
      if (path === '/folders') {
        const { name, parent_id } = body as { name: string; parent_id: string | null };
        if (name === 'Compartida') {
          throw new ApiError(400, 'NAME_CONFLICT', 'Conflicto de nombre.');
        }
        return {
          id: `dir-${name}`,
          parent_id,
          name,
          created_at: '2026-12-11T00:00:00Z',
          updated_at: '2026-12-11T00:00:00Z',
        };
      }
      return {};
    });

    vi.spyOn(apiClient, 'get').mockResolvedValue({
      folder: null,
      breadcrumbs: [],
      folders: [
        {
          id: 'existing-compartida',
          parent_id: null,
          name: 'Compartida',
          created_at: '2026-12-11T00:00:00Z',
          updated_at: '2026-12-11T00:00:00Z',
        },
      ],
      files: [],
    });

    const uploadCalls: Array<{ name: string; folderId: string | null }> = [];
    vi.spyOn(filesApi, 'uploadFileWithProgress').mockImplementation((file, folderId) => {
      uploadCalls.push({ name: file.name, folderId });
      return {
        promise: Promise.resolve(makeFileItem(`f-${file.name}`, file.name, folderId)),
        abort: vi.fn(),
      };
    });

    let latestCtx!: ReturnType<typeof useUploads>;
    function Harness() {
      latestCtx = useUploads();
      return null;
    }

    render(
      <ToastProvider>
        <UploadProvider>
          <Harness />
        </UploadProvider>
      </ToastProvider>
    );

    const childFile = new File(['data'], 'archivo.txt', { type: 'text/plain' });
    await act(async () => {
      await latestCtx.enqueueBatch(
        {
          folders: ['Compartida'],
          files: [{ file: childFile, relativeDir: 'Compartida' }],
        },
        null
      );
    });

    expect(postSpy).toHaveBeenCalledTimes(1);
    await waitFor(() => {
      expect(uploadCalls).toEqual([{ name: 'archivo.txt', folderId: 'existing-compartida' }]);
    });
  });

  it('aborts active XHR uploads, clears upload queue, and clears FileClipboardProvider on logout or session revocation', async () => {
    const authUser: UserProfile = {
      id: 'user-logout-1',
      username: 'angel',
      must_change_password: false,
      theme_color: 'periwinkle',
      theme_mode: 'light',
      created_at: '2026-12-11T00:00:00Z',
      updated_at: '2026-12-11T00:00:00Z',
    };

    vi.spyOn(apiClient, 'refreshSession').mockImplementation(async () => {
      apiClient.setAccessToken('active-jwt');
      return {
        access_token: 'active-jwt',
        expires_in_seconds: 900,
        user: authUser,
      };
    });
    vi.spyOn(apiClient, 'post').mockResolvedValue(undefined);

    const abortSpies: Array<ReturnType<typeof vi.fn>> = [];
    const uploadSpy = vi.spyOn(filesApi, 'uploadFileWithProgress').mockImplementation(() => {
      let rejectFn!: (err: Error) => void;
      const promise = new Promise<FileItem>((_resolve, reject) => {
        rejectFn = reject;
      });
      const abort = vi.fn(() => {
        rejectFn(new ApiError(0, 'ABORTED', 'Subida cancelada.'));
      });
      abortSpies.push(abort);
      return { promise, abort };
    });

    let latestAuth!: ReturnType<typeof useAuth>;
    let latestUploads!: ReturnType<typeof useUploads>;
    let latestClipboard!: ReturnType<typeof useFileClipboard>;

    function Harness() {
      latestAuth = useAuth();
      latestUploads = useUploads();
      latestClipboard = useFileClipboard();
      return (
        <div>
          <span data-testid="user-id">{latestAuth.user?.id ?? 'none'}</span>
          <span data-testid="tasks-count">{latestUploads.tasks.length}</span>
          <span data-testid="active-count">{latestUploads.activeCount}</span>
          <span data-testid="clipboard-count">{latestClipboard.clipboard?.items.length ?? 0}</span>
        </div>
      );
    }

    render(
      <ToastProvider>
        <ThemeProvider>
          <AuthProvider>
            <UploadProvider>
              <FileClipboardProvider>
                <Harness />
              </FileClipboardProvider>
            </UploadProvider>
          </AuthProvider>
        </ThemeProvider>
      </ToastProvider>
    );

    await waitFor(() => {
      expect(screen.getByTestId('user-id')).toHaveTextContent('user-logout-1');
    });

    // Enqueue 5 files (3 active XHRs + 2 queued) and populate clipboard with private file reference
    act(() => {
      latestUploads.enqueueFiles(
        Array.from({ length: 5 }, (_, i) => new File(['secret'], `private-${i + 1}.pdf`)),
        'private-folder-1'
      );
      latestClipboard.setClipboard({
        mode: 'cut',
        items: [
          {
            type: 'file',
            id: 'secret-file-1',
            name: 'bank-statement.pdf',
            sourceFolderId: 'private-folder-1',
          },
        ],
      });
    });

    expect(uploadSpy).toHaveBeenCalledTimes(3);
    expect(screen.getByTestId('tasks-count')).toHaveTextContent('5');
    expect(screen.getByTestId('active-count')).toHaveTextContent('5');
    expect(screen.getByTestId('clipboard-count')).toHaveTextContent('1');

    // Trigger logout -> active XHRs must be aborted, queued items never started, tasks and clipboard emptied
    await act(async () => {
      await latestAuth.logout();
    });

    await waitFor(() => {
      expect(screen.getByTestId('user-id')).toHaveTextContent('none');
      expect(screen.getByTestId('tasks-count')).toHaveTextContent('0');
      expect(screen.getByTestId('active-count')).toHaveTextContent('0');
      expect(screen.getByTestId('clipboard-count')).toHaveTextContent('0');
    });

    expect(abortSpies).toHaveLength(3);
    for (const spy of abortSpies) {
      expect(spy).toHaveBeenCalledTimes(1);
    }
    // The 2 queued files must NOT have been started after aborting the 3 active ones
    expect(uploadSpy).toHaveBeenCalledTimes(3);
    expect(latestClipboard.clipboard).toBeNull();
  });

  it('aborts active XHR uploads and clears clipboard immediately on unauthorized session revocation', async () => {
    const authUser: UserProfile = {
      id: 'user-revoked-1',
      username: 'angel',
      must_change_password: false,
      theme_color: 'periwinkle',
      theme_mode: 'light',
      created_at: '2026-12-11T00:00:00Z',
      updated_at: '2026-12-11T00:00:00Z',
    };

    vi.spyOn(apiClient, 'refreshSession').mockImplementation(async () => {
      apiClient.setAccessToken('revokable-jwt');
      return {
        access_token: 'revokable-jwt',
        expires_in_seconds: 900,
        user: authUser,
      };
    });

    const abortSpy = vi.fn();
    vi.spyOn(filesApi, 'uploadFileWithProgress').mockImplementation(() => {
      let rejectFn!: (err: Error) => void;
      const promise = new Promise<FileItem>((_resolve, reject) => {
        rejectFn = reject;
      });
      return {
        promise,
        abort: () => {
          abortSpy();
          rejectFn(new ApiError(0, 'ABORTED', 'Subida cancelada.'));
        },
      };
    });

    let latestUploads!: ReturnType<typeof useUploads>;
    let latestClipboard!: ReturnType<typeof useFileClipboard>;

    function Harness() {
      const { user } = useAuth();
      latestUploads = useUploads();
      latestClipboard = useFileClipboard();
      return (
        <div>
          <span data-testid="revoked-user">{user?.id ?? 'none'}</span>
          <span data-testid="revoked-tasks">{latestUploads.tasks.length}</span>
          <span data-testid="revoked-clip">{latestClipboard.clipboard?.items.length ?? 0}</span>
        </div>
      );
    }

    render(
      <ToastProvider>
        <ThemeProvider>
          <AuthProvider>
            <UploadProvider>
              <FileClipboardProvider>
                <Harness />
              </FileClipboardProvider>
            </UploadProvider>
          </AuthProvider>
        </ThemeProvider>
      </ToastProvider>
    );

    await waitFor(() => {
      expect(screen.getByTestId('revoked-user')).toHaveTextContent('user-revoked-1');
    });

    act(() => {
      latestUploads.enqueueFiles([new File(['top-secret'], 'keys.txt')], null);
      latestClipboard.setClipboard({
        mode: 'copy',
        items: [{ type: 'file', id: 'f-secret', name: 'keys.txt', sourceFolderId: null }],
      });
    });

    expect(screen.getByTestId('revoked-tasks')).toHaveTextContent('1');
    expect(screen.getByTestId('revoked-clip')).toHaveTextContent('1');

    act(() => {
      apiClient.triggerUnauthorized('session_revoked');
    });

    await waitFor(() => {
      expect(screen.getByTestId('revoked-user')).toHaveTextContent('none');
      expect(screen.getByTestId('revoked-tasks')).toHaveTextContent('0');
      expect(screen.getByTestId('revoked-clip')).toHaveTextContent('0');
    });
    expect(abortSpy).toHaveBeenCalledTimes(1);
    expect(latestClipboard.clipboard).toBeNull();
  });
});
