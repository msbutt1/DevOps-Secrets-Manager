import type { components } from '@/types/openapi.gen';

/**
 * The demo's made-up world, in the API's wire format. Modelled on apps/api/cmd/seed. Every value is
 * visibly fake, so neither a visitor nor a secret scanner can take it for a real one.
 */

type Schemas = components['schemas'];
export type Role = Schemas['Role'];
export type AuditAction = Schemas['AuditAction'];
export type AuditEvent = Schemas['AuditEvent'];

export interface Person {
  id: string;
  email: string;
  name: string;
  org_role: Role;
  joined_at: string;
  last_login_at: string | null;
}

export interface VaultRecord {
  id: string;
  name: string;
  description: string | null;
  created_at: string;
  updated_at: string;
  members: { user_id: string; role: Role; added_at: string; added_by_id: string | null }[];
}

export interface EnvironmentRecord {
  id: string;
  vault_id: string;
  name: string;
  description: string | null;
  created_at: string;
  updated_at: string;
}

export interface Version {
  version: number;
  value: string;
  created_at: string;
  created_by_id: string;
  restored_from: number | null;
}

export interface SecretRecord {
  id: string;
  environment_id: string;
  key_name: string;
  description: string | null;
  rotation_interval_days: number | null;
  expires_at: string | null;
  last_rotated_at: string | null;
  metadata: Record<string, string> | null;
  created_by: string;
  created_at: string;
  updated_at: string;
  updated_by: string;
  /** Oldest first; the last one is the current value */
  versions: Version[];
}

export type TokenRecord = Pick<
  Schemas['ServiceToken'],
  'id' | 'name' | 'prefix' | 'environment_id' | 'created_at' | 'expires_at' | 'last_used_at'
> & { created_by_id: string };

const DAY = 24 * 60 * 60 * 1000;

/** The time the given number of days from now; negative is the past. */
export const daysFromNow = (days: number) => new Date(Date.now() + days * DAY).toISOString();

