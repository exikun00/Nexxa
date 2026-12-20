import { describe, expect, it, vi, afterEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { HighlightedSnippet } from '../HighlightedSnippet';
import { SearchPage } from '../SearchPage';
import { ToastProvider } from '../../../components/ui/Toast';
import { apiClient } from '../../../api/apiClient';

describe('HighlightedSnippet & SearchPage', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('renders [[MATCH]] safely as <mark> and escapes literal HTML without XSS', () => {
    const { container } = render(
      <HighlightedSnippet text={`Hola [[MATCH]]Ángel[[/MATCH]] <img src=x onerror=alert(1)>`} />
    );

    const mark = container.querySelector('mark');
    expect(mark).not.toBeNull();
    expect(mark?.textContent).toBe('Ángel');
    expect(container.querySelector('img')).toBeNull();
    expect(container.textContent).toContain('<img src=x onerror=alert(1)>');
  });

  it('uses clean placeholder without FTS5 jargon or Solo texto plano, skips empty mount search, hides tags for files, and supports clickable tag suggestions', async () => {
    const getSpy = vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') {
        return {
          items: [
            { tag: 'educación', count: 3 },
            { tag: 'personal', count: 2 },
          ],
        };
      }
      return {
        items: [
          {
            entity_id: 'n1',
            entity_type: 'note',
            title: 'Apuntes de Ángel',
            title_snippet: 'Apuntes de [[MATCH]]Ángel[[/MATCH]]',
            body_snippet: 'Revisar [[MATCH]]canción[[/MATCH]]',
            folder_id: null,
            mime_type: null,
            size_bytes: null,
            is_plain_text: null,
            is_pinned: true,
            tags: ['personal'],
            created_at: '2026-12-08T10:00:00Z',
            updated_at: '2026-12-08T10:00:00Z',
          },
        ],
        total: 1,
        limit: 50,
        offset: 0,
      };
    });

    const user = userEvent.setup();
    render(
      <MemoryRouter initialEntries={['/search']}>
        <ToastProvider>
          <SearchPage />
        </ToastProvider>
      </MemoryRouter>
    );

    // Exact placeholder, no FTS5 copy, no Solo texto plano checkbox
    const input = screen.getByLabelText(/buscar en archivos y notas/i);
    expect(input).toHaveAttribute('placeholder', 'Buscar por nombre o contenido');
    expect(screen.queryByText(/indexación fts5/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/solo texto plano/i)).not.toBeInTheDocument();

    // Tag suggestions loaded from /notes/tags, and NO redundant /search fired on initial empty mount
    expect(await screen.findByRole('button', { name: '#educación' })).toBeInTheDocument();
    expect(getSpy.mock.calls.some((c) => c[0].startsWith('/search'))).toBe(false);

    // Switching scope to Archivos hides the Tag input and tag suggestion pills
    await user.click(screen.getByRole('button', { name: /^archivos$/i }));
    expect(screen.queryByLabelText(/etiqueta \(notas\)/i)).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '#educación' })).not.toBeInTheDocument();

    // Switching to Notas shows tag filter again and runs search with filters
    await user.click(screen.getByRole('button', { name: /^notas$/i }));
    expect(screen.getByLabelText(/etiqueta \(notas\)/i)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '#educación' }));

    await user.type(input, 'Angel');
    await user.type(screen.getByLabelText(/^desde$/i), '2026-12-01');
    await user.type(screen.getByLabelText(/^hasta$/i), '2026-12-31');

    await waitFor(() => {
      const urls = getSpy.mock.calls.map((c) => c[0]);
      expect(
        urls.some(
          (u) =>
            u.includes('/search?') &&
            u.includes('q=Angel') &&
            u.includes('scope=notes') &&
            u.includes('tag=educaci') &&
            u.includes('date_from=2026-12-01') &&
            u.includes('date_to=2026-12-31')
        )
      ).toBe(true);
    });

    expect(await screen.findByText('Ángel')).toBeInTheDocument();
  });

  it('supports Load more pagination with offset, deduplication by entity_type:entity_id, and discards stale load-more responses', async () => {
    let resolveStaleLoadMore: ((value: unknown) => void) | null = null;
    const getSpy = vi.spyOn(apiClient, 'get').mockImplementation(async (path) => {
      if (path === '/notes/tags') {
        return { items: [] };
      }
      if (path.includes('q=stale') && path.includes('offset=1')) {
        return new Promise((resolve) => {
          resolveStaleLoadMore = resolve;
        });
      }
      if (path.includes('q=stale')) {
        return {
          items: [
            {
              entity_id: 's1',
              entity_type: 'note',
              title: 'Stale First',
              title_snippet: 'Stale First',
              body_snippet: '',
              folder_id: null,
              mime_type: null,
              size_bytes: null,
              is_plain_text: null,
              is_pinned: false,
              tags: [],
              created_at: '2026-12-08T10:00:00Z',
              updated_at: '2026-12-08T10:00:00Z',
            },
          ],
          total: 2,
          limit: 50,
          offset: 0,
        };
      }
      if (path.includes('q=fresh')) {
        return {
          items: [
            {
              entity_id: 'f-fresh',
              entity_type: 'file',
              title: 'fresh.txt',
              title_snippet: 'fresh.txt',
              body_snippet: '',
              folder_id: null,
              mime_type: 'text/plain',
              size_bytes: 10,
              is_plain_text: true,
              is_pinned: null,
              tags: [],
              created_at: '2026-12-08T10:00:00Z',
              updated_at: '2026-12-08T10:00:00Z',
            },
          ],
          total: 1,
          limit: 50,
          offset: 0,
        };
      }
      if (path.includes('offset=2')) {
        return {
          items: [
            // Duplicate of item already in page 1 should be ignored
            {
              entity_id: 'n2',
              entity_type: 'note',
              title: 'Nota Dos',
              title_snippet: 'Nota Dos',
              body_snippet: '',
              folder_id: null,
              mime_type: null,
              size_bytes: null,
              is_plain_text: null,
              is_pinned: false,
              tags: [],
              created_at: '2026-12-08T10:00:00Z',
              updated_at: '2026-12-08T10:00:00Z',
            },
            // Same entity_id as a note, but entity_type is file -> MUST NOT be deduplicated
            {
              entity_id: 'n2',
              entity_type: 'file',
              title: 'archivo-n2.txt',
              title_snippet: 'archivo-n2.txt',
              body_snippet: '',
              folder_id: null,
              mime_type: 'text/plain',
              size_bytes: 42,
              is_plain_text: true,
              is_pinned: null,
              tags: [],
              created_at: '2026-12-08T10:00:00Z',
              updated_at: '2026-12-08T10:00:00Z',
            },
          ],
          total: 3,
          limit: 50,
          offset: 2,
        };
      }
      return {
        items: [
          {
            entity_id: 'n1',
            entity_type: 'note',
            title: 'Nota Uno',
            title_snippet: 'Nota Uno',
            body_snippet: '',
            folder_id: null,
            mime_type: null,
            size_bytes: null,
            is_plain_text: null,
            is_pinned: false,
            tags: [],
            created_at: '2026-12-08T10:00:00Z',
            updated_at: '2026-12-08T10:00:00Z',
          },
          {
            entity_id: 'n2',
            entity_type: 'note',
            title: 'Nota Dos',
            title_snippet: 'Nota Dos',
            body_snippet: '',
            folder_id: null,
            mime_type: null,
            size_bytes: null,
            is_plain_text: null,
            is_pinned: false,
            tags: [],
            created_at: '2026-12-08T10:00:00Z',
            updated_at: '2026-12-08T10:00:00Z',
          },
        ],
        total: 3,
        limit: 50,
        offset: 0,
      };
    });

    const user = userEvent.setup();
    render(
      <MemoryRouter initialEntries={['/search']}>
        <ToastProvider>
          <SearchPage />
        </ToastProvider>
      </MemoryRouter>
    );

    const input = screen.getByLabelText(/buscar en archivos y notas/i);
    await user.type(input, 'nota');

    expect(await screen.findByText('Nota Uno')).toBeInTheDocument();
    expect(screen.getByText('Nota Dos')).toBeInTheDocument();
    expect(screen.getByTestId('search-pagination-footer')).toHaveTextContent('Mostrando 2 de 3 resultados');

    const loadMoreBtn = screen.getByRole('button', { name: /cargar más/i });
    await user.click(loadMoreBtn);

    expect(await screen.findByText('archivo-n2.txt')).toBeInTheDocument();
    expect(screen.getAllByText('Nota Dos')).toHaveLength(1);
    expect(screen.queryByTestId('search-pagination-footer')).not.toBeInTheDocument();
    expect(
      getSpy.mock.calls.some((c) => c[0].includes('/search?') && c[0].includes('limit=50') && c[0].includes('offset=2'))
    ).toBe(true);

    // Stale load-more response must be discarded when query changes mid-flight
    await user.clear(input);
    await user.type(input, 'stale');
    expect(await screen.findByText('Stale First')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /cargar más/i }));
    await waitFor(() => {
      expect(resolveStaleLoadMore).not.toBeNull();
    });

    await user.clear(input);
    await user.type(input, 'fresh');
    expect(await screen.findByText('fresh.txt')).toBeInTheDocument();

    resolveStaleLoadMore!({
      items: [
        {
          entity_id: 's2',
          entity_type: 'note',
          title: 'Should Be Discarded',
          title_snippet: 'Should Be Discarded',
          body_snippet: '',
          folder_id: null,
          mime_type: null,
          size_bytes: null,
          is_plain_text: null,
          is_pinned: false,
          tags: [],
          created_at: '2026-12-08T10:00:00Z',
          updated_at: '2026-12-08T10:00:00Z',
        },
      ],
      total: 2,
      limit: 50,
      offset: 1,
    });

    await waitFor(() => {
      expect(screen.getByText('fresh.txt')).toBeInTheDocument();
    });
    expect(screen.queryByText('Should Be Discarded')).not.toBeInTheDocument();
  });
});
