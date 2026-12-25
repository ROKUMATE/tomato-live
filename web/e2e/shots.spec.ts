import { test } from '@playwright/test'
import { open } from './fake'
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
