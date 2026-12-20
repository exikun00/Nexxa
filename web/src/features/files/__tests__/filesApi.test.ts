import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { apiClient, ApiError } from '../../../api/apiClient';
import { downloadAuthenticatedFile, requestPreviewTicket, uploadFileWithProgress } from '../filesApi';

describe('downloadAuthenticatedFile', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  afterEach(() => {
    vi.restoreAllMocks();
    document.body.innerHTML = '';
  });

  it('requests a single-use download ticket and triggers native browser streaming download without Blob buffering', async () => {
    const ticketUrl = '/api/v1/files/file-123/download?ticket=opaque-single-use-ticket';
    const postSpy = vi.spyOn(apiClient, 'post').mockResolvedValue({
      ticket: 'opaque-single-use-ticket',
      expires_in_seconds: 60,
      download_url: ticketUrl,
    });
    const fetchRawSpy = vi.spyOn(apiClient, 'fetchRaw');
    const origCreateObjectURL = URL.createObjectURL;
    const origRevokeObjectURL = URL.revokeObjectURL;
    const createObjectUrlSpy = vi.fn();
    const revokeObjectUrlSpy = vi.fn();
    Object.defineProperty(URL, 'createObjectURL', {
      configurable: true,
      writable: true,
      value: createObjectUrlSpy,
    });
    Object.defineProperty(URL, 'revokeObjectURL', {
      configurable: true,
      writable: true,
      value: revokeObjectUrlSpy,
    });

    try {
      let clickedAnchor: {
        href: string | null;
        download: string;
        rel: string;
        inDomDuringClick: boolean;
      } | null = null;

      const clickSpy = vi
        .spyOn(HTMLAnchorElement.prototype, 'click')
        .mockImplementation(function (this: HTMLAnchorElement) {
          clickedAnchor = {
            href: this.getAttribute('href'),
            download: this.download,
            rel: this.rel,
            inDomDuringClick: document.body.contains(this),
          };
        });

      await downloadAuthenticatedFile({ id: 'file-123', name: 'pelicula-4k.mkv' });

      expect(postSpy).toHaveBeenCalledTimes(1);
      expect(postSpy).toHaveBeenCalledWith('/files/file-123/download-ticket');
      expect(fetchRawSpy).not.toHaveBeenCalled();
      expect(createObjectUrlSpy).not.toHaveBeenCalled();
      expect(revokeObjectUrlSpy).not.toHaveBeenCalled();

      expect(clickSpy).toHaveBeenCalledTimes(1);
      expect(clickedAnchor).toEqual({
        href: ticketUrl,
        download: 'pelicula-4k.mkv',
        rel: 'noopener noreferrer',
        inDomDuringClick: true,
      });
      expect(document.body.querySelector('a')).toBeNull();
    } finally {
      Object.defineProperty(URL, 'createObjectURL', {
        configurable: true,
        writable: true,
        value: origCreateObjectURL,
      });
      Object.defineProperty(URL, 'revokeObjectURL', {
        configurable: true,
        writable: true,
        value: origRevokeObjectURL,
      });
    }
  });

  it('propagates ApiError explicitly without falling back to fetchRaw or res.blob()', async () => {
    const err = new ApiError(404, 'NOT_FOUND', 'Archivo no encontrado.');
    const postSpy = vi.spyOn(apiClient, 'post').mockRejectedValue(err);
    const fetchRawSpy = vi.spyOn(apiClient, 'fetchRaw');
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click');

    await expect(
      downloadAuthenticatedFile({ id: 'missing-id', name: 'secreto.zip' })
    ).rejects.toBe(err);

    expect(postSpy).toHaveBeenCalledWith('/files/missing-id/download-ticket');
    expect(fetchRawSpy).not.toHaveBeenCalled();
    expect(clickSpy).not.toHaveBeenCalled();
  });

  it('rejects with ApiError if server returns a ticket payload without download_url', async () => {
    vi.spyOn(apiClient, 'post').mockResolvedValue({
      ticket: 'abc',
      expires_in_seconds: 60,
      download_url: '',
    });
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click');

    await expect(
      downloadAuthenticatedFile({ id: 'file-1', name: 'broken.bin' })
    ).rejects.toMatchObject({
      name: 'ApiError',
      status: 500,
      code: 'INVALID_DOWNLOAD_TICKET',
    });
    expect(clickSpy).not.toHaveBeenCalled();
  });
});

