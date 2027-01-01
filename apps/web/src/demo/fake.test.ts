import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import * as client from '@/lib/api-client';
import { createDemoTransport } from './fake';

const {
  accessApi,
  auditApi,
  authApi,
  environmentsApi,
  healthApi,
  invitesApi,
  orgsApi,
  searchApi,
  secretsApi,
  serviceTokensApi,
  sessionsApi,
  statsApi,
  vaultsApi,
} = client;

const fetchMock = vi.fn();
const leave = vi.fn();

beforeAll(() => {
  vi.stubGlobal('fetch', fetchMock);
  client.setTransport(createDemoTransport({ leave }));
});

afterAll(() => {
  // The whole run, including failed and unknown requests, stayed in memory
  expect(fetchMock).not.toHaveBeenCalled();
  vi.unstubAllGlobals();
});

/** The api-client functions this file has called, as "group.function". */
const called = new Set<string>();
const spies = Object.entries(client).flatMap(([group, api]) =>
  group.endsWith('Api')
    ? Object.keys(api as object).map((name) => {
        const target = api as unknown as Record<string, (...args: unknown[]) => unknown>;
        const original = target[name];
        target[name] = (...args) => {
          called.add(`${group}.${name}`);
          return original(...args);
        };
        return `${group}.${name}`;
      })
    : [],
);

const fails = (promise: Promise<unknown>, code: string, status: number) =>
  expect(promise).rejects.toMatchObject({ code, status });

const byName = <T extends { name: string }>(items: T[], name: string) =>
  items.find((i) => i.name === name)!;

/** The newest audit action. */
const lastAction = async () => (await auditApi.list({ limit: 1 })).data[0].action;

const payments = async () => {
  const vault = byName(await vaultsApi.list(), 'payments-api');
  const envs = await environmentsApi.list(vault.id);
  return {
    vault,
    development: byName(envs, 'development'),
    production: byName(envs, 'production'),
  };
};

