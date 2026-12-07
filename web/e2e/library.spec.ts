import { expect, test } from '@playwright/test'
import { login } from './helpers'

test.describe('session', () => {
  test('client login: cookie session, role, no token kept, logout', async ({ page, context }) => {
    await login(page, 'client')
    await expect(page.locator('.session-menu summary')).toContainText('client')
    await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'System' })).toHaveCount(0)
    const cookies = await context.cookies()
    const sess = cookies.find((c) => c.name === 'booeluo_session')
    expect(sess?.httpOnly).toBe(true)
    expect(sess?.sameSite).toBe('Strict')
    await page.locator('.session-menu summary').click()
    await page.getByRole('button', { name: 'Sign out' }).click()
    await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible()
    await page.goto('/posts')
    await expect(page).toHaveURL(/\/login\?next=%2Fposts/)
  })

  test('admin login shows the admin role and System area', async ({ page }) => {
    await login(page, 'admin')
    await expect(page.locator('.role-admin')).toHaveText('admin')
    await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'System' })).toBeVisible()
  })

  test('a wrong token shows a safe error with code and request id', async ({ page }) => {
    await page.goto('/login')
    await page.getByLabel('API token').fill('not-a-valid-token-0000000000000000000000')
    await page.getByRole('button', { name: 'Sign in' }).click()
    const err = page.getByRole('alert')
    await expect(err).toContainText('Token not accepted')
    await expect(err).toContainText('Code')
    await expect(err).toContainText('Request')
    await expect(page.getByLabel('API token')).toHaveValue('')
  })
})