describe('requestPreviewTicket', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('requests active and trashed preview tickets without calling fetchRaw', async () => {
    const postSpy = vi
      .spyOn(apiClient, 'post')
      .mockResolvedValueOnce({
        ticket: 'pv-tok-1',
        expires_in_seconds: 60,
        preview_url: '/api/v1/files/vid-1/preview?ticket=pv-tok-1',
      })
      .mockResolvedValueOnce({
        ticket: 'pv-tok-trash',
        expires_in_seconds: 60,
        preview_url: '/api/v1/trash/files/vid-2/preview?ticket=pv-tok-trash',
      });
    const fetchRawSpy = vi.spyOn(apiClient, 'fetchRaw');
    const controller = new AbortController();

    const active = await requestPreviewTicket('vid-1', { signal: controller.signal });
    expect(active.preview_url).toBe('/api/v1/files/vid-1/preview?ticket=pv-tok-1');
    expect(postSpy).toHaveBeenNthCalledWith(1, '/files/vid-1/preview-ticket', undefined, {
      signal: controller.signal,
    });

    const trashed = await requestPreviewTicket('vid-2', { trashed: true });
    expect(trashed.preview_url).toBe('/api/v1/trash/files/vid-2/preview?ticket=pv-tok-trash');
    expect(postSpy).toHaveBeenNthCalledWith(2, '/trash/files/vid-2/preview-ticket', undefined, {
      signal: undefined,
    });
    expect(fetchRawSpy).not.toHaveBeenCalled();
  });

  it('propagates errors and rejects payloads missing preview_url', async () => {
    const err = new ApiError(415, 'PREVIEW_NOT_SUPPORTED', 'No soportado.');
    vi.spyOn(apiClient, 'post').mockRejectedValueOnce(err).mockResolvedValueOnce({
      ticket: 'bad',
      expires_in_seconds: 60,
      preview_url: '',
    });

    await expect(requestPreviewTicket('f-1')).rejects.toBe(err);
    await expect(requestPreviewTicket('f-2')).rejects.toMatchObject({
      name: 'ApiError',
      status: 500,
      code: 'INVALID_PREVIEW_TICKET',
    });
  });
});

