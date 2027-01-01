import type {
  LoginRequest,
  RegisterRequest,
  RegisterResponse,
  VerifyEmailRequest,
  VerifyEmailResponse,
  ChangePasswordRequest,
  ChangePasswordResponse,
  AuthTokens,
  MfaSetup,
  RecoveryCodes,
  User,
  Vault,
  VaultCreateRequest,
  VaultUpdateRequest,
  Environment,
  EnvironmentCreateRequest,
  EnvironmentUpdateRequest,
  Secret,
  SecretCreateRequest,
  SecretUpdateRequest,
  SecretRevealResponse,
  VaultMember,
  Organization,
  OrganizationMember,
  UpdateOrganizationRequest,
  Invite,
  CreateInviteRequest,
  CreateInviteResponse,
  InviteLookup,
  ServiceToken,
  Session,
  SecretVersion,
  ImportResult,
  SearchResult,
  ExportedSecret,
  CreatedServiceToken,
  CreateServiceTokenRequest,
  AddMemberRequest,
  UpdateMemberRequest,
  AuditEvent,
  AuditFilters,
  AuditEventPage,
  DashboardStats,
  DashboardAlert,
  HealthStatus,
  HealthMap,
  VaultKeyRotation,
  ForbiddenApiError,
} from '@/types/api';
import { toCamelCase, toSnakeCase } from './case-transform';

const API_BASE_URL = import.meta.env.VITE_API_BASE_URL || '/api';

/** Carries one request to the API. The demo replaces it with an in-memory fake. */
export type Transport = (endpoint: string, init: RequestInit) => Promise<Response>;

let transport: Transport = (endpoint, init) => fetch(`${API_BASE_URL}${endpoint}`, init);

export const setTransport = (next: Transport) => {
  transport = next;
};

/** An error response from the API, keeping its machine-readable code (e.g. `email_not_verified`). */
export class ApiRequestError extends Error {
  constructor(
    message: string,
    readonly code: string,
    readonly status: number,
    readonly organization?: ForbiddenApiError['organization'],
  ) {
    super(message);
    this.name = 'ApiRequestError';
  }
}

export const isAuditOutcomeError = (error: unknown): error is ApiRequestError =>
  error instanceof ApiRequestError &&
  (error.code === 'audit_unavailable' || error.code === 'outcome_unknown');

type OrganizationIdentity = NonNullable<ForbiddenApiError['organization']>;
const organizationBlockedListeners = new Set<(organization: OrganizationIdentity) => void>();

export const onOrganizationBlocked = (listener: (organization: OrganizationIdentity) => void) => {
  organizationBlockedListeners.add(listener);
  return () => {
    organizationBlockedListeners.delete(listener);
  };
};

async function readApiError(response: Response): Promise<ApiRequestError> {
  const body: Partial<ForbiddenApiError> = (await response.json().catch(() => null)) ?? {};
  const organization = body.error === 'org_mfa_required' ? body.organization : undefined;
  return new ApiRequestError(
    body.message ?? 'An unexpected error occurred',
    body.error ?? 'unknown_error',
    response.status,
    organization,
  );
}

// The access token lives only in memory. The refresh token is an HttpOnly cookie set by the
// API, so scripts on the page (including injected ones) can never read it.
let accessToken: string | null = null;
let refreshPromise: Promise<AuthTokens> | null = null;
let sessionGeneration = 0;

// Event emitter for auth state changes
type AuthEventListener = (isAuthenticated: boolean) => void;
const authListeners: Set<AuthEventListener> = new Set();

export const onAuthChange = (listener: AuthEventListener) => {
  authListeners.add(listener);
  return () => authListeners.delete(listener);
};

const notifyAuthChange = (isAuthenticated: boolean) => {
  authListeners.forEach((listener) => listener(isAuthenticated));
};

// Set tokens (called after login/refresh)
export const setTokens = (tokens: AuthTokens) => {
  accessToken = tokens.accessToken;
  notifyAuthChange(true);
};

// Clear tokens (called on logout)
export const clearTokens = () => {
  sessionGeneration++;
  accessToken = null;
  refreshPromise = null;
  notifyAuthChange(false);
};

// Check if authenticated
export const isAuthenticated = () => !!accessToken;

