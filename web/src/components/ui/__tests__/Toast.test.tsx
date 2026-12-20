import { describe, expect, it, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ToastProvider, useToast } from '../Toast';
import { I18nProvider, useI18n } from '../../../i18n';

function ToastLocaleHarness() {
  const { notify } = useToast();
  const { setLocale } = useI18n();

  return (
    <div>
      <button type="button" onClick={() => notify('Hola mundo', 'info')}>
        Show toast
      </button>
      <button type="button" onClick={() => setLocale('en_US')}>
        Switch to EN
      </button>
      <button type="button" onClick={() => setLocale('es_ES')}>
        Switch to ES
      </button>
    </div>
  );
}

describe('ToastProvider reactive locale updates', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('updates close button aria-label reactively when I18nProvider inside ToastProvider changes locale', async () => {
    const user = userEvent.setup();

    // Matches App.tsx nesting: ToastProvider wraps I18nProvider
    render(
      <ToastProvider>
        <I18nProvider initialLocale="es_DO">
          <ToastLocaleHarness />
        </I18nProvider>
      </ToastProvider>
    );

    await user.click(screen.getByRole('button', { name: 'Show toast' }));
    expect(screen.getByText('Hola mundo')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Cerrar notificación' })).toBeInTheDocument();

    // Switch locale to English while toast is mounted -> aria-label updates immediately
    await user.click(screen.getByRole('button', { name: 'Switch to EN' }));
    expect(screen.getByRole('button', { name: 'Close notification' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Cerrar notificación' })).not.toBeInTheDocument();

    // Switch locale back to Spanish -> aria-label updates back immediately
    await user.click(screen.getByRole('button', { name: 'Switch to ES' }));
    expect(screen.getByRole('button', { name: 'Cerrar notificación' })).toBeInTheDocument();
  });
});
