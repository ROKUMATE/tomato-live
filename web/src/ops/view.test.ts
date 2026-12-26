import { expect, it } from 'vitest'
import type { Order } from '../api/types'
import { order } from '../tracking/fixtures'
import { cityOf, countsOf, leftoverLine, loadOf, reasonsOf, waitingOf } from './view'

const NOW = Date.parse('2026-12-24T15:40:00Z')
const make = (id: string, status: Order['status'], minutes: number, rider: string | null = null): Order =>
  ({ ...order, id, status, rider_id: rider, ready_at: new Date(NOW - minutes * 60_000).toISOString() })
const rider = (id: string, online: boolean, load: number, lat: number | null = 12.9) => ({ id, online, load, capacity: 2, lat, lng: lat && 77.6 })

it('shows how much a rider carries', () => {
  expect([rider('a', true, 0), rider('b', true, 1), rider('c', true, 2), rider('d', false, 1)].map(loadOf)).toEqual(['free', 'some', 'full', 'offline'])
})

it('lists who waits, longest first', () => {
  const cells = [{ lat: order.pickup.lat, lng: order.pickup.lng, demand: 5, supply: 2, ratio: 2.5, surging: true }]
  const waiting = waitingOf([make('a', 'READY', 2), make('b', 'READY', 11), make('c', 'READY', 30, 'r'), make('d', 'PICKED_UP', 40, 'r')], cells, NOW)
  expect(waiting.map((w) => [w.id, w.minutes, w.surge])).toEqual([['b', 11, true], ['a', 2, true]])
})

it('puts nobody on the map whose place nobody knows', () => {
  const city = cityOf([make('a', 'ACCEPTED', 0), make('b', 'PLACED', 0)], [], [rider('a', true, 0), rider('b', false, 1, null)], [])
  expect(city.riders.map((r) => r.id)).toEqual(['a'])
  expect(city.kitchens).toHaveLength(1)
})

it('counts what it knows, and says when it doesn’t', () => {
  const orders = { orders: [make('a', 'READY', 2)], leftovers: 3, complete: false }
  const delays = { counts: { RESTAURANT_SLOW: 9, RIDER_SLOW: 4 }, since: '', complete: true }
  expect(countsOf(orders, waitingOf(orders.orders, [], NOW), { riders: [rider('a', true, 0), rider('b', true, 1), rider('c', false, 1)], complete: true }, delays))
    .toEqual({ online: 2, free: 1, open: '1+', waiting: 1, late: '13' })
  expect(countsOf(undefined, [], null, undefined)).toEqual({ online: null, free: null, open: null, waiting: null, late: null })
})

it('puts the most frequent reason first', () => {
  const rows = reasonsOf({ RIDER_SLOW: 4, RESTAURANT_SLOW: 8 })
  expect(rows).toHaveLength(6)
  expect(rows.slice(0, 2)).toEqual([{ name: 'Restaurant slow', count: 8, part: 1 }, { name: 'Rider slow', count: 4, part: 0.5 }])
})

it('says how many leftovers there are, or nothing', () => {
  expect(leftoverLine(0)).toBeNull()
  expect(leftoverLine(1)).toMatch(/^1 open order is/)
  expect(leftoverLine(3000)).toMatch(/^3,000 open orders are/)
})
