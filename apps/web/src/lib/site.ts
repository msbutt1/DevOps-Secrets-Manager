/**
 * Whether this build shows the public page at / to signed-out visitors. Off by default, so a
 * self-hosted console opens at its login page and asks not to be indexed.
 */
export const PUBLIC_SITE = import.meta.env.VITE_PUBLIC_SITE === 'true';

/** The public site's demo: the console on made-up data held in the tab, under /demo. */
export const DEMO_PATH = '/demo';
/** Fixed for the life of the page: the demo is entered and left by a full page load. */
export const DEMO_MODE = PUBLIC_SITE && /^\/demo(\/|$)/.test(window.location.pathname);

export const REPO_URL = 'https://github.com/msbutt1/DevOps-Secrets-Manager';
