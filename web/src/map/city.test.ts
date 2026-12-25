import { describe, expect, it, vi } from 'vitest'
import { areas, CELL, holds, widthAt } from './cells'
import { oneCity } from './city'
import { merge } from './merge'

vi.mock('maplibre-gl/dist/maplibre-gl-worker.mjs?worker&url', () => ({ default: '' }))
vi.mock('maplibre-gl', () => ({ setWorkerUrl: () => undefined }))

const at = (id: string, x: number, y: number, minutes: number) => ({ id, at: { x, y }, minutes })
const short = (list: ReturnType<typeof merge>) => list.map((s) => `${s.minutes}${s.more ? `+${s.more}` : ''}`)

describe('red squares', () => {
  it('that touch become one with the longest wait', () => {
    expect(short(merge([at('a', 100, 100, 4), at('b', 110, 105, 9), at('c', 90, 95, 2)]))).toEqual(['9+2'])
  })
  it('that don’t touch stay as they are', () => {
    expect(short(merge([at('a', 100, 100, 4), at('b', 128, 100, 9), at('c', 100, 128, 2)]))).toEqual(['9', '4', '2'])
  })
  it('take in who touches the part with the number of others', () => {
    // b touches a. That makes a wider, and then c touches it.
    expect(short(merge([at('a', 100, 100, 9), at('b', 105, 100, 6), at('c', 155, 100, 3)]))).toEqual(['9+2'])
    expect(short(merge([at('c', 155, 100, 7), at('a', 100, 100, 9), at('b', 105, 100, 6)]))).toEqual(['9+2'])
  })
  it('take in one with a longer wait, when they get wider only later', () => {
    // d joins c. That makes c reach b, and b then reaches a.
    expect(short(merge([at('a', 100, 100, 9), at('b', 60, 100, 8), at('c', 20, 100, 7), at('d', 10, 100, 6)]))).toEqual(['9+3'])
  })
  it('never lose anybody, and none of them touch', () => {
    let seed = 7
    const random = () => (seed = (seed * 16807) % 2147483647) / 2147483647
    const many = Array.from({ length: 300 }, (_, i) => at(String(i), random() * 880, random() * 836, 1 + Math.floor(random() * 20)))
    const squares = merge(many)
    expect(squares.reduce((n, s) => n + 1 + s.more, 0)).toBe(300)
    for (const [i, a] of squares.entries()) for (const b of squares.slice(i + 1)) expect(merge([a, b].map((s) => ({ ...s })))).toHaveLength(2)
  })
})

describe('surge cells', () => {
  const lat = (row: number) => (row + 0.5) * CELL
  const row = Math.floor(12.93 / CELL)
  const wide = widthAt(lat(row))
  const cell = (r: number, c: number) => ({ lat: lat(r), lng: 77.6 + c * wide })
  it('that touch are one area', () => {
    expect(areas([cell(row, 0), cell(row, 1), cell(row + 1, 1), cell(row + 5, 0)]).map((a) => a.length)).toEqual([3, 1])
    expect(areas([cell(row, 0), cell(row, 2)]).map((a) => a.length)).toEqual([1, 1])
    expect(areas([])).toEqual([])
  })
  it('are as wide as the server’s', () => {
    // From internal/surge: 360*cos(lat)/0.009 columns, cut to a whole number.
    expect(360 / wide).toBeCloseTo(Math.trunc((360 * Math.cos((lat(row) * Math.PI) / 180)) / CELL), 6)
    expect(wide).toBeGreaterThan(CELL)
  })
  it('hold their orders', () => {
    const c = cell(row, 0)
    expect(holds(c, { lat: c.lat + 0.004, lng: c.lng - 0.004 })).toBe(true)
    expect(holds(c, { lat: c.lat + 0.005, lng: c.lng })).toBe(false)
  })
})

it('looks at one city, whatever a few others do', () => {
  const near = Array.from({ length: 20 }, (_, i) => ({ lat: 12.97 + i / 1000, lng: 77.6 }))
  expect(oneCity([...near, { lat: 52.5, lng: 13.4 }, { lat: 0, lng: 0 }])).toHaveLength(20)
  expect(oneCity([])).toEqual([])
})