// Base fetch with auth handling
async function apiFetch<T>(endpoint: string, options: RequestInit = {}, retry = true): Promise<T> {
  const headers: HeadersInit = {
    'Content-Type': 'application/json',
    ...options.headers,
  };

  if (accessToken) {
    (headers as Record<string, string>)['Authorization'] = `Bearer ${accessToken}`;
  }

  // Transform request body to snake_case
  const transformedOptions = { ...options };
  if (options.body && typeof options.body === 'string') {
    try {
      const parsed = JSON.parse(options.body);
      const snakeCaseBody = toSnakeCase(parsed);
      transformedOptions.body = JSON.stringify(snakeCaseBody);
    } catch {
      // If parsing fails, use original body
    }
  }

  const hadSession = !!accessToken;
  const generation = sessionGeneration;
  const response = await transport(endpoint, {
    ...transformedOptions,
    headers,
    credentials: 'include',
  });
  options.signal?.throwIfAborted();

  // Handle 401 on an authenticated request - the access token expired, so refresh and retry
  if (response.status === 401 && retry && hadSession && generation === sessionGeneration) {
    try {
      await refreshAccessToken();
      return apiFetch<T>(endpoint, options, false);
    } catch (error) {
      // Only an answer that says the session is over ends it; a busy or restarting server does not
      if (!(error instanceof SessionEndedError)) throw error;
      if (generation === sessionGeneration) clearTokens();
      throw error;
    }
  }

  if (!response.ok) {
    const error = await readApiError(response);
    const { organization } = error;
    if (
      organization &&
      hadSession &&
      generation === sessionGeneration &&
      !options.signal?.aborted
    ) {
      organizationBlockedListeners.forEach((listener) => listener(organization));
    }
    throw error;
  }

  // Handle empty responses
  const text = await response.text();
  if (!text) return {} as T;

  const jsonData = JSON.parse(text);
  // Transform response to camelCase
  return toCamelCase<T>(jsonData);
}

const postRefresh = () =>
  transport('/auth/refresh', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    credentials: 'include',
    body: '{}',
  });

/**
 * Whether the API itself says that the session is over. Any other refusal may come from something
 * in front of the API, and says nothing about the session.
 */
export const isSessionOver = (status: number, code?: string) =>
  status === 401 && ['invalid_token', 'token_expired', 'token_revoked'].includes(code ?? '');

/** The refresh cookie is missing, expired or revoked. */
export class SessionEndedError extends Error {
  constructor() {
    super('Session expired. Please login again.');
  }
}

// Exchanges the refresh cookie for a new access token (and a rotated cookie)
async function refreshAccessToken(): Promise<AuthTokens> {
  // Prevent multiple simultaneous refresh attempts
  if (refreshPromise) {
    return refreshPromise;
  }

  const generation = sessionGeneration;
  refreshPromise = (async () => {
    let response = await postRefresh();
    if (response.status === 401) {
      // Another tab may have rotated the cookie while this request was in flight; the
      // browser now holds the newer cookie, so one more attempt picks it up.
      await new Promise((resolve) => setTimeout(resolve, 200));
      response = await postRefresh();
    }
    if (!response.ok) {
      const error = await readApiError(response);
      if (isSessionOver(response.status, error.code)) {
        throw new SessionEndedError();
      }
      if (isAuditOutcomeError(error)) throw error;
      throw new ApiRequestError(
        'The server is busy or restarting. Try again in a moment.',
        'unavailable',
        response.status,
      );
    }
    const tokens = toCamelCase<AuthTokens>(await response.json());
    if (generation !== sessionGeneration) throw new SessionEndedError();
    setTokens(tokens);
    return tokens;
  })().finally(() => {
    if (generation === sessionGeneration) refreshPromise = null;
  });

  return refreshPromise;
}

