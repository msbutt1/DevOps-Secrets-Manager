/// <reference types="vite/client" />

interface ImportMetaEnv {
  /** Base URL of the API; defaults to /api, which the dev server and nginx proxy. */
  readonly VITE_API_BASE_URL?: string;
  /** Shown as a banner on every page, for demo deployments (see docs/operations.md). */
  readonly VITE_DEMO_BANNER?: string;
  /** "true" shows the public page at / to signed-out visitors and lets search engines index it. */
  readonly VITE_PUBLIC_SITE?: string;
  /** Address of the public site, for its canonical link and share image, e.g. https://example.com */
  readonly VITE_SITE_URL?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}

/** The version in package.json, set by vite.config.ts */
declare const __APP_VERSION__: string;
