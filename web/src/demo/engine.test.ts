import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Order } from '../api/types'
import { distance } from '../lib/geo'
import { order as example } from '../tracking/fixtures'
import { Demo, IDLE, shorten } from './engine'
import { create, forget, placeOf, posted, read, RIDE, type Session } from './session'

// The engine against a small server in memory, with a clock that jumps.

const PICKUP = { lat: 12.97, lng: 77.64 }
const DOOR = { lat: 12.985, lng: 77.658 }
const START = Date.parse('2026-12-25T10:00:00Z')

const session = (more: Partial<Session> = {}): Session => ({
  order: 'o1', customer: 'c', restaurant: 'r', viewer: 'v', pickup: PICKUP, dropoff: DOOR,
  riders: [{ id: 'a', token: 'ta', at: { lat: 12.976, lng: 77.635 } }, { id: 'b', token: 'tb', at: { lat: 12.961, lng: 77.648 } }],
  ride: null, active: Date.now(), playing: false, lost: null, posted: {}, ...more,
})

interface Call { method: string; path: string; token: string | null; body: unknown }

/** Offers go to rider b, and to a when b's ran out. */
class Server {
  calls: Call[] = []
  order: Order = { ...example, id: 'o1', status: 'PLACED', payment_status: 'PENDING', rider_id: null, rider_name: null, pickup: PICKUP, dropoff: DOOR, placed_at: new Date().toISOString() }
  offer: { offer_id: string; rider: string; expires_at: string } | null = null
  offers = 0
  down = false
  autoAccept = true
  /** The next yes is taken, but its answer gets lost. */
  loseYes = false
  fetch = (path: string, init: RequestInit): Promise<Response> => {
    const token = new Headers(init.headers).get('Authorization')?.slice(7) ?? null
    const body: unknown = init.body ? JSON.parse(init.body as string) : null
    if (this.down) return Promise.reject(new TypeError('network'))
    this.calls.push({ method: init.method ?? 'GET', path, token, body })
    return this.answer(path, init, body as Record<string, string> | null)
  }
  private answer(path: string, init: RequestInit, body: Record<string, string> | null): Promise<Response> {
    const ok = (value: unknown) => Promise.resolve(Response.json(value))
    const no = (code: string) => Promise.resolve(Response.json({ error: { code } }, { status: 409 }))
    const now = Date.now()
    if (this.offer && Date.parse(this.offer.expires_at) <= now) this.give(this.offer.rider === 'b' ? 'a' : 'b')
    if (path.endsWith('/track')) return new Promise((_, reject) => init.signal?.addEventListener('abort', () => reject(new Error('gone'))))
    if (path === '/api/payments/mock/pay') {
      this.order = { ...this.order, payment_status: 'PAID', ...(this.autoAccept ? { status: 'ACCEPTED' as const } : {}) }
      return ok({})
    }
    if (path === '/api/orders/o1/status' && body) {
      const to = body['status'] as Order['status']
      const from = { ACCEPTED: 'PLACED', READY: 'ACCEPTED', PICKED_UP: 'READY', DELIVERED: 'PICKED_UP' }[to as string]
      if (this.order.status !== from) return no('INVALID_TRANSITION')
      this.order = { ...this.order, status: to }
      if (to === 'READY') this.give('b')
      return ok(this.order)
    }
    const accept = /^\/api\/riders\/(.)\/offers\/(.+)\/accept$/.exec(path)
    if (accept) {
      if (this.offer?.offer_id !== accept[2]) return no('OFFER_EXPIRED')
      this.order = { ...this.order, rider_id: accept[1] ?? null, rider_name: 'Rider 2' }
      this.offer = null
      if (this.loseYes) {
        this.loseYes = false
        return Promise.reject(new TypeError('network'))
      }
      return ok({})
    }
    const list = /^\/api\/riders\/(.)\/offers$/.exec(path)
    if (list) return ok({ offers: this.offer?.rider === list[1] ? [{ ...this.offer, order_id: 'o1' }] : [] })
    if (path.startsWith('/api/ops/')) return ok({ riders: [], cells: [], counts: {}, complete: true })
    if (path.startsWith('/api/orders/')) return ok(this.order)
    if (path.startsWith('/api/orders')) return ok({ orders: [this.order], next_cursor: null, leftovers: 0 })
    return ok({})
  }
  private give(rider: string): void {
    this.offer = { offer_id: `offer${++this.offers}`, rider, expires_at: new Date(Date.now() + 30_000).toISOString() }
  }
  /** What the apps did, without the positions and the reading. */
  get acts(): string[] {
    return this.calls.filter((c) => c.method === 'POST' && !c.path.endsWith('/location'))
      .map((c) => [c.token, c.path.replace('/api/orders/o1', '/x'), (c.body as { status?: string } | null)?.status].filter(Boolean).join(' '))
  }
}

