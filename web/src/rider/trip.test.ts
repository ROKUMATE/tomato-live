import { describe, expect, it } from 'vitest'
import { order } from '../tracking/fixtures'
import type { Order } from '../api/types'
import { inOrder, tripOf } from './trip'

const at = (id: string, status: Order['status'], assigned: string, more: Partial<Order> = {}): Order =>
  ({ ...order, id, status, rider_assigned_at: `2026-12-24T15:${assigned}:00Z`, picked_up_at: status === 'PICKED_UP' ? '2026-12-24T15:30:00Z' : null, ...more })
const here = { lat: order.pickup.lat, lng: order.pickup.lng }

describe('two orders', () => {
  it('go in the order in which they were accepted', () => {
    expect(inOrder([at('b', 'READY', '05'), at('a', 'READY', '02')]).map((o) => o.id)).toEqual(['a', 'b'])
    expect(inOrder([at('b', 'PICKED_UP', '05'), at('a', 'PICKED_UP', '02')]).map((o) => o.id)).toEqual(['a', 'b'])
  })
  it('but what the rider carries comes first, even when it was accepted later', () => {
    const list = inOrder([at('a', 'READY', '02'), at('b', 'PICKED_UP', '05')])
    expect(list.map((o) => o.id)).toEqual(['b', 'a'])
    const trip = tripOf(list, here)
    expect(trip).toMatchObject({ title: 'Two stops', button: 'B delivered', to: 'DELIVERED' })
    expect(trip?.legs.map((l) => l.text)[0]).toBe('First, because you carry it already')
    expect(trip?.legs.map((l) => l.text)[1]).toMatch(/^Then pick it up at .*, .* further$/)
  })
  it('leave finished and other orders out', () => {
    expect(inOrder([at('a', 'DELIVERED', '02'), at('b', 'CANCELLED', '02'), at('c', 'ACCEPTED', '02')])).toEqual([])
    expect(tripOf([], here)).toBeNull()
  })
  it('are two drops, with the way from the first to the second', () => {
    const second = { lat: order.dropoff.lat + 0.018, lng: order.dropoff.lng } // 2.0 km further
    const trip = tripOf(inOrder([at('b6d2aaaa', 'PICKED_UP', '02'), at('5f0caaaa', 'PICKED_UP', '05', { dropoff: second })]), { lat: 12.979, lng: 77.6408 })
    expect(trip).toMatchObject({ title: 'Two drops', button: 'B6D2 delivered', to: 'DELIVERED' })
    expect(trip?.legs[0]?.text).toBe('First, because you accepted it first')
    expect(trip?.legs[1]?.text).toBe('Then this one, 2.0 km further')
    expect(trip?.stops.map((s) => [s.n, s.plate])).toEqual([[1, 'B6D2'], [2, '5F0C']])
  })
  it('are two pickups at one restaurant', () => {
    const trip = tripOf(inOrder([at('a', 'READY', '02'), at('b', 'READY', '05')]), here)
    expect(trip).toMatchObject({ title: 'Two pickups', button: 'A picked up', to: 'PICKED_UP' })
    expect(trip?.legs[1]?.text).toBe('Then this one, at the same restaurant')
    expect(trip?.stops.map((s) => [s.n, s.plate])).toEqual([[1, 'A, B']])
  })
})

it('names no distance while nobody knows where the rider is', () => {
  expect(tripOf([at('a', 'READY', '02')], null)?.title).toBe('To the restaurant')
  expect(tripOf([at('a', 'PICKED_UP', '02')], null)?.title).toBe('To the customer')
})
