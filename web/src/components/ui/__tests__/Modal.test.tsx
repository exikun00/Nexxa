import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { render, screen } from '@testing-library/react';
import { Modal } from '../Modal';

describe('Modal scroll preservation & focus handling', () => {
  beforeEach(() => {
    document.body.style.overflow = '';
  });

  afterEach(() => {
    vi.restoreAllMocks();
    document.body.style.overflow = '';
    Object.defineProperty(window, 'scrollY', { value: 0, writable: true, configurable: true });
    Object.defineProperty(window, 'scrollX', { value: 0, writable: true, configurable: true });
  });

  it('locks and restores body overflow while preserving window scroll position and focusing with preventScroll', () => {
    let currentScrollY = 640;
    Object.defineProperty(window, 'scrollY', {
      get: () => currentScrollY,
      configurable: true,
    });
    Object.defineProperty(window, 'scrollX', {
      get: () => 0,
      configurable: true,
    });

    const scrollToSpy = vi.spyOn(window, 'scrollTo').mockImplementation((...args: unknown[]) => {
      if (typeof args[1] === 'number') {
        currentScrollY = args[1];
      }
    });

    const focusSpy = vi.spyOn(HTMLElement.prototype, 'focus');

    const trigger = document.createElement('button');
    trigger.textContent = 'Trigger';
    document.body.appendChild(trigger);
    trigger.focus();
    focusSpy.mockClear();

    const { rerender, unmount } = render(
      <Modal open={true} onClose={() => {}} title="Vista previa">
        <div>Contenido</div>
      </Modal>
    );

    expect(document.body.style.overflow).toBe('hidden');
    const panel = screen.getByTestId('modal-panel');
    expect(document.activeElement).toBe(panel);
    expect(focusSpy).toHaveBeenCalledWith({ preventScroll: true });

    // Simulate a browser trying to reset scrollY to 0 while closing
    currentScrollY = 0;
    rerender(
      <Modal open={false} onClose={() => {}} title="Vista previa">
        <div>Contenido</div>
      </Modal>
    );

    expect(document.body.style.overflow).toBe('');
    expect(scrollToSpy).toHaveBeenCalledWith(0, 640);
    expect(currentScrollY).toBe(640);
    expect(document.activeElement).toBe(trigger);

    unmount();
    trigger.remove();
  });

  it('does not steal focus from an autoFocus child input', () => {
    const { unmount } = render(
      <Modal open={true} onClose={() => {}} title="Renombrar">
        <input aria-label="Nuevo nombre" autoFocus />
      </Modal>
    );

    const input = screen.getByLabelText('Nuevo nombre');
    expect(document.activeElement).toBe(input);
    unmount();
  });
});
