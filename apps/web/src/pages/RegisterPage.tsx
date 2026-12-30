import { useEffect, useState } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useAuth } from '@/contexts/AuthContext';
import { Button, Input, Panel } from '@/components/win95';
import { Shield, AlertTriangle, Check } from 'lucide-react';
import { authApi, invitesApi } from '@/lib/api-client';
import { passwordProblem } from '@/lib/password';
import { PasswordStrengthHint } from '@/components/PasswordStrengthHint';
import { ResendVerificationButton } from '@/components/ResendVerificationButton';
import { SignedOutFrame } from '@/components/SignedOutFrame';
import { useDocumentTitle } from '@/hooks/use-document-title';

export const RegisterPage = () => {
  useDocumentTitle('Create an account');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [name, setName] = useState('');
  const [isSubmitting, setIsSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [success, setSuccess] = useState(false);
  const navigate = useNavigate();
  const { login } = useAuth();

  // Registering from an invitation link: the email is fixed to the invited address
  const [searchParams] = useSearchParams();
  const inviteToken = searchParams.get('invite') ?? '';
  const { data: invite, error: inviteError } = useQuery({
    queryKey: ['invite-lookup', inviteToken],
    queryFn: () => invitesApi.lookup(inviteToken),
    enabled: !!inviteToken,
    retry: false,
  });
  useEffect(() => {
    if (invite) setEmail(invite.email);
  }, [invite]);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);

    if (password !== confirmPassword) {
      setError('Passwords do not match');
      return;
    }

    const problem = passwordProblem(password, [email, name]);
    if (problem) {
      setError(problem);
      return;
    }

    setIsSubmitting(true);

    try {
      const result = await authApi.register({
        email,
        password,
        name,
        ...(inviteToken ? { inviteToken } : {}),
      });
      if (!result.verificationRequired) {
        // Invited accounts are verified by the invitation; sign in and go straight to the team
        await login({ email, password });
        navigate('/', { replace: true });
        return;
      }
      setSuccess(true);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Registration failed');
    } finally {
      setIsSubmitting(false);
    }
  };

  if (success) {
    return (
      <SignedOutFrame>
        <div className="win-border-raised bg-background w-full">
          <div className="win-title-bar">
            <div className="flex items-center gap-2">
              <Shield size={14} strokeWidth={1.5} />
              <h1>Vault Console: Registration Complete</h1>
            </div>
          </div>

          <div className="p-win-md">
            <Panel className="mb-3">
              <div className="flex items-start gap-3">
                <Check size={24} className="text-success flex-shrink-0" strokeWidth={1.5} />
                <div>
                  <p className="text-win-body font-semibold mb-2">Registration Successful!</p>
                  <p className="text-win-body mb-2">
                    We've sent a verification email to <strong>{email}</strong>.
                  </p>
                  <p className="text-win-small text-muted-foreground">
                    Please check your inbox and click the verification link to activate your
                    account. The link expires in 24 hours.
                  </p>
                </div>
              </div>
            </Panel>

            <div className="flex justify-between items-start gap-2 pt-2 border-t border-border">
              <ResendVerificationButton email={email} />
              <Button onClick={() => navigate('/login')}>Go to Login</Button>
            </div>
          </div>

          <div className="border-t border-border bg-background-secondary min-h-[26px] flex items-center px-2">
            <span className="text-win-small text-muted-foreground">
              Check your email to continue
            </span>
          </div>
        </div>
      </SignedOutFrame>
    );
  }

  return (
    <SignedOutFrame>
      <div className="win-border-raised bg-background w-full">
        {/* Title Bar */}
        <div className="win-title-bar">
          <div className="flex items-center gap-2">
            <Shield size={14} strokeWidth={1.5} />
            <h1>Vault Console: Register</h1>
          </div>
        </div>

        {/* Content */}
        <div className="p-win-md">
          <Panel className="mb-3">
            {invite ? (
              <p className="text-win-body">
                Create your account to join <strong>{invite.organizationName}</strong> as{' '}
                <strong>{invite.role}</strong>.
              </p>
            ) : (
              <>
                <p className="text-win-body mb-2">
                  Create an account to access the secrets management console.
                </p>
                <p className="text-win-small text-muted-foreground">
                  Email verification is required.
                </p>
              </>
            )}
            {inviteError && (
              <p className="text-win-small text-warning mt-1">
                This invitation is invalid, expired or already used. You can still register without
                it.
              </p>
            )}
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
                <p className="text-win-body text-warning font-semibold">Registration Failed</p>
                <p className="text-win-small">{error}</p>
              </div>
            </div>
          )}

          {/* Register Form */}
          <form onSubmit={handleSubmit} className="space-y-3">
            <div>
              <label htmlFor="name" className="block text-win-body mb-1">
                Full Name:
              </label>
              <Input
                id="name"
                type="text"
                value={name}
                onChange={(e) => setName(e.target.value)}
                required
                autoComplete="name"
                disabled={isSubmitting}
              />
            </div>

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
                readOnly={!!invite}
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
                autoComplete="new-password"
                disabled={isSubmitting}
                aria-describedby="password-hint"
              />
              <PasswordStrengthHint
                id="password-hint"
                password={password}
                personal={[email, name]}
              />
            </div>

            <div>
              <label htmlFor="confirmPassword" className="block text-win-body mb-1">
                Confirm Password:
              </label>
              <Input
                id="confirmPassword"
                type="password"
                value={confirmPassword}
                onChange={(e) => setConfirmPassword(e.target.value)}
                required
                autoComplete="new-password"
                disabled={isSubmitting}
              />
            </div>

            <p className="text-win-small pt-2">
              By registering you accept the{' '}
              {/* Underlined at rest, not only on hover: a link inside a sentence cannot rely
                  on colour alone to be distinguishable (WCAG 1.4.1) */}
              <Link to="/legal" className="text-info underline">
                privacy notice and terms
              </Link>
              . In short: this is a personal project, the operator can decrypt what you store, and
              secret names are not encrypted.
            </p>

            <div className="flex justify-between items-center gap-2 pt-2 border-t border-border">
              <Link
                to="/login"
                className="inline-flex min-h-[24px] items-center text-win-small text-info hover:underline"
              >
                Already have an account?
              </Link>
              <Button type="submit" disabled={isSubmitting || !email || !password || !name}>
                {isSubmitting ? 'Creating Account...' : 'Register'}
              </Button>
            </div>
          </form>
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

export default RegisterPage;
