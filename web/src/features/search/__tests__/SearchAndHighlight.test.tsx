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
});
