import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  EST_ID,
  baseRoutes,
  callsTo,
  json,
  problem,
  renderApp,
  type Handler,
} from '../configuration/testing';
import type * as Lib from './lib';
import { reloadPage } from './lib';

vi.mock('./lib', async (importOriginal) => ({
  ...(await importOriginal<typeof Lib>()),
  reloadPage: vi.fn(),
}));

const PAGE = `/admin/e/${EST_ID}/config/desktop`;
const CONFIG = '/api/desktop/v1/configuration';
const MAIL_TEST = '/api/desktop/v1/configuration/mail-test';

const META = {
  product: 'arenile',
  version: '1.0.0',
  api_version: '0.1.0',
  edition: 'desktop',
  desktop: { mode: 'local' },
  server_time: '2027-07-01T08:00:00Z',
  min_client_versions: { mobile: '0.1.0', desktop: '0.1.0' },
  capabilities: {},
  features: [],
};

const CONFIGURATION = {
  mail: {
    host: 'smtp.lido.it',
    security: 'starttls',
    username: 'prenotazioni@lido.it',
    password_set: true,
  },
  advanced: { require_totp_for_owners: false },
};

function routes(extra: Record<string, Handler> = {}): Record<string, Handler> {
  return {
    ...baseRoutes('owner'),
    'GET /api/admin/v1/meta': () => json(200, META),
    'GET /api/desktop/v1/settings': () =>
      json(200, {
        backup_dir: '/tmp/backups',
        backup_retention: 14,
        backup_daily: true,
        backup_on_exit: true,
        update_check: false,
        autostart: false,
        keep_running_in_tray: false,
        lan_enabled: false,
        lan_port: 8443,
      }),
    'GET /api/desktop/v1/backups': () => json(200, { directory: '/tmp/backups', items: [] }),
    [`GET ${CONFIG}`]: () => json(200, CONFIGURATION),
    ...extra,
  };
}

async function putBody(fetchMock: ReturnType<typeof vi.fn>) {
  await waitFor(() => expect(callsTo(fetchMock, 'PUT', CONFIG)).toHaveLength(1));
  return (await callsTo(fetchMock, 'PUT', CONFIG)[0]!.json()) as Record<string, unknown>;
}

afterEach(() => {
  vi.useRealTimers();
  vi.mocked(reloadPage).mockClear();
});

