import type { Page, Route } from '@playwright/test'
import type { Offer, Order, Point } from '../src/api/types'
import type { Session } from '../src/demo/session'
import type { Cell, OpsRider } from '../src/ops/view'
import { early, eventOf, evening, failure, NOW, order, tileMode, tiles } from './fake'

// Every state of the rider, the board, ops and the demo, with the canvas's data. The
// server is made up; the other specs use the real one.

/** What to answer: JSON, or a function that does it. */
type Answers = Record<string, unknown>

export interface PageState {
  page: 'rider' | 'restaurant' | 'ops' | 'demo'
  name: string
  heading: string | RegExp
  says: (string | RegExp)[]
  /** Which width the canvas has it at. Without one, it isn't drawn. */
  drawn?: { width: number; height: number; as: string }
  role?: string
  answers: Answers
  /** Rider: signed in by a link, not by themselves. */
  linked?: boolean
  /** Before the page opens. */
  before?: (page: Page) => Promise<unknown>
  /** Once it is open. */
  then?: (page: Page, world: World) => Promise<void>
}

/** What the made-up server says can change while the page is open. */
export class World {
  now = NOW
  answers: Answers
  private readonly page: Page
  constructor(page: Page, answers: Answers) {
    this.page = page
    this.answers = answers
  }
  async later(ms: number): Promise<void> {
    this.now += ms
    await this.page.clock.setFixedTime(this.now)
  }
  get date() {
    return { Date: new Date(this.now).toUTCString() }
  }
}

const tokenOf = (role: string, sub = order.rider_id!): string =>
  `made.${Buffer.from(JSON.stringify({ sub, role })).toString('base64url')}.up`

const PATHS = { rider: '/rider', restaurant: '/restaurant', ops: '/ops', demo: '/demo' }
const ROLES = { rider: 'rider', restaurant: 'restaurant', ops: 'viewer', demo: '' }

