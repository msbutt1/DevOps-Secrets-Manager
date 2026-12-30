import { createRoot } from 'react-dom/client';
import App from './App.tsx';
import { CrashScreen } from '@/components/CrashScreen';
import { reportUncaughtErrors } from '@/lib/report-error';
import './index.css';

reportUncaughtErrors();

createRoot(document.getElementById('root')!).render(
  <CrashScreen>
    <App />
  </CrashScreen>,
);
