import type { Page, Route } from '@playwright/test'
import type { LiveRider, Order, SupportAnswer, TrackEvent } from '../src/api/types'
import { evening, NOW, order } from '../src/tracking/fixtures'

// The server's answers, made up: the canvas's order at the canvas's time. What the real
// server does is in the other specs.

export { early, evening, NOW, order } from '../src/tracking/fixtures'

/** "seen 5 s ago" at NOW. The server's clock is only known to half a second. */
export const RIDER: LiveRider = { ...order.rider!, updated_at: evening(20, 39, 55.5) }

export const eventOf = (o: Order, type: TrackEvent['type'] = 'snapshot'): TrackEvent => ({
  type, order_id: o.id, status: o.status, rider: o.rider, eta_seconds: o.eta_seconds, eta_at: o.eta_at,
  rider_name: o.rider_name, stops_before: o.stops_before, placed_at: o.placed_at, accepted_at: o.accepted_at, ready_at: o.ready_at,
  rider_assigned_at: o.rider_assigned_at, picked_up_at: o.picked_up_at, delivered_at: o.delivered_at, cancelled_at: o.cancelled_at,
  promised_at: o.promised_at,
})

const EMPTY_TILES = { tilejson: '3.0.0', tiles: ['https://tiles.openfreemap.org/stub/{z}/{x}/{y}.pbf'], minzoom: 0, maxzoom: 14, vector_layers: [] }

// A vector tile by hand: one layer "water" with one square in a corner.
const LAKE = Buffer.from([
  0x1a, 0x20, 0x78, 0x02, 0x0a, 0x05, 0x77, 0x61, 0x74, 0x65, 0x72, 0x28, 0x80, 0x20, 0x12, 0x12, 0x18, 0x03, 0x22, 0x0e,
  0x09, 0x00, 0x00, 0x1a, 0x80, 0x10, 0x00, 0x00, 0x80, 0x10, 0xff, 0x0f, 0x00, 0x0f,
])

/** live: the real ones. stub: tiles with one lake. none: nobody answers. */
export type TileMode = 'live' | 'stub' | 'none'
export const tileMode = (): TileMode => (process.env['TILES'] === 'live' ? 'live' : 'stub')

export async function tiles(page: Page, mode: TileMode): Promise<void> {
  await page.unroute('https://tiles.openfreemap.org/**')
  if (mode === 'live') return
  await page.route('https://tiles.openfreemap.org/**', (route) => {
    if (mode === 'none') return route.abort()
    const cors = { 'Access-Control-Allow-Origin': '*' }
    return route.request().url().endsWith('/planet')
      ? route.fulfill({ json: EMPTY_TILES, headers: cors })
      : route.fulfill({ body: LAKE, contentType: 'application/x-protobuf', headers: cors })
  })
}

export interface Fake {
  order: Order
  /** After the snapshot. */
  events?: TrackEvent[]
  /** What the stream answers instead of events. */
  stream?: (route: Route) => Promise<void>
  read?: (route: Route) => Promise<void>
  support?: (route: Route) => Promise<void>
  tiles?: TileMode
  /** NOW when left out. */
  now?: number
}

export const date = { Date: new Date(NOW).toUTCString() }

export const failure = (status: number, code: string, headers: Record<string, string> = {}) => ({
  status, headers: { ...date, ...headers },
  json: { error: { code, message: 'made up', details: {}, request_id: '7b0c7a54-4c5c-4a0e-9a55-0d6f3c1c2f11' } },
})

export const ANSWER: SupportAnswer = {
  answer: 'Your order is picked up and on the way. I’m sorry that it is running late: the restaurant took longer than planned. It should be with you in about 10 minutes.',
  facts: {
    order_id: order.id, status: 'PICKED_UP', eta_seconds: 600, promised_at: order.promised_at, late: true,
    delay_reason: 'RESTAURANT_SLOW', delay_reasons: [{ reason: 'RESTAURANT_SLOW', minutes: 9 }],
  },
  tool_calls: [], source: 'template',
}

/** Opens the tracking page on a made-up order, with its clock at NOW. */
export async function open(page: Page, fake: Fake): Promise<void> {
  const now = fake.now ?? NOW
  const date = { Date: new Date(now).toUTCString() }
  await page.clock.setFixedTime(now)
  await tiles(page, fake.tiles ?? tileMode())
  // Like the server's: the snapshot is older than what follows it.
  const events = [{ ...eventOf(fake.order), rider: (fake.events?.[0] ?? fake.order).rider }, ...(fake.events ?? [])]
  await page.route('**/api/orders/*/track', (route) =>
    fake.stream ? fake.stream(route) : route.fulfill({
      headers: { ...date, 'Content-Type': 'text/event-stream' },
      body: events.map((e) => `event: ${e.type}\ndata: ${JSON.stringify(e)}\n\n`).join(''),
    }))
  await page.route('**/api/orders/*', (route) => (fake.read ? fake.read(route) : route.fulfill({ json: fake.order, headers: date })))
  await page.route('**/api/support/ask', (route) => (fake.support ? fake.support(route) : route.fulfill({ json: ANSWER, headers: date })))
  await page.goto(`/orders/${fake.order.id}#t=made.up.token`)
}

/** The rider's way on the canvas, in its pixels at 390 px: one position every 5 s. */
const WAY = 'M59.6 337.5 L56.1 333.3 L58.8 328.4 L61.4 323.5 L63.6 318.5 L65.7 313.4 L63.9 309.2 L59.9 305.4 L56.2 301.3 L52.7 297 L49.2 292.7 L46.7 287.7 L44.2 282.8 L41.8 277.8 L39.5 272.8 L37.9 267.5 L37.4 262 L40.1 259.1 L45.5 259.1 L51.1 258.7 L56.6 258.3 L62.1 257.8 L67.6 257.4 L73.1 257 L78.7 256.6 L84.1 255.8 L89.7 255.5 L90.1 250.6 L89.8 245.1 L89.5 239.6 L89.2 234 L88.9 228.5 L88.6 223 L88.3 217.5 L88.1 211.9 L87.8 206.4 L87.6 200.9 L87.4 195.3 L87.1 189.8 L86.8 184.3 L86.5 178.7 L86.2 173.2 L86 167.7'

/** The same way as events, ending at RIDER. */
export function way(o: Order): TrackEvent[] {
  const points = [...WAY.matchAll(/([\d.]+) ([\d.]+)/g)].map((m) => [Number(m[1]), Number(m[2])] as const)
  const perPx = { lng: (o.dropoff.lng - o.pickup.lng) / 254, lat: (o.dropoff.lat - o.pickup.lat) / 234 }
  const end = Date.parse(o.rider!.updated_at!)
  return points.map(([x, y], i) => eventOf({
    ...o,
    rider: {
      ...o.rider!, lng: o.pickup.lng + (x - 59) * perPx.lng, lat: o.pickup.lat + (338 - y) * perPx.lat,
      updated_at: new Date(end - (points.length - 1 - i) * 5000).toISOString(),
    },
  }, 'location'))
}