let server: Server
let demo: Demo

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(START)
  server = new Server()
  vi.stubGlobal('fetch', server.fetch)
})
afterEach(() => {
  demo.stop()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  sessionStorage.clear()
})

const run = async (s: Session): Promise<Demo> => {
  demo = new Demo(s)
  demo.run()
  await vi.advanceTimersByTimeAsync(10)
  return demo
}
const wait = (ms: number) => vi.advanceTimersByTimeAsync(ms)
const press = async () => {
  demo.press()
  await wait(1500)
}

describe('by clicking', () => {
  it('goes through all stages, and nothing happens without a press', async () => {
    await run(session())
    expect(demo.turn).toEqual({ role: 'customer', action: 'pay' })
    await wait(60_000)
    expect(server.acts).toEqual([])
    await press()
    expect(demo.turn).toEqual({ role: 'restaurant', action: 'ready' })
    await press()
    expect(demo.turn).toEqual({ role: 'rider', action: 'accept' })
    await press()
    expect(demo.turn).toEqual({ role: 'rider', action: 'pickUp' })
    await press()
    expect(demo.turn).toEqual({ role: 'rider', action: 'deliver' })
    await press()
    expect(demo.turn).toBeNull()
    expect(server.acts).toEqual(['c /api/payments/mock/pay', 'r /x/status READY', 'tb /api/riders/b/offers/offer1/accept', 'tb /x/status PICKED_UP', 'tb /x/status DELIVERED'])
  })
  it('sends every rider’s position every 5 s, and rides on from where the rider is', async () => {
    server.order = { ...server.order, status: 'READY', payment_status: 'PAID', rider_id: 'b' }
    await run(session())
    await wait(RIDE.pickup / 2)
    await press() // before the rider is there
    const { ride } = demo.session
    expect(ride?.goal).toBe('dropoff')
    expect(distance(ride?.from ?? PICKUP, PICKUP)).toBeGreaterThan(300)
    expect(distance(ride?.from ?? PICKUP, PICKUP)).toBeLessThan(900)
    server.calls = []
    await wait(60_000)
    const pings = server.calls.filter((c) => c.path === '/api/riders/b/location')
    expect(pings.length).toBeGreaterThanOrEqual(11)
    expect(pings.at(-1)?.body).toEqual(DOOR)
    expect(server.calls.filter((c) => c.path === '/api/riders/a/location').length).toBeGreaterThanOrEqual(11)
  })
  it('accepts for the restaurant when the server doesn’t', async () => {
    server.autoAccept = false
    await run(session())
    await press()
    expect(demo.turn).toBeNull()
    await wait(8000)
    expect(server.acts.at(-1)).toBe('r /x/status ACCEPTED')
    expect(demo.turn?.action).toBe('ready')
  })
})

