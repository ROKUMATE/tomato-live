import { expect, type Page, test } from '@playwright/test'
import { openPage, type PageState, pageStates } from './pages'

// Everything can be done without a mouse. Tab stops at what can be pressed, and one can
// see where one is.

const find = (page: PageState['page'], name: string) => pageStates.find((s) => s.page === page && s.name === name)!

/** Presses Tab until something has this name. */
async function tabTo(page: Page, name: string | RegExp): Promise<void> {
  const target = page.getByRole('button', { name }).or(page.getByRole('link', { name })).or(page.getByRole('tab', { name })).first()
  for (let i = 0; i < 40; i++) {
    await page.keyboard.press('Tab')
    if (await target.evaluate((e) => e === document.activeElement)) {
      expect(await target.evaluate((e) => getComputedStyle(e).outlineStyle)).not.toBe('none')
      return
    }
  }
  throw new Error(`Tab never reached ${String(name)}`)
}
const posted = (page: Page, path: string | RegExp) => page.waitForRequest((r) => r.method() === 'POST' && new RegExp(path).test(r.url()))

test('a rider accepts and declines with the keyboard', async ({ page }) => {
  await openPage(page, find('rider', 'offer'))
  await tabTo(page, 'Decline')
  await tabTo(page, 'Accept')
  const accept = posted(page, /\/accept$/)
  await page.keyboard.press('Enter')
  await accept
})

test('a restaurant marks food ready and cancels, and Enter twice cancels nothing', async ({ page }) => {
  await openPage(page, find('restaurant', 'full'))
  await tabTo(page, 'Cancel order')
  await page.keyboard.press('Enter')
  // The safe answer has the focus.
  await expect(page.getByRole('button', { name: 'Keep it' })).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page.getByRole('button', { name: 'Cancel order' })).toBeVisible()
  await tabTo(page, 'Cancel order')
  await page.keyboard.press('Enter')
  await page.keyboard.press('Shift+Tab')
  const cancel = posted(page, /\/status$/)
  await page.keyboard.press('Enter')
  expect((await cancel).postDataJSON()).toEqual({ status: 'CANCELLED' })
  await tabTo(page, 'Food is ready, order D81F')
  const ready = posted(page, /\/status$/)
  await page.keyboard.press('Space')
  expect((await ready).postDataJSON()).toEqual({ status: 'READY' })
})

test('ops moves the map with the keyboard', async ({ page }) => {
  await openPage(page, find('ops', 'busy'))
  const squares = () => page.getByRole('region', { name: 'Map' }).getAttribute('data-squares')
  await expect.poll(squares).not.toBeNull()
  const before = await squares()
  expect(before).toContain('+')
  await tabTo(page, 'Zoom in')
  for (let i = 0; i < 4; i++) {
    await page.keyboard.press('Enter')
    await page.waitForTimeout(700)
  }
  expect(await squares()).not.toBe(before) // the merged squares come apart
})

test('the demo’s tabs work with arrows, and the button can be reached', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await openPage(page, find('demo', 'preparing'))
  await expect(page.getByRole('tab', { selected: true })).toHaveText(/Restaurant/)
  await tabTo(page, /Restaurant/)
  await page.keyboard.press('ArrowRight')
  await expect(page.getByRole('tab', { selected: true })).toHaveText('Rider')
  await expect(page.getByRole('tabpanel', { name: 'Rider' })).toBeVisible()
  await page.keyboard.press('End')
  await expect(page.getByRole('tab', { name: 'Ops' })).toBeFocused()
  await page.keyboard.press('Home')
  await page.keyboard.press('ArrowRight')
  await tabTo(page, 'Food is ready')
  const ready = posted(page, /\/status$/)
  await page.keyboard.press('Enter')
  await ready
})