// ============ AUTH API ============
export const authApi = {
  login: async (credentials: LoginRequest): Promise<AuthTokens> => {
    const tokens = await apiFetch<AuthTokens>('/auth/login', {
      method: 'POST',
      body: JSON.stringify({ ...credentials, useCookie: true }),
    });
    setTokens(tokens);
    return tokens;
  },

  register: async (data: RegisterRequest): Promise<RegisterResponse> => {
    return apiFetch<RegisterResponse>('/auth/register', {
      method: 'POST',
      body: JSON.stringify(data),
    });
  },

  forgotPassword: (email: string): Promise<{ message: string }> =>
    apiFetch<{ message: string }>('/auth/forgot-password', {
      method: 'POST',
      body: JSON.stringify({ email }),
    }),

  resetPassword: (data: { token: string; newPassword: string }): Promise<{ message: string }> =>
    apiFetch<{ message: string }>('/auth/reset-password', {
      method: 'POST',
      body: JSON.stringify(data),
    }),

  resendVerification: (email: string): Promise<{ message: string }> =>
    apiFetch<{ message: string }>('/auth/resend-verification', {
      method: 'POST',
      body: JSON.stringify({ email }),
    }),

  verifyEmail: async (data: VerifyEmailRequest): Promise<VerifyEmailResponse> => {
    return apiFetch<VerifyEmailResponse>('/auth/verify-email', {
      method: 'POST',
      body: JSON.stringify(data),
    });
  },

  changePassword: async (data: ChangePasswordRequest): Promise<ChangePasswordResponse> => {
    return apiFetch<ChangePasswordResponse>('/auth/change-password', {
      method: 'POST',
      body: JSON.stringify(data),
    });
  },

  logout: async (): Promise<void> => {
    try {
      // Logout uses the refresh cookie directly. A refused logout should never rotate it.
      await apiFetch('/auth/logout', { method: 'POST', body: '{}' }, false);
    } catch (error) {
      if (!(error instanceof ApiRequestError && isSessionOver(error.status, error.code))) {
        throw error;
      }
    }
    clearTokens();
  },

  // Reading can safely be given up and tried again
  me: (): Promise<User> => apiFetch<User>('/auth/me', { signal: AbortSignal.timeout(15_000) }),

  mfaSetup: (password: string): Promise<MfaSetup> =>
    apiFetch<MfaSetup>('/auth/mfa/setup', { method: 'POST', body: JSON.stringify({ password }) }),

  mfaEnable: (code: string): Promise<RecoveryCodes> =>
    apiFetch<RecoveryCodes>('/auth/mfa/enable', { method: 'POST', body: JSON.stringify({ code }) }),

  mfaDisable: (password: string, code: string): Promise<void> =>
    apiFetch<void>('/auth/mfa/disable', {
      method: 'POST',
      body: JSON.stringify({ password, code }),
    }),

  mfaReplaceRecoveryCodes: (password: string, code: string): Promise<RecoveryCodes> =>
    apiFetch<RecoveryCodes>('/auth/mfa/recovery-codes', {
      method: 'POST',
      body: JSON.stringify({ password, code }),
    }),

  refresh: refreshAccessToken,

  /**
   * Restores the session after a page load from the refresh cookie; false when there is none.
   * Throws when the server could not say, which is worth another try.
   */
  restoreSession: async (): Promise<boolean> => {
    try {
      await refreshAccessToken();
      return true;
    } catch (error) {
      if (error instanceof SessionEndedError) return false;
      throw error;
    }
  },
};

// ============ ORGANIZATIONS API ============
export const orgsApi = {
  list: (signal?: AbortSignal): Promise<Organization[]> =>
    apiFetch<Organization[]>('/orgs', { signal }),

  get: (id: string): Promise<Organization> => apiFetch<Organization>(`/orgs/${id}`),

  update: (id: string, data: UpdateOrganizationRequest): Promise<Organization> =>
    apiFetch<Organization>(`/orgs/${id}`, { method: 'PATCH', body: JSON.stringify(data) }),

  listMembers: (id: string): Promise<OrganizationMember[]> =>
    apiFetch<OrganizationMember[]>(`/orgs/${id}/members`),

  updateMember: (
    id: string,
    userId: string,
    data: UpdateMemberRequest,
  ): Promise<OrganizationMember> =>
    apiFetch<OrganizationMember>(`/orgs/${id}/members/${userId}`, {
      method: 'PUT',
      body: JSON.stringify(data),
    }),

  removeMember: (id: string, userId: string): Promise<void> =>
    apiFetch<void>(`/orgs/${id}/members/${userId}`, { method: 'DELETE' }),

  listInvites: (id: string): Promise<Invite[]> => apiFetch<Invite[]>(`/orgs/${id}/invites`),

  createInvite: (id: string, data: CreateInviteRequest): Promise<CreateInviteResponse> =>
    apiFetch<CreateInviteResponse>(`/orgs/${id}/invites`, {
      method: 'POST',
      body: JSON.stringify(data),
    }),

  revokeInvite: (id: string, inviteId: string): Promise<void> =>
    apiFetch<void>(`/orgs/${id}/invites/${inviteId}`, { method: 'DELETE' }),
};

