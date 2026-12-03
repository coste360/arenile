import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { baseRoutes, callsTo, json, meFor, problem, renderApp } from '../configuration/testing';
import { sortAccounts } from './recovery.schema';

const ACCOUNTS = 'POST /api/desktop/v1/password-recovery/accounts';
const COMPLETE = 'POST /api/desktop/v1/password-recovery';
const SUBMIT = 'Salva la password ed entra';

const STAFF = { id: 'u-2', email: 'cassa@lido.it', name: 'Bruno Cassa', owner: false };
const OWNER = { id: 'u-1', email: 'anna@lido.it', name: 'Anna Rossi', owner: true };

async function typePasswords(user: ReturnType<typeof userEvent.setup>, password: string) {
  await user.type(screen.getByLabelText('Nuova password'), password);
  await user.type(screen.getByLabelText('Ripeti la nuova password'), password);
}

describe('RecoveryPage', () => {
  it('reads the token from the fragment, resets the chosen user and signs in', async () => {
    const user = userEvent.setup();
    const { fetchMock, history } = renderApp('/admin/recover#token=tok-123', {
      ...baseRoutes('owner'),
      [ACCOUNTS]: () => json(200, { items: [STAFF, OWNER] }),
      [COMPLETE]: () => json(200, meFor('owner')),
    });
    const group = await screen.findByRole('radiogroup', { name: 'Utente' });
    // Owners first, nothing preselected with more than one user.
    const radios = within(group).getAllByRole('radio');
    expect(radios.map((r) => r.getAttribute('value'))).toEqual(['u-1', 'u-2']);
    expect(radios.every((r) => r.getAttribute('aria-checked') === 'false')).toBe(true);
    expect(within(group).getByText('Titolare')).toBeInTheDocument();
    // The token is no longer in the address bar, and it travels in the body.
    expect(history.location.hash).toBe('');
    const listBody = (await callsTo(
      fetchMock,
      'POST',
      '/api/desktop/v1/password-recovery/accounts',
    )[0]!.json()) as unknown;
    expect(listBody).toEqual({ token: 'tok-123' });

    await user.click(screen.getByRole('button', { name: SUBMIT }));
    expect(
      await screen.findByText("Scegli l'utente di cui reimpostare la password."),
    ).toBeInTheDocument();

    await user.click(within(group).getByRole('radio', { name: /Anna Rossi/ }));
    await typePasswords(user, 'spiaggia-sicura-2027');
    await user.click(screen.getByRole('button', { name: SUBMIT }));
    await waitFor(() =>
      expect(callsTo(fetchMock, 'POST', '/api/desktop/v1/password-recovery')).toHaveLength(1),
    );
    const body = (await callsTo(
      fetchMock,
      'POST',
      '/api/desktop/v1/password-recovery',
    )[0]!.json()) as unknown;
    expect(body).toEqual({ token: 'tok-123', user_id: 'u-1', password: 'spiaggia-sicura-2027' });
    // Signed in: the panel home, as after the login.
    await waitFor(() => expect(history.location.pathname).toMatch(/\/oggi$/));
  });

  it('preselects the only user and validates the password like the first run', async () => {
    const user = userEvent.setup();
    const { fetchMock } = renderApp('/admin/recover#token=tok-123', {
      [ACCOUNTS]: () => json(200, { items: [OWNER] }),
    });
    expect(await screen.findByRole('radio', { name: /Anna Rossi/ })).toHaveAttribute(
      'aria-checked',
      'true',
    );
    await user.type(screen.getByLabelText('Nuova password'), 'corta');
    await user.type(screen.getByLabelText('Ripeti la nuova password'), 'diversa');
    await user.click(screen.getByRole('button', { name: SUBMIT }));
    expect(
      await screen.findByText('La password deve avere almeno 10 caratteri.'),
    ).toBeInTheDocument();
    expect(screen.getByText('Le due password non coincidono.')).toBeInTheDocument();
    expect(callsTo(fetchMock, 'POST', '/api/desktop/v1/password-recovery')).toHaveLength(0);
  });

  it('shows server field errors next to the field', async () => {
    const user = userEvent.setup();
    renderApp('/admin/recover#token=tok-123', {
      [ACCOUNTS]: () => json(200, { items: [OWNER] }),
      [COMPLETE]: () =>
        problem(400, 'validation_failed', {
          errors: [{ field: 'password', message: 'La password è troppo comune.' }],
        }),
    });
    await screen.findByRole('radio', { name: /Anna Rossi/ });
    await typePasswords(user, 'password123');
    await user.click(screen.getByRole('button', { name: SUBMIT }));
    expect(await screen.findByText('La password è troppo comune.')).toBeInTheDocument();
  });

  it('explains an expired or used link and leads back to the login', async () => {
    renderApp('/admin/recover#token=old', {
      [ACCOUNTS]: () => problem(403, 'recovery_token_invalid'),
    });
    expect(await screen.findByText('Il collegamento non è più valido')).toBeInTheDocument();
    expect(screen.getByText(/Password dimenticata\?/)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: "Torna all'accesso" })).toHaveAttribute(
      'href',
      '/admin/login',
    );
  });

  it('explains a link consumed meanwhile on submit', async () => {
    const user = userEvent.setup();
    renderApp('/admin/recover#token=tok-123', {
      [ACCOUNTS]: () => json(200, { items: [OWNER] }),
      [COMPLETE]: () => problem(403, 'recovery_token_invalid'),
    });
    await screen.findByRole('radio', { name: /Anna Rossi/ });
    await typePasswords(user, 'spiaggia-sicura-2027');
    await user.click(screen.getByRole('button', { name: SUBMIT }));
    expect(await screen.findByText('Il collegamento non è più valido')).toBeInTheDocument();
  });

  it('without a token says where the page opens from', async () => {
    const { fetchMock } = renderApp('/admin/recover', {});
    expect(await screen.findByText('Collegamento incompleto')).toBeInTheDocument();
    expect(callsTo(fetchMock, 'POST', '/api/desktop/v1/password-recovery/accounts')).toHaveLength(
      0,
    );
  });
});

describe('sortAccounts', () => {
  it('puts owners first, then by name', () => {
    const zed = { ...STAFF, id: 'u-3', name: 'Zeno' };
    expect(sortAccounts([zed, STAFF, OWNER]).map((a) => a.id)).toEqual(['u-1', 'u-2', 'u-3']);
  });
});
