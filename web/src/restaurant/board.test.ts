import { describe, expect, it } from 'vitest'
import type { Order } from '../api/types'
import { order } from '../tracking/fixtures'
import { columns, lineOf, longestWait, planOf } from './board'

const NOW = Date.parse('2026-12-24T15:40:00Z')
const ago = (minutes: number) => new Date(NOW - minutes * 60_000).toISOString()
const make = (id: string, more: Partial<Order>): Order => ({ ...order, id, rider_id: null, rider_name: null, ...more })
const ready = (id: string, minutes: number, rider: string | null = null) =>
  make(id, { status: 'READY', ready_at: ago(minutes), rider_id: rider, rider_name: rider })

describe('the longest wait', () => {
  it('is the oldest order without a rider, and only one', () => {
    expect(longestWait([ready('a', 4), ready('b', 11), ready('c', 30, 'Imran K')], NOW)?.id).toBe('b')
  })
  it('is nobody in the first minute, and nobody when every order has a rider', () => {
    expect(longestWait([ready('a', 0.98)], NOW)).toBeNull()
    expect(longestWait([ready('a', 1)], NOW)?.id).toBe('a')
    expect(longestWait([ready('a', 20, 'Imran K')], NOW)).toBeNull()
    expect(longestWait([], NOW)).toBeNull()
  })
})

it('puts who has waited longest first', () => {
  const cooking = (id: string, minutes: number) => make(id, { status: 'ACCEPTED', accepted_at: ago(minutes) })
  const c = columns([cooking('a', 3), ready('r', 1), cooking('b', 18), ready('s', 11), make('n', { status: 'PLACED' }), make('d', { status: 'DELIVERED' })])
  expect(c.Preparing.map((o) => o.id)).toEqual(['b', 'a'])
  expect(c.Ready.map((o) => o.id)).toEqual(['s', 'r'])
  expect(c.New.map((o) => o.id)).toEqual(['n'])
  expect(c['Picked up']).toEqual([])
})

describe('what a card says', () => {
  const cooking = (minutes: number) => lineOf(make('a', { status: 'ACCEPTED', accepted_at: ago(minutes), prep_minutes: 15 }), NOW, null)
  it('about cooking, against the plan', () => {
    expect(cooking(9)).toMatchObject({ text: '9 of 15 min', bold: false, bar: { done: 0.6, over: 0 } })
    expect(cooking(18)).toMatchObject({ text: '18 min, 3 over plan', bold: true })
    expect(cooking(18).bar?.done).toBeCloseTo(15 / 18)
    expect(cooking(18).bar?.over).toBeCloseTo(3 / 18)
    expect(lineOf(make('a', { status: 'ACCEPTED', accepted_at: ago(9), prep_minutes: null }), NOW, null)).toEqual({ text: '9 min', bold: false })
  })
  it('about waiting', () => {
    const longest = ready('a', 11)
    expect(lineOf(longest, NOW, longest).text).toBe('11 min, no rider yet. See above')
    expect(lineOf(longest, NOW, longest, false).text).toBe('11 min, no rider yet.')
    expect(lineOf(ready('b', 4, 'Imran K'), NOW, longest).text).toBe('4 min. Imran K is coming')
  })
  it('about a payment', () => {
    expect(lineOf(make('a', { status: 'PLACED', payment_status: 'PENDING', placed_at: ago(1) }), NOW, null).text).toBe('Not paid yet, 1 min')
    expect(lineOf(make('a', { status: 'PLACED', payment_status: 'PAID' }), NOW, null).text).toBe('Paid. Waits for you')
  })
})

it('names the plan when all orders agree on it', () => {
  expect(planOf([make('a', { prep_minutes: 15 }), make('b', { prep_minutes: 15 })])).toBe(15)
  expect(planOf([make('a', { prep_minutes: 15 }), make('b', { prep_minutes: 20 })])).toBeNull()
  expect(planOf([])).toBeNull()
})