// ============ INVITES API ============
export const invitesApi = {
  // Tokens are sent in the body so they stay out of URLs and access logs
  lookup: (token: string): Promise<InviteLookup> =>
    apiFetch<InviteLookup>('/invites/lookup', { method: 'POST', body: JSON.stringify({ token }) }),

  accept: (token: string): Promise<Organization> =>
    apiFetch<Organization>('/invites/accept', { method: 'POST', body: JSON.stringify({ token }) }),
};

// ============ VAULTS API ============
export const vaultsApi = {
  list: (organizationId?: string): Promise<Vault[]> => {
    return apiFetch<Vault[]>(`/vaults${orgQuery(organizationId)}`);
  },

  get: (id: string, signal?: AbortSignal): Promise<Vault> =>
    apiFetch<Vault>(`/vaults/${id}`, { signal }),

  create: (data: VaultCreateRequest): Promise<Vault> =>
    apiFetch<Vault>('/vaults', {
      method: 'POST',
      body: JSON.stringify(data),
    }),

  update: (id: string, data: VaultUpdateRequest): Promise<Vault> =>
    apiFetch<Vault>(`/vaults/${id}`, {
      method: 'PUT',
      body: JSON.stringify(data),
    }),

  delete: (id: string): Promise<void> => apiFetch<void>(`/vaults/${id}`, { method: 'DELETE' }),

  rotateKey: (id: string): Promise<VaultKeyRotation> =>
    apiFetch<VaultKeyRotation>(`/vaults/${id}/rotate-key`, { method: 'POST' }),
};

// ============ ENVIRONMENTS API ============
export const environmentsApi = {
  list: (vaultId: string): Promise<Environment[]> =>
    apiFetch<Environment[]>(`/vaults/${vaultId}/envs`),

  get: (envId: string): Promise<Environment> => apiFetch<Environment>(`/envs/${envId}`),

  create: (vaultId: string, data: EnvironmentCreateRequest): Promise<Environment> =>
    apiFetch<Environment>(`/vaults/${vaultId}/envs`, {
      method: 'POST',
      body: JSON.stringify(data),
    }),

  update: (envId: string, data: EnvironmentUpdateRequest): Promise<Environment> =>
    apiFetch<Environment>(`/envs/${envId}`, {
      method: 'PUT',
      body: JSON.stringify(data),
    }),

  delete: (envId: string): Promise<void> => apiFetch<void>(`/envs/${envId}`, { method: 'DELETE' }),
};

// ============ SECRETS API ============
export const secretsApi = {
  list: (envId: string): Promise<Secret[]> => apiFetch<Secret[]>(`/envs/${envId}/secrets`),

  create: (envId: string, data: SecretCreateRequest): Promise<Secret> =>
    apiFetch<Secret>(`/envs/${envId}/secrets`, {
      method: 'POST',
      body: JSON.stringify(data),
    }),

  update: (secretId: string, data: SecretUpdateRequest): Promise<Secret> =>
    apiFetch<Secret>(`/secrets/${secretId}`, {
      method: 'PUT',
      body: JSON.stringify(data),
    }),

  delete: (secretId: string): Promise<void> =>
    apiFetch<void>(`/secrets/${secretId}`, { method: 'DELETE' }),

  reveal: (secretId: string): Promise<SecretRevealResponse> =>
    apiFetch<SecretRevealResponse>(`/secrets/${secretId}/reveal`, {
      method: 'POST',
    }),

  exportEnvironment: (envId: string): Promise<{ secrets: ExportedSecret[] }> =>
    apiFetch<{ secrets: ExportedSecret[] }>(`/envs/${envId}/export`, { method: 'POST' }),

  importEnvironment: (
    envId: string,
    data: { secrets: { key: string; value: string }[]; overwrite: boolean; dryRun: boolean },
  ): Promise<ImportResult> =>
    apiFetch<ImportResult>(`/envs/${envId}/import`, {
      method: 'POST',
      body: JSON.stringify(data),
    }),

  copyFrom: (
    envId: string,
    data: { sourceEnvironmentId: string; keys: string[]; overwrite: boolean; dryRun: boolean },
  ): Promise<ImportResult> =>
    apiFetch<ImportResult>(`/envs/${envId}/copy-from`, {
      method: 'POST',
      body: JSON.stringify(data),
    }),

  versions: (secretId: string): Promise<SecretVersion[]> =>
    apiFetch<SecretVersion[]>(`/secrets/${secretId}/versions`),

  revealVersion: (secretId: string, version: number): Promise<SecretRevealResponse> =>
    apiFetch<SecretRevealResponse>(`/secrets/${secretId}/versions/${version}/reveal`, {
      method: 'POST',
    }),

  restoreVersion: (secretId: string, version: number): Promise<Secret> =>
    apiFetch<Secret>(`/secrets/${secretId}/versions/${version}/restore`, { method: 'POST' }),
};

