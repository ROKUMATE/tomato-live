import { expect, type Page, test } from '@playwright/test'
import { tileMode, tiles } from './fake'
import { accessible } from './look'
import { Trip } from './server'

// Tracking on the real server, with an order that the test moves along.

const title = (page: Page, name: string | RegExp) => expect(page.getByRole('heading', { level: 1, name })).toBeVisible({ timeout: 10_000 })
const disc = (page: Page) => page.locator('section[aria-label=Map] [data-pin=rider]')
const where = async (page: Page) => {
  const box = await disc(page).boundingBox()
  return { x: box!.x, y: box!.y }
}
const halfway = { lat: 12.979, lng: 77.65 }

test('one order from PLACED to DELIVERED, live', async ({ page, request }) => {
  const problems: string[] = []
  const urls: string[] = []
  page.on('pageerror', (e) => problems.push(e.message))
  page.on('console', (m) => {
    if (m.type() === 'error') problems.push(m.text())
  })
  page.on('request', (r) => urls.push(r.url()))
  await page.setViewportSize({ width: 390, height: 844 })
  await tiles(page, tileMode())
  const trip = await Trip.start(request)

  await page.goto(trip.url)
  await title(page, 'Waiting for your payment')
  expect(page.url()).not.toContain('#') // the token left the address at once
  await page.getByRole('button', { name: /^Pay/ }).click()
  await title(page, /minutes?/)
  await expect(page.getByText('No rider yet')).toBeVisible()

  await trip.ready()
  await expect(page.getByText('Looking for a rider')).toBeVisible()
  await trip.ping({ lat: trip.order.pickup.lat + 0.004, lng: trip.order.pickup.lng })
  await trip.accept()
  await expect(page.getByText(/On the way to the restaurant since/)).toBeVisible()
  await expect(page.getByRole('heading', { level: 2, name: 'Rider 1' })).toBeVisible()
  await trip.ping(trip.order.pickup)
  await trip.pickUp()
  await expect(page.getByText(/On the way to you since/)).toBeVisible()
  await expect(page.locator('[aria-current=step]')).toContainText('Picked up')

  await expect(disc(page)).toBeVisible()
  const before = await where(page)
  await trip.ping(halfway)
  await expect(async () => expect(await where(page)).not.toEqual(before)).toPass({ timeout: 5000 })
  await accessible(page)

  await trip.ping(trip.order.dropoff)
  await trip.deliver()
  await title(page, 'Delivered')
  await expect(disc(page)).toBeHidden()
  await expect(page.locator('p[aria-live=polite].sr-only')).toContainText('Delivered at')

  expect(urls.filter((u) => /access_token|eyJ/.test(u))).toEqual([])
  expect(problems).toEqual([])
})

test('a lost connection says so, and catches up when it is back', async ({ page, request }) => {
  await tiles(page, tileMode())
  const trip = await Trip.start(request)
  await trip.pay()
  await page.goto(trip.url)
  await expect(page.getByText('No rider yet')).toBeVisible()
  await page.context().setOffline(true)
  await expect(page.getByText('No connection')).toBeVisible()
  await title(page, /minutes?/) // the last known time stays
  await trip.ready()
  await page.context().setOffline(false)
  await expect(page.getByText('Looking for a rider')).toBeVisible({ timeout: 35_000 })
  await expect(page.getByText('No connection')).toBeHidden()
})

test('a stream that breaks starts again, without losing what happened', async ({ page, request }) => {
  await tiles(page, tileMode())
  const trip = await Trip.start(request)
  let down = false
  let tries = 0
  await page.route('**/track', async (route) => {
    tries++
    if (down) await route.abort()
    else {
      // Ends after its first event, as when a proxy cuts it.
      down = true
      await route.fulfill({ status: 200, contentType: 'text/event-stream', body: ': hello\n\n' })
    }
  })
  await page.goto(trip.url)
  await title(page, 'Waiting for your payment')
  await trip.pay()
  await expect(page.getByText('No connection')).toBeVisible({ timeout: 20_000 })
  await page.unroute('**/track')
  await page.getByRole('button', { name: 'Try now' }).click()
  await title(page, /minutes?/)
  await expect(page.getByText('No connection')).toBeHidden()
  expect(tries).toBeGreaterThan(1)
})

