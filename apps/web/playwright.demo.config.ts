import { defineConfig, devices } from '@playwright/test';

/**
 * The /demo test needs no stack: it builds the public site, serves it, and runs no API.
 * Run with `npm run test:e2e:demo`.
 */
const url = 'http://localhost:4175';
const out = 'node_modules/.demo-dist';

export default defineConfig({
  testDir: './e2e',
  testMatch: 'demo.spec.ts',
  reporter: 'list',
  use: { baseURL: url, trace: 'retain-on-failure', screenshot: 'only-on-failure' },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: {
    command: `npx vite build --outDir ${out} && npx vite preview --outDir ${out} --port 4175 --strictPort`,
    env: { VITE_PUBLIC_SITE: 'true' },
    url,
    reuseExistingServer: false,
    timeout: 120_000,
  },
});