// ============ SERVICE TOKENS API ============
export const serviceTokensApi = {
  list: (envId: string): Promise<ServiceToken[]> =>
    apiFetch<ServiceToken[]>(`/envs/${envId}/tokens`),

  create: (envId: string, data: CreateServiceTokenRequest): Promise<CreatedServiceToken> =>
    apiFetch<CreatedServiceToken>(`/envs/${envId}/tokens`, {
      method: 'POST',
      body: JSON.stringify(data),
    }),

  revoke: (tokenId: string): Promise<void> =>
    apiFetch<void>(`/tokens/${tokenId}`, { method: 'DELETE' }),
};

// ============ SEARCH API ============
export const searchApi = {
  secrets: (query: string, organizationId?: string): Promise<SearchResult[]> =>
    apiFetch<SearchResult[]>(
      `/search?q=${encodeURIComponent(query)}${organizationId ? `&organizationId=${organizationId}` : ''}`,
    ),
};

// ============ SESSIONS API ============
export const sessionsApi = {
  list: (): Promise<Session[]> => apiFetch<Session[]>('/auth/sessions'),

  revoke: (sessionId: string): Promise<void> =>
    apiFetch<void>(`/auth/sessions/${sessionId}`, { method: 'DELETE' }),

  revokeOthers: (): Promise<{ sessionsRevoked: number }> =>
    apiFetch<{ sessionsRevoked: number }>('/auth/sessions/revoke-others', { method: 'POST' }),
};

// ============ ACCESS API ============
export const accessApi = {
  listMembers: (vaultId: string): Promise<VaultMember[]> =>
    apiFetch<VaultMember[]>(`/vaults/${vaultId}/members`),

  addMember: (vaultId: string, data: AddMemberRequest): Promise<VaultMember> =>
    apiFetch<VaultMember>(`/vaults/${vaultId}/members`, {
      method: 'POST',
      body: JSON.stringify(data),
    }),

  updateMember: (
    vaultId: string,
    userId: string,
    data: UpdateMemberRequest,
  ): Promise<VaultMember> =>
    apiFetch<VaultMember>(`/vaults/${vaultId}/members/${userId}`, {
      method: 'PUT',
      body: JSON.stringify(data),
    }),

  removeMember: (vaultId: string, userId: string): Promise<void> =>
    apiFetch<void>(`/vaults/${vaultId}/members/${userId}`, {
      method: 'DELETE',
    }),
};

// ============ AUDIT API ============
export const auditApi = {
  list: (filters: AuditFilters = {}): Promise<AuditEventPage> => {
    const params = new URLSearchParams();
    Object.entries(filters).forEach(([key, value]) => {
      if (Array.isArray(value)) {
        value.forEach((item) => params.append(key, String(item)));
      } else if (value !== undefined && value !== '') {
        params.append(key, String(value));
      }
    });
    return apiFetch<AuditEventPage>(`/audit?${params.toString()}`);
  },
};

const orgQuery = (organizationId?: string) =>
  organizationId ? `?organizationId=${encodeURIComponent(organizationId)}` : '';

// ============ DASHBOARD API ============
export const statsApi = {
  get: (organizationId?: string): Promise<DashboardStats> =>
    apiFetch<DashboardStats>(`/stats${orgQuery(organizationId)}`),
  alerts: (organizationId?: string): Promise<DashboardAlert[]> =>
    apiFetch<DashboardAlert[]>(`/alerts${orgQuery(organizationId)}`),
  /** Null when the API is older than the web app and has no health map yet. */
  healthMap: async (organizationId?: string): Promise<HealthMap | null> => {
    try {
      return await apiFetch<HealthMap>(`/health-map${orgQuery(organizationId)}`);
    } catch (error) {
      if (error instanceof ApiRequestError && error.status === 404) return null;
      throw error;
    }
  },
};

// ============ HEALTH API ============
export const healthApi = {
  check: (): Promise<HealthStatus> => apiFetch<HealthStatus>('/health'),
};
