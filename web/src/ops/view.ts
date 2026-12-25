import type { AllOrders } from '../api/lists'
import type { DelayReason, Order, Point } from '../api/types'
import type { City, Load } from '../map/city'
import { holds } from '../map/cells'
import { minutesSince } from '../lib/order'

// What ops see, from the four answers of the server. DESIGN.md, "Ops".

export interface OpsRider {
  id: string
  lat: number | null
  lng: number | null
  online: boolean
  load: number
  capacity: number
}
export interface OpsRiders {
  riders: OpsRider[]
  complete: boolean
}
export interface Delays {
  counts: Partial<Record<DelayReason, number>>
  since: string
  complete: boolean
}
export interface Cell extends Point {
  demand: number
  supply: number
  ratio: number
  surging: boolean
}
export interface Surge {
  enabled: boolean
  measured_at: string | null
  cells: Cell[]
}

export const loadOf = (r: OpsRider): Load => (!r.online ? 'offline' : r.load === 0 ? 'free' : r.load >= r.capacity ? 'full' : 'some')

export interface WaitingOrder {
  id: string
  restaurant: string
  at: Point
  minutes: number
  surge: boolean
}

/** Everybody without a rider, longest first. */
export function waitingOf(orders: Order[], cells: Cell[], now: number): WaitingOrder[] {
  return orders
    .filter((o) => o.status === 'READY' && o.rider_id === null)
    .sort((a, b) => Date.parse(a.ready_at ?? a.placed_at) - Date.parse(b.ready_at ?? b.placed_at))
    .map((o) => ({
      id: o.id, restaurant: o.restaurant_name, at: o.pickup,
      minutes: minutesSince(o.ready_at ?? o.placed_at, now), surge: cells.some((c) => c.surging && holds(c, o.pickup)),
    }))
}

export function cityOf(orders: Order[], waiting: WaitingOrder[], riders: OpsRider[], cells: Cell[]): City {
  return {
    riders: riders.flatMap((r) => (r.lat === null || r.lng === null ? [] : [{ id: r.id, lat: r.lat, lng: r.lng, load: loadOf(r) }])),
    waiting,
    kitchens: orders.filter((o) => o.status === 'ACCEPTED').map((o) => o.pickup),
    surging: cells.filter((c) => c.surging),
  }
}

const REASONS: [DelayReason, string][] = [
  ['RESTAURANT_SLOW', 'Restaurant slow'], ['NO_RIDER_AVAILABLE', 'No rider available'], ['RIDER_SLOW', 'Rider slow'],
  ['RIDERS_NOT_RESPONDING', 'Riders not responding'], ['RIDER_OFFLINE', 'Rider offline'], ['PAYMENT_PENDING', 'Payment pending'],
]

/** The most frequent reason first. part is the length of its bar. */
export function reasonsOf(counts: Delays['counts']): { name: string; count: number; part: number }[] {
  const rows = REASONS.map(([reason, name]) => ({ name, count: counts[reason] ?? 0 })).sort((a, b) => b.count - a.count)
  const most = Math.max(1, rows[0]?.count ?? 0)
  return rows.map((r) => ({ ...r, part: r.count / most }))
}

export const lateOf = (d: Delays): number => Object.values(d.counts).reduce((sum, n) => sum + n, 0)

export interface Counts {
  online: number | null
  free: number | null
  open: string | null
  waiting: number | null
  late: string | null
}

/** null stands for "nobody knows". A cut list says so with a plus. */
export function countsOf(orders: AllOrders | undefined, waiting: WaitingOrder[], riders: OpsRiders | null, delays: Delays | undefined): Counts {
  const online = riders?.riders.filter((r) => r.online)
  return {
    online: online?.length ?? null,
    free: online?.filter((r) => r.load === 0).length ?? null,
    open: orders ? `${orders.orders.length.toLocaleString('en-IN')}${orders.complete ? '' : '+'}` : null,
    waiting: orders ? waiting.length : null,
    late: delays ? `${lateOf(delays).toLocaleString('en-IN')}${delays.complete ? '' : '+'}` : null,
  }
}

export function leftoverLine(n: number): string | null {
  if (n === 0) return null
  return n === 1 ? '1 open order is older than 60 minutes and not shown.' : `${n.toLocaleString('en-IN')} open orders are older than 60 minutes and not shown.`
}
