import { type Route, test } from '@playwright/test'
import { failure, open } from './fake'
import { settled } from './look'
import { states } from './states'

// Pictures of every state, to look at: SHOTS=folder TILES=live make web-e2e ARGS=shots
const folder = process.env['SHOTS']
test.skip(!folder, 'only with SHOTS=folder')
test.use({ contextOptions: { reducedMotion: 'reduce' } })

for (const [width, height] of [[390, 844], [1440, 900]] as const) {
  for (const state of states) {
    test(`${state.name} at ${width}`, async ({ page }) => {
      await page.setViewportSize({ width, height })
      await open(page, state)
      await page.getByRole('heading', { level: 1 }).waitFor()
      await settled(page)
      await state.then?.(page)
      await page.mouse.move(0, 0)
      // Not fullPage: it makes the window 1 px wide for a moment, and the map follows.
      if (width < 1024) await page.setViewportSize({ width, height: await page.evaluate(() => document.documentElement.scrollHeight) })
      await page.waitForTimeout(1200)
      await page.screenshot({ path: `${folder}/tracking-${state.name}-${width}.png` })
    })
  }
}

const home: [string, ((r: Route) => Promise<void>) | null][] = [
  ['ready', null],
  ['starting', () => new Promise(() => undefined)],
  ['off', (r) => r.fulfill(failure(404, 'NOT_FOUND'))],
  ['failed', (r) => r.fulfill(failure(503, 'LOCATION_STORE_UNAVAILABLE'))],
]

for (const [width, height] of [[390, 846], [1440, 900]] as const) {
  for (const [name, answer] of home) {
    test(`home ${name} at ${width}`, async ({ page }) => {
      await page.setViewportSize({ width, height })
      if (answer) await page.route('**/api/eval/actors', answer)
      await page.goto('/')
      if (answer) await page.getByRole('button').click()
      await page.mouse.move(0, 0)
      await settled(page)
      await page.waitForTimeout(500)
      await page.screenshot({ path: `${folder}/home-${name}-${width}.png` })
    })
  }
}
