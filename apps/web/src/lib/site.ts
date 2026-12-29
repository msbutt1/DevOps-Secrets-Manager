/**
 * Whether this build shows the public page at / to signed-out visitors. Off by default, so a
 * self-hosted console opens at its login page and asks not to be indexed.
 */
export const PUBLIC_SITE = import.meta.env.VITE_PUBLIC_SITE === 'true';

export const REPO_URL = 'https://github.com/msbutt1/DevOps-Secrets-Manager';
