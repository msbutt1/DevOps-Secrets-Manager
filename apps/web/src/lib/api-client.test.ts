import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiRequestError, authApi, clearTokens, isAuthenticated, statsApi } from './api-client';

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });

describe('auth token handling', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    clearTokens();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('asks for the refresh token as a cookie when logging in', async () => {
    fetchMock.mockResolvedValueOnce(json(200, { access_token: 'access-1', expires_in: 900 }));

    await authApi.login({ email: 'a@example.test', password: 'pw' });

    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/api/auth/login');
    expect(JSON.parse(init.body)).toEqual({
      email: 'a@example.test',
      password: 'pw',
      use_cookie: true,
    });
    expect(init.credentials).toBe('include');
    expect(isAuthenticated()).toBe(true);
  });

  it('restores a session from the cookie without sending a token', async () => {
    fetchMock.mockResolvedValueOnce(json(200, { access_token: 'access-2', expires_in: 900 }));

    await expect(authApi.restoreSession()).resolves.toBe(true);

    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/api/auth/refresh');
    expect(init.body).toBe('{}');
    expect(init.credentials).toBe('include');
    expect(isAuthenticated()).toBe(true);

    // The restored access token is used for later requests
    fetchMock.mockResolvedValueOnce(json(200, { id: 'u1' }));
    await authApi.me();
    expect(fetchMock.mock.calls[1][1].headers.Authorization).toBe('Bearer access-2');
  });

  it('reports no session when there is no valid cookie', async () => {
    fetchMock.mockResolvedValue(json(401, { error: 'invalid_token', message: 'x' }));

    await expect(authApi.restoreSession()).resolves.toBe(false);
    expect(isAuthenticated()).toBe(false);
  });

  it.each([408, 429, 500, 503])(
    'cannot tell whether there is a session on a %i',
    async (status) => {
      fetchMock.mockResolvedValue(json(status, {}));
      await expect(authApi.restoreSession()).rejects.toMatchObject({ status });
    },
  );

  it('stays signed in when the server is restarting as the access token expires', async () => {
    fetchMock.mockResolvedValueOnce(json(200, { access_token: 'old', expires_in: 900 }));
    await authApi.login({ email: 'a@example.test', password: 'pw' });

    fetchMock.mockResolvedValueOnce(json(401, {})).mockResolvedValueOnce(json(503, {}));
    await expect(statsApi.get()).rejects.toThrow('busy or restarting');
    expect(isAuthenticated()).toBe(true);

    fetchMock.mockResolvedValueOnce(json(401, {})).mockRejectedValueOnce(new TypeError('offline'));
    await expect(statsApi.get()).rejects.toThrow('offline');
    expect(isAuthenticated()).toBe(true);

    // An answer without a reason is not the API's
    fetchMock.mockResolvedValueOnce(json(401, {})).mockResolvedValueOnce(json(404, {}));
    await expect(statsApi.get()).rejects.toThrow('busy or restarting');

    fetchMock.mockResolvedValue(json(401, { error: 'invalid_token', message: 'x' }));
    await expect(statsApi.get()).rejects.toThrow('Session expired');
    expect(isAuthenticated()).toBe(false);
  });

  it('refreshes once and retries when the access token has expired', async () => {
    fetchMock.mockResolvedValueOnce(json(200, { access_token: 'old', expires_in: 900 }));
    await authApi.login({ email: 'a@example.test', password: 'pw' });

    fetchMock
      .mockResolvedValueOnce(json(401, { error: 'token_expired', message: 'expired' }))
      .mockResolvedValueOnce(json(200, { access_token: 'new', expires_in: 900 }))
      .mockResolvedValueOnce(json(200, { id: 'u1' }));

    await expect(authApi.me()).resolves.toEqual({ id: 'u1' });
    expect(fetchMock.mock.calls[2][0]).toBe('/api/auth/refresh');
    expect(fetchMock.mock.calls[3][1].headers.Authorization).toBe('Bearer new');
  });

  it.each([
    [503, 'audit_unavailable'],
    [500, 'outcome_unknown'],
  ])('preserves %s from refresh without clearing the access token', async (status, error) => {
    fetchMock.mockResolvedValueOnce(json(200, { access_token: 'old', expires_in: 900 }));
    await authApi.login({ email: 'a@example.test', password: 'pw' });
    fetchMock
      .mockResolvedValueOnce(json(401, { error: 'token_expired', message: 'Expired' }))
      .mockResolvedValueOnce(json(status, { error, message: 'The server reason' }));
    await expect(statsApi.get()).rejects.toMatchObject({
      code: error,
      message: 'The server reason',
    });
    expect(isAuthenticated()).toBe(true);
  });

  it('signs out after a successful logout without refreshing', async () => {
    fetchMock.mockResolvedValueOnce(json(200, { access_token: 'old', expires_in: 900 }));
    await authApi.login({ email: 'a@example.test', password: 'pw' });
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
    await authApi.logout();
    expect(isAuthenticated()).toBe(false);
    expect(fetchMock.mock.calls.map(([url]) => url)).toEqual([
      '/api/auth/login',
      '/api/auth/logout',
    ]);
  });

  it('keeps the error code of failed requests', async () => {
    fetchMock.mockResolvedValueOnce(
      json(403, { error: 'email_not_verified', message: 'Please verify your email address' }),
    );

    const failure = await authApi
      .login({ email: 'a@example.test', password: 'pw' })
      .catch((e) => e);
    expect(failure).toBeInstanceOf(ApiRequestError);
    expect(failure).toMatchObject({
      code: 'email_not_verified',
      status: 403,
      message: 'Please verify your email address',
    });
  });

  it('does not try to refresh after a failed login', async () => {
    fetchMock.mockResolvedValueOnce(json(401, { error: 'invalid_credentials', message: 'Nope' }));

    await expect(authApi.login({ email: 'a@example.test', password: 'bad' })).rejects.toThrow(
      'Nope',
    );
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
});

describe('health map', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    clearTokens();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('resolves null when the API has no health map', async () => {
    fetchMock.mockResolvedValueOnce(json(404, { error: 'not_found', message: 'Not found' }));
    await expect(statsApi.healthMap('org1')).resolves.toBeNull();
    expect(fetchMock.mock.calls[0][0]).toContain('/api/health-map?');
  });

  it('rejects when the server fails', async () => {
    fetchMock.mockResolvedValue(json(500, { error: 'internal', message: 'Boom' }));
    await expect(statsApi.healthMap()).rejects.toMatchObject({ status: 500, message: 'Boom' });
  });
});
