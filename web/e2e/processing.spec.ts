// Processing against the MOCK stack: jobs list and detail timeline, live
// updates with resume after a dropped stream, retry refusal, a provider
// outage (retry scheduled, then cancel, which deletes nothing), a human
// correction, the writeback-off state and transfer approvals.
import { spawn } from 'node:child_process'
import { existsSync, openSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test, type Page } from '@playwright/test'
import { assetWithGraph, login, providerCounts } from './helpers'

const liveCursor = (page: Page) => page.getByTestId('live-cursor')

async function latestJob(page: Page, state?: string): Promise<string> {
  const r = await page.request.get(`/v1/jobs?limit=20${state ? `&state=${state}` : ''}`)
  const id = ((await r.json()) as { items: { id: string }[] }).items[0]?.id
  if (!id) throw new Error(`no ${state ?? ''} job: seed the mock stack first`)
  return id
}

test('jobs list filters by state and opens a job with its step timeline (no percentages)', async ({ page }) => {
  await login(page, 'client', '/processing/jobs')
  await page.getByLabel('State').selectOption('succeeded')
  await expect(page).toHaveURL(/state=succeeded/)
  await page.locator('a[href^="/processing/jobs/"]').first().click()
  await expect(page.getByRole('heading', { name: 'Steps' })).toBeVisible()
  await expect(page.getByText(/of \d+ known steps finished/)).toBeVisible()
  await expect(page.getByText(/Level 2/)).toBeVisible()
  await expect(page.locator('main')).not.toContainText('%')
  await expect(page.getByText('ended: job finished, all events received')).toBeVisible()
})

test('live events resume from the last event after the stream drops', async ({ page }) => {
  await login(page, 'client', '/processing/jobs')
  const id = await latestJob(page, 'succeeded')
  let calls = 0
  let resumedFrom: string | undefined
  let full = 0
  let lastId = ''
  await page.route(`**/v1/jobs/${id}/events`, async (route) => {
    calls++
    if (calls === 1) {
      // Deliver only the first three events, then drop the stream (no end).
      const res = await route.fetch()
      const blocks = (await res.text()).split('\n\n').filter((b) => /^id: ?\d+/m.test(b))
      full = blocks.filter((b) => !/^event: ?end/m.test(b)).length
      lastId = /^id: ?(\d+)/m.exec(blocks.filter((b) => !/^event: ?end/m.test(b)).at(-1) ?? '')?.[1] ?? ''
      await route.fulfill({ status: 200, headers: { 'content-type': 'text/event-stream', 'cache-control': 'no-store' }, body: blocks.slice(0, 3).join('\n\n') + '\n\n' })
      return
    }
    resumedFrom = route.request().headers()['last-event-id']
    await route.continue()
  })
  await page.goto(`/processing/jobs/${id}`)
  await expect(page.getByText('ended: job finished, all events received')).toBeVisible({ timeout: 30_000 })
  await expect(liveCursor(page)).toContainText('reconnects 1')
  expect(resumedFrom).toBe('3')
  expect(full).toBeGreaterThan(3)
  // resumed to the last event of the full stream, with no event repeated in the log
  await expect(liveCursor(page)).toContainText(`Cursor ${lastId} ·`)
  const rows = await page.locator('.event-log li').allInnerTexts()
  expect(new Set(rows).size).toBe(rows.length)
})

test('retry is sent only for a failed job, and the API refusal is shown with its code', async ({ page }) => {
  await login(page, 'client', '/processing/jobs')
  const id = await latestJob(page, 'succeeded')
  // Present the job as failed in the browser; the retry request itself goes to the real API.
  await page.route(new RegExp(`/v1/jobs/${id}$`), async (route) => {
    if (route.request().method() !== 'GET') return route.continue()
    const res = await route.fetch()
    const j = (await res.json()) as Record<string, unknown>
    await route.fulfill({ response: res, json: { ...j, state: 'failed', finished_at: j.finished_at } })
  })
  await page.goto(`/processing/jobs/${id}`)
  await page.getByRole('button', { name: 'Retry failed steps' }).click()
  const err = page.getByRole('alert').filter({ hasText: 'Could not retry' })
  await expect(err).toBeVisible()
  await expect(err).toContainText('job_not_retryable')
})

