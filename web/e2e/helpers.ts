import { readFileSync } from 'node:fs'
import { expect, type Page } from '@playwright/test'

// Tokens are read at run time from files (never committed or logged).
const TOKEN_FILES = {
  client: process.env.BOOELUO_E2E_CLIENT_TOKEN_FILE,
  admin: process.env.BOOELUO_E2E_ADMIN_TOKEN_FILE,
}

export function token(role: 'client' | 'admin'): string {
  const f = TOKEN_FILES[role]
  if (!f) throw new Error(`set BOOELUO_E2E_${role.toUpperCase()}_TOKEN_FILE`)
  return readFileSync(f, 'utf8').trim()
}

export const PICTURES = process.env.BOOELUO_E2E_PICTURES ?? ''

export async function login(page: Page, role: 'client' | 'admin' = 'client', next = '/posts'): Promise<void> {
  await page.goto(`/login?next=${encodeURIComponent(next)}`)
  await page.getByLabel('API token').fill(token(role))
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.locator('.topbar')).toBeVisible()
  // The token is not kept anywhere in the page.
  const stored = await page.evaluate(() => JSON.stringify({ ...localStorage }) + JSON.stringify({ ...sessionStorage }) + document.cookie)
  expect(stored).not.toContain(token(role))
}

import { execFileSync } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { mkdirSync, readdirSync } from 'node:fs'
import { join } from 'node:path'

/** Local JPEG/PNG fixtures (never committed). */
export function pictures(): string[] {
  if (!PICTURES) throw new Error('set BOOELUO_E2E_PICTURES to a directory of local JPEG/PNG fixtures')
  return readdirSync(PICTURES)
    .filter((f) => /\.(jpe?g|png)$/i.test(f))
    .sort()
    .map((f) => join(PICTURES, f))
}

/**
 * A unique variant of a local fixture: one pixel changed and re-encoded
 * (Pillow, like env/c1-seed-mock.sh), so the disposable Booru stores a new
 * post instead of binding an existing one (duplicate_existing). Metadata-only
 * changes are not enough: the Booru strips them and the bytes match again.
 */
export function uniqueVariant(src: string, dir: string, name: string): string {
  mkdirSync(dir, { recursive: true })
  const out = join(dir, name)
  const nonce = randomBytes(3)
  const py = [
    'import sys',
    'from PIL import Image',
    'im = Image.open(sys.argv[1]); fmt = im.format; im = im.convert("RGB")',
    'im.putpixel((0, 0), (int(sys.argv[3]), int(sys.argv[4]), int(sys.argv[5])))',
    'im.save(sys.argv[2], "PNG" if fmt == "PNG" else "JPEG", quality=92)',
  ].join('\n')
  execFileSync('python3', ['-I', '-c', py, src, out, String(nonce[0]), String(nonce[1]), String(nonce[2])])
  return out
}
