import { Fragment, useLayoutEffect, useRef, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link, Navigate, useLocation, useParams } from 'react-router-dom';
import { Database, ShieldCheck, type LucideIcon } from 'lucide-react';
import { AppLayout } from '@/components/AppLayout';
import { ErrorMessage } from '@/components/ErrorMessage';
import { LoadingState } from '@/components/LoadingState';
import { useAuth } from '@/contexts/AuthContext';
import { useCurrentOrganization } from '@/contexts/OrganizationContext';
import { useDocumentTitle } from '@/hooks/use-document-title';
import { ApiRequestError, vaultsApi } from '@/lib/api-client';

interface ProtectedRouteProps {
  children: ReactNode;
}

export const PageLoading = () => (
  <div className="min-h-dvh bg-background flex items-center justify-center">
    <div className="win-panel p-4 text-win-body" role="status">
      Loading...
    </div>
  </div>
);

/** Shown instead of the login page while the server does not answer: the session may be fine. */
export const ServerUnavailable = ({ message }: { message?: string | null }) => (
  <main className="min-h-dvh bg-desktop flex items-center justify-center p-4">
    <div role="status" className="win-border-raised bg-background w-full max-w-[400px]">
      <div className="win-title-bar">
        <h1 className="text-win-section">Vault Console</h1>
      </div>
      <div className="p-4">
        <p className="text-win-body font-semibold">
          {message ? 'Could not restore your session' : 'The server is not answering'}
        </p>
        <p className="text-win-body mt-2">
          {message ??
            'It may be starting or busy. If you were logged in, you still are: this page opens as soon as the server answers.'}
        </p>
      </div>
    </div>
  </main>
);

export const ProtectedRoute = ({ children }: ProtectedRouteProps) => {
  const { isAuthenticated, isLoading, isUnavailable, error } = useAuth();
  const location = useLocation();

  if (isLoading) {
    return isUnavailable ? <ServerUnavailable message={error} /> : <PageLoading />;
  }

  if (!isAuthenticated) {
    return <Navigate to="/login" state={{ from: location }} replace />;
  }

  return <>{children}</>;
};

type TeamRouteProps = ProtectedRouteProps & { title: string; icon: LucideIcon };

const BlockedTeam = ({
  name,
  title,
  icon,
}: Omit<TeamRouteProps, 'children'> & { name: string }) => {
  useDocumentTitle(title);
  const heading = useRef<HTMLHeadingElement>(null);
  useLayoutEffect(() => {
    if (document.activeElement?.id !== 'organization-switcher') heading.current?.focus();
  }, [name]);

  return (
    <AppLayout title={title} icon={icon} wideOrganizationSwitcher>
      <div className="win-border-sunken bg-input p-win-md sm:p-8 text-center">
        <ShieldCheck
          size={32}
          strokeWidth={1}
          className="mx-auto text-muted-foreground mb-2"
          aria-hidden="true"
        />
        <div role="status">
          <h2
            ref={heading}
            tabIndex={-1}
            className="text-win-section mb-1 max-w-md mx-auto break-words"
          >
            {name} requires two-factor login
          </h2>
          <p className="text-win-body text-muted-foreground mb-4 max-w-md mx-auto">
            Set it up for your account to open this team again. Your role has not changed, and your
            other teams are not affected.
          </p>
        </div>
        <Link to="/settings" className="win-button inline-block w-full sm:w-auto">
          Set Up Two-Factor Login
        </Link>
      </div>
    </AppLayout>
  );
};

/** Pages scoped to the switcher's selection. Account routes use ProtectedRoute alone. */
export const TeamRoute = ({ title, icon: Icon, children }: TeamRouteProps) => {
  const { currentOrganization, isLoading, accessKey } = useCurrentOrganization();
  if (isLoading) return <PageLoading />;
  if (currentOrganization?.mfaBlocked) {
    return <BlockedTeam name={currentOrganization.name} title={title} icon={Icon} />;
  }
  return <Fragment key={JSON.stringify([currentOrganization?.id, accessKey])}>{children}</Fragment>;
};

/** A vault link belongs to the vault's own team, independently of the switcher. */
export const VaultTeamRoute = ({ title, children }: Omit<TeamRouteProps, 'icon'>) => {
  const { id = '' } = useParams();
  const { organizations, isLoading, accessKey } = useCurrentOrganization();
  const vaultRoute = useQuery({
    queryKey: ['vault-route', id],
    queryFn: async ({ signal }) => {
      const vault = await vaultsApi.get(id, signal);
      return { id: vault.organizationId, name: vault.organizationName };
    },
    retry: false,
  });
  const team =
    vaultRoute.error instanceof ApiRequestError && vaultRoute.error.code === 'org_mfa_required'
      ? vaultRoute.error.organization
      : undefined;
  const membership = organizations.find((org) => org.id === vaultRoute.data?.id);
  const blocked = team ?? (membership?.mfaBlocked ? membership : undefined);

  if (blocked) return <BlockedTeam name={blocked.name} title={title} icon={Database} />;
  if (isLoading || vaultRoute.isPending) return <PageLoading />;
  if (vaultRoute.error) {
    return (
      <AppLayout title={title} icon={Database}>
        <ErrorMessage
          error={vaultRoute.error}
          action="load this vault"
          onRetry={() => void vaultRoute.refetch()}
          isRetrying={vaultRoute.isFetching}
        />
      </AppLayout>
    );
  }
  return <Fragment key={accessKey}>{children}</Fragment>;
};
