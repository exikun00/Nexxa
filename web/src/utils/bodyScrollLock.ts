let lockCount = 0;
let savedBodyOverflow: string | null = null;
let savedScrollX = 0;
let savedScrollY = 0;

function restoreScrollPosition(): void {
  if (typeof window === 'undefined') return;
  if (window.scrollY !== savedScrollY || window.scrollX !== savedScrollX) {
    try {
      window.scrollTo(savedScrollX, savedScrollY);
    } catch {
      // Ignore in test environments where scrollTo is not implemented
    }
  }
}

/**
 * Decrements the shared body scroll lock counter and restores the saved
 * `document.body.style.overflow` and scroll position once all locks are released.
 */
export function unlockBodyScroll(): void {
  if (typeof document === 'undefined' || !document.body) return;
  if (lockCount === 0) return;
  lockCount -= 1;
  if (lockCount === 0) {
    document.body.style.overflow = savedBodyOverflow ?? '';
    savedBodyOverflow = null;
    restoreScrollPosition();
  }
}

/**
 * Acquires a reference-counted lock on `document.body.style.overflow`.
 * Returns an idempotent cleanup callback that releases this acquisition at most once.
 */
export function lockBodyScroll(): () => void {
  if (typeof document === 'undefined' || !document.body) {
    return () => {};
  }

  if (lockCount === 0) {
    savedScrollX = typeof window !== 'undefined' ? window.scrollX : 0;
    savedScrollY = typeof window !== 'undefined' ? window.scrollY : 0;
    savedBodyOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    restoreScrollPosition();
  }
  lockCount += 1;

  let released = false;
  return () => {
    if (released) return;
    released = true;
    unlockBodyScroll();
  };
}

export function getBodyScrollLockCount(): number {
  return lockCount;
}
