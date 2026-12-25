import type { Page } from '@playwright/test'
import { ANSWER, date, early, evening, eventOf, type Fake, failure, NOW, order, RIDER, way } from './fake'

// Every state of the tracking page, with the canvas's data. board is the artboard that
// draws it; the states without one are only described in DESIGN.md.

export interface State extends Fake {
  name: string
  board?: string
  heading: string | RegExp
  /** Words that must be on the page too. */
  says: string[]
  /** What to do before looking. */
  then?: (page: Page) => Promise<void>
}

const late = { ...order, rider: RIDER }
const ask = (page: Page) => page.getByRole('button', { name: /^Why/ }).click()
const forever = () => new Promise<void>(() => undefined)
const HINDI = 'आपका ऑर्डर picked up and on the way है। देरी के लिए माफ़ कीजिए: the restaurant took longer than planned. यह आपके पास in about 10 minutes पहुँच जाएगा।'

export const states: State[] = [
  { name: 'late', board: 'Main', order: late, events: way(late), heading: '10 minutes', says: ['Running 7 min late, promised by 8:43 pm', 'On the way to you since 8:33 pm.', '₹480', '₹770'] },
  {
    name: 'on-time', board: 'OnTime', now: Date.parse(evening(20, 31)), heading: '10 minutes', says: ['At your door 8:41 pm', 'On time, promised by 8:43 pm'],
    ...(() => {
      const o = { ...late, ready_at: evening(20, 20), rider_assigned_at: evening(20, 21), picked_up_at: evening(20, 24), eta_at: evening(20, 41), rider: { ...RIDER, updated_at: evening(20, 30, 55.5) } }
      return { order: o, events: way(o) }
    })(),
  },
  {
    name: 'preparing', board: 'Preparing', now: Date.parse(evening(20, 6)), heading: '32 minutes', says: ['No rider yet', 'We look for one as soon as the food is ready.'],
    order: { ...order, ...early, status: 'ACCEPTED', ready_at: null, eta_seconds: 1920, eta_at: evening(20, 38) },
  },
  {
    name: 'no-rider', board: 'TrackNoRider', now: Date.parse(evening(20, 31)), heading: '26 minutes', says: ['Looking for a rider', 'Your food has been ready since 8:29 pm.'],
    order: { ...order, ...early, status: 'READY', eta_seconds: 1560, eta_at: evening(20, 57) },
  },
  {
    name: 'rider-coming', heading: '16 minutes', says: ['On the way to the restaurant since 8:30 pm.'],
    order: { ...late, status: 'READY', picked_up_at: null, eta_seconds: 960, eta_at: evening(20, 56) },
  },
  {
    name: 'near-restaurant', board: 'NearRestaurant', heading: '16 minutes', says: ['The rider is at the restaurant.'],
    order: { ...late, status: 'READY', picked_up_at: null, eta_seconds: 960, eta_at: evening(20, 56), rider: { ...RIDER, ...order.pickup } },
  },
  {
    name: 'near-door', board: 'NearDoor', heading: '1 minute', says: ['The rider is at your door.'],
    ...(() => {
      const o = { ...late, eta_seconds: 30, eta_at: evening(20, 41), rider: { ...RIDER, ...order.dropoff } }
      const before = { ...late, rider: { ...RIDER, updated_at: evening(20, 39, 25) } }
      return { order: o, events: [...way(before).map((e) => ({ ...e, eta_seconds: 30, eta_at: o.eta_at })), eventOf(o, 'location')] }
    })(),
  },
  {
    name: 'two-orders', board: 'TrackTwoOrders', heading: '12 minutes', says: ['Has one other order from the same restaurant and drops it before yours. The time above includes that stop.'],
    ...(() => {
      const o = { ...late, stops_before: 1, batched_with: order.customer_id, eta_seconds: 720, eta_at: evening(20, 52) }
      return { order: o, events: way(o) }
    })(),
  },
  {
    name: 'signal-lost', board: 'SignalLost', heading: '12 minutes', says: ['At your door about 8:54 pm', 'was here 2 min ago', 'We have lost contact with the rider’s phone.'],
    now: Date.parse(evening(20, 42)),
    ...(() => {
      const o = { ...late, eta_seconds: 720, eta_at: evening(20, 54), rider: { ...RIDER, stale: true } }
      return { order: o, events: way(o) }
    })(),
  },
  {
    name: 'connection-lost', board: 'ConnectionLost', order: late, events: way(late), heading: '10 minutes', says: ['No connection', 'Last update 8:40 pm', 'was here at 8:39'],
    then: (page) => page.context().setOffline(true),
  },
  { name: 'no-trail', board: 'NoTrail', order: late, heading: '10 minutes', says: ['seen 5 s ago'] },
  {
    name: 'trail-gap', heading: '10 minutes', says: ['seen 5 s ago'],
    order: late, events: way(late).filter((_, i) => i < 18 || i > 26),
  },
  {
    name: 'zoomed-out', board: 'Edge', heading: '10 minutes', says: ['seen 5 s ago'],
    order: { ...late, rider: { ...RIDER, lat: 12.9525, lng: 77.6637 } },
  },
  {
    name: 'arrow', heading: '55 minutes', says: ['seen 5 s ago'],
    order: { ...late, eta_seconds: 3300, eta_at: evening(21, 35), rider: { ...RIDER, lat: 12.8, lng: 77.9 } },
  },
  {
    name: 'no-tiles', board: 'NoTiles', order: late, events: way(late), tiles: 'none', heading: '10 minutes',
    says: ['The map can’t load right now. Everything else is up to date.', 'to go, in a straight line', 'from the restaurant'],
    then: (page) => page.getByText('The map can’t load').waitFor({ timeout: 12_000 }),
  },
  {
    name: 'payment', board: 'Payment', now: Date.parse(evening(20, 4)), heading: 'Waiting for your payment', says: ['Pay ₹770'],
    order: { ...order, ...early, status: 'PLACED', payment_status: 'PENDING', prep_minutes: null, accepted_at: null, ready_at: null, promised_at: null, eta_at: null, eta_seconds: null },
  },
  {
    name: 'waiting-for-restaurant', now: Date.parse(evening(20, 4)), heading: 'Waiting for the restaurant', says: ['You have paid ₹770.'],
    order: { ...order, ...early, status: 'PLACED', prep_minutes: null, accepted_at: null, ready_at: null, promised_at: null, eta_at: null, eta_seconds: null },
  },
  {
    name: 'cancelled', board: 'Cancelled', now: Date.parse(evening(20, 13)), heading: 'Cancelled', says: ['At 8:12 pm', 'You had already paid ₹770 for it.', 'never'],
    order: { ...order, ...early, status: 'CANCELLED', ready_at: null, cancelled_at: evening(20, 12), eta_at: null, eta_seconds: null },
  },
  {
    name: 'delivered', board: 'TrackDelivered', now: Date.parse(evening(20, 50)), heading: 'Delivered', says: ['8:49 pm, at your door', '6 min after the promised 8:43 pm', 'Why was it late?'],
    order: { ...order, status: 'DELIVERED', delivered_at: evening(20, 49), eta_at: null, eta_seconds: null, stops_before: null, rider: { ...RIDER, lat: null, lng: null, updated_at: null } },
  },
  {
    name: 'delivered-on-time', now: Date.parse(evening(20, 42)), heading: 'Delivered', says: ['On time, promised by 8:43 pm'],
    order: { ...order, status: 'DELIVERED', delivered_at: evening(20, 41), eta_at: null, eta_seconds: null, stops_before: null, rider: { ...RIDER, lat: null, lng: null, updated_at: null } },
  },
  { name: 'not-found', board: 'NotFound', order, heading: 'We can’t find this order', says: ['Sign in with another account'], read: (r) => r.fulfill(failure(404, 'NOT_FOUND')) },
  {
    name: 'failed', board: 'TrackFailed', order, heading: 'This page didn’t load', says: ['Try again', '7b0c7a54-4c5c-4a0e-9a55-0d6f3c1c2f11'],
    read: (r) => r.fulfill(failure(500, 'INTERNAL')),
    then: (page) => page.getByRole('heading', { name: 'This page didn’t load' }).waitFor(),
  },
  { name: 'loading', board: 'TrackLoading', order, heading: 'Loading your order', says: [], read: forever },
  {
    name: 'why', board: 'Why', order: late, events: way(late), heading: '10 minutes', then: ask,
    says: ['Asked at 8:40 pm', 'the restaurant took longer than planned', 'Kitchen, 15 min planned', '9 min longer than planned', 'Hide the reason'],
  },
  {
    name: 'why-hindi', board: 'WhyHindi', order: late, events: way(late), heading: '10 minutes', then: ask, says: ['Asked at 8:40 pm', 'देरी'],
    support: (r) => r.fulfill({ json: { ...ANSWER, answer: HINDI }, headers: date }),
  },
  { name: 'why-loading', order: late, events: way(late), heading: '10 minutes', then: ask, says: ['Looking it up'], support: forever },
  {
    name: 'why-failed', order: late, events: way(late), heading: '10 minutes', then: ask, says: ['We can’t look it up right now.', 'Try again'],
    support: (r) => r.fulfill(failure(500, 'INTERNAL')),
  },
  {
    name: 'why-limit', order: late, events: way(late), heading: '10 minutes', then: ask, says: ['That was a lot of questions', 'You can ask again at 8:41 pm.'],
    support: (r) => r.fulfill(failure(429, 'RATE_LIMITED', { 'Retry-After': '30' })),
  },
]

export { NOW }
