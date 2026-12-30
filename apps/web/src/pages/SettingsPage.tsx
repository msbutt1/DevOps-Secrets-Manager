import { DialogTitle } from '@/components/DialogTitle';
import { CopyButton } from '@/components/CopyButton';
import { NAV_ITEMS } from '@/lib/navigation';
import { useCallback, useState } from 'react';
import { useDialog } from '@/hooks/use-dialog';
import { useAuth } from '@/contexts/AuthContext';
import { AppLayout } from '@/components/AppLayout';
import { Panel, Button, Input } from '@/components/win95';
import { User, Shield, Building, AlertTriangle, Check } from 'lucide-react';
import { authApi } from '@/lib/api-client';
import { passwordProblem } from '@/lib/password';
import { PasswordStrengthHint } from '@/components/PasswordStrengthHint';
import { InviteMemberDialog } from '@/components/InviteMemberDialog';
import { SessionsPanel } from '@/components/SessionsPanel';
import { TwoFactorSettings } from '@/components/TwoFactorSettings';
import type { UserOrganization } from '@/types/api';
import { useDocumentTitle } from '@/hooks/use-document-title';

export const SettingsPage = () => {
  useDocumentTitle('Settings');
  const { user } = useAuth();
  const [showPasswordDialog, setShowPasswordDialog] = useState(false);
  const [inviteOrg, setInviteOrg] = useState<UserOrganization | null>(null);
  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [isSubmitting, setIsSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [success, setSuccess] = useState(false);

  const personal = user ? [user.email, user.name] : [];

  const handleChangePassword = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);

    if (newPassword !== confirmPassword) {
      setError('New passwords do not match');
      return;
    }

    const problem = passwordProblem(newPassword, personal);
    if (problem) {
      setError(problem);
      return;
    }

    setIsSubmitting(true);
    try {
      await authApi.changePassword({ currentPassword, newPassword });
      setSuccess(true);
      setCurrentPassword('');
      setNewPassword('');
      setConfirmPassword('');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to change password');
    } finally {
      setIsSubmitting(false);
    }
  };

  const closeDialog = useCallback(() => {
    if (isSubmitting) return;
    setShowPasswordDialog(false);
    setCurrentPassword('');
    setNewPassword('');
    setConfirmPassword('');
    setError(null);
    setSuccess(false);
  }, [isSubmitting]);
  const passwordDialogRef = useDialog<HTMLDivElement>(showPasswordDialog, closeDialog);

  const formatDate = (dateStr?: string) => {
    if (!dateStr) return 'N/A';
    return new Date(dateStr).toLocaleDateString('en-US', {
      year: 'numeric',
      month: 'long',
      day: 'numeric',
    });
  };

  return (
    <AppLayout
      title="Settings"
      icon={NAV_ITEMS.find((item) => item.path === '/settings')!.icon}
      description="Your profile, password and signed-in sessions"
    >
      <div className="space-y-win-sm">
        <div className="grid grid-cols-1 lg:grid-cols-2 gap-win-sm">
          {/* Profile Panel */}
          <div className="min-w-0">
            <Panel className="h-full">
              <div className="flex items-center gap-2 mb-3">
                <User size={14} strokeWidth={1.5} />
                <h2 className="text-win-section font-semibold">Profile Information</h2>
              </div>

              <div className="space-y-3">
                <div className="border-b border-border/50 pb-2 last:border-b-0 last:pb-0">
                  <div className="text-win-small text-muted-foreground mb-1">Name</div>
                  <div className="text-win-body font-semibold">{user?.name || 'N/A'}</div>
                </div>

                <div className="border-b border-border/50 pb-2 last:border-b-0 last:pb-0">
                  <div className="text-win-small text-muted-foreground mb-1">Email Address</div>
                  <div className="text-win-body">{user?.email || 'N/A'}</div>
                </div>

                <div className="border-b border-border/50 pb-2 last:border-b-0 last:pb-0">
                  <div className="text-win-small text-muted-foreground mb-1">Account Created</div>
                  <div className="text-win-body">{formatDate(user?.createdAt)}</div>
                </div>
                <div className="border-b border-border/50 pb-2 last:border-b-0 last:pb-0">
                  <div className="text-win-small text-muted-foreground mb-1">User ID</div>
                  <div className="flex items-center gap-2">
                    <div className="font-mono text-win-body break-all">{user?.id || 'N/A'}</div>
                    {user?.id && <CopyButton value={user.id} label="Copy user ID" />}
                  </div>
                </div>
              </div>
            </Panel>
          </div>

          {/* Security & Organizations */}
          <div className="min-w-0 flex flex-col gap-win-sm">
            {/* Security Panel */}
            <Panel>
              <div className="flex items-center gap-2 mb-3">
                <Shield size={14} strokeWidth={1.5} />
                <h2 className="text-win-section font-semibold">Security</h2>
              </div>

              <div className="space-y-2 text-win-body">
                <div className="flex justify-between items-center">
                  <span>Session Status:</span>
                  <span className="text-success font-semibold">Active</span>
                </div>
                <div className="flex justify-between items-center">
                  <span>Sign-in method:</span>
                  <span className="text-muted-foreground">
                    {user?.mfaEnabled ? 'Email, password and code' : 'Email and password'}
                  </span>
                </div>
              </div>

              {/* An older API does not say, and has no two-factor endpoints */}
              {user?.mfaEnabled !== undefined && <TwoFactorSettings enabled={user.mfaEnabled} />}

              <div className="mt-3 pt-2 border-t border-border">
                <Button className="w-full" onClick={() => setShowPasswordDialog(true)}>
                  Change Password
                </Button>
              </div>
            </Panel>

            {/* Organizations Panel */}
            <Panel className="flex-1">
              <div className="flex items-center gap-2 mb-3">
                <Building size={14} strokeWidth={1.5} />
                <h2 className="text-win-section font-semibold">Organizations</h2>
              </div>

              <div className="win-border-sunken bg-input">
                {user?.organizations && user.organizations.length > 0 ? (
                  user.organizations.map((org, idx) => (
                    <div
                      key={org.id}
                      className={`px-2 py-1 border-b border-border/50 ${
                        idx % 2 === 1 ? 'bg-secondary/40' : ''
                      }`}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <div>
                          <div className="text-win-body font-semibold">{org.name}</div>
                          <div className="text-win-small text-muted-foreground">
                            Role: {org.role}
                          </div>
                        </div>
                        {(org.role === 'owner' || org.role === 'admin') && (
                          <Button
                            className="!min-w-0 !px-2 !py-[2px] text-win-small"
                            onClick={() => setInviteOrg(org)}
                          >
                            Invite
                          </Button>
                        )}
                      </div>
                    </div>
                  ))
                ) : (
                  <div className="px-2 py-2 text-win-body text-muted-foreground text-center">
                    No organizations
                  </div>
                )}
              </div>
            </Panel>
          </div>
        </div>

        <SessionsPanel />
      </div>

      {/* Change Password Dialog */}
      {showPasswordDialog && (
        <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
          <div className="absolute inset-0 bg-foreground/20" onClick={closeDialog} />
          <div
            ref={passwordDialogRef}
            role="dialog"
            aria-modal="true"
            aria-labelledby="password-title"
            className="relative z-10 win-border-raised bg-background w-full max-w-[400px] max-h-[90vh] overflow-auto animate-win-open"
          >
            <DialogTitle
              id="password-title"
              icon={Shield}
              title="Change Password"
              onClose={closeDialog}
              closeDisabled={isSubmitting}
            />

            <div className="p-win-md">
              {success ? (
                <>
                  <div role="status" className="flex items-center gap-3 py-4">
                    <Check size={24} className="text-success" strokeWidth={1.5} />
                    <div>
                      <p className="text-win-body">Password changed.</p>
                      <p className="text-win-small text-muted-foreground">
                        Your other sessions have been signed out.
                      </p>
                    </div>
                  </div>
                  <div className="flex justify-end gap-2 pt-2 border-t border-border">
                    <Button autoFocus onClick={closeDialog}>
                      Close
                    </Button>
                  </div>
                </>
              ) : (
                <form onSubmit={handleChangePassword} className="space-y-3">
                  {error && (
                    <div className="win-border-sunken bg-background p-2 flex items-start gap-2">
                      <AlertTriangle
                        size={16}
                        className="text-warning flex-shrink-0 mt-[1px]"
                        strokeWidth={1.5}
                      />
                      <p className="text-win-small text-warning">{error}</p>
                    </div>
                  )}

                  <div>
                    <label htmlFor="currentPassword" className="block text-win-body mb-1">
                      Current Password:
                    </label>
                    <Input
                      id="currentPassword"
                      type="password"
                      value={currentPassword}
                      onChange={(e) => setCurrentPassword(e.target.value)}
                      required
                      autoComplete="current-password"
                      disabled={isSubmitting}
                    />
                  </div>

                  <div>
                    <label htmlFor="newPassword" className="block text-win-body mb-1">
                      New Password:
                    </label>
                    <Input
                      id="newPassword"
                      type="password"
                      value={newPassword}
                      onChange={(e) => setNewPassword(e.target.value)}
                      required
                      disabled={isSubmitting}
                      autoComplete="new-password"
                      aria-describedby="new-password-hint"
                    />
                    <PasswordStrengthHint
                      id="new-password-hint"
                      password={newPassword}
                      personal={personal}
                    />
                  </div>

                  <div>
                    <label htmlFor="confirmPassword" className="block text-win-body mb-1">
                      Confirm New Password:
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

                  <div className="flex justify-end gap-2 pt-2 border-t border-border">
                    <Button
                      type="submit"
                      disabled={isSubmitting || !currentPassword || !newPassword}
                    >
                      {isSubmitting ? 'Changing...' : 'Change Password'}
                    </Button>
                    <Button type="button" onClick={closeDialog} disabled={isSubmitting}>
                      Cancel
                    </Button>
                  </div>
                </form>
              )}
            </div>
          </div>
        </div>
      )}
      {inviteOrg && (
        <InviteMemberDialog
          isOpen
          organizationId={inviteOrg.id}
          organizationName={inviteOrg.name}
          inviterRole={inviteOrg.role}
          onClose={() => setInviteOrg(null)}
        />
      )}
    </AppLayout>
  );
};

export default SettingsPage;
