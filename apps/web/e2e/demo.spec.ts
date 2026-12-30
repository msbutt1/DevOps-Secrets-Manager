import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';

async function violations(page: Page) {
  // Dialogs fade in; scanning mid-animation reports the half-transparent text as low contrast
  await page.waitForTimeout(250);
  const results = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    .analyze();
  return results.violations.map(
    (v) => `${v.id} (${v.impact}): ${v.nodes.map((n) => n.target.join(' ')).join('; ')}`,
  );
}

test('the demo runs the console without ever calling the API', async ({ page }) => {
  const apiRequests: string[] = [];
  page.on('request', (request) => {
    if (new URL(request.url()).pathname.startsWith('/api')) apiRequests.push(request.url());
  });
  const banner = page.getByText('Demo: made-up data in this browser tab.');

  // In without a login
  await page.goto('/demo');
  await expect(page.getByRole('heading', { name: 'Dashboard', exact: true })).toBeVisible();
  await expect(banner).toBeVisible();
  await expect(page.locator('meta[name="robots"]')).toHaveAttribute('content', 'noindex');
  expect(await violations(page)).toEqual([]);

  await page.getByRole('link', { name: 'Vaults' }).first().click();
  await page.getByRole('link', { name: 'payments-api', exact: true }).first().click();
  await expect(page).toHaveURL(/\/demo\/vaults\/[0-9a-f-]+$/);
  const vaultUrl = page.url();
  await page.getByRole('tab', { name: /production/ }).click();

  const row = page.locator('tr', { hasText: 'SENTRY_DSN' });
  await row.getByRole('button', { name: /^Reveal/ }).click();
  await page.getByRole('button', { name: 'Reveal Secret Value' }).click();
  await expect(page.getByText('https://errors.example.invalid/demo')).toBeVisible();
  expect(await violations(page)).toEqual([]);
  await page.getByRole('button', { name: 'Close', exact: true }).click();

  await page
    .getByRole('button', { name: /Add Secret/ })
    .first()
    .click();
  await page.getByPlaceholder('e.g., DATABASE_URL').fill('E2E_DEMO_KEY');
  await page.getByPlaceholder('Enter secret value...').fill('demo-not-a-real-value');
  await page.getByRole('button', { name: 'Create Secret' }).click();
  await expect(page.locator('tr', { hasText: 'E2E_DEMO_KEY' })).toBeVisible();

  await page.getByRole('link', { name: 'Audit Log' }).first().click();
  await expect(page.locator('tbody tr', { hasText: 'E2E_DEMO_KEY' })).toHaveCount(1);
  expect(await violations(page)).toEqual([]);

  // A reload starts over, and a link into the demo still works
  await page.goto(vaultUrl);
  await page.getByRole('tab', { name: /production/ }).click();
  await expect(page.locator('tr', { hasText: 'SENTRY_DSN' })).toBeVisible();
  await expect(page.locator('tr', { hasText: 'E2E_DEMO_KEY' })).toHaveCount(0);
  await page.goto('/demo/vaults/00000000-0000-4000-8000-ffffffffffff');
  await expect(page.getByText('Vault not found')).toBeVisible();
  await page.goto('/demo/nowhere');
  await expect(page.getByRole('heading', { name: '404: Page not found' })).toBeVisible();
  await expect(banner).toBeVisible();

  // Two-factor login takes any six digits, and the demo says so where it asks
  await page.goto('/demo/settings');
  await expect(page.getByText(/any six digits/)).toBeVisible();
  await page.getByRole('button', { name: 'Turn On Two-Factor Login' }).click();
  await page.locator('#mfa-password').fill('made-up');
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.locator('#mfa-code').fill('123456');
  await page.getByRole('button', { name: 'Turn On', exact: true }).click();
  await expect(page.getByText('DEMO-NOTA-REAL-0001')).toBeVisible();
  expect(await violations(page)).toEqual([]);

  // Everything so far stayed in the tab. The front page is the real app again, which asks the API
  // whether there is a session.
  expect(apiRequests).toEqual([]);

  // Signing out leaves the demo for the front page, and the front page leads back in
  await page.goto('/demo');
  await page.getByRole('button', { name: 'Logout' }).click();
  await expect(page).toHaveURL(/:4175\/$/);
  await page.getByRole('link', { name: 'Try the demo' }).click();
  await expect(page.getByRole('heading', { name: 'Dashboard', exact: true })).toBeVisible();
});
