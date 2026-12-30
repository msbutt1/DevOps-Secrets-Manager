import { expect, test, type Page } from '@playwright/test';
import { login, openVault, registerAndVerify, unique } from './helpers';

const WIDTHS = [375, 768, 1440];

/** Checks the page at each width, then goes back to the width that has the menu bar. */
async function fits(page: Page, name: string) {
  for (const width of WIDTHS) {
    await page.setViewportSize({ width, height: 800 });
    await page.waitForTimeout(150);
    const result = await page.evaluate(() => {
      // The console clips sideways overflow, so also look for content cut off at the edge
      const contained = (el: Element) => {
        for (let p = el.parentElement; p && p.id !== 'content'; p = p.parentElement) {
          if (getComputedStyle(p).overflowX !== 'visible') return true;
        }
        return false;
      };
      return {
        scrollWidth: document.documentElement.scrollWidth,
        inner: window.innerWidth,
        cut: Array.from(document.querySelectorAll('#content *'))
          .filter((el) => el.getBoundingClientRect().right > window.innerWidth + 1)
          .filter((el) => !contained(el))
          .map((el) => `${el.tagName} ${el.textContent?.slice(0, 40)}`)
          .slice(0, 5),
      };
    });
    expect.soft(result.scrollWidth, `${name} at ${width}`).toBeLessThanOrEqual(result.inner);
    expect.soft(result.cut, `${name} at ${width}: cut off`).toEqual([]);
  }
  await page.setViewportSize({ width: 1440, height: 800 });
}

test('login and register do not scroll sideways', async ({ page }) => {
  for (const path of ['/login', '/register']) {
    await page.goto(path);
    await expect(page.locator('#email')).toBeVisible();
    await fits(page, path);
  }
});

test('the console pages do not scroll sideways', async ({ page }) => {
  test.setTimeout(90_000);
  await page.setViewportSize({ width: 1440, height: 800 });
  const email = `${unique('layout-with-a-rather-long-address')}@example.test`;
  const vaultName = unique('layout-vault-with-a-very-long-unbroken-name');
  await registerAndVerify(page, 'Layout Tester', email);
  await login(page, email);
  const nav = (name: string) =>
    page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name }).click();

  await nav('Vaults');
  // The dashboard has a New Vault button too
  await expect(page.getByRole('heading', { name: 'Vaults', level: 1 })).toBeVisible();
  await page.getByRole('button', { name: /New Vault/ }).click();
  await page.getByPlaceholder('e.g., production-secrets').fill(vaultName);
  await page.getByRole('button', { name: 'Create', exact: true }).click();
  await openVault(page, vaultName);
  await page.getByRole('button', { name: /Add First Environment/ }).click();
  await page.locator('#environment-name').fill('production');
  await page.getByRole('button', { name: 'Create', exact: true }).click();
  await page
    .getByRole('button', { name: /Add Secret/ })
    .first()
    .click();
  await page.locator('#secret-name').fill(`LONG_${'SECRET_NAME_'.repeat(6)}END`);
  await page.locator('#secret-value').fill('layout-value');
  await page.getByRole('button', { name: 'Create Secret' }).click();
  await expect(page.locator('tr', { hasText: 'LONG_' })).toBeVisible();
  await fits(page, 'vault');

  await page.getByRole('link', { name: 'Members' }).click();
  await expect(page.getByRole('button', { name: /Add Member/ })).toBeVisible();
  await fits(page, 'members');

  await nav('Dashboard');
  await expect(page.locator('.health-block')).toHaveCount(1);
  await fits(page, 'dashboard');
  await page.getByRole('button', { name: 'Show as list' }).click();
  await fits(page, 'dashboard list');

  for (const [link, ready] of [
    ['Vaults', vaultName],
    ['Audit Log', 'Audit Log'],
    ['Organization', 'Organization'],
    ['Settings', 'Settings'],
  ]) {
    await nav(link);
    await expect(page.locator('#content').getByText(ready).first()).toBeVisible();
    // Lets the rows arrive before measuring
    await page.waitForTimeout(500);
    await fits(page, link);
  }
});
