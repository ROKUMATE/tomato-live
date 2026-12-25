import { expect, test } from '@playwright/test'
import { cityRiders, openPage, pageStates } from './pages'

// How smooth ops is with 500 riders who all move. FPS=1 make web-e2e ARGS=fps.spec.ts
test.skip(!process.env['FPS'], 'only with FPS=1')
// A real graphics card where there is one. Without, this measures the processor.
test.use({ launchOptions: { args: ['--use-angle=metal', '--enable-gpu', '--ignore-gpu-blocklist'] }, deviceScaleFactor: 2, viewport: { width: 1440, height: 900 } })

const SECONDS = 20

test('ops with 500 moving riders', async ({ page }) => {
  test.setTimeout(60_000)
  const state = pageStates.find((s) => s.page === 'ops' && s.name === 'busy')!
  const riders = cityRiders(500)
  const ways = riders.map((_, i) => ({ lat: Math.sin(i) * 0.0004, lng: Math.cos(i) * 0.0004 })) // 45 m in 5 s
  let round = 0
  await openPage(page, {
    ...state,
    answers: { ...state.answers, '/ops/riders': (r: import('@playwright/test').Route) => {
      round++
      return r.fulfill({ json: { complete: true, riders: riders.map((x, i) => ({ ...x, lat: x.lat! + ways[i]!.lat * round, lng: x.lng! + ways[i]!.lng * round })) } })
    } },
  })
  await expect(page.locator('section[aria-label=Map]')).toHaveAttribute('data-riders', '500')
  await page.waitForTimeout(6000) // the second answer, so that everybody moves
  const gpu = await page.evaluate(() => {
    const gl = document.createElement('canvas').getContext('webgl')
    const info = gl?.getExtension('WEBGL_debug_renderer_info')
    return info ? String(gl?.getParameter(info.UNMASKED_RENDERER_WEBGL)) : 'unknown'
  })
  const frames = page.evaluate((ms) => new Promise<number[]>((done) => {
    const out: number[] = []
    const start = performance.now()
    let last = start
    const step = (now: number) => {
      out.push(now - last)
      last = now
      if (now - start < ms) requestAnimationFrame(step)
      else done(out.slice(1))
    }
    requestAnimationFrame(step)
  }), SECONDS * 1000)
  // For the second half somebody also moves the map.
  await page.waitForTimeout(SECONDS * 500)
  await page.mouse.move(500, 500)
  await page.mouse.down()
  for (let i = 0; i < 60; i++) await page.mouse.move(500 + 150 * Math.sin(i / 6), 500 + 100 * Math.cos(i / 6) - 100, { steps: 4 })
  await page.mouse.up()
  const all = (await frames).sort((a, b) => a - b)
  const at = (part: number) => all[Math.floor(all.length * part)]!.toFixed(1)
  console.log(`${gpu}\n${(all.length / SECONDS).toFixed(1)} frames a second, answers ${round}. Frame: middle ${at(0.5)} ms, 95% ${at(0.95)} ms, 99% ${at(0.99)} ms, longest ${all.at(-1)!.toFixed(1)} ms`)
  expect(all.length / SECONDS).toBeGreaterThan(30)
})
