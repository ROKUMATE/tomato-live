import { expect, type Locator, type Page, test } from '@playwright/test'
import { tileMode, tiles } from './fake'
import { noSidewaysScroll } from './look'

// The whole demo on the real server.

const column = (page: Page, name: string): Locator => page.getByRole('region', { name, exact: true })
const now = (page: Page, stage: string) => expect(page.getByRole('list', { name: 'Progress' }).first().locator('[aria-current=step]')).toHaveText(stage, { timeout: 20_000 })
const press = (page: Page, name: string | RegExp) => page.getByRole('button', { name, exact: typeof name === 'string' }).click({ timeout: 20_000 })

const token = /eyJ|token=/

test.beforeEach(async ({ page }) => {
  await tiles(page, tileMode())
})

test('one order by clicking, from the home page to the summary', async ({ page }) => {
  const addresses: string[] = []
  page.on('request', (r) => addresses.push(r.url()))
  await page.setViewportSize({ width: 1440, height: 832 })
  await page.goto('/')
  await press(page, 'Start live demo')
  await expect(page).toHaveURL(/\/demo$/)
  await now(page, 'Placed')
  await expect(column(page, 'Customer').getByText('Your turn')).toBeVisible()
  await press(page, /^Pay ₹/)
  await now(page, 'Preparing')
  await expect(column(page, 'Restaurant').getByText('Your turn')).toBeVisible()
  await press(page, 'Food is ready')
  await now(page, 'Offered')
  await expect(column(page, 'Rider').getByRole('timer')).toBeVisible({ timeout: 15_000 })
  await expect(column(page, 'Ops').getByText('ready, no rider yet')).toBeVisible()
  await press(page, 'Accept')
  await now(page, 'To the restaurant')
  await expect(column(page, 'Restaurant').getByText(/Rider \d+ is coming/)).toBeVisible()
  await press(page, 'Picked up')
  await now(page, 'On the way')
  await expect(column(page, 'Rider').getByText(/^[\d.]+ k?m$/)).toBeVisible({ timeout: 10_000 })
  await press(page, 'Delivered')
  await now(page, 'Delivered')
  const summary = column(page, 'Summary')
  await expect(summary.getByRole('heading', { name: /^Delivered in (\d+ min )?\d+ s$|^Delivered in \d+ min$/ })).toBeVisible()
  await expect(summary.getByText('Rider found')).toBeVisible()
  await expect(summary.getByRole('link', { name: 'API docs' })).toHaveAttribute('href', '/docs')
  await expect(summary.getByRole('link', { name: 'GitHub repo' })).toHaveAttribute('href', /github\.com/)
  // The last calls of all four that changed something, with their real address and status. Ops only asks.
  await expect(column(page, 'Customer').getByText('POST /api/payments/mock/pay · 200', { exact: true })).toBeVisible()
  const id = '[0-9a-f-]{36}'
  await expect(column(page, 'Restaurant').getByText(new RegExp(`^POST /api/orders/${id}/status READY · 200$`))).toBeVisible()
  await expect(column(page, 'Rider').getByText(new RegExp(`^POST /api/orders/${id}/status DELIVERED · 200$`))).toBeVisible()
  await expect(column(page, 'Ops').getByText(/^GET .+ · 200$/)).toBeVisible()
  await summary.getByRole('button', { name: 'Start again' }).click()
  await now(page, 'Placed')
  expect(addresses.filter((u) => token.test(u))).toEqual([])
})

test('“Play it for me” takes it to the end, across a reload', async ({ page }, info) => {
  test.setTimeout(200_000)
  await page.goto('/demo')
  await press(page, 'Play it for me')
  const began = Date.now()
  await now(page, 'Preparing')
  await page.reload()
  await expect(page.getByRole('button', { name: 'Take over' })).toBeVisible()
  await expect(column(page, 'Summary').getByRole('heading')).toHaveText(/^Delivered in/, { timeout: 170_000 })
  const seconds = Math.round((Date.now() - began) / 1000)
  info.annotations.push({ type: 'took', description: `${seconds} s` })
  console.log(`“Play it for me” took ${seconds} s`)
  expect(seconds).toBeLessThan(150)
})

test('one press by the visitor takes over', async ({ page }) => {
  await page.goto('/demo')
  await press(page, 'Play it for me')
  await expect(page.getByRole('button', { name: 'Take over' })).toBeVisible()
  await press(page, /^Pay ₹/)
  await expect(page.getByRole('button', { name: 'Play it for me' })).toBeVisible()
  await now(page, 'Preparing')
  await page.waitForTimeout(12_000) // the player would have pressed after 10 s
  await now(page, 'Preparing')
})

test('an offer that nobody takes goes to the next rider, and the page says so', async ({ page }) => {
  test.setTimeout(120_000)
  await page.goto('/demo')
  await press(page, /^Pay ₹/)
  await press(page, 'Food is ready')
  await expect(page.getByRole('timer')).toBeVisible({ timeout: 20_000 })
  await expect(column(page, 'Rider').getByText(/The offer ran out at \d+:\d\d [ap]m/)).toBeVisible({ timeout: 45_000 })
  await expect(page.getByRole('timer')).toBeVisible({ timeout: 45_000 })
  await press(page, 'Accept')
  await now(page, 'To the restaurant')
})

