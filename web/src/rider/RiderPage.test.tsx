import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { signIn, signOut, takeTokenFromAddress } from '../api/session'
import type { Offer, Order } from '../api/types'
import { order as made } from '../tracking/fixtures'
import { RiderPage } from './RiderPage'

// The page with its hooks, against a made-up server and a made-up GPS.

vi.mock('../map/StopsMap', () => ({ StopsMap: () => null }))

const START = Date.parse('2026-01-05T15:10:00Z')
const tokenOf = (sub: string) => `x.${btoa(JSON.stringify({ sub, role: 'rider' }))}.y`
const trip: Order = { ...made, id: 'o1', status: 'READY', rider_id: 'r1', picked_up_at: null }
const offerOf = (id: string): Offer => ({
  offer_id: id, order_id: `of-${id}`, restaurant_name: 'Dosa Corner', expires_at: new Date(Date.now() + 25_000).toISOString(), distance_m: 670,
  pickup: made.pickup, dropoff: made.dropoff, batched_with: null, surge: false, surge_ratio: null,
})

let server: { down: boolean; offers: Offer[]; orders: Order[]; accept: () => Promise<Response> }
let gps: { asked: number; ok: PositionCallback; fail: PositionErrorCallback }
let root: Root
const box = document.createElement('div')
const text = () => box.textContent
const wait = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms))
const press = async (name: string) => {
  const button = [...box.querySelectorAll('button')].find((b) => b.textContent === name)
  if (!button) throw new Error(`No button "${name}" in: ${text()}`)
  act(() => { button.click() })
  await wait(50)
}
const here = () => act(() => { gps.ok({ coords: { latitude: 12.957, longitude: 77.64 } } as GeolocationPosition) })
const noSignal = () => act(() => { gps.fail({ code: 2, PERMISSION_DENIED: 1 } as GeolocationPositionError) })

async function open(id = 'r1', how: 'signs in' | 'by a link' | 'reloads' = 'signs in'): Promise<void> {
  if (how === 'signs in') signIn(tokenOf(id))
  if (how === 'by a link') history.replaceState(null, '', `/rider#t=${tokenOf(id)}`)
  takeTokenFromAddress()
  root = createRoot(box)
  act(() => { root.render(<QueryClientProvider client={new QueryClient()}><RiderPage /></QueryClientProvider>) })
  await wait(100)
}

beforeEach(() => {
  vi.useFakeTimers({ now: START })
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)
  sessionStorage.clear()
  server = { down: false, offers: [], orders: [], accept: () => Promise.resolve(Response.json({})) }
  gps = { asked: 0, ok: () => undefined, fail: () => undefined }
  vi.stubGlobal('navigator', { onLine: true, geolocation: {
    watchPosition: (ok: PositionCallback, fail: PositionErrorCallback) => {
      gps = { asked: gps.asked + 1, ok, fail }
      return 1
    },
    clearWatch: () => undefined,
  } })
  vi.stubGlobal('fetch', (path: string) => {
    if (server.down) return Promise.reject(new TypeError('no network'))
    if (path.endsWith('/accept')) return server.accept()
    if (path.endsWith('/offers')) return Promise.resolve(Response.json({ offers: server.offers }))
    if (path.startsWith('/api/orders?')) return Promise.resolve(Response.json({ orders: server.orders, next_cursor: null }))
    if (path.startsWith('/api/orders/')) return Promise.resolve(Response.json(server.orders[0]))
    return Promise.resolve(Response.json({}))
  })
})

afterEach(() => {
  act(() => { root.unmount() })
  signOut()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

it('asks for a position only after a tap, and asks the next rider in this tab again', async () => {
  await open()
  expect(gps.asked).toBe(0)
  await press('Go online')
  expect(gps.asked).toBe(1)
  act(() => { root.unmount() })
  await open() // a reload
  expect(gps.asked).toBe(2)
  act(() => { root.unmount() })
  signOut()
  await open('r2')
  expect(text()).toContain('Share your position')
  expect(gps.asked).toBe(2)
})

it('warns who opened it with a link before asking for a position', async () => {
  const warning = 'Your position will go to the account of whoever made it.'
  await open()
  expect(text()).not.toContain(warning)
  await press('Go online')
  expect(gps.asked).toBe(1)
  act(() => { root.unmount() })
  await open('r1', 'by a link') // the same rider, who said yes before the link came
  expect(text()).toContain(warning)
  expect(gps.asked).toBe(1)
  act(() => { root.unmount() })
  await open('r1', 'reloads')
  expect(text()).toContain(warning)
  expect(gps.asked).toBe(1)
  await press('Go online')
  expect(gps.asked).toBe(2)
  act(() => { root.unmount() })
  await open('r1', 'reloads') // they have read it
  expect(gps.asked).toBe(3)
  act(() => { root.unmount() })
  await open('r2', 'by a link')
  expect(text()).toContain(warning)
  expect(gps.asked).toBe(3)
})

it('keeps the trip through a tunnel', async () => {
  server.orders = [trip]
  await open()
  await press('Go online')
  here()
  await wait(1000)
  expect(text()).toContain('Picked up')
  noSignal()
  noSignal()
  await wait(1000)
  expect(text()).toContain('Picked up')
  expect(text()).not.toContain('shares no position')
})

it('gives up when there never was a position', async () => {
  await open()
  await press('Go online')
  noSignal()
  await wait(100)
  expect(text()).toContain('shares no position')
})

it('says after a minute that no position came', async () => {
  await open()
  await press('Go online') // and the browser's question stays open
  await wait(50_000)
  expect(text()).toContain('One moment')
  await wait(12_000)
  expect(text()).toContain('You are offline')
})

it('shows what went wrong only next to the button that failed', async () => {
  server.offers = [offerOf('f1')]
  server.accept = () => Promise.resolve(Response.json({}, { status: 502 }))
  await open()
  await press('Go online')
  here()
  await wait(100)
  await press('Accept')
  expect(text()).toContain('Press again.')
  // The server took it all the same.
  server.offers = []
  server.orders = [{ ...trip, id: 'of-f1' }]
  await wait(4000)
  expect(text()).toContain('Picked up')
  expect(text()).not.toContain('Press again.')
})

it('closes an offer that ran out, also without the server', async () => {
  server.offers = [offerOf('f1')]
  server.orders = [trip]
  await open()
  await press('Go online')
  here()
  await wait(1000)
  expect(text()).toContain('Accept')
  server.down = true
  await wait(27_000)
  expect(text()).toContain('Too late for that one')
  await press('OK')
  expect(text()).not.toContain('Too late for that one')
  expect(text()).toContain('Picked up')
})
