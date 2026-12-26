import { ApiError, call } from '../api/client'
import type { Actors, Order, Point } from '../api/types'
import { between } from '../lib/geo'
import type { Role } from './stage'

// The accounts and the order of one demo. They lie in sessionStorage: a reload goes on
// where it was, and two tabs are two demos.

const KEY = 'tomato.demo'

/** Near Indiranagar in Bengaluru, and a door about 2 km from there. */
export const NEAR: Point = { lat: 12.9719, lng: 77.6412 }
const DOOR: Point = { lat: 12.9852, lng: 77.6585 }
/** Where the riders wait, from the restaurant. The first is the nearest. */
const WAITING: Point[] = [{ lat: 0.006, lng: -0.005 }, { lat: -0.009, lng: 0.008 }, { lat: -0.004, lng: -0.014 }]

/** How long the rides take, in ms. Real ones would be too long to watch. */
export const RIDE = { pickup: 25_000, dropoff: 55_000 }

export interface Account {
  id: string
  token: string
}

export interface DemoRider extends Account {
  at: Point
}

/** The rider who has the order, on the way to one of its two places. */
export interface Ride {
  rider: number
  goal: 'pickup' | 'dropoff'
  from: Point
  since: number
}

export interface Session {
  order: string
  /** Tokens. */
  customer: string
  restaurant: string
  viewer: string
  riders: DemoRider[]
  pickup: Point
  dropoff: Point
  ride: Ride | null
  /** The last thing that somebody pressed or that the order did. */
  active: number
  /** "Play it for me" is on. */
  playing: boolean
  /** An offer that nobody took. */
  lost: { how: 'missed' | 'takenBack'; at: number } | null
  /** The last call of each column that changed something, for its last line. */
  posted: Partial<Record<Role, string>>
}

/** "POST /api/orders/…/status READY · 200", with the whole address and what was sent as the status. */
export function posted(path: string, end: string, body?: unknown): string {
  const status = (body as { status?: string } | undefined)?.status
  return `POST ${path}${status ? ` ${status}` : ''} · ${end}`
}

/** Creates everything. onAccounts is called when only the order is still missing. */
export async function create(onAccounts?: () => void): Promise<Session> {
  const actors = await call<Actors>('POST', '/api/eval/actors', { body: { riders: WAITING.length, restaurants: 1, customers: 1, near: NEAR } })
  const [customer] = actors.customers
  const [restaurant] = actors.restaurants
  if (!customer || !restaurant) throw new ApiError(0, 'NO_ACTORS', 'The server made no accounts')
  onAccounts?.()
  let ordered: string | undefined
  const [order, viewer] = await Promise.all([
    call<Order>('POST', '/api/orders', {
      token: customer.token,
      onStatus: (status) => { ordered = posted('/api/orders', String(status)) },
      headers: { 'Idempotency-Key': crypto.getRandomValues(new Uint32Array(4)).join('-') },
      body: { restaurant_id: restaurant.id, items: [{ menu_item_id: 'm1', quantity: 2 }, { menu_item_id: 'm2', quantity: 1 }], dropoff: DOOR },
    }),
    call<{ token: string }>('POST', '/api/eval/viewer'),
  ])
  const { pickup, dropoff } = order
  const session: Session = {
    order: order.id, customer: customer.token, restaurant: restaurant.token, viewer: viewer.token, pickup, dropoff,
    riders: actors.riders.map(({ id, token }, i) => {
      const by = WAITING[i] ?? { lat: 0, lng: 0 }
      return { id, token, at: { lat: pickup.lat + by.lat, lng: pickup.lng + by.lng } }
    }),
    ride: null, active: Date.now(), playing: false, lost: null, posted: { ...(ordered && { customer: ordered }) },
  }
  save(session)
  return session
}

/** Where a rider is now. By the clock, so a tab that slept is not behind. */
export function placeOf(session: Session, rider: number, now: number): Point {
  const { ride } = session
  if (ride?.rider !== rider) return session.riders[rider]?.at ?? session.pickup
  return between(ride.from, session[ride.goal], Math.min(1, Math.max(0, (now - ride.since) / RIDE[ride.goal])))
}

export function read(): Session | null {
  try {
    const saved = JSON.parse(sessionStorage.getItem(KEY) ?? 'null') as Partial<Session> | null
    return saved?.viewer ? { ...(saved as Session), posted: saved.posted ?? {} } : null // an older page has saved something else
  } catch {
    return null
  }
}

export function save(session: Session): void {
  try {
    sessionStorage.setItem(KEY, JSON.stringify(session))
  } catch {
    // Then it ends with the page.
  }
}

export function forget(): void {
  try {
    sessionStorage.removeItem(KEY)
  } catch {
    // There was nothing.
  }
}
