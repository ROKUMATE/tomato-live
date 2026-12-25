import type { Order, Point } from '../api/types'
import { distance, readable } from '../lib/geo'
import { clock } from '../lib/minutes'
import { codeOf, countDishes } from '../lib/order'
import type { Stop } from '../map/stops'

// The rider's open orders as one trip. What they carry comes first, then what they
// accepted first: the server's ETA counts the same way (internal/track/route.go).

export type OpenOrder = Order

export const carried = (o: Pick<Order, 'status'>): boolean => o.status === 'PICKED_UP'

export function inOrder(orders: OpenOrder[]): OpenOrder[] {
  const accepted = (o: OpenOrder) => Date.parse(o.rider_assigned_at ?? o.ready_at ?? o.placed_at)
  return orders
    .filter((o) => o.status === 'READY' || o.status === 'PICKED_UP')
    .sort((a, b) => Number(carried(b)) - Number(carried(a)) || accepted(a) - accepted(b))
}

const goal = (o: OpenOrder): Point => (carried(o) ? o.dropoff : o.pickup)

export interface Leg {
  order: OpenOrder
  title: string
  text: string
}

export interface TripView {
  title: string
  detail: string
  legs: Leg[]
  stops: Stop[]
  /** What the big button does, for the first order. */
  button: string
  to: 'PICKED_UP' | 'DELIVERED'
}

const COUNT = ['No', 'One', 'Two', 'Three', 'Four', 'Five']

/** Closer than this is the same place. */
const SAME = 30

/** One mark for each place, with the first number and all codes. */
function stopsOf(orders: OpenOrder[]): Stop[] {
  const stops: Stop[] = []
  orders.forEach((o, i) => {
    const same = stops.find((s) => distance(s.at, goal(o)) < SAME)
    if (same) same.plate += `, ${codeOf(o.id)}`
    else stops.push({ id: o.id, at: goal(o), shape: 'number', n: i + 1, plate: codeOf(o.id) })
  })
  return stops
}

/** at is null while nobody knows where the rider is: then there are no distances. */
export function tripOf(orders: OpenOrder[], at: Point | null): TripView | null {
  const [first, ...rest] = orders
  if (!first) return null
  const away = at && readable(distance(at, goal(first)), 10)
  const to = carried(first) ? 'DELIVERED' : 'PICKED_UP'
  const done = to === 'DELIVERED' ? 'delivered' : 'picked up'
  if (rest.length === 0) {
    const stop: Stop = carried(first)
      ? { id: first.id, at: first.dropoff, shape: 'door', plate: 'Drop' }
      : { id: first.id, at: first.pickup, shape: 'ring', plate: first.restaurant_name }
    return {
      title: carried(first) ? (away ? `${away} to go` : 'To the customer') : away ? `${away} to pickup` : 'To the restaurant',
      detail: carried(first) ? (first.eta_at ? `Due there at ${clock(first.eta_at)}` : first.promised_at ? `Promised by ${clock(first.promised_at)}` : '') : first.restaurant_name,
      legs: [{
        order: first,
        title: carried(first)
          ? `Order ${codeOf(first.id)}${first.picked_up_at ? `, picked up ${clock(first.picked_up_at)}` : ''}`
          : `Order ${codeOf(first.id)}${first.ready_at ? `, ready since ${clock(first.ready_at)}` : ''}`,
        text: '',
      }],
      stops: [stop],
      button: to === 'DELIVERED' ? 'Delivered' : 'Picked up',
      to,
    }
  }
  const kinds = new Set(orders.map(carried))
  const what = kinds.size === 2 ? 'stops' : carried(first) ? 'drops' : 'pickups'
  let before = goal(first)
  const legs = orders.map((order, i): Leg => {
    const further = readable(distance(before, goal(order)))
    const samePlace = distance(before, goal(order)) < SAME
    before = goal(order)
    const title = `Order ${codeOf(order.id)}, ${countDishes(order)}`
    if (i === 0) return { order, title, text: carried(order) && kinds.size === 2 ? 'First, because you carry it already' : 'First, because you accepted it first' }
    if (carried(order)) return { order, title, text: `Then this one, ${further} further` }
    return { order, title, text: samePlace ? 'Then this one, at the same restaurant' : `Then pick it up at ${order.restaurant_name}, ${further} further` }
  })
  return {
    title: `${COUNT[orders.length] ?? orders.length} ${what}`,
    detail: away ? `${away} to the first` : `Order ${codeOf(first.id)} first`,
    legs,
    stops: stopsOf(orders),
    button: `${codeOf(first.id)} ${done}`,
    to,
  }
}
