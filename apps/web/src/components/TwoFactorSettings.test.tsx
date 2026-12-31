import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { ApiRequestError, authApi } from '@/lib/api-client';
import { TwoFactorSettings } from './TwoFactorSettings';

const refreshUser = vi.fn(() => Promise.resolve());
vi.mock('@/contexts/AuthContext', () => ({ useAuth: () => ({ refreshUser }) }));

const show = (enabled: boolean) =>
  render(
    <QueryClientProvider client={new QueryClient()}>
      <TwoFactorSettings enabled={enabled} />
    </QueryClientProvider>,
  );
const button = (name: string) => screen.getByRole('button', { name });
const submitButton = (name: string) =>
  screen.getAllByRole('button', { name }).find((b) => b.getAttribute('type') === 'submit')!;
const fill = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

describe('TwoFactorSettings', () => {
  afterEach(() => vi.restoreAllMocks());

  it('turns two-factor on and keeps the codes on screen until they are saved', async () => {
    const setup = vi.spyOn(authApi, 'mfaSetup').mockResolvedValue({
      secret: 'ABCDEFGHIJKLMNOP', // guard:allow (not a real secret)
      otpauthUri: 'otpauth://totp/Vault%20Console:a@b.test?secret=ABCDEFGHIJKLMNOP',
    });
    const enable = vi
      .spyOn(authApi, 'mfaEnable')
      .mockResolvedValue({ recoveryCodes: ['AAAA-BBBB-CCCC-DDDD', 'EEEE-FFFF-GGGG-HHHH'] });
    show(false);

    fireEvent.click(button('Turn On Two-Factor Login'));
    fill('Current Password:', 'pw');
    fireEvent.click(button('Continue'));
    expect(await screen.findByTitle('QR code for your authenticator app')).toBeInTheDocument();
    expect(screen.getByText('ABCD EFGH IJKL MNOP')).toBeInTheDocument();
    expect(setup).toHaveBeenCalledWith('pw');

    fill('Code from your app:', '123456');
    fireEvent.click(button('Turn On'));
    expect(await screen.findByText('AAAA-BBBB-CCCC-DDDD')).toBeInTheDocument();
    expect(enable).toHaveBeenCalledWith('123456');
    expect(refreshUser).toHaveBeenCalled();

    // Neither Done, the close button nor Escape dismisses unsaved codes
    expect(button('Done')).toBeDisabled();
    expect(button('Close window')).toBeDisabled();
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.getByRole('dialog')).toBeInTheDocument();

    fireEvent.click(screen.getByLabelText('I saved them somewhere safe'));
    fireEvent.click(button('Done'));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('turns two-factor off with the password and a code, showing a refusal', async () => {
    const disable = vi
      .spyOn(authApi, 'mfaDisable')
      .mockRejectedValueOnce(new ApiRequestError('That code is wrong', 'invalid_mfa_code', 400))
      .mockResolvedValueOnce(undefined);
    show(true);

    fireEvent.click(button('Turn Off'));
    fill('Current Password:', 'pw');
    fill('Code or recovery code:', '000000');
    fireEvent.click(submitButton('Turn Off'));
    expect(await screen.findByRole('alert')).toHaveTextContent('That code is wrong');

    fill('Code or recovery code:', 'AAAA-BBBB-CCCC-DDDD');
    fireEvent.click(submitButton('Turn Off'));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(disable).toHaveBeenLastCalledWith('pw', 'AAAA-BBBB-CCCC-DDDD');
  });
});
