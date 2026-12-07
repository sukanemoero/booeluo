// Admin-only views: a client session sees no System navigation, is refused
// in the UI before any admin request is sent, and keeps its settings.
import { expect, test } from '@playwright/test'
import { login } from './helpers'

// GET /v1/system/ai is readable by every principal (the upload page needs
// it to offer only plans that can run); every other /v1/system/ path is admin.
const ADMIN_API = /\/v1\/(system\/(?!ai$)|workers|transfer-approvals|writeback\/)/

test('client: System and admin Processing views are refused without admin requests', async ({ page }) => {
  const adminCalls: string[] = []
  page.on('request', (r) => {
    if (ADMIN_API.test(new URL(r.url()).pathname)) adminCalls.push(r.url())
  })
  await login(page, 'client', '/posts')
  await expect(page.getByRole('link', { name: 'System' })).toHaveCount(0)
  for (const p of ['/system', '/system/ai', '/system/providers', '/system/messaging', '/system/storage', '/system/events', '/system/config', '/processing/transfers', '/processing/writeback']) {
    await page.goto(p)
    await expect(page.getByText('Administrators only').first()).toBeVisible()
  }
  await page.goto('/system/settings')
  await expect(page.getByRole('combobox', { name: 'Theme' })).toBeVisible()
  await page.getByRole('combobox', { name: 'Theme' }).selectOption('dark')
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
  await page.getByRole('combobox', { name: 'Theme' }).selectOption('system')
  expect(adminCalls).toEqual([])
})

test('admin: System views show health, AI status, providers (redacted), messaging per backend, storage, events and config', async ({ page }) => {
  await login(page, 'admin', '/system')
  await expect(page.getByRole('link', { name: 'System' })).toBeVisible()
  await expect(page.locator('tr[data-role="api"]')).toBeVisible()
  await expect(page.getByText(/^Stale means no heartbeat/)).toBeVisible()
  await expect(page.locator('[data-instance-kind]').first()).toBeVisible()
  await page.getByRole('link', { name: 'AI', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Capabilities' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Budget accounts' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Executable plans' })).toBeVisible()
  expect(await page.locator('main').innerText()).not.toMatch(/sk-[A-Za-z0-9]{8,}|Bearer |https?:\/\//)
  await page.getByRole('link', { name: 'Providers' }).click()
  await expect(page.getByRole('heading', { name: 'Profiles (redacted)' })).toBeVisible()
  const body = await page.locator('main').innerText()
  expect(body).not.toMatch(/sk-[A-Za-z0-9]{8,}|Bearer /)
  // unknown cost is its own figure, never folded into a total
  await expect(page.getByText('requests with unknown cost')).toBeVisible()
  await page.getByRole('link', { name: 'Messaging' }).click()
  await expect(page.locator('[data-backend]').first()).toBeVisible()
  await expect(page.locator('[data-backend]').first()).toContainText('Outbox')
  await page.getByRole('link', { name: 'Storage' }).click()
  await expect(page.getByRole('heading', { name: 'Integrity and lifecycle' })).toBeVisible()
  await page.getByRole('link', { name: 'Events' }).click()
  await expect(page.getByRole('heading', { name: 'Step failures' })).toBeVisible()
  await page.getByRole('link', { name: 'Configuration' }).click()
  await expect(page.getByText('The full effective configuration is not exposed')).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Booru adapter' })).toBeVisible()
})
