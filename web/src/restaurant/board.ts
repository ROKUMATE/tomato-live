import type { Order } from '../api/types'
import { clock } from '../lib/minutes'
import { minutesSince } from '../lib/order'

// What the board says, without how it looks. DESIGN.md, "Restaurant board".

export type ColumnName = 'New' | 'Preparing' | 'Ready' | 'Picked up'

export interface Column {
  name: ColumnName
  orders: Order[]
}

/** When a step was reached. An order that has it always has the time. */
const time = (at: string | null | undefined, order: Order): number => Date.parse(at ?? order.placed_at)

export function columns(orders: Order[]): Record<ColumnName, Order[]> {
  const of = (status: Order['status'], at: (o: Order) => string | null | undefined) =>
    orders.filter((o) => o.status === status).sort((a, b) => time(at(a), a) - time(at(b), b))
  return {
    New: of('PLACED', (o) => o.placed_at),
    Preparing: of('ACCEPTED', (o) => o.accepted_at),
    Ready: of('READY', (o) => o.ready_at),
    'Picked up': of('PICKED_UP', (o) => o.picked_up_at).reverse(), // the last to leave first, as they are asked about
  }
}

/** Nobody has to look at the board for a wait shorter than this. */
const MINUTE = 60_000

/** The one order that has waited longest for a rider. */
export function longestWait(orders: Order[], now: number): Order | null {
  const waiting = columns(orders).Ready.filter((o) => o.rider_id === null)
  const first = waiting[0]
  return first && now - time(first.ready_at, first) >= MINUTE ? first : null
}

export interface Line {
  text: string
  /** Somebody should look at it. */
  bold: boolean
  /** For a bar: the part of the plan that is over, and how much lies beyond it. */
  bar?: { done: number; over: number }
}

export function lineOf(order: Order, now: number, longest: Order | null, upToDate = true): Line {
  const plain = (text: string): Line => ({ text, bold: false })
  switch (order.status) {
    case 'PLACED': {
      const wait = minutesSince(order.placed_at, now)
      if (order.payment_status === 'PENDING') return plain(wait === 0 ? 'Not paid yet' : `Not paid yet, ${wait} min`)
      return { text: 'Paid. Waits for you', bold: true }
    }
    case 'ACCEPTED': {
      const took = minutesSince(order.accepted_at ?? order.placed_at, now)
      const plan = order.prep_minutes
      if (plan === null || plan <= 0) return plain(`${took} min`)
      if (took <= plan) return { text: `${took} of ${plan} min`, bold: false, bar: { done: took / plan, over: 0 } }
      return { text: `${took} min, ${took - plan} over plan`, bold: true, bar: { done: plan / took, over: 1 - plan / took } }
    }
    case 'READY': {
      const wait = minutesSince(order.ready_at ?? order.placed_at, now)
      const since = wait === 0 ? 'Just now' : `${wait} min`
      if (order.rider_id !== null) return plain(`${since}. ${order.rider_name ?? 'A rider'} is coming`)
      if (order.id === longest?.id) return { text: `${since}, no rider yet.${upToDate ? ' See above' : ''}`, bold: true }
      return { text: `${since}, no rider yet`, bold: false }
    }
    case 'PICKED_UP':
      return plain(`${clock(order.picked_up_at ?? order.placed_at)}, ${order.rider_name ?? 'with the rider'}`)
    default:
      return plain('')
  }
}

/** "15 minutes", when every order says the same. The plan can be changed in between. */
export function planOf(orders: Order[]): number | null {
  const plans = new Set(orders.map((o) => o.prep_minutes).filter((n) => n !== null))
  const [only] = plans
  return plans.size === 1 && only !== undefined ? only : null
}
