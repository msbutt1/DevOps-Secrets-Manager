import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, Route, Routes, useNavigate } from 'react-router-dom';
import type { ReactNode } from 'react';
import {
  environmentsApi,
  secretsApi,
  serviceTokensApi,
  statsApi,
  vaultsApi,
} from '@/lib/api-client';
import { Toaster } from '@/components/ui/toaster';
import { VaultPage } from './VaultPage';

// The frame around the page needs a signed-in session and is not under test
vi.mock('@/components/AppLayout', () => ({
  AppLayout: ({ children }: { children: ReactNode }) => <main>{children}</main>,
}));

type Revealed = Awaited<ReturnType<typeof secretsApi.reveal>>;

const secrets: Record<string, string[]> = {
  'a-development': ['ALPHA', 'BRAVO'],
  'a-production': ['CHARLIE'],
  'b-development': ['DELTA'],
};

const Go = () => {
  const navigate = useNavigate();
  return (
    <>
      <button onClick={() => navigate('/vaults/b')}>Go to vault b</button>
      <button onClick={() => navigate('/vaults/a?env=staging&q=NEW')}>Follow a link</button>
    </>
  );
};

function show(at = '/vaults/a', prepare?: (client: QueryClient) => void) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  prepare?.(client);
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[at]}>
        <Go />
        <Routes>
          <Route path="/vaults/:id" element={<VaultPage />} />
        </Routes>
      </MemoryRouter>
      <Toaster />
    </QueryClientProvider>,
  );
  return client;
}

const box = (key: string) => screen.getByRole('checkbox', { name: `Select ${key}` });
const filter = () => screen.getByLabelText('Filter secrets by name');
const openReveal = (key: string) =>
  fireEvent.click(screen.getByText(key).closest('tr')!.querySelector('[title="Reveal"]')!);
const askForValue = () =>
  fireEvent.click(screen.getByRole('button', { name: 'Reveal Secret Value' }));
const answer = (value: string) => ({ value, expiresIn: 30 }) as Revealed;

