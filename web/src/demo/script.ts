import { ApiError, call } from '../api/client'
import type { Actors, Offer, Order, Point } from '../api/types'
import { between } from '../lib/geo'

// Until the demo page exists, the button on the home page opens tracking for an order
// that this script moves along. It plays the restaurant and the riders with the same
// calls that their apps would make, and takes about two minutes. What it needs lies in
// sessionStorage, so a reload goes on where it was.

const KEY = 'tomato.demo'

/** Near Indiranagar in Bengaluru, and a door about 2 km from there. */
export const NEAR: Point = { lat: 12.9719, lng: 77.6412 }
const DOOR: Point = { lat: 12.9852, lng: 77.6585 }
/** Where the riders wait, from the restaurant. The first is the nearest. */
const WAITING: Point[] = [{ lat: 0.006, lng: -0.005 }, { lat: -0.009, lng: 0.008 }, { lat: -0.004, lng: -0.014 }]

const PING = 5000
/** How long each part takes, in ms. */
export const PLAN = { pay: 5000, cook: 10_000, answer: 3000, toRestaurant: 25_000, pickUp: 4000, toDoor: 55_000, handOver: 4000 }
/** Without any progress for this long, the script gives up. */
const PATIENCE = 90_000
/** A step that comes this much too late means that the device slept. */
const SLEPT = 10_000

type Stage = 'placed' | 'cooking' | 'offered' | 'toRestaurant' | 'toDoor'

interface Rider {
  id: string
  token: string
  at: Point
}

export interface Demo {
  order: string
  /** Tokens. */
  customer: string
  restaurant: string
  riders: Rider[]
  pickup: Point
  dropoff: Point
  stage: Stage
  /** When the stage began. */
  since: number
  /** The rider who took the order. */
  chosen: number | null
  /** An offer that was seen, and when. */
  offer: { rider: number; id: string; seen: number } | null
  pinged: number
}

const post = (path: string, token: string, body?: unknown): Promise<unknown> => call('POST', path, { token, body })
const setStatus = (demo: Demo, token: string, status: Order['status']) => post(`/api/orders/${demo.order}/status`, token, { status })

/** Creates the accounts and the order, and starts moving it. */
export async function start(): Promise<Demo> {
  const actors = await call<Actors>('POST', '/api/eval/actors', { body: { riders: WAITING.length, restaurants: 1, customers: 1, near: NEAR } })
  const [customer] = actors.customers
  const [restaurant] = actors.restaurants
  if (!customer || !restaurant) throw new ApiError(0, 'NO_ACTORS', 'The server made no accounts')
  const order = await call<Order>('POST', '/api/orders', {
    token: customer.token,
    headers: { 'Idempotency-Key': crypto.getRandomValues(new Uint32Array(4)).join('-') },
    body: {
      restaurant_id: restaurant.id,
      items: [{ menu_item_id: 'm1', quantity: 2 }, { menu_item_id: 'm2', quantity: 1 }, { menu_item_id: 'm4', quantity: 1 }],
      dropoff: DOOR,
    },
  })
  const { pickup, dropoff } = order
  const demo: Demo = {
    order: order.id, customer: customer.token, restaurant: restaurant.token, pickup, dropoff,
    riders: actors.riders.map(({ id, token }, i) => {
      const by = WAITING[i] ?? { lat: 0, lng: 0 }
      return { id, token, at: { lat: pickup.lat + by.lat, lng: pickup.lng + by.lng } }
    }),
    stage: 'placed', since: Date.now(), chosen: null, offer: null, pinged: 0,
  }
  save(demo)
  run(demo)
  return demo
}

/** Goes on after a reload. */
export function resume(): void {
  const demo = read()
  if (demo) run(demo)
}

let running: ReturnType<typeof setTimeout> | undefined
let runs = 0

function run(demo: Demo): void {
  clearTimeout(running)
  const mine = ++runs
  let progress = Date.now()
  let due = progress
  const next = async () => {
    // Time that nobody was awake for is not time without progress.
    if (Date.now() - due > SLEPT) progress = Date.now()
    const { stage } = demo
    let over = false
    try {
      over = await step(demo, Date.now())
    } catch (e) {
      // 409: somebody did it already, such as a second tab. The rest passes, or doesn't.
      const status = e instanceof ApiError ? e.status : 0
      over = status === 401 || status === 403 || status === 404
    }
    // Another demo has started during the step. What is saved is that one's.
    if (mine !== runs) return
    if (demo.stage !== stage) progress = Date.now()
    if (over || Date.now() - progress > PATIENCE) {
      forget()
      return
    }
    save(demo)
    due = Date.now() + 1000
    running = setTimeout(() => void next(), 1000)
  }
  running = setTimeout(() => void next(), 0)
}