describe('the demo API', () => {
  it('is signed in without a login', async () => {
    await expect(authApi.restoreSession()).resolves.toBe(true);
    await authApi.refresh();
    await authApi.login({ email: 'anyone@example.test', password: 'anything' });
    const me = await authApi.me();
    expect(me.organizations).toEqual([expect.objectContaining({ role: 'owner' })]);
    expect((await healthApi.check()).status).toBe('ok');
  });

  it('says that account actions and email are switched off', async () => {
    const data = { email: 'a@example.test', password: 'x', name: 'A' };
    await fails(authApi.register(data), 'demo_mode', 400);
    await fails(authApi.verifyEmail({ token: 't' }), 'demo_mode', 400);
    await fails(authApi.resetPassword({ token: 't', newPassword: 'x' }), 'demo_mode', 400);
    await fails(
      authApi.changePassword({ currentPassword: 'a', newPassword: 'b' }),
      'demo_mode',
      400,
    );
    expect((await authApi.forgotPassword('a@example.test')).message).toMatch(/demo/);
    expect((await authApi.resendVerification('a@example.test')).message).toMatch(/demo/);
    await fails(invitesApi.lookup('t'), 'invalid_invite', 404);
    await fails(invitesApi.accept('t'), 'invalid_invite', 404);
  });

  it('creates, edits, reveals, restores and deletes a secret, and audits each step', async () => {
    const { vault, production } = await payments();
    const before = (await vaultsApi.get(vault.id)).secretCount;
    const created = await secretsApi.create(production.id, {
      keyName: 'NEW_KEY',
      value: 'demo-one',
      metadata: { team_name: 'core' },
    });
    expect(created).toMatchObject({ version: 1, metadata: { team_name: 'core' } });
    expect((await vaultsApi.get(vault.id)).secretCount).toBe(before + 1);
    expect(await lastAction()).toBe('secret.created');
    await fails(
      secretsApi.create(production.id, { keyName: 'NEW_KEY', value: 'x' }),
      'duplicate',
      409,
    );
    await fails(
      secretsApi.create(production.id, { keyName: '1BAD', value: 'x' }),
      'validation_failed',
      400,
    );

    const edited = await secretsApi.update(created.id, {
      value: 'demo-two',
      rotationIntervalDays: 30,
    });
    expect(edited.version).toBe(2);
    expect(edited.rotationPolicy?.intervalDays).toBe(30);
    expect(await lastAction()).toBe('secret.updated');

    expect((await secretsApi.reveal(created.id)).value).toBe('demo-two');
    expect(await lastAction()).toBe('secret.revealed');
    expect((await secretsApi.revealVersion(created.id, 1)).value).toBe('demo-one');
    await fails(secretsApi.restoreVersion(created.id, 2), 'version_is_current', 409);
    expect((await secretsApi.restoreVersion(created.id, 1)).version).toBe(3);
    expect(await lastAction()).toBe('secret.restored');
    expect((await secretsApi.versions(created.id))[0]).toMatchObject({
      version: 3,
      restoredFrom: 1,
      current: true,
    });

    expect((await searchApi.secrets('new_k'))[0].secretId).toBe(created.id);
    await secretsApi.delete(created.id);
    expect(await lastAction()).toBe('secret.deleted');
    expect((await secretsApi.list(production.id)).map((s) => s.id)).not.toContain(created.id);
    await fails(secretsApi.reveal(created.id), 'not_found', 404);
  });

  it('imports, copies and exports between environments', async () => {
    const { development, production } = await payments();
    const pairs = [
      { key: 'IMPORTED', value: 'demo-imported' },
      { key: 'DATABASE_URL', value: 'demo-changed' },
    ];
    const dry = await secretsApi.importEnvironment(development.id, {
      secrets: pairs,
      overwrite: false,
      dryRun: true,
    });
    expect(dry).toMatchObject({ created: ['IMPORTED'], skipped: ['DATABASE_URL'], dryRun: true });
    expect((await secretsApi.list(development.id)).map((s) => s.keyName)).not.toContain('IMPORTED');
    const done = await secretsApi.importEnvironment(development.id, {
      secrets: pairs,
      overwrite: true,
      dryRun: false,
    });
    expect(done.updated).toEqual(['DATABASE_URL']);
    expect(await lastAction()).toBe('env.imported');

    const copied = await secretsApi.copyFrom(development.id, {
      sourceEnvironmentId: production.id,
      keys: ['SENTRY_DSN'],
      overwrite: false,
      dryRun: false,
    });
    expect(copied.created).toEqual(['SENTRY_DSN']);
    const exported = await secretsApi.exportEnvironment(development.id);
    expect(exported.secrets.map((s) => s.key)).toContain('SENTRY_DSN');
    expect(await lastAction()).toBe('env.exported');
  });

  it('manages vaults and environments', async () => {
    const vault = await vaultsApi.create({ name: 'scratch' });
    await fails(vaultsApi.create({ name: 'scratch' }), 'duplicate', 409);
    await fails(environmentsApi.create(vault.id, { name: 'Bad Name' }), 'invalid_name', 400);
    const env = await environmentsApi.create(vault.id, { name: 'qa' });
    await fails(environmentsApi.create(vault.id, { name: 'qa' }), 'duplicate', 409);
    expect((await environmentsApi.update(env.id, { name: 'test' })).name).toBe('test');
    expect((await environmentsApi.get(env.id)).name).toBe('test');
    expect((await vaultsApi.update(vault.id, { name: 'scratch-2' })).name).toBe('scratch-2');
    expect((await vaultsApi.rotateKey(vault.id)).vaultId).toBe(vault.id);
    expect(await lastAction()).toBe('vault.key_rotated');
    await environmentsApi.delete(env.id);
    await fails(environmentsApi.get(env.id), 'not_found', 404);
    await vaultsApi.delete(vault.id);
    await fails(vaultsApi.get(vault.id), 'not_found', 404);
    expect(await lastAction()).toBe('vault.deleted');
    expect((await auditApi.list({ vaultId: vault.id })).total).toBe(7);
  });

  it('manages vault members and the organization', async () => {
    const { vault } = await payments();
    const [org] = await orgsApi.list();
    expect((await orgsApi.update(org.id, { name: 'Renamed' })).name).toBe('Renamed');
    expect((await orgsApi.get(org.id)).name).toBe('Renamed');
    const people = await orgsApi.listMembers(org.id);
    const me = people.find((p) => p.role === 'owner')!;
    const marcus = people.find((p) => p.name === 'Marcus Chen')!;

    await accessApi.removeMember(vault.id, marcus.userId);
    const added = await accessApi.addMember(vault.id, { email: marcus.email, role: 'viewer' });
    expect(added.permissions.canReveal).toBe(false);
    await fails(
      accessApi.addMember(vault.id, { email: marcus.email, role: 'viewer' }),
      'conflict',
      409,
    );
    const changed = await accessApi.updateMember(vault.id, marcus.userId, { role: 'oncall' });
    expect(changed.permissions.canReveal).toBe(true);
    await fails(accessApi.removeMember(vault.id, me.userId), 'invalid_request', 400);
    expect((await accessApi.listMembers(vault.id)).length).toBeGreaterThan(1);

    await fails(
      orgsApi.updateMember(org.id, me.userId, { role: 'viewer' }),
      'invalid_request',
      400,
    );
    expect((await orgsApi.updateMember(org.id, marcus.userId, { role: 'admin' })).role).toBe(
      'admin',
    );
    await orgsApi.removeMember(org.id, marcus.userId);
    expect((await accessApi.listMembers(vault.id)).map((m) => m.userId)).not.toContain(
      marcus.userId,
    );

    const invite = await orgsApi.createInvite(org.id, {
      email: 'new@example.test',
      role: 'developer',
    });
    expect(invite.emailSent).toBe(false);
    expect((await orgsApi.listInvites(org.id)).map((i) => i.id)).toEqual([invite.id]);
    await orgsApi.revokeInvite(org.id, invite.id);
    expect(await orgsApi.listInvites(org.id)).toEqual([]);
    expect(await lastAction()).toBe('invite.revoked');
  });

  it('shows a service token once', async () => {
    const { production } = await payments();
    const made = await serviceTokensApi.create(production.id, { name: 'ci', expiresInDays: 30 });
    expect(made.token).toContain('demo-not-a-real-token');
    const listed = (await serviceTokensApi.list(production.id)).find((t) => t.id === made.id)!;
    expect(listed).not.toHaveProperty('token');
    await serviceTokensApi.revoke(made.id);
    expect(await lastAction()).toBe('token.revoked');
  });

  it('derives the dashboard from the same secrets', async () => {
    const map = (await statsApi.healthMap())!;
    expect(new Set(map.secrets.map((s) => s.state))).toEqual(
      new Set(['expired', 'overdue', 'soon', 'ok', 'none']),
    );
    const stats = await statsApi.get();
    expect(stats.secrets).toBe(map.total);
    expect(stats.secretsExpired).toBe(map.secrets.filter((s) => s.state === 'expired').length);
    const alerts = await statsApi.alerts();
    expect(alerts.map((a) => a.type)).toEqual(
      expect.arrayContaining(['secret_expired', 'rotation_overdue', 'member_inactive']),
    );
    expect(await statsApi.alerts('00000000-0000-4000-8000-ffffffffffff')).toEqual([]);
  });

  it('filters and pages the audit log', async () => {
    const all = await auditApi.list({ limit: 200 });
    const first = await auditApi.list({ limit: 2 });
    const second = await auditApi.list({ limit: 2, page: 2 });
    expect(first).toMatchObject({ total: all.total, hasMore: true });
    expect(second.data[0].id).toBe(all.data[2].id);
    const reveals = await auditApi.list({ action: 'secret.revealed', userEmail: 'PRIYA' });
    expect(reveals.total).toBe(1);
    const quiet = await auditApi.list({ excludeAction: ['login.success', 'login.failure'] });
    expect(quiet.data.some((e) => e.action.startsWith('login.'))).toBe(false);
    const today = new Date().toISOString().slice(0, 10);
    expect((await auditApi.list({ endDate: '2000-01-01' })).total).toBe(0);
    expect((await auditApi.list({ startDate: today })).total).toBeGreaterThan(0);
  });

  it('turns two-factor login on and off, taking any six digits', async () => {
    const enabled = async () => (await authApi.me()).mfaEnabled;
    expect(await enabled()).toBe(false);
    await fails(authApi.mfaEnable('123456'), 'mfa_not_pending', 409);
    await fails(authApi.mfaDisable('x', '123456'), 'mfa_not_enabled', 409);
    await fails(authApi.mfaReplaceRecoveryCodes('x', '123456'), 'mfa_not_enabled', 409);
    await fails(authApi.mfaSetup(''), 'invalid_request', 400);

    const setup = await authApi.mfaSetup('made-up');
    expect(setup.otpauthUri).toContain(`secret=${setup.secret}`);
    await fails(authApi.mfaEnable('12345'), 'invalid_mfa_code', 400);
    expect(await lastAction()).toBe('login.failure');
    const { recoveryCodes } = await authApi.mfaEnable('123 456');
    expect(recoveryCodes).toHaveLength(10);
    expect(recoveryCodes.every((code) => code.startsWith('DEMO-NOTA-REAL-'))).toBe(true);
    expect(await enabled()).toBe(true);
    expect(await lastAction()).toBe('user.mfa_enabled');
    expect(await sessionsApi.list()).toHaveLength(1);
    await fails(authApi.mfaSetup('made-up'), 'mfa_already_enabled', 409);

    await fails(
      authApi.mfaReplaceRecoveryCodes('made-up', recoveryCodes[0]),
      'invalid_mfa_code',
      400,
    );
    await authApi.mfaReplaceRecoveryCodes('made-up', '000000');
    expect(await lastAction()).toBe('user.mfa_recovery_codes_replaced');
    await authApi.mfaDisable('made-up', recoveryCodes[0].toLowerCase());
    expect(await enabled()).toBe(false);
    const actions = (await auditApi.list({ limit: 2 })).data.map((e) => e.action);
    expect(actions).toEqual(['user.mfa_disabled', 'user.mfa_recovery_used']);
  });

  it('models a blocked team and restores access after enrollment', async () => {
    const [org] = await orgsApi.list();
    const [vault] = await vaultsApi.list(org.id);
    await fails(orgsApi.update(org.id, { requireMfa: true }), 'mfa_not_enabled', 409);
    await authApi.mfaSetup('demo');
    await fails(orgsApi.update(org.id, { requireMfa: true }), 'mfa_not_enabled', 409);
    await authApi.mfaEnable('123456');
    expect(await orgsApi.update(org.id, { requireMfa: true })).toMatchObject({
      requireMfa: true,
      mfaBlocked: false,
    });
    expect(await lastAction()).toBe('org.mfa_requirement_enabled');
    await orgsApi.update(org.id, { requireMfa: true });
    expect((await auditApi.list({ action: 'org.mfa_requirement_enabled' })).total).toBe(1);
    await authApi.mfaDisable('demo', '123456');
    expect(await orgsApi.list()).toEqual([
      {
        id: org.id,
        name: org.name,
        role: 'owner',
        requireMfa: true,
        mfaBlocked: true,
      },
    ]);
    await expect(vaultsApi.get(vault.id)).rejects.toMatchObject({
      status: 403,
      code: 'org_mfa_required',
      organization: { id: org.id, name: org.name },
    });
    await fails(orgsApi.update(org.id, { requireMfa: false }), 'org_mfa_required', 403);
    await fails(statsApi.get(org.id), 'org_mfa_required', 403);
    expect(await vaultsApi.list()).toEqual([]);
    expect(await statsApi.get()).toMatchObject({ vaults: 0, environments: 0, secrets: 0 });
    expect((await auditApi.list()).data.every((event) => !event.organizationId)).toBe(true);
    await authApi.mfaSetup('demo');
    await authApi.mfaEnable('123456');
    expect((await vaultsApi.get(vault.id)).id).toBe(vault.id);
    expect(await orgsApi.update(org.id, { requireMfa: false })).toMatchObject({
      requireMfa: false,
    });
    expect(await lastAction()).toBe('org.mfa_requirement_disabled');
  });

  it('signs out sessions and leaves the demo on logout', async () => {
    client.setTransport(createDemoTransport({ leave }));
    const sessions = await sessionsApi.list();
    await sessionsApi.revoke(sessions.find((s) => !s.current)!.id);
    expect(await sessionsApi.revokeOthers()).toEqual({ sessionsRevoked: 0 });
    expect(leave).not.toHaveBeenCalled();
    // Never answered: the page is on its way out
    void authApi.logout();
    await vi.waitFor(() => expect(leave).toHaveBeenCalledOnce());
  });

  it('knows every endpoint the api-client has', () => {
    // A new api-client function fails here until it is called above, and it can only be
    // called successfully once the fake answers it
    expect(spies.filter((name) => !called.has(name))).toEqual([]);
  });
});
