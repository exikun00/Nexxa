import { useCallback, useEffect, useRef, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { Search as SearchIcon, StickyNote, X, Tag } from 'lucide-react';
import { apiClient, ApiError } from '../../api/apiClient';
import { usePreferences } from '../../hooks/useAuth';
import { useI18n } from '../../i18n';
import { useToast } from '../../components/ui/Toast';
import { Input } from '../../components/ui/Input';
import { Button } from '../../components/ui/Button';
import { Badge, EmptyState, Spinner } from '../../components/ui/Badge';
import { FileTypeIcon } from '../../components/icons/FileTypeIcon';
import { HighlightedSnippet } from './HighlightedSnippet';
import { formatBytes, getFileTypeLabel } from '../files/filesApi';
import { formatDateTime } from '../../utils/formatDate';
import type { PaginatedResponse, SearchResultItem, TagCount } from '../../types/api';

type SearchScope = 'all' | 'files' | 'notes';
type SearchSort = 'relevance' | 'updated_desc' | 'created_desc';
type SearchDateField = 'updated_at' | 'created_at';

const SEARCH_PAGE_SIZE = 50;

function mergeSearchResultsUnique(
  prev: SearchResultItem[],
  incoming: SearchResultItem[]
): SearchResultItem[] {
  if (incoming.length === 0) return prev;
  const seen = new Set(prev.map((item) => `${item.entity_type}:${item.entity_id}`));
  const merged = [...prev];
  for (const item of incoming) {
    const key = `${item.entity_type}:${item.entity_id}`;
    if (!seen.has(key)) {
      seen.add(key);
      merged.push(item);
    }
  }
  return merged;
}

function parseScope(raw: string | null): SearchScope {
  if (raw === 'files' || raw === 'notes') return raw;
  return 'all';
}

function parseSort(raw: string | null): SearchSort {
  if (raw === 'updated_desc' || raw === 'created_desc') return raw;
  return 'relevance';
}

function parseDateField(raw: string | null): SearchDateField {
  return raw === 'created_at' ? 'created_at' : 'updated_at';
}

export function SearchPage() {
  const navigate = useNavigate();
  const { notify } = useToast();
  const prefs = usePreferences();
  const { t, locale } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();

  const [query, setQuery] = useState(searchParams.get('q') ?? '');
  const [scope, setScope] = useState<SearchScope>(() => parseScope(searchParams.get('scope')));
  const [dateField, setDateField] = useState<SearchDateField>(() => parseDateField(searchParams.get('date_field')));
  const [dateFrom, setDateFrom] = useState(searchParams.get('date_from') ?? '');
  const [dateTo, setDateTo] = useState(searchParams.get('date_to') ?? '');
  const [tag, setTag] = useState(searchParams.get('tag') ?? '');
  const [sort, setSort] = useState<SearchSort>(() => parseSort(searchParams.get('sort')));

  const [availableTags, setAvailableTags] = useState<TagCount[]>([]);
  const [results, setResults] = useState<SearchResultItem[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [hasSearched, setHasSearched] = useState(false);

  const requestIdRef = useRef(0);
  const lastUrlQueryRef = useRef(searchParams.toString());

  const showTagFilter = scope !== 'files';
  const effectiveTag = showTagFilter ? tag.trim() : '';

  const hasActiveCriteria = Boolean(
    query.trim() ||
      scope !== 'all' ||
      dateFrom ||
      dateTo ||
      effectiveTag ||
      sort !== 'relevance' ||
      dateField !== 'updated_at'
  );

  // Load existing note tags once for clickable suggestions & autocomplete
  useEffect(() => {
    let active = true;
    apiClient
      .get<{ items?: TagCount[] }>('/notes/tags')
      .then((res) => {
        if (!active || !res || !Array.isArray(res.items)) return;
        setAvailableTags(res.items);
      })
      .catch(() => {
        // Ignore tag suggestions error so search keeps working cleanly
      });
    return () => {
      active = false;
    };
  }, []);

  const buildSearchParams = useCallback(
    (limit: number, offset: number) => {
      const params = new URLSearchParams();
      if (query.trim()) params.set('q', query.trim());
      params.set('scope', scope);
      params.set('date_field', dateField);
      if (dateFrom) params.set('date_from', dateFrom);
      if (dateTo) params.set('date_to', dateTo);
      if (effectiveTag) params.set('tag', effectiveTag);
      params.set('sort', sort);
      params.set('limit', String(limit));
      if (offset > 0) {
        params.set('offset', String(offset));
      }
      return params.toString();
    },
    [query, scope, dateField, dateFrom, dateTo, effectiveTag, sort]
  );

  const runSearch = useCallback(async () => {
    const reqId = ++requestIdRef.current;
    setLoading(true);
    setLoadingMore(false);
    try {
      const data = await apiClient.get<PaginatedResponse<SearchResultItem>>(
        `/search?${buildSearchParams(SEARCH_PAGE_SIZE, 0)}`
      );
      if (reqId !== requestIdRef.current) return;
      setResults(data.items ?? []);
      setTotal(data.total ?? 0);
      setHasSearched(true);
    } catch (err) {
      if (reqId !== requestIdRef.current) return;
      notify(err instanceof ApiError ? err.message : t('search.error'), 'danger');
    } finally {
      if (reqId === requestIdRef.current) {
        setLoading(false);
      }
    }
  }, [buildSearchParams, notify, t]);

  const handleLoadMore = useCallback(async () => {
    if (loadingMore || loading || results.length >= total) return;
    const reqId = requestIdRef.current;
    const nextOffset = results.length;
    setLoadingMore(true);
    try {
      const data = await apiClient.get<PaginatedResponse<SearchResultItem>>(
        `/search?${buildSearchParams(SEARCH_PAGE_SIZE, nextOffset)}`
      );
      if (reqId !== requestIdRef.current) return;
      const incoming = data.items ?? [];
      setResults((prev) => mergeSearchResultsUnique(prev, incoming));
      setTotal((prevTotal) =>
        typeof data.total === 'number' ? data.total : Math.max(prevTotal, nextOffset + incoming.length)
      );
    } catch (err) {
      if (reqId !== requestIdRef.current) return;
      notify(err instanceof ApiError ? err.message : t('search.error'), 'danger');
    } finally {
      if (reqId === requestIdRef.current) {
        setLoadingMore(false);
      }
    }
  }, [loadingMore, loading, results.length, total, buildSearchParams, notify, t]);

  // Debounced live search & full URL sync (skips redundant empty search on initial mount)
  useEffect(() => {
    const next = new URLSearchParams();
    if (query.trim()) next.set('q', query.trim());
    if (scope !== 'all') next.set('scope', scope);
    if (dateField !== 'updated_at') next.set('date_field', dateField);
    if (dateFrom) next.set('date_from', dateFrom);
    if (dateTo) next.set('date_to', dateTo);
    if (effectiveTag) next.set('tag', effectiveTag);
    if (sort !== 'relevance') next.set('sort', sort);

    const nextStr = next.toString();
    if (nextStr !== lastUrlQueryRef.current) {
      lastUrlQueryRef.current = nextStr;
      setSearchParams(next, { replace: true });
    }

    if (!hasActiveCriteria) {
      requestIdRef.current += 1;
      setLoading(false);
      setLoadingMore(false);
      setHasSearched(false);
      setResults([]);
      setTotal(0);
      return;
    }

    const timer = window.setTimeout(() => {
      void runSearch();
    }, 200);
    return () => window.clearTimeout(timer);
  }, [
    query,
    scope,
    dateField,
    dateFrom,
    dateTo,
    effectiveTag,
    sort,
    hasActiveCriteria,
    runSearch,
    setSearchParams,
  ]);

  const handleOpenResult = (item: SearchResultItem) => {
    if (item.entity_type === 'note') {
      navigate(`/notes/${item.entity_id}`);
      return;
    }
    if (item.is_plain_text) {
      navigate(`/files/edit/${item.entity_id}`);
      return;
    }
    if (item.folder_id) {
      navigate(`/files/folder/${item.folder_id}`);
    } else {
      navigate('/files');
    }
  };

  const handleSelectTag = (tagName: string) => {
    if (scope === 'files') {
      setScope('notes');
    }
    setTag((prev) => (prev.trim().toLowerCase() === tagName.toLowerCase() ? '' : tagName));
  };

  return (
    <div className="flex flex-col gap-5 max-w-4xl">
      <div>
        <h1 className="text-2xl font-semibold m-0 tracking-[-0.02em]">{t('search.title')}</h1>
      </div>

      {/* Main Search Input */}
      <div className="relative">
        <SearchIcon
          className="h-4 w-4 absolute left-3.5 top-1/2 -translate-y-1/2 pointer-events-none"
          style={{ color: 'var(--text-muted)' }}
          strokeWidth={1.75}
        />
        <input
          type="search"
          aria-label={t('search.inputAria')}
          autoFocus
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder={t('search.placeholder')}
          style={{
            backgroundColor: 'var(--bg-surface)',
            color: 'var(--text-primary)',
            border: '1px solid var(--border-strong)',
            borderRadius: 'var(--radius-card)',
          }}
          className="w-full h-12 pl-10 pr-10 text-sm outline-none"
        />
        <div className="absolute right-3 top-1/2 -translate-y-1/2 flex items-center gap-1.5">
          {loading && hasSearched && <Spinner size="sm" />}
          {query && (
            <button
              type="button"
              aria-label={t('search.clearAria')}
              onClick={() => setQuery('')}
              className="p-1 cursor-pointer bg-transparent border-0"
              style={{ color: 'var(--text-muted)' }}
            >
              <X className="h-4 w-4" />
            </button>
          )}
        </div>
      </div>

      {/* Filters Bar */}
      <div
        className="p-4 flex flex-col gap-3"
        style={{
          backgroundColor: 'var(--bg-surface)',
          border: '1px solid var(--border-subtle)',
          borderRadius: 'var(--radius-card)',
        }}
      >
        <div className="flex flex-wrap items-center gap-2">
          {(['all', 'files', 'notes'] as const).map((s) => (
            <Button
              key={s}
              size="sm"
              variant={scope === s ? 'primary' : 'secondary'}
              onClick={() => setScope(s)}
            >
              {s === 'all' ? t('search.scopeAll') : s === 'files' ? t('search.scopeFiles') : t('search.scopeNotes')}
            </Button>
          ))}

          <select
            aria-label={t('search.sortAria')}
            value={sort}
            onChange={(e) => setSort(e.target.value as SearchSort)}
            style={{
              backgroundColor: 'var(--bg-canvas)',
              color: 'var(--text-primary)',
              border: '1px solid var(--border-subtle)',
              borderRadius: 'var(--radius-control)',
            }}
            className="h-8 px-2.5 text-xs outline-none ml-auto cursor-pointer"
          >
            <option value="relevance">{t('search.sortRelevance')}</option>
            <option value="updated_desc">{t('search.sortUpdated')}</option>
            <option value="created_desc">{t('search.sortCreated')}</option>
          </select>
        </div>

        <div
          className={`grid grid-cols-1 sm:grid-cols-2 ${
            showTagFilter ? 'lg:grid-cols-4' : 'lg:grid-cols-3'
          } gap-3 items-end`}
        >
          <div className="flex flex-col gap-1.5">
            <label htmlFor="search-date-field" className="text-xs font-medium" style={{ color: 'var(--text-secondary)' }}>
              {t('search.dateLabel')}
            </label>
            <select
              id="search-date-field"
              value={dateField}
              onChange={(e) => setDateField(e.target.value as SearchDateField)}
              style={{
                backgroundColor: 'var(--bg-canvas)',
                color: 'var(--text-primary)',
                border: '1px solid var(--border-subtle)',
                borderRadius: 'var(--radius-control)',
              }}
              className="h-10 px-3 text-sm outline-none cursor-pointer"
            >
              <option value="updated_at">{t('search.dateUpdated')}</option>
              <option value="created_at">{t('search.dateCreated')}</option>
            </select>
          </div>
          <Input label={t('common.from')} type="date" value={dateFrom} onChange={(e) => setDateFrom(e.target.value)} />
          <Input label={t('common.to')} type="date" value={dateTo} onChange={(e) => setDateTo(e.target.value)} />
          {showTagFilter && (
            <>
              <Input
                label={t('search.tagLabel')}
                placeholder={t('search.tagPlaceholder')}
                list="search-note-tags"
                value={tag}
                onChange={(e) => setTag(e.target.value)}
              />
              <datalist id="search-note-tags">
                {availableTags.map((tagOpt) => (
                  <option key={tagOpt.tag} value={tagOpt.tag} />
                ))}
              </datalist>
            </>
          )}
        </div>

        {/* Clickable existing tag suggestions (hidden when searching only files) */}
        {showTagFilter && availableTags.length > 0 && (
          <div className="flex items-center gap-1.5 flex-wrap pt-0.5" aria-label={t('search.availableTagsAria')}>
            <span
              className="inline-flex items-center gap-1 text-[11px] font-medium mr-1"
              style={{ color: 'var(--text-muted)' }}
            >
              <Tag className="h-3 w-3" strokeWidth={1.75} />
              {t('search.tagsPrefix')}
            </span>
            {availableTags.slice(0, 12).map((item) => {
              const isActive = effectiveTag.toLowerCase() === item.tag.toLowerCase();
              return (
                <button
                  key={item.tag}
                  type="button"
                  onClick={() => handleSelectTag(item.tag)}
                  aria-pressed={isActive}
                  className="px-2.5 py-0.5 text-xs font-medium cursor-pointer transition-colors"
                  style={{
                    backgroundColor: isActive ? 'var(--accent-surface)' : 'var(--bg-subtle)',
                    color: isActive ? 'var(--accent-on-surface)' : 'var(--text-secondary)',
                    border: `1px solid ${isActive ? 'var(--accent-border)' : 'transparent'}`,
                    borderRadius: 'var(--radius-pill)',
                  }}
                >
                  #{item.tag}
                </button>
              );
            })}
          </div>
        )}
      </div>

      {/* Results */}
      <div className="min-h-[260px]">
        {!hasActiveCriteria && !hasSearched ? (
          <EmptyState
            icon={<SearchIcon className="h-6 w-6" strokeWidth={1.75} />}
            title={t('search.emptyInitialTitle')}
            description={t('search.emptyInitialDesc')}
          />
        ) : loading && !hasSearched ? (
          <div className="py-12 flex justify-center">
            <Spinner size="lg" />
          </div>
        ) : hasSearched && results.length === 0 ? (
          <EmptyState
            icon={<SearchIcon className="h-6 w-6" strokeWidth={1.75} />}
            title={t('search.noMatchesTitle')}
            description={t('search.noMatchesDesc')}
          />
        ) : (
          <div className={`flex flex-col gap-2.5 transition-opacity duration-150 ${loading ? 'opacity-65' : 'opacity-100'}`}>
            <p className="text-xs m-0 h-4 flex items-center gap-2" style={{ color: 'var(--text-muted)' }}>
              <span>
                {total === 1
                  ? t('search.resultsSingular', { count: total })
                  : t('search.resultsPlural', { count: total })}
              </span>
            </p>
            {results.map((item) => (
              <div
                key={`${item.entity_type}:${item.entity_id}`}
                role="button"
                tabIndex={0}
                onClick={() => handleOpenResult(item)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    handleOpenResult(item);
                  }
                }}
                style={{
                  backgroundColor: 'var(--bg-surface)',
                  border: '1px solid var(--border-subtle)',
                  borderRadius: 'var(--radius-card)',
                  color: 'var(--text-primary)',
                }}
                className="p-4 text-left flex flex-col gap-1.5 cursor-pointer hover:opacity-95 transition-opacity"
              >
                <div className="flex items-center justify-between gap-2 flex-wrap">
                  <div className="flex items-center gap-2 min-w-0">
                    {item.entity_type === 'note' ? (
                      <StickyNote className="h-4 w-4 shrink-0" style={{ color: 'var(--accent-solid)' }} strokeWidth={1.75} />
                    ) : (
                      <FileTypeIcon filename={item.title} mimeType={item.mime_type} size="sm" />
                    )}
                    <span className="text-sm font-semibold truncate">
                      <HighlightedSnippet text={item.title_snippet || item.title} />
                    </span>
                  </div>
                  <div className="flex items-center gap-1.5">
                    <Badge tone={item.entity_type === 'note' ? 'accent' : 'neutral'}>
                      {item.entity_type === 'note'
                        ? t('search.noteBadge')
                        : getFileTypeLabel({ name: item.title, mime_type: item.mime_type }, locale)}
                    </Badge>
                    {item.size_bytes != null && (
                      <span className="text-xs" style={{ color: 'var(--text-muted)' }}>
                        {formatBytes(item.size_bytes)}
                      </span>
                    )}
                  </div>
                </div>

                {item.body_snippet && (
                  <p className="text-xs m-0 line-clamp-2" style={{ color: 'var(--text-secondary)' }}>
                    <HighlightedSnippet text={item.body_snippet} />
                  </p>
                )}

                <div className="flex items-center justify-between gap-2 pt-1 flex-wrap">
                  <div className="flex items-center gap-1.5 flex-wrap">
                    {item.tags.map((tagName) => (
                      <button
                        key={tagName}
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          handleSelectTag(tagName);
                        }}
                        className="px-2 py-0.5 text-[11px] font-medium cursor-pointer border-0"
                        style={{
                          backgroundColor: 'var(--accent-surface)',
                          color: 'var(--accent-on-surface)',
                          borderRadius: 'var(--radius-pill)',
                        }}
                      >
                        #{tagName}
                      </button>
                    ))}
                  </div>
                  <span className="text-[11px]" style={{ color: 'var(--text-muted)' }}>
                    {formatDateTime(item.updated_at, prefs)}
                  </span>
                </div>
              </div>
            ))}

            {results.length < total && (
              <div
                data-testid="search-pagination-footer"
                className="pt-2 flex flex-col items-center gap-2"
              >
                <p className="text-xs m-0" style={{ color: 'var(--text-muted)' }}>
                  {t('search.showingCount', { shown: results.length, total })}
                </p>
                <Button
                  size="sm"
                  variant="secondary"
                  loading={loadingMore}
                  onClick={() => void handleLoadMore()}
                >
                  {t('search.loadMore')}
                </Button>
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  );
}
