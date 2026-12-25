import { test } from '@playwright/test'
import { open, order, RIDER, way } from './fake'
for (const [w, h] of [[390, 1080], [1440, 900]] as const) test(`try ${w}`, async ({ page }) => {
  page.on('console', (m) => console.log(w, m.type(), m.text().slice(0, 300)))
  page.on('pageerror', (e) => console.log(w, 'ERR', e.message, e.stack?.slice(0, 600)))
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.setViewportSize({ width: w, height: h })
  const o = { ...order, rider: RIDER }
  await open(page, { order: o, events: way(o), tiles: 'live' })
  await page.waitForTimeout(6000)
  await page.screenshot({ path: `${process.env['OUT']}/try${w}.png` })
})
