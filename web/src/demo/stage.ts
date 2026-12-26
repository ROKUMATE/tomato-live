import type { Order } from '../api/types'

// Which of the six stages an order is in, and who has to press what. Read from what the
// server says, so a press in another tab, a reload or a lost offer all end up right.

export const STAGES = ['Placed', 'Preparing', 'Offered', 'To the restaurant', 'On the way', 'Delivered'] as const
export type Stage = 0 | 1 | 2 | 3 | 4 | 5

export const ROLES = ['customer', 'restaurant', 'rider', 'ops'] as const
export type Role = (typeof ROLES)[number]
export type Action = 'pay' | 'ready' | 'accept' | 'pickUp' | 'deliver'

type Known = Pick<Order, 'status' | 'payment_status' | 'rider_id'>

export function stageOf(order: Known): Stage {
  switch (order.status) {
    case 'PLACED':
      return 0
    case 'ACCEPTED':
      return 1
    case 'READY':
      return order.rider_id === null ? 2 : 3
    case 'PICKED_UP':
      return 4
    default:
      return 5
  }
}

/** How far an order got, also when it was cancelled on the way. */
export function reachedOf(order: Known & Pick<Order, 'accepted_at' | 'ready_at' | 'rider_assigned_at' | 'picked_up_at'>): Stage {
  if (order.status !== 'CANCELLED') return stageOf(order)
  return order.picked_up_at ? 4 : order.rider_assigned_at ? 3 : order.ready_at ? 2 : order.accepted_at ? 1 : 0
}

/** The two answers about an order can be some ms apart. The one that is further is right. */
export function newest(a: Order | null, b: Order | null): Order | null {
  if (!a || !b) return a ?? b
  if (a.status === 'CANCELLED') return a
  return b.status === 'CANCELLED' || stageOf(b) > stageOf(a) ? b : a
}

export interface Turn {
  role: Role
  action: Action
}

/** offered: an offer is open. ours: the rider is one of this demo's. */
export function turnOf(order: Known, offered: boolean, ours: boolean): Turn | null {
  switch (order.status) {
    case 'PLACED':
      return order.payment_status === 'PENDING' ? { role: 'customer', action: 'pay' } : null
    case 'ACCEPTED':
      return { role: 'restaurant', action: 'ready' }
    case 'READY':
      if (order.rider_id === null) return offered ? { role: 'rider', action: 'accept' } : null
      return ours ? { role: 'rider', action: 'pickUp' } : null
    case 'PICKED_UP':
      return ours ? { role: 'rider', action: 'deliver' } : null
    default:
      return null
  }
}

/** Whose column matters, also while nobody can press anything. */
export const FOCUS: Record<Stage, Role> = { 0: 'customer', 1: 'restaurant', 2: 'rider', 3: 'rider', 4: 'rider', 5: 'customer' }

/** On a small screen: which column is open. */
export interface Tab {
  open: Role
  /** The turn that it last followed. */
  followed: Role
  /** When the visitor chose one. */
  chosen: number
}

/** A visitor who has just chosen a tab may read it first. */
export const READING = 10_000

export function follow(tab: Tab, focus: Role, now: number): Tab {
  if (focus === tab.followed || now - tab.chosen < READING) return tab
  return { ...tab, open: focus, followed: focus }
}

export interface Summary {
  total: string
  parts: { name: string; length: string }[]
}

/** How long it all took, by the server's own times. */
export function summaryOf(o: Pick<Order, 'placed_at' | 'accepted_at' | 'ready_at' | 'rider_assigned_at' | 'picked_up_at' | 'delivered_at'>): Summary | null {
  const steps: [string, string | null][] = [
    ['Paid and accepted', o.accepted_at], ['Cooked', o.ready_at], ['Rider found', o.rider_assigned_at],
    ['Picked up', o.picked_up_at], ['Delivered', o.delivered_at],
  ]
  let before = Date.parse(o.placed_at)
  const parts: Summary['parts'] = []
  for (const [name, at] of steps) {
    if (at === null) return null
    parts.push({ name, length: length(Date.parse(at) - before) })
    before = Date.parse(at)
  }
  return { total: length(before - Date.parse(o.placed_at)), parts }
}

/** "1 min 52 s" */
export function length(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000))
  const [hours, minutes, seconds] = [Math.floor(s / 3600), Math.floor(s / 60) % 60, s % 60]
  if (hours > 0) return `${hours} h ${minutes} min`
  return minutes === 0 ? `${seconds} s` : seconds === 0 ? `${minutes} min` : `${minutes} min ${seconds} s`
}
