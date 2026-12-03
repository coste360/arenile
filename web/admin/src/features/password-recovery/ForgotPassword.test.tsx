import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { callsTo, json, problem, renderApp } from '../configuration/testing';
import type * as Loopback from './loopback';
import { browserOnLoopback, isLoopbackHost } from './loopback';

vi.mock('./loopback', async (importOriginal) => {
  const actual = await importOriginal<typeof Loopback>();
  return { ...actual, browserOnLoopback: vi.fn(() => true) };
});

const REQUEST = 'POST /api/desktop/v1/password-recovery/request';
const LINK = 'Password dimenticata?';

function meta(edition: 'server' | 'desktop', mode: 'local' | 'lan' = 'local') {
  return json(200, {
    product: 'arenile',
    version: '1.0.0',
    api_version: '0.1.0',
    edition,
    ...(edition === 'desktop' ? { desktop: { mode } } : {}),
    server_time: '2027-07-01T08:00:00Z',
    min_client_versions: { mobile: '0.1.0', desktop: '0.1.0' },
    capabilities: {},
    features: [],
  });
}

const anonymous = { 'GET /api/admin/v1/auth/me': () => problem(401, 'unauthorized') };

afterEach(() => {
  vi.mocked(browserOnLoopback).mockReturnValue(true);
});

describe('ForgotPassword on the login page', () => {
  it('is not offered on the server edition', async () => {
    const { fetchMock } = renderApp('/admin/login', {
      ...anonymous,
      'GET /api/admin/v1/meta': () => meta('server'),
    });
    await screen.findByRole('button', { name: 'Accedi' });
    await waitFor(() => expect(callsTo(fetchMock, 'GET', '/api/admin/v1/meta')).toHaveLength(1));
    expect(screen.queryByRole('button', { name: LINK })).not.toBeInTheDocument();
  });

  it('on the PC asks the launcher to open the recovery page', async () => {
    const user = userEvent.setup();
    const { fetchMock } = renderApp('/admin/login', {
      ...anonymous,
      'GET /api/admin/v1/meta': () => meta('desktop'),
      [REQUEST]: () => new Response(null, { status: 202 }),
    });
    await user.click(await screen.findByRole('button', { name: LINK }));
    expect(
      await screen.findByText(/Si è aperta la pagina per reimpostare la password/),
    ).toBeInTheDocument();
    expect(callsTo(fetchMock, 'POST', '/api/desktop/v1/password-recovery/request')).toHaveLength(1);
  });

  it('asks to wait when requests come too fast', async () => {
    const user = userEvent.setup();
    renderApp('/admin/login', {
      ...anonymous,
      'GET /api/admin/v1/meta': () => meta('desktop', 'lan'),
      [REQUEST]: () => problem(429, 'rate_limited'),
    });
    await user.click(await screen.findByRole('button', { name: LINK }));
    expect(await screen.findByText(/attendi qualche secondo e riprova/)).toBeInTheDocument();
  });

  it('from a LAN device explains that the reset happens on the PC', async () => {
    vi.mocked(browserOnLoopback).mockReturnValue(false);
    const user = userEvent.setup();
    const { fetchMock } = renderApp('/admin/login', {
      ...anonymous,
      'GET /api/admin/v1/meta': () => meta('desktop', 'lan'),
    });
    await user.click(await screen.findByRole('button', { name: LINK }));
    expect(await screen.findByText(/Reimposta password…/)).toBeInTheDocument();
    expect(screen.getByText('Si reimposta dal computer del lido')).toBeInTheDocument();
    expect(callsTo(fetchMock, 'POST', '/api/desktop/v1/password-recovery/request')).toHaveLength(0);
  });
});

describe('isLoopbackHost', () => {
  it.each([
    ['127.0.0.1', true],
    ['127.1.2.3', true],
    ['localhost', true],
    ['LOCALHOST', true],
    ['::1', true],
    ['[::1]', true],
    ['192.168.1.20', false],
    ['arenile.local', false],
    ['127.0.0.1.example.com', false],
    ['', false],
  ])('%s -> %s', (host, want) => expect(isLoopbackHost(host)).toBe(want));
});
