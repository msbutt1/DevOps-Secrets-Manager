import { afterEach, describe, expect, it } from 'vitest';
import { clearTokens, setTokens } from './api-client';
import { queryClient } from './query-client';

describe('queryClient', () => {
  afterEach(() => queryClient.clear());

  it('keeps cached data while signed in and drops it on sign-out', () => {
    queryClient.setQueryData(['vaults'], [{ name: 'payments' }]);
    queryClient.setQueryData(['secrets', 'list', 'e1'], [{ keyName: 'API_KEY' }]);

    setTokens({ accessToken: 'access' } as Parameters<typeof setTokens>[0]);
    expect(queryClient.getQueryData(['vaults'])).toBeDefined();

    clearTokens();
    expect(queryClient.getQueryCache().getAll()).toEqual([]);
  });
});