test('without tiles a list takes the place of the map, and leaves when they come', async ({ page, request }) => {
  await tiles(page, 'none')
  const trip = await Trip.start(request)
  await trip.underway()
  await page.goto(trip.url)
  await title(page, /minutes?/) // long before we give up on the map
  await expect(page.getByText('The map can’t load right now.')).toBeVisible({ timeout: 10_000 })
  await expect(page.getByText('to go, in a straight line')).toBeVisible()
  await tiles(page, 'stub')
  await expect(page.getByText('The map can’t load right now.')).toBeHidden({ timeout: 25_000 })
  await expect(disc(page)).toBeVisible()
})

test('without WebGL the list is there at once', async ({ page, request }) => {
  await page.addInitScript(() => {
    HTMLCanvasElement.prototype.getContext = () => null
  })
  const trip = await Trip.start(request)
  await trip.underway()
  await page.goto(trip.url)
  await expect(page.getByText('The map can’t load right now.')).toBeVisible({ timeout: 4000 })
  await trip.deliver()
  await title(page, 'Delivered')
})

for (const reducedMotion of ['reduce', 'no-preference'] as const) {
  test(`the rider ${reducedMotion === 'reduce' ? 'jumps with reduced motion' : 'glides'}`, async ({ page, request }) => {
    await page.emulateMedia({ reducedMotion })
    await tiles(page, tileMode())
    const trip = await Trip.start(request)
    await trip.underway()
    await page.goto(trip.url)
    await expect(disc(page)).toBeVisible()
    const from = await where(page)
    await trip.ping({ lat: trip.order.pickup.lat + 0.005, lng: trip.order.pickup.lng + 0.004 })
    await expect(async () => expect(await where(page)).not.toEqual(from)).toPass({ timeout: 5000, intervals: [30] })
    const early = await where(page)
    await page.waitForTimeout(1500)
    const later = await where(page)
    if (reducedMotion === 'reduce') expect(later).toEqual(early)
    else expect(later).not.toEqual(early)
  })
}

test('everything works with the keyboard alone', async ({ page, request }) => {
  await tiles(page, tileMode())
  const trip = await Trip.start(request)
  await page.goto(trip.url)
  await title(page, 'Waiting for your payment')
  await page.keyboard.press('Tab')
  const pay = page.getByRole('button', { name: /^Pay/ })
  await expect(pay).toBeFocused()
  expect(await pay.evaluate((e) => getComputedStyle(e).outlineStyle)).toBe('solid')
  await page.keyboard.press('Enter')
  await title(page, /minutes?/)
  await page.keyboard.press('Tab')
  await expect(page.getByRole('link', { name: /OpenStreetMap/ })).toBeFocused() // the map itself takes no focus
})

test('without a token the page asks to sign in, and comes back', async ({ page, request }) => {
  const email = `web-${crypto.randomUUID()}@example.com`
  const account = await request.post('/api/auth/register', { data: { role: 'customer', name: 'Asha', email, password: 'correct-horse' } })
  expect(account.ok()).toBe(true)
  const trip = await Trip.start(request)

  await page.goto(`/orders/${trip.order.id}`)
  await title(page, 'Sign in')
  await accessible(page)
  await page.getByLabel('Email').fill(email)
  await page.getByLabel('Password').fill('wrong-password')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('alert')).toHaveText('Email or password is wrong.')
  await page.getByLabel('Password').fill('correct-horse')
  await page.keyboard.press('Enter')
  // It isn't this account's order.
  await expect(page).toHaveURL(new RegExp(`/orders/${trip.order.id}$`))
  await title(page, 'We can’t find this order')
  // A link with the right token, opened in the same tab.
  await page.evaluate((t) => (location.hash = `t=${t}`), trip.customer)
  await title(page, 'Waiting for your payment')
  expect(page.url()).not.toContain('#')
})
