import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { distance } from '../lib/geo'
import { type Demo, place, PLAN, resume, start, step } from './script'

// The whole script against a made-up server, with a clock that jumps a second at a time.

const demo = (): Demo => ({
  order: 'o1', customer: 'c', restaurant: 'r', pickup: { lat: 12.97, lng: 77.64 }, dropoff: { lat: 12.985, lng: 77.658 },
  riders: [{ id: 'a', token: 'ta', at: { lat: 12.976, lng: 77.635 } }, { id: 'b', token: 'tb', at: { lat: 12.961, lng: 77.648 } }],
  stage: 'placed', since: 0, chosen: null, offer: null, pinged: -Infinity,
})

let calls: { path: string; token: string | null; body: unknown }[]
let answers: (path: string) => Response

beforeEach(() => {
  calls = []
  answers = () => Response.json({})
  vi.stubGlobal('fetch', (path: string, init: RequestInit) => {
    calls.push({ path, token: new Headers(init.headers).get('Authorization'), body: init.body ? JSON.parse(init.body as string) : null })
    return Promise.resolve(answers(path))
  })
})

async function play(d: Demo): Promise<number> {
  for (let now = 0; now < 300_000; now += 1000) if (await step(d, now)) return now
  throw new Error('it never ended')
}

it('takes one order from PLACED to DELIVERED in about two minutes', async () => {
  answers = (path) => Response.json(path === '/api/riders/b/offers' ? { offers: [{ offer_id: 'x', order_id: 'o1' }] } : { offers: [] })
  const d = demo()
  const length = await play(d)
  expect(length).toBeGreaterThan(90_000)
  expect(length).toBeLessThan(130_000)
  const acts = calls.filter((c) => !c.path.endsWith('/location') && !c.path.endsWith('/offers'))
  expect(acts).toEqual([
    { path: '/api/payments/mock/pay', token: 'Bearer c', body: { order_id: 'o1' } },
    { path: '/api/orders/o1/status', token: 'Bearer r', body: { status: 'ACCEPTED' } },
    { path: '/api/orders/o1/status', token: 'Bearer r', body: { status: 'READY' } },
    { path: '/api/riders/b/offers/x/accept', token: 'Bearer tb', body: null },
    { path: '/api/orders/o1/status', token: 'Bearer tb', body: { status: 'PICKED_UP' } },
    { path: '/api/orders/o1/status', token: 'Bearer tb', body: { status: 'DELIVERED' } },
  ])
  // The last ping is from the door, and only the chosen rider still sends any.
  const pings = calls.filter((c) => c.path.endsWith('/location'))
  expect(pings.at(-1)).toMatchObject({ path: '/api/riders/b/location', body: d.dropoff })
  expect(pings.slice(-10).every((p) => p.path === '/api/riders/b/location')).toBe(true)
})

it('looks for a new offer when the rider lost the one it had', async () => {
  let taken = false
  answers = (path) => {
    if (path.endsWith('/accept') && !taken) {
      taken = true
      return Response.json({ error: { code: 'OFFER_EXPIRED' } }, { status: 409 })
    }
    return Response.json({ offers: path === '/api/riders/a/offers' ? [{ offer_id: taken ? 'second' : 'first', order_id: 'o1' }] : [] })
  }
  const d: Demo = { ...demo(), stage: 'offered' }
  await step(d, 0)
  await expect(step(d, PLAN.answer)).rejects.toMatchObject({ status: 409 })
  expect(d.chosen).toBeNull()
  await step(d, PLAN.answer + 1000)
  await step(d, 2 * PLAN.answer + 1000)
  expect(d).toMatchObject({ chosen: 0, stage: 'toRestaurant' })
  expect(calls.at(-1)?.path).toBe('/api/riders/a/offers/second/accept')
})

it('says yes again when the answer to the first yes got lost', async () => {
  let lost = true
  answers = (path) => {
    if (path.endsWith('/accept') && lost) {
      lost = false
      throw new TypeError('network')
    }
    // The server took it, so the offer is no longer open.
    return Response.json({ offers: [] })
  }
  const d: Demo = { ...demo(), stage: 'offered', offer: { rider: 1, id: 'x', seen: 0 } }
  await expect(step(d, PLAN.answer)).rejects.toMatchObject({ status: 0 })
  await step(d, PLAN.answer + 1000)
  expect(d).toMatchObject({ chosen: 1, offer: null, stage: 'toRestaurant' })
})

it('goes on when somebody else already made the food ready', async () => {
  answers = (path) => (path.endsWith('/status') ? Response.json({ error: { code: 'INVALID_TRANSITION' } }, { status: 409 }) : Response.json({}))
  const d: Demo = { ...demo(), stage: 'cooking' }
  await step(d, PLAN.cook)
  expect(d.stage).toBe('offered')
})

it('moves the rider by the clock, so a tab that slept is not behind', () => {
  const d: Demo = { ...demo(), stage: 'toDoor', chosen: 1 }
  expect(distance(place(d, PLAN.toDoor / 2), { lat: 12.9775, lng: 77.649 })).toBeLessThan(5)
  expect(place(d, PLAN.toDoor * 3)).toEqual(d.dropoff)
})

const KEY = 'tomato.demo'
const saved = () => JSON.parse(sessionStorage.getItem(KEY) ?? 'null') as Demo | null

afterEach(() => {
  vi.clearAllTimers()
  vi.useRealTimers()
  sessionStorage.clear()
})

it('a second demo ends the first, also in the middle of a step', async () => {
  vi.useFakeTimers()
  let orders = 0
  const held: (() => void)[] = []
  const actor = (id: string) => ({ id, token: `t${id}` })
  vi.stubGlobal('fetch', (path: string) => {
    if (path === '/api/eval/actors') return Promise.resolve(Response.json({ riders: [actor('a')], restaurants: [actor('r')], customers: [actor('c')] }))
    if (path === '/api/orders') return Promise.resolve(Response.json({ id: `o${++orders}`, pickup: { lat: 12.97, lng: 77.64 }, dropoff: { lat: 12.985, lng: 77.658 } }))
    if (orders === 1) return new Promise<Response>((done) => held.push(() => done(Response.json({}))))
    return Promise.resolve(Response.json({ offers: [] }))
  })
  await start()
  await vi.advanceTimersByTimeAsync(0)
  expect(held).toHaveLength(1) // the first ping is on its way
  await start()
  const saves = vi.spyOn(Storage.prototype, 'setItem')
  held.forEach((answer) => answer())
  await vi.advanceTimersByTimeAsync(3000)
  expect(new Set(saves.mock.calls.map(([, demo]) => (JSON.parse(demo) as Demo).order))).toEqual(new Set(['o2']))
  saves.mockRestore()
})

it('does not give up because the device slept', async () => {
  vi.useFakeTimers()
  answers = () => Response.json({ offers: [] })
  const now = Date.now()
  sessionStorage.setItem(KEY, JSON.stringify({ ...demo(), stage: 'offered', since: now, pinged: now }))
  resume()
  await vi.advanceTimersByTimeAsync(2000)
  vi.setSystemTime(now + 600_000)
  await vi.advanceTimersByTimeAsync(2000)
  expect(saved()?.order).toBe('o1')
  // Awake and without progress, it still does.
  await vi.advanceTimersByTimeAsync(95_000)
  expect(saved()).toBeNull()
})