describe('the last line of a column', () => {
  const line = (role: 'customer' | 'restaurant' | 'rider' | 'ops') => demo.get().calls[role]
  /** A stream that says something every second. */
  const talk = () => {
    const answer = server.fetch
    vi.stubGlobal('fetch', (path: string, init: RequestInit) => {
      if (!path.endsWith('/track')) return answer(path, init)
      let timer: ReturnType<typeof setInterval>
      return Promise.resolve(new Response(new ReadableStream({
        start: (to) => { timer = setInterval(() => to.enqueue(new TextEncoder().encode(`event: eta\ndata: ${JSON.stringify({ type: 'eta', order_id: 'o1', status: server.order.status, eta: null })}\n\n`)), 1000) },
        cancel: () => clearInterval(timer),
      })))
    })
  }
  it('is asking or the stream only while nothing was changed', async () => {
    talk()
    await run(session())
    await wait(3000)
    expect(line('customer')).toBe('GET …/track · eta')
    expect(line('restaurant')).toBe('GET /api/orders · 200')
    expect(line('rider')).toBe('POST /api/riders/b/location · 200')
    expect(line('ops')).toMatch(/^GET \/api\/.+ · 200$/)
  })
  it('stays on the call that changed something, until the next one', async () => {
    talk()
    await run(session({ posted: { customer: 'POST /api/orders · 201' } }))
    await wait(8000)
    expect(line('customer')).toBe('POST /api/orders · 201')
    await press()
    await press()
    await wait(12_000) // positions, asking and the stream go on
    expect(line('customer')).toBe('POST /api/payments/mock/pay · 200')
    expect(line('restaurant')).toBe('POST /api/orders/o1/status READY · 200')
    expect(line('rider')).toMatch(/^GET .+\/offers · 200$/) // nothing but positions yet
    await press()
    await wait(12_000)
    expect(line('rider')).toBe('POST /api/riders/b/offers/offer1/accept · 200')
    await press()
    await wait(12_000)
    expect(line('rider')).toBe('POST /api/orders/o1/status PICKED_UP · 200')
    expect(line('restaurant')).toBe('POST /api/orders/o1/status READY · 200')
    expect(line('ops')).toMatch(/^GET /)
  })
  it('says a refusal and a lost answer as they were', async () => {
    server.order = { ...server.order, status: 'READY', payment_status: 'PAID' }
    server.offer = { offer_id: 'old', rider: 'b', expires_at: new Date(START + 20_000).toISOString() }
    await run(session())
    await wait(1200)
    server.offer = null
    await press()
    expect(line('rider')).toBe('POST /api/riders/b/offers/old/accept · 409')
    server.offer = { offer_id: 'new', rider: 'b', expires_at: new Date(START + 40_000).toISOString() }
    server.loseYes = true
    await wait(1200)
    await press()
    expect(line('rider')).toBe('POST /api/riders/b/offers/new/accept · no answer')
  })
  it('is still there after a reload', async () => {
    await run(session())
    await press()
    demo.stop()
    await run(read() ?? session())
    await wait(6000)
    expect(line('customer')).toBe('POST /api/payments/mock/pay · 200')
  })
})

describe('an offer that nobody took', () => {
  it('is replaced by the next one, and the page knows what happened', async () => {
    server.order = { ...server.order, status: 'ACCEPTED', payment_status: 'PAID' }
    await run(session())
    await press()
    const first = demo.get().offer
    expect(first).toMatchObject({ rider: 1, offer: { offer_id: 'offer1' } })
    await wait(31_000)
    expect(demo.get()).toMatchObject({ lost: { how: 'missed', at: Date.parse(first?.offer.expires_at ?? '') }, offer: { rider: 0, offer: { offer_id: 'offer2' } } })
    await press()
    expect(server.acts.at(-1)).toBe('ta /api/riders/a/offers/offer2/accept')
    expect(demo.get()).toMatchObject({ lost: null, chosen: 0 })
  })
  it('is no reason to stop when the press comes too late', async () => {
    server.order = { ...server.order, status: 'READY', payment_status: 'PAID' }
    server.offer = { offer_id: 'old', rider: 'b', expires_at: new Date(START + 20_000).toISOString() }
    await run(session())
    await wait(1200)
    server.offer = null
    await press()
    expect(demo.get()).toMatchObject({ lost: { how: 'takenBack' }, offer: null, cut: false })
  })
  it('was taken when only the answer to the yes got lost', async () => {
    server.order = { ...server.order, status: 'READY', payment_status: 'PAID' }
    server.offer = { offer_id: 'x', rider: 'b', expires_at: new Date(START + 20_000).toISOString() }
    server.loseYes = true
    await run(session())
    await wait(1200)
    await press()
    expect(demo.get()).toMatchObject({ chosen: 1, lost: null, cut: false })
  })
})

describe('“Play it for me”', () => {
  it('delivers in about two minutes', async () => {
    await run(session())
    demo.play(true)
    let took = 0
    while (server.order.status !== 'DELIVERED' && took < 300_000) {
      await wait(1000)
      took += 1000
    }
    expect(took).toBeGreaterThan(90_000)
    expect(took).toBeLessThan(130_000)
    expect(server.acts).toHaveLength(5)
  })
  it('gives way to one press of the visitor', async () => {
    await run(session())
    demo.play(true)
    await wait(6000)
    expect(server.acts).toHaveLength(1)
    await press()
    expect(server.acts).toHaveLength(2)
    expect(demo.get().playing).toBe(false)
    await wait(20_000)
    expect(server.acts).toHaveLength(2)
  })
  it('goes on after a reload', async () => {
    await run(session())
    demo.play(true)
    await wait(6000)
    demo.stop()
    const saved = read()
    expect(saved).toMatchObject({ order: 'o1', playing: true })
    await run(saved ?? session())
    await wait(12_000)
    expect(server.acts).toEqual(['c /api/payments/mock/pay', 'r /x/status READY'])
  })
})

