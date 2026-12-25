import type { Order, TrackEvent } from '../api/types'
import { clock, minutesLate, minutesLeft } from '../lib/minutes'
import { rupees } from '../lib/money'

// What the tracking page says, without how it looks. DESIGN.md, "Tracking".

export type RiderMark = 'live' | 'old'

export interface View {
  /** The big number, or the words in its place. */
  minutes: number | null
  words: string | null
  /** 60 for a sentence, 76 for a word. */
  wordSize: 60 | 76
  eta: string | null
  detail: string | null
  /** The text of the support button, when there is something to explain. */
  why: string | null
  canPay: boolean
  map: boolean
  /** The part about the rider. mark is the disc next to the name. */
  rider: { title: string; text: string; mark: RiderMark; plain: boolean } | null
  /** Read out when it changes. */
  announcement: string
}

/** The latest event on top of the order that was read before. */
export function apply(order: Order, event: TrackEvent): Order {
  // eslint-disable-next-line @typescript-eslint/no-unused-vars -- they are not the order's
  const { type, order_id, ...state } = event
  return { ...order, ...state, rider_id: state.rider?.id ?? order.rider_id }
}

export const finished = (order: Pick<Order, 'status'>): boolean => order.status === 'DELIVERED' || order.status === 'CANCELLED'

/** connected is false while nothing new arrives. */
export function describe(order: Order, connected = true): View {
  const view: View = {
    minutes: null, words: null, wordSize: 76, eta: null, detail: null, why: null,
    canPay: false, map: true, rider: riderPart(order, connected), announcement: '',
  }
  const promised = order.promised_at
  switch (order.status) {
    case 'CANCELLED':
      return {
        ...view,
        words: 'Cancelled',
        eta: order.cancelled_at ? `At ${clock(order.cancelled_at)}` : null,
        detail: order.payment_status === 'PENDING' ? 'It won’t be coming.' : `It won’t be coming. You had already paid ${rupees(order.total)} for it.`,
        map: false,
        rider: null,
        announcement: 'Your order is cancelled',
      }
    case 'DELIVERED': {
      const at = order.delivered_at
      const late = at && promised ? minutesLate(at, promised) : 0
      return {
        ...view,
        words: 'Delivered',
        eta: at ? `${clock(at)}, at your door` : null,
        detail: promised ? (late ? `${late} min after the promised ${clock(promised)}` : `On time, promised by ${clock(promised)}`) : null,
        why: late ? 'Why was it late?' : null,
        announcement: `Delivered${at ? ` at ${clock(at)}` : ''}`,
      }
    }
    case 'PLACED':
      if (order.payment_status === 'PENDING') {
        return {
          ...view,
          words: 'Waiting for your payment',
          wordSize: 60,
          detail: 'As soon as it comes through, the restaurant can start.',
          canPay: true,
          rider: null,
          announcement: 'Waiting for your payment',
        }
      }
      // Only on a server where the restaurant accepts by hand.
      return {
        ...view,
        words: 'Waiting for the restaurant',
        wordSize: 60,
        detail: `You have paid ${rupees(order.total)}. The restaurant has to accept your order.`,
        rider: null,
        announcement: 'Waiting for the restaurant',
      }
    default: {
      const late = order.eta_at && promised ? minutesLate(order.eta_at, promised) : 0
      const about = order.rider?.stale ? 'about ' : ''
      const step = { ACCEPTED: 'Accepted', READY: 'Ready', PICKED_UP: 'Picked up' }[order.status]
      const at = { ACCEPTED: order.accepted_at, READY: order.ready_at, PICKED_UP: order.picked_up_at }[order.status]
      return {
        ...view,
        minutes: order.eta_seconds === null ? null : minutesLeft(order.eta_seconds),
        words: order.eta_seconds === null ? step : null,
        eta: order.eta_at ? `At your door ${about}${clock(order.eta_at)}` : null,
        detail: promised ? (late ? `Running ${late} min late, promised by ${clock(promised)}` : `On time, promised by ${clock(promised)}`) : null,
        why: late ? 'Why is it late?' : null,
        announcement: step + (at ? ` at ${clock(at)}` : ''),
      }
    }
  }
}

function riderPart(order: Order, connected: boolean): View['rider'] {
  const { rider, rider_name: name } = order
  if (!rider) {
    if (order.status === 'READY') {
      return {
        title: 'Looking for a rider',
        text: order.ready_at ? `Your food has been ready since ${clock(order.ready_at)}.` : 'Your food is ready.',
        mark: 'old',
        plain: false,
      }
    }
    return { title: 'No rider yet', text: 'We look for one as soon as the food is ready.', mark: 'old', plain: false }
  }
  const title = name ?? 'Your rider'
  if (order.status === 'DELIVERED') {
    return { title, text: 'Brought your order. A finished order no longer shows where the rider is.', mark: 'old', plain: true }
  }
  const mark: RiderMark = rider.stale || !connected ? 'old' : 'live'
  if (rider.stale) {
    return {
      title,
      text: 'We have lost contact with the rider’s phone. The time above is an estimate from the last position.',
      mark,
      plain: false,
    }
  }
  const stops = order.stops_before ?? 0
  if (stops > 0) {
    // batched_with is only on the later of two orders that were given out together.
    const same = order.batched_with ? ' from the same restaurant' : ''
    return {
      title,
      text: stops === 1
        ? `Has one other order${same} and drops it before yours. The time above includes that stop.`
        : `Has ${stops} other orders and drops them before yours. The time above includes those stops.`,
      mark,
      plain: false,
    }
  }
  if (order.status === 'PICKED_UP') {
    return { title, text: `On the way to you${order.picked_up_at ? ` since ${clock(order.picked_up_at)}` : ''}.`, mark, plain: true }
  }
  return { title, text: `On the way to the restaurant${order.rider_assigned_at ? ` since ${clock(order.rider_assigned_at)}` : ''}.`, mark, plain: true }
}

/** What stands under the rider's name on the map. */
export function seenLine(order: Order, now: number, connected: boolean, agoText: (at: string, now: number) => string): string | null {
  const at = order.rider?.updated_at
  if (!at) return null
  if (!connected) return `was here at ${clock(at).replace(/ [ap]m$/, '')}`
  return order.rider?.stale ? `was here ${agoText(at, now)}` : `seen ${agoText(at, now)}`
}
