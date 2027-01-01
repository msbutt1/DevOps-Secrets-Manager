import type { Organization, OrganizationRole } from '@/types/api';

/** Prefers accessible teams, then the team with the most vaults. */
export const pickDefaultOrganization = (organizations: Organization[]): Organization | null =>
  organizations.reduce<Organization | null>((best, org) => {
    if (!best) return org;
    if (!!best.mfaBlocked !== !!org.mfaBlocked) return org.mfaBlocked ? best : org;
    return (org.vaultCount ?? 0) > (best.vaultCount ?? 0) ? org : best;
  }, null);

/** Organization roles that may create vaults (mirrors policy.ActionOrgVaultCreate in the API). */
export const canCreateVaults = (role: OrganizationRole | undefined) =>
  role === 'owner' || role === 'admin' || role === 'developer';
