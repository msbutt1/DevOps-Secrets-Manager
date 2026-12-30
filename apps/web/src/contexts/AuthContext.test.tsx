import { act, render, screen } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { ProtectedRoute } from '@/components/ProtectedRoute';
import { clearTokens } from '@/lib/api-client';
import { AuthProvider } from './AuthContext';

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });

describe('restoring the session on page load', () => {
  const fetchMock = vi.fn();
  const settle = (ms = 0) => act(() => vi.advanceTimersByTimeAsync(ms));

  const show = async () => {
    render(
      <MemoryRouter>
        <AuthProvider>
          <Routes>
            <Route path="/" element={<ProtectedRoute>the dashboard</ProtectedRoute>} />
            <Route path="/login" element="the login page" />
          </Routes>
        </AuthProvider>
      </MemoryRouter>,
    );
    await settle(300);
  };

  beforeEach(() => {
    vi.useFakeTimers();
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    clearTokens();
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('asks for a login when there is no session', async () => {
    fetchMock.mockImplementation(async () => json(401, { error: 'invalid_token', message: 'x' }));
    await show();
    expect(screen.getByText('the login page')).toBeInTheDocument();
  });

  it.each([
    ['is rate limiting', async () => json(429, {})],
    ['is not reached by the proxy', async () => json(404, {})],
    [
      'is behind a proxy with a login',
      async () => json(401, { error: 'unauthorized', message: 'x' }),
    ],
    ['is under maintenance', async () => json(403, { error: 'maintenance', message: 'x' })],
    ['is restarting', async () => json(503, {})],
    ['cannot be reached', () => Promise.reject(new TypeError('Failed to fetch'))],
  ])('waits instead of asking for a login when the server %s', async (_, answer) => {
    fetchMock.mockImplementation(answer);
    await show();
    expect(screen.getByRole('status')).toHaveTextContent('The server is not answering');
    expect(screen.queryByText('the login page')).not.toBeInTheDocument();

    // Still waiting after another failure, then in as soon as it answers
    await settle(2_000);
    expect(screen.getByRole('status')).toBeInTheDocument();
    fetchMock.mockImplementation(async (url: string) =>
      url.endsWith('/auth/refresh')
        ? json(200, { access_token: 'a', expires_in: 900 })
        : json(200, { id: 'u1', organizations: [] }),
    );
    await settle(5_000);
    expect(screen.getByText('the dashboard')).toBeInTheDocument();
  });

  it('asks for a login when the account no longer exists', async () => {
    fetchMock.mockImplementation(async (url: string) =>
      url.endsWith('/auth/refresh')
        ? json(200, { access_token: 'a', expires_in: 900 })
        : json(404, { error: 'user_not_found', message: 'User not found' }),
    );
    await show();
    expect(screen.getByText('the login page')).toBeInTheDocument();
  });

  it('says so when the server takes long, and still uses its answer', async () => {
    let answer = (_: Response) => {};
    fetchMock.mockImplementation((url: string) =>
      url.endsWith('/auth/refresh')
        ? new Promise<Response>((resolve) => (answer = resolve))
        : Promise.resolve(json(200, { id: 'u1', organizations: [] })),
    );
    await show();
    expect(screen.queryByText('The server is not answering')).not.toBeInTheDocument();
    await settle(8_000);
    expect(screen.getByText('The server is not answering')).toBeInTheDocument();
    answer(json(200, { access_token: 'a', expires_in: 900 }));
    await settle();
    expect(screen.getByText('the dashboard')).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it('keeps the session when only loading the profile fails', async () => {
    let profile = 500;
    fetchMock.mockImplementation(async (url: string) =>
      url.endsWith('/auth/refresh')
        ? json(200, { access_token: 'a', expires_in: 900 })
        : json(profile, { id: 'u1', organizations: [] }),
    );
    await show();
    expect(screen.getByRole('status')).toBeInTheDocument();
    profile = 200;
    await settle(2_000);
    expect(screen.getByText('the dashboard')).toBeInTheDocument();
  });
});
