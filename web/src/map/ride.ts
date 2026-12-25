import type { Point } from '../api/types'
import { between, distance } from '../lib/geo'
import type { Spot } from './place'
import { GAP, lines, type Seen } from './trail'

/** One glide takes as long as two pings are apart. */
export const GLIDE = 5000
/** Further than this is a jump, for a rider who was silent for a while. */
export const JUMP = 1000

/** How much of a glide is over. */
export const partOf = (start: number, now: number): number => Math.min(1, Math.max(0, (now - start) / GLIDE))

/** A rider's disc between two positions, and the trail behind it. */
export class Ride {
  /** Where the disc is now. */
  at: Point | null
  /** The trail as it is drawn: it ends where the disc is. */
  private drawn: Seen[]
  private glide: { from: Point; to: Point; start: number } | null = null

  constructor(trail: Seen[]) {
    this.drawn = trail
    this.at = trail.at(-1) ?? null
  }

  get moving(): boolean {
    return this.glide !== null
  }

  forget(): void {
    this.at = this.glide = null
    this.drawn = []
  }

  /** passed are positions that came at the same time as next, but are older. */
  moveTo(next: Seen, passed: Seen[], still: boolean): void {
    // A tab in the background draws no frames, so the disc may have to catch up. Or the
    // line would lose every bend that came in the meantime.
    this.advance(performance.now())
    const from = this.at
    const last = this.drawn.at(-1)
    if (from && last && this.glide) {
      // The disc is still on its way to the last position. The line bends where it is.
      this.drawn = [...this.drawn.slice(0, -1), { ...from, t: last.t }]
    }
    this.drawn = [...this.drawn, ...passed, next]
    const jump = !from || still || distance(from, next) > JUMP
    this.glide = jump ? null : { from, to: next, start: performance.now() }
    if (jump) this.at = next
  }

  /** Puts the disc where it has to be by now. True when that ends the glide. */
  advance(now: number): boolean {
    const { glide } = this
    if (!glide) return false
    const part = partOf(glide.start, now)
    this.at = part === 1 ? glide.to : between(glide.from, glide.to, part)
    if (part < 1) return false
    this.glide = null
    return true
  }

  /** The trail for the d of an SVG path. */
  path(project: (p: Point) => Spot): string {
    let points = this.drawn
    const [before, last] = points.slice(-2)
    if (this.glide && this.at && last) {
      // Across a gap the disc still glides, but nothing is drawn behind it.
      points = before && last.t - before.t <= GAP ? [...points.slice(0, -1), { ...this.at, t: last.t }] : points.slice(0, -1)
    }
    return lines(points)
      .map((line) => line.map((p, i) => {
        const { x, y } = project(p)
        return `${i === 0 ? 'M' : 'L'}${x.toFixed(1)} ${y.toFixed(1)}`
      }).join(' '))
      .join(' ')
  }
}
