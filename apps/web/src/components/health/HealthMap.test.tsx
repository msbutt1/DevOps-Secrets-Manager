import { fireEvent, render, screen, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import type { HealthMapSecret } from '@/types/api';
import { HealthMap } from './HealthMap';

const secret = (
  id: string,
  state: HealthMapSecret['state'],
  over: Partial<HealthMapSecret> = {},
): HealthMapSecret => ({
  secretId: id,
  keyName: `KEY_${id}`,
  vaultId: 'v1',
  vaultName: 'payments',
  environmentId: 'e1',
  environmentName: 'production',
  state,
  expiresAt: state === 'expired' ? '2020-01-01T12:00:00Z' : null,
  rotationDueAt:
    state === 'overdue'
      ? '2020-02-01T12:00:00Z'
      : state === 'soon' || state === 'ok'
        ? '2099-01-01T12:00:00Z'
        : null,
  ...over,
});

const SECRETS = [
  secret('a', 'ok'),
  secret('b', 'none'),
  secret('c', 'expired'),
  secret('d', 'overdue', { vaultId: 'v2', vaultName: 'billing', environmentName: 'staging' }),
  secret('e', 'soon', { vaultId: 'v2', vaultName: 'billing' }),
];

const ui = (secrets: HealthMapSecret[], total = secrets.length) => (
  <MemoryRouter>
    <HealthMap data={{ secrets, total }} />
  </MemoryRouter>
);
const show = (secrets = SECRETS, total?: number) => render(ui(secrets, total));

const blocks = () => screen.queryAllByRole('link', { name: /^KEY_/ });
const tabStops = () => blocks().filter((el) => el.getAttribute('tabindex') !== '-1');
const legend = (label: string) =>
  within(screen.getByRole('group', { name: 'Filter by status' })).getByRole('button', {
    name: new RegExp(`^${label}`),
  });

describe('HealthMap', () => {
  it('makes every secret a link named by key, vault, environment and status', () => {
    show();
    expect(blocks()).toHaveLength(SECRETS.length);
    const link = (name: RegExp) => screen.getByRole('link', { name });
    expect(link(/KEY_a.*payments.*production.*Rotation due Jan 1, 2099/)).toHaveAttribute(
      'href',
      '/vaults/v1?env=production&q=KEY_a',
    );
    expect(link(/KEY_b.*payments.*production.*No expiry date or rotation interval/)).toBeVisible();
    expect(link(/KEY_c.*payments.*production.*Expired/)).toBeVisible();
    expect(link(/KEY_d.*billing.*staging.*Rotation was due/)).toHaveAttribute(
      'href',
      '/vaults/v2?env=staging&q=KEY_d',
    );
  });

  it('tells due soon from on schedule in words, not only by colour', () => {
    const due = { rotationDueAt: '2099-01-01T12:00:00Z', keyName: 'KEY_same' };
    show([secret('1', 'soon', due), secret('2', 'ok', due)]);
    const [first, second] = blocks().map((el) => el.getAttribute('aria-label'));
    expect(first).not.toBe(second);
  });

  it('keeps exactly one block in the tab order and moves focus with the keyboard', () => {
    show();
    const all = blocks();
    expect(tabStops()).toEqual([all[0]]);
    all[0].focus();
    const press = (key: string, expected: number) => {
      fireEvent.keyDown(document.activeElement!, { key });
      expect(document.activeElement).toBe(all[expected]);
      expect(tabStops()).toEqual([all[expected]]);
    };
    press('ArrowLeft', 0);
    press('ArrowRight', 1);
    press('ArrowRight', 2);
    press('ArrowRight', 3);
    press('ArrowLeft', 2);
    press('End', 4);
    press('ArrowRight', 4);
    press('Home', 0);
  });

  it('keeps one tab stop when the focused secret disappears on a refresh', () => {
    const { rerender } = show();
    blocks()[0].focus();
    fireEvent.keyDown(document.activeElement!, { key: 'ArrowRight' });
    rerender(ui(SECRETS.filter((s) => s.secretId !== 'b')));
    expect(tabStops()).toHaveLength(1);
  });

  it('keeps one tab stop when a refresh puts a new secret first', () => {
    const { rerender } = show();
    rerender(ui([secret('0', 'ok'), ...SECRETS]));
    expect(tabStops()).toHaveLength(1);
  });

  it('keeps one tab stop when a refresh adds a secret after the focus has moved', () => {
    const { rerender } = show();
    blocks()[0].focus();
    fireEvent.keyDown(document.activeElement!, { key: 'ArrowRight' });
    rerender(ui([secret('0', 'ok'), ...SECRETS]));
    expect(tabStops()).toHaveLength(1);
  });

  it('presses a legend filter and releases it when chosen again', () => {
    show();
    const expired = legend('Expired');
    expect(expired).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(expired);
    expect(expired).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(legend('Overdue'));
    expect(expired).toHaveAttribute('aria-pressed', 'false');
    expect(legend('Overdue')).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(legend('Overdue'));
    expect(legend('Overdue')).toHaveAttribute('aria-pressed', 'false');
  });

  it('lists the secrets as a table, most urgent first, honouring the filter', () => {
    show();
    fireEvent.click(screen.getByRole('button', { name: 'Show as list' }));
    const keys = () =>
      within(screen.getByRole('table'))
        .getAllByRole('link')
        .map((el) => el.textContent);
    expect(keys()).toEqual(['KEY_c', 'KEY_d', 'KEY_e', 'KEY_a', 'KEY_b']);
    fireEvent.click(legend('Overdue'));
    expect(keys()).toEqual(['KEY_d']);
    fireEvent.click(legend('Overdue'));
    expect(keys()).toHaveLength(5);
    fireEvent.click(screen.getByRole('button', { name: 'Show as map' }));
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
  });

  it('limits a long list to 200 rows and says so', () => {
    const many = Array.from({ length: 201 }, (_, i) => secret(`${i}`, 'ok'));
    show(many);
    fireEvent.click(screen.getByRole('button', { name: 'Show as list' }));
    expect(within(screen.getByRole('table')).getAllByRole('link')).toHaveLength(200);
    expect(screen.getByText('Showing the 200 most urgent of 201.')).toBeInTheDocument();
  });

  it('shows a message when there are no secrets', () => {
    show([]);
    expect(screen.getByText(/No secrets yet/)).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
  });

  it('says when not every secret is shown', () => {
    show(SECRETS, 6000);
    expect(screen.getByText(/Showing 5 of 6000 secrets/)).toBeInTheDocument();
  });

  it('only speaks for the shown secrets when none of them needs attention', () => {
    show([secret('a', 'ok')], 2);
    expect(
      screen.getByText('Showing 1 of 2 secrets. None of these need attention.'),
    ).toBeInTheDocument();
  });

  it('says none need attention when every secret is shown', () => {
    show([secret('a', 'ok')]);
    expect(screen.getByText('1 secret in 1 vault. None need attention.')).toBeInTheDocument();
  });

  it('counts one secret in the singular', () => {
    show([secret('a', 'expired')]);
    expect(screen.getByText('1 secret in 1 vault. 1 needs attention.')).toBeInTheDocument();
  });
});
