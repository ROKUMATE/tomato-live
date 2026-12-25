import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Offer } from '../api/types'
import { learnTime, serverNow } from '../lib/clock'
import { close, next, NOTHING, read, secondsLeft, timeIsUp } from './offer'

const NOW = Date.parse('2026-12-24T15:10:00Z')
const offer = (id: string, left: number): Offer => ({
  offer_id: id, order_id: `order-${id}`, restaurant_name: 'Dosa Corner', expires_at: new Date(NOW + left * 1000).toISOString(), distance_m: 670,
  pickup: { lat: 12.97, lng: 77.64 }, dropoff: { lat: 12.98, lng: 77.65 }, batched_with: null, surge: false, surge_ratio: null,
})

afterEach(() => vi.useRealTimers())

describe('the countdown', () => {
  it('goes by the server’s clock, however wrong the phone’s is', () => {
    vi.useFakeTimers()
    for (const wrong of [-3600, -7, 0, 11, 86_400]) {
      vi.setSystemTime(NOW + wrong * 1000)
      learnTime(new Headers({ Date: new Date(NOW - 500).toUTCString() }))
      expect(secondsLeft(offer('a', 24), serverNow()), `phone ${wrong} s off`).toBeGreaterThanOrEqual(23)
      expect(secondsLeft(offer('a', 24), serverNow()), `phone ${wrong} s off`).toBeLessThanOrEqual(25)
      vi.advanceTimersByTime(10_000)
      expect(secondsLeft(offer('a', 24), serverNow())).toBeLessThanOrEqual(15)
    }
  })
  it('stays between 30 and 0', () => {
    expect(secondsLeft(offer('a', 30.9), NOW)).toBe(30)
    expect(secondsLeft(offer('a', 0.2), NOW)).toBe(1)
    expect(secondsLeft(offer('a', -4), NOW)).toBe(0)
    expect(timeIsUp(offer('a', 0), NOW)).toBe(true)
    expect(timeIsUp(offer('a', 0.2), NOW)).toBe(false)
  })
})

describe('an offer that is gone', () => {
  const shown = next(NOTHING, [offer('a', 20)], [], NOW)
  it('was missed at its end, a second of doubt included', () => {
    expect(shown.offer?.offer_id).toBe('a')
    expect(next(shown, [], [], NOW + 20_000)).toMatchObject({ offer: null, ended: 'missed' })
    expect(next(shown, [], [], NOW + 19_000)).toMatchObject({ offer: null, ended: 'missed' })
    // An old list still has it.
    expect(next(shown, [offer('a', 20)], [], NOW + 20_100)).toMatchObject({ offer: null, ended: 'missed' })
  })
  it('was taken back before that', () => {
    expect(next(shown, [], [], NOW + 5000)).toMatchObject({ offer: null, ended: 'takenBack' })
  })
  it('is no news when another tab has accepted it', () => {
    expect(next(shown, [], ['order-a'], NOW + 5000)).toMatchObject({ offer: null, ended: null })
  })
  it('is no news after an answer, and an old list doesn’t bring it back', () => {
    const answered = close(shown, null)
    expect(answered).toMatchObject({ offer: null, ended: null })
    expect(next(answered, [offer('a', 20)], [], NOW + 1000).offer).toBeNull()
  })
  it('makes room for the next one at once', () => {
    const after = next(shown, [offer('b', 45)], [], NOW + 20_000)
    expect(after).toMatchObject({ offer: { offer_id: 'b' }, ended: null })
    expect(next(close(shown, 'missed'), [offer('b', 45)], [], NOW).ended).toBeNull()
  })
  it('is forgotten when the rider has read about it', () => {
    expect(read(close(shown, 'missed'))).toMatchObject({ offer: null, ended: null })
  })
})

it('keeps the offer on the screen when a second one comes', () => {
  const first = next(NOTHING, [offer('a', 20)], [], NOW)
  expect(next(first, [offer('b', 29), offer('a', 20)], [], NOW + 1000).offer?.offer_id).toBe('a')
})
