export type ThemeColor = 'rose' | 'sakura' | 'mint' | 'sky' | 'periwinkle';
export type ThemeMode = 'light' | 'dark';
export type TimeFormat = '12h' | '24h';

export interface ThemeOption {
  id: ThemeColor;
  label: string;
  hex: string;
}

export const THEME_OPTIONS: ThemeOption[] = [
  { id: 'rose', label: 'Rose Blush', hex: '#FDE2E4' },
  { id: 'sakura', label: 'Sakura Petal', hex: '#FAD2E1' },
  { id: 'mint', label: 'Mint Sage', hex: '#E2ECE9' },
  { id: 'sky', label: 'Sky Aqua', hex: '#BEE1E6' },
  { id: 'periwinkle', label: 'Periwinkle Mist', hex: '#DFE7FD' },
];

export interface UserPreferenceDefaults {
  default_locale: string;
  default_trash_retention_days: number;
}

export interface UserProfile {
  id: string;
  username: string;
  must_change_password: boolean;
  theme_color: ThemeColor;
  theme_mode: ThemeMode;
  locale?: string;
  time_format?: TimeFormat;
  timezone_offset_min?: number;
  trash_retention_days?: number;
  defaults?: UserPreferenceDefaults;
  created_at: string;
  updated_at: string;
}

export interface AuthTokenResponse {
  access_token: string;
  refresh_token?: string | null;
  expires_in_seconds: number;
  user: UserProfile;
}

export interface SessionInfo {
  id: string;
  client_type: 'web' | 'mobile';
  device_name: string;
  ip_address: string;
  is_current: boolean;
  last_used_at: string;
  created_at: string;
  expires_at: string;
}

export interface BreadcrumbItem {
  id: string;
  name: string;
}

export interface Folder {
  id: string;
  parent_id: string | null;
  name: string;
  created_at: string;
  updated_at: string;
}

export interface FileItem {
  id: string;
  folder_id: string | null;
  name: string;
  mime_type: string;
  size_bytes: number;
  sha256: string;
  is_plain_text: boolean;
  is_previewable: boolean;
  has_thumbnail?: boolean;
  thumbnail_version?: number;
  version?: number;
  created_at: string;
  updated_at: string;
}

export interface FolderContentsResponse {
  folder: Folder | null;
  breadcrumbs: BreadcrumbItem[];
  folders: Folder[];
  files: FileItem[];
}

export interface FileContentResponse {
  id: string;
  name: string;
  mime_type: string;
  content: string;
  version?: number;
  updated_at: string;
}

export interface ZipEntryItem {
  name: string;
  size_bytes: number;
  is_dir: boolean;
}

export interface ZipEntriesResponse {
  entries: ZipEntryItem[];
  truncated: boolean;
  total_entries: number;
}

export interface NoteSummary {
  id: string;
  title: string;
  excerpt: string;
  is_pinned: boolean;
  tags: string[];
  version?: number;
  created_at: string;
  updated_at: string;
}

export interface NoteDetail {
  id: string;
  title: string;
  content: string;
  is_pinned: boolean;
  tags: string[];
  version?: number;
  created_at: string;
  updated_at: string;
}

export interface TagCount {
  tag: string;
  count: number;
}

export interface SearchResultItem {
  entity_id: string;
  entity_type: 'file' | 'note';
  title: string;
  title_snippet: string | null;
  body_snippet: string | null;
  folder_id: string | null;
  mime_type: string | null;
  size_bytes: number | null;
  is_plain_text: boolean | null;
  is_pinned: boolean | null;
  tags: string[];
  created_at: string;
  updated_at: string;
}

export interface TrashItem {
  item_type: 'file' | 'folder' | 'note';
  item_id: string;
  name: string;
  size_bytes: number | null;
  mime_type?: string | null;
  is_plain_text?: boolean;
  is_previewable?: boolean;
  has_thumbnail?: boolean;
  thumbnail_version?: number;
  deleted_at: string;
  purge_at: string;
}

export interface ShareLink {
  id: string;
  token: string;
  url: string;
  target_type: 'file' | 'folder';
  target_id: string;
  target_name: string;
  has_password: boolean;
  max_downloads: number | null;
  download_count: number;
  expires_at: string | null;
  is_revoked: boolean;
  created_at: string;
}

export interface PublicShareInfo {
  token: string;
  target_type: 'file' | 'folder';
  requires_password: boolean;
  name: string | null;
  mime_type: string | null;
  size_bytes: number | null;
  file_count: number | null;
  expires_at: string | null;
  remaining_downloads: number | null;
  theme_color?: ThemeColor;
  theme_mode?: ThemeMode;
}

export interface UnlockShareResponse {
  unlock_token: string;
  expires_in_seconds: number;
  share: PublicShareInfo;
}

export interface FileQuotaStats {
  max_bytes: number;
  used_bytes: number;
  remaining_bytes: number;
  usage_percent: number;
  over_quota: boolean;
  uploads_disabled: boolean;
  missing_blobs?: number;
}

export interface StorageCategoryBreakdown {
  images_bytes: number;
  videos_bytes: number;
  text_bytes: number;
  other_bytes: number;
}

export interface ThumbnailQuotaStats {
  max_bytes: number;
  used_bytes: number;
  remaining_bytes: number;
  threshold_percent: number;
  threshold_reached: boolean;
  disabled: boolean;
}

export interface StorageStats {
  files: FileQuotaStats;
  categories: StorageCategoryBreakdown;
  thumbnails: ThumbnailQuotaStats;
  missing_blobs?: number;
}

export type RealtimeEventType =
  | 'connected'
  | 'session.revoked'
  | 'revoked'
  | 'file.created'
  | 'file.updated'
  | 'file.deleted'
  | 'file.restored'
  | 'file.purged'
  | 'folder.created'
  | 'folder.updated'
  | 'folder.deleted'
  | 'folder.restored'
  | 'folder.purged'
  | 'thumbnail.ready'
  | 'thumbnail.cleared'
  | 'note.created'
  | 'note.updated'
  | 'note.deleted'
  | 'note.restored'
  | 'note.purged'
  | 'preferences.updated'
  | 'storage.updated'
  | 'resync_required';

export interface PreferencesRealtimePayload {
  theme_color?: ThemeColor;
  theme_mode?: ThemeMode;
  locale?: string;
  time_format?: TimeFormat;
  timezone_offset_min?: number;
  trash_retention_days?: number;
  origin_client_id?: string;
}

export interface NoteRealtimePayload {
  note_id?: string;
  version?: number;
  updated_at?: string;
  origin_session_id?: string;
  origin_client_id?: string;
}

export interface FileRealtimePayload {
  file_id?: string;
  folder_id?: string | null;
  version?: number;
  origin_session_id?: string;
  origin_client_id?: string;
}

export interface PaginatedResponse<T> {
  items: T[];
  total: number;
  limit: number;
  offset: number;
}

export interface ApiErrorEnvelope {
  error: {
    code: string;
    message: string;
    details?: Record<string, unknown>;
  };
}
