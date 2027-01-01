import type { Transport } from '@/lib/api-client';
import { ENVIRONMENT_NAME_PATTERN } from '@/lib/environments';
import { classifyHealth } from '@/lib/health-map';
import { ROLE_PERMISSIONS } from '@/types/api';
import type { components, paths } from '@/types/openapi.gen';
import { createState, daysFromNow } from './data';
import type {
  AuditAction,
  AuditEvent,
  EnvironmentRecord,
  Person,
  Role,
  SecretRecord,
  State,
  TokenRecord,
  VaultRecord,
} from './data';

/**
 * A stand-in for the API, holding everything in memory. Paths, request bodies and answers are
 * typed against docs/openapi.yaml, so a change to the contract shows up in the type check.
 */

type Schemas = components['schemas'];
type Json<T> = T extends { content: { 'application/json': infer B } } ? B : never;
type Answer<Op> = Op extends { responses: infer R }
  ? 204 extends keyof R
    ? void
    : Json<R[Extract<keyof R, 200 | 201 | 202>]>
  : never;
type Body<Op> = Op extends { requestBody?: infer R } ? Json<NonNullable<R>> : never;

interface Request<B> {
  /** The values of the path's {placeholders}, in order */
  ids: string[];
  query: URLSearchParams;
  body: B;
}

interface Route {
  method: string;
  parts: string[];
  status: number;
  handle: (request: Request<never>) => unknown;
}

class Failure extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly organization?: Schemas['ForbiddenError']['organization'],
  ) {
    super(message);
  }
}

const notFound = (what: string) => new Failure(404, 'not_found', `${what} not found`);
const invalid = (message: string, code = 'validation_failed') => new Failure(400, code, message);
const duplicate = (message: string) => new Failure(409, 'duplicate', message);
const inDemo = (what: string) =>
  new Failure(400, 'demo_mode', `This is the demo, so ${what} is switched off.`);

const DAY = 24 * 60 * 60 * 1000;
const MAX_VALUE_LENGTH = 64 * 1024;
const keyName = /^[A-Za-z_][A-Za-z0-9_]{0,254}$/;

const now = () => new Date().toISOString();
const within = (date: string | null, days: number) =>
  !!date && Date.parse(date) - Date.now() <= days * DAY;

const find = <T extends { id: string }>(items: T[], id: string, what: string): T => {
  const item = items.find((i) => i.id === id);
  if (!item) throw notFound(what);
  return item;
};
const remove = <T>(items: T[], gone: (item: T) => boolean) => {
  for (let i = items.length - 1; i >= 0; i--) if (gone(items[i])) items.splice(i, 1);
};

const checkValue = (value: string) => {
  if (!value) throw invalid('value is required');
  if (value.length > MAX_VALUE_LENGTH) throw invalid('value must be at most 64 KiB');
};
const checkRotation = (days: number | null | undefined) => {
  if (days != null && (days < 1 || days > 3650)) {
    throw invalid('rotation_interval_days must be between 1 and 3650');
  }
};
const environmentName = (name: string) => {
  const trimmed = name.trim();
  if (!ENVIRONMENT_NAME_PATTERN.test(trimmed)) {
    throw invalid(
      'environment names must be 1-64 lowercase letters, digits, dots, hyphens or underscores, starting with a letter or digit',
      'invalid_name',
    );
  }
  return trimmed;
};

