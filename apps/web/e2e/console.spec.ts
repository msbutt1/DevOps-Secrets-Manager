import { expect, test, type Page } from '@playwright/test';
import { login, openVault, registerAndVerify, unique } from './helpers';

const KEY = 'STRIPE_WEBHOOK_KEY';
const VALUE = `whsec_e2e_${Date.now()}`;
const vaultName = unique('console-vault');
let page: Page;

const dashboard = async () => {
  await page
    .getByRole('navigation', { name: 'Main' })
    .getByRole('link', { name: 'Dashboard' })
    .click();
  await expect(page.getByRole('heading', { name: 'Dashboard', exact: true })).toBeVisible();
};

const addFirstEnvironment = async (name: string) => {
  await page
    .getByRole('button', { name: /Add First Environment/ })
    .first()
    .click();
  await page.locator('#environment-name').fill(name);
  await page.getByRole('button', { name: 'Create', exact: true }).click();
};

const reveal = async () => {
  await page
    .locator('tr', { hasText: KEY })
    .getByRole('button', { name: /^Reveal/ })
    .click();
  await page.getByRole('button', { name: 'Reveal Secret Value' }).click();
  await expect(page.getByText(VALUE)).toBeVisible();
  await page.getByRole('dialog').getByRole('button', { name: 'Close', exact: true }).click();
};

const onTheSecret = async () => {
  await expect(page).toHaveURL(/\/vaults\/[0-9a-f-]+$/);
  await expect(page.locator('tr', { hasText: KEY })).toBeVisible();
  await expect(page.getByLabel('Filter secrets by name')).toHaveValue(KEY);
};

test.beforeAll(async ({ browser }) => {
  page = await browser.newPage();
  const email = `${unique('console')}@example.test`;
  await registerAndVerify(page, 'Console Tester', email);
  await login(page, email);

  await page.getByRole('link', { name: 'Vaults' }).first().click();
  // The dashboard has a New Vault button too
  await expect(page.getByRole('heading', { name: 'Vaults', level: 1 })).toBeVisible();
  await page.getByRole('button', { name: /New Vault/ }).click();
  await page.getByPlaceholder('e.g., production-secrets').fill(vaultName);
  await page.getByRole('button', { name: 'Create', exact: true }).click();
  await openVault(page, vaultName);
  await addFirstEnvironment('production');
  // A vault opens on its newest environment, so the secret goes in the older one: following a link
  // has to select it
  await page.getByRole('button', { name: 'Add environment' }).click();
  await page.locator('#environment-name').fill('development');
  await page.getByRole('button', { name: 'Create', exact: true }).click();
  await expect(page.getByRole('tab', { name: /^development/ })).toBeVisible();
  await page.reload();
  await expect(page.getByRole('tab', { name: /^development/ })).toHaveAttribute(
    'aria-selected',
    'true',
  );
  await page.getByRole('tab', { name: /^production/ }).click();
  await page
    .getByRole('button', { name: /Add Secret/ })
    .first()
    .click();
  await page.locator('#secret-name').fill(KEY);
  await page.locator('#secret-value').fill(VALUE);
  await page.getByRole('button', { name: 'Create Secret' }).click();
  await expect(page.locator('tr', { hasText: KEY })).toBeVisible();
});

test.afterAll(async () => {
  await page?.close();
});

test('the dashboard map shows one block linking to the new secret', async () => {
  // The dashboard was already loaded, empty, at login: the map has to be refreshed
  await dashboard();
  const blocks = page.getByRole('list', { name: `Secrets in ${vaultName}` }).getByRole('link');
  await expect(blocks).toHaveCount(1);
  await expect(page.locator('.health-block')).toHaveCount(1);
  await expect(blocks).toHaveAttribute('href', new RegExp(`env=production&q=${KEY}$`));
  await blocks.click();
  await onTheSecret();
});

test('Ctrl+K finds and opens the secret', async () => {
  await dashboard();
  await page.keyboard.press('Control+k');
  const input = page.getByRole('combobox');
  await expect(input).toBeFocused();
  await input.fill('stripe_webhook');
  await expect(page.getByRole('option', { name: new RegExp(KEY) })).toBeVisible();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await onTheSecret();
});

