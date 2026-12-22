import { act, fireEvent, render, screen } from '@testing-library/react';
import { I18nextProvider } from 'react-i18next';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { createAdminTestI18n } from '../../../i18n';
import { SpotCalendarButton } from './SpotCalendarDialog';

vi.mock('@tanstack/react-router', () => ({ useNavigate: () => vi.fn() }));
vi.mock('./SpotCalendarView', () => ({ SpotCalendarView: () => <div data-testid="preview" /> }));

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

const wait = () => act(() => vi.advanceTimersByTime(1000));

it('previews the calendar on hover, never on focus', () => {
  render(
    <I18nextProvider i18n={createAdminTestI18n()}>
      <SpotCalendarButton
        establishmentId="e1"
        spot={{ spot_id: 's1', label: 'A1' }}
        canSeeCustomers
      />
    </I18nextProvider>,
  );
  const button = screen.getByRole('button', { name: 'Calendario' });

  // The quick sheet focuses the button when it opens.
  act(() => button.focus());
  wait();
  expect(screen.queryByTestId('preview')).not.toBeInTheDocument();

  fireEvent.pointerEnter(button, { pointerType: 'mouse' });
  wait();
  expect(screen.getByTestId('preview')).toBeInTheDocument();
});
