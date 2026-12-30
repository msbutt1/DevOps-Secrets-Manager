import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { ApiRequestError, vaultsApi } from '@/lib/api-client';
import type { Vault } from '@/types/api';
import { RotateKeyDialog } from './RotateKeyDialog';

type Rotation = Awaited<ReturnType<typeof vaultsApi.rotateKey>>;

const vault = { id: 'v1', name: 'Payments Prod' } as Vault;
const result = (secretsReencrypted: number) => ({ secretsReencrypted }) as Rotation;

function show() {
  const onClose = vi.fn();
  const client = new QueryClient();
  render(
    <QueryClientProvider client={client}>
      <RotateKeyDialog vault={vault} secretCount={3} isOpen onClose={onClose} />
    </QueryClientProvider>,
  );
  return onClose;
}

/** A request the test answers when it wants to. */
function deferred() {
  let resolve!: (value: Rotation) => void;
  let reject!: (error: Error) => void;
  const promise = new Promise<Rotation>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const input = () => screen.getByRole('textbox');
const rotateButton = () => screen.getByRole('button', { name: /Rotate Key|Rotating/ });
const type = (value: string) => fireEvent.change(input(), { target: { value } });

describe('RotateKeyDialog', () => {
  afterEach(() => vi.restoreAllMocks());

  it('enables the button only for the exact vault name', () => {
    const rotate = vi.spyOn(vaultsApi, 'rotateKey');
    show();
    for (const wrong of ['', 'Payments Pro', 'payments prod', 'Payments Prod ', 'Payments Prodd']) {
      type(wrong);
      expect(rotateButton()).toBeDisabled();
      fireEvent.click(rotateButton());
    }
    type('Payments Prod');
    expect(rotateButton()).toBeEnabled();
    expect(rotate).not.toHaveBeenCalled();
  });

  it('sends one request and cannot be dismissed while it is pending', async () => {
    const request = deferred();
    const rotate = vi.spyOn(vaultsApi, 'rotateKey').mockReturnValue(request.promise);
    const onClose = show();
    type('Payments Prod');
    fireEvent.click(rotateButton());
    await waitFor(() => expect(rotateButton()).toBeDisabled());
    fireEvent.click(rotateButton());

    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    fireEvent.click(screen.getByRole('dialog').previousElementSibling!);
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeDisabled();
    expect(input()).toBeDisabled();
    expect(onClose).not.toHaveBeenCalled();
    expect(rotate).toHaveBeenCalledTimes(1);
    expect(rotate).toHaveBeenCalledWith('v1');

    await act(async () => request.resolve(result(3)));
    expect(await screen.findByText(/3\s+values\s+re-encrypted/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Rotate Key/ })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it.each([
    [0, /0\s+values\s+re-encrypted/],
    [1, /1\s+value\s+re-encrypted/],
  ])('reports %i re-encrypted', async (count, text) => {
    vi.spyOn(vaultsApi, 'rotateKey').mockResolvedValue(result(count));
    show();
    type('Payments Prod');
    fireEvent.click(rotateButton());
    expect(await screen.findByText(text)).toBeInTheDocument();
  });

  it('shows a refusal, says the key was not changed and allows a retry', async () => {
    const rotate = vi
      .spyOn(vaultsApi, 'rotateKey')
      .mockRejectedValueOnce(new ApiRequestError('Too many requests', 'rate_limited', 429))
      .mockResolvedValueOnce(result(2));
    show();
    type('Payments Prod');
    fireEvent.click(rotateButton());
    expect(await screen.findByRole('alert')).toHaveTextContent('Too many requests');
    expect(screen.getByRole('status')).toHaveTextContent('The key was not changed.');
    expect(rotateButton()).toBeEnabled();

    fireEvent.click(rotateButton());
    expect(await screen.findByText(/2\s+values\s+re-encrypted/)).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(rotate).toHaveBeenCalledTimes(2);
  });

  const fail = async (error: Error) => {
    vi.spyOn(vaultsApi, 'rotateKey').mockRejectedValue(error);
    show();
    type('Payments Prod');
    fireEvent.click(rotateButton());
    await screen.findByRole('alert');
  };

  it.each([400, 403, 409, 499])('knows nothing changed after a %i', async (status) => {
    await fail(new ApiRequestError('Refused', 'refused', status));
    expect(screen.getByRole('status')).toHaveTextContent('The key was not changed.');
  });

  it.each([
    ['a 500', new ApiRequestError('Boom', 'internal', 500)],
    ['a 503', new ApiRequestError('Busy', 'busy', 503)],
    ['a network error', new TypeError('Failed to fetch')],
  ])('does not claim the key is unchanged after %s', async (_, error) => {
    await fail(error);
    expect(screen.getByRole('status')).toHaveTextContent('The result is unknown.');
    expect(screen.getByRole('alert')).toHaveTextContent('audit log');
    expect(screen.queryByText(/The key was not changed/)).not.toBeInTheDocument();
    expect(rotateButton()).toBeEnabled();
  });
});
