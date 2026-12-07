import { expect, test } from '@playwright/test'
import { login } from './helpers'

test('login and gallery', async ({ page }) => {
  await login(page)
  await expect(page.getByRole('heading', { name: 'Posts' })).toBeVisible()
  await expect(page.locator('.grid-link').first()).toBeVisible()
})
