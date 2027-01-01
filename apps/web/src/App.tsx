import { Suspense, lazy } from 'react';
import { Toaster } from '@/components/ui/toaster';
import { Toaster as Sonner } from '@/components/ui/sonner';
import { TooltipProvider } from '@/components/ui/tooltip';
import { QueryClientProvider } from '@tanstack/react-query';
import { BrowserRouter, Navigate, Routes, Route } from 'react-router-dom';
import { AuthProvider, useAuth } from '@/contexts/AuthContext';
import { OrganizationProvider } from '@/contexts/OrganizationContext';
import {
  PageLoading,
  ProtectedRoute,
  TeamRoute,
  VaultTeamRoute,
} from '@/components/ProtectedRoute';
import { queryClient } from '@/lib/query-client';
import { NAV_ITEMS } from '@/lib/navigation';
import { DEMO_MODE, DEMO_PATH, PUBLIC_SITE } from '@/lib/site';
import LoginPage from './pages/LoginPage';

// Each page loads when it is first opened. Login stays in the main bundle: it is the way in.
const RegisterPage = lazy(() => import('./pages/RegisterPage'));
const VerifyEmailPage = lazy(() => import('./pages/VerifyEmailPage'));
const InvitePage = lazy(() => import('./pages/InvitePage'));
const ForgotPasswordPage = lazy(() => import('./pages/ForgotPasswordPage'));
const ResetPasswordPage = lazy(() => import('./pages/ResetPasswordPage'));
const LegalPage = lazy(() => import('./pages/LegalPage'));
const LandingPage = lazy(() => import('./pages/LandingPage'));
const DashboardPage = lazy(() => import('./pages/DashboardPage'));
const VaultsListPage = lazy(() => import('./pages/VaultsListPage'));
const VaultPage = lazy(() => import('./pages/VaultPage'));
const AccessPage = lazy(() => import('./pages/AccessPage'));
const AuditPage = lazy(() => import('./pages/AuditPage'));
const SettingsPage = lazy(() => import('./pages/SettingsPage'));
const OrganizationPage = lazy(() => import('./pages/OrganizationPage'));
const NotFound = lazy(() => import('./pages/NotFound'));

/** The dashboard, or on the public site its front page for anyone who is not signed in. */
const Root = () => {
  const { isAuthenticated, isLoading, error } = useAuth();
  // Shown while the session is still being checked: most visitors here have none
  if (PUBLIC_SITE && !DEMO_MODE && !(isLoading && error) && (isLoading || !isAuthenticated))
    return <LandingPage />;
  return (
    <ProtectedRoute>
      <DashboardPage />
    </ProtectedRoute>
  );
};

const teamLayout = (path: string) => {
  const { label, icon } = NAV_ITEMS.find((item) => item.path === path)!;
  return { title: label, icon };
};

const ACCOUNT_PATHS = [
  '/login',
  '/register',
  '/verify-email',
  '/invite',
  '/forgot-password',
  '/reset-password',
];

const App = () => (
  <QueryClientProvider client={queryClient}>
    <TooltipProvider>
      <AuthProvider>
        <OrganizationProvider>
          <Toaster />
          <Sonner />
          <BrowserRouter basename={DEMO_MODE ? DEMO_PATH : undefined}>
            <Suspense fallback={<PageLoading />}>
              <Routes>
                {/* The demo is signed in already and sends no mail: these pages have no use there.
                    Listed first, so they win over the routes below. */}
                {DEMO_MODE &&
                  ACCOUNT_PATHS.map((path) => (
                    <Route key={path} path={path} element={<Navigate to="/" replace />} />
                  ))}
                <Route path="/login" element={<LoginPage />} />
                <Route path="/register" element={<RegisterPage />} />
                <Route path="/verify-email" element={<VerifyEmailPage />} />
                <Route path="/invite" element={<InvitePage />} />
                <Route path="/forgot-password" element={<ForgotPasswordPage />} />
                <Route path="/reset-password" element={<ResetPasswordPage />} />
                {/* One page, reachable under the names people look for */}
                <Route path="/legal" element={<LegalPage />} />
                <Route path="/privacy" element={<LegalPage />} />
                <Route path="/terms" element={<LegalPage />} />
                <Route path="/" element={<Root />} />
                <Route
                  path="/vaults"
                  element={
                    <ProtectedRoute>
                      <TeamRoute {...teamLayout('/vaults')}>
                        <VaultsListPage />
                      </TeamRoute>
                    </ProtectedRoute>
                  }
                />
                <Route
                  path="/vaults/:id"
                  element={
                    <ProtectedRoute>
                      <VaultTeamRoute title="Vault">
                        <VaultPage />
                      </VaultTeamRoute>
                    </ProtectedRoute>
                  }
                />
                <Route
                  path="/vaults/:id/access"
                  element={
                    <ProtectedRoute>
                      <VaultTeamRoute title="Access">
                        <AccessPage />
                      </VaultTeamRoute>
                    </ProtectedRoute>
                  }
                />
                <Route
                  path="/audit"
                  element={
                    <ProtectedRoute>
                      <TeamRoute {...teamLayout('/audit')}>
                        <AuditPage />
                      </TeamRoute>
                    </ProtectedRoute>
                  }
                />
                <Route
                  path="/organization"
                  element={
                    <ProtectedRoute>
                      <TeamRoute {...teamLayout('/organization')}>
                        <OrganizationPage />
                      </TeamRoute>
                    </ProtectedRoute>
                  }
                />
                <Route
                  path="/settings"
                  element={
                    <ProtectedRoute>
                      <SettingsPage />
                    </ProtectedRoute>
                  }
                />
                <Route path="*" element={<NotFound />} />
              </Routes>
            </Suspense>
          </BrowserRouter>
        </OrganizationProvider>
      </AuthProvider>
    </TooltipProvider>
  </QueryClientProvider>
);

export default App;
