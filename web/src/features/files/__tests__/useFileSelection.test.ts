import React, { useRef } from 'react';
import { describe, expect, it, beforeEach, afterEach } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { itemKey, useFileSelection, type SelectableItem } from '../useFileSelection';

function makeItems(count: number): SelectableItem[] {
  return Array.from({ length: count }, (_, idx) => {
    const id = `f-${idx + 1}`;
    return {
      key: itemKey('file', id),
      type: 'file' as const,
      id,
      name: `archivo-${idx + 1}.txt`,
      file: {
        id,
        folder_id: null,
        name: `archivo-${idx + 1}.txt`,
        mime_type: 'text/plain',
        size_bytes: 100,
        sha256: 'abc',
        is_plain_text: true,
        is_previewable: false,
        created_at: '2026-12-11T00:00:00Z',
        updated_at: '2026-12-11T00:00:00Z',
      },
    };
  });
}

function SelectionHarness({ items }: { items: SelectableItem[] }) {
  const containerRef = useRef<HTMLDivElement>(null);
  const { selectedKeys, anchorKey, marqueeRect, handleItemClick } = useFileSelection({
    orderedItems: items,
    containerRef,
  });

  return React.createElement(
    'div',
    { 'data-testid': 'outer-margin' },
    React.createElement(
      'div',
      { ref: containerRef, 'data-testid': 'workspace' },
      marqueeRect
        ? React.createElement('div', {
            'data-testid': 'marquee',
            style: {
              left: `${marqueeRect.left}px`,
              top: `${marqueeRect.top}px`,
              width: `${marqueeRect.width}px`,
              height: `${marqueeRect.height}px`,
            },
          })
        : null,
      items.map((item) =>
        React.createElement(
          'div',
          {
            key: item.key,
            'data-selectable-key': item.key,
            'data-item-hit': 'true',
            'data-testid': `item-${item.id}`,
            'aria-selected': selectedKeys.has(item.key),
            onClick: (e: React.MouseEvent) => handleItemClick(e, item),
          },
          item.name
        )
      )
    ),
    React.createElement(
      'div',
      { 'data-testid': 'action-bar', 'data-selection-preserve': 'true' },
      React.createElement('button', { type: 'button' }, 'Mover')
    ),
    React.createElement(
      'aside',
      { 'data-testid': 'info-panel', 'data-selection-preserve': 'true' },
      'Información'
    ),
    React.createElement(
      'div',
      { 'data-testid': 'selected-list' },
      Array.from(selectedKeys).sort().join(',')
    ),
    React.createElement('div', { 'data-testid': 'anchor-key' }, anchorKey ?? '')
  );
}

