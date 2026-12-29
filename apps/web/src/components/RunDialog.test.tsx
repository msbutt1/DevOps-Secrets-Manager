import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, useLocation } from 'react-router-dom';
import type { MockInstance } from 'vitest';
import { searchApi, vaultsApi } from '@/lib/api-client';
import { RunDialog } from './RunDialog';

vi.mock('@/contexts/OrganizationContext', () => ({
  useCurrentOrganization: () => ({ currentOrganization: { id: 'org1' } }),
}));

type Results = Awaited<ReturnType<typeof searchApi.secrets>>;

const hit = (keyName: string, environmentName = 'production') =>
  ({
    secretId: `id-${keyName}`,
    keyName,
    vaultId: 'v1',
    vaultName: 'payments',
    environmentName,
  }) as Results[number];

const Location = () => {
  const { pathname, search } = useLocation();
  return <output data-testid="location">{pathname + search}</output>;
};

function show() {
  const onClose = vi.fn();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={['/start']}>
        <RunDialog onClose={onClose} />
        <Location />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return onClose;
}

const input = () => screen.getByRole('combobox');
const type = (value: string) => fireEvent.change(input(), { target: { value } });
const press = (key: string) => fireEvent.keyDown(input(), { key });
const enter = () => fireEvent.submit(input().closest('form')!);
const location = () => screen.getByTestId('location').textContent;
const options = () => screen.queryAllByRole('option').map((el) => el.textContent);
const selected = () => screen.queryByRole('option', { selected: true })?.textContent;
const openButton = () => screen.getByRole('button', { name: 'Open' });

describe('RunDialog', () => {
  let search: MockInstance<typeof searchApi.secrets>;

  beforeEach(() => {
    // jsdom has no layout, so it does not implement scrolling
    Element.prototype.scrollIntoView = vi.fn();
    vi.spyOn(vaultsApi, 'list').mockResolvedValue([
      { id: 'v1', name: 'payments' },
      { id: 'v2', name: 'billing' },
    ] as Awaited<ReturnType<typeof vaultsApi.list>>);
    search = vi.spyOn(searchApi, 'secrets').mockResolvedValue([]);
  });
  afterEach(() => vi.restoreAllMocks());

  it('filters pages and vaults by typing and opens the one chosen with the arrows', async () => {
    const onClose = show();
    await screen.findByRole('option', { name: /billing/ });
    expect(input()).toHaveFocus();
    expect(search).not.toHaveBeenCalled();

    type('  BILL ');
    expect(options()).toEqual(['billingVault']);

    type('i');
    const all = options();
    expect(all.length).toBeGreaterThan(1);
    press('ArrowUp');
    expect(selected()).toBe(all[0]);
    press('ArrowDown');
    expect(selected()).toBe(all[1]);
    for (let i = 0; i < all.length + 2; i++) press('ArrowDown');
    expect(selected()).toBe(all[all.length - 1]);

    type('bill');
    enter();
    expect(location()).toBe('/vaults/v2');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('opens a page', async () => {
    show();
    type('audit');
    enter();
    expect(location()).toBe('/audit');
  });

  it('opens a secret result with its environment and key in the address', async () => {
    search.mockResolvedValue([hit('A&B=C', 'qa #1')]);
    show();
    type('zzz');
    await screen.findByRole('option', { name: /A&B=C/ });
    expect(search).toHaveBeenCalledWith('zzz', 'org1');
    enter();
    const url = new URL(location()!, 'http://localhost');
    expect(url.pathname).toBe('/vaults/v1');
    expect(url.searchParams.get('env')).toBe('qa #1');
    expect(url.searchParams.get('q')).toBe('A&B=C');
  });

  it('can still open a result after an arrow key was pressed during the search', async () => {
    search.mockResolvedValue([hit('STRIPE_KEY')]);
    show();
    type('stripe');
    press('ArrowDown');
    await screen.findByRole('option', { name: /STRIPE_KEY/ });
    expect(selected()).toContain('STRIPE_KEY');
    enter();
    expect(location()).toContain('q=STRIPE_KEY');
  });

  it('disables Open when nothing matches', async () => {
    const onClose = show();
    type('qqqq');
    expect(await screen.findByText(/Nothing you can open matches/)).toBeInTheDocument();
    expect(openButton()).toBeDisabled();
    enter();
    expect(location()).toBe('/start');
    expect(onClose).not.toHaveBeenCalled();
  });

  it('says when secret names could not be searched', async () => {
    search.mockRejectedValue(new Error('down'));
    show();
    type('qqqq');
    expect(await screen.findByText(/could not be searched/)).toBeInTheDocument();
    expect(openButton()).toBeDisabled();
  });

  it('closes on Escape', () => {
    const onClose = show();
    press('Escape');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('never offers results of an earlier term while a new search runs', async () => {
    const answers: Record<string, (r: Results) => void> = {};
    search.mockImplementation(
      (term) => new Promise<Results>((resolve) => (answers[term] = resolve)),
    );
    show();
    type('alpha');
    await waitFor(() => expect(answers.alpha).toBeDefined());
    await act(async () => answers.alpha([hit('ALPHA_KEY')]));
    expect(await screen.findByRole('option', { name: /ALPHA_KEY/ })).toBeInTheDocument();

    type('beta');
    // Both before and after the debounce fires
    expect(options()).toEqual([]);
    expect(openButton()).toBeDisabled();
    await waitFor(() => expect(answers.beta).toBeDefined());
    expect(options()).toEqual([]);

    type('gamma');
    await waitFor(() => expect(answers.gamma).toBeDefined());
    await act(async () => answers.gamma([hit('GAMMA_KEY')]));
    await act(async () => answers.beta([hit('BETA_KEY')]));
    await waitFor(() => expect(options()).toEqual(['GAMMA_KEYpayments / production']));
  });
});
