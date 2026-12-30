import { AlertTriangle } from 'lucide-react';
import { DEMO_MODE } from '@/lib/site';

/** Says that this is a demo: the one under /demo, or a deployment built to say so. */
export const DemoBanner = () => {
  // A demo deployment says so: see docs/operations.md
  const deployment = import.meta.env.VITE_DEMO_BANNER;
  if (!DEMO_MODE && !deployment) return null;
  return (
    <div
      role="status"
      className="win-border-raised border-t-0 bg-background px-2 py-1 text-win-small flex items-center justify-center gap-2"
    >
      <AlertTriangle size={12} className="text-warning shrink-0" strokeWidth={1.5} />
      {DEMO_MODE ? (
        <span>
          Demo: made-up data in this browser tab. Reloading resets it. Do not enter real secrets.{' '}
          {/* Not a router link: leaving the demo takes a full page load */}
          <a href="/" className="inline-block min-h-[24px] leading-[24px] underline">
            Leave the demo
          </a>
        </span>
      ) : (
        <span>{deployment}</span>
      )}
    </div>
  );
};