describe('useFileSelection', () => {
  let scrollYValue = 0;

  beforeEach(() => {
    scrollYValue = 0;
    Object.defineProperty(window, 'scrollY', {
      configurable: true,
      get: () => scrollYValue,
    });
    Object.defineProperty(window, 'scrollX', {
      configurable: true,
      get: () => 0,
    });
  });

  afterEach(() => {
    scrollYValue = 0;
  });

  it('traces Shift+click end-to-end after normal click and after Ctrl+click without wiping prior selection', () => {
    const items = makeItems(6);
    render(React.createElement(SelectionHarness, { items }));

    // Normal click on item 2 -> Shift+click on item 4 selects 2, 3, 4
    fireEvent.click(screen.getByTestId('item-f-2'));
    fireEvent.click(screen.getByTestId('item-f-4'), { shiftKey: true });
    expect(screen.getByTestId('selected-list')).toHaveTextContent(
      'file:f-2,file:f-3,file:f-4'
    );

    // Chained Shift+click upward to item 1 preserves existing selection and covers 1..4
    fireEvent.click(screen.getByTestId('item-f-1'), { shiftKey: true });
    expect(screen.getByTestId('selected-list')).toHaveTextContent(
      'file:f-1,file:f-2,file:f-3,file:f-4'
    );

    // Reset with click on item 1, Ctrl+click item 3, then Shift+click item 5 -> keeps 1 and adds 3..5
    fireEvent.click(screen.getByTestId('item-f-1'));
    fireEvent.click(screen.getByTestId('item-f-3'), { ctrlKey: true });
    expect(screen.getByTestId('anchor-key')).toHaveTextContent('file:f-3');

    fireEvent.click(screen.getByTestId('item-f-5'), { shiftKey: true });
    expect(screen.getByTestId('selected-list')).toHaveTextContent(
      'file:f-1,file:f-3,file:f-4,file:f-5'
    );
  });

  it('keeps off-screen items selected during marquee drag when window.scrollY increases, and sets anchorKey for subsequent Shift+click', () => {
    const items = makeItems(5);
    render(React.createElement(SelectionHarness, { items }));

    const workspace = screen.getByTestId('workspace');
    // Mock document-space geometry: each item is 100px tall starting at doc Y = index * 120
    workspace.getBoundingClientRect = () =>
      ({
        left: 0,
        top: -scrollYValue,
        right: 600,
        bottom: 700 - scrollYValue,
        width: 600,
        height: 700,
        x: 0,
        y: -scrollYValue,
        toJSON: () => ({}),
      }) as DOMRect;

    items.forEach((item, idx) => {
      const el = screen.getByTestId(`item-${item.id}`);
      const docTop = idx * 120;
      el.getBoundingClientRect = () =>
        ({
          left: 50,
          top: docTop - scrollYValue,
          right: 200,
          bottom: docTop + 80 - scrollYValue,
          width: 150,
          height: 80,
          x: 50,
          y: docTop - scrollYValue,
          toJSON: () => ({}),
        }) as DOMRect;
    });

    // Start marquee from empty outer margin (left of cards, x=10, y=10)
    const outerMargin = screen.getByTestId('outer-margin');
    fireEvent.mouseDown(outerMargin, { button: 0, clientX: 10, clientY: 10 });
    fireEvent.mouseMove(window, { clientX: 180, clientY: 160 });

    // Items 1 (docY 0..80) and 2 (docY 120..200) are selected
    expect(screen.getByTestId('selected-list')).toHaveTextContent('file:f-1,file:f-2');

    // Simulate mouse wheel scroll down by 300px while holding mouse at clientY=160 (docY=460)
    // Item 1 now has viewport rect top = -300, bottom = -220 (off-screen above!)
    scrollYValue = 300;
    fireEvent.scroll(window);

    // Items 1, 2, 3 (docY 240..320), and 4 (docY 360..440) MUST ALL stay selected!
    expect(screen.getByTestId('selected-list')).toHaveTextContent(
      'file:f-1,file:f-2,file:f-3,file:f-4'
    );

    // Finish marquee drag -> anchorKey is set to file:f-1
    fireEvent.mouseUp(window);
    expect(screen.getByTestId('anchor-key')).toHaveTextContent('file:f-1');

    // Subsequent Shift+click on item 5 extends end-to-end to include all 5 items without wiping prior selection
    fireEvent.click(screen.getByTestId('item-f-5'), { shiftKey: true });
    expect(screen.getByTestId('selected-list')).toHaveTextContent(
      'file:f-1,file:f-2,file:f-3,file:f-4,file:f-5'
    );
  });

  it('clears selection when clicking empty margins/workspace, but preserves selection when clicking action bar or info panel', () => {
    const items = makeItems(3);
    render(React.createElement(SelectionHarness, { items }));

    fireEvent.click(screen.getByTestId('item-f-1'));
    expect(screen.getByTestId('selected-list')).toHaveTextContent('file:f-1');

    // Clicking inside SelectionActionBar does NOT clear selection
    fireEvent.click(screen.getByRole('button', { name: 'Mover' }));
    expect(screen.getByTestId('selected-list')).toHaveTextContent('file:f-1');

    // Clicking inside FileInfoPanel does NOT clear selection
    fireEvent.click(screen.getByTestId('info-panel'));
    expect(screen.getByTestId('selected-list')).toHaveTextContent('file:f-1');

    // Clicking empty outer margin clears selection immediately
    fireEvent.click(screen.getByTestId('outer-margin'));
    expect(screen.getByTestId('selected-list')).toHaveTextContent('');
  });

  it('activates marquee drag on scroll >= 5px while mouse button is held even without mousemove', () => {
    const items = makeItems(3);
    render(React.createElement(SelectionHarness, { items }));

    const workspace = screen.getByTestId('workspace');
    workspace.getBoundingClientRect = () =>
      ({
        left: 0,
        top: -scrollYValue,
        right: 600,
        bottom: 500 - scrollYValue,
        width: 600,
        height: 500,
        x: 0,
        y: -scrollYValue,
        toJSON: () => ({}),
      }) as DOMRect;

    items.forEach((item, idx) => {
      const el = screen.getByTestId(`item-${item.id}`);
      const docTop = idx * 120;
      el.getBoundingClientRect = () =>
        ({
          left: 50,
          top: docTop - scrollYValue,
          right: 200,
          bottom: docTop + 80 - scrollYValue,
          width: 150,
          height: 80,
          x: 50,
          y: docTop - scrollYValue,
          toJSON: () => ({}),
        }) as DOMRect;
    });

    // Mouse down directly above items column without moving pointer
    fireEvent.mouseDown(screen.getByTestId('outer-margin'), { button: 0, clientX: 100, clientY: 10 });

    // Scrolling >= 5px activates marquee and selects intersected items
    scrollYValue = 160;
    fireEvent.scroll(window);

    expect(screen.getByTestId('marquee')).toBeInTheDocument();
    expect(screen.getByTestId('selected-list')).toHaveTextContent('file:f-1,file:f-2');

    fireEvent.mouseUp(window);
    expect(screen.getByTestId('anchor-key')).toHaveTextContent('file:f-1');
  });
});
