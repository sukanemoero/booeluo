// Explore against the MOCK stack: every search mode, the stored result set
// on revisit (no new model request), the bounded graph, the Atlas with
// insufficient data, and the comparison view.
import { expect, test, type Page } from '@playwright/test'
import { assetWithGraph, login, providerCounts } from './helpers'

const resultSet = (page: Page) => page.locator('[data-set]')
const results = (page: Page) => resultSet(page).locator('.result')

async function search(page: Page) {
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(page).toHaveURL(/[?&]set=/)
  await expect(resultSet(page)).toBeVisible()
}

// The origin must be an embedded image: take a fully analysed one and
// click its tile in the picker (falls back to typing the ID).
async function pickOrigin(page: Page) {
  const { asset } = await assetWithGraph(page)
  const tile = page.getByRole('button', { name: `Use image ${asset.slice(0, 8)} as origin` })
  if (await tile.count()) await tile.first().click()
  else await page.getByLabel('Origin asset ID').fill(asset)
  await expect(page.getByLabel('Origin asset ID')).toHaveValue(asset)
}

test('text search shows space, profile and a skipped rerank; the link does not search again', async ({ page }) => {
  await login(page, 'client', '/explore')
  await page.getByLabel('Search text').fill('a girl with pink hair')
  const before = await providerCounts()
  await search(page)
  await expect(resultSet(page).getByTestId('set-space')).toContainText('p2-visual-gemini2-1536-v1')
  await expect(resultSet(page).getByTestId('set-space')).toContainText('or-gemini-embed2-1536-v1')
  await expect(resultSet(page).locator('[data-rerank-state]')).toHaveAttribute('data-rerank-state', 'skipped')
  await expect(results(page).first()).toBeVisible()
  const after = await providerCounts()
  expect(after.Embeddings).toBe((before.Embeddings ?? 0) + 1)
  // reload, leave and come back: the stored set is read, nothing is embedded again
  await page.reload()
  await expect(results(page).first()).toBeVisible()
  await page.goto('/explore/images')
  await page.goBack()
  await expect(results(page).first()).toBeVisible()
  expect(await providerCounts()).toEqual(after)
})

test('image search from a stored origin with a text rerank applied; query image upload is stated as unsupported', async ({ page }) => {
  await login(page, 'client', '/explore?mode=image')
  await expect(page.getByText('Uploading a new query image here')).toBeVisible()
  await pickOrigin(page)
  await page.getByLabel('Strategy').selectOption('text_query')
  await page.getByLabel('Rerank query').fill('pink hair')
  const before = await providerCounts()
  await search(page)
  await expect(resultSet(page).locator('[data-rerank-state]')).toHaveAttribute('data-rerank-state', 'applied')
  await expect(resultSet(page).getByText('(excluded from results)')).toBeVisible()
  await expect(results(page).first()).toBeVisible()
  const after = await providerCounts()
  expect(after.Rerank).toBe((before.Rerank ?? 0) + 1)
  expect(after.Embeddings).toBe(before.Embeddings) // the origin's stored vector is used
})

test('region search warns that the space has no region scope and returns an empty set', async ({ page }) => {
  await login(page, 'client', '/explore?mode=region')
  await expect(page.getByTestId('space-scopes')).toContainText('no region scope')
  await page.getByLabel('Search text').fill('a face')
  await expect(page.getByRole('note').filter({ hasText: 'region scope unavailable' })).toBeVisible()
  await search(page)
  await expect(resultSet(page).getByText('No candidates in this space for this query.')).toBeVisible()
  await expect(results(page)).toHaveCount(0)
})

test('hybrid search fuses text and image ranks', async ({ page }) => {
  await login(page, 'client', '/explore?mode=hybrid')
  await page.getByLabel('Search text').fill('school uniform')
  await pickOrigin(page)
  await search(page)
  await expect(resultSet(page).getByText(/^RRF over ranks/)).toBeVisible()
  await expect(results(page).first()).toBeVisible()
})

