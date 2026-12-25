import type { DelayReason, Order } from '../api/types'
import { bareClock } from '../lib/minutes'

// The time ruler of DESIGN.md: 240 px from "Accepted" to "Expected", with the part that
// cost the most time hatched.

export const HEIGHT = 240
/** Labels closer than this would run into each other. */
const APART = 20
const MINUTE = 60_000
/** Anything longer is cut, and then drawn as long as this. */
const LONGEST = 60 * MINUTE
const CUT_TO = 30 * MINUTE

export interface Label {
  y: number
  /** Bold, in front of the text. */
  time: string | null
  text: string
  kind: 'mark' | 'over' | 'part'
}

export interface Ruler {
  /** Every line across the ruler. */
  ticks: number[]
  labels: Label[]
  now: number | null
  /** How far the ink goes. */
  filled: number
  over: { from: number; to: number } | null
  cuts: number[]
  /** The same in words, for a screen reader. */
  description: string
}

interface Input {
  order: Pick<Order, 'accepted_at' | 'ready_at' | 'rider_assigned_at' | 'picked_up_at' | 'delivered_at' | 'promised_at' | 'prep_minutes' | 'eta_at'>
  reason: DelayReason | null
  /** From support's facts. */
  minutes: number | null
  /** The server's time when the question was asked. */
  now: number
}

const time = (at: string | null | undefined): number | null => (at ? Date.parse(at) : null)

export function ruler({ order, reason, minutes, now }: Input): Ruler | null {
  const start = time(order.accepted_at)
  if (start === null) return null
  const ready = time(order.ready_at)
  const pickedUp = time(order.picked_up_at)
  const delivered = time(order.delivered_at)
  const promised = time(order.promised_at)
  const expected = delivered ?? time(order.eta_at)
  const today = delivered ?? Math.max(now, start)
  const planned = order.prep_minutes === null ? null : start + order.prep_minutes * MINUTE

  const over = hatched({ start, ready, pickedUp, planned, end: today, assigned: time(order.rider_assigned_at) }, reason, minutes)

  const end = Math.max(expected ?? start, promised ?? start, today)
  if (end - start < MINUTE) return null
  const known = [start, ready, pickedUp, promised, expected, today, end, over?.from ?? null, over?.to ?? null]
  const stops = [...new Set(known.filter((t): t is number => t !== null && t >= start && t <= end))].sort((a, b) => a - b)

  // How long each stretch is drawn, and from that where every moment is.
  const drawn = stops.slice(1).map((t, i) => {
    const length = t - (stops[i] ?? t)
    return length > LONGEST ? CUT_TO : length
  })
  const total = drawn.reduce((a, b) => a + b, 0)
  const y = new Map<number, number>([[start, 0]])
  const cuts: number[] = []
  let sum = 0
  stops.slice(1).forEach((t, i) => {
    const before = (sum / total) * HEIGHT
    sum += drawn[i] ?? 0
    y.set(t, (sum / total) * HEIGHT)
    if (t - (stops[i] ?? t) > LONGEST) cuts.push((before + (sum / total) * HEIGHT) / 2)
  })
  const at = (t: number) => y.get(t) ?? 0

  // The most important first: a later one that is too close is left out.
  const wanted: Label[] = []
  const mark = (t: number | null, text: string) => {
    if (t !== null && y.has(t)) wanted.push({ y: at(t), time: bareClock(t), text, kind: 'mark' })
  }
  if (over) wanted.push({ y: (at(over.from) + at(over.to)) / 2, time: null, text: over.text, kind: 'over' })
  mark(expected, delivered === null ? 'Expected at your door' : 'Delivered')
  mark(promised, 'Promised')
  mark(start, 'Accepted')
  mark(ready, 'Ready')
  mark(pickedUp, 'Picked up')
  if (reason === 'RESTAURANT_SLOW' && over && planned !== null && order.prep_minutes !== null) {
    wanted.push({ y: at(over.from) / 2, time: null, text: `Kitchen, ${order.prep_minutes} min planned`, kind: 'part' })
  }
  const labels: Label[] = []
  for (const label of wanted) {
    if (labels.every((other) => Math.abs(other.y - label.y) >= APART)) labels.push(label)
  }

  const ticks = [start, ready, pickedUp, promised, expected].filter((t): t is number => t !== null && y.has(t)).map(at)
  return {
    ticks,
    labels: labels.sort((a, b) => a.y - b.y),
    now: delivered === null ? at(today) : null,
    filled: at(today),
    over: over && { from: at(over.from), to: at(over.to) },
    cuts,
    description: `Time ruler: ${wanted
      .filter((l) => l.kind === 'mark')
      .sort((a, b) => a.y - b.y)
      .map((l) => `${l.time ?? ''} ${l.text}`)
      .concat(over ? [over.text] : [])
      .join(', ')}`,
  }
}

interface Moments {
  start: number
  ready: number | null
  assigned: number | null
  pickedUp: number | null
  planned: number | null
  /** Now, or when it was delivered. */
  end: number
}

/** Which stretch cost the time. */
function hatched(m: Moments, reason: DelayReason | null, minutes: number | null): { from: number; to: number; text: string } | null {
  const stretch = (from: number | null, to: number, text: (n: number) => string, n?: number | null) => {
    if (from === null || to - from < MINUTE / 2) return null
    return { from, to, text: text(n ?? Math.max(1, Math.round((to - from) / MINUTE))) }
  }
  switch (reason) {
    case 'RESTAURANT_SLOW': {
      const to = m.ready ?? m.end
      return m.planned === null
        ? stretch(m.start, to, (n) => `${n} min longer than planned`, minutes)
        : stretch(m.planned, to, (n) => `${n} min longer than planned`)
    }
    case 'NO_RIDER_AVAILABLE':
      return stretch(m.ready, m.assigned ?? m.pickedUp ?? m.end, (n) => `${n} min until a rider was free`)
    case 'RIDERS_NOT_RESPONDING':
      return stretch(m.ready, m.assigned ?? m.pickedUp ?? m.end, (n) => `${n} min until a rider said yes`)
    case 'RIDER_SLOW':
    case 'RIDER_OFFLINE': {
      // The rider can also be slow on the way to the restaurant.
      const from = m.pickedUp ?? m.assigned
      return stretch(from, m.end, (n) => (minutes ? `${n} min longer than planned` : `${n} min on the way`), minutes)
    }
    default:
      return null
  }
}