function createRoutes(db: State, leave: () => void): Route[] {
  const routes: Route[] = [];
  function on<P extends keyof paths, M extends 'get' | 'post' | 'put' | 'patch' | 'delete'>(
    method: M,
    path: P,
    status: 200 | 201 | 202 | 204,
    handle: (request: Request<Body<paths[P][M]>>) => Answer<paths[P][M]>,
  ) {
    routes.push({ method: method.toUpperCase(), parts: path.split('/'), status, handle });
  }

  const { me, organization } = db;
  const mfaBlocked = () => organization.require_mfa && !db.mfa.enabled;
  const checkTeamAccess = () => {
    if (!mfaBlocked()) return;
    const { id, name } = organization;
    throw new Failure(
      403,
      'org_mfa_required',
      `${name} requires two-factor login. Turn it on in the console under Settings, then try again.`,
      { id, name },
    );
  };
  const person = (id: string) => db.people.find((p) => p.id === id);
  const vaultOf = (env: EnvironmentRecord) => find(db.vaults, env.vault_id, 'Vault');
  const envById = (id: string) => {
    const env = find(db.environments, id, 'Environment');
    checkTeamAccess();
    return env;
  };
  const envsOf = (vault: VaultRecord) => db.environments.filter((e) => e.vault_id === vault.id);
  const secretsOf = (envId: string) =>
    db.secrets
      .filter((s) => s.environment_id === envId)
      .sort((a, b) => a.key_name.localeCompare(b.key_name));
  const secretById = (id: string) => {
    const secret = find(db.secrets, id, 'Secret');
    checkTeamAccess();
    return secret;
  };
  const current = (secret: SecretRecord) => secret.versions[secret.versions.length - 1];
  const rotationDue = (s: SecretRecord) =>
    s.rotation_interval_days
      ? new Date(
          Date.parse(s.last_rotated_at ?? s.created_at) + s.rotation_interval_days * DAY,
        ).toISOString()
      : null;

  /** Adds an audit entry for something the visitor just did. */
  const record = (
    action: AuditAction,
    target: { type: string; id: string; name: string },
    where: { vault?: VaultRecord; env?: EnvironmentRecord } = {},
    metadata: Record<string, unknown> = {},
  ) => {
    const vault = where.vault ?? (where.env && vaultOf(where.env));
    db.audit.unshift(
      db.event(action, me, {
        organization_id: target.type === 'user' ? null : organization.id,
        vault_id: vault?.id ?? null,
        vault_name: vault?.name ?? null,
        environment_id: where.env?.id ?? null,
        environment_name: where.env?.name ?? null,
        target_type: target.type,
        target_id: target.id,
        target_name: target.name,
        metadata,
      }),
    );
  };
  const onSecret = (
    action: AuditAction,
    secret: SecretRecord,
    metadata?: Record<string, unknown>,
  ) =>
    record(
      action,
      { type: 'secret', id: secret.id, name: secret.key_name },
      { env: envById(secret.environment_id) },
      metadata,
    );
  const onVault = (action: AuditAction, vault: VaultRecord, metadata?: Record<string, unknown>) =>
    record(action, { type: 'vault', id: vault.id, name: vault.name }, { vault }, metadata);
  const onEnv = (action: AuditAction, env: EnvironmentRecord, metadata?: Record<string, unknown>) =>
    record(action, { type: 'environment', id: env.id, name: env.name }, { env }, metadata);
  const onOrg = (action: AuditAction, name: string, metadata?: Record<string, unknown>) =>
    record(action, { type: 'organization', id: organization.id, name }, {}, metadata);

  // ---------- account ----------
  const tokens = () => ({ access_token: 'demo-access-token', expires_in: 900 });
  on('post', '/auth/login', 200, tokens);
  on('post', '/auth/refresh', 200, tokens);
  on('post', '/auth/logout', 204, () => leave());
  on('get', '/auth/me', 200, () => ({
    id: me.id,
    email: me.email,
    name: me.name,
    created_at: me.joined_at,
    mfa_enabled: db.mfa.enabled,
    organizations: [{ id: organization.id, name: organization.name, role: me.org_role }],
  }));
  on('post', '/auth/register', 201, () => {
    throw inDemo('registration');
  });
  on('post', '/auth/verify-email', 200, () => {
    throw inDemo('email verification');
  });
  on('post', '/auth/reset-password', 200, () => {
    throw inDemo('password reset');
  });
  on('post', '/auth/change-password', 200, () => {
    throw inDemo('changing the password');
  });
  const noMail = () => ({ message: 'This is the demo, so no email is sent.' });
  on('post', '/auth/forgot-password', 202, noMail);
  on('post', '/auth/resend-verification', 202, noMail);

  // ---------- two-factor login ----------
  // There is no password and no authenticator secret to check against: any password and any six
  // digits pass. The banner says so on the settings page.
  const onAccount = (action: AuditAction, metadata?: Record<string, unknown>) =>
    record(action, { type: 'user', id: me.id, name: me.email }, {}, metadata);
  const given = (message: string, ...fields: string[]) => {
    if (fields.some((field) => !field)) throw invalid(message, 'invalid_request');
  };
  const conflict = (code: string, message: string) => new Failure(409, code, message);
  const normalize = (code: string) => code.replace(/[\s-]/g, '').toUpperCase();
  const wrongCode = (operation: string) => {
    onAccount('login.failure', { reason: 'invalid_mfa_code', operation });
    return invalid(
      'That code is wrong or has already been used. Try the next one your app shows.',
      'invalid_mfa_code',
    );
  };
  const checkDigits = (code: string, operation: string) => {
    if (!/^\d{6}$/.test(normalize(code))) throw wrongCode(operation);
  };
  const requireMfa = () => {
    if (!db.mfa.enabled) throw conflict('mfa_not_enabled', 'two-factor login is not on');
  };
  const newRecoveryCodes = () => {
    db.mfa.recoveryCodes = Array.from(
      { length: 10 },
      (_, i) => `DEMO-NOTA-REAL-${String(i + 1).padStart(4, '0')}`,
    );
    return { recovery_codes: db.mfa.recoveryCodes };
  };

  on('post', '/auth/mfa/setup', 200, ({ body }) => {
    given('Current password is required', body.password);
    if (db.mfa.enabled) throw conflict('mfa_already_enabled', 'two-factor login is already on');
    db.mfa.pending = true;
    const secret = 'DEMONOTAREALSECRET'; // guard:allow (not a real secret)
    const issuer = encodeURIComponent('Vault Console demo');
    return {
      secret,
      otpauth_uri: `otpauth://totp/${issuer}:${me.email}?secret=${secret}&issuer=${issuer}`,
    };
  });
  on('post', '/auth/mfa/enable', 200, ({ body }) => {
    given('Code is required', body.code);
    if (db.mfa.enabled) throw conflict('mfa_already_enabled', 'two-factor login is already on');
    if (!db.mfa.pending) {
      throw conflict('mfa_not_pending', 'two-factor setup has not been started');
    }
    checkDigits(body.code, 'mfa_enable');
    Object.assign(db.mfa, { enabled: true, pending: false });
    const revoked = db.sessions.filter((s) => !s.current).length;
    remove(db.sessions, (s) => !s.current);
    onAccount('user.mfa_enabled', { refresh_tokens_revoked: revoked });
    return newRecoveryCodes();
  });
  on('post', '/auth/mfa/disable', 204, ({ body }) => {
    given('Current password and code are required', body.password, body.code);
    requireMfa();
    const code = normalize(body.code);
    const recovery = db.mfa.recoveryCodes.some((c) => normalize(c) === code);
    if (!recovery) checkDigits(code, 'mfa_disable');
    Object.assign(db.mfa, { enabled: false, recoveryCodes: [] });
    if (recovery) onAccount('user.mfa_recovery_used');
    onAccount('user.mfa_disabled');
  });
  on('post', '/auth/mfa/recovery-codes', 200, ({ body }) => {
    given('Current password and code are required', body.password, body.code);
    requireMfa();
    // As in the API, a recovery code cannot be turned into ten new ones
    checkDigits(body.code, 'mfa_recovery_codes');
    onAccount('user.mfa_recovery_codes_replaced');
    return newRecoveryCodes();
  });

  on('get', '/auth/sessions', 200, () => db.sessions);
  on('delete', '/auth/sessions/{id}', 204, ({ ids: [id] }) => {
    const session = find(db.sessions, id, 'Session');
    remove(db.sessions, (s) => s === session);
    record('user.sessions_revoked', { type: 'user', id: me.id, name: me.email });
    if (session.current) leave();
  });
  on('post', '/auth/sessions/revoke-others', 200, () => {
    const count = db.sessions.filter((s) => !s.current).length;
    remove(db.sessions, (s) => !s.current);
    record(
      'user.sessions_revoked',
      { type: 'user', id: me.id, name: me.email },
      {},
      { sessions_revoked: count, scope: 'others' },
    );
    return { sessions_revoked: count };
  });

  // ---------- organization ----------
  const orgOut = (): Schemas['Organization'] => {
    const { id, name, require_mfa } = organization;
    const discovery = { id, name, require_mfa, role: me.org_role, mfa_blocked: mfaBlocked() };
    return discovery.mfa_blocked
      ? discovery
      : {
          ...organization,
          ...discovery,
          member_count: db.people.length,
          vault_count: db.vaults.length,
        };
  };
  const ownOrg = (id: string) => {
    if (id !== organization.id) throw notFound('Organization');
    checkTeamAccess();
  };
  const orgMember = (id: string) => {
    const member = person(id);
    if (!member) throw new Failure(404, 'not_found', 'Member not found in this organization');
    return member;
  };
  const memberOut = (p: Person) => ({
    user_id: p.id,
    email: p.email,
    name: p.name,
    role: p.org_role,
    joined_at: p.joined_at,
    last_login_at: p.last_login_at,
  });
  const lastOwner = (p: Person) =>
    p.org_role === 'owner' && db.people.filter((o) => o.org_role === 'owner').length === 1;

  on('get', '/orgs', 200, () => [orgOut()]);
  on('get', '/orgs/{id}', 200, ({ ids: [id] }) => (ownOrg(id), orgOut()));
  on('patch', '/orgs/{id}', 200, ({ ids: [id], body }) => {
    ownOrg(id);
    const { name: requestedName, require_mfa: requireMfa } = body;
    if (
      (requestedName === undefined && requireMfa === undefined) ||
      (requestedName !== undefined && typeof requestedName !== 'string') ||
      (requireMfa !== undefined && typeof requireMfa !== 'boolean') ||
      Object.keys(body).some((key) => key !== 'name' && key !== 'require_mfa')
    )
      throw invalid('Provide a name or a two-factor login requirement', 'invalid_request');
    if (
      (requireMfa !== undefined && me.org_role !== 'owner') ||
      (requestedName !== undefined && !['owner', 'admin'].includes(me.org_role))
    )
      throw new Failure(403, 'forbidden', 'You cannot update this organization');
    if (requireMfa && !db.mfa.enabled) {
      throw conflict('mfa_not_enabled', 'Turn on two-factor login for your own account first.');
    }
    const name = (requestedName ?? organization.name).trim();
    if (!name || name.length > 100)
      throw invalid('organization names must be 1-100 characters', 'invalid_request');
    if (name !== organization.name) {
      const old = organization.name;
      Object.assign(organization, { name, updated_at: now() });
      onOrg('org.updated', name, { old_name: old });
    }
    if (requireMfa !== undefined && requireMfa !== organization.require_mfa) {
      Object.assign(organization, { require_mfa: requireMfa, updated_at: now() });
      onOrg(requireMfa ? 'org.mfa_requirement_enabled' : 'org.mfa_requirement_disabled', name);
    }
    return orgOut();
  });
  on('get', '/orgs/{id}/members', 200, ({ ids: [id] }) => (ownOrg(id), db.people.map(memberOut)));
  on('put', '/orgs/{id}/members/{userId}', 200, ({ ids: [id, userId], body }) => {
    ownOrg(id);
    const member = orgMember(userId);
    if (body.role !== 'owner' && lastOwner(member)) {
      throw invalid('an organization must keep at least one owner', 'invalid_request');
    }
    const old = member.org_role;
    member.org_role = body.role;
    onOrg('org.member_role_changed', member.email, { old_role: old, new_role: body.role });
    return memberOut(member);
  });
  on('delete', '/orgs/{id}/members/{userId}', 204, ({ ids: [id, userId] }) => {
    ownOrg(id);
    const member = orgMember(userId);
    if (member === me) {
      throw invalid('you cannot remove yourself from the organization', 'invalid_request');
    }
    remove(db.people, (p) => p === member);
    for (const vault of db.vaults) remove(vault.members, (m) => m.user_id === userId);
    onOrg('org.member_removed', member.email, { role: member.org_role });
  });

  on('get', '/orgs/{id}/invites', 200, ({ ids: [id] }) => (ownOrg(id), db.invites));
  on('post', '/orgs/{id}/invites', 201, ({ ids: [id], body }) => {
    ownOrg(id);
    const email = body.email.trim().toLowerCase();
    if (!/^[^@\s]+@[^@\s]+$/.test(email))
      throw invalid('enter a valid email address', 'invalid_request');
    if (db.people.some((p) => p.email === email)) {
      throw new Failure(
        409,
        'already_member',
        'that person is already a member of this organization',
      );
    }
    // As in the API, a new invitation replaces the pending one for the address
    remove(db.invites, (i) => i.email === email);
    const invite = {
      id: db.newId(),
      organization_id: organization.id,
      organization_name: organization.name,
      email,
      role: body.role,
      invited_by: me.name,
      invited_by_id: me.id,
      created_at: now(),
      expires_at: daysFromNow(7),
    };
    db.invites.push(invite);
    onOrg('invite.created', email, { role: body.role });
    return { ...invite, email_sent: false };
  });
  on('delete', '/orgs/{id}/invites/{inviteId}', 204, ({ ids: [id, inviteId] }) => {
    ownOrg(id);
    const invite = find(db.invites, inviteId, 'Invitation');
    remove(db.invites, (i) => i === invite);
    onOrg('invite.revoked', invite.email);
  });
  const noInvite = () => {
    throw new Failure(404, 'invalid_invite', 'This is the demo, so invitation links do not work.');
  };
  on('post', '/invites/lookup', 200, noInvite);
  on('post', '/invites/accept', 200, noInvite);

  // ---------- vaults ----------
  const vaultById = (id: string) => {
    const vault = find(db.vaults, id, 'Vault');
    checkTeamAccess();
    return vault;
  };
  const vaultOut = (v: VaultRecord): Schemas['Vault'] => {
    const envs = envsOf(v);
    return {
      id: v.id,
      organization_id: organization.id,
      organization_name: organization.name,
      name: v.name,
      description: v.description,
      // The visitor owns the organization, and so every vault in it
      user_role: 'owner',
      secret_count: envs.reduce((n, e) => n + secretsOf(e.id).length, 0),
      env_count: envs.length,
      created_by_id: me.id,
      created_by: me.name,
      created_at: v.created_at,
      updated_at: v.updated_at,
    };
  };
  const vaultName = (name: string, self?: VaultRecord) => {
    const trimmed = name.trim();
    if (!trimmed || trimmed.length > 100) throw invalid('name must be 1-100 characters');
    if (db.vaults.some((v) => v !== self && v.name === trimmed)) {
      throw duplicate('Vault already exists');
    }
    return trimmed;
  };

  on('get', '/vaults', 200, ({ query }) => {
    const org = query.get('organizationId');
    if (org && org !== organization.id) return [];
    if (org) checkTeamAccess();
    if (mfaBlocked()) return [];
    return [...db.vaults].sort((a, b) => a.name.localeCompare(b.name)).map(vaultOut);
  });
  on('post', '/vaults', 201, ({ body }) => {
    checkTeamAccess();
    const vault: VaultRecord = {
      id: db.newId(),
      name: vaultName(body.name),
      description: body.description || null,
      created_at: now(),
      updated_at: now(),
      members: [{ user_id: me.id, role: 'owner', added_at: now(), added_by_id: me.id }],
    };
    db.vaults.push(vault);
    onVault('vault.created', vault);
    return vaultOut(vault);
  });
  on('get', '/vaults/{id}', 200, ({ ids: [id] }) => vaultOut(vaultById(id)));
  on('put', '/vaults/{id}', 200, ({ ids: [id], body }) => {
    const vault = vaultById(id);
    Object.assign(vault, {
      name: vaultName(body.name, vault),
      description: body.description || null,
      updated_at: now(),
    });
    onVault('vault.updated', vault);
    return vaultOut(vault);
  });
  on('delete', '/vaults/{id}', 204, ({ ids: [id] }) => {
    const vault = vaultById(id);
    onVault('vault.deleted', vault);
    for (const env of envsOf(vault)) dropEnvironment(env);
    remove(db.vaults, (v) => v === vault);
  });
  on('post', '/vaults/{id}/rotate-key', 200, ({ ids: [id] }) => {
    const vault = vaultById(id);
    const count = vaultOut(vault).secret_count;
    onVault('vault.key_rotated', vault, { secrets_reencrypted: count });
    return { vault_id: vault.id, secrets_reencrypted: count, rotated_at: now() };
  });

  // ---------- vault members ----------
  const vaultMemberOut = (m: VaultRecord['members'][number]) => {
    const who = person(m.user_id)!;
    const can = ROLE_PERMISSIONS[m.role];
    return {
      user_id: who.id,
      email: who.email,
      name: who.name,
      role: m.role,
      permissions: {
        can_read: can.canRead,
        can_write: can.canWrite,
        can_reveal: can.canReveal,
        can_manage_members: can.canManageMembers,
        can_delete: can.canDelete,
      },
      added_at: m.added_at,
      added_by: (m.added_by_id && person(m.added_by_id)?.name) || '',
      added_by_id: m.added_by_id,
    };
  };
  const vaultMember = (vault: VaultRecord, userId: string) => {
    const member = vault.members.find((m) => m.user_id === userId);
    if (!member) throw new Failure(404, 'not_found', 'Member not found in this vault');
    return member;
  };
  const keepOwner = (vault: VaultRecord, userId: string, role?: Role) => {
    const owners = vault.members.filter((m) => m.role === 'owner');
    if (role !== 'owner' && owners.length === 1 && owners[0].user_id === userId) {
      throw invalid('A vault must keep at least one owner', 'invalid_request');
    }
  };
  const onMember = (
    action: AuditAction,
    vault: VaultRecord,
    userId: string,
    metadata: Record<string, unknown>,
  ) =>
    record(
      action,
      { type: 'member', id: userId, name: person(userId)!.email },
      { vault },
      metadata,
    );

  on('get', '/vaults/{id}/members', 200, ({ ids: [id] }) =>
    vaultById(id).members.map(vaultMemberOut),
  );
  on('post', '/vaults/{id}/members', 201, ({ ids: [id], body }) => {
    const vault = vaultById(id);
    const who = db.people.find((p) => p.email === body.email.trim().toLowerCase());
    if (!who) throw new Failure(404, 'not_found', 'User not found with that email');
    if (vault.members.some((m) => m.user_id === who.id)) {
      throw new Failure(409, 'conflict', 'User is already a member of this vault');
    }
    const member = { user_id: who.id, role: body.role, added_at: now(), added_by_id: me.id };
    vault.members.push(member);
    onMember('member.added', vault, who.id, { role: body.role });
    return vaultMemberOut(member);
  });
  on('put', '/vaults/{id}/members/{userId}', 200, ({ ids: [id, userId], body }) => {
    const vault = vaultById(id);
    const member = vaultMember(vault, userId);
    keepOwner(vault, userId, body.role);
    const old = member.role;
    member.role = body.role;
    onMember('member.role_changed', vault, userId, { old_role: old, new_role: body.role });
    return vaultMemberOut(member);
  });
  on('delete', '/vaults/{id}/members/{userId}', 204, ({ ids: [id, userId] }) => {
    const vault = vaultById(id);
    const member = vaultMember(vault, userId);
    if (userId === me.id) throw invalid('Cannot remove yourself from the vault', 'invalid_request');
    keepOwner(vault, userId);
    remove(vault.members, (m) => m === member);
    onMember('member.removed', vault, userId, { role: member.role });
  });

  // ---------- environments ----------
  const envOut = (e: EnvironmentRecord) => ({ ...e, secret_count: secretsOf(e.id).length });
  const freeName = (vaultId: string, name: string, self?: EnvironmentRecord) => {
    if (db.environments.some((e) => e !== self && e.vault_id === vaultId && e.name === name)) {
      throw duplicate('Environment already exists');
    }
    return name;
  };
  const dropEnvironment = (env: EnvironmentRecord) => {
    remove(db.secrets, (s) => s.environment_id === env.id);
    remove(db.tokens, (t) => t.environment_id === env.id);
    remove(db.environments, (e) => e === env);
  };

  on('get', '/vaults/{vault_id}/envs', 200, ({ ids: [id] }) => envsOf(vaultById(id)).map(envOut));
  on('post', '/vaults/{vault_id}/envs', 201, ({ ids: [id], body }) => {
    const vault = vaultById(id);
    const env = {
      id: db.newId(),
      vault_id: vault.id,
      name: freeName(vault.id, environmentName(body.name)),
      description: body.description || null,
      created_at: now(),
      updated_at: now(),
    };
    db.environments.push(env);
    onEnv('env.created', env);
    return envOut(env);
  });
  on('get', '/envs/{id}', 200, ({ ids: [id] }) => envOut(envById(id)));
  on('put', '/envs/{id}', 200, ({ ids: [id], body }) => {
    const env = envById(id);
    Object.assign(env, {
      name: freeName(env.vault_id, environmentName(body.name), env),
      description: body.description || null,
      updated_at: now(),
    });
    onEnv('env.updated', env);
    return envOut(env);
  });
  on('delete', '/envs/{id}', 204, ({ ids: [id] }) => {
    const env = envById(id);
    onEnv('env.deleted', env);
    dropEnvironment(env);
  });

  // ---------- secrets ----------
  const secretOut = (s: SecretRecord): Schemas['SecretMetadata'] => ({
    id: s.id,
    environment_id: s.environment_id,
    key_name: s.key_name,
    description: s.description ?? undefined,
    rotation_interval_days: s.rotation_interval_days ?? undefined,
    expires_at: s.expires_at ?? undefined,
    last_rotated_at: s.last_rotated_at ?? undefined,
    metadata: s.metadata ?? undefined,
    created_by: s.created_by,
    created_at: s.created_at,
    updated_at: s.updated_at,
    last_updated_at: s.updated_at,
    last_updated_by_id: s.updated_by,
    last_updated_by: person(s.updated_by)?.name ?? '',
    rotation_policy: s.rotation_interval_days
      ? {
          interval_days: s.rotation_interval_days,
          last_rotated_at: s.last_rotated_at,
          next_rotation_at: rotationDue(s)!,
        }
      : null,
    version: current(s).version,
  });
  const addSecret = (
    env: EnvironmentRecord,
    key: string,
    value: string,
    fields: Partial<SecretRecord> = {},
  ) => {
    const at = now();
    const secret: SecretRecord = {
      id: db.newId(),
      environment_id: env.id,
      key_name: key,
      description: null,
      rotation_interval_days: null,
      expires_at: null,
      last_rotated_at: null,
      metadata: null,
      created_by: me.id,
      created_at: at,
      updated_at: at,
      updated_by: me.id,
      versions: [{ version: 1, value, created_at: at, created_by_id: me.id, restored_from: null }],
      ...fields,
    };
    db.secrets.push(secret);
    onSecret('secret.created', secret);
    return secret;
  };
  const addVersion = (secret: SecretRecord, value: string, restoredFrom: number | null = null) => {
    const at = now();
    secret.versions.push({
      version: current(secret).version + 1,
      value,
      created_at: at,
      created_by_id: me.id,
      restored_from: restoredFrom,
    });
    Object.assign(secret, { last_rotated_at: at, updated_at: at, updated_by: me.id });
  };
  const reveal = (secret: SecretRecord, value: string) => ({
    id: secret.id,
    key_name: secret.key_name,
    value,
    expires_in: 30,
  });
  const version = (secret: SecretRecord, raw: string) => {
    const found = secret.versions.find((v) => v.version === Number(raw));
    if (!found) throw notFound('Secret version');
    return found;
  };

  on('get', '/envs/{id}/secrets', 200, ({ ids: [id] }) => secretsOf(envById(id).id).map(secretOut));
  on('post', '/envs/{id}/secrets', 201, ({ ids: [id], body }) => {
    const env = envById(id);
    if (!keyName.test(body.key_name)) {
      throw invalid('key_name must be letters, digits and underscores, not starting with a digit');
    }
    checkValue(body.value);
    checkRotation(body.rotation_interval_days);
    if (secretsOf(env.id).some((s) => s.key_name === body.key_name)) {
      throw duplicate('Secret with this key already exists in the environment');
    }
    return secretOut(
      addSecret(env, body.key_name, body.value, {
        description: body.description ?? null,
        rotation_interval_days: body.rotation_interval_days ?? null,
        expires_at: body.expires_at ?? null,
        metadata: body.metadata ?? null,
      }),
    );
  });
  on('put', '/secrets/{id}', 200, ({ ids: [id], body }) => {
    const secret = secretById(id);
    if (body.value != null) checkValue(body.value);
    checkRotation(body.rotation_interval_days);
    if (body.value != null) addVersion(secret, body.value);
    // Like the API, everything but the value is replaced by what was sent
    Object.assign(secret, {
      description: body.description ?? null,
      rotation_interval_days: body.rotation_interval_days ?? null,
      expires_at: body.expires_at ?? null,
      metadata: (body.metadata as Record<string, string> | undefined) ?? null,
      updated_at: now(),
      updated_by: me.id,
    });
    onSecret('secret.updated', secret, {
      value_changed: body.value != null,
      version: current(secret).version,
    });
    return secretOut(secret);
  });
  on('delete', '/secrets/{id}', 204, ({ ids: [id] }) => {
    const secret = secretById(id);
    onSecret('secret.deleted', secret);
    remove(db.secrets, (s) => s === secret);
  });
  on('post', '/secrets/{id}/reveal', 200, ({ ids: [id] }) => {
    const secret = secretById(id);
    onSecret('secret.revealed', secret);
    return reveal(secret, current(secret).value);
  });
  on('get', '/secrets/{id}/versions', 200, ({ ids: [id] }) => {
    const secret = secretById(id);
    return [...secret.versions].reverse().map((v) => ({
      version: v.version,
      created_at: v.created_at,
      created_by_id: v.created_by_id,
      created_by: person(v.created_by_id)?.name ?? '',
      restored_from: v.restored_from,
      current: v === current(secret),
    }));
  });
  on('post', '/secrets/{id}/versions/{version}/reveal', 200, ({ ids: [id, n] }) => {
    const secret = secretById(id);
    const { value, version: number } = version(secret, n);
    onSecret('secret.revealed', secret, { version: number });
    return reveal(secret, value);
  });
  on('post', '/secrets/{id}/versions/{version}/restore', 200, ({ ids: [id, n] }) => {
    const secret = secretById(id);
    const old = version(secret, n);
    if (old === current(secret)) {
      throw new Failure(409, 'version_is_current', 'That version is already the current value');
    }
    addVersion(secret, old.value, old.version);
    onSecret('secret.restored', secret, {
      restored_version: old.version,
      version: current(secret).version,
    });
    return secretOut(secret);
  });

  // ---------- import, export and copy ----------
  const importPairs = (
    env: EnvironmentRecord,
    pairs: { key: string; value: string }[],
    overwrite: boolean,
    dryRun: boolean,
    extra: Record<string, unknown> = {},
  ) => {
    for (const { key, value } of pairs) {
      if (!keyName.test(key) || !value || value.length > MAX_VALUE_LENGTH) {
        throw invalid(`${key}: not a valid key and value`);
      }
    }
    if (new Set(pairs.map((p) => p.key)).size !== pairs.length) throw invalid('duplicate key');
    const result = {
      created: [] as string[],
      updated: [] as string[],
      unchanged: [] as string[],
      skipped: [] as string[],
      dry_run: dryRun,
    };
    for (const { key, value } of pairs) {
      const existing = secretsOf(env.id).find((s) => s.key_name === key);
      if (!existing) {
        result.created.push(key);
        if (!dryRun) addSecret(env, key, value);
      } else if (!overwrite) {
        result.skipped.push(key);
      } else if (current(existing).value === value) {
        result.unchanged.push(key);
      } else {
        result.updated.push(key);
        if (!dryRun) {
          addVersion(existing, value);
          onSecret('secret.updated', existing, {
            value_changed: true,
            version: current(existing).version,
          });
        }
      }
    }
    if (!dryRun) {
      onEnv('env.imported', env, {
        created: result.created,
        updated: result.updated,
        unchanged: result.unchanged.length,
        skipped: result.skipped.length,
        ...extra,
      });
    }
    return result;
  };

  on('post', '/envs/{id}/export', 200, ({ ids: [id] }) => {
    const env = envById(id);
    const secrets = secretsOf(env.id);
    onEnv('env.exported', env, { via: 'web_export', keys: secrets.map((s) => s.key_name) });
    return {
      secrets: secrets.map((s) => ({
        key: s.key_name,
        value: current(s).value,
        expires_at: s.expires_at,
      })),
    };
  });
  on('post', '/envs/{id}/import', 200, ({ ids: [id], body }) => {
    const env = envById(id);
    if (body.secrets.length === 0 || body.secrets.length > 500) {
      throw invalid('secrets must contain between 1 and 500 entries');
    }
    return importPairs(env, body.secrets, !!body.overwrite, !!body.dry_run);
  });
  on('post', '/envs/{id}/copy-from', 200, ({ ids: [id], body }) => {
    const target = envById(id);
    const source = envById(body.source_environment_id);
    if (source === target || source.vault_id !== target.vault_id) {
      throw invalid('choose another environment of the same vault', 'invalid_request');
    }
    const keys = new Set(body.keys ?? []);
    const pairs = secretsOf(source.id)
      .filter((s) => keys.size === 0 || keys.has(s.key_name))
      .map((s) => ({ key: s.key_name, value: current(s).value }));
    if (pairs.length === 0) throw invalid('no matching keys to copy', 'invalid_request');
    if (!body.dry_run) {
      onEnv('env.exported', source, {
        via: 'copy',
        keys: pairs.map((p) => p.key),
        copied_to: target.name,
      });
    }
    return importPairs(target, pairs, !!body.overwrite, !!body.dry_run, {
      copied_from: source.name,
    });
  });

  // ---------- service tokens ----------
  const tokenOut = (t: TokenRecord) => {
    const env = envById(t.environment_id);
    const vault = vaultOf(env);
    const { created_by_id, ...token } = t;
    return {
      ...token,
      environment_name: env.name,
      vault_id: vault.id,
      vault_name: vault.name,
      created_by: person(created_by_id)?.name ?? '',
    };
  };
  const onToken = (action: AuditAction, token: TokenRecord) =>
    record(
      action,
      { type: 'service_token', id: token.id, name: token.name },
      { env: envById(token.environment_id) },
      { prefix: token.prefix },
    );

  on('get', '/envs/{id}/tokens', 200, ({ ids: [id] }) => {
    const env = envById(id);
    return db.tokens.filter((t) => t.environment_id === env.id).map(tokenOut);
  });
  on('post', '/envs/{id}/tokens', 201, ({ ids: [id], body }) => {
    const env = envById(id);
    const name = body.name.trim();
    if (!name || name.length > 100) throw invalid('name must be 1-100 characters');
    const tokenId = db.newId();
    // Not a credential for anything: the demo has no server that would take it
    const value = `dsm_st_demo-not-a-real-token-${tokenId.slice(-4)}`;
    const token: TokenRecord = {
      id: tokenId,
      name,
      prefix: 'dsm_st_demo',
      environment_id: env.id,
      created_by_id: me.id,
      created_at: now(),
      expires_at: body.expires_in_days ? daysFromNow(body.expires_in_days) : null,
      last_used_at: null,
    };
    db.tokens.push(token);
    onToken('token.created', token);
    return { ...tokenOut(token), token: value };
  });
  on('delete', '/tokens/{id}', 204, ({ ids: [id] }) => {
    const token = find(db.tokens, id, 'Service token');
    checkTeamAccess();
    onToken('token.revoked', token);
    remove(db.tokens, (t) => t === token);
  });

  // ---------- audit ----------
  const day = (raw: string | null, addDays = 0) => {
    if (!raw) return null;
    const time = Date.parse(raw);
    if (Number.isNaN(time)) throw invalid('Invalid date', 'invalid_request');
    return time + (raw.length === 10 ? addDays * DAY : 0);
  };
  on('get', '/audit', 200, ({ query }) => {
    if (query.get('organizationId') === organization.id) checkTeamAccess();
    if (mfaBlocked()) {
      const vaultId = query.get('vaultId');
      const envId = query.get('environmentId');
      if (vaultId) vaultById(vaultId);
      if (envId) envById(envId);
    }
    const start = day(query.get('startDate'));
    const end = day(query.get('endDate'), 1);
    const excluded = query.getAll('excludeAction');
    const email = query.get('userEmail')?.toLowerCase();
    const matches = (e: AuditEvent) =>
      (
        [
          ['organizationId', e.organization_id],
          ['vaultId', e.vault_id],
          ['environmentId', e.environment_id],
          ['userId', e.user_id],
          ['action', e.action],
        ] as const
      ).every(([name, value]) => !query.get(name) || query.get(name) === value) &&
      !excluded.includes(e.action) &&
      (!email || e.user_email.toLowerCase().includes(email)) &&
      (start === null || Date.parse(e.timestamp) >= start) &&
      (end === null || Date.parse(e.timestamp) < end);
    const all = db.audit.filter(
      (event) => (!mfaBlocked() || !event.organization_id) && matches(event),
    );
    const page = Math.max(1, Number(query.get('page')) || 1);
    const limit = Math.min(200, Math.max(1, Number(query.get('limit')) || 50));
    return {
      data: all.slice((page - 1) * limit, page * limit),
      total: all.length,
      page,
      limit,
      has_more: page * limit < all.length,
    };
  });

  // ---------- dashboard and search ----------
  const inScope = (query: URLSearchParams) => {
    const id = query.get('organizationId');
    if (id === organization.id) checkTeamAccess();
    return (id === null || id === organization.id) && !mfaBlocked();
  };
  const scoped = (query: URLSearchParams) => {
    if (!inScope(query)) return [];
    return db.secrets.map((secret) => {
      const env = envById(secret.environment_id);
      return { secret, env, vault: vaultOf(env) };
    });
  };
  const byPlace = (a: ReturnType<typeof scoped>[number], b: ReturnType<typeof scoped>[number]) =>
    a.vault.name.localeCompare(b.vault.name) ||
    a.env.name.localeCompare(b.env.name) ||
    a.secret.key_name.localeCompare(b.secret.key_name);

  on('get', '/stats', 200, ({ query }) => {
    const all = scoped(query).map((s) => s.secret);
    const included = inScope(query);
    const expired = (s: SecretRecord) => within(s.expires_at, 0);
    return {
      vaults: included ? db.vaults.length : 0,
      environments: included ? db.environments.length : 0,
      secrets: all.length,
      secrets_expired: all.filter(expired).length,
      secrets_expiring_soon: all.filter((s) => !expired(s) && within(s.expires_at, 30)).length,
      secrets_rotation_overdue: all.filter((s) => within(rotationDue(s), 0)).length,
      users: included ? db.people.length : 0,
      active_users: (included ? db.people : []).filter(
        (p) => p.last_login_at && Date.now() - Date.parse(p.last_login_at) < 30 * DAY,
      ).length,
      expiring_soon_days: 30,
      active_window_days: 30,
    };
  });
  on('get', '/alerts', 200, ({ query }) => {
    type Alert = Schemas['DashboardAlert'];
    const alerts: Alert[] = [];
    for (const { secret, env, vault } of scoped(query)) {
      const add = (
        type: Alert['type'],
        severity: Alert['severity'],
        message: string,
        due: string,
      ) =>
        alerts.push({
          type,
          severity,
          message: `${secret.key_name} ${message}`,
          vault_id: vault.id,
          vault_name: vault.name,
          environment_name: env.name,
          target_id: secret.id,
          target_name: secret.key_name,
          due_at: due,
        });
      if (within(secret.expires_at, 0)) {
        add('secret_expired', 'high', 'has expired', secret.expires_at!);
      } else if (within(secret.expires_at, 7)) {
        add('secret_expiring', 'medium', 'expires soon', secret.expires_at!);
      }
      const due = rotationDue(secret);
      if (within(due, 0)) add('rotation_overdue', 'medium', 'is overdue for rotation', due!);
    }
    for (const vault of inScope(query) ? db.vaults : []) {
      for (const member of vault.members) {
        const who = person(member.user_id)!;
        const last = who.last_login_at;
        if (who === me || (last && Date.now() - Date.parse(last) <= 90 * DAY)) continue;
        alerts.push({
          type: 'member_inactive',
          severity: 'low',
          message: `${who.email} ${last ? 'has not logged in for over 90 days' : 'has never logged in'}`,
          vault_id: vault.id,
          vault_name: vault.name,
          environment_name: null,
          target_id: who.id,
          target_name: who.email,
          due_at: last,
        });
      }
    }
    const rank = { high: 1, medium: 2, low: 3 };
    return alerts
      .sort(
        (a, b) =>
          rank[a.severity] - rank[b.severity] || (a.due_at ?? '').localeCompare(b.due_at ?? ''),
      )
      .slice(0, 50);
  });
  on('get', '/health-map', 200, ({ query }) => {
    const secrets = scoped(query)
      .sort(byPlace)
      .map(({ secret, env, vault }) => ({
        secret_id: secret.id,
        key_name: secret.key_name,
        vault_id: vault.id,
        vault_name: vault.name,
        environment_id: env.id,
        environment_name: env.name,
        state: classifyHealth(secret.expires_at, rotationDue(secret)),
        expires_at: secret.expires_at,
        rotation_due_at: rotationDue(secret),
      }));
    return { secrets, total: secrets.length };
  });
  on('get', '/search', 200, ({ query }) => {
    const text = query.get('q')?.trim().toLowerCase();
    if (!text) throw invalid('q is required', 'invalid_request');
    return scoped(query)
      .filter(({ secret }) => secret.key_name.toLowerCase().includes(text))
      .sort((a, b) => a.secret.key_name.localeCompare(b.secret.key_name) || byPlace(a, b))
      .slice(0, 50)
      .map(({ secret, env, vault }) => ({
        secret_id: secret.id,
        key_name: secret.key_name,
        description: secret.description,
        vault_id: vault.id,
        vault_name: vault.name,
        environment_id: env.id,
        environment_name: env.name,
        updated_at: secret.updated_at,
      }));
  });
  const startedAt = now();
  on('get', '/health', 200, () => ({
    status: 'ok' as const,
    database: 'demo',
    migration_version: null,
    migration_dirty: false,
    started_at: startedAt,
    uptime_seconds: Math.round((Date.now() - Date.parse(startedAt)) / 1000),
    version: 'demo',
    timestamp: now(),
  }));

  return routes;
}

