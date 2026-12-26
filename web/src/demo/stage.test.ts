import { describe, expect, it } from 'vitest'
import { order } from '../tracking/fixtures'
import { FOCUS, follow, length, newest, reachedOf, READING, stageOf, summaryOf, type Tab, turnOf } from './stage'

const none = { payment_status: 'PAID', rider_id: null } as const

describe('whose turn it is', () => {
  it('goes from the customer to the restaurant to the rider', () => {
    expect(turnOf({ ...none, status: 'PLACED', payment_status: 'PENDING' }, false, false)).toEqual({ role: 'customer', action: 'pay' })
    expect(turnOf({ ...none, status: 'ACCEPTED' }, false, false)).toEqual({ role: 'restaurant', action: 'ready' })
    expect(turnOf({ ...none, status: 'READY' }, true, false)).toEqual({ role: 'rider', action: 'accept' })
    expect(turnOf({ ...none, status: 'READY', rider_id: 'r' }, false, true)).toEqual({ role: 'rider', action: 'pickUp' })
    expect(turnOf({ ...none, status: 'PICKED_UP', rider_id: 'r' }, false, true)).toEqual({ role: 'rider', action: 'deliver' })
  })
  it('is nobody’s while the server works, at the end, or when the rider isn’t ours', () => {
    expect(turnOf({ ...none, status: 'PLACED' }, false, false)).toBeNull()
    expect(turnOf({ ...none, status: 'READY' }, false, false)).toBeNull()
    expect(turnOf({ ...none, status: 'READY', rider_id: 'x' }, false, false)).toBeNull()
    expect(turnOf({ ...none, status: 'DELIVERED' }, false, true)).toBeNull()
    expect(turnOf({ ...none, status: 'CANCELLED' }, false, false)).toBeNull()
  })
})

it('has six stages', () => {
  const at = (status: typeof order.status, rider_id: string | null = null) => stageOf({ ...none, status, rider_id })
  expect([at('PLACED'), at('ACCEPTED'), at('READY'), at('READY', 'r'), at('PICKED_UP', 'r'), at('DELIVERED', 'r')]).toEqual([0, 1, 2, 3, 4, 5])
})

it('says how far a cancelled order got', () => {
  const cancelled = { ...none, status: 'CANCELLED' as const, accepted_at: null, ready_at: null, rider_assigned_at: null, picked_up_at: null }
  const at = '2026-12-25T10:00:00Z'
  expect(reachedOf(cancelled)).toBe(0)
  expect(reachedOf({ ...cancelled, accepted_at: at })).toBe(1)
  expect(reachedOf({ ...cancelled, accepted_at: at, ready_at: at })).toBe(2)
  expect(reachedOf({ ...cancelled, accepted_at: at, ready_at: at, rider_assigned_at: at })).toBe(3)
  expect(reachedOf({ ...none, status: 'DELIVERED' } as typeof cancelled & { status: 'DELIVERED' })).toBe(5)
})

it('believes the answer that is further', () => {
  const ready = { ...order, status: 'READY' as const, rider_id: null }
  const taken = { ...order, status: 'READY' as const }
  expect(newest(ready, taken)).toBe(taken)
  expect(newest(taken, ready)).toBe(taken)
  expect(newest(order, null)).toBe(order)
  expect(newest(order, { ...order, status: 'CANCELLED' })?.status).toBe('CANCELLED')
})

describe('the open tab', () => {
  const start: Tab = { open: 'customer', followed: 'customer', chosen: 0 }
  it('follows the turn', () => {
    expect(follow(start, 'restaurant', 50_000)).toMatchObject({ open: 'restaurant', followed: 'restaurant' })
    expect(follow(start, 'customer', 50_000)).toBe(start)
  })
  it('stays for 10 seconds when the visitor has just chosen it, and then catches up', () => {
    const chosen: Tab = { open: 'ops', followed: 'customer', chosen: 50_000 }
    expect(follow(chosen, 'restaurant', 50_000 + READING - 1)).toBe(chosen)
    expect(follow(chosen, 'restaurant', 50_000 + READING)).toMatchObject({ open: 'restaurant' })
  })
  it('stays as long as the visitor likes while the turn is the same', () => {
    const chosen: Tab = { open: 'ops', followed: 'customer', chosen: 50_000 }
    expect(follow(chosen, FOCUS[0], 500_000)).toBe(chosen)
  })
})

describe('the summary', () => {
  it('has the real times', () => {
    const at = (s: number) => new Date(Date.parse('2026-12-25T10:00:00Z') + s * 1000).toISOString()
    const s = summaryOf({ placed_at: at(0), accepted_at: at(5), ready_at: at(15), rider_assigned_at: at(18.4), picked_up_at: at(48), delivered_at: at(112) })
    expect(s?.total).toBe('1 min 52 s')
    expect(s?.parts.map((p) => p.length)).toEqual(['5 s', '10 s', '3 s', '30 s', '1 min 4 s'])
    expect(summaryOf(order)).toBeNull()
  })
  it('reads well at any length', () => {
    expect([0, 59_400, 60_000, 61_000, 3_720_000].map(length)).toEqual(['0 s', '59 s', '1 min', '1 min 1 s', '1 h 2 min'])
  })
})
