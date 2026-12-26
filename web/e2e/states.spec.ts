import { expect, test } from '@playwright/test'
import { eventOf, NOW, open, order } from './fake'
import { accessible, noSidewaysScroll, WIDTHS } from './look'
import { openPage, pageStates } from './pages'
import { states } from './states'

test.use({ contextOptions: { reducedMotion: 'reduce' } })

for (const state of states) {
  test(`the tracking page: ${state.name}`, async ({ page }) => {
    const problems: string[] = []
    page.on('pageerror', (e) => problems.push(e.message))
    await page.setViewportSize({ width: 390, height: 844 })
    await open(page, state)
    await state.then?.(page)
    await expect(page.getByRole('heading', { level: 1, name: state.heading, exact: true })).toBeVisible()
    for (const text of state.says) await expect(page.getByText(text).first()).toBeAttached()
    if (state.name === 'arrow') await expect(page.locator('section[aria-label=Map] [data-arrow] svg')).toBeVisible()
    for (const width of WIDTHS) {
      await page.setViewportSize({ width, height: width < 1024 ? 844 : 900 })
      await noSidewaysScroll(page)
      if (width === 390 || width === 1440) await accessible(page)
    }
    expect(problems).toEqual([])
  })
}

test('a payment shows, although the restaurant has yet to accept and no event says so', async ({ page }) => {
  const unpaid = { ...order, status: 'PLACED' as const, payment_status: 'PENDING' as const, accepted_at: null, ready_at: null, picked_up_at: null, promised_at: null, rider: null, rider_name: null }
  const headers = { Date: new Date(NOW).toUTCString() }
  let reads = 0
  let streams = 0
  await open(page, {
    order: unpaid,
    // The page's own read, and the one after the snapshot, come before the payment.
    read: (r) => r.fulfill({ headers, json: ++reads > 2 ? { ...unpaid, payment_status: 'PAID' } : unpaid }),
    stream: async (r) => {
      if (streams++ > 0) return new Promise<void>(() => undefined) // or a new snapshot would tell
      const events = [eventOf(unpaid), eventOf(unpaid, 'eta')]
      await r.fulfill({
        headers: { ...headers, 'Content-Type': 'text/event-stream' },
        body: events.map((e) => `event: ${e.type}\ndata: ${JSON.stringify(e)}\n\n`).join(''),
      })
    },
  })
  await expect(page.getByRole('heading', { level: 1, name: 'Waiting for the restaurant' })).toBeVisible()
})

for (const state of pageStates) {
  test(`the ${state.page} page: ${state.name}`, async ({ page }) => {
    const problems: string[] = []
    const addresses: string[] = []
    page.on('pageerror', (e) => problems.push(e.message))
    page.on('request', (r) => addresses.push(r.url()))
    await page.setViewportSize({ width: 1440, height: 900 })
    await openPage(page, state)
    await expect(page.getByRole('heading', { level: 1, name: state.heading })).toBeVisible()
    for (const text of state.says) await expect(page.getByText(text).first()).toBeAttached()
    for (const width of [...WIDTHS].reverse()) {
      await page.setViewportSize({ width, height: width < 1024 ? 844 : 900 })
      await noSidewaysScroll(page)
      if (width === 390 || width === 1440) await accessible(page)
    }
    expect(problems).toEqual([])
    // Tokens are never in an address, nor in ours after opening.
    expect(addresses.filter((u) => /made\.|token/.test(u))).toEqual([])
    expect(page.url()).not.toContain('#')
  })
}
