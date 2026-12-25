import { expect, test } from '@playwright/test'
import { failure, tileMode, tiles } from './fake'
import { accessible, noSidewaysScroll, WIDTHS } from './look'

const button = { name: /demo|Try again/ }

test('the home page fits every width and has no serious axe finding', async ({ page }) => {
  await page.goto('/')
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Food ready.Rider found.')
  await expect(page.getByRole('link', { name: 'API docs' })).toHaveAttribute('href', '/docs')
  for (const width of WIDTHS) {
    await page.setViewportSize({ width, height: width < 1024 ? 844 : 900 })
    await noSidewaysScroll(page)
    await expect(page.getByText('Nearest free rider', { exact: true }).filter({ visible: true })).toBeInViewport()
    if (width === 390 || width === 1440) await accessible(page)
  }
})

test('the button says when the demo is switched off', async ({ page }) => {
  await page.route('**/api/eval/actors', (r) => r.fulfill(failure(404, 'NOT_FOUND')))
  await page.goto('/')
  await page.getByRole('button', button).click()
  await expect(page.getByText('The demo is switched off on this server.')).toBeVisible()
  await expect(page.getByRole('button', button)).toBeDisabled()
  await accessible(page)
})

test('the button says why the demo did not start, and tries again', async ({ page }) => {
  let ok = false
  await page.route('**/api/eval/actors', (r) => (ok ? r.fallback() : r.fulfill(failure(503, 'LOCATION_STORE_UNAVAILABLE'))))
  await tiles(page, tileMode())
  await page.goto('/')
  await page.getByRole('button', button).click()
  await expect(page.getByText('The demo didn’t start: rider locations are not available right now. Wait a few seconds.')).toBeVisible()
  await accessible(page)
  ok = true
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page).toHaveURL(/\/orders\//)
})

test('the button starts an order that goes to DELIVERED by itself, across a reload', async ({ page }) => {
  test.setTimeout(180_000)
  await tiles(page, tileMode())
  const urls: string[] = []
  page.on('request', (r) => urls.push(r.url()))
  await page.goto('/')
  await page.getByRole('button', button).click()
  await expect(page).toHaveURL(/\/orders\/[0-9a-f-]+$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Waiting for your payment' })).toBeVisible()
  await expect(page.getByRole('heading', { level: 1, name: /minute/ })).toBeVisible({ timeout: 20_000 })
  await page.reload()
  await expect(page.getByText(/On the way to the restaurant since/)).toBeVisible({ timeout: 40_000 })
  await expect(page.getByText(/On the way to you since/)).toBeVisible({ timeout: 45_000 })
  await expect(page.getByRole('heading', { level: 1, name: 'Delivered' })).toBeVisible({ timeout: 80_000 })
  // The page's own requests: no token in any address.
  expect(urls.filter((u) => /token|eyJ/i.test(u))).toEqual([])
})
