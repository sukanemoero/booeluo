// Visual capture for review (not an assertion suite): light and dark at
// 1440 and 390 px. Runs only with SHOTS_DIR set.
import { readFileSync } from 'node:fs'
import { expect, test } from '@playwright/test'
import { login, PICTURES, pictures, uniqueVariant } from './helpers'

const DIR = process.env.SHOTS_DIR
test.skip(!DIR, 'set SHOTS_DIR to capture screenshots')

for (const scheme of ['light', 'dark'] as const) {
  for (const width of [1440, 390]) {
    test(`shots ${scheme} ${width}`, async ({ page }) => {
      await page.setViewportSize({ width, height: width > 800 ? 900 : 844 })
      await page.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' })
      await login(page)
      const name = (s: string) => `${DIR}/${s}-${scheme}-${width}.png`
      await expect(page.locator('.grid-link img').first()).toBeVisible()
      await page.waitForLoadState('networkidle')
      await page.screenshot({ path: name('gallery') })
      // Open a post linked to a Processing asset (flag "P").
      await page.locator('.grid-link:has(.flag-processing)').first().click()
      await expect(page.locator('.detail-frame img')).toBeVisible()
      await page.getByRole('tab', { name: 'Processing' }).click()
      await expect(page.getByRole('heading', { name: 'Storage and provenance' })).toBeVisible()
      await expect(page.getByRole('heading', { name: 'Comparisons' })).toBeVisible()
      await page.waitForLoadState('networkidle')
      const toggle = page.getByRole('button', { name: 'Show region boxes' })
      if (await toggle.isVisible()) await toggle.click()
      await page.screenshot({ path: name('detail'), fullPage: width < 800 })
      await page.goto('/upload')
      await expect(page.getByRole('heading', { name: 'Upload', exact: true })).toBeVisible()
      await page.screenshot({ path: name('upload'), fullPage: true })
      if (PICTURES) {
        // a queue with one accepted upload and one locally rejected file
        const f = uniqueVariant(pictures()[4 + (width % 7)]!, test.info().outputDir, `shot-${scheme}-${width}.jpg`)
        await page.getByTestId('file-input').setInputFiles([{ name: `shot-${scheme}-${width}.jpg`, mimeType: 'image/jpeg', buffer: readFileSync(f) }, { name: 'notes.gif', mimeType: 'image/gif', buffer: Buffer.from('GIF89a') }])
        await expect(page.locator('.qrow .srv').first()).toContainText('job succeeded', { timeout: 120_000 })
        await page.screenshot({ path: name('upload-queue'), fullPage: true })
        await page.goto('/posts')
        await expect(page.getByRole('region', { name: 'Upload queue' })).toBeVisible()
        await page.getByRole('button', { name: 'Expand upload queue' }).click()
        await page.waitForLoadState('networkidle')
        await page.screenshot({ path: name('queue-panel') })
      }
    })
  }
}

test('shots login', async ({ page }) => {
  await page.goto('/login')
  await page.screenshot({ path: `${DIR}/login-light-1440.png` })
})
