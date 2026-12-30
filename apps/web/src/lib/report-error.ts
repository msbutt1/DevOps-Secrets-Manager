import { ApiRequestError } from '@/lib/api-client';
import { DEMO_MODE } from '@/lib/site';

const API_BASE_URL = import.meta.env.VITE_API_BASE_URL || '/api';
const MAX_REPORTS = 5;
const MAX_FRAMES = 30;

interface Frame {
  file: string;
  line: number;
  column: number;
}

const ownScript = /^\/assets\/[A-Za-z0-9_-]{1,40}-[A-Za-z0-9_-]{8}\.js$/;
const stackLine = /^\s*(?:at\s+)?(?:async\s+)?.*?\s*[(@]?(https?:\/\/[^\s()]+?):(\d+):(\d+)\)?$/;

/** The browser's own error types. Any other name was made up by someone's code. */
const errorTypes = new Set(
  'Error AggregateError EvalError RangeError ReferenceError SyntaxError TypeError URIError DOMException'.split(
    ' ',
  ),
);

const pages = new Set(
  [
    '/ /login /register /verify-email /invite /forgot-password /reset-password /legal /privacy',
    '/terms /vaults /vaults/:id /vaults/:id/access /audit /organization /settings',
  ]
    .join(' ')
    .split(' '),
);

/** The page's route, never the address itself: a mistyped or pasted path can hold anything. */
export function pageOf(pathname: string): string {
  const page = pathname
    .replace(/^$/, '/')
    .replace(/^\/vaults\/[^/]+/, '/vaults/:id')
    .replace(/(.)\/$/, '$1');
  return pages.has(page) ? page : '/unknown';
}

/** Positions in this app's own scripts. The message at the top of a stack is left out. */
export function framesOf(stack: string | undefined, origin = window.location.origin): Frame[] {
  const frames: Frame[] = [];
  for (const line of (stack ?? '').split('\n')) {
    const match = stackLine.exec(line);
    if (!match || !match[1].startsWith(`${origin}/`)) continue;
    const file = match[1].slice(origin.length);
    if (!ownScript.test(file)) continue;
    frames.push({
      file,
      line: Number(match[2]),
      column: Number(match[3]),
    });
    if (frames.length === MAX_FRAMES) break;
  }
  return frames;
}

/** True when a page's script could not be loaded, as happens after a new version is published. */
export const isStalePage = (error: unknown): boolean =>
  error instanceof Error &&
  /dynamically imported module|importing a module script failed|unable to preload/i.test(
    error.message,
  );

let sent = 0;
const seen = new WeakSet<object>();

/**
 * Tells the API that the app crashed: the error's type, the page and script positions. Never the
 * message, which can quote what someone typed or what the API answered.
 */
export function reportError(error: unknown): void {
  // The demo promises to send nothing
  if (DEMO_MODE) return;
  if (!(error instanceof Error) || seen.has(error) || sent >= MAX_REPORTS) return;
  seen.add(error);
  if (error instanceof ApiRequestError || error.name === 'AbortError' || isStalePage(error)) return;
  sent++;
  void fetch(`${API_BASE_URL}/client-errors`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    credentials: 'omit',
    keepalive: true,
    body: JSON.stringify({
      name: errorTypes.has(error.name) ? error.name : 'Error',
      page: pageOf(window.location.pathname),
      frames: framesOf(error.stack),
    }),
  }).catch(() => {
    // Nothing to be done: the network or the API may be what broke
  });
}

const isNetworkFailure = (error: unknown) =>
  error instanceof TypeError && /fetch|network|load failed/i.test(error.message);

/** Reports errors that nothing caught. Scripts added by browser extensions are left out. */
export function reportUncaughtErrors(): void {
  const report = (error: unknown) => {
    if (error instanceof Error && framesOf(error.stack).length > 0) reportError(error);
  };
  window.addEventListener('error', (event) => report(event.error));
  window.addEventListener('unhandledrejection', (event) => {
    if (!isNetworkFailure(event.reason)) report(event.reason);
  });
}