test.describe('library', () => {
  test.beforeEach(async ({ page }) => {
    await login(page)
  })

  test('gallery: square thumbnails, density, keyboard navigation', async ({ page }) => {
    const grid = page.getByRole('list', { name: /Posts/ })
    await expect(grid.locator('.grid-link').first()).toBeVisible()
    await expect(grid).toHaveClass(/grid-m/)
    await page.getByRole('button', { name: 'L', exact: true }).click()
    await expect(grid).toHaveClass(/grid-l/)
    await page.getByRole('button', { name: 'S', exact: true }).click()
    await expect(grid).toHaveClass(/grid-s/)
    const first = grid.locator('.grid-link').nth(0)
    const box = await first.boundingBox()
    expect(Math.abs((box?.width ?? 0) - (box?.height ?? 1))).toBeLessThan(2)
    await first.focus()
    await page.keyboard.press('ArrowRight')
    await expect(grid.locator('.grid-link').nth(1)).toBeFocused()
    await page.keyboard.press('ArrowLeft')
    await expect(first).toBeFocused()
    await page.keyboard.press('Enter')
    await expect(page).toHaveURL(/\/posts\/\d+/)
  })

  test('native tag search: autocomplete, include and -exclude chips, sort, pagination', async ({ page }) => {
    const input = page.getByRole('combobox', { name: 'Search tags' })
    await input.fill('tagm')
    const opt = page.getByRole('option', { name: /tagme/ })
    await expect(opt).toBeVisible()
    await input.press('ArrowDown')
    await input.press('Enter')
    await expect(page).toHaveURL(/tags=tagme/)
    await expect(page.locator('.chip').filter({ hasText: 'tagme' })).toBeVisible()
    const included = await page.locator('.grid-link').count()
    expect(included).toBeGreaterThan(0)
    // toggle the chip to an exclusion
    await page.getByRole('button', { name: /tagme: included/ }).click()
    await expect(page).toHaveURL(/tags=-tagme/)
    await expect(page.locator('.chip-excluded')).toBeVisible()
    await expect(page.getByText('Native tag search:')).toContainText('-tagme')
    // typing -x directly creates an exclusion chip
    await input.fill('-nonexistent_tag_zz')
    await input.press('Enter')
    await expect(page).toHaveURL(/nonexistent_tag_zz/)
    await expect(page.locator('.chip-excluded')).toHaveCount(2)
    // sort is URL state
    await page.getByLabel('Sort').selectOption('id')
    await expect(page).toHaveURL(/sort=id/)
    // client-side check mirrors the API: md5: is admin only
    await page.goto('/posts?tags=md5:abc')
    await expect(page.getByText('md5: search is limited to administrators.')).toBeVisible()
    // pagination
    await page.goto('/posts?tags=tagme')
    const next = page.getByRole('navigation', { name: 'Pagination' }).getByRole('button', { name: 'Next' })
    if (await next.isEnabled()) {
      await next.click()
      await expect(page).toHaveURL(/page=2/)
      await expect(page.getByText('Page 2')).toBeVisible()
    }
  })

  test('post detail: image, tabs, original download, processing asset, unsupported edits, ←/→', async ({ page }) => {
    await page.locator('.grid-link:has(.flag-processing)').first().click()
    await expect(page).toHaveURL(/\/posts\/(\d+)/)
    const id = Number(new URL(page.url()).pathname.split('/').pop())
    const img = page.locator('.detail-frame img')
    await expect(img).toBeVisible()
    await expect(img).toHaveAttribute('src', new RegExp(`^/v1/booru/posts/${id}/media/(sample|original)$`))
    await expect(img).toHaveAttribute('alt', /\S/)

    await page.getByRole('tab', { name: 'Info' }).click()
    const dl = page.getByRole('link', { name: 'Download original' })
    await expect(dl).toHaveAttribute('href', `/v1/booru/posts/${id}/media/original`)
    const res = await page.request.get(`/v1/booru/posts/${id}/media/original`)
    expect(res.status()).toBe(200)
    expect(res.headers()['cache-control']).toContain('private')
    await expect(page.getByText(/Adding favorites: not supported/)).toBeVisible()
    await expect(page.getByText(/Post history: not supported/)).toBeVisible()

    await page.getByRole('tab', { name: 'Processing' }).click()
    await expect(page.getByRole('heading', { name: 'Storage and provenance' })).toBeVisible()
    await expect(page.locator('.kv').first()).toContainText('stored')
    await expect(page.getByRole('heading', { name: 'Attributes' })).toBeVisible()
    await expect(page.getByText('attributes-measure.v1').first()).toBeVisible()
    await expect(page.getByRole('heading', { name: 'Comparisons' })).toBeVisible()
    // judgments are always labelled uncalibrated; refused pairs are "not sent"
    const judged = page.locator('.pair').filter({ hasText: 'judged' })
    if ((await judged.count()) > 0) await expect(judged.first()).toContainText('uncalibrated')
    const refused = page.locator('.pair').filter({ hasText: 'not sent' })
    if ((await refused.count()) > 0) await expect(refused.first()).toContainText('transfer_not_approved')

    await page.getByRole('tab', { name: 'Edit' }).click()
    await expect(page.getByText('Tag edits: not supported')).toBeVisible()
    await expect(page.getByText('edits_disabled').first()).toBeVisible()
    await expect(page.getByRole('button', { name: 'Save changes' })).toHaveCount(0)
    await expect(page.getByRole('button', { name: /Delete post/ })).toHaveCount(0)

    // keyboard: → goes to the next (older) post
    await page.locator('.detail-title').click()
    await page.keyboard.press('ArrowRight')
    await expect(page).not.toHaveURL(new RegExp(`/posts/${id}$`))
    const nextId = Number(new URL(page.url()).pathname.split('/').pop())
    expect(nextId).toBeLessThan(id)
    await page.keyboard.press('ArrowLeft')
    await expect(page).toHaveURL(new RegExp(`/posts/${id}$`))
  })

  test('a post without a Processing asset still works', async ({ page }) => {
    await page.goto('/posts?tags=tagme')
    const plain = page.locator('.grid-link:not(:has(.flag-processing))').first()
    await expect(plain).toBeVisible()
    await plain.click()
    await expect(page.locator('.detail-frame img')).toBeVisible()
    await page.getByRole('tab', { name: 'Processing' }).click()
    await expect(page.getByText('No Processing asset')).toBeVisible()
    await page.getByRole('tab', { name: 'Tags' }).click()
    await expect(page.getByRole('link', { name: 'tagme', exact: true })).toBeVisible()
  })

  test('pools list loads (or shows an empty state)', async ({ page }) => {
    await page.goto('/pools')
    await expect(page.getByRole('heading', { name: 'Pools', exact: true })).toBeVisible()
    await expect(page.locator('table, .empty').first()).toBeVisible()
  })

  test('degraded: Booru unavailable shows code, request id and retry', async ({ page }) => {
    let fail = true
    await page.route('**/v1/booru/posts?*', async (route) => {
      if (!fail) return route.continue()
      await route.fulfill({
        status: 503,
        contentType: 'application/json',
        headers: { 'X-Request-Id': '0d9f3a52-1c4b-4e7a-9b1e-2f3c4d5e6f70' },
        body: JSON.stringify({ error: { code: 'booru_unavailable', message: 'the Booru is not reachable', request_id: '0d9f3a52-1c4b-4e7a-9b1e-2f3c4d5e6f70' } }),
      })
    })
    await page.goto('/posts?sort=score')
    const err = page.getByRole('alert').filter({ hasText: 'Posts could not be loaded' })
    await expect(err).toContainText('booru_unavailable')
    await expect(err).toContainText('0d9f3a52-1c4b-4e7a-9b1e-2f3c4d5e6f70')
    await expect(err).toContainText('Try again in a moment.')
    fail = false
    await err.getByRole('button', { name: 'Try again' }).click()
    await expect(page.locator('.grid-link').first()).toBeVisible()
  })
})