test('the Start menu works from the keyboard', async () => {
  await dashboard();
  const start = page.getByRole('button', { name: 'Start' });
  await start.focus();
  await page.keyboard.press('Enter');
  const items = page.getByRole('menu', { name: 'Start' }).getByRole('menuitem');
  await expect(items.first()).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(items.nth(1)).toBeFocused();
  await page.keyboard.press('ArrowUp');
  await expect(items.first()).toBeFocused();
  await page.keyboard.press('ArrowUp');
  await expect(items.last()).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(items.first()).toBeFocused();
  await page.keyboard.press('End');
  await expect(items.last()).toBeFocused();
  await page.keyboard.press('Home');
  await expect(items.first()).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('menu')).toHaveCount(0);
  await expect(start).toBeFocused();
});

test('a gap between environments starts the missing key', async () => {
  await dashboard();
  await openVault(page, vaultName);
  await page
    .getByRole('button', { name: `${KEY} is not in development. Select to add it` })
    .click();
  await expect(page.getByRole('dialog', { name: 'New Secret' })).toBeVisible();
  await expect(page.locator('#secret-name')).toHaveValue(KEY);
  await page.keyboard.press('Escape');
  await expect(page.getByRole('tab', { name: /^development/ })).toHaveAttribute(
    'aria-selected',
    'true',
  );
  await page.getByRole('button', { name: new RegExp(`^${KEY} in production`) }).click();
  await onTheSecret();
});

test('rotating the vault key keeps the value', async () => {
  await dashboard();
  await openVault(page, vaultName);
  await page.getByRole('tab', { name: /^production/ }).click();
  await reveal();

  await page.getByRole('button', { name: 'Rotate Key' }).click();
  const dialog = page.getByRole('dialog', { name: 'Rotate Vault Key' });
  const confirm = dialog.getByRole('button', { name: 'Rotate Key' });
  await expect(confirm).toBeDisabled();
  await dialog.getByRole('textbox').fill(vaultName);
  await confirm.click();
  await expect(dialog.getByRole('status')).toContainText('1 value re-encrypted');
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(dialog).toHaveCount(0);

  await reveal();
});

test('Tab stays in the rotate dialog while the key is being rotated', async () => {
  await dashboard();
  await openVault(page, vaultName);
  let release!: () => void;
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route('**/api/vaults/*/rotate-key', async (route) => {
    await held;
    await route.fulfill({ status: 503, json: { error: 'busy', message: 'Try again' } });
  });
  await page.getByRole('button', { name: 'Rotate Key' }).click();
  const dialog = page.getByRole('dialog', { name: 'Rotate Vault Key' });
  await dialog.getByRole('textbox').fill(vaultName);
  await dialog.getByRole('button', { name: 'Rotate Key' }).click();
  await expect(dialog.getByRole('button', { name: 'Rotating...' })).toBeDisabled();

  await page.keyboard.press('Tab');
  const inside = await page.evaluate(() => !!document.activeElement?.closest('[role="dialog"]'));
  release();
  await expect(dialog.getByRole('alert')).toBeVisible();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await page.unroute('**/api/vaults/*/rotate-key');
  expect(inside, 'focus left the modal dialog').toBe(true);
});

test('the dashboard renders without the map when the API has none', async () => {
  let asked = 0;
  await page.route('**/api/health-map*', (route) => {
    asked += 1;
    return route.fulfill({ status: 404, json: { error: 'not_found', message: 'Not found' } });
  });
  // A full load, so that nothing cached stands in for the answer
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'Dashboard', exact: true })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Vaults', exact: true })).toBeVisible();
  await expect.poll(() => asked).toBeGreaterThan(0);
  await expect(page.getByRole('heading', { name: 'Secret Health' })).toHaveCount(0);
  await expect(page.getByText('Secret health could not be loaded')).toHaveCount(0);
  await page.unroute('**/api/health-map*');
});
