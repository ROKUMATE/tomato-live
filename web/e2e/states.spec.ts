import { expect, test } from '@playwright/test'
import { open } from './fake'
import { accessible, noSidewaysScroll, WIDTHS } from './look'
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
