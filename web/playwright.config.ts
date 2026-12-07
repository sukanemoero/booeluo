import { existsSync } from 'node:fs'
import { defineConfig, devices } from '@playwright/test'

// E2E runs against a real API (default: the local MOCK stack on
// 127.0.0.1:55760) through the Vite dev server's same-origin proxy.
// Browser: Playwright's own Chromium when installed, otherwise a system
// Chromium-based browser (PW_CHROMIUM_PATH, or the first one found).
function chromiumPath(): string | undefined {
  if (process.env.PW_CHROMIUM_PATH) return process.env.PW_CHROMIUM_PATH
  for (const p of ['/usr/bin/chromium', '/usr/bin/chromium-browser', '/usr/bin/google-chrome', '/usr/bin/brave']) {
    if (existsSync(p)) return p
  }
  return undefined
}
const executablePath = process.env.PW_USE_BUNDLED ? undefined : chromiumPath()

export default defineConfig({
  testDir: './e2e',
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 120_000,
  expect: { timeout: 15_000 },
  reporter: [['list'], ['html', { open: 'never', outputFolder: 'playwright-report' }]],
  use: {
    baseURL: 'http://127.0.0.1:5173',
    // Never record traces or videos: the sign-in form receives a token.
    trace: 'off',
    video: 'off',
    screenshot: 'only-on-failure',
    launchOptions: executablePath ? { executablePath } : {},
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 } } }],
  webServer: {
    command: 'pnpm exec vite --host 127.0.0.1 --port 5173 --strictPort',
    url: 'http://127.0.0.1:5173/login',
    reuseExistingServer: true,
    timeout: 60_000,
  },
})
