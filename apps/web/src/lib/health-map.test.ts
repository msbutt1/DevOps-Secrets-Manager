import { describe, expect, it } from 'vitest';
import type { HealthMapSecret, HealthState } from '@/types/api';
import {
  byUrgency,
  byWorst,
  classifyHealth,
  countByState,
  describeHealth,
  groupByVault,
  secretPath,
} from './health-map';

const NOW = Date.parse('2026-06-15T12:00:00Z');
const PAST = '2026-06-01T12:00:00Z';
const NEAR = '2026-06-20T12:00:00Z';
const FAR = '2026-09-20T12:00:00Z';
const STATES: HealthState[] = ['expired', 'overdue', 'soon', 'ok', 'none'];

const secret = (over: Partial<HealthMapSecret> = {}): HealthMapSecret => ({
  secretId: 's1',
  keyName: 'API_KEY',
  vaultId: 'v1',
  vaultName: 'payments',
  environmentId: 'e1',
  environmentName: 'production',
  state: 'none',
  expiresAt: null,
  rotationDueAt: null,
  ...over,
});

describe('describeHealth', () => {
  it('gives the expiry date of an expired secret', () => {
    expect(describeHealth(secret({ state: 'expired', expiresAt: PAST }), NOW)).toBe(
      'Expired Jun 1, 2026',
    );
  });

  it('gives the date an overdue rotation was due', () => {
    expect(describeHealth(secret({ state: 'overdue', rotationDueAt: PAST }), NOW)).toBe(
      'Rotation was due Jun 1, 2026',
    );
  });

  it('names whichever upcoming date comes first', () => {
    expect(
      describeHealth(secret({ state: 'soon', expiresAt: FAR, rotationDueAt: NEAR }), NOW),
    ).toBe('Rotation due Jun 20, 2026');
    expect(
      describeHealth(secret({ state: 'soon', expiresAt: NEAR, rotationDueAt: FAR }), NOW),
    ).toBe('Expires Jun 20, 2026');
  });

  it('says so when there is neither an expiry date nor a rotation interval', () => {
    expect(describeHealth(secret(), NOW)).toBe('No expiry date or rotation interval');
  });

  // The map is cached: a date can pass after the server classified the secret
  it.each(['soon', 'ok'] as const)(
    'does not deny an expiry date that passed since a secret was classed %s',
    (state) => {
      const text = describeHealth(secret({ state, expiresAt: PAST }), NOW);
      expect(text).not.toBe('No expiry date or rotation interval');
    },
  );
});

/** Mulberry32, so a failing run can be repeated. */
const random = (seed: number) => () => {
  seed = (seed + 0x6d2b79f5) | 0;
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};

const generate = (seed: number) => {
  const next = random(seed);
  const pick = <T>(list: T[]) => list[Math.floor(next() * list.length)];
  return Array.from({ length: Math.floor(next() * 40) }, (_, i) => {
    const vault = pick(['v1', 'v2', 'v3', 'v4']);
    return secret({
      secretId: `s${i}`,
      keyName: pick(['A', 'B', 'C', 'a_1', 'Z']),
      vaultId: vault,
      // Two vaults may share a name; the id is what separates them
      vaultName: vault === 'v4' ? 'name-v1' : `name-${vault}`,
      state: pick(STATES),
    });
  });
};

const ids = (list: HealthMapSecret[]) => list.map((s) => s.secretId).sort();

describe('grouping, counting and sorting', () => {
  it('handles an empty list', () => {
    expect(groupByVault([])).toEqual([]);
    expect(byUrgency([])).toEqual([]);
    expect(countByState([])).toEqual({ expired: 0, overdue: 0, soon: 0, ok: 0, none: 0 });
  });

  it('keeps every invariant over generated secrets', () => {
    for (let seed = 1; seed <= 300; seed++) {
      const secrets = generate(seed);
      const original = JSON.stringify(secrets);

      const vaults = groupByVault(secrets);
      expect(ids(vaults.flatMap((v) => v.secrets))).toEqual(ids(secrets));
      expect(vaults.map((v) => v.id)).toEqual([...new Set(secrets.map((s) => s.vaultId))]);
      for (const vault of vaults) {
        expect(vault.secrets).toEqual(secrets.filter((s) => s.vaultId === vault.id));
      }

      const counts = countByState(secrets);
      expect(Object.values(counts).reduce((a, b) => a + b, 0)).toBe(secrets.length);
      for (const state of STATES) {
        expect(counts[state]).toBe(secrets.filter((s) => s.state === state).length);
      }

      const sorted = byUrgency(secrets);
      expect(sorted).not.toBe(secrets);
      expect(ids(sorted)).toEqual(ids(secrets));
      const ranks = sorted.map((s) => STATES.indexOf(s.state));
      expect(ranks).toEqual([...ranks].sort((a, b) => a - b));

      expect(JSON.stringify(secrets)).toBe(original);
    }
  });
});

describe('secretPath', () => {
  it('URL-encodes the environment and the key name', () => {
    const path = secretPath(
      secret({ environmentName: 'qa & test/#1', keyName: 'A=B?C&env=other %' }),
    );
    const url = new URL(path, 'http://localhost');
    expect(url.pathname).toBe('/vaults/v1');
    expect(url.hash).toBe('');
    expect([...url.searchParams]).toEqual([
      ['env', 'qa & test/#1'],
      ['q', 'A=B?C&env=other %'],
    ]);
  });
});

describe('classifyHealth', () => {
  const inDays = (days: number) => new Date(NOW + days * 24 * 60 * 60 * 1000).toISOString();

  it.each([
    [null, null, 'none'],
    [inDays(0), inDays(-5), 'expired'],
    [inDays(100), inDays(0), 'overdue'],
    [inDays(14), null, 'soon'],
    [inDays(15), null, 'ok'],
    [null, inDays(7), 'soon'],
    [null, inDays(8), 'ok'],
    [inDays(100), inDays(3), 'soon'],
  ])('expires %s, rotates %s: %s', (expiresAt, rotationDueAt, state) => {
    expect(classifyHealth(expiresAt, rotationDueAt, NOW)).toBe(state);
  });
});

describe('byWorst', () => {
  it('puts the vault with the most urgent secret first and keeps the rest in order', () => {
    const vaults = groupByVault([
      secret({ vaultId: 'a', state: 'ok' }),
      secret({ vaultId: 'b', state: 'ok' }),
      secret({ vaultId: 'c', state: 'expired' }),
    ]);
    expect(byWorst(vaults).map((v) => v.id)).toEqual(['c', 'a', 'b']);
  });
});