it('goes on in the middle of a ride after a reload', async () => {
  server.order = { ...server.order, status: 'READY', payment_status: 'PAID', rider_id: 'b' }
  await run(session())
  await wait(10_000)
  demo.stop()
  const saved = read()
  const before = saved && placeOf(saved, 1, Date.now())
  await run(saved ?? session())
  expect(demo.session.ride?.since).toBe(saved?.ride?.since)
  expect(distance(placeOf(demo.session, 1, Date.now()), before ?? DOOR)).toBeLessThan(5)
})

it('says so when the server is gone, and goes on when it is back', async () => {
  await run(session())
  server.down = true
  await wait(9000)
  expect(demo.get()).toMatchObject({ cut: true })
  expect(demo.get().calls.restaurant).toBe('GET /api/orders · no answer')
  server.down = false
  await wait(5000)
  expect(demo.get()).toMatchObject({ cut: false })
  expect(demo.turn?.action).toBe('pay')
})

it('says so when it is opened after a break and the server is gone', async () => {
  server.down = true
  await run(session({ active: START - IDLE - 1000 }))
  expect(demo.get()).toMatchObject({ order: null, asleep: true, cut: true })
  server.down = false
  demo.wake()
  await wait(1500)
  expect(demo.get()).toMatchObject({ asleep: false, cut: false })
  expect(demo.turn?.action).toBe('pay')
})

it('shows a rider whom the stream names before the order is read', async () => {
  const taken: Order = { ...server.order, status: 'READY', payment_status: 'PAID', rider_id: 'b', rider: { id: 'b', lat: 12.965, lng: 77.645, updated_at: new Date(START).toISOString(), stale: false } }
  server.order = taken
  const answer = server.fetch
  vi.stubGlobal('fetch', async (path: string, init: RequestInit) => {
    if (path.endsWith('/track')) return new Response(`event: snapshot\ndata: ${JSON.stringify({ ...taken, type: 'snapshot', order_id: 'o1' })}\n\n`)
    if (path.startsWith('/api/orders')) await new Promise((done) => setTimeout(done, 500))
    return answer(path, init)
  })
  await run(session())
  await wait(900)
  expect(demo.get().trail).toMatchObject([{ lat: 12.965 }])
})

it('rests when nobody is there, and wakes up', async () => {
  await run(session())
  await wait(IDLE + 5000)
  expect(demo.get().asleep).toBe(true)
  server.calls = []
  await wait(60_000)
  expect(server.calls).toEqual([])
  demo.wake()
  await wait(1000)
  expect(demo.get().asleep).toBe(false)
  expect(server.calls.some((c) => c.path.endsWith('/location'))).toBe(true)
})

it('stays forgotten when an answer comes after the end', async () => {
  await run(session())
  demo.press()
  demo.stop()
  forget()
  await wait(5000)
  expect(read()).toBeNull()
})

it('creates its own accounts, and a viewer for ops', async () => {
  const actor = (id: string) => ({ id, token: `t${id}` })
  const paths: string[] = []
  vi.stubGlobal('fetch', (path: string) => {
    paths.push(path)
    if (path === '/api/eval/actors') return Promise.resolve(Response.json({ riders: ['a', 'b', 'c'].map(actor), restaurants: [actor('r')], customers: [actor('c')] }))
    return Promise.resolve(Response.json(path === '/api/eval/viewer' ? { token: 'v' } : { id: 'o9', pickup: PICKUP, dropoff: DOOR }))
  })
  expect(await create()).toMatchObject({ order: 'o9', viewer: 'v', riders: [{ token: 'ta' }, {}, {}] })
  expect(paths.sort()).toEqual(['/api/eval/actors', '/api/eval/viewer', '/api/orders'])
  expect(read()?.posted).toEqual({ customer: 'POST /api/orders · 200' })
  expect(read()?.order).toBe('o9')
})

it('names a call by what it does', () => {
  const id = '3f1c9a52-6a0e-4a4e-9d55-0f0c5b3f7a10'
  expect(posted(`/api/orders/${id}/status`, '200', { status: 'READY' })).toBe(`POST /api/orders/${id}/status READY · 200`)
  expect(posted('/api/payments/mock/pay', '409', { order_id: id })).toBe('POST /api/payments/mock/pay · 409')
  expect(shorten(`/api/riders/${id}/location`)).toBe('…/location')
  expect(shorten('/api/ops/delays?recent=true')).toBe('/api/ops/delays')
  expect(shorten(`/api/orders/${id}`)).toBe('/api/orders/{id}')
})
