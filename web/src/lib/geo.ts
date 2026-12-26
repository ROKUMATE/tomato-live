import type { Point } from '../api/types'

const EARTH = 6_371_000
const RAD = Math.PI / 180

/** Metres in a straight line. */
export function distance(a: Point, b: Point): number {
  const lat = Math.sin(((b.lat - a.lat) * RAD) / 2)
  const lng = Math.sin(((b.lng - a.lng) * RAD) / 2)
  return 2 * EARTH * Math.asin(Math.sqrt(lat * lat + Math.cos(a.lat * RAD) * Math.cos(b.lat * RAD) * lng * lng))
}

/** "2.6 km", or "350 m" when that is clearer. A rider wants to know it to 10 m. */
export function readable(metres: number, step = 50): string {
  return metres < 950 ? `${Math.round(metres / step) * step || step} m` : `${(metres / 1000).toFixed(1)} km`
}

export const between = (a: Point, b: Point, part: number): Point => ({
  lat: a.lat + (b.lat - a.lat) * part,
  lng: a.lng + (b.lng - a.lng) * part,
})
