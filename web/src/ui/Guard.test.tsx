import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import { afterEach, expect, it, vi } from 'vitest'
import { signIn, signOut, token } from '../api/session'
import { usePoll } from '../lib/usePoll'
import { Guard, type Me, useSignedOut } from './Guard'
import { call } from '../api/client'

const make = (n: number) => `x${n}.${btoa(JSON.stringify({ sub: 'r1', role: 'restaurant' }))}.y`

function Board({ me }: { me: Me }) {
  const { data, error } = usePoll(['board', me.id], (signal) => call<{ ok: boolean }>('GET', '/api/orders', { token: me.token, signal }), { every: 1000 })
  if (useSignedOut('/restaurant', error)) return null
  return <p>{data ? 'orders' : 'loading'}</p>
}

afterEach(() => {
  signOut()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

it('lets somebody back in whose token ran out while the page was open', async () => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)
  vi.stubGlobal('scrollTo', () => undefined)
  vi.useFakeTimers()
  let taken = make(1)
  vi.stubGlobal('fetch', (_: string, init: RequestInit) => Promise.resolve(
    new Headers(init.headers).get('Authorization') === `Bearer ${taken}` ? Response.json({ ok: true }) : Response.json({ error: { code: 'UNAUTHORIZED' } }, { status: 401 }),
  ))
  const client = new QueryClient()
  const box = document.createElement('div')
  const show = async () => {
    const root = createRoot(box)
    act(() => {
      root.render(<QueryClientProvider client={client}><Guard path="/restaurant" roles={['restaurant']} who="restaurants">{(me) => <Board me={me} />}</Guard></QueryClientProvider>)
    })
    await act(() => vi.advanceTimersByTimeAsync(10))
    return root
  }
  signIn(taken)
  const first = await show()
  expect(box.textContent).toBe('orders')
  taken = make(2)
  await act(() => vi.advanceTimersByTimeAsync(1500))
  expect(token()).toBeNull()
  expect(location.pathname).toBe('/login')
  act(() => first.unmount())

  signIn(taken)
  await show()
  expect(token()).toBe(taken)
  expect(box.textContent).toBe('orders')
})
