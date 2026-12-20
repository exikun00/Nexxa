import { describe, expect, it } from 'vitest';
import {
  extractFromDataTransfer,
  extractFromFileList,
  type WebKitFileSystemDirectoryEntry,
  type WebKitFileSystemEntry,
  type WebKitFileSystemFileEntry,
} from '../droppedEntries';

function makeFileEntry(file: File): WebKitFileSystemFileEntry {
  return {
    isFile: true,
    isDirectory: false,
    name: file.name,
    file: (success) => success(file),
  };
}

function makeDirectoryEntry(
  name: string,
  children: WebKitFileSystemEntry[],
  batchSize = 100
): WebKitFileSystemDirectoryEntry {
  return {
    isFile: false,
    isDirectory: true,
    name,
    createReader: () => {
      let cursor = 0;
      return {
        readEntries: (success) => {
          if (cursor >= children.length) {
            success([]);
            return;
          }
          const slice = children.slice(cursor, cursor + batchSize);
          cursor += slice.length;
          success(slice);
        },
      };
    },
  };
}

function makeDataTransferWithEntries(entries: WebKitFileSystemEntry[]): DataTransfer {
  const items = entries.map((entry) => ({
    kind: 'file',
    type: '',
    webkitGetAsEntry: () => entry,
    getAsFile: () => null,
  }));

  return {
    items: items as unknown as DataTransferItemList,
    files: [] as unknown as FileList,
    types: ['Files'],
  } as unknown as DataTransfer;
}

describe('droppedEntries', () => {
  it('recursively traverses nested FileSystemDirectoryEntry trees, preserves empty folders, and handles >100 entries per directory', async () => {
    const manyEntries: WebKitFileSystemEntry[] = [];
    for (let i = 1; i <= 235; i++) {
      manyEntries.push(makeFileEntry(new File([`body-${i}`], `img-${i}.jpg`, { type: 'image/jpeg' })));
    }
    // Include OS junk files that should be ignored
    manyEntries.push(makeFileEntry(new File(['junk'], '.DS_Store')));
    manyEntries.push(makeFileEntry(new File(['junk'], 'Thumbs.db')));

    const nestedEmptyDir = makeDirectoryEntry('Vacia', []);
    const nestedSubDir = makeDirectoryEntry('Sub', [
      makeFileEntry(new File(['hello'], 'notas.txt', { type: 'text/plain' })),
      nestedEmptyDir,
    ]);
    const rootDir = makeDirectoryEntry('Proyecto', [...manyEntries, nestedSubDir], 100);
    const rootFile = makeFileEntry(new File(['top'], 'readme.md', { type: 'text/markdown' }));

    const dt = makeDataTransferWithEntries([rootDir, rootFile]);
    const result = await extractFromDataTransfer(dt);

    expect(result.folders).toEqual(['Proyecto', 'Proyecto/Sub', 'Proyecto/Sub/Vacia']);
    expect(result.files).toHaveLength(237);

    const rootReadme = result.files.find((f) => f.file.name === 'readme.md');
    expect(rootReadme?.relativeDir).toBe('');

    const nestedTxt = result.files.find((f) => f.file.name === 'notas.txt');
    expect(nestedTxt?.relativeDir).toBe('Proyecto/Sub');

    const img235 = result.files.find((f) => f.file.name === 'img-235.jpg');
    expect(img235?.relativeDir).toBe('Proyecto');

    expect(result.files.some((f) => f.file.name === '.DS_Store' || f.file.name === 'Thumbs.db')).toBe(false);
  });

  it('reconstructs parent-to-child folder hierarchy from webkitRelativePath', () => {
    const f1 = new File(['a'], 'a.txt', { type: 'text/plain' });
    Object.defineProperty(f1, 'webkitRelativePath', { value: 'Fotos/2026/Verano/a.txt' });

    const f2 = new File(['b'], 'b.txt', { type: 'text/plain' });
    Object.defineProperty(f2, 'webkitRelativePath', { value: 'Fotos\\2026\\b.txt' });

    const f3 = new File(['c'], 'solo.txt', { type: 'text/plain' });

    const junk = new File(['x'], 'desktop.ini');
    Object.defineProperty(junk, 'webkitRelativePath', { value: 'Fotos/desktop.ini' });

    const result = extractFromFileList([f1, f2, f3, junk]);

    expect(result.folders).toEqual(['Fotos', 'Fotos/2026', 'Fotos/2026/Verano']);
    expect(result.files).toHaveLength(3);
    expect(result.files.map((e) => ({ name: e.file.name, dir: e.relativeDir }))).toEqual([
      { name: 'a.txt', dir: 'Fotos/2026/Verano' },
      { name: 'b.txt', dir: 'Fotos/2026' },
      { name: 'solo.txt', dir: '' },
    ]);
  });

  it('falls back to dataTransfer.files when DataTransferItemList is unavailable', async () => {
    const file = new File(['hello'], 'manual.pdf', { type: 'application/pdf' });
    const dt = {
      items: undefined,
      files: [file] as unknown as FileList,
      types: ['Files'],
    } as unknown as DataTransfer;

    const result = await extractFromDataTransfer(dt);
    expect(result.folders).toEqual([]);
    expect(result.files).toHaveLength(1);
    expect(result.files[0].file.name).toBe('manual.pdf');
    expect(result.files[0].relativeDir).toBe('');
    expect(result.skippedCount).toBe(0);
  });

  it('tracks skippedCount for unreadable files and directories while excluding intentionally ignored system files', async () => {
    const validFile = makeFileEntry(new File(['ok'], 'valid.txt', { type: 'text/plain' }));
    const unreadableFile: WebKitFileSystemFileEntry = {
      isFile: true,
      isDirectory: false,
      name: 'locked.pdf',
      file: (_success, error) => error?.(new DOMException('Permission denied', 'NotReadableError')),
    };
    const ignoredSystemFile: WebKitFileSystemFileEntry = {
      isFile: true,
      isDirectory: false,
      name: '.DS_Store',
      file: (_success, error) => error?.(new DOMException('Ignored system file', 'NotReadableError')),
    };
    const ignoredThumbsFile = makeFileEntry(new File(['junk'], 'Thumbs.db'));
    const unreadableDir: WebKitFileSystemDirectoryEntry = {
      isFile: false,
      isDirectory: true,
      name: 'RestrictedDir',
      createReader: () => ({
        readEntries: (_success, error) =>
          error?.(new DOMException('Cannot read directory', 'NotReadableError')),
      }),
    };

    const rootDir = makeDirectoryEntry('DropRoot', [
      validFile,
      unreadableFile,
      ignoredSystemFile,
      ignoredThumbsFile,
      unreadableDir,
    ]);

    const dt = makeDataTransferWithEntries([rootDir]);
    const result = await extractFromDataTransfer(dt);

    expect(result.files.map((f) => f.file.name)).toEqual(['valid.txt']);
    expect(result.folders).toEqual(['DropRoot', 'DropRoot/RestrictedDir']);
    // Only locked.pdf + RestrictedDir count as skipped (NOT .DS_Store or Thumbs.db)
    expect(result.skippedCount).toBe(2);
  });
});
