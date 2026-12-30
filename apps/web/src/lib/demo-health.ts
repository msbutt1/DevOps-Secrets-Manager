import { classifyHealth } from '@/lib/health-map';
import type { HealthMap, HealthMapSecret } from '@/types/api';

const DAY = 24 * 60 * 60 * 1000;

/** Example secrets for the public page: [key, days to expiry, days to rotation], null for no date. */
type Example = [string, number | null, number | null];

const VAULTS: Record<string, Record<string, Example[]>> = {
  'payments-api': {
    production: [
      ['DATABASE_URL', null, 41],
      ['JWT_SIGNING_KEY', null, -12],
      ['QUEUE_URL', null, null],
      ['REDIS_URL', null, 58],
      ['SMTP_PASSWORD', -3, null],
      ['STRIPE_KEY', null, 5],
      ['STRIPE_WEBHOOK_KEY', null, 66],
      ['SENTRY_DSN', null, null],
    ],
    staging: [
      ['DATABASE_URL', null, 72],
      ['JWT_SIGNING_KEY', null, 30],
      ['QUEUE_URL', null, null],
      ['REDIS_URL', null, 44],
      ['SMTP_PASSWORD', 90, null],
      ['STRIPE_KEY', null, 21],
    ],
  },
  'web-frontend': {
    production: [
      ['CDN_TOKEN', 9, null],
      ['MAPS_API_KEY', null, 35],
      ['OAUTH_CLIENT_SECRET', null, 80],
      ['SESSION_SECRET', null, -4],
      ['SEARCH_API_KEY', null, null],
    ],
    staging: [
      ['CDN_TOKEN', 120, null],
      ['MAPS_API_KEY', null, 61],
      ['OAUTH_CLIENT_SECRET', null, 52],
      ['SESSION_SECRET', null, 17],
    ],
  },
  'infra-terraform': {
    production: [
      ['CLOUD_ACCESS_KEY', null, 26],
      ['CLOUD_SECRET_KEY', null, 26],
      ['DNS_API_TOKEN', 200, null],
      ['REGISTRY_PASSWORD', null, null],
      ['STATE_BUCKET_KEY', null, 48],
      ['TLS_ACCOUNT_KEY', null, null],
    ],
  },
};

const at = (now: number, days: number | null) =>
  days === null ? null : new Date(now + days * DAY).toISOString();

export function demoHealthMap(now = Date.now()): HealthMap {
  const secrets = Object.entries(VAULTS).flatMap(([vaultName, environments]) =>
    Object.entries(environments).flatMap(([environmentName, examples]) =>
      examples.map(([keyName, expiry, rotation]): HealthMapSecret => {
        const expiresAt = at(now, expiry);
        const rotationDueAt = at(now, rotation);
        return {
          secretId: `${vaultName}/${environmentName}/${keyName}`,
          keyName,
          vaultId: vaultName,
          vaultName,
          environmentId: environmentName,
          environmentName,
          expiresAt,
          rotationDueAt,
          state: classifyHealth(expiresAt, rotationDueAt, now),
        };
      }),
    ),
  );
  return { secrets, total: secrets.length };
}
