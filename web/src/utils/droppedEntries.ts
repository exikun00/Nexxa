export interface DroppedFileEntry {
  file: File;
  relativeDir: string;
}

export interface ExtractedUploadBatch {
  folders: string[];
  files: DroppedFileEntry[];
  skippedCount?: number;
}

export interface WebKitFileSystemEntry {
  isFile: boolean;
  isDirectory: boolean;
  name: string;
  fullPath?: string;
}

export interface WebKitFileSystemFileEntry extends WebKitFileSystemEntry {
  isFile: true;
  isDirectory: false;
  file: (
    successCallback: (file: File) => void,
    errorCallback?: (err: DOMException) => void
  ) => void;
}

export interface WebKitFileSystemDirectoryReader {
  readEntries: (
    successCallback: (entries: WebKitFileSystemEntry[]) => void,
    errorCallback?: (err: DOMException) => void
  ) => void;
}

export interface WebKitFileSystemDirectoryEntry extends WebKitFileSystemEntry {
  isFile: false;
  isDirectory: true;
  createReader: () => WebKitFileSystemDirectoryReader;
}

type DataTransferItemWithEntry = DataTransferItem & {
  webkitGetAsEntry?: () => WebKitFileSystemEntry | null;
};

type FileWithRelativePath = File & {
  webkitRelativePath?: string;
};

const IGNORED_SYSTEM_FILES = new Set(['.ds_store', 'thumbs.db', 'desktop.ini']);

function isIgnoredSystemFile(name: string): boolean {
  const trimmed = name.trim();
  if (!trimmed) return true;
  return IGNORED_SYSTEM_FILES.has(trimmed.toLowerCase());
}

function normalizePathSegments(rawPath: string): string[] {
  return rawPath
    .replace(/\\/g, '/')
    .split('/')
    .map((segment) => segment.trim())
    .filter((segment) => segment.length > 0 && segment !== '.' && segment !== '..');
}

function addFolderWithAncestors(folderSet: Set<string>, segments: string[]): void {
  let acc = '';
  for (const segment of segments) {
    acc = acc ? `${acc}/${segment}` : segment;
    folderSet.add(acc);
  }
}

function sortFoldersTopologically(folderSet: Set<string>): string[] {
  return Array.from(folderSet).sort((a, b) => {
    const depthDiff = a.split('/').length - b.split('/').length;
    if (depthDiff !== 0) return depthDiff;
    return a.localeCompare(b);
  });
}

function readAllDirectoryEntries(
  dirEntry: WebKitFileSystemDirectoryEntry
): Promise<WebKitFileSystemEntry[]> {
  return new Promise((resolve, reject) => {
    let reader: WebKitFileSystemDirectoryReader;
    try {
      reader = dirEntry.createReader();
    } catch (err) {
      reject(err);
      return;
    }
    const collected: WebKitFileSystemEntry[] = [];

    const readNextBatch = () => {
      try {
        reader.readEntries(
          (batch) => {
            if (!batch || batch.length === 0) {
              resolve(collected);
              return;
            }
            collected.push(...batch);
            readNextBatch();
          },
          (err) => reject(err)
        );
      } catch (err) {
        reject(err);
      }
    };

    readNextBatch();
  });
}

function readFileEntry(fileEntry: WebKitFileSystemFileEntry): Promise<File | null> {
  return new Promise((resolve) => {
    try {
      fileEntry.file(
        (file) => resolve(file),
        () => resolve(null)
      );
    } catch {
      resolve(null);
    }
  });
}