describe('uploadFileWithProgress', () => {
  const OriginalXHR = globalThis.XMLHttpRequest;

  afterEach(() => {
    globalThis.XMLHttpRequest = OriginalXHR;
    apiClient.setAccessToken(null);
    vi.restoreAllMocks();
  });

  it('retries directly with a token rotated by another tab before calling refreshSession()', async () => {
    apiClient.setAccessToken('old-tab-token');
    const refreshSpy = vi.spyOn(apiClient, 'refreshSession');

    const seenAuthHeaders: Array<string | undefined> = [];
    const uploadedItem = {
      id: 'file-up-1',
      folder_id: null,
      name: 'video.mp4',
      mime_type: 'video/mp4',
      size_bytes: 128,
      sha256: 'abc',
      is_plain_text: false,
      is_previewable: true,
      created_at: '2026-12-20T00:00:00Z',
      updated_at: '2026-12-20T00:00:00Z',
    };

    class MockXHR {
      status = 0;
      responseText = '';
      withCredentials = false;
      headers: Record<string, string> = {};
      upload = { onprogress: null as ((ev: ProgressEvent) => void) | null };
      onload: (() => void) | null = null;
      onerror: (() => void) | null = null;
      onabort: (() => void) | null = null;

      open() {}
      setRequestHeader(k: string, v: string) {
        this.headers[k] = v;
      }
      abort() {}
      send() {
        seenAuthHeaders.push(this.headers['Authorization']);
        if (seenAuthHeaders.length === 1) {
          // Another tab rotates the token while this long upload is in flight
          apiClient.setAccessToken('rotated-by-other-tab');
          this.status = 401;
          this.responseText = JSON.stringify({ error: { code: 'UNAUTHORIZED', message: 'expired' } });
          this.onload?.();
          return;
        }
        this.status = 201;
        this.responseText = JSON.stringify(uploadedItem);
        this.onload?.();
      }
    }

    globalThis.XMLHttpRequest = MockXHR as unknown as typeof XMLHttpRequest;
    const progressValues: number[] = [];

    const handle = uploadFileWithProgress(
      new File(['hello'], 'video.mp4', { type: 'video/mp4' }),
      null,
      (p) => progressValues.push(p)
    );

    const result = await handle.promise;
    expect(result.id).toBe('file-up-1');
    expect(seenAuthHeaders).toEqual(['Bearer old-tab-token', 'Bearer rotated-by-other-tab']);
    expect(refreshSpy).not.toHaveBeenCalled();
    expect(progressValues).toEqual([0, 100]);
  });

  it('falls back to refreshSession() if the rotated-token retry also returns 401', async () => {
    apiClient.setAccessToken('token-v1');
    const refreshSpy = vi.spyOn(apiClient, 'refreshSession').mockImplementation(async () => {
      apiClient.setAccessToken('token-v3-refreshed');
      return {
        access_token: 'token-v3-refreshed',
        expires_in_seconds: 900,
        user: {
          id: 'u1',
          username: 'angel',
          must_change_password: false,
          theme_color: 'periwinkle',
          theme_mode: 'light',
          created_at: '2026-12-08T00:00:00Z',
          updated_at: '2026-12-08T00:00:00Z',
        },
      };
    });

    const seenAuthHeaders: Array<string | undefined> = [];
    const uploadedItem = {
      id: 'file-up-2',
      folder_id: null,
      name: 'doc.pdf',
      mime_type: 'application/pdf',
      size_bytes: 64,
      sha256: 'def',
      is_plain_text: false,
      is_previewable: true,
      created_at: '2026-12-20T00:00:00Z',
      updated_at: '2026-12-20T00:00:00Z',
    };

    class MockXHR {
      status = 0;
      responseText = '';
      withCredentials = false;
      headers: Record<string, string> = {};
      upload = { onprogress: null as ((ev: ProgressEvent) => void) | null };
      onload: (() => void) | null = null;
      onerror: (() => void) | null = null;
      onabort: (() => void) | null = null;

      open() {}
      setRequestHeader(k: string, v: string) {
        this.headers[k] = v;
      }
      abort() {}
      send() {
        seenAuthHeaders.push(this.headers['Authorization']);
        if (seenAuthHeaders.length === 1) {
          apiClient.setAccessToken('token-v2-stale');
          this.status = 401;
          this.responseText = JSON.stringify({ error: { code: 'UNAUTHORIZED', message: 'expired' } });
          this.onload?.();
          return;
        }
        if (seenAuthHeaders.length === 2) {
          this.status = 401;
          this.responseText = JSON.stringify({ error: { code: 'UNAUTHORIZED', message: 'also expired' } });
          this.onload?.();
          return;
        }
        this.status = 201;
        this.responseText = JSON.stringify(uploadedItem);
        this.onload?.();
      }
    }

    globalThis.XMLHttpRequest = MockXHR as unknown as typeof XMLHttpRequest;

    const result = await uploadFileWithProgress(
      new File(['pdf'], 'doc.pdf', { type: 'application/pdf' }),
      null,
      () => {}
    ).promise;

    expect(result.id).toBe('file-up-2');
    expect(refreshSpy).toHaveBeenCalledTimes(1);
    expect(seenAuthHeaders).toEqual([
      'Bearer token-v1',
      'Bearer token-v2-stale',
      'Bearer token-v3-refreshed',
    ]);
  });
});
