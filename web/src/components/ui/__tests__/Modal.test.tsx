import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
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

  it('traps keyboard focus with Tab and Shift+Tab across focusable elements inside the modal', async () => {
    const user = userEvent.setup();
    const outsideBtn = document.createElement('button');
    outsideBtn.textContent = 'Outside';
    document.body.appendChild(outsideBtn);

    const { unmount } = render(
      <Modal open={true} onClose={() => {}} title="Focus Trap Test">
        <input aria-label="First field" />
        <button type="button" disabled>
          Disabled action
        </button>
        <button type="button">Last action</button>
      </Modal>
    );

    const closeBtn = screen.getByRole('button', { name: /cerrar/i });
    const firstField = screen.getByLabelText('First field');
    const lastAction = screen.getByRole('button', { name: 'Last action' });
    const panel = screen.getByTestId('modal-panel');

    // Initial focus is on panel; Tab moves to first focusable (close button)
    expect(document.activeElement).toBe(panel);
    await user.tab();
    expect(document.activeElement).toBe(closeBtn);

    // Next Tab moves to firstField, then skips disabled button to lastAction
    await user.tab();
    expect(document.activeElement).toBe(firstField);
    await user.tab();
    expect(document.activeElement).toBe(lastAction);

    // Tab from lastAction wraps back to closeBtn (never escapes to outsideBtn)
    await user.tab();
    expect(document.activeElement).toBe(closeBtn);

    // Shift+Tab from closeBtn wraps backward to lastAction
    await user.tab({ shift: true });
    expect(document.activeElement).toBe(lastAction);

    // Shift+Tab from lastAction goes back to firstField
    await user.tab({ shift: true });
    expect(document.activeElement).toBe(firstField);

    // If focus is somehow outside the modal panel, Tab brings it back inside
    outsideBtn.focus();
    expect(document.activeElement).toBe(outsideBtn);
    fireEvent.keyDown(window, { key: 'Tab' });
    expect(document.activeElement).toBe(closeBtn);

    unmount();
    outsideBtn.remove();
  });

  it('keeps focus on panel when no enabled focusable elements exist inside modal', () => {
    const { unmount } = render(
      <Modal open={true} onClose={() => {}} title="No Focusables">
        <p>Solo lectura</p>
      </Modal>
    );

    const panel = screen.getByTestId('modal-panel');
    const closeBtn = screen.getByRole('button', { name: /cerrar/i }) as HTMLButtonElement;
    closeBtn.disabled = true;

    panel.focus();
    fireEvent.keyDown(window, { key: 'Tab' });
    expect(document.activeElement).toBe(panel);

    fireEvent.keyDown(window, { key: 'Tab', shiftKey: true });
    expect(document.activeElement).toBe(panel);

    unmount();
  });
});
