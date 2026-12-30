import { useState } from 'react';
import { Link, useNavigate, useLocation } from 'react-router-dom';
import { useAuth } from '@/contexts/AuthContext';
import { Button, Input, Panel } from '@/components/win95';
import { Shield, AlertTriangle } from 'lucide-react';
import { ApiRequestError } from '@/lib/api-client';
import { ResendVerificationButton } from '@/components/ResendVerificationButton';
import { SignedOutFrame } from '@/components/SignedOutFrame';
import { useDocumentTitle } from '@/hooks/use-document-title';

export const LoginPage = () => {
  useDocumentTitle('Log in');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [isSubmitting, setIsSubmitting] = useState(false);
  const [needsVerification, setNeedsVerification] = useState(false);
  // Set once the API has accepted the password and wants a two-factor code. The password stays
  // only in this component's memory until then.
  const [askCode, setAskCode] = useState(false);
  const [useRecoveryCode, setUseRecoveryCode] = useState(false);
  const [code, setCode] = useState('');
  const { login, error, clearError } = useAuth();
  const navigate = useNavigate();
  const location = useLocation();

  // Return to the page that required login, including its query string (e.g. an invite token)
  const fromLocation = (location.state as { from?: { pathname: string; search?: string } })?.from;
  const from = fromLocation ? `${fromLocation.pathname}${fromLocation.search ?? ''}` : '/';

  const startOver = () => {
    setAskCode(false);
    setUseRecoveryCode(false);
    setCode('');
    setPassword('');
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    clearError();
    setNeedsVerification(false);
    setIsSubmitting(true);

    try {
      await login(askCode ? { email, password, code } : { email, password });
      navigate(from, { replace: true });
    } catch (err) {
      const failure = err instanceof ApiRequestError ? err.code : undefined;
      if (failure === 'mfa_required') {
        clearError();
        setAskCode(true);
      }
      // The password no longer works (changed meanwhile), so ask for it again
      if (askCode && failure === 'invalid_credentials') startOver();
      setCode('');
      // The message is shown by AuthContext; unverified accounts also get a resend option
      setNeedsVerification(failure === 'email_not_verified');
    } finally {
      setIsSubmitting(false);
    }
  };

  return (
    <SignedOutFrame>
      <div className="win-border-raised bg-background w-full">
        {/* Title Bar */}
        <div className="win-title-bar">
          <div className="flex items-center gap-2">
            <Shield size={14} strokeWidth={1.5} />
            <h1>Vault Console: Log In</h1>
          </div>
        </div>

        {/* Content */}
        <div className="p-win-md">
          <Panel className="mb-3">
            <p className="text-win-body mb-2">
              {askCode
                ? `Enter a code to finish logging in as ${email}.`
                : 'Log in to see your vaults.'}
            </p>
            <p className="text-win-small text-muted-foreground">All access attempts are logged.</p>
          </Panel>

          {/* Error Display */}
          {error && (
            <div
              role="alert"
              className="win-border-sunken bg-background mb-3 p-2 flex items-start gap-2"
            >
              <AlertTriangle
                size={16}
                className="text-warning flex-shrink-0 mt-[1px]"
                strokeWidth={1.5}
              />
              <div>
                <p className="text-win-body text-warning font-semibold">Could not log in</p>
                <p className="text-win-small">{error}</p>
                {needsVerification && (
                  <div className="mt-2">
                    <ResendVerificationButton email={email} />
                  </div>
                )}
              </div>
            </div>
          )}

          {/* The two-factor code, for accounts that need one, else the login form */}
          {askCode ? (
            <form onSubmit={handleSubmit} className="space-y-3">
              <div>
                <label htmlFor="code" className="block text-win-body mb-1">
                  {useRecoveryCode ? 'Recovery code:' : 'Code from your authenticator app:'}
                </label>
                <Input
                  key={useRecoveryCode ? 'recovery' : 'totp'}
                  id="code"
                  className="font-mono"
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                  required
                  autoFocus
                  inputMode={useRecoveryCode ? 'text' : 'numeric'}
                  autoComplete={useRecoveryCode ? 'off' : 'one-time-code'}
                  spellCheck={false}
                  // Read-only, not disabled, so focus stays here after a wrong code
                  readOnly={isSubmitting}
                />
                <button
                  type="button"
                  className="inline-flex min-h-[24px] items-center mt-1 text-win-small text-info hover:underline"
                  onClick={() => {
                    setUseRecoveryCode(!useRecoveryCode);
                    setCode('');
                    clearError();
                  }}
                >
                  {useRecoveryCode ? 'Use the authenticator app' : 'Use a recovery code'}
                </button>
              </div>

              <div className="flex justify-between items-center gap-2 pt-2 border-t border-border">
                <Button
                  type="button"
                  onClick={() => {
                    startOver();
                    clearError();
                  }}
                  disabled={isSubmitting}
                >
                  Back
                </Button>
                <Button type="submit" disabled={isSubmitting || !code.trim()}>
                  {isSubmitting ? 'Logging in...' : 'Login'}
                </Button>
              </div>
            </form>
          ) : (
            <form onSubmit={handleSubmit} className="space-y-3">
              <div>
                <label htmlFor="email" className="block text-win-body mb-1">
                  Email:
                </label>
                <Input
                  id="email"
                  type="email"
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                  required
                  autoComplete="email"
                  disabled={isSubmitting}
                />
              </div>

              <div>
                <label htmlFor="password" className="block text-win-body mb-1">
                  Password:
                </label>
                <Input
                  id="password"
                  type="password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  required
                  autoComplete="current-password"
                  disabled={isSubmitting}
                />
                <Link
                  to="/forgot-password"
                  className="inline-flex min-h-[24px] items-center mt-1 text-win-small text-info hover:underline"
                >
                  Forgot password?
                </Link>
              </div>

              <div className="flex justify-between items-center gap-2 pt-2 border-t border-border">
                <Link
                  to="/register"
                  className="inline-flex min-h-[24px] items-center text-win-small text-info hover:underline"
                >
                  Create an account
                </Link>
                <Button type="submit" disabled={isSubmitting || !email || !password}>
                  {isSubmitting ? 'Logging in...' : 'Login'}
                </Button>
              </div>
            </form>
          )}
        </div>

        {/* Status Bar */}
        <div className="border-t border-border bg-background-secondary min-h-[26px] flex items-center px-2">
          <Link
            to="/legal"
            className="inline-flex min-h-[24px] items-center text-win-small text-info hover:underline"
          >
            Privacy and terms
          </Link>
        </div>
      </div>
    </SignedOutFrame>
  );
};

export default LoginPage;
