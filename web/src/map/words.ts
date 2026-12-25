import type { Order, Point } from '../api/types'
import { distance, readable } from '../lib/geo'

/** Closer than this is "at". */
const THERE = 60

/** What the map shows, for somebody who can't see it. */
export function whereabouts(order: Order, withRider: boolean): string {
  const { pickup, dropoff, rider } = order
  const places = `The restaurant is ${direction(dropoff, pickup)} of your door, ${readable(distance(pickup, dropoff))} in a straight line.`
  if (!withRider || rider?.lat == null || rider.lng == null) return places
  const at = { lat: rider.lat, lng: rider.lng }
  if (distance(at, dropoff) < THERE) return 'The rider is at your door.'
  if (distance(at, pickup) < THERE) return `The rider is at the restaurant. ${places}`
  return `${places} The rider is ${readable(distance(at, dropoff))} from your door.`
}

function direction(from: Point, to: Point): string {
  const east = (to.lng - from.lng) * Math.cos((from.lat * Math.PI) / 180)
  const turn = Math.round((Math.atan2(east, to.lat - from.lat) * 4) / Math.PI)
  return ['north', 'northeast', 'east', 'southeast', 'south', 'southwest', 'west', 'northwest'][(turn + 8) % 8] ?? 'north'
}