describe('VaultPage', () => {
  beforeEach(() => {
    vi.spyOn(vaultsApi, 'get').mockImplementation(
      async (id) =>
        ({ id, name: `vault-${id}`, userRole: 'owner' }) as Awaited<
          ReturnType<typeof vaultsApi.get>
        >,
    );
    vi.spyOn(environmentsApi, 'list').mockImplementation(
      async (vaultId) =>
        ['development', 'production'].map((name) => ({
          id: `${vaultId}-${name}`,
          name,
          vaultId,
        })) as Awaited<ReturnType<typeof environmentsApi.list>>,
    );
    vi.spyOn(secretsApi, 'list').mockImplementation(
      async (envId) =>
        (secrets[envId] ?? []).map((keyName) => ({
          id: keyName,
          keyName,
          version: 1,
          updatedAt: '2026-01-01T00:00:00Z',
          createdAt: '2026-01-01T00:00:00Z',
        })) as Awaited<ReturnType<typeof secretsApi.list>>,
    );
  });
  afterEach(() => vi.restoreAllMocks());

  it('clears the selection when the environment changes', async () => {
    show();
    await screen.findByText('ALPHA');
    fireEvent.click(box('ALPHA'));
    fireEvent.click(box('BRAVO'));
    expect(screen.getByText(/^2 selected/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('tab', { name: /^production/ }));
    await screen.findByText('CHARLIE');
    expect(box('CHARLIE')).not.toBeChecked();
    expect(screen.queryByText(/^\d+ selected/)).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('tab', { name: /^development/ }));
    await screen.findByText('ALPHA');
    expect(box('ALPHA')).not.toBeChecked();
    expect(box('BRAVO')).not.toBeChecked();
  });

  it('starts another vault with nothing selected and no filter', async () => {
    show();
    await screen.findByText('ALPHA');
    fireEvent.change(filter(), { target: { value: 'ALP' } });
    fireEvent.click(box('ALPHA'));
    fireEvent.click(screen.getByRole('button', { name: 'Go to vault b' }));
    await screen.findByText('DELTA');
    expect(filter()).toHaveValue('');
    expect(box('DELTA')).not.toBeChecked();
    expect(screen.queryByText(/^\d+ selected/)).not.toBeInTheDocument();
  });

  it('never shows the answer to a reveal that was closed before it arrived', async () => {
    const pending: Record<string, (value: Revealed) => void> = {};
    vi.spyOn(secretsApi, 'reveal').mockImplementation(
      (id) => new Promise<Revealed>((resolve) => (pending[id] = resolve)),
    );
    show();
    await screen.findByText('ALPHA');
    openReveal('ALPHA');
    askForValue();
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    openReveal('BRAVO');

    await act(async () => pending.ALPHA(answer('value-of-alpha')));
    expect(screen.queryByText('value-of-alpha')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Reveal Secret Value' })).toBeEnabled();

    askForValue();
    await act(async () => pending.BRAVO(answer('value-of-bravo')));
    expect(screen.getByText('value-of-bravo')).toBeInTheDocument();
    expect(screen.queryByText('value-of-alpha')).not.toBeInTheDocument();
  });

  it('ignores a late answer that arrives while the next one is being fetched', async () => {
    const pending: Record<string, (value: Revealed) => void> = {};
    vi.spyOn(secretsApi, 'reveal').mockImplementation(
      (id) => new Promise<Revealed>((resolve) => (pending[id] = resolve)),
    );
    show();
    await screen.findByText('ALPHA');
    openReveal('ALPHA');
    askForValue();
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    openReveal('BRAVO');
    askForValue();
    await act(async () => pending.ALPHA(answer('value-of-alpha')));
    expect(screen.queryByText('value-of-alpha')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Decrypting...' })).toBeDisabled();
  });

  it('says so when a value cannot be revealed', async () => {
    vi.spyOn(secretsApi, 'reveal').mockRejectedValue(new Error('Decryption key unavailable'));
    show();
    await screen.findByText('ALPHA');
    openReveal('ALPHA');
    askForValue();
    expect(await screen.findByText('Could not reveal the value')).toBeInTheDocument();
    expect(screen.getByText('Decryption key unavailable')).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Reveal Secret Value' })).toBeEnabled(),
    );
  });

  it('says when the filter matches nothing, and clears it', async () => {
    show();
    await screen.findByText('ALPHA');
    fireEvent.change(filter(), { target: { value: 'zzz' } });
    expect(screen.getByText(/No secret in development matches/)).toHaveTextContent('zzz');
    expect(screen.queryByText(/Add First Secret/)).not.toBeInTheDocument();
    expect(screen.getByText('0 of 2 secrets in development')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Clear filter' }));
    expect(screen.getByText('ALPHA')).toBeInTheDocument();
  });

  it('never deletes a selected secret that the filter has hidden', async () => {
    show();
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select ALPHA' }));
    expect(screen.getByText('1 selected')).toBeInTheDocument();
    fireEvent.change(filter(), { target: { value: 'BRAVO' } });
    expect(screen.queryByText('1 selected')).not.toBeInTheDocument();
    const all = screen.getByRole('checkbox', { name: 'Select all secrets in this environment' });
    expect(all).not.toBeChecked();

    const remove = vi.spyOn(secretsApi, 'delete').mockResolvedValue(undefined as never);
    fireEvent.click(all);
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    fireEvent.change(screen.getByRole('dialog').querySelector('input')!, {
      target: { value: 'delete 1' },
    });
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(remove).toHaveBeenCalledTimes(1));
    expect(remove).toHaveBeenCalledWith('BRAVO');
  });

  it('does not call an environment empty, or delete it, when its secrets did not load', async () => {
    vi.mocked(secretsApi.list).mockRejectedValue(new Error('Down'));
    show();
    expect(await screen.findByText('Could not load the secrets in development')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Add First Secret' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Delete Environment/ })).toBeDisabled();
    expect(screen.getByRole('button', { name: /Export/ })).toBeDisabled();
  });

  it('will not delete an environment on the word of an old, empty list', async () => {
    vi.mocked(secretsApi.list).mockResolvedValue([]);
    const client = show();
    expect(await screen.findByRole('button', { name: 'Add First Secret' })).toBeInTheDocument();
    const remove = screen.getByRole('button', { name: /Delete Environment/ });
    await waitFor(() => expect(remove).toBeEnabled());

    vi.mocked(secretsApi.list).mockRejectedValue(new Error('Down'));
    await act(() => client.invalidateQueries({ queryKey: ['secrets'] }));
    expect(await screen.findByText('Could not load the secrets in development')).toBeVisible();
    expect(remove).toBeDisabled();
  });

  it('keeps showing a list that could not be refreshed, and says it may be old', async () => {
    const client = show();
    await screen.findByText('ALPHA');
    vi.mocked(secretsApi.list).mockRejectedValue(new Error('Down'));
    await act(() => client.invalidateQueries({ queryKey: ['secrets'] }));
    expect(await screen.findByRole('alert')).toHaveTextContent('may be out of date');
    expect(screen.getByText('ALPHA')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Delete Environment/ })).toBeDisabled();
  });

  it('opens the environment a link names when the vault answers last', async () => {
    let finish!: () => void;
    const late = new Promise<void>((resolve) => (finish = resolve));
    vi.mocked(vaultsApi.get).mockImplementation(async (id) => {
      await late;
      return { id, name: `vault-${id}`, userRole: 'owner' } as never;
    });
    show('/vaults/a?env=production&q=CHARLIE');
    await waitFor(() => expect(secretsApi.list).toHaveBeenCalledWith('a-production'));
    await act(async () => finish());
    expect(await screen.findByText('CHARLIE', { selector: 'div' })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /^production/ })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    expect(filter()).toHaveValue('CHARLIE');
  });

  it('asks again when secrets were added while the deletion was being confirmed', async () => {
    const remove = vi.spyOn(environmentsApi, 'delete').mockResolvedValue(undefined as never);
    show();
    await screen.findByText('ALPHA');
    const open = screen.getByRole('button', { name: /Delete Environment/ });
    await waitFor(() => expect(open).toBeEnabled());
    fireEvent.click(open);
    const dialog = screen.getByRole('dialog');
    expect(dialog).toHaveTextContent('all 2 secrets');
    vi.mocked(secretsApi.list).mockResolvedValue(
      ['ALPHA', 'BRAVO', 'ADDED'].map((keyName) => ({ id: keyName, keyName })) as never,
    );
    fireEvent.change(dialog.querySelector('input')!, { target: { value: 'development' } });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Delete Environment' }));
    expect(await screen.findByText('Nothing was deleted')).toBeInTheDocument();
    expect(remove).not.toHaveBeenCalled();
    expect(screen.getByRole('dialog')).toHaveTextContent('all 3 secrets');

    fireEvent.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Delete Environment' }),
    );
    await waitFor(() => expect(remove).toHaveBeenCalledWith('a-development'));
  });

  it('deletes nothing when the confirmation is cancelled during the check', async () => {
    const remove = vi.spyOn(environmentsApi, 'delete').mockResolvedValue(undefined as never);
    show();
    await screen.findByText('ALPHA');
    const open = screen.getByRole('button', { name: /Delete Environment/ });
    await waitFor(() => expect(open).toBeEnabled());
    fireEvent.click(open);
    const dialog = within(screen.getByRole('dialog'));
    const same = await vi.mocked(secretsApi.list).getMockImplementation()!('a-development');
    let finish!: (list: typeof same) => void;
    vi.mocked(secretsApi.list).mockReturnValue(new Promise((resolve) => (finish = resolve)));
    fireEvent.change(dialog.getByRole('textbox'), { target: { value: 'development' } });
    fireEvent.click(dialog.getByRole('button', { name: 'Delete Environment' }));
    await waitFor(() =>
      expect(dialog.getByRole('button', { name: 'Delete Environment' })).toBeDisabled(),
    );
    fireEvent.click(dialog.getByRole('button', { name: 'Cancel' }));
    await act(async () => finish(same));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(remove).not.toHaveBeenCalled();
  });

  it('does not trust an old list that still has the environment a link names', async () => {
    vi.mocked(environmentsApi.list).mockResolvedValue([
      { id: 'a-development', name: 'development' },
    ] as never);
    show('/vaults/a?env=production&q=ALPHA', (client) =>
      client.setQueryData(
        ['environments', 'list', 'a'],
        [
          { id: 'a-development', name: 'development' },
          { id: 'a-production', name: 'production' },
        ],
      ),
    );
    expect(await screen.findByText('This vault has no production environment')).toBeVisible();
    expect(await screen.findByText('BRAVO')).toBeInTheDocument();
    expect(filter()).toHaveValue('');
  });

  it('keeps the link for another try when the environments cannot be loaded', async () => {
    vi.mocked(environmentsApi.list).mockRejectedValueOnce(new Error('Down'));
    show('/vaults/a?env=production&q=CHARLIE', (client) =>
      client.setQueryData(
        ['environments', 'list', 'a'],
        [{ id: 'a-development', name: 'development' }],
      ),
    );
    fireEvent.click(await screen.findByRole('button', { name: 'Try Again' }));
    expect(await screen.findByText('CHARLIE', { selector: 'div' })).toBeInTheDocument();
  });

  it('stops a bulk delete when it is cancelled, and says how far it got', async () => {
    show();
    await screen.findByText('ALPHA');
    fireEvent.click(
      screen.getByRole('checkbox', { name: 'Select all secrets in this environment' }),
    );
    let finish!: () => void;
    const remove = vi
      .spyOn(secretsApi, 'delete')
      .mockReturnValue(new Promise<never>((resolve) => (finish = resolve as () => void)));
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    const dialog = within(screen.getByRole('dialog'));
    fireEvent.change(dialog.getByRole('textbox'), { target: { value: 'delete 2' } });
    fireEvent.click(dialog.getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(remove).toHaveBeenCalledTimes(1));
    fireEvent.click(dialog.getByRole('button', { name: 'Cancel' }));
    await act(async () => finish());
    expect(await screen.findByText('Stopped after 1 of 2')).toBeInTheDocument();
    expect(remove).toHaveBeenCalledTimes(1);
  });

  it('asks for the environments again when a link arrives while the vault is open', async () => {
    show();
    await screen.findByText('ALPHA');
    vi.mocked(environmentsApi.list).mockResolvedValue([
      { id: 'a-development', name: 'development' },
      { id: 'a-staging', name: 'staging' },
    ] as never);
    vi.mocked(secretsApi.list).mockResolvedValue([{ id: 'NEW', keyName: 'NEW' }] as never);
    fireEvent.click(screen.getByRole('button', { name: 'Follow a link' }));
    expect(await screen.findByRole('tab', { name: /^staging/ })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    expect(filter()).toHaveValue('NEW');
  });

  it('follows the link once the connection is back, without being asked', async () => {
    vi.mocked(environmentsApi.list).mockRejectedValueOnce(new Error('Down'));
    const client = show('/vaults/a?env=production&q=CHARLIE', (c) =>
      c.setQueryData(['environments', 'list', 'a'], [{ id: 'a-development', name: 'development' }]),
    );
    await screen.findByRole('button', { name: 'Try Again' });
    // What returning to the tab or reconnecting does
    await act(() => client.refetchQueries({ queryKey: ['environments'] }));
    expect(await screen.findByText('CHARLIE', { selector: 'div' })).toBeInTheDocument();
  });

  it('keeps the link while the connection is down', async () => {
    vi.mocked(environmentsApi.list).mockRejectedValueOnce(new Error('Down'));
    const client = show('/vaults/a?env=production&q=CHARLIE');
    await screen.findByRole('button', { name: 'Try Again' });
    try {
      act(() => onlineManager.setOnline(false));
      await act(async () => {
        void client.refetchQueries({ queryKey: ['environments'] });
        // The page hears about the paused request in a later task
        await new Promise((resolve) => setTimeout(resolve, 20));
      });
      expect(client.getQueryState(['environments', 'list', 'a'])?.fetchStatus).toBe('paused');
      expect(screen.queryByText(/This vault has no/)).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /Add First Environment/ })).toBeNull();
    } finally {
      await act(async () => onlineManager.setOnline(true));
    }
    expect(await screen.findByText('CHARLIE', { selector: 'div' })).toBeInTheDocument();
  });

  it('waits for a fresh list before giving up on the environment a link names', async () => {
    let finish!: (environments: never) => void;
    vi.mocked(environmentsApi.list).mockReturnValue(new Promise((resolve) => (finish = resolve)));
    show('/vaults/a?env=production&q=CHARLIE', (client) =>
      client.setQueryData(
        ['environments', 'list', 'a'],
        [{ id: 'a-development', name: 'development' }],
      ),
    );
    await act(async () => {});
    // Not the other environment's rows, which may hold the same key
    expect(screen.queryByText('ALPHA')).not.toBeInTheDocument();
    await act(async () =>
      finish([
        { id: 'a-development', name: 'development' },
        { id: 'a-production', name: 'production' },
      ] as never),
    );
    expect(await screen.findByText('CHARLIE', { selector: 'div' })).toBeInTheDocument();
  });

  it('says so when a link names an environment that is gone', async () => {
    show('/vaults/a?env=staging&q=ALPHA');
    expect(await screen.findByText('This vault has no staging environment')).toBeInTheDocument();
    expect(await screen.findByText('BRAVO')).toBeInTheDocument();
  });

  it('never offers a token for one environment in the dialog of another', async () => {
    let finish!: (token: never) => void;
    vi.spyOn(serviceTokensApi, 'list').mockResolvedValue([]);
    vi.spyOn(serviceTokensApi, 'create').mockReturnValue(
      new Promise((resolve) => (finish = resolve)),
    );
    show();
    await screen.findByText('ALPHA');
    fireEvent.click(screen.getByRole('button', { name: /Service Tokens/ }));
    fireEvent.change(screen.getByPlaceholderText('e.g., github-actions-deploy'), {
      target: { value: 'deploy' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Create Token' }));
    await waitFor(() => expect(serviceTokensApi.create).toHaveBeenCalled());
    fireEvent.click(screen.getByRole('button', { name: 'Close window' }));

    fireEvent.click(screen.getByRole('tab', { name: /^production/ }));
    await screen.findByText('CHARLIE');
    fireEvent.click(screen.getByRole('button', { name: /Service Tokens/ }));
    await act(async () => finish({ id: 't1', name: 'deploy', token: 'development-only' } as never)); // guard:allow (not a real secret)
    expect(screen.getByRole('dialog', { name: /production/ })).toBeInTheDocument();
    expect(screen.queryByText('development-only')).not.toBeInTheDocument();
  });

  describe('keys by environment', () => {
    const alpha = {
      secretId: 'ALPHA',
      keyName: 'ALPHA',
      vaultId: 'a',
      environmentId: 'a-development',
      environmentName: 'development',
      state: 'none',
    };
    const grid = () => screen.queryByRole('heading', { name: 'Keys by environment' });

    it('offers no gaps when the map was cut short inside this vault', async () => {
      vi.mocked(environmentsApi.list).mockResolvedValue([
        { id: 'a-development', name: 'development', secretCount: 2 },
        { id: 'a-production', name: 'production', secretCount: 1 },
      ] as never);
      const get = vi
        .spyOn(statsApi, 'healthMap')
        .mockResolvedValue({ total: 6000, secrets: [alpha] } as never);
      show();
      await screen.findByText('BRAVO');
      await waitFor(() => expect(get).toHaveBeenCalled());
      expect(grid()).not.toBeInTheDocument();
    });

    it('leaves out keys of an environment that is gone', async () => {
      vi.spyOn(statsApi, 'healthMap').mockResolvedValue({
        total: 2,
        secrets: [alpha, { ...alpha, secretId: 'x', keyName: 'GONE', environmentId: 'deleted' }],
      } as never);
      show();
      expect(await screen.findByRole('button', { name: /^ALPHA is not in/ })).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: /^GONE/ })).not.toBeInTheDocument();
    });

    it('asks for the map again after an environment is deleted', async () => {
      const get = vi
        .spyOn(statsApi, 'healthMap')
        .mockResolvedValue({ total: 1, secrets: [alpha] } as never);
      vi.spyOn(environmentsApi, 'delete').mockResolvedValue(undefined as never);
      show();
      await screen.findByText('ALPHA');
      const open = screen.getByRole('button', { name: /Delete Environment/ });
      await waitFor(() => expect(open).toBeEnabled());
      fireEvent.click(open);
      const dialog = screen.getByRole('dialog');
      fireEvent.change(dialog.querySelector('input')!, { target: { value: 'development' } });
      const before = get.mock.calls.length;
      fireEvent.click(within(dialog).getByRole('button', { name: 'Delete Environment' }));
      await waitFor(() => expect(get.mock.calls.length).toBeGreaterThan(before));
    });

    it('asks for the map again after a gap is filled', async () => {
      const get = vi
        .spyOn(statsApi, 'healthMap')
        .mockResolvedValue({ total: 1, secrets: [alpha] } as never);
      vi.spyOn(secretsApi, 'create').mockResolvedValue({} as never);
      show();
      fireEvent.click(await screen.findByRole('button', { name: /ALPHA is not in production/ }));
      fireEvent.change(screen.getByPlaceholderText('Enter secret value...'), {
        target: { value: 'example' },
      });
      const before = get.mock.calls.length;
      fireEvent.click(screen.getByRole('button', { name: 'Create Secret' }));
      await waitFor(() => expect(get.mock.calls.length).toBeGreaterThan(before));
      expect(secretsApi.create).toHaveBeenCalledWith('a-production', expect.anything());
    });
  });

  it('says so when the environment cannot be exported', async () => {
    vi.spyOn(secretsApi, 'exportEnvironment').mockRejectedValue(new Error('Too many exports'));
    show();
    await screen.findByText('ALPHA');
    fireEvent.click(screen.getByRole('button', { name: 'Export' }));
    expect(await screen.findByText('Could not export this environment')).toBeInTheDocument();
    expect(screen.getByText('Too many exports')).toBeInTheDocument();
  });

  it('moves between environments with the arrow keys', async () => {
    show();
    await screen.findByText('ALPHA');
    const tab = (name: RegExp) => screen.getByRole('tab', { name });
    fireEvent.keyDown(tab(/^development/), { key: 'ArrowRight' });
    expect(tab(/^production/)).toHaveAttribute('aria-selected', 'true');
    expect(tab(/^production/)).toHaveFocus();
    await screen.findByText('CHARLIE');
    fireEvent.keyDown(tab(/^production/), { key: 'ArrowRight' });
    expect(tab(/^development/)).toHaveAttribute('aria-selected', 'true');
  });
});