async function traverseEntry(
  entry: WebKitFileSystemEntry,
  parentSegments: string[],
  folderSet: Set<string>,
  files: DroppedFileEntry[],
  state: { skippedCount: number }
): Promise<void> {
  if (entry.isDirectory) {
    const dirName = entry.name.trim();
    if (!dirName || dirName === '.' || dirName === '..') {
      return;
    }
    const nextSegments = [...parentSegments, dirName];
    addFolderWithAncestors(folderSet, nextSegments);

    let children: WebKitFileSystemEntry[] = [];
    try {
      children = await readAllDirectoryEntries(entry as WebKitFileSystemDirectoryEntry);
    } catch {
      state.skippedCount += 1;
      return;
    }

    for (const child of children) {
      await traverseEntry(child, nextSegments, folderSet, files, state);
    }
    return;
  }

  if (entry.isFile) {
    if (isIgnoredSystemFile(entry.name)) {
      return;
    }
    const file = await readFileEntry(entry as WebKitFileSystemFileEntry);
    if (!file) {
      state.skippedCount += 1;
      return;
    }
    if (isIgnoredSystemFile(file.name)) {
      return;
    }
    if (parentSegments.length > 0) {
      addFolderWithAncestors(folderSet, parentSegments);
    }
    files.push({
      file,
      relativeDir: parentSegments.join('/'),
    });
  }
}

/**
 * Extracts files and nested folder structure from a DataTransfer object.
 * Snapshots DataTransferItem entries synchronously before awaiting any async reads
 * because browsers clear DataTransfer contents after the drop tick finishes.
 */
export async function extractFromDataTransfer(
  dataTransfer: DataTransfer | null | undefined
): Promise<ExtractedUploadBatch> {
  if (!dataTransfer) {
    return { folders: [], files: [], skippedCount: 0 };
  }

  const folderSet = new Set<string>();
  const files: DroppedFileEntry[] = [];
  const state = { skippedCount: 0 };

  const entries: WebKitFileSystemEntry[] = [];
  const fallbackFiles: File[] = [];

  const items = dataTransfer.items ? Array.from(dataTransfer.items) : [];
  if (items.length > 0) {
    for (const rawItem of items) {
      if (rawItem.kind && rawItem.kind !== 'file') {
        continue;
      }
      const item = rawItem as DataTransferItemWithEntry;
      if (typeof item.webkitGetAsEntry === 'function') {
        const entry = item.webkitGetAsEntry();
        if (entry) {
          entries.push(entry);
          continue;
        }
      }
      if (typeof item.getAsFile === 'function') {
        const file = item.getAsFile();
        if (file) {
          fallbackFiles.push(file);
        }
      }
    }
  } else if (dataTransfer.files && dataTransfer.files.length > 0) {
    fallbackFiles.push(...Array.from(dataTransfer.files));
  }

  for (const entry of entries) {
    await traverseEntry(entry, [], folderSet, files, state);
  }

  if (fallbackFiles.length > 0) {
    const fromFallback = extractFromFileList(fallbackFiles);
    for (const folder of fromFallback.folders) {
      folderSet.add(folder);
    }
    files.push(...fromFallback.files);
  }

  return {
    folders: sortFoldersTopologically(folderSet),
    files,
    skippedCount: state.skippedCount,
  };
}

/**
 * Reconstructs folder hierarchy and relative directories from FileList/File[]
 * (supports both regular file inputs and webkitdirectory folder pickers).
 */
export function extractFromFileList(input: FileList | File[]): ExtractedUploadBatch {
  const list = Array.from(input);
  const folderSet = new Set<string>();
  const files: DroppedFileEntry[] = [];

  for (const rawFile of list) {
    const file = rawFile as FileWithRelativePath;
    if (!file || isIgnoredSystemFile(file.name)) {
      continue;
    }

    const relPath = typeof file.webkitRelativePath === 'string' ? file.webkitRelativePath : '';
    const segments = normalizePathSegments(relPath);

    if (segments.length > 1) {
      const dirSegments = segments.slice(0, -1);
      addFolderWithAncestors(folderSet, dirSegments);
      files.push({
        file,
        relativeDir: dirSegments.join('/'),
      });
    } else {
      files.push({
        file,
        relativeDir: '',
      });
    }
  }

  return {
    folders: sortFoldersTopologically(folderSet),
    files,
  };
}
