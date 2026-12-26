import { defineConfig, devices } from '@playwright/test'

// The canvas's time zone, for the tests' own clock too.
process.env['TZ'] = 'Asia/Kolkata'

const BROWSER = (process.env['BROWSER'] ?? 'chromium') as 'chromium' | 'firefox' | 'webkit'

/** Against a running server: make web-e2e BASE_URL=… */
export default defineConfig({
  testDir: 'e2e',
  fullyParallel: true,
  forbidOnly: !!process.env['CI'],
  retries: process.env['CI'] ? 1 : 0,
  // Outside CI too: more browsers at once overheat a laptop.
  workers: 2,
  reporter: process.env['CI'] ? [['list'], ['html', { open: 'never' }]] : 'list',
  // Chromium, unless BROWSER says otherwise: browsers.yml tries the others.
  projects: [{ name: BROWSER, use: { ...devices[{ chromium: 'Desktop Chrome', firefox: 'Desktop Firefox', webkit: 'Desktop Safari' }[BROWSER]] } }],
  use: {
    baseURL: process.env['BASE_URL'] ?? 'http://localhost:8080',
    timezoneId: 'Asia/Kolkata',
    trace: 'retain-on-failure',
  },
})
