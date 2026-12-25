import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { Point } from '../api/types'
import { Engine, type Parts } from './engine'
import type { Seen } from './trail'

// The engine on a map that only calculates: 100,000 px per degree, and it never moves.

vi.mock('maplibre-gl/dist/maplibre-gl-worker.mjs?worker&url', () => ({ default: '' }))
vi.mock('maplibre-gl', () => ({
  setWorkerUrl: () => undefined,
  LngLatBounds: class {
    extend() {
      return this
    }
  },
  Map: class {
    on = () => undefined
    addImage = () => undefined
    getSource = () => undefined
    cameraForBounds = () => undefined
    panBy = () => undefined
    getZoom = () => 13
    remove = () => undefined
    project = (p: Point | [number, number]) => (Array.isArray(p) ? { x: p[0] * 1e5, y: p[1] * 1e5 } : { x: p.lng * 1e5, y: p.lat * 1e5 })
  },
}))

beforeEach(() => {
  vi.useFakeTimers()
  vi.stubGlobal('matchMedia', () => ({ matches: false }))
  vi.stubGlobal('ResizeObserver', class {
    observe = () => undefined
    disconnect = () => undefined
  })
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

it('keeps every bend of the trail while the tab is in the background', () => {
  vi.stubGlobal('requestAnimationFrame', () => 0) // no frames
  const div = () => document.createElement('div')
  const parts: Parts = {
    door: div(), restaurant: div(), rider: div(), arrow: div(), doorPlate: div(), restaurantPlate: div(), riderPlate: div(),
    trail: document.createElementNS('http://www.w3.org/2000/svg', 'path'),
  }
  // Up, right, down: 100 m and more each.
  const way: Seen[] = [[0, 0], [0.002, 0], [0.002, 0.002], [0, 0.002]].map(([lat, lng], i) => ({ lat: lat!, lng: lng!, t: i * 5000 }))
  const scene = (n: number) => ({ door: { lat: 1, lng: 1 }, restaurant: { lat: 2, lng: 2 }, trail: way.slice(0, n) })
  const engine = new Engine(div(), div(), parts, scene(1), () => undefined)
  for (let n = 2; n <= way.length; n++) {
    engine.show(scene(n))
    vi.advanceTimersByTime(5000)
  }
  // The disc is still at the third, on its way to the last.
  expect(parts.trail.getAttribute('d')).toBe('M0.0 0.0 L0.0 200.0 L200.0 200.0 L200.0 200.0')
  engine.destroy()
})
