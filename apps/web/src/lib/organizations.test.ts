import { canCreateVaults, pickDefaultOrganization } from './organizations';
import type { Organization } from '@/types/api';

const org = (id: string, vaultCount: number): Organization => ({
  id,
  name: id,
  role: 'developer',
  requireMfa: false,
  mfaBlocked: false,
  memberCount: 1,
  vaultCount,
  createdAt: '2026-01-01T00:00:00Z',
  updatedAt: '2026-01-01T00:00:00Z',
});

describe('pickDefaultOrganization', () => {
  it('prefers the organization with the most vaults, keeping the first on ties', () => {
    expect(pickDefaultOrganization([])).toBeNull();
    expect(pickDefaultOrganization([org('personal', 0), org('team', 4)])?.id).toBe('team');
    expect(pickDefaultOrganization([org('a', 2), org('b', 2)])?.id).toBe('a');
  });

  it('uses an accessible team first and accepts a blocked membership with no count', () => {
    const blocked: Organization = {
      id: 'blocked',
      name: 'Blocked',
      role: 'owner',
      requireMfa: true,
      mfaBlocked: true,
    };
    expect(pickDefaultOrganization([blocked, org('personal', 0)])?.id).toBe('personal');
    expect(pickDefaultOrganization([blocked])).toBe(blocked);
  });
});

describe('canCreateVaults', () => {
  it('allows owners, admins and developers', () => {
    expect(['owner', 'admin', 'developer'].every((r) => canCreateVaults(r as never))).toBe(true);
    expect(canCreateVaults('oncall')).toBe(false);
    expect(canCreateVaults('viewer')).toBe(false);
    expect(canCreateVaults(undefined)).toBe(false);
  });
});