/** Where the rider is who has the order. */
export function place(demo: Demo, now: number): Point {
  const rider = demo.riders[demo.chosen ?? 0]
  const at = rider?.at ?? demo.pickup
  const part = (length: number) => Math.min(1, (now - demo.since) / length)
  if (demo.stage === 'toRestaurant') return between(at, demo.pickup, part(PLAN.toRestaurant))
  if (demo.stage === 'toDoor') return between(demo.pickup, demo.dropoff, part(PLAN.toDoor))
  return at
}

/** Does what is due. True when the order is delivered. */
export async function step(demo: Demo, now: number): Promise<boolean> {
  if (now - demo.pinged >= PING) {
    demo.pinged = now
    const who = demo.chosen === null ? demo.riders : demo.riders.filter((_, i) => i === demo.chosen)
    await Promise.all(who.map((r) => post(`/api/riders/${r.id}/location`, r.token, demo.chosen === null ? r.at : place(demo, now))))
  }
  const enter = (stage: Stage) => {
    demo.stage = stage
    demo.since = now
  }
  const rider = demo.chosen === null ? undefined : demo.riders[demo.chosen]
  const waited = now - demo.since
  switch (demo.stage) {
    case 'placed':
      if (waited < PLAN.pay) return false
      await post('/api/payments/mock/pay', demo.customer, { order_id: demo.order })
      // With AUTO_ACCEPT_ON_PAYMENT it is accepted already, and this changes nothing.
      await done(setStatus(demo, demo.restaurant, 'ACCEPTED'))
      enter('cooking')
      return false
    case 'cooking':
      if (waited < PLAN.cook) return false
      await done(setStatus(demo, demo.restaurant, 'READY'))
      enter('offered')
      return false
    case 'offered':
      await answer(demo, now)
      if (demo.chosen !== null) enter('toRestaurant')
      return false
    case 'toRestaurant':
      if (!rider || waited < PLAN.toRestaurant + PLAN.pickUp) return false
      await done(setStatus(demo, rider.token, 'PICKED_UP'))
      enter('toDoor')
      return false
    case 'toDoor':
      if (!rider || waited < PLAN.toDoor + PLAN.handOver) return false
      await done(setStatus(demo, rider.token, 'DELIVERED'))
      return true
  }
}

/** The server chooses the rider, so ask for the offers of all of them. */
async function answer(demo: Demo, now: number): Promise<void> {
  if (demo.offer && now - demo.offer.seen < PLAN.answer) return
  if (demo.offer) {
    const { rider: i, id } = demo.offer
    const rider = demo.riders[i]
    if (rider) {
      try {
        await post(`/api/riders/${rider.id}/offers/${id}/accept`, rider.token)
        demo.chosen = i
      } catch (e) {
        // Without a clear no, the server may have taken the yes. It takes the same one twice.
        // An offer that is gone is looked for again.
        if (e instanceof ApiError && e.status >= 400 && e.status < 500) demo.offer = null
        throw e
      }
    }
    demo.offer = null
    return
  }
  const lists = await Promise.all(demo.riders.map((r) => call<{ offers: Offer[] }>('GET', `/api/riders/${r.id}/offers`, { token: r.token })))
  lists.forEach(({ offers }, i) => {
    const mine = offers.find((o) => o.order_id === demo.order)
    if (mine) demo.offer = { rider: i, id: mine.offer_id, seen: now }
  })
}

/** 409 means that the order is there already. */
async function done(change: Promise<unknown>): Promise<void> {
  try {
    await change
  } catch (e) {
    if (!(e instanceof ApiError) || e.status !== 409) throw e
  }
}

function read(): Demo | null {
  try {
    return JSON.parse(sessionStorage.getItem(KEY) ?? 'null') as Demo | null
  } catch {
    return null
  }
}

function save(demo: Demo): void {
  try {
    sessionStorage.setItem(KEY, JSON.stringify(demo))
  } catch {
    // Then it ends with the page.
  }
}

function forget(): void {
  try {
    sessionStorage.removeItem(KEY)
  } catch {
    // There was nothing.
  }
}