// Provider outage: needs the MOCK stack's run directory to stop and restart
// the provider mock (BOOELUO_E2E_C1_DIR, e.g. env/c1 of the sandbox).
const C1 = process.env.BOOELUO_E2E_C1_DIR ?? ''

function stopProviderMock() {
  const pid = Number(readFileSync(join(C1, 'run/provider-mock.pid'), 'utf8').trim())
  process.kill(pid, 'SIGTERM')
}

function startProviderMock() {
  const log = openSync(join(C1, 'logs/provider-mock.log'), 'a')
  const p = spawn(join(C1, 'bin/provider-mock'), ['-listen', '127.0.0.1:55750', '-key-file', join(C1, 'secrets/mock_provider_key')], { detached: true, stdio: ['ignore', log, log] })
  p.unref()
  writeFileSync(join(C1, 'run/provider-mock.pid'), `${p.pid}\n`)
}

async function waitProviderMock(up: boolean) {
  await expect
    .poll(
      async () => {
        try {
          await providerCounts()
          return true
        } catch {
          return false
        }
      },
      { timeout: 15_000 },
    )
    .toBe(up)
}

test.describe('provider outage', () => {
  test.skip(!C1 || !existsSync(join(C1, 'run/provider-mock.pid')), 'set BOOELUO_E2E_C1_DIR to the mock stack directory')

  test('steps wait for a retry while the provider is down; cancel deletes nothing', async ({ page }) => {
    await login(page, 'client', '/explore')
    const { asset } = await assetWithGraph(page)
    stopProviderMock()
    try {
      await waitProviderMock(false)
      await page.goto(`/explore/assets/${asset}`)
      await page.getByRole('button', { name: 'Run analysis refresh' }).click()
      await expect(page).toHaveURL(/\/processing\/jobs\//)
      // live updates arrive while the job runs
      await expect(page.locator('.event-log li').first()).toBeVisible()
      await expect(page.getByText('retry scheduled').first()).toBeVisible({ timeout: 60_000 })
      await expect(page.getByText(/Next retry/).first()).toBeVisible()
      await page.getByRole('button', { name: 'Cancel job' }).click()
      await expect(page.getByText('Cancel is not deletion.')).toBeVisible()
      await page.getByRole('button', { name: 'Request cancellation' }).click()
      await expect(page.getByText('Cancellation requested. Nothing was deleted.')).toBeVisible()
      await expect(page.getByText(/cancel requested/).first()).toBeVisible()
      // the asset is still there
      const a = await page.request.get(`/v1/assets/${asset}`)
      expect(a.status()).toBe(200)
    } finally {
      startProviderMock()
      await waitProviderMock(true)
    }
  })
})

test('a human correction is recorded from the review page without a model call', async ({ page }) => {
  await login(page, 'admin', '/processing/review')
  const assets = await page.request.get('/v1/jobs?limit=1')
  const asset = ((await assets.json()) as { items: { asset: { id: string } }[] }).items[0]?.asset.id
  expect(asset).toBeTruthy()
  await page.goto(`/processing/review?asset=${asset}`)
  await expect(page.getByRole('status').filter({ hasText: /No review items|nothing to review|empty/i }).or(page.locator('table'))).toBeVisible()
  const before = await providerCounts()
  await page.getByLabel('Tag', { exact: true }).fill('e2e_reviewed')
  await page.getByRole('button', { name: 'Record correction' }).click()
  await expect(page.getByText(/^Correction stored/)).toBeVisible()
  expect(await providerCounts()).toEqual(before)
})

test('writeback is shown off by default and nothing can be sent', async ({ page }) => {
  await login(page, 'admin', '/processing/writeback')
  const mode = page.locator('[data-writeback-mode]')
  await expect(mode).toHaveAttribute('data-writeback-mode', 'off')
  await expect(mode).toContainText('Writeback is off (default)')
  await expect(page.getByRole('button', { name: /send|apply/i })).toHaveCount(0)
})

test('transfer approval lookup shows the active approval of a seeded asset', async ({ page }) => {
  await login(page, 'admin', '/processing/transfers')
  const r = await page.request.get('/v1/jobs?limit=1')
  const asset = ((await r.json()) as { items: { asset: { id: string } }[] }).items[0]!.asset.id
  await page.getByLabel('Asset ID').last().fill(asset)
  await page.getByRole('button', { name: 'Look up' }).click()
  await expect(page.locator('[data-approval]')).toHaveAttribute('data-approval', 'active')
})