test('bounded graph: limits visible, truncation stated, node detail with evidence', async ({ page }) => {
  await login(page, 'client', '/explore')
  const { asset } = await assetWithGraph(page)
  await page.goto(`/explore/assets/${asset}`)
  await page.getByRole('button', { name: 'Graph neighborhood' }).click()
  await expect(page).toHaveURL(/\/explore\/nodes\//)
  const limits = page.locator('.panel', { has: page.getByRole('heading', { name: 'Limits' }) })
  await expect(limits).toContainText('limit 50')
  await expect(limits).toContainText('limit 100')
  await expect(page.locator('.gv-node').first()).toBeVisible()
  expect(await page.locator('.gv-node').count()).toBeGreaterThan(1)
  await expect(page.getByText('candidate (unconfirmed)').first()).toBeVisible() // legend
  await page.getByLabel('Depth (hops)').selectOption('2')
  await page.getByLabel('Edge limit').selectOption('10')
  await expect(limits).toContainText('limit 10')
  await expect(limits).toContainText('truncated: more exists beyond the limits')
  await page.locator('.gv-node').nth(1).click()
  const drawer = page.locator('dialog.drawer[open]')
  await expect(drawer).toBeVisible()
  await expect(drawer.getByRole('heading', { name: /Source evidence on its edges/ })).toBeVisible()
  await expect(drawer.locator('[data-edge-status]').first()).toBeVisible()
})

test('Atlas: admin computes a projection; small N is insufficient data, never clusters; client cannot compute', async ({ page, browser }) => {
  await login(page, 'admin', '/explore/atlas')
  const before = await providerCounts()
  await page.getByRole('button', { name: 'Compute projection' }).click()
  await expect(page).toHaveURL(/projection=/)
  const atlas = page.locator('[data-atlas-state]')
  await expect(atlas).toHaveAttribute('data-atlas-state', 'insufficient_data')
  await expect(atlas).toContainText(/insufficient/i)
  // "cluster" only ever appears negated (no clusters are claimed)
  for (const t of await page.getByText(/cluster/i).allInnerTexts()) expect(t).toMatch(/\b(no|not|never)\b/i)
  expect(await providerCounts()).toEqual(before) // PCA, no model call
  const client = await browser.newPage()
  await login(client, 'client', '/explore/atlas')
  await expect(client.getByText('Administrators only: the API refuses projection computation for your role.')).toBeVisible()
  await expect(client.getByRole('button', { name: 'Compute projection' })).toHaveCount(0)
  await client.close()
})

test('comparison view: per-dimension judgments with policy and model verdicts, uncalibrated confidence', async ({ page }) => {
  await login(page, 'client', '/explore')
  const { asset } = await assetWithGraph(page)
  await page.goto(`/explore/assets/${asset}`)
  const pair = page.locator('[data-pair-state="judged"]').first()
  await expect(pair).toBeVisible()
  await expect(pair.getByRole('columnheader', { name: 'Model verdict' })).toBeVisible()
  await expect(pair.getByRole('columnheader', { name: 'Adjustment' })).toBeVisible()
  await expect(pair.getByRole('rowheader', { name: 'character' })).toBeVisible()
  await expect(pair.getByRole('rowheader', { name: 'work' })).toBeVisible()
  await expect(pair).toContainText('uncalibrated')
  await expect(page.getByText("Confidence is the model's uncalibrated self-report, never a probability.", { exact: false })).toBeVisible()
})

test('navigating Explore and Processing views repeats no external inference', async ({ page }) => {
  await login(page, 'client', '/explore')
  const { asset, node } = await assetWithGraph(page)
  const jobs = await page.request.get('/v1/jobs?limit=1')
  const job = ((await jobs.json()) as { items: { id: string }[] }).items[0]?.id
  const before = await providerCounts()
  for (let round = 0; round < 2; round++) {
    await page.goto(`/explore/assets/${asset}`)
    await expect(page.getByRole('heading', { name: 'Semantic snapshot' })).toBeVisible()
    await expect(page.locator('[data-pair-state]').first()).toBeVisible()
    await page.goto(`/explore/nodes/${node}`)
    await expect(page.locator('.gv-node').first()).toBeVisible()
    await page.goto('/explore/images')
    await expect(page.getByRole('list', { name: 'Your uploaded images' })).toBeVisible()
    await page.goto('/explore')
    await expect(page.getByLabel('Vector space')).toBeVisible()
    if (job) {
      await page.goto(`/processing/jobs/${job}`)
      await expect(page.getByRole('heading', { name: 'Steps' })).toBeVisible()
    }
    await page.goto('/processing/usage')
    await page.waitForLoadState('networkidle')
  }
  expect(await providerCounts()).toEqual(before)
})
