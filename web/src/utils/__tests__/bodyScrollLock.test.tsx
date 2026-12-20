import { useState } from 'react';
import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import {
  getBodyScrollLockCount,
  lockBodyScroll,
  unlockBodyScroll,
} from '../bodyScrollLock';
import { AppLayout } from '../../components/layout/AppLayout';
import { Modal } from '../../components/ui/Modal';
import { UploadProvider } from '../../hooks/useUploads';
import { ToastProvider } from '../../components/ui/Toast';
import { ThemeProvider } from '../../hooks/useTheme';
import { AuthProvider } from '../../hooks/useAuth';
import { apiClient } from '../../api/apiClient';

describe('bodyScrollLock reference-counted helper', () => {
  beforeEach(() => {
    while (getBodyScrollLockCount() > 0) {
      unlockBodyScroll();
    }
    document.body.style.overflow = '';
    Object.defineProperty(window, 'scrollX', { value: 0, writable: true, configurable: true });
    Object.defineProperty(window, 'scrollY', { value: 0, writable: true, configurable: true });
  });

  afterEach(() => {
    while (getBodyScrollLockCount() > 0) {
      unlockBodyScroll();
    }
    document.body.style.overflow = '';
    vi.restoreAllMocks();
  });

  it('locks overflow on first acquisition, preserves nested locks, and restores original overflow only when count reaches 0', () => {
    document.body.style.overflow = 'auto';

    const releaseFirst = lockBodyScroll();
    expect(getBodyScrollLockCount()).toBe(1);
    expect(document.body.style.overflow).toBe('hidden');

    const releaseSecond = lockBodyScroll();
    expect(getBodyScrollLockCount()).toBe(2);
    expect(document.body.style.overflow).toBe('hidden');

    // Releasing first lock must NOT restore overflow while second lock is active
    releaseFirst();
    expect(getBodyScrollLockCount()).toBe(1);
    expect(document.body.style.overflow).toBe('hidden');

    // Duplicate call to first release must be idempotent and never steal second lock
    releaseFirst();
    expect(getBodyScrollLockCount()).toBe(1);
    expect(document.body.style.overflow).toBe('hidden');

    // Releasing second lock restores original overflow
    releaseSecond();
    expect(getBodyScrollLockCount()).toBe(0);
    expect(document.body.style.overflow).toBe('auto');

    // Extra direct unlock calls are safe no-ops
    unlockBodyScroll();
    expect(getBodyScrollLockCount()).toBe(0);
    expect(document.body.style.overflow).toBe('auto');
  });

  it('preserves and restores window scroll coordinates across nested locks', () => {
    let currentX = 12;
    let currentY = 480;
    Object.defineProperty(window, 'scrollX', { get: () => currentX, configurable: true });
    Object.defineProperty(window, 'scrollY', { get: () => currentY, configurable: true });

    const scrollToSpy = vi.spyOn(window, 'scrollTo').mockImplementation((...args: unknown[]) => {
      if (typeof args[0] === 'number' && typeof args[1] === 'number') {
        currentX = args[0];
        currentY = args[1];
      }
    });

    const releaseA = lockBodyScroll();
    const releaseB = lockBodyScroll();

    currentX = 0;
    currentY = 0;

    releaseA();
    expect(document.body.style.overflow).toBe('hidden');

    releaseB();
    expect(document.body.style.overflow).toBe('');
    expect(scrollToSpy).toHaveBeenCalledWith(12, 480);
    expect(currentX).toBe(12);
    expect(currentY).toBe(480);
  });

  it('coordinates nested AppLayout mobile drawer and Modal scroll locks without clobbering overflow', async () => {
    vi.spyOn(apiClient, 'refreshSession').mockResolvedValue(null);
    vi.spyOn(window, 'fetch').mockResolvedValue(new Response(null, { status: 204 }));
    document.body.style.overflow = 'scroll';

    function Harness() {
      const [modalOpen, setModalOpen] = useState(false);
      return (
        <MemoryRouter initialEntries={['/files']}>
          <ThemeProvider>
            <ToastProvider>
              <AuthProvider>
                <UploadProvider>
                  <AppLayout>
                    <button type="button" onClick={() => setModalOpen(true)}>
                      Abrir modal
                    </button>
                    <Modal open={modalOpen} onClose={() => setModalOpen(false)} title="Detalles">
                      <div>Contenido del modal</div>
                    </Modal>
                  </AppLayout>
                </UploadProvider>
              </AuthProvider>
            </ToastProvider>
          </ThemeProvider>
        </MemoryRouter>
      );
    }

    const user = userEvent.setup();
    render(<Harness />);

    const openMenuBtn = screen.getByRole('button', { name: 'Abrir menú' });
    const openModalBtn = screen.getByRole('button', { name: 'Abrir modal' });

    // 1. Open modal first, then open mobile drawer, then close drawer -> overflow stays hidden
    await user.click(openModalBtn);
    expect(document.body.style.overflow).toBe('hidden');
    expect(getBodyScrollLockCount()).toBe(1);

    await user.click(openMenuBtn);
    expect(document.body.style.overflow).toBe('hidden');
    expect(getBodyScrollLockCount()).toBe(2);

    const drawer = document.getElementById('nexxa-mobile-drawer')!;
    await user.click(within(drawer).getByRole('button', { name: 'Cerrar menú' }));
    expect(getBodyScrollLockCount()).toBe(1);
    expect(document.body.style.overflow).toBe('hidden');

    // Close modal -> original overflow ('scroll') is finally restored
    await user.click(screen.getByRole('button', { name: 'Cerrar' }));
    expect(getBodyScrollLockCount()).toBe(0);
    expect(document.body.style.overflow).toBe('scroll');

    // 2. Reverse order: open drawer first, open modal, close modal first -> overflow stays hidden until drawer closes
    await user.click(openMenuBtn);
    expect(getBodyScrollLockCount()).toBe(1);
    expect(document.body.style.overflow).toBe('hidden');

    await user.click(openModalBtn);
    expect(getBodyScrollLockCount()).toBe(2);
    expect(document.body.style.overflow).toBe('hidden');

    await user.click(screen.getByRole('button', { name: 'Cerrar' }));
    expect(getBodyScrollLockCount()).toBe(1);
    expect(document.body.style.overflow).toBe('hidden');

    await user.click(within(drawer).getByRole('button', { name: 'Cerrar menú' }));
    expect(getBodyScrollLockCount()).toBe(0);
    expect(document.body.style.overflow).toBe('scroll');
  });
});