test('a reload in the middle goes on where it was', async ({ page }) => {
  await page.goto('/demo')
  await press(page, /^Pay ₹/)
  await press(page, 'Food is ready')
  await press(page, 'Accept')
  await now(page, 'To the restaurant')
  const code = await column(page, 'Restaurant').getByRole('heading', { level: 3 }).textContent()
  await page.reload()
  await now(page, 'To the restaurant')
  await expect(column(page, 'Restaurant').getByRole('heading', { level: 3 })).toHaveText(code!)
  await press(page, 'Picked up')
  await now(page, 'On the way')
})

test('two demos at once don’t disturb each other', async ({ page, context }) => {
  test.setTimeout(90_000)
  const other = await context.newPage()
  await tiles(other, tileMode())
  await Promise.all([page.goto('/demo'), other.goto('/demo')])
  const codeOf = (p: Page) => column(p, 'Restaurant').getByRole('heading', { level: 3 }).textContent()
  expect(await codeOf(page)).not.toBe(await codeOf(other))
  await press(page, /^Pay ₹/)
  await press(other, /^Pay ₹/)
  await press(other, 'Food is ready')
  await press(other, 'Accept')
  await now(other, 'To the restaurant')
  await now(page, 'Preparing')
  await press(page, 'Food is ready')
  await press(page, 'Accept')
  await press(page, 'Picked up')
  await now(page, 'On the way')
  await now(other, 'To the restaurant')
  await press(other, 'Picked up')
  await press(other, 'Delivered')
  await now(other, 'Delivered')
  await now(page, 'On the way')
})

test('every column opens full screen, and the rider’s page never asks where the browser is', async ({ page, context }) => {
  test.setTimeout(90_000)
  await context.addInitScript(() => {
    navigator.geolocation.watchPosition = () => {
      document.title = 'ASKED'
      return 0
    }
  })
  const open = async (name: string) => {
    const link = column(page, name).getByRole('link', { name: 'Open full screen' })
    await expect(link).toHaveAttribute('rel', /noopener/)
    const [tab] = await Promise.all([context.waitForEvent('page'), link.click()])
    await tiles(tab, tileMode())
    await tab.waitForLoadState()
    expect(tab.url()).not.toContain('#')
    expect(await tab.evaluate(() => window.opener === null)).toBe(true)
    return tab
  }
  await page.goto('/demo')
  await press(page, /^Pay ₹/)
  const customer = await open('Customer')
  await expect(customer.getByRole('heading', { level: 1, name: /minute/ })).toBeVisible({ timeout: 15_000 })
  const kitchen = await open('Restaurant')
  await kitchen.getByRole('button', { name: /^Food is ready/ }).click()
  await page.bringToFront()
  await expect(column(page, 'Rider').getByRole('timer')).toBeVisible({ timeout: 20_000 })
  const rider = await open('Rider')
  // Accepted there, and the demo follows.
  await rider.getByRole('button', { name: 'Accept' }).click({ timeout: 20_000 })
  await now(page, 'To the restaurant')
  // It moves: the demo tells it where the rider is, also from the background.
  const title = rider.getByRole('heading', { level: 1 })
  await expect(title).toHaveText(/ to pickup$/, { timeout: 15_000 })
  const before = await title.textContent()
  await expect(title).not.toHaveText(before!, { timeout: 20_000 })
  await expect(rider).not.toHaveTitle('ASKED')
  const ops = await open('Ops')
  await expect(ops.getByRole('heading', { level: 1, name: 'Tomato ops' })).toBeVisible()
  await expect(ops.getByText('riders online')).toBeVisible({ timeout: 15_000 })
})

test('on a phone: one role at a time, and the tabs follow the turn', async ({ page }) => {
  test.setTimeout(90_000)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/demo')
  const open = page.getByRole('tab', { selected: true })
  await expect(open).toHaveText(/Customer/, { timeout: 20_000 })
  await noSidewaysScroll(page)
  await press(page, /^Pay ₹/)
  await expect(open).toHaveText(/Restaurant/, { timeout: 15_000 })
  // A tab that somebody has just chosen stays for 10 s, whatever happens.
  await page.getByRole('button', { name: 'Food is ready' }).waitFor()
  const chosen = Date.now()
  await page.getByRole('tab', { name: /Ops/ }).click()
  await page.getByRole('tab', { name: /Restaurant/ }).click()
  await press(page, 'Food is ready')
  await page.waitForTimeout(4000)
  await expect(open).toHaveText(/Restaurant/)
  await expect(open).toHaveText(/Rider/, { timeout: 15_000 })
  expect(Date.now() - chosen).toBeGreaterThan(9000)
  await press(page, 'Accept')
  await press(page, 'Picked up')
  await noSidewaysScroll(page)
  await press(page, 'Delivered')
  await expect(page.getByRole('heading', { name: /^Delivered in/ })).toBeVisible({ timeout: 15_000 })
  await noSidewaysScroll(page)
})
