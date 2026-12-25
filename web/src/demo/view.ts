import type { Order } from '../api/types'
import { distance, readable } from '../lib/geo'
import { clock, minutesLate } from '../lib/minutes'
import { rupees } from '../lib/money'
import { codeOf, minutesSince } from '../lib/order'
import { lateOf } from '../ops/view'
import { describe } from '../tracking/view'
import type { State } from './engine'
import type { Session } from './session'
import type { Action, Turn } from './stage'

// What the four columns say. DESIGN.md, "Demo".

export interface Words {
  /** The big number and what it counts, or a word in its place. */
  number: number | null
  unit: string
  word: string
  lead: string
  second: string
}

const words = (word: string, lead = '', second = ''): Words => ({ number: null, unit: '', word, lead, second })
const count = (number: number, unit: string, lead: string, second: string): Words => ({ number, unit, word: '', lead, second })

export function customerWords(order: Order): Words {
  if (order.status === 'PLACED') {
    return order.payment_status === 'PENDING'
      ? words('Pay to start', `Order placed at ${clock(order.placed_at)}`, 'The kitchen starts once it is paid')
      : words('Paid', `Order placed at ${clock(order.placed_at)}`, 'The restaurant takes it now')
  }
  const view = describe(order)
  if (order.status === 'DELIVERED' && order.delivered_at && order.promised_at) {
    const early = Math.floor((Date.parse(order.promised_at) - Date.parse(order.delivered_at)) / 60_000)
    if (early > 0) return words('Delivered', view.eta ?? '', `${early} min before the promised ${clock(order.promised_at)}`)
  }
  return view.minutes === null ? words(view.words ?? '', view.eta ?? '', view.detail ?? '') : count(view.minutes, 'min', view.eta ?? '', view.detail ?? '')
}

export function restaurantWords(order: Order, now: number): Words {
  const rider = order.rider_name ?? 'A rider'
  switch (order.status) {
    case 'PLACED':
      return words('New', order.payment_status === 'PENDING' ? 'Not paid yet' : 'Paid')
    case 'ACCEPTED': {
      const took = minutesSince(order.accepted_at ?? order.placed_at, now)
      const plan = order.prep_minutes
      return words('Preparing', !plan ? `${took} min` : took <= plan ? `${took} of ${plan} min` : `${took} min, ${took - plan} over plan`)
    }
    case 'READY':
      return words('Ready', order.rider_id === null ? 'No rider yet' : `${rider} is coming`)
    case 'PICKED_UP':
      return words('Picked up', `${clock(order.picked_up_at ?? now)}, ${rider}`)
    case 'DELIVERED':
      return words('Gone', `Delivered ${clock(order.delivered_at ?? now)}`)
    default:
      return words('Cancelled', order.cancelled_at ? `At ${clock(order.cancelled_at)}` : '')
  }
}

/** Closer than this counts as being there. */
const THERE = 40
const SILENT = 60_000

/** Everything but the open offer, which is a red box of its own. */
export function riderWords(order: Order, state: State, session: Session, now: number): Words {
  const seconds = state.sent === null ? null : Math.max(0, Math.round((now - state.sent) / 1000))
  const online = seconds === null ? 'Connecting' : seconds * 1000 > SILENT ? 'Offline, no position for a minute' : `Online, position sent ${seconds} s ago`
  if (state.cut) return words('No connection', state.heard ? `Last answer at ${clock(state.heard)}` : '', state.offer ? 'The offer on the server runs out by itself' : 'The order on the server is safe')
  const code = codeOf(order.id)
  const at = state.trail.at(-1) ?? null
  if (state.chosen !== null && (order.status === 'READY' || order.status === 'PICKED_UP')) {
    const carried = order.status === 'PICKED_UP'
    const away = at && distance(at, carried ? session.dropoff : session.pickup)
    const far = away === null ? 'On the way' : away < THERE ? (carried ? 'At the door' : 'At pickup') : readable(away, 10)
    return carried
      ? words(far, 'To the customer', `Order ${code}${order.picked_up_at ? `, picked up ${clock(order.picked_up_at)}` : ''}`)
      : words(far, `To pickup at ${order.restaurant_name}`, `Order ${code}${order.ready_at ? `, ready since ${clock(order.ready_at)}` : ''}`)
  }
  if (order.status === 'DELIVERED') return words('No offers', online, order.delivered_at ? `Free again since ${clock(order.delivered_at)}` : '')
  if (order.status === 'READY' && order.rider_id !== null) return words('No offers', `${order.rider_name ?? 'Somebody else'} has the order`, 'A rider of another demo')
  if (order.status === 'READY' && state.lost) return words('No offers', whatHappened(state.lost), 'It went on to the next nearest rider')
  return words('No offers', online, order.status === 'CANCELLED' ? 'The order is cancelled' : 'The next offer fills this column')
}

export const whatHappened = (lost: NonNullable<State['lost']>): string =>
  lost.how === 'missed' ? `The offer ran out at ${clock(lost.at)}` : `The offer ended at ${clock(lost.at)}`

export function opsWords(order: Order, state: State): Words {
  const { ops } = state
  const own = order.status === 'READY' && order.rider_id === null ? 1 : 0
  const waiting = (ops?.waiting.length ?? 0) + own
  const late = ops?.delays ? lateOf(ops.delays) : null
  const surge = ops?.surge?.cells.some((c) => c.surging) ? 'surge' : 'no surge'
  return count(waiting, '', waiting === 1 ? 'order waits for a rider' : 'orders wait for a rider', `${late === null ? '?' : late.toLocaleString('en-IN')} late, ${surge}`)
}

/** What ops read about this order. */
export function stateForOps(order: Order): string {
  switch (order.status) {
    case 'PLACED':
      return order.payment_status === 'PENDING' ? 'waits for the payment' : 'waits for the restaurant'
    case 'ACCEPTED':
      return 'in the kitchen'
    case 'READY':
      return order.rider_id === null ? 'ready, no rider yet' : `${order.rider_name ?? 'A rider'} has it`
    case 'PICKED_UP':
      return 'on the way'
    case 'DELIVERED': {
      const late = order.delivered_at && order.promised_at ? minutesLate(order.delivered_at, order.promised_at) : 0
      return late > 0 ? `delivered, ${late} min late` : 'delivered, on time'
    }
    default:
      return 'cancelled'
  }
}

export function buttonOf(turn: Turn, order: Order): string {
  const name: Record<Action, string> = { pay: `Pay ${rupees(order.total)}`, ready: 'Food is ready', accept: 'Accept', pickUp: 'Picked up', deliver: 'Delivered' }
  return name[turn.action]
}
