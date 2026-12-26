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
  await expect(page).toHaveURL(/\/demo$/)
})
