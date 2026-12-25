import type { Point } from '../api/types'

export interface Seen extends Point {
  /** When the rider was there, in ms. */
  t: number
}

/** A longer silence stays open. The line never claims a way that nobody saw. */
export const GAP = 20_000

/** Adds a position, unless it is an old one or the same again. */
export function remember(trail: Seen[], next: Seen): Seen[] {
  const last = trail.at(-1)
  return last && next.t <= last.t ? trail : [...trail, next]
}

/** The trail as lines. A position with a gap on both sides is no line at all. */
export function lines(trail: Seen[]): Seen[][] {
  const out: Seen[][] = []
  for (const p of trail) {
    const line = out.at(-1)
    const last = line?.at(-1)
    if (line && last && p.t - last.t <= GAP) line.push(p)
    else out.push([p])
  }
  return out.filter((line) => line.length > 1)
}
