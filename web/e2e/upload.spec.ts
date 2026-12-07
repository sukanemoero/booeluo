import { createHash } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { expect, test, type Page } from '@playwright/test'
import { login, pictures, uniqueVariant } from './helpers'

const row = (page: Page, name: string) => page.locator('.qrow', { has: page.locator('.qname', { hasText: name }) })
const JOB_TIMEOUT = 150_000
const AI_PLAN = 'p2-semantic-v3'

// The plan list comes from GET /v1/system/ai. These tests need the seeded
// mock stack with AI enabled; the full-analysis plan is selected explicitly
// (the server's default may be a storage plan) once the server offers it.
async function openUpload(page: Page, approve: boolean) {
  await login(page, 'client', '/upload')
  await expect(page.getByRole('heading', { name: 'Upload', exact: true })).toBeVisible()
  const plan = page.getByLabel('Processing plan')
  await expect(plan.locator(`option[value="${AI_PLAN}"]`)).toBeEnabled()
  await plan.selectOption(AI_PLAN)
  const box = page.getByLabel('Approve sending these images to the configured external AI provider')
  // approval is never pre-checked, also with AI enabled
  await expect(box).not.toBeChecked()
  if (approve) await box.check()
  else await box.uncheck()
}

test.describe('upload', () => {
  // Jobs run one at a time on the mock workers.
  test.setTimeout(300_000)

  test('uploads a local fixture: bytes, then accepted, security, stored, AI; preview only after validation', async ({ page }, info) => {
    const pics = pictures()
    const f = uniqueVariant(pics[pics.length - 1]!, info.outputDir, 'fresh-a.jpg')
    await openUpload(page, true)
    await page.getByTestId('file-input').setInputFiles(f)
    const r = row(page, 'fresh-a.jpg')
    await expect(r).toBeVisible()
    // before validation: placeholder, never a local preview
    await expect(r.locator('.qthumb img')).toHaveCount(0)
    await expect(r).toContainText('accepted', { timeout: 30_000 })
    await expect(r.locator('.srv')).toContainText('security passed', { timeout: JOB_TIMEOUT })
    await expect(r.locator('.srv')).toContainText('stored', { timeout: JOB_TIMEOUT })
    await expect(r.locator('.srv')).toContainText('job succeeded', { timeout: JOB_TIMEOUT })
    await expect(r.locator('.srv')).toContainText('AI done')
    await expect(r.locator('.qthumb img')).toHaveAttribute('src', /^\/v1\/assets\/[0-9a-f-]{36}\/media\/preview$/)
    await expect(r.getByText('100%')).toBeVisible()
    // the new post opens in the Library
    await r.getByRole('link', { name: /^Post \d+$/ }).click()
    await expect(page.locator('.detail-frame img')).toBeVisible()
    await page.getByRole('tab', { name: 'Processing' }).click()
    await expect(page.locator('.kv').first()).toContainText('created')
  })

  test('duplicates: in the queue, and a re-upload is an idempotent replay', async ({ page }, info) => {
    const pics = pictures()
    const f = uniqueVariant(pics[pics.length - 2]!, info.outputDir, 'dup-b.jpg')
    await openUpload(page, true)
    await page.getByTestId('file-input').setInputFiles([f, f])
    const rows = row(page, 'dup-b.jpg')
    await expect(rows).toHaveCount(2)
    await expect(rows.nth(1)).toContainText('duplicate in queue')
    await expect(rows.nth(0)).toContainText('accepted', { timeout: 30_000 })
    // remove both rows (UI records only) and add the same file again
    await rows.nth(1).getByRole('button', { name: /Remove/ }).click()
    await rows.nth(0).getByRole('button', { name: /Remove/ }).click()
    await expect(rows).toHaveCount(0)
    const posts: string[] = []
    page.on('request', (r) => {
      if (r.method() === 'POST' && r.url().includes('/v1/uploads')) posts.push(r.url())
    })
    await page.getByTestId('file-input').setInputFiles(f)
    await expect(rows).toHaveCount(1)
    await expect(rows.first()).toContainText('already uploaded', { timeout: 30_000 })
    await expect(rows.first()).toContainText('Nothing was sent twice')
    expect(posts.length).toBe(1) // one request, answered as a replay (200)
  })

  test('bounded concurrency, pause, and the queue panel across navigation', async ({ page }, info) => {
    const pics = pictures()
    const files = [0, 1, 2].map((i) => uniqueVariant(pics[pics.length - 3 - i]!, info.outputDir, `nav-${i}.jpg`))
    // slow the transfers down so the bound is observable
    await page.route('**/v1/uploads?**', async (route) => {
      if (route.request().method() === 'POST') await new Promise((r) => setTimeout(r, 1500))
      await route.continue()
    })
    await openUpload(page, true)
    await page.getByLabel('At the same time').selectOption('1')
    await page.getByRole('button', { name: 'Pause' }).click()
    await page.getByTestId('file-input').setInputFiles(files)
    await expect(page.locator('.qrow')).toHaveCount(3)
    await expect(page.locator('.qrow').filter({ hasText: 'waiting' })).toHaveCount(3)
    await expect(page.getByText('Paused: no new transfers start')).toBeVisible()

    // navigate away: the queue panel follows
    await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Library' }).click()
    const panel = page.getByRole('region', { name: 'Upload queue' })
    await expect(panel).toContainText('3 waiting')
    await expect(panel).toContainText('paused')
    await panel.getByRole('button', { name: 'Expand upload queue' }).click()
    await panel.getByRole('button', { name: 'Resume' }).click()
    // never more than one transfer at a time
    for (let i = 0; i < 6; i++) {
      const sending = await panel.locator('li').filter({ hasText: 'sending' }).count()
      expect(sending).toBeLessThanOrEqual(1)
      await page.waitForTimeout(300)
    }
    // all bytes sent before the reload below (a reload mid-transfer interrupts that file)
    await expect(panel).toContainText('0 sending · 0 waiting', { timeout: 30_000 })
    // a gallery page change keeps the queue
    await page.locator('.grid-link').first().click()
    await expect(panel).toBeVisible()
    await page.goto('/upload') // full reload: records survive, Files do not
    await expect(page.locator('.qrow')).toHaveCount(3)
    for (let i = 0; i < 3; i++) await expect(row(page, `nav-${i}.jpg`)).toContainText(/accepted|already uploaded/, { timeout: 30_000 })
    for (let i = 0; i < 3; i++) await expect(row(page, `nav-${i}.jpg`).locator('.srv')).toContainText('job succeeded', { timeout: JOB_TIMEOUT })
  })

  test('refresh: unsent files are interrupted, never silently resent', async ({ page }, info) => {
    const pics = pictures()
    const f = uniqueVariant(pics[0]!, info.outputDir, 'refresh-c.jpg')
    await openUpload(page, true)
    await page.getByRole('button', { name: 'Pause' }).click()
    await page.getByTestId('file-input').setInputFiles(f)
    await expect(row(page, 'refresh-c.jpg')).toContainText('waiting')
    await page.reload()
    const r = row(page, 'refresh-c.jpg')
    await expect(r).toContainText('interrupted')
    await expect(r).toContainText('Add the file again')
    await r.getByRole('button', { name: /Check receipt/ }).click()
    await expect(r).toContainText('interrupted') // nothing was accepted under its key
  })

  test('lost response: the retry resolves the receipt instead of uploading again', async ({ page }, info) => {
    const pics = pictures()
    const f = uniqueVariant(pics[1]!, info.outputDir, 'lost-d.jpg')
    const bytes = readFileSync(f)
    const key = `ui-${AI_PLAN}-${createHash('sha256').update(bytes).digest('hex').slice(0, 48)}`
    await openUpload(page, true)
    // The server accepts the upload under the key the UI derives, but the
    // browser's own request fails on the way: from the UI's point of view the
    // response was lost.
    const sess = await (await page.request.get('/v1/session')).json()
    const accepted = await page.request.post(`/v1/uploads?plan=${AI_PLAN}&external_transfer=approve`, {
      headers: { 'Idempotency-Key': key, 'Content-Type': 'image/jpeg', 'X-CSRF-Token': sess.csrf_token, Origin: 'http://127.0.0.1:5173' },
      data: bytes,
    })
    expect(accepted.status()).toBe(202)
    let posts = 0
    await page.route('**/v1/uploads?**', async (route) => {
      if (route.request().method() !== 'POST') return route.continue()
      posts++
      await route.abort('connectionreset')
    })
    await page.getByTestId('file-input').setInputFiles(f)
    const r = row(page, 'lost-d.jpg')
    await expect(r).toContainText('not sent', { timeout: 30_000 })
    await expect(r).toContainText('network_error')
    await r.getByRole('button', { name: /Retry/ }).click()
    await expect(r).toContainText('already uploaded', { timeout: 30_000 })
    expect(posts).toBe(1) // the retry never re-sent the bytes
    await expect(r.locator('.srv')).toContainText('job succeeded', { timeout: JOB_TIMEOUT })
    // the same lookup is available by hand
    await page.getByLabel('Idempotency-Key').fill(key)
    await page.getByRole('button', { name: 'Look up' }).click()
    await expect(page.locator('.kv[role=status]')).toContainText('p2-semantic-v3')
  })

  test('AI disabled or unknown: storage plan by default, AI plans unavailable with the reason, refusal shown as such', async ({ page }) => {
    const reason = 'AI is disabled on this server'
    await page.route('**/v1/system/ai', async (route) => {
      await route.fulfill({
        json: {
          enabled: false,
          generated_at: new Date().toISOString(),
          capabilities: [{ capability: 'vision', configured: false, ready: false, profile_id: '', model: '', connection: '', blocked_reason: reason, blocked_code: 'ai_disabled' }],
          plans: [
            { version: 'p1-storage-v2', ai: false, available: true, reason: '' },
            { version: 'p1-storage-v1', ai: false, available: true, reason: '' },
            { version: AI_PLAN, ai: true, available: false, reason },
          ],
          default_plan: 'p1-storage-v2',
          search: { text_query: false, space_id: '', query_profile_id: '', rerank_profile_id: '' },
          budget: [],
        },
      })
    })
    // a plan remembered from an earlier visit that can no longer run
    await page.addInitScript((plan) => localStorage.setItem('booeluo.upload.meta', JSON.stringify({ plan, externalTransfer: true })), AI_PLAN)
    await login(page, 'client', '/upload')
    const plan = page.getByLabel('Processing plan')
    await expect(plan).toHaveValue('p1-storage-v2')
    await expect(plan.locator(`option[value="${AI_PLAN}"]`)).toBeDisabled()
    await expect(page.getByTestId('plan-switched')).toContainText(AI_PLAN)
    await expect(page.getByTestId('plans-unavailable')).toContainText(reason)
    await expect(page.getByLabel('Approve sending these images to the configured external AI provider')).not.toBeChecked()
    // the server's own refusal is shown as a plan problem, not a rejected file
    await page.route('**/v1/uploads?**', async (route) => {
      if (route.request().method() !== 'POST') return route.continue()
      await route.fulfill({ status: 400, json: { error: { code: 'plan_unavailable', message: reason, request_id: '6e0c8a56-2b8b-4f35-9a63-1d2b0c7f9e10' } } })
    })
    await page.getByTestId('file-input').setInputFiles({ name: 'refused-f.png', mimeType: 'image/png', buffer: Buffer.from('not sent anywhere') })
    const r = row(page, 'refused-f.png')
    await expect(r).toContainText('plan unavailable', { timeout: 30_000 })
    await expect(r.getByTestId('plan-refused')).toContainText(reason)
    await expect(r.locator('.qerr')).toHaveCount(0)
  })

  test('blocked and degraded: invalid image, unsupported type, AI not sent without approval', async ({ page }, info) => {
    const pics = pictures()
    const f = uniqueVariant(pics[2]!, info.outputDir, 'noapproval-e.jpg')
    await openUpload(page, false)
    await page.getByTestId('file-input').setInputFiles([
      { name: 'fake.png', mimeType: 'image/png', buffer: Buffer.from('this is not an image at all') },
      { name: 'anim.gif', mimeType: 'image/gif', buffer: Buffer.from('GIF89a....') },
      { name: 'noapproval-e.jpg', mimeType: 'image/jpeg', buffer: readFileSync(f) },
    ])
    const fake = row(page, 'fake.png')
    await expect(fake).toContainText('rejected', { timeout: 30_000 })
    await expect(fake.locator('.qerr')).toContainText(/unsupported_image_format|invalid_image|content_type_mismatch/)
    await expect(fake.locator('.qerr')).toContainText('request')
    await expect(fake.getByRole('button', { name: /Retry/ })).toHaveCount(0)
    const gif = row(page, 'anim.gif')
    await expect(gif).toContainText('unsupported_type_local')
    // a partially successful batch: the real image is accepted and stored,
    // but external AI is "not sent", never shown as success
    const ok = row(page, 'noapproval-e.jpg')
    await expect(ok.locator('.srv')).toContainText('stored', { timeout: JOB_TIMEOUT })
    await expect(ok.locator('.srv')).toContainText('AI not sent (transfer not approved)', { timeout: JOB_TIMEOUT })
    await expect(ok.locator('.srv')).not.toContainText('AI done')
    await expect(page.getByText(/need attention/)).toBeVisible()
  })
})
