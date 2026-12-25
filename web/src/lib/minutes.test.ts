import { describe, expect, it } from 'vitest'
import { ago, bareClock, clock, minutesLate, minutesLeft } from './minutes'
import { rupees } from './money'
import { readable } from './geo'

const at = (h: number, m: number, s = 0) => new Date(2026, 0, 31, h, m, s).toISOString()

describe('minutes', () => {
  it.each([[0, 1], [1, 1], [60, 1], [61, 2], [599, 10], [600, 10], [601, 11], [7200, 120]])('%i s are %i min', (s, m) => {
    expect(minutesLeft(s)).toBe(m)
  })

  it('counts less than a minute as on time, and rounds the rest up', () => {
    const promised = at(20, 43)
    expect(minutesLate(at(20, 40), promised)).toBe(0)
    expect(minutesLate(at(20, 43, 59), promised)).toBe(0)
    expect(minutesLate(at(20, 44), promised)).toBe(1)
    expect(minutesLate(at(20, 44, 1), promised)).toBe(2)
    expect(minutesLate(at(20, 50), promised)).toBe(7)
  })

  it('writes times', () => {
    expect(clock(at(20, 5))).toBe('8:05 pm')
    expect(clock(at(0, 0))).toBe('12:00 am')
    expect(clock(at(12, 30))).toBe('12:30 pm')
    expect(bareClock(at(9, 9))).toBe('9:09')
  })

  it.each([[0, '0 s ago'], [-3000, '0 s ago'], [5000, '5 s ago'], [59_400, '59 s ago'], [60_000, '1 min ago'], [150_000, '2 min ago'], [7_300_000, '2 h ago']])(
    '%i ms is %s', (ms, text) => {
      const now = Date.now()
      expect(ago(new Date(now - ms).toISOString(), now)).toBe(text)
    })
})

it('writes money without losing a paisa', () => {
  expect(rupees(770)).toBe('₹770')
  expect(rupees(0.1, 3)).toBe('₹0.30')
  expect(rupees(120.5, 2)).toBe('₹241')
  expect(rupees(100000)).toBe('₹1,00,000')
})

it('writes distances', () => {
  expect([readable(10), readable(340), readable(960), readable(2611)]).toEqual(['50 m', '350 m', '1.0 km', '2.6 km'])
})
