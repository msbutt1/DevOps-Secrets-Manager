import { ReactNode } from 'react';
import { Navigate, useLocation } from 'react-router-dom';
import { useAuth } from '@/contexts/AuthContext';
import { Button } from '@/components/win95';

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
export const ServerUnavailable = () => (
  <main className="min-h-dvh bg-desktop flex items-center justify-center p-4">
    <div role="status" className="win-border-raised bg-background w-full max-w-[400px]">
      <div className="win-title-bar">
        <h1 className="text-win-section">Vault Console</h1>
      </div>
      <div className="p-4">
        <p className="text-win-body font-semibold">The server is not answering</p>
        <p className="text-win-body mt-2">
          It may be starting or busy. If you were logged in, you still are: this page opens as soon
          as the server answers.
        </p>
        <div className="flex justify-end pt-3 mt-3 border-t border-border">
          <Button onClick={() => window.location.reload()}>Try Now</Button>
        </div>
      </div>
    </div>
  </main>
);

export const ProtectedRoute = ({ children }: ProtectedRouteProps) => {
  const { isAuthenticated, isLoading, isUnavailable } = useAuth();
  const location = useLocation();

  if (isLoading) {
    return isUnavailable ? <ServerUnavailable /> : <PageLoading />;
  }

  if (!isAuthenticated) {
    return <Navigate to="/login" state={{ from: location }} replace />;
  }

  return <>{children}</>;
};
