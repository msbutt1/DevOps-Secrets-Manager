import { setTransport } from '@/lib/api-client';
import { createDemoTransport } from './fake';

/** Puts the in-memory API in place of the real one. Call it before anything is rendered. */
export function installDemo(): void {
  setTransport(createDemoTransport({ leave: () => window.location.assign('/') }));

  // robots.txt keeps crawlers out; this covers one that arrives by a link
  const robots = document.createElement('meta');
  robots.name = 'robots';
  robots.content = 'noindex';
  document.head.append(robots);

  // Coming back with the browser's Back button must not revive the signed-out page
  window.addEventListener('pageshow', (event) => {
    if (event.persisted) window.location.reload();
  });
}