/** Opens a page of a made-up city, with its clock at NOW. */
export async function openPage(page: Page, state: PageState): Promise<World> {
  const world = new World(page, state.answers)
  await page.clock.setFixedTime(NOW)
  await tiles(page, tileMode())
  await page.route((url) => url.pathname.startsWith('/api/'), async (route) => {
    const url = new URL(route.request().url())
    // The name that fits the end best wins: "/track" before "/api/orders/".
    const end = (k: string) => url.pathname.lastIndexOf(k) + k.length
    const key = Object.keys(world.answers).filter((k) => url.pathname.includes(k)).sort((a, b) => end(b) - end(a) || b.length - a.length)[0]
    const answer = key === undefined ? {} : world.answers[key]
    if (typeof answer === 'function') return (answer as (r: Route) => Promise<void>)(route)
    return route.fulfill({ json: answer, headers: world.date })
  })
  await state.before?.(page)
  const role = state.role ?? ROLES[state.page]
  if (state.page === 'rider' && role && !state.linked) {
    // A token in the address would count as somebody's link.
    await page.addInitScript((t) => sessionStorage.setItem('tomato.token', t), tokenOf(role))
    await page.goto(PATHS.rider)
  } else {
    await page.goto(`${PATHS[state.page]}${role ? `#t=${tokenOf(role)}` : ''}`)
  }
  await state.then?.(page, world)
  return world
}

const lost = (route: Route) => route.abort()
const never = () => new Promise<void>(() => undefined)
const minutes = (n: number) => new Date(NOW - n * 60_000 - 5000).toISOString()
const idOf = (code: string) => `${code.toLowerCase().padEnd(8, '0')}-6a0e-4a4e-9d55-0f0c5b3f7a10`
const list = (orders: Order[], leftovers = 0) => ({ orders, next_cursor: null, leftovers })
const make = (code: string, items: [number, string][], more: Partial<Order>): Order => ({
  ...order, ...early, id: idOf(code), items: items.map(([quantity, name]) => ({ name, quantity, price: 200 })), ...more,
})

// The rider.

const HERE: Point = { lat: 12.957, lng: 77.6403 } // 670 m from the restaurant
const ON_THE_WAY: Point = { lat: 12.9693, lng: 77.6449 }
const mine: Order = { ...order, id: idOf('5F0C') }
const toPickup: Order = { ...mine, status: 'READY', picked_up_at: null }
const other: Order = { ...mine, id: idOf('B6D2'), rider_assigned_at: evening(20, 20), dropoff: { lat: 12.9675, lng: 77.6545 }, items: order.items.slice(0, 2) }
const offer: Offer = {
  offer_id: '3f1c9a52-6a0e-4a4e-9d55-0f0c5b3f7aff', order_id: mine.id, restaurant_name: order.restaurant_name,
  expires_at: new Date(NOW + 23_500).toISOString(), distance_m: 670, pickup: order.pickup, dropoff: order.dropoff,
  batched_with: null, surge: false, surge_ratio: null,
}

const standing = (at: Point) => async (page: Page) => {
  await page.context().grantPermissions(['geolocation'])
  await page.context().setGeolocation({ latitude: at.lat, longitude: at.lng })
  await page.addInitScript((id) => sessionStorage.setItem('tomato.sharing', id), order.rider_id!)
}
const rides = (orders: Order[], offers: Offer[] = []) => ({ '/offers': { offers }, '/api/orders': list(orders), '/api/orders/': orders[0] ?? {}, '/location': {} })
const PHONE = { width: 390, height: 844 }

const rider: PageState[] = [
  { page: 'rider', name: 'explain', heading: 'Share your position', says: ['Not online', /Your browser asks you next/, 'Go online'], answers: rides([]) },
  {
    page: 'rider', name: 'explain-link', linked: true, heading: 'Share your position',
    says: ['This page was opened with a link. Your position will go to the account of whoever made it. Go online only if you trust them.', 'Go online'],
    answers: rides([]), before: standing(HERE), // an earlier yes in this tab doesn't count
  },
  { page: 'rider', name: 'waiting', drawn: { ...PHONE, as: 'Waiting' }, heading: 'No offers now', says: [/Online, position sent \d s ago/], answers: rides([]), before: standing(HERE) },
  { page: 'rider', name: 'offer', drawn: { ...PHONE, as: 'Offer' }, heading: 'New offer', says: ['Decline', 'Accept', '670 m to the restaurant', '3.7 km on to the customer', 'In a straight line, from the restaurant'], answers: rides([], [offer]), before: standing(HERE) },
  { page: 'rider', name: 'offer-batched', heading: 'New offer', says: [/Goes together with the order you have/], answers: rides([toPickup], [{ ...offer, order_id: other.id, batched_with: mine.id }]), before: standing(HERE) },
  {
    page: 'rider', name: 'missed', drawn: { ...PHONE, as: 'Missed' }, heading: 'Too late for that one', says: [/The 30 seconds were over/, 'OK'], answers: rides([], [offer]), before: standing(HERE),
    then: async (page, world) => {
      await page.getByRole('heading', { name: 'New offer' }).waitFor()
      world.answers = rides([])
      await world.later(24_000)
    },
  },
  {
    page: 'rider', name: 'taken-back', drawn: { ...PHONE, as: 'TakenBack' }, heading: 'Offer taken back', says: [/The order was cancelled/, 'OK'], answers: rides([], [offer]), before: standing(HERE),
    then: async (page, world) => {
      await page.getByRole('heading', { name: 'New offer' }).waitFor()
      world.answers = rides([])
    },
  },
  { page: 'rider', name: 'to-restaurant', drawn: { ...PHONE, as: 'ToRestaurant' }, heading: /^\d+ m to pickup$/, says: ['Order 5F0C, ready since 8:29 pm', '2 Chicken donne biryani', 'Picked up'], answers: rides([toPickup]), before: standing(HERE) },
  { page: 'rider', name: 'to-customer', drawn: { ...PHONE, as: 'ToCustomer' }, heading: /^[\d.]+ km to go$/, says: ['Due there at 8:50 pm', 'Order 5F0C, picked up 8:33 pm', 'Delivered'], answers: rides([mine]), before: standing(ON_THE_WAY) },
  { page: 'rider', name: 'two-orders', drawn: { ...PHONE, as: 'TwoOrders' }, heading: 'Two drops', says: ['First, because you accepted it first', /Then this one, 2\.\d km further/, 'B6D2 delivered'], answers: rides([mine, other]), before: standing(ON_THE_WAY) },
  { page: 'rider', name: 'two-pickups', heading: 'Two pickups', says: ['Then this one, at the same restaurant', 'B6D2 picked up'], answers: rides([toPickup, { ...toPickup, id: other.id, rider_assigned_at: other.rider_assigned_at }]), before: standing(HERE) },
  { page: 'rider', name: 'loading', drawn: { ...PHONE, as: 'Loading' }, heading: 'One moment', says: ['Connecting'], answers: { ...rides([]), '/offers': never, '/api/orders': never }, before: standing(HERE) },
  {
    page: 'rider', name: 'no-position', drawn: { ...PHONE, as: 'Failed' }, heading: 'This phone shares no position', says: ['Not online', 'Try again'], answers: rides([]),
    then: (page) => page.getByRole('button', { name: 'Go online' }).click(),
  },
  {
    page: 'rider', name: 'offline', drawn: { ...PHONE, as: 'Offline' }, heading: 'You are offline', says: ['No position for 60 seconds', 'Go online'], answers: rides([]), before: standing(HERE),
    then: async (page, world) => {
      await page.getByRole('heading', { name: 'No offers now' }).waitFor()
      world.answers['/location'] = never
      await world.later(62_000)
    },
  },
  { page: 'rider', name: 'store-down', heading: 'Positions don’t arrive', says: [/The fault is on our side/], answers: { ...rides([]), '/location': (r: Route) => r.fulfill(failure(503, 'LOCATION_STORE_UNAVAILABLE')) }, before: standing(HERE) },
  { page: 'rider', name: 'store-down-order', heading: 'To the restaurant', says: [/The fault is on our side/, 'Picked up'], answers: { ...rides([toPickup]), '/location': (r: Route) => r.fulfill(failure(503, 'LOCATION_STORE_UNAVAILABLE')) }, before: standing(HERE) },
  { page: 'rider', name: 'no-answer', heading: 'No answer from the server', says: ['Try now'], answers: { '/api': lost }, before: standing(HERE) },
  { page: 'rider', name: 'wrong-role', role: 'customer', heading: 'This page is for riders', says: ['You are signed in as a customer.', 'Sign in with another account'], answers: {} },
]

// The board.

const waits = make('9C1A', [[1, 'Mutton donne biryani'], [2, 'Egg masala']], { status: 'READY', ready_at: minutes(11) })
const board: Order[] = [
  make('7B20', [[1, 'Mutton donne biryani']], { status: 'PLACED', payment_status: 'PENDING', placed_at: minutes(1), accepted_at: null, ready_at: null }),
  make('A467', [[2, 'Chicken donne biryani']], { status: 'ACCEPTED', accepted_at: minutes(9), ready_at: null }),
  make('D81F', [[1, 'Chicken donne biryani'], [1, 'Kheema balls']], { status: 'ACCEPTED', accepted_at: minutes(18), ready_at: null }),
  waits,
  make('C2B9', [[1, 'Pepper chicken dry']], { status: 'READY', ready_at: minutes(4), rider_id: idOf('1'), rider_name: 'Imran K' }),
  make('4E7A', [[2, 'Chicken donne biryani'], [1, 'Pepper chicken dry'], [1, 'Egg masala']], { status: 'READY', ready_at: minutes(1), rider_id: idOf('2'), rider_name: 'Suresh M' }),
  make('61AE', [[1, 'Mutton donne biryani']], { status: 'PICKED_UP', picked_up_at: evening(20, 31), rider_id: idOf('3'), rider_name: 'Farhan A' }),
  make('E07D', [[3, 'Egg masala']], { status: 'PICKED_UP', picked_up_at: evening(20, 26), rider_id: idOf('4'), rider_name: 'Lakshmi R' }),
]
const WALL = { width: 1024, height: 768 }
const named = { restaurants: [{ id: order.rider_id, name: order.restaurant_name }], next_cursor: null }

const restaurant: PageState[] = [
  { page: 'restaurant', name: 'full', drawn: { ...WALL, as: 'Board' }, heading: 'Chikkanna Military Hotel', says: ['Order 9C1A waits for a rider', '18 min, 3 over plan', '9 of 15 min', '4 min. Imran K is coming', '8:31 pm, Farhan A', 'Not paid yet, 1 min'], answers: { '/api/orders': list(board) } },
  { page: 'restaurant', name: 'cancel', heading: 'Chikkanna Military Hotel', says: ['Cancel order 9C1A?', 'Yes, cancel it', 'Keep it'], answers: { '/api/orders': list(board) }, then: (page) => page.getByRole('button', { name: 'Cancel order' }).click() },
  { page: 'restaurant', name: 'accept', heading: 'Chikkanna Military Hotel', says: ['Paid. Waits for you', 'Paid orders wait for your yes', 'Accept'], answers: { '/api/orders': list([{ ...board[0]!, payment_status: 'PAID' }]) } },
  { page: 'restaurant', name: 'empty', drawn: { ...WALL, as: 'Empty' }, heading: 'Chikkanna Military Hotel', says: ['No new orders', 'Nothing to cook', 'Nothing waits for a rider', 'Nothing on the road'], answers: { '/api/orders': list([]), '/api/restaurants': named } },
  { page: 'restaurant', name: 'loading', drawn: { ...WALL, as: 'Loading' }, heading: 'Your restaurant', says: ['Loading your orders'], answers: { '/api/orders': never } },
  {
    page: 'restaurant', name: 'failed', drawn: { ...WALL, as: 'Failed' }, heading: 'Chikkanna Military Hotel', says: ['Not up to date since 8:40 pm', 'Last update 8:40 pm', 'Try now', '11 min, no rider yet.'], answers: { '/api/orders': list(board) },
    then: async (page, world) => {
      await page.getByText('9C1A').first().waitFor()
      world.answers = { '/api': lost }
      await page.getByRole('alert').waitFor({ timeout: 15_000 })
    },
  },
  { page: 'restaurant', name: 'no-answer', heading: 'Your restaurant', says: ['Your orders didn’t load', 'Try now'], answers: { '/api': lost } },
  { page: 'restaurant', name: 'wrong-role', role: 'rider', heading: 'This page is for restaurants', says: ['You are signed in as a rider.', 'To your own page'], answers: {} },
]

// Ops.

let seed = 11
const random = () => (seed = (seed * 16807) % 2147483647) / 2147483647
const around = (p: Point, by: number): Point => ({ lat: p.lat + (random() - 0.5) * by, lng: p.lng + (random() - 0.5) * by })
const CITY: Point = { lat: 12.952, lng: 77.618 }
const KORAMANGALA: Point = { lat: 12.9345, lng: 77.6235 }
export const cityRiders = (n: number, offline = 4): OpsRider[] =>
  Array.from({ length: n }, (_, i) => ({
    id: `rider-${i}`, ...around(CITY, 0.085), online: i >= offline, capacity: 2,
    load: i < offline ? 1 : i < offline + 31 ? 0 : i < offline + 74 ? 1 : 2,
  }))
const waiting = (code: string, name: string, ago: number, at: Point): Order => make(code, [[1, 'Dosa']], { status: 'READY', restaurant_name: name, ready_at: minutes(ago), pickup: at })
const cooks = Array.from({ length: 30 }, (_, i) => make(`AA${10 + i}`, [[1, 'Dosa']], { status: 'ACCEPTED', pickup: around(CITY, 0.08), ready_at: null }))
const rolls = Array.from({ length: 77 }, (_, i) => make(`BB${10 + i}`, [[1, 'Dosa']], { status: 'PICKED_UP' }))
const near = (lat: number, lng: number): Point => ({ lat: KORAMANGALA.lat + lat, lng: KORAMANGALA.lng + lng })
const longest = [
  waiting('9C1A', 'Chikkanna Military Hotel', 11, { lat: 12.9626, lng: 77.6381 }),
  waiting('B3F7', 'Koramangala Donne House', 9, near(0, 0)), waiting('0D62', 'Gandhi Bazaar Tiffins', 7, { lat: 12.945, lng: 77.571 }),
  waiting('F18E', 'Koramangala Donne House', 6, near(0.0002, 0)), waiting('4A9B', '80 Feet Road Kitchen', 4, near(0.0009, 0.0011)),
  waiting('77D0', 'Sri Annapoorna Bhavan', 3, near(-0.0008, 0.0006)), waiting('C25E', '80 Feet Road Kitchen', 2, near(0.0009, 0.0011)),
]
const cell = (lat: number, lng: number): Cell => ({ lat, lng, demand: 5, supply: 2, ratio: 2.5, surging: true })
const measured_at = new Date(NOW - 1900).toISOString()
const surge = { enabled: true, measured_at, cells: [cell(12.9285, 77.6174), cell(12.9285, 77.6266), cell(12.9375, 77.621), cell(12.9375, 77.6302)] }
const riders = { riders: cityRiders(100), complete: true }
const delays = { since: '', complete: true, orders: [], counts: { RESTAURANT_SLOW: 9, NO_RIDER_AVAILABLE: 6, RIDER_SLOW: 4, RIDERS_NOT_RESPONDING: 3, RIDER_OFFLINE: 1, PAYMENT_PENDING: 0 } }
const city = { '/api/orders': list([...longest, ...cooks, ...rolls], 3000), '/ops/riders': riders, '/ops/delays': delays, '/ops/surge': surge }
const quiet = {
  '/api/orders': list([]), '/ops/riders': { complete: true, riders: riders.riders.slice(4).map((r) => ({ ...r, load: 0 })) },
  '/ops/delays': { ...delays, counts: {} }, '/ops/surge': { ...surge, cells: [] },
}
const DESK = { width: 1440, height: 900 }

const ops: PageState[] = [
  { page: 'ops', name: 'busy', drawn: { ...DESK, as: 'Ops' }, heading: 'Tomato ops', says: ['Chikkanna Military Hotel', 'in surge', 'Restaurant slow', '4 of about 1 km each, measured 2 s ago', '3,000 open orders are older than 60 minutes and not shown.'], answers: city },
  { page: 'ops', name: 'quiet', drawn: { ...DESK, as: 'Quiet' }, heading: 'Tomato ops', says: ['No order waits for a rider.', 'Nothing was late.', 'Riders are not scarce anywhere.', 'Measured 2 s ago'], answers: quiet },
  { page: 'ops', name: 'loading', drawn: { ...DESK, as: 'Loading' }, heading: 'Tomato ops', says: ['Loading the city'], answers: { '/api': never } },
  { page: 'ops', name: 'no-riders', drawn: { ...DESK, as: 'Failed' }, heading: 'Tomato ops', says: ['Rider positions are not available', /The location store doesn’t answer/, 'Try now'], answers: { ...city, '/ops/riders': (r: Route) => r.fulfill(failure(503, 'LOCATION_STORE_UNAVAILABLE')) } },
  { page: 'ops', name: 'surge-off', heading: 'Tomato ops', says: ['Surge is switched off on this server.'], answers: { ...city, '/ops/surge': { enabled: false, measured_at: null, cells: [] } } },
  { page: 'ops', name: 'no-answer', heading: 'Tomato ops', says: ['The city didn’t load', 'Try now'], answers: { '/api': lost } },
  { page: 'ops', name: 'wrong-role', role: 'customer', heading: 'This page is for ops', says: ['You are signed in as a customer.'], answers: {} },
]

// The demo.

const PICKUP: Point = { lat: 12.9719, lng: 77.6412 }
const DOOR: Point = { lat: 12.9852, lng: 77.6585 }
const demoOrder: Order = {
  ...order, ...early, id: idOf('5F0C'), restaurant_name: 'Dosa Corner', pickup: PICKUP, dropoff: DOOR, total: 280, prep_minutes: 15,
  items: [{ name: 'Masala Dosa', quantity: 2, price: 120 }, { name: 'Filter Coffee', quantity: 1, price: 40 }],
  placed_at: evening(20, 36), accepted_at: evening(20, 36), ready_at: evening(20, 37), promised_at: evening(21, 4), eta_seconds: 16 * 60, eta_at: evening(20, 56),
}
const has = { rider_id: idOf('C'), rider_name: 'Rider 3', rider_assigned_at: evening(20, 38), stops_before: 0 }
const at = (p: Point) => ({ id: idOf('C'), ...p, updated_at: evening(20, 39, 57), stale: false })
const stages: Record<string, Order> = {
  placed: { ...demoOrder, status: 'PLACED', payment_status: 'PENDING', accepted_at: null, ready_at: null, promised_at: null, eta_seconds: null, eta_at: null },
  preparing: { ...demoOrder, status: 'ACCEPTED', ready_at: null, eta_seconds: 23 * 60, eta_at: evening(21, 3) },
  offered: { ...demoOrder, status: 'READY' },
  toRestaurant: { ...demoOrder, ...has, status: 'READY', eta_seconds: 11 * 60, eta_at: evening(20, 51), rider: at({ lat: 12.9662, lng: 77.6431 }) },
  onTheWay: { ...demoOrder, ...has, status: 'PICKED_UP', picked_up_at: evening(20, 39), eta_seconds: 3 * 60, eta_at: evening(20, 43), rider: at({ lat: 12.9805, lng: 77.6553 }) },
  delivered: { ...demoOrder, ...has, status: 'DELIVERED', picked_up_at: evening(20, 38, 30), delivered_at: evening(20, 39, 30), eta_seconds: null, eta_at: null },
  cancelled: { ...demoOrder, status: 'CANCELLED', cancelled_at: evening(20, 39), eta_seconds: null, eta_at: null },
}
const session: Session = {
  order: demoOrder.id, customer: tokenOf('customer'), restaurant: tokenOf('restaurant'), viewer: tokenOf('viewer'), pickup: PICKUP, dropoff: DOOR,
  riders: [{ id: idOf('A'), token: 'a', at: { lat: 12.9779, lng: 77.6362 } }, { id: idOf('B'), token: 'b', at: { lat: 12.9629, lng: 77.6492 } }, { id: idOf('C'), token: 'c', at: { lat: 12.9679, lng: 77.6272 } }],
  ride: null, active: NOW, playing: false, lost: null, posted: {},
}
const demoOffer: Offer = { ...offer, order_id: demoOrder.id, restaurant_name: 'Dosa Corner', expires_at: new Date(NOW + 25_500).toISOString(), pickup: PICKUP, dropoff: DOOR }
const saved = (more: Partial<Session> = {}) => (page: Page) =>
  page.addInitScript((s) => sessionStorage.setItem('tomato.demo', s), JSON.stringify({ ...session, ...more }))
/** The last calls that changed something on the way to an order like this. */
const postedFor = ({ id, status, rider_id }: Order): Session['posted'] => {
  const [own, theirs] = [`POST /api/orders/${id}/status`, `POST /api/riders/${idOf('C')}/offers/${offer.offer_id}/accept · 200`]
  const rider = { PICKED_UP: `${own} PICKED_UP · 200`, DELIVERED: `${own} DELIVERED · 200` }[status as string] ?? (rider_id ? theirs : undefined)
  return {
    customer: status === 'PLACED' ? 'POST /api/orders · 201' : 'POST /api/payments/mock/pay · 200',
    ...(['PLACED', 'ACCEPTED'].includes(status) ? {} : { restaurant: `${own} READY · 200` }), ...(rider && { rider }),
  }
}
const played = (o: Order, offers: Offer[] = []) => {
  const events = [eventOf(o), ...(o.rider ? [eventOf(o, 'location')] : [])]
  let streams = 0
  return {
    '/api/orders': list([o]), '/api/orders/': o, '/location': {}, '/offers': { offers: [] }, [`/riders/${idOf('A')}/offers`]: { offers },
    '/track': (r: Route) => (streams++ > 0 ? never() : r.fulfill({ headers: { Date: new Date(NOW).toUTCString(), 'Content-Type': 'text/event-stream' }, body: events.map((e) => `event: ${e.type}\ndata: ${JSON.stringify(e)}\n\n`).join('') })),
    '/ops/riders': { complete: true, riders: session.riders.map((r, i) => ({ id: r.id, ...r.at, online: true, load: i === 2 && o.rider ? 1 : 0, capacity: 2 })) },
    '/ops/delays': { ...delays, counts: {} }, '/ops/surge': { ...surge, cells: [] },
  }
}
const WIDE = { width: 1440, height: 832 }
const ready = (page: Page) => page.getByText(/^GET /).first().waitFor({ state: 'attached' })
const demoState = (name: string, as: string | null, says: PageState['says'], answers: PageState['answers'], { session: own, ...more }: Partial<PageState> & { session?: Partial<Session> } = {}): PageState => ({
  page: 'demo', name, heading: 'One order, live', says, answers,
  before: saved({ ...('/api/orders/' in answers && { posted: postedFor(answers['/api/orders/'] as Order) }), ...own }), ...(as ? { drawn: { ...WIDE, as } } : {}), ...more,
})

const demo: PageState[] = [
  demoState('placed', 'Placed', ['Pay to start', 'Your turn', 'Pay ₹280', 'Play it for me'], played(stages['placed']!)),
  demoState('preparing', 'Demo-2', ['Preparing', 'Your turn', 'Food is ready'], played(stages['preparing']!)),
  demoState('offered', 'Demo', [/\d+ seconds left|seconds/, 'New offer', 'Accept'], played(stages['offered']!, [demoOffer])),
  demoState('to-restaurant', 'Demo-3', ['To pickup at Dosa Corner', 'Picked up'], played(stages['toRestaurant']!)),
  demoState('on-the-way', 'OnTheWay', ['To the customer', 'Delivered'], played(stages['onTheWay']!)),
  demoState('delivered', 'Delivered', ['Delivered in 3 min 30 s', 'Start again', 'API docs', 'GitHub repo'], played(stages['delivered']!)),
  demoState('no-rider', 'NoRider', ['The offer ran out at 8:39 pm', 'It went on to the next nearest rider'], played(stages['offered']!), { session: { lost: { how: 'missed', at: NOW - 40_000 } } }),
  demoState('next-offer', null, [/The offer ran out at 8:39 pm, so the next nearest rider is asked now/, 'Accept'], played(stages['offered']!, [demoOffer]), { session: { lost: { how: 'missed', at: NOW - 40_000 } } }),
  demoState('cancelled', null, ['Order 5F0C was cancelled', 'Start again'], played(stages['cancelled']!)),
  demoState('playing', null, ['Take over'], played(stages['toRestaurant']!), { session: { playing: true, ride: { rider: 2, goal: 'pickup', from: session.riders[2]!.at, since: NOW } } }),
  demoState('no-answer', 'Failed', ['No answer from the server', 'Try again'], played(stages['offered']!), {
    then: async (page, world) => {
      await ready(page)
      world.answers = { '/api': lost }
      await world.later(4000)
      await page.waitForTimeout(2500)
      await world.later(5000)
      await page.getByRole('alert').waitFor({ timeout: 15_000 })
    },
  }),
  demoState('asleep', null, ['The demo is taking a break', 'Go on'], played(stages['preparing']!), {
    then: async (page, world) => {
      await ready(page)
      await world.later(16 * 60_000)
    },
  }),
  demoState('starting', 'Starting', ['Creating accounts near Indiranagar', 'Starting'], { '/eval/actors': never }, { before: () => Promise.resolve() }),
  demoState('off', null, ['API docs'], { '/eval/actors': (r: Route) => r.fulfill(failure(404, 'NOT_FOUND')) }, { heading: 'The demo is switched off', before: () => Promise.resolve() }),
  demoState('not-started', null, [/rider locations are not available/, 'Try again'], { '/eval/actors': (r: Route) => r.fulfill(failure(503, 'LOCATION_STORE_UNAVAILABLE')) }, { heading: 'The demo didn’t start', before: () => Promise.resolve() }),
  demoState('over', null, ['Start again'], { '/api': (r: Route) => r.fulfill(failure(401, 'UNAUTHORIZED')) }, { heading: 'This demo is over' }),
]

export const pageStates: PageState[] = [...rider, ...restaurant, ...ops, ...demo]
