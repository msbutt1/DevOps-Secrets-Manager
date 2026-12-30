import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';

const url = process.env.E2E_PUBLIC_URL?.replace(/\/$/, '') ?? '';

test.describe('the public front page, signed out', () => {
  test.skip(!url, 'E2E_PUBLIC_URL is not set');

  test.beforeEach(async ({ page }) => {
    await page.goto(`${url}/`);
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  });

  test('the scenarios change what is exposed and protected, by keyboard', async ({ page }) => {
    const radios = page.getByRole('radio');
    await expect(radios).toHaveCount(3);
    await expect(radios.first()).toBeChecked();
    const answer = (title: string) =>
      page.getByRole('heading', { name: title }).locator('xpath=following-sibling::p');
    const read = async () => [
      await answer('They get').innerText(),
      await answer('Still protected').innerText(),
    ];

    const seen = [await read()];
    await radios.first().focus();
    for (const index of [1, 2]) {
      await page.keyboard.press('ArrowRight');
      await expect(radios.nth(index)).toBeChecked();
      await expect(radios.nth(index)).toBeFocused();
      seen.push(await read());
    }
    expect(new Set(seen.map(([gets]) => gets)).size).toBe(3);
    expect(new Set(seen.map(([, safe]) => safe)).size).toBe(3);
    await page.keyboard.press('ArrowLeft');
    await expect(answer('They get')).toHaveText(seen[1][0]);
  });

  test('a scenario can be linked to', async ({ page }) => {
    await page.getByRole('radio', { name: 'Hacked server' }).check({ force: true });
    await expect(page).toHaveURL(/\?breakin=server$/);
    await page.goto(`${url}/?breakin=token`);
    await expect(page.getByRole('radio', { name: 'Leaked CI token' })).toBeChecked();
    await page.goto(`${url}/?breakin=nonsense`);
    await expect(page.getByRole('radio').first()).toBeChecked();
  });

  test('has the Quick start, GitHub and Log in links', async ({ page }) => {
    const quickStart = page.getByRole('link', { name: 'Quick start' }).first();
    await expect(quickStart).toHaveAttribute('href', '#quick-start');
    await expect(page.locator('#quick-start')).toHaveCount(1);
    await expect(page.getByRole('link', { name: /GitHub/ }).first()).toHaveAttribute(
      'href',
      /^https:\/\/github\.com\//,
    );
    await page.getByRole('link', { name: 'Log in' }).click();
    await expect(page).toHaveURL(`${url}/login`);
    await expect(page.locator('#email')).toBeVisible();
  });

  test('has no accessibility violations', async ({ page }) => {
    const results = await new AxeBuilder({ page })
      .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
      .analyze();
    expect(results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target)}`)).toEqual([]);
  });

  test('lets crawlers read the front page only', async ({ request }) => {
    const response = await request.get(`${url}/robots.txt`);
    expect(response.ok()).toBe(true);
    const lines = (await response.text()).split(/\r?\n/).map((line) => line.trim());
    expect(lines).toContain('Allow: /$');
    expect(lines).toContain('Disallow: /');
  });

  test('does not scroll sideways on a phone', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 800 });
    const [scroll, inner] = await page.evaluate(() => [
      document.documentElement.scrollWidth,
      window.innerWidth,
    ]);
    expect(scroll).toBeLessThanOrEqual(inner);
  });
});
