// Where plates go when things meet: DESIGN.md, "When things meet". Pixels only, no map.

export interface Spot {
  x: number
  y: number
}
export interface Box extends Spot {
  w: number
  h: number
}
export interface Size {
  w: number
  h: number
}

/** A pin and the plate that belongs to it. */
export interface Pin {
  at: Spot
  /** Half of its width, which nothing may cover. */
  half: number
  /** From its middle to its plate. */
  reach: number
  plate: Size
}

export interface Margins {
  side: number
  top: number
  bottom: number
}

/** The frame's edges that plates keep clear of. */
export const FRAME: Margins = { side: 8, top: 60, bottom: 24 }

/** Rider this close to the restaurant: the ring grows, and the disc sits in it. */
export const AT_RESTAURANT = 40
/** The same at the door. */
export const AT_DOOR = 44

export const boxAround = ({ x, y }: Spot, half: number): Box => ({ x: x - half, y: y - half, w: 2 * half, h: 2 * half })

export const touches = (a: Box, b: Box): boolean => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h

export const far = (a: Spot, b: Spot): number => Math.hypot(a.x - b.x, a.y - b.y)

/** The places a plate tries, in this order: right, left, below, above, above right,
 *  below left. The numbers are those of the canvas. */
export function places({ at, half, reach, plate }: Pin): Box[] {
  const middle = at.x - plate.w / 2
  const level = at.y - plate.h / 2
  const aside = Math.max(reach - 7, half + 1)
  const spots: Spot[] = [
    { x: at.x + reach, y: level },
    { x: at.x - reach - plate.w, y: level },
    { x: middle, y: at.y + reach },
    { x: middle, y: at.y - reach - plate.h },
    { x: at.x + aside, y: at.y - (reach - 11) - plate.h },
    { x: at.x - aside - plate.w, y: at.y + (reach - 11) },
  ]
  return spots.map((s) => ({ ...s, ...plate }))
}

function inside(b: Box, { w, h }: Size, m: Margins): boolean {
  return b.x >= m.side && b.x + b.w <= w - m.side && b.y >= m.top && b.y + b.h <= h - m.bottom
}

/**
 * Finds a place for every plate. pins come in their order of rights: door, rider,
 * restaurant. The answer is a number of places(), or null: then there is no room, and the
 * plate is left out. blocked are other things that no plate may cover.
 */
export function placePlates(pins: Pin[], size: Size, margins = FRAME, blocked: Box[] = []): (number | null)[] {
  const taken = [...blocked, ...pins.map((p) => boxAround(p.at, p.half))]
  return pins.map((pin) => {
    const all = places(pin)
    const free = all.findIndex((b) => inside(b, size, margins) && !taken.some((t) => touches(b, t)))
    const box = all[free]
    if (!box) return null
    taken.push(box)
    return free
  })
}

/** Where the arrow goes for a rider who is outside: on the frame's edge, on the line
 *  from the middle. angle is in degrees, 0 is up. */
export function arrowAt(rider: Spot, frame: Box): { at: Spot; angle: number } {
  const middle = { x: frame.x + frame.w / 2, y: frame.y + frame.h / 2 }
  const dx = rider.x - middle.x
  const dy = rider.y - middle.y
  const part = Math.min(dx === 0 ? Infinity : frame.w / 2 / Math.abs(dx), dy === 0 ? Infinity : frame.h / 2 / Math.abs(dy))
  return { at: { x: middle.x + dx * part, y: middle.y + dy * part }, angle: (Math.atan2(dx, -dy) * 180) / Math.PI }
}