export function createState() {
  let ids = 0;
  // Counted rather than random, so that a reload of /demo/vaults/<id> finds the same vault
  const newId = () => `00000000-0000-4000-8000-${(++ids).toString(16).padStart(12, '0')}`;

  const organization = {
    id: newId(),
    name: "Alex Morgan's Organization",
    require_mfa: false,
    created_at: daysFromNow(-200),
    updated_at: daysFromNow(-200),
  };

  const person = (name: string, login: string, role: Role, joined: number, seen: number) => ({
    id: newId(),
    email: `${login}@demo.example`,
    name,
    org_role: role,
    joined_at: daysFromNow(-joined),
    last_login_at: daysFromNow(-seen),
  });
  const me: Person = person('Alex Morgan', 'alex', 'owner', 200, 0);
  const priya: Person = person('Priya Raman', 'priya', 'admin', 180, 1);
  const marcus: Person = person('Marcus Chen', 'marcus', 'developer', 150, 3);
  const opsBot: Person = person('Ops Bot', 'ops-bot', 'viewer', 140, 120);
  const people = [me, priya, marcus, opsBot];

  const vaults: VaultRecord[] = [];
  const environments: EnvironmentRecord[] = [];
  const secrets: SecretRecord[] = [];
  const audit: AuditEvent[] = [];

  /** Key, value, description, then days until expiry, rotation interval and age of the value. */
  type Row = [string, string, string, number?, number?, number?];
  const vault = (
    name: string,
    description: string,
    age: number,
    members: [Person, Role][],
    envs: Record<string, Row[]>,
  ) => {
    const record: VaultRecord = {
      id: newId(),
      name,
      description,
      created_at: daysFromNow(-age),
      updated_at: daysFromNow(-age),
      members: ([[me, 'owner'], ...members] as [Person, Role][]).map(([p, role]) => ({
        user_id: p.id,
        role,
        added_at: daysFromNow(-age),
        added_by_id: me.id,
      })),
    };
    vaults.push(record);
    for (const [envName, rows] of Object.entries(envs)) {
      const env = {
        id: newId(),
        vault_id: record.id,
        name: envName,
        description: null,
        created_at: record.created_at,
        updated_at: record.created_at,
      };
      environments.push(env);
      for (const [key, value, about, expires, interval, valueAge = 20] of rows) {
        const changed = daysFromNow(-valueAge);
        secrets.push({
          id: newId(),
          environment_id: env.id,
          key_name: key,
          description: about,
          rotation_interval_days: interval ?? null,
          expires_at: expires === undefined ? null : daysFromNow(expires),
          last_rotated_at: changed,
          metadata: null,
          created_by: me.id,
          created_at: daysFromNow(-age),
          updated_at: changed,
          updated_by: me.id,
          versions: [
            { version: 1, value, created_at: changed, created_by_id: me.id, restored_from: null },
          ],
        });
      }
    }
    return record;
  };

  const payments = vault(
    'payments-api',
    'Stripe, database, and queue credentials for the payments service',
    190,
    [
      [priya, 'admin'],
      [marcus, 'developer'],
      [opsBot, 'viewer'],
    ],
    {
      development: [
        ['DATABASE_URL', 'postgres://localhost:5432/demo-payments', 'Local Postgres'],
        ['STRIPE_SECRET_KEY', 'demo-not-a-real-key', 'Stripe test key'],
      ],
      staging: [
        ['DATABASE_URL', 'postgres://staging-db.example.invalid/demo', 'Staging Postgres'],
        ['STRIPE_SECRET_KEY', 'demo-not-a-real-key', 'Stripe test key', 90],
        ['REDIS_URL', 'redis://cache.example.invalid:6379/1', 'Session cache'],
      ],
      production: [
        [
          'DATABASE_URL',
          'postgres://prod-db.example.invalid/demo',
          'Primary Postgres',
          undefined,
          90,
          40,
        ],
        ['STRIPE_SECRET_KEY', 'demo-not-a-real-key', 'Stripe API key', undefined, 90, 86],
        ['STRIPE_WEBHOOK_SECRET', 'demo-not-a-real-webhook-secret', 'Webhook signing', -3],
        ['REDIS_URL', 'redis://cache.example.invalid:6379/0', 'Session cache'],
        [
          'JWT_SIGNING_KEY',
          'demo-not-a-real-signing-key',
          'Access token signing',
          undefined,
          30,
          42,
        ],
        ['SENTRY_DSN', 'https://errors.example.invalid/demo', 'Error reporting'],
      ],
    },
  );
  vault('web-frontend', 'Public build-time keys and analytics tokens', 160, [], {
    staging: [['NEXT_PUBLIC_API_URL', 'https://api.staging.example.invalid', 'API origin']],
    production: [
      ['NEXT_PUBLIC_API_URL', 'https://api.example.invalid', 'API origin'],
      ['ANALYTICS_WRITE_KEY', 'demo-not-a-real-write-key', 'Analytics ingest', 200],
    ],
  });
  vault(
    'infra-terraform',
    'State backend and provider credentials for infrastructure',
    120,
    [[marcus, 'oncall']],
    {
      production: [
        ['TF_STATE_BUCKET', 'demo-terraform-state', 'Remote state'],
        ['CLOUDFLARE_API_TOKEN', 'demo-not-a-real-token', 'DNS automation', 20],
        ['SSH_DEPLOY_KEY', 'demo-not-a-real-ssh-key', 'Deploys to the servers', undefined, 180, 30],
      ],
    },
  );
  vault('ml-inference', 'Model registry and GPU cluster credentials', 90, [], {
    production: [
      ['HF_TOKEN', 'demo-not-a-real-token', 'Model registry pull', 5, 60, 30],
      ['AWS_ACCESS_KEY_ID', 'demo-not-a-real-key-id', 'Artifact bucket access', -12],
      ['S3_BUCKET', 'demo-model-checkpoints', 'Checkpoint storage'],
    ],
  });

  // One value with a history, to show restoring
  const signing = secrets.find((s) => s.key_name === 'JWT_SIGNING_KEY')!;
  signing.versions.unshift({
    version: 1,
    value: 'demo-not-a-real-signing-key-old',
    created_at: daysFromNow(-130),
    created_by_id: priya.id,
    restored_from: null,
  });
  signing.versions[1].version = 2;

  const event = (
    action: AuditAction,
    actor: Person,
    fields: Partial<AuditEvent> = {},
    age = 0,
  ): AuditEvent => ({
    id: newId(),
    timestamp: daysFromNow(-age),
    action,
    user_id: actor.id,
    user_email: actor.email,
    service_token_id: null,
    organization_id: organization.id,
    vault_id: null,
    vault_name: null,
    environment_id: null,
    environment_name: null,
    target_type: 'user',
    target_id: actor.id,
    target_name: actor.email,
    ip_address: '192.0.2.10',
    user_agent: 'Demo browser',
    metadata: {},
    ...fields,
  });

  const production = environments.find(
    (e) => e.vault_id === payments.id && e.name === 'production',
  )!;
  const onSecret = (key: string): Partial<AuditEvent> => {
    const secret = secrets.find((s) => s.environment_id === production.id && s.key_name === key)!;
    return {
      vault_id: payments.id,
      vault_name: payments.name,
      environment_id: production.id,
      environment_name: production.name,
      target_type: 'secret',
      target_id: secret.id,
      target_name: key,
    };
  };
  // Newest first
  audit.push(
    event('login.success', me),
    event('secret.revealed', priya, onSecret('DATABASE_URL'), 1),
    event('login.success', priya, {}, 1),
    event('secret.updated', marcus, onSecret('REDIS_URL'), 2),
    event('login.success', marcus, {}, 3),
    event('secret.revealed', marcus, onSecret('STRIPE_SECRET_KEY'), 3),
    event('login.failure', opsBot, {}, 9),
    event('secret.created', me, onSecret('SENTRY_DSN'), 20),
    event('secret.updated', priya, onSecret('JWT_SIGNING_KEY'), 42),
    event(
      'vault.created',
      me,
      {
        vault_id: payments.id,
        vault_name: payments.name,
        target_type: 'vault',
        target_id: payments.id,
        target_name: payments.name,
      },
      190,
    ),
  );

  const session = (age: number, used: number, ip: string, agent: string, current = false) => ({
    id: newId(),
    created_at: daysFromNow(-age),
    last_used_at: daysFromNow(-used),
    expires_at: daysFromNow(7 - used),
    ip_address: ip,
    user_agent: agent,
    current,
  });

  const tokens: TokenRecord[] = [
    {
      id: newId(),
      name: 'deploy pipeline',
      prefix: 'dsm_st_demo',
      environment_id: production.id,
      created_by_id: me.id,
      created_at: daysFromNow(-60),
      expires_at: daysFromNow(120),
      last_used_at: daysFromNow(-1),
    },
  ];

  return {
    newId,
    event,
    me,
    organization,
    people,
    vaults,
    environments,
    secrets,
    audit,
    tokens,
    invites: [] as Schemas['Invite'][],
    /** Two-factor login: off until the visitor turns it on */
    mfa: { enabled: false, pending: false, recoveryCodes: [] as string[] },
    sessions: [
      session(1, 0, '192.0.2.10', navigator.userAgent, true),
      session(12, 2, '198.51.100.7', 'secrets-cli/1.1 (linux)'),
    ],
  };
}

export type State = ReturnType<typeof createState>;
