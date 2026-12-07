// Visual capture of Explore, Processing and System for review (not an
// assertion suite): light and dark at 1440 and 390 px. Runs only with
// SHOTS2_DIR set. One text search per run creates the shown result set.
import { expect, test, type Page } from '@playwright/test'
import { assetWithGraph, login } from './helpers'

const DIR = process.env.SHOTS2_DIR
test.skip(!DIR, 'set SHOTS2_DIR to capture screenshots')

let setUrl = ''
let atlasUrl = ''

async function settle(page: Page) {
  await page.waitForLoadState('networkidle')
  await expect(page.locator('.loading')).toHaveCount(0)
}

test.describe.configure({ mode: 'serial' })

for (const scheme of ['light', 'dark'] as const) {
  for (const width of [1440, 390]) {
    test(`part2 shots ${scheme} ${width}`, async ({ page }) => {
      test.setTimeout(240_000)
      await page.setViewportSize({ width, height: width > 800 ? 900 : 844 })
      await page.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' })
      await login(page, 'admin', '/explore')
      const { asset, node } = await assetWithGraph(page)
      const job = ((await (await page.request.get('/v1/jobs?limit=1&state=succeeded')).json()) as { items: { id: string }[] }).items[0]!.id
      if (!setUrl) {
        await page.getByLabel('Search text').fill('a girl with pink hair')
        await page.getByRole('button', { name: 'Search', exact: true }).click()
        await expect(page).toHaveURL(/set=/)
        setUrl = page.url()
      }
      if (!atlasUrl) {
        await page.goto('/explore/atlas')
        await page.getByRole('button', { name: 'Compute projection' }).click()
        await expect(page).toHaveURL(/projection=/)
        atlasUrl = page.url()
      }
      const shots: [string, string][] = [
        ['explore-search', setUrl],
        ['explore-region', '/explore?mode=region'],
        ['explore-images', '/explore/images'],
        ['explore-asset', `/explore/assets/${asset}`],
        ['explore-graph', `/explore/nodes/${node}?hops=2`],
        ['explore-atlas', atlasUrl],
        ['processing-jobs', '/processing/jobs'],
        ['processing-job', `/processing/jobs/${job}`],
        ['processing-review', `/processing/review?asset=${asset}`],
        ['processing-writeback', '/processing/writeback'],
        ['processing-transfers', `/processing/transfers?asset=${asset}`],
        ['processing-usage', '/processing/usage'],
        ['system-health', '/system'],
        ['system-providers', '/system/providers'],
        ['system-messaging', '/system/messaging'],
        ['system-storage', '/system/storage'],
        ['system-events', '/system/events'],
        ['system-config', '/system/config'],
        ['system-settings', '/system/settings'],
      ]
      for (const [name, url] of shots) {
        await page.goto(url)
        await settle(page)
        await page.screenshot({ path: `${DIR}/${name}-${scheme}-${width}.png`, fullPage: width < 800 || name === 'explore-asset' || name === 'processing-job' })
      }
      // graph node detail drawer and the client refusal
      await page.goto(`/explore/nodes/${node}`)
      await settle(page)
      await page.locator('.gv-node').nth(1).click()
      await expect(page.locator('dialog.drawer[open]')).toBeVisible()
      await page.screenshot({ path: `${DIR}/explore-graph-drawer-${scheme}-${width}.png` })
    })
  }
}

test('part2 shots client refusal', async ({ page }) => {
  await login(page, 'client', '/system')
  await expect(page.getByText('Administrators only').first()).toBeVisible()
  await page.screenshot({ path: `${DIR}/system-client-refused-light-1440.png` })
})
