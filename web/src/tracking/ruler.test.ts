import { describe, expect, it } from 'vitest'
import { early, evening, NOW, order } from './fixtures'
import { ruler } from './ruler'

const labels = (r: ReturnType<typeof ruler>) => r?.labels.map((l) => [Math.round(l.y * 10) / 10, l.time, l.text])

describe('the ruler', () => {
  it('is the one of the canvas', () => {
    const r = ruler({ order, reason: 'RESTAURANT_SLOW', minutes: 9, now: NOW })
    expect(r?.over).toEqual({ from: 80, to: 128 })
    expect(r?.now).toBeCloseTo(186.7, 1)
    expect(r?.ticks.map(Math.round)).toEqual([0, 128, 149, 203, 240])
    expect(labels(r)).toEqual([
      [0, '8:05', 'Accepted'],
      [40, null, 'Kitchen, 15 min planned'],
      [104, null, '9 min longer than planned'],
      [128, '8:29', 'Ready'],
      [149.3, '8:33', 'Picked up'],
      [202.7, '8:43', 'Promised'],
      [240, '8:50', 'Expected at your door'],
    ])
  })
  it('leaves out a label that is too close to a more important one', () => {
    const r = ruler({ order: { ...order, promised_at: evening(20, 48) }, reason: 'RESTAURANT_SLOW', minutes: 9, now: NOW })
    expect(labels(r)?.map((l) => l[2])).not.toContain('Promised')
    expect(r?.ticks).toHaveLength(5)
    expect(r?.description).toContain('8:48 Promised')
  })
  it('cuts a stretch over an hour', () => {
    const o = { ...order, ready_at: evening(22, 0), picked_up_at: evening(22, 5), eta_at: evening(22, 20) }
    const r = ruler({ order: o, reason: 'RESTAURANT_SLOW', minutes: 100, now: Date.parse(evening(22, 10)) })
    expect(r?.cuts).toHaveLength(1)
    // 75 min of waiting are drawn as 30, so the rest still has room.
    expect(r!.over!.to - r!.over!.from).toBeLessThan(180)
  })
  it('works without the plan of an old order', () => {
    const r = ruler({ order: { ...order, prep_minutes: null }, reason: 'RESTAURANT_SLOW', minutes: 9, now: NOW })
    expect(labels(r)).toContainEqual([64, null, '9 min longer than planned'])
    expect(labels(r)?.some((l) => String(l[2]).startsWith('Kitchen'))).toBe(false)
  })
  it('hatches the wait for a rider, also while it lasts', () => {
    const waiting = { ...order, ...early, eta_at: evening(20, 57) }
    expect(labels(ruler({ order: waiting, reason: 'NO_RIDER_AVAILABLE', minutes: 11, now: NOW }))).toContainEqual(
      expect.arrayContaining(['11 min until a rider was free']))
  })
  it('hatches the way after pickup', () => {
    const r = ruler({ order, reason: 'RIDER_SLOW', minutes: 4, now: NOW })
    expect(r?.over?.from).toBeCloseTo(149.3, 1)
    expect(labels(r)).toContainEqual(expect.arrayContaining(['4 min longer than planned']))
  })
  it('ends at the delivery', () => {
    const r = ruler({ order: { ...order, delivered_at: evening(20, 49) }, reason: 'RESTAURANT_SLOW', minutes: 9, now: NOW + 3_600_000 })
    expect(r?.now).toBeNull()
    expect(r?.labels.at(-1)).toMatchObject({ time: '8:49', text: 'Delivered', y: 240 })
  })
  it('does not exist before the restaurant accepts', () => {
    expect(ruler({ order: { ...order, accepted_at: null }, reason: 'PAYMENT_PENDING', minutes: 5, now: NOW })).toBeNull()
  })
})
