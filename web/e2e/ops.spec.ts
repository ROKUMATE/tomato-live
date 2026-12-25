import { expect, type Route, test } from '@playwright/test'
import type { Order } from '../src/api/types'
import { openPage, type PageState, pageStates } from './pages'

const city = pageStates.find((s) => s.page === 'ops' && s.name === 'busy')!
// Two waiting orders 200 m apart: two squares from close by, one from afar.
const { orders } = city.answers['/api/orders'] as { orders: Order[] }
const waiting = orders.filter((o) => o.status === 'READY' && o.rider_id === null).slice(0, 2)
const near = waiting.map((o, i) => ({ ...o, pickup: { lat: 12.9716 + i * 0.0018, lng: 77.6412 } }))
const busy: PageState = { ...city, answers: { ...city.answers, '/api/orders': { orders: near, next_cursor: null, leftovers: 0 } } }

test('the map shows the whole city, also when the riders come after the orders', async ({ page, context }) => {
  // Which squares are merged follows from the zoom.
  const squares = (p: typeof page) => p.locator('section[aria-label=Map]').getAttribute('data-squares')
  const riders = (p: typeof page) => expect(p.locator('section[aria-label=Map]')).toHaveAttribute('data-riders', '100')
  await page.setViewportSize({ width: 1440, height: 900 })
  await openPage(page, busy)
  await riders(page)
  const right = await squares(page)
  expect(right).toContain('+')

  const late = await context.newPage()
  await late.setViewportSize({ width: 1440, height: 900 })
  let answer = () => {}
  const wait = new Promise<void>((done) => (answer = done))
  const json = busy.answers['/ops/riders']
  await openPage(late, { ...busy, answers: { ...busy.answers, '/ops/riders': async (r: Route) => {
    await wait
    await r.fulfill({ json })
  } } })
  await expect.poll(() => squares(late)).not.toBeNull()
  await late.waitForTimeout(500)
  expect(await squares(late)).not.toBe(right) // around the orders alone
  answer()
  await riders(late)
  await expect.poll(() => squares(late)).toBe(right)
})
