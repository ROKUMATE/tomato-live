import { describe as group, expect, it } from 'vitest'
import type { Order, TrackEvent } from '../api/types'
import { ago } from '../lib/minutes'
import { early, evening, NOW, order } from './fixtures'
import { apply, describe, seenLine } from './view'

const with_ = (change: Partial<Order>): Order => ({ ...order, ...change })

group('what tracking says', () => {
  it('late', () => {
    expect(describe(order)).toMatchObject({
      minutes: 10, words: null, eta: 'At your door 8:50 pm', detail: 'Running 7 min late, promised by 8:43 pm', why: 'Why is it late?',
      rider: { title: 'Manjunath S', text: 'On the way to you since 8:33 pm.', mark: 'live' }, announcement: 'Picked up at 8:33 pm',
    })
  })
  it('on time, up to a minute over', () => {
    for (const eta_at of [evening(20, 41), evening(20, 43, 59)]) {
      expect(describe(with_({ eta_at }))).toMatchObject({ detail: 'On time, promised by 8:43 pm', why: null })
    }
  })
  it('waiting for the payment', () => {
    const o = with_({ ...early, status: 'PLACED', payment_status: 'PENDING', promised_at: null })
    expect(describe(o)).toMatchObject({ minutes: null, words: 'Waiting for your payment', canPay: true, rider: null, why: null })
  })
  it('paid, but the restaurant accepts by hand', () => {
    const o = with_({ ...early, status: 'PLACED', promised_at: null })
    expect(describe(o)).toMatchObject({ words: 'Waiting for the restaurant', canPay: false })
  })
  it('no rider yet, and looking for one', () => {
    expect(describe(with_({ ...early, status: 'ACCEPTED' })).rider?.title).toBe('No rider yet')
    expect(describe(with_({ ...early, status: 'READY' })).rider).toMatchObject({
      title: 'Looking for a rider', text: 'Your food has been ready since 8:29 pm.', mark: 'old',
    })
  })
  it('a rider on the way to the restaurant', () => {
    expect(describe(with_({ status: 'READY' })).rider?.text).toBe('On the way to the restaurant since 8:30 pm.')
  })
  it('two orders on one trip', () => {
    const text = (change: Partial<Order>) => describe(with_(change)).rider?.text
    expect(text({ stops_before: 1, batched_with: order.id })).toBe(
      'Has one other order from the same restaurant and drops it before yours. The time above includes that stop.')
    expect(text({ stops_before: 1 })).toBe('Has one other order and drops it before yours. The time above includes that stop.')
    expect(text({ stops_before: 2 })).toBe('Has 2 other orders and drops them before yours. The time above includes those stops.')
    // The other one is delivered, or comes after ours.
    expect(text({ stops_before: 0, batched_with: order.id })).toBe('On the way to you since 8:33 pm.')
  })
  it('a lost signal and a lost connection', () => {
    const rider = { ...order.rider!, stale: true, updated_at: evening(20, 38) }
    const lost = with_({ rider, eta_at: evening(20, 54) })
    expect(describe(lost)).toMatchObject({ eta: 'At your door about 8:54 pm', rider: { mark: 'old' } })
    expect(seenLine(lost, NOW, true, ago)).toBe('was here 2 min ago')
    expect(describe(order, false).rider?.mark).toBe('old')
    expect(seenLine(order, NOW, false, ago)).toBe('was here at 8:39')
    expect(seenLine(order, NOW, true, ago)).toBe('seen 5 s ago')
  })
  it('delivered, late and on time', () => {
    const o = with_({ status: 'DELIVERED', delivered_at: evening(20, 49), eta_seconds: 0 })
    expect(describe(o)).toMatchObject({
      words: 'Delivered', eta: '8:49 pm, at your door', detail: '6 min after the promised 8:43 pm', why: 'Why was it late?',
    })
    expect(describe({ ...o, delivered_at: evening(20, 42) })).toMatchObject({ detail: 'On time, promised by 8:43 pm', why: null })
  })
  it('cancelled, paid and unpaid', () => {
    const o = with_({ ...early, status: 'CANCELLED', cancelled_at: evening(20, 12), payment_status: 'REFUND_DUE' })
    expect(describe(o)).toMatchObject({ words: 'Cancelled', eta: 'At 8:12 pm', map: false, detail: 'It won’t be coming. You had already paid ₹770 for it.' })
    expect(describe({ ...o, payment_status: 'PENDING' }).detail).toBe('It won’t be coming.')
  })
})

it('an event replaces what it knows and keeps the rest', () => {
  const event: TrackEvent = {
    type: 'status', order_id: order.id, status: 'DELIVERED', rider: { ...order.rider!, lat: null, lng: null, updated_at: null }, eta_seconds: 0,
    eta_at: evening(20, 49), rider_name: 'Manjunath S', stops_before: null, placed_at: order.placed_at, accepted_at: order.accepted_at,
    ready_at: order.ready_at, rider_assigned_at: order.rider_assigned_at, picked_up_at: order.picked_up_at, delivered_at: evening(20, 49),
    cancelled_at: null, promised_at: order.promised_at,
  }
  const after = apply(order, event)
  expect(after).toMatchObject({ status: 'DELIVERED', delivered_at: evening(20, 49), items: order.items, restaurant_name: order.restaurant_name })
  expect(after).not.toHaveProperty('type')
})
