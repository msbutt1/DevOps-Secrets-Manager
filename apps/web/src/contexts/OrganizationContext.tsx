import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  ReactNode,
} from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useAuth } from '@/contexts/AuthContext';
import { orgKeys, useOrganizations } from '@/hooks/use-organizations';
import { onOrganizationBlocked } from '@/lib/api-client';
import { pickDefaultOrganization } from '@/lib/organizations';
import { dropTeamQueries } from '@/lib/query-client';
import type { Organization } from '@/types/api';

interface OrganizationContextType {
  organizations: Organization[];
  /** The organization org-level pages (dashboard, vaults, audit, members) are scoped to */
  currentOrganization: Organization | null;
  setCurrentOrganizationId: (id: string, restoreFocus?: boolean) => void;
  takeSwitcherFocus: () => boolean;
  accessKey: string;
  isLoading: boolean;
}

const OrganizationContext = createContext<OrganizationContextType | null>(null);

const storageKey = (userId: string) => `dsm.currentOrganization.${userId}`;

// Browser storage can be unavailable (private windows, blocked site data); the choice is a
// convenience, so failures are ignored.
const readChoice = (userId: string) => {
  try {
    return window.localStorage.getItem(storageKey(userId));
  } catch {
    return null;
  }
};
const saveChoice = (userId: string, orgId: string) => {
  try {
    window.localStorage.setItem(storageKey(userId), orgId);
  } catch {
    // ignore
  }
};

export const OrganizationProvider = ({ children }: { children: ReactNode }) => {
  const { user, isAuthenticated } = useAuth();
  const { data: organizations = [], isLoading } = useOrganizations(isAuthenticated);
  const client = useQueryClient();
  const [selection, setSelection] = useState<{ userId: string; id: string }>();
  const switcherFocus = useRef(false);
  const previousEnrollment = useRef<boolean>();
  const userId = user?.id;
  const savedId = useMemo(() => (userId ? readChoice(userId) : null), [userId]);
  const selectedId = selection && selection.userId === userId ? selection.id : savedId;

  useEffect(() => {
    if (!isAuthenticated) return;
    return onOrganizationBlocked(({ id, name }) => {
      const organizations = client.getQueryData<Organization[]>(orgKeys.list());
      const membership = organizations?.find((org) => org.id === id);
      if (membership?.mfaBlocked) return;

      void client.cancelQueries({ queryKey: orgKeys.list() });
      dropTeamQueries(client);
      if (membership) {
        client.setQueryData<Organization[]>(
          orgKeys.list(),
          organizations?.map((org) =>
            org.id === id
              ? { id, name, role: membership.role, requireMfa: true, mfaBlocked: true }
              : org,
          ),
        );
      }
      void client.invalidateQueries({ queryKey: orgKeys.list() });
    });
  }, [client, isAuthenticated]);

  const mfaEnabled = user?.mfaEnabled;
  useEffect(() => {
    const previous = previousEnrollment.current;
    previousEnrollment.current = mfaEnabled;
    if (previous === undefined || mfaEnabled === undefined || previous === mfaEnabled) return;

    if (!mfaEnabled) {
      void client.cancelQueries({ queryKey: orgKeys.list() });
      dropTeamQueries(client);
      client.setQueryData<Organization[]>(orgKeys.list(), (organizations) =>
        organizations?.map((org) => {
          const { id, name, role, requireMfa } = org;
          return requireMfa ? { id, name, role, requireMfa, mfaBlocked: true } : org;
        }),
      );
    }
    void client.invalidateQueries({ queryKey: orgKeys.list() });
    void client.invalidateQueries({ queryKey: ['vault-route'] });
  }, [client, mfaEnabled]);

  const currentOrganization = useMemo(
    () => organizations.find((o) => o.id === selectedId) ?? pickDefaultOrganization(organizations),
    [organizations, selectedId],
  );

  const setCurrentOrganizationId = useCallback(
    (id: string, restoreFocus = false) => {
      switcherFocus.current = restoreFocus;
      if (userId) {
        setSelection({ userId, id });
        saveChoice(userId, id);
      }
    },
    [userId],
  );

  const takeSwitcherFocus = useCallback(() => {
    const restore = switcherFocus.current;
    switcherFocus.current = false;
    return restore;
  }, []);
  const accessKey = JSON.stringify(
    organizations
      .filter((org) => org.mfaBlocked)
      .map((org) => org.id)
      .sort(),
  );

  return (
    <OrganizationContext.Provider
      value={{
        organizations,
        currentOrganization,
        setCurrentOrganizationId,
        takeSwitcherFocus,
        accessKey,
        isLoading,
      }}
    >
      {children}
    </OrganizationContext.Provider>
  );
};

export const useCurrentOrganization = () => {
  const context = useContext(OrganizationContext);
  if (!context) {
    throw new Error('useCurrentOrganization must be used within OrganizationProvider');
  }
  return context;
};
