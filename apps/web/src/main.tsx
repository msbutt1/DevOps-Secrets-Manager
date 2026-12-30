import type { ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import App from './App.tsx';
import { CrashScreen, Rethrow } from '@/components/CrashScreen';
import { reportUncaughtErrors } from '@/lib/report-error';
import { DEMO_MODE } from '@/lib/site';
import './index.css';

reportUncaughtErrors();

const root = createRoot(document.getElementById('root')!);
const render = (app: ReactNode) => root.render(<CrashScreen>{app}</CrashScreen>);

// The env test is repeated here so that other builds leave the demo out altogether
if (import.meta.env.VITE_PUBLIC_SITE === 'true' && DEMO_MODE) {
  // The fake API goes in before anything can make a request. Without it, nothing is rendered:
  // the real API may hold a signed-in session for this very browser.
  import('./demo').then(
    ({ installDemo }) => {
      installDemo();
      render(<App />);
    },
    (error) => render(<Rethrow error={error} />),
  );
} else {
  render(<App />);
}
