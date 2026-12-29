import { useState, useEffect, useCallback, useRef } from 'react';
import type { CSSProperties } from 'react';
import { useDialog } from '@/hooks/use-dialog';
import { Button, Panel } from '@/components/win95';
import { Eye, Copy, Check, AlertTriangle } from 'lucide-react';
import { expiryStatus } from '@/lib/expiry';

interface RevealSecretDialogProps {
  isOpen: boolean;
  secretName: string;
  secretValue: string | null;
  /** Seconds to show the value before hiding it, as returned by the API */
  expiresIn?: number;
  /** The secret's own expiry date; expired values can still be revealed, with a warning */
  expiresAt?: string | null;
  isLoading?: boolean;
  onClose: () => void;
  onReveal: () => void;
}

export const RevealSecretDialog = ({
  isOpen,
  secretName,
  secretValue,
  expiresIn = 30,
  expiresAt,
  isLoading = false,
  onClose,
  onReveal,
}: RevealSecretDialogProps) => {
  const dialogRef = useDialog<HTMLDivElement>(isOpen, onClose);
  const [copied, setCopied] = useState(false);
  const [countdown, setCountdown] = useState(expiresIn);
  const [hasRevealed, setHasRevealed] = useState(false);

  // Reset state when dialog opens
  useEffect(() => {
    if (isOpen) {
      setCopied(false);
      setCountdown(expiresIn);
      setHasRevealed(false);
    }
  }, [isOpen, expiresIn]);

  const close = useRef(onClose);
  close.current = onClose;

  // Countdown timer when secret is revealed
  useEffect(() => {
    if (!secretValue || !isOpen) return;

    setHasRevealed(true);
    setCountdown(expiresIn);
    // Counted from a fixed deadline: browsers slow timers down in background tabs, and counting
    // ticks there would leave the value on screen for many times longer than promised
    const deadline = Date.now() + expiresIn * 1000;
    const check = () => {
      const remaining = Math.ceil((deadline - Date.now()) / 1000);
      setCountdown(Math.max(remaining, 0));
      if (remaining <= 0) close.current();
    };
    const timer = setInterval(check, 1000);
    document.addEventListener('visibilitychange', check);

    return () => {
      clearInterval(timer);
      document.removeEventListener('visibilitychange', check);
    };
  }, [secretValue, isOpen, expiresIn]);

  const handleCopy = useCallback(async () => {
    if (!secretValue) return;

    try {
      await navigator.clipboard.writeText(secretValue);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch (err) {
      console.error('Failed to copy:', err);
    }
  }, [secretValue]);

  if (!isOpen) return null;

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
      {/* Backdrop */}
      <div className="absolute inset-0 bg-foreground/20" onClick={onClose} />

      {/* Dialog */}
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby="reveal-title"
        className="relative z-10 win-border-raised bg-background w-full max-w-[480px] max-h-[90vh] overflow-auto animate-win-open"
      >
        {/* Title Bar */}
        <div
          className={`win-title-bar ${hasRevealed && secretValue ? 'drain' : ''}`}
          style={{ '--drain-seconds': `${expiresIn}s` } as CSSProperties}
        >
          <div className="flex items-center gap-2">
            <Eye size={14} />
            <span id="reveal-title">Reveal Secret</span>
          </div>
        </div>

        {/* Content */}
        <div className="p-3 space-y-3">
          {/* Warning Panel */}
          <Panel className="flex items-start gap-2 !p-2 border-warning">
            <AlertTriangle
              size={14}
              className="text-warning flex-shrink-0 mt-[2px]"
              strokeWidth={1.5}
            />
            <div className="text-win-small">
              <strong>Security Notice:</strong> This action is logged for audit purposes. The secret
              value will be hidden automatically after {expiresIn} seconds.
            </div>
          </Panel>

          {expiryStatus(expiresAt).state === 'expired' && (
            <Panel className="flex items-start gap-2 !p-2">
              <AlertTriangle
                size={14}
                className="text-destructive flex-shrink-0 mt-[2px]"
                strokeWidth={1.5}
              />
              <div className="text-win-small" role="alert">
                <strong>Expired:</strong> this value expired on{' '}
                {new Date(expiresAt!).toLocaleDateString()}. It may no longer work; rotate it.
              </div>
            </Panel>
          )}

          {/* Secret Name */}
          <div className="win-border-groove p-2">
            <div className="text-win-small text-muted-foreground mb-1">Secret Name</div>
            <div className="font-mono text-win-body font-semibold">{secretName}</div>
          </div>

          {/* Secret Value */}
          {hasRevealed && secretValue ? (
            <>
              <div className="win-border-sunken bg-input p-2">
                <div className="text-win-small text-muted-foreground mb-1">Secret Value</div>
                <div className="font-mono text-win-body break-all bg-info/5 p-2 border border-info/20">
                  {secretValue}
                </div>
              </div>

              {/* Copy Button */}
              <Button
                onClick={handleCopy}
                className="w-full flex items-center justify-center gap-2"
              >
                {copied ? (
                  <>
                    <Check size={12} />
                    Copied to Clipboard
                  </>
                ) : (
                  <>
                    <Copy size={12} />
                    Copy to Clipboard
                  </>
                )}
              </Button>

              {/* Countdown */}
              <div className="text-center text-win-small text-muted-foreground">
                Value will be hidden in{' '}
                <span className="font-semibold text-warning">{countdown}</span> seconds
              </div>
            </>
          ) : (
            <div className="text-center py-4">
              <Button
                onClick={onReveal}
                disabled={isLoading}
                className="flex items-center gap-2 mx-auto"
              >
                <Eye size={12} />
                {isLoading ? 'Decrypting...' : 'Reveal Secret Value'}
              </Button>
              <p className="text-win-small text-muted-foreground mt-2">
                Click to decrypt and display the secret value
              </p>
            </div>
          )}

          {/* Actions */}
          <div className="flex justify-end gap-2 pt-2 border-t border-border">
            <Button onClick={onClose}>Close</Button>
          </div>
        </div>
      </div>
    </div>
  );
};
