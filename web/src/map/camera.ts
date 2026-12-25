import { type Box, type Spot, type Size } from './place'

// The numbers of DESIGN.md, "Camera".

export interface Padding {
  top: number
  bottom: number
  left: number
  right: number
}

export const MIN_ZOOM = 11
export const MAX_ZOOM = 15.5
/** The camera moves only when the rider comes this close to the frame. */
export const NEAR_EDGE = 24
/** From this width on the text is a column next to the map. */
export const DESKTOP = 1024
const DRAWN = 1440

/** What keeps the pins out of the text. Drawn for 390 and 1440 px. Between 1024 and
 *  1440 it shrinks, or only 144 px of the map would be left. */
export function padding({ w, h }: Size, desktop: boolean): Padding {
  if (!desktop) return { top: 104, bottom: 62, left: 46, right: 64 }
  const missing = Math.max(0, DRAWN - w)
  const low = Math.max(0, 900 - h)
  return {
    left: Math.max(560, 660 - missing * 0.25),
    right: Math.max(120, 220 - missing * 0.25),
    top: Math.max(100, 170 - low * 0.25),
    bottom: Math.max(90, 150 - low * 0.25),
  }
}

/** The part of the map that nothing lies on or fades into. */
export function frame({ w, h }: Size, desktop: boolean): Box {
  return desktop ? { x: 640, y: 0, w: w - 640, h } : { x: 0, y: 64, w, h: h - 64 - 52 }
}

/** How far to push the picture so that the rider is inside again, and nothing else
 *  leaves it. Zero while they are inside; null when the camera has to zoom out. */
export function nudge(rider: Spot, others: Spot[], f: Box): Spot | null {
  const push = (v: number, from: number, to: number) => (v < from ? v - from : v > to ? v - to : 0)
  const room = (s: Spot) => ({
    x: push(s.x, f.x + NEAR_EDGE, f.x + f.w - NEAR_EDGE),
    y: push(s.y, f.y + NEAR_EDGE, f.y + f.h - NEAR_EDGE),
  })
  const by = room(rider)
  if (by.x === 0 && by.y === 0) return by
  const stay = others.every((s) => {
    const after = room({ x: s.x - by.x, y: s.y - by.y })
    return after.x === 0 && after.y === 0
  })
  return stay ? by : null
}
