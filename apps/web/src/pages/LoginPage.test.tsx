import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { AuthProvider } from '@/contexts/AuthContext';
import { ApiRequestError, authApi } from '@/lib/api-client';
import { LoginPage } from './LoginPage';

const fill = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
const press = (name: string) => fireEvent.click(screen.getByRole('button', { name }));
const refusal = (code: string, message: string) => new ApiRequestError(message, code, 401);

describe('LoginPage with two-factor login', () => {
  beforeEach(() => {
    vi.spyOn(authApi, 'restoreSession').mockResolvedValue(false);
    vi.spyOn(authApi, 'me').mockResolvedValue({} as Awaited<ReturnType<typeof authApi.me>>);
  });
  afterEach(() => vi.restoreAllMocks());

  it('asks for a code, sends it with the password and allows a recovery code', async () => {
    const login = vi
      .spyOn(authApi, 'login')
      .mockRejectedValueOnce(refusal('mfa_required', 'This account uses two-factor login.'))
      .mockRejectedValueOnce(refusal('invalid_mfa_code', 'That code is wrong'))
      .mockResolvedValueOnce({ accessToken: 'a', expiresIn: 900 });
    render(
      <MemoryRouter>
        <AuthProvider>
          <LoginPage />
        </AuthProvider>
      </MemoryRouter>,
    );

    fill('Email:', 'a@example.test');
    fill('Password:', 'pw');
    press('Login');
    await screen.findByLabelText('Code from your authenticator app:');
    expect(screen.queryByText('Could not log in')).not.toBeInTheDocument();
    expect(login).toHaveBeenLastCalledWith({ email: 'a@example.test', password: 'pw' });

    fill('Code from your authenticator app:', '000000');
    press('Login');
    expect(await screen.findByText('That code is wrong')).toBeInTheDocument();

    press('Use a recovery code');
    fill('Recovery code:', 'AAAA-BBBB-CCCC-DDDD');
    press('Login');
    await waitFor(() => expect(login).toHaveBeenCalledTimes(3));
    expect(login).toHaveBeenLastCalledWith({
      email: 'a@example.test',
      password: 'pw',
      code: 'AAAA-BBBB-CCCC-DDDD',
    });
  });
});