describe('DesktopConfigurationSection', () => {
  it('loads the saved values and keeps the saved password when the field is empty', async () => {
    const user = userEvent.setup();
    const { fetchMock } = renderApp(
      PAGE,
      routes({ [`PUT ${CONFIG}`]: () => json(202, CONFIGURATION) }),
    );
    expect(await screen.findByLabelText(/^Server SMTP/)).toHaveValue('smtp.lido.it');
    expect(screen.getByLabelText(/^Password/)).toHaveAttribute('placeholder', 'Salvata');
    expect(screen.getByLabelText(/^Porta/)).toHaveAttribute('placeholder', '587');
    expect(screen.getByLabelText(/^Giorni di conservazione/)).toHaveAttribute('placeholder', '30');

    await user.type(screen.getByLabelText(/^Mittente/), 'Lido <info@lido.it>');
    await user.type(screen.getByLabelText(/^Giorni di conservazione/), '60');
    await user.click(screen.getByRole('button', { name: 'Salva e riavvia' }));
    expect(await putBody(fetchMock)).toEqual({
      mail: {
        host: 'smtp.lido.it',
        security: 'starttls',
        username: 'prenotazioni@lido.it',
        from: 'Lido <info@lido.it>',
      },
      advanced: {
        require_totp_for_owners: false,
        webhooks_allow_private: false,
        webhook_attempt_retention_days: 60,
      },
    });
  });

  it('keeps the saved automatic sign-out', async () => {
    const user = userEvent.setup();
    const { fetchMock } = renderApp(
      PAGE,
      routes({
        [`GET ${CONFIG}`]: () =>
          json(200, { ...CONFIGURATION, advanced: { session_idle_timeout: '8h' } }),
        [`PUT ${CONFIG}`]: () => json(202, CONFIGURATION),
      }),
    );
    expect((await screen.findAllByText('8 ore (un turno)')).length).toBeGreaterThan(0);
    await user.click(screen.getByRole('button', { name: 'Salva e riavvia' }));
    const body = await putBody(fetchMock);
    expect((body.advanced as Record<string, unknown>).session_idle_timeout).toBe('8h');
  });

  it('removes the saved password only on request, a typed one replaces it', async () => {
    const user = userEvent.setup();
    const { fetchMock } = renderApp(
      PAGE,
      routes({ [`PUT ${CONFIG}`]: () => json(202, CONFIGURATION) }),
    );
    await user.click(await screen.findByRole('button', { name: 'Rimuovi password' }));
    expect(
      screen.getByText('La password salvata verrà rimossa al salvataggio.'),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Salva e riavvia' }));
    const body = await putBody(fetchMock);
    expect((body.mail as Record<string, unknown>).password).toBe('');
  });

  it('sends a typed password', async () => {
    const user = userEvent.setup();
    const { fetchMock } = renderApp(
      PAGE,
      routes({ [`PUT ${CONFIG}`]: () => json(202, CONFIGURATION) }),
    );
    await user.type(await screen.findByLabelText(/^Password/), 'nuova-segreta');
    await user.click(screen.getByRole('button', { name: 'Salva e riavvia' }));
    const body = await putBody(fetchMock);
    expect((body.mail as Record<string, unknown>).password).toBe('nuova-segreta');
  });

  it('warns about an unencrypted connection and shows the default port', async () => {
    const user = userEvent.setup();
    renderApp(PAGE, routes());
    await user.click(await screen.findByRole('combobox', { name: /^Sicurezza/ }));
    await user.click(await screen.findByRole('option', { name: 'TLS' }));
    expect(screen.getByLabelText(/^Porta/)).toHaveAttribute('placeholder', '465');
    await user.click(screen.getByRole('combobox', { name: /^Sicurezza/ }));
    await user.click(await screen.findByRole('option', { name: 'Nessuna cifratura' }));
    expect(screen.getByText('Connessione non cifrata')).toBeInTheDocument();
  });

  it('shows server field errors on their fields', async () => {
    const user = userEvent.setup();
    renderApp(
      PAGE,
      routes({
        [`PUT ${CONFIG}`]: () =>
          problem(400, 'validation_failed', {
            errors: [{ field: 'mail.host', message: 'Server non valido.' }],
          }),
      }),
    );
    await user.click(await screen.findByRole('button', { name: 'Salva e riavvia' }));
    const message = await screen.findByText('Server non valido.');
    expect(screen.getByLabelText(/^Server SMTP/)).toHaveAttribute(
      'aria-describedby',
      expect.stringContaining(message.id),
    );
  });

  it('sends a test email to the signed-in user, or shows why it failed', async () => {
    const user = userEvent.setup();
    let attempt = 0;
    const { fetchMock } = renderApp(
      PAGE,
      routes({
        [`POST ${MAIL_TEST}`]: () => {
          attempt++;
          if (attempt === 1) return new Response(null, { status: 204 });
          if (attempt === 2)
            return problem(422, 'mail_test_failed', { detail: '535 authentication failed' });
          return problem(409, 'mail_not_configured');
        },
      }),
    );
    const send = await screen.findByRole('button', { name: 'Invia email di prova' });
    await user.click(send);
    expect(
      await screen.findByText(/Email di prova inviata a gestore@example\.it/),
    ).toBeInTheDocument();
    expect(await callsTo(fetchMock, 'POST', MAIL_TEST)[0]!.json()).toEqual({});

    await user.type(screen.getByLabelText('Destinatario della prova'), 'altro@lido.it');
    await user.click(send);
    const failed = await screen.findByRole('alert');
    expect(within(failed).getByText('Invio non riuscito')).toBeInTheDocument();
    expect(within(failed).getByText('535 authentication failed')).toBeInTheDocument();
    expect(await callsTo(fetchMock, 'POST', MAIL_TEST)[1]!.json()).toEqual({
      to: 'altro@lido.it',
    });

    await user.click(send);
    expect(await screen.findByText('Posta in uscita non configurata')).toBeInTheDocument();
    // The test never saves the form.
    expect(callsTo(fetchMock, 'PUT', CONFIG)).toHaveLength(0);
  });

  it('waits for the restarted server, then reloads the page', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    renderApp(PAGE, routes({ [`PUT ${CONFIG}`]: () => json(202, CONFIGURATION) }));
    await user.click(await screen.findByRole('button', { name: 'Salva e riavvia' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('Riavvio del server interno…')).toBeInTheDocument();
    expect(reloadPage).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(3000);
    await waitFor(() => expect(reloadPage).toHaveBeenCalledTimes(1));
  });

  it('gives up after a minute if the server does not come back', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    let down = false;
    renderApp(
      PAGE,
      routes({
        'GET /api/admin/v1/meta': () => (down ? problem(503, 'internal_error') : json(200, META)),
        [`PUT ${CONFIG}`]: () => {
          down = true;
          return json(202, CONFIGURATION);
        },
      }),
    );
    await user.click(await screen.findByRole('button', { name: 'Salva e riavvia' }));
    await screen.findByRole('alertdialog');
    await vi.advanceTimersByTimeAsync(61_000);
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText('Il server interno non risponde')).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Ricarica la pagina' }));
    expect(reloadPage).toHaveBeenCalledTimes(1);
  });
});
