import { Component } from 'react';
import type { ReactNode } from 'react';
import { AlertTriangle } from 'lucide-react';
import { Button } from '@/components/win95';
import { isStalePage, reportError } from '@/lib/report-error';

interface Props {
  children: ReactNode;
  reload?: () => void;
}

/** Shown in place of the whole app when rendering it fails, instead of an empty page. */
export class CrashScreen extends Component<Props, { error: unknown }> {
  state = { error: undefined };

  static getDerivedStateFromError(error: unknown) {
    return { error: error ?? new Error('unknown') };
  }

  componentDidCatch(error: unknown) {
    reportError(error);
  }

  render() {
    const { error } = this.state;
    if (error === undefined) return this.props.children;
    const stale = isStalePage(error);
    const reload = this.props.reload ?? (() => window.location.reload());

    return (
      <main className="min-h-dvh bg-desktop flex items-center justify-center p-4">
        <div role="alert" className="win-border-raised bg-background w-full max-w-[400px]">
          <div className="win-title-bar">
            <h1 className="text-win-section">Vault Console</h1>
          </div>
          <div className="p-4">
            <div className="flex gap-4 items-start mb-4">
              <AlertTriangle
                size={32}
                className="text-warning flex-shrink-0"
                strokeWidth={1.5}
                aria-hidden="true"
              />
              <div>
                <p className="text-win-body font-semibold">
                  {stale ? 'This page could not be loaded' : 'This page stopped working'}
                </p>
                <p className="text-win-body mt-2">
                  {stale
                    ? 'A new version may have been published while this tab was open, or the connection dropped. Reload to continue.'
                    : 'Reload to continue. Changes you had not saved are lost; everything saved is safe.'}
                </p>
              </div>
            </div>
            <div className="flex justify-end gap-2 pt-2 border-t border-border">
              {/* A full page load: the router may be what broke */}
              <a href="/" className="win-button">
                Go to Dashboard
              </a>
              <Button onClick={reload} autoFocus>
                Reload
              </Button>
            </div>
          </div>
        </div>
      </main>
    );
  }
}

/** Shows the crash screen for a failure that happened before anything could be rendered. */
export const Rethrow = ({ error }: { error: unknown }): never => {
  throw error;
};
