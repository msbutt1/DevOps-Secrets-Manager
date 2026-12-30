import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { QRCodeSVG } from 'qrcode.react';
import { AlertTriangle, ShieldCheck } from 'lucide-react';
import { Button, Input } from '@/components/win95';
import { CopyButton } from '@/components/CopyButton';
import { DialogTitle } from '@/components/DialogTitle';
import { useAuth } from '@/contexts/AuthContext';
import { useDialog } from '@/hooks/use-dialog';
import { authApi } from '@/lib/api-client';
import { downloadText } from '@/lib/download';

type Task = 'enable' | 'disable' | 'replace';

const TITLES: Record<Task, string> = {
  enable: 'Turn On Two-Factor Login',
  disable: 'Turn Off Two-Factor Login',
  replace: 'Replace Recovery Codes',
};

/** The two-factor part of the Security panel: turning it on and off and renewing codes. */
export const TwoFactorSettings = ({ enabled }: { enabled: boolean }) => {
  const [task, setTask] = useState<Task | null>(null);

  return (
    <div className="mt-3 pt-2 border-t border-border space-y-2">
      <div className="flex justify-between items-center text-win-body">
        <span>Two-factor login:</span>
        <span className={enabled ? 'text-success font-semibold' : 'text-muted-foreground'}>
          {enabled ? 'On' : 'Off'}
        </span>
      </div>
      {enabled ? (
        <div className="flex flex-wrap gap-2">
          <Button className="flex-1" onClick={() => setTask('replace')}>
            New Recovery Codes
          </Button>
          <Button className="flex-1" onClick={() => setTask('disable')}>
            Turn Off
          </Button>
        </div>
      ) : (
        <Button className="w-full" onClick={() => setTask('enable')}>
          Turn On Two-Factor Login
        </Button>
      )}
      {/* The dialog keeps its own progress, so it stays open while `enabled` changes under it */}
      {task && <TwoFactorDialog task={task} onClose={() => setTask(null)} />}
    </div>
  );
};

