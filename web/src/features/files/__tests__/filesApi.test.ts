import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { apiClient, ApiError } from '../../../api/apiClient';
import { downloadAuthenticatedFile } from '../filesApi';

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
