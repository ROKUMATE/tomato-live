import { describe, expect, it } from 'vitest'
import { frame, nudge, padding } from './camera'
import { arrowAt, type Box, boxAround, type Pin, placePlates, places, touches } from './place'
import { GAP, lines, remember, type Seen } from './trail'

/** The boxes, not only their numbers. */
const boxes = (pins: Pin[], ...rest: [typeof size, ...unknown[]]): (Box | null)[] =>
  placePlates(pins, rest[0], undefined, rest[1] as Box[] | undefined).map((n, i) => (n === null ? null : (places(pins[i]!)[n] ?? null)))

const size = { w: 390, h: 400 }
const door: Pin = { at: { x: 313, y: 104 }, half: 20, reach: 27, plate: { w: 91, h: 28 } }
const rider: Pin = { at: { x: 86, y: 168 }, half: 20.5, reach: 28, plate: { w: 112, h: 46 } }
const hotel: Pin = { at: { x: 59, y: 338 }, half: 15, reach: 21, plate: { w: 202, h: 28 } }

describe('plates', () => {
  it('stand where the canvas has them', () => {
    const [d, r, h] = boxes([door, rider, hotel], size)
    expect(d).toMatchObject({ x: 195, y: 90 }) // left: there is no room on the right
    expect(r).toMatchObject({ x: 114, y: 145 })
    expect(h).toMatchObject({ x: 80, y: 324 })
  })
  it('never touch a pin, another plate or the edge, wherever the rider is', () => {
    let left = 0
    for (let x = 20; x < 380; x += 12) {
      for (let y = 70; y < 370; y += 12) {
        const pins = [door, { ...rider, at: { x, y } }, hotel]
        const found = boxes(pins, size)
        found.forEach((b, i) => {
          if (!b) {
            left++
            return
          }
          expect(b.x >= 8 && b.x + b.w <= 382 && b.y >= 60 && b.y + b.h <= 376).toBe(true)
          for (const p of pins) expect(touches(b, boxAround(p.at, p.half))).toBe(false)
          found.forEach((other, j) => i !== j && other && expect(touches(b, other)).toBe(false))
        })
      }
    }
    expect(left).toBeGreaterThan(0) // there are such places, and the list has the fact
    expect(left).toBeLessThan(200)
  })
  it('stand one above the other when the rider is at the restaurant', () => {
    const at = hotel.at
    const both = [door, { ...rider, at, half: 28, reach: 36 }, { ...hotel, half: 28, reach: 36 }]
    expect(boxes(both, size).slice(1)).toMatchObject([{ x: 95, y: 315 }, { x: 88, y: 285 }])
  })
  it('give way in the order door, rider, restaurant', () => {
    const near = { ...hotel, at: { x: door.at.x - 200, y: door.at.y + 95 } }
    const first = { ...door, at: { x: near.at.x, y: near.at.y - 20 } }
    const [d, h] = placePlates([first, near], size)
    expect(d).toBe(0)
    expect(h).not.toBe(0)
    expect(placePlates([near, first], size)[0]).toBe(0)
  })
  it('keep clear of what else is blocked', () => {
    const [free] = boxes([rider], size)
    const [moved] = boxes([rider], size, [free!])
    expect(moved && touches(moved, free!)).toBe(false)
  })
})

describe('the arrow at the edge', () => {
  const f = { x: 0, y: 64, w: 390, h: 284 }
  it('stands on the line to the rider', () => {
    expect(arrowAt({ x: 195, y: -500 }, f)).toEqual({ at: { x: 195, y: 64 }, angle: 0 })
    expect(arrowAt({ x: 2000, y: 206 }, f)).toEqual({ at: { x: 390, y: 206 }, angle: 90 })
    const { at, angle } = arrowAt({ x: -805, y: 1206 }, f)
    expect(at.y).toBe(348)
    expect(at.x).toBeCloseTo(53)
    expect(angle).toBeCloseTo(-135)
  })
})

describe('the camera', () => {
  const f = frame(size, false)
  const others = [door.at, hotel.at]
  it('stays still while everybody is inside', () => {
    expect(nudge(rider.at, others, f)).toEqual({ x: 0, y: 0 })
  })
  it('moves just enough', () => {
    expect(nudge({ x: 14, y: 200 }, [{ x: 100, y: 200 }], f)).toEqual({ x: -10, y: 0 })
  })
  it('zooms out when moving would lose somebody', () => {
    expect(nudge({ x: 14, y: 200 }, [{ x: 360, y: 200 }], f)).toBeNull()
  })
  it('leaves room for the map at every width', () => {
    expect(padding({ w: 1440, h: 900 }, true)).toEqual({ left: 660, right: 220, top: 170, bottom: 150 })
    for (const w of [1024, 1100, 1280]) {
      const p = padding({ w, h: 700 }, true)
      expect(w - p.left - p.right).toBeGreaterThan(330)
      expect(p.left).toBeGreaterThanOrEqual(560)
    }
  })
})

describe('the trail', () => {
  const seen = (...at: number[]): Seen[] => at.map((t) => ({ lat: t, lng: 0, t: t * 1000 }))
  it('is one line while positions keep coming', () => {
    expect(lines(seen(0, 5, 10, 30)).map((l) => l.length)).toEqual([4])
  })
  it('stays open after more than 20 s of silence', () => {
    expect(GAP).toBe(20_000)
    expect(lines(seen(0, 5, 26, 31, 36)).map((l) => l.map((p) => p.lat))).toEqual([[0, 5], [26, 31, 36]])
  })
  it('draws nothing for one lonely position', () => {
    expect(lines(seen(0, 30, 60, 65))).toHaveLength(1)
    expect(lines(seen(0))).toEqual([])
  })
  it('ignores what it knows and what is older', () => {
    const trail = seen(0, 5)
    expect(remember(trail, seen(5)[0]!)).toBe(trail)
    expect(remember(trail, seen(3)[0]!)).toBe(trail)
    expect(remember(trail, seen(9)[0]!)).toHaveLength(3)
  })
})