const TwoFactorDialog = ({ task, onClose }: { task: Task; onClose: () => void }) => {
  const { refreshUser } = useAuth();
  const queryClient = useQueryClient();
  const [password, setPassword] = useState('');
  const [code, setCode] = useState('');
  const [setup, setSetup] = useState<{ secret: string; otpauthUri: string } | null>(null);
  const [codes, setCodes] = useState<string[] | null>(null);
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Recovery codes are shown once, so the dialog stays until they are confirmed as saved
  const locked = busy || (codes !== null && !saved);
  const close = () => {
    if (!locked) onClose();
  };
  const ref = useDialog<HTMLDivElement>(true, close);

  const changed = () => {
    setPassword('');
    setCode('');
    refreshUser().catch(() => undefined);
    void queryClient.invalidateQueries({ queryKey: ['sessions'] });
  };

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    setBusy(true);
    try {
      if (task === 'disable') {
        await authApi.mfaDisable(password, code);
        changed();
        onClose();
      } else if (task === 'replace') {
        const result = await authApi.mfaReplaceRecoveryCodes(password, code);
        setCodes(result.recoveryCodes);
        changed();
      } else if (!setup) {
        setSetup(await authApi.mfaSetup(password));
        setPassword('');
      } else {
        const result = await authApi.mfaEnable(code);
        setCodes(result.recoveryCodes);
        setSetup(null);
        changed();
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Something went wrong');
      setCode('');
    } finally {
      setBusy(false);
    }
  };

  const needsPassword = task !== 'enable' || !setup;
  const needsCode = task !== 'enable' || setup !== null;
  const codesText = codes ? `${codes.join('\n')}\n` : '';
  const action = { disable: 'Turn Off', replace: 'Replace Codes', enable: 'Continue' }[task];

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
      <div className="absolute inset-0 bg-foreground/20" onClick={close} />
      <div
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-labelledby="two-factor-title"
        className="relative z-10 win-border-raised bg-background w-full max-w-[400px] max-h-[90vh] overflow-auto animate-win-open"
      >
        <DialogTitle
          id="two-factor-title"
          icon={ShieldCheck}
          title={codes ? 'Your Recovery Codes' : TITLES[task]}
          onClose={close}
          closeDisabled={locked}
        />

        <div className="p-win-md">
          {codes ? (
            <div className="space-y-3">
              <p className="text-win-body">
                Each code logs you in once if you lose your authenticator. They are not shown again.
              </p>
              <ul
                aria-label="Recovery codes"
                className="win-border-sunken bg-input p-2 grid grid-cols-1 min-[360px]:grid-cols-2 gap-1 font-mono text-win-body"
              >
                {codes.map((recoveryCode) => (
                  <li key={recoveryCode}>{recoveryCode}</li>
                ))}
              </ul>
              <div className="flex gap-2">
                <CopyButton value={codesText} label="Copy codes" variant="button" />
                <Button onClick={() => downloadText('vault-console-recovery-codes.txt', codesText)}>
                  Download
                </Button>
              </div>
              <label className="flex min-h-[24px] items-center gap-2 text-win-body">
                <input
                  type="checkbox"
                  checked={saved}
                  onChange={(e) => setSaved(e.target.checked)}
                />
                I saved them somewhere safe
              </label>
              <div className="flex justify-end pt-2 border-t border-border">
                <Button onClick={close} disabled={!saved}>
                  Done
                </Button>
              </div>
            </div>
          ) : (
            <form onSubmit={submit} className="space-y-3">
              {error && (
                <div
                  role="alert"
                  className="win-border-sunken bg-background p-2 flex items-start gap-2"
                >
                  <AlertTriangle
                    size={16}
                    className="text-warning flex-shrink-0 mt-[1px]"
                    strokeWidth={1.5}
                  />
                  <p className="text-win-small text-warning">{error}</p>
                </div>
              )}

              {setup && (
                <>
                  <p className="text-win-body">
                    Scan this with your authenticator app, or type the key into it. Then enter the
                    code it shows.
                  </p>
                  <div className="flex justify-center">
                    <div className="win-border-sunken bg-input p-1">
                      <QRCodeSVG
                        value={setup.otpauthUri}
                        size={176}
                        marginSize={4}
                        title="QR code for your authenticator app"
                      />
                    </div>
                  </div>
                  <div className="flex items-center justify-center gap-2">
                    <code className="font-mono text-win-body">
                      {setup.secret.match(/.{1,4}/g)?.join(' ')}
                    </code>
                    <CopyButton value={setup.secret} label="Copy key" />
                  </div>
                </>
              )}

              {needsPassword && (
                <div>
                  <label htmlFor="mfa-password" className="block text-win-body mb-1">
                    Current Password:
                  </label>
                  <Input
                    id="mfa-password"
                    type="password"
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    required
                    autoFocus
                    autoComplete="current-password"
                    readOnly={busy}
                  />
                </div>
              )}

              {needsCode && (
                <div>
                  <label htmlFor="mfa-code" className="block text-win-body mb-1">
                    {task === 'disable' ? 'Code or recovery code:' : 'Code from your app:'}
                  </label>
                  <Input
                    id="mfa-code"
                    className="font-mono"
                    value={code}
                    onChange={(e) => setCode(e.target.value)}
                    required
                    autoFocus={!needsPassword}
                    inputMode={task === 'disable' ? 'text' : 'numeric'}
                    autoComplete="one-time-code"
                    spellCheck={false}
                    readOnly={busy}
                  />
                </div>
              )}

              {task === 'replace' && (
                <p className="text-win-small text-muted-foreground">
                  Your old recovery codes stop working.
                </p>
              )}
              {task === 'enable' && !setup && (
                <p className="text-win-small text-muted-foreground">
                  You need an authenticator app on your phone or computer. Turning this on signs out
                  your other sessions.
                </p>
              )}

              <div className="flex justify-end gap-2 pt-2 border-t border-border">
                <Button
                  type="submit"
                  disabled={busy || (needsPassword && !password) || (needsCode && !code.trim())}
                >
                  {busy ? 'Working...' : setup ? 'Turn On' : action}
                </Button>
                <Button type="button" onClick={close} disabled={busy}>
                  Cancel
                </Button>
              </div>
            </form>
          )}
        </div>
      </div>
    </div>
  );
};
