import type { Spot } from './place'

// Red squares that would touch become one. It has the longest wait, and says how many
// more there are.

export interface Waiting {
  id: string
  at: Spot
  minutes: number
}

export interface Square extends Waiting {
  /** The others under it. */
  more: number
}

/** From the middle of a square to its white edge. */
export const EDGE = 14
/** The part with "+4" lies to the right of it. */
export const MORE = 32

/** The longest waits are drawn first, and take in whoever would touch them. */
export function merge(waiting: Waiting[]): Square[] {
  const out: Square[] = []
  for (const one of [...waiting].sort((a, b) => b.minutes - a.minutes || a.id.localeCompare(b.id))) {
    const host = out.find((s) => near(s, one))
    if (host) host.more++
    else out.push({ ...one, more: 0 })
  }
  // A square that took others in is wider now, and may touch the next one.
  for (let i = 0; i < out.length; i++) {
    for (let j = out.length - 1; j > i; j--) {
      const [a, b] = [out[i], out[j]]
      if (!a || !b || !near(a, b)) continue
      const wider = a.more === 0
      a.more += b.more + 1
      out.splice(j, 1)
      if (!wider) continue
      // It reaches further now, also to one that was looked at before.
      i = -1
      break
    }
  }
  return out
}

const right = (s: Waiting): number => s.at.x + EDGE + ('more' in s && (s as Square).more > 0 ? MORE : 0)

function near(a: Waiting, b: Waiting): boolean {
  return a.at.x - EDGE < right(b) && b.at.x - EDGE < right(a) && Math.abs(a.at.y - b.at.y) < 2 * EDGE
}