const reply = (status: number, body?: unknown) =>
  new Response(body === undefined ? null : JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });

/** A transport for api-client that answers from memory. Each call starts from fresh data. */
export function createDemoTransport({ leave }: { leave: () => void }): Transport {
  let leaving = false;
  const routes = createRoutes(createState(), () => {
    leaving = true;
    leave();
  });

  return async (endpoint, init) => {
    const url = new URL(endpoint, 'https://demo.invalid');
    const method = init.method ?? 'GET';
    const parts = url.pathname.split('/');
    let ids: string[] = [];
    const route = routes.find((r) => {
      if (r.method !== method || r.parts.length !== parts.length) return false;
      ids = [];
      return r.parts.every((part, i) => {
        if (!part.startsWith('{')) return part === parts[i];
        ids.push(parts[i]);
        return true;
      });
    });
    if (!route) return reply(501, { error: 'not_in_demo', message: 'The demo cannot do that.' });

    try {
      const body = typeof init.body === 'string' ? JSON.parse(init.body) : undefined;
      const result = route.handle({ ids, query: url.searchParams, body: body as never });
      // The page is being replaced: an answer would only flash the signed-out screen first
      if (leaving) return new Promise<Response>(() => {});
      return route.status === 204 ? reply(204) : reply(route.status, result);
    } catch (error) {
      if (error instanceof Failure) {
        return reply(error.status, {
          error: error.code,
          message: error.message,
          organization: error.organization,
        });
      }
      console.error(error);
      return reply(500, { error: 'internal_error', message: 'An unexpected error occurred' });
    }
  };
}
