import type { Order } from '../api/types'

// The order that the canvas shows, at 8:40 pm. Used by the tests only.

/** A time on the canvas's evening, in the zone of the reader. */
export const evening = (hour: number, minute: number, second = 0): string => new Date(2026, 0, 31, hour, minute, 0, second * 1000).toISOString()

export const NOW = Date.parse(evening(20, 40))

export const order: Order = {
  id: '3f1c9a52-6a0e-4a4e-9d55-0f0c5b3f7a10',
  status: 'PICKED_UP',
  payment_status: 'PAID',
  total: 770,
  customer_id: '3f1c9a52-6a0e-4a4e-9d55-0f0c5b3f7a11',
  restaurant_id: '3f1c9a52-6a0e-4a4e-9d55-0f0c5b3f7a12',
  restaurant_name: 'Chikkanna Military Hotel',
  rider_id: '3f1c9a52-6a0e-4a4e-9d55-0f0c5b3f7a13',
  rider_name: 'Manjunath S',
  batched_with: null,
  stops_before: 0,
  prep_minutes: 15,
  items: [
    { name: 'Chicken donne biryani', quantity: 2, price: 240 },
    { name: 'Pepper chicken dry', quantity: 1, price: 210 },
    { name: 'Egg masala', quantity: 1, price: 80 },
  ],
  pickup: { lat: 12.9626, lng: 77.6381 },
  dropoff: { lat: 12.9851, lng: 77.6632 },
  placed_at: evening(20, 4),
  accepted_at: evening(20, 5),
  ready_at: evening(20, 29),
  rider_assigned_at: evening(20, 30),
  picked_up_at: evening(20, 33),
  delivered_at: null,
  cancelled_at: null,
  promised_at: evening(20, 43),
  eta_seconds: 600,
  eta_at: evening(20, 50),
  rider: { id: '3f1c9a52-6a0e-4a4e-9d55-0f0c5b3f7a13', lat: 12.979, lng: 77.6408, updated_at: evening(20, 39, 55), stale: false },
}

/** Before the rider, at a given step. */
export const early: Partial<Order> = {
  rider: null, rider_id: null, rider_name: null, stops_before: null, rider_assigned_at: null, picked_up_at: null,
}
