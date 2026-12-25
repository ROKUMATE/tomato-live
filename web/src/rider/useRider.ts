import { useQueryClient } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { ApiError, call } from '../api/client'
import type { Offer, Order, OrderList } from '../api/types'
import { serverNow } from '../lib/clock'
import { type Polled, usePoll } from '../lib/usePoll'
import type { Me } from '../ui/Guard'
import { close, next, NOTHING, type OnScreen, read, timeIsUp } from './offer'
import { carried, inOrder } from './trip'

const EVERY = 1000
/** The orders only change when the rider does something, so not every time. */
const ORDERS = 3

export interface Rider {
  /** Undefined before the first answer. */
  orders: Order[] | undefined
  screen: OnScreen
  /** What the rider has just pressed, until the server has answered. */
  busy: 'accept' | 'decline' | 'step' | null
  /** What went wrong with it, in words. */
  problem: string | null
  polled: Polled<unknown>
  accept: () => void
  decline: () => void
  step: (order: Order, to: 'PICKED_UP' | 'DELIVERED') => void
  gotIt: () => void
}

const NO_ANSWER = 'The server didn’t answer. Press again.'

/** The offers and orders of one rider, and everything they can do with them. */
export function useRider({ id, token }: Me): Rider {
  const client = useQueryClient()
  const [screen, setScreen] = useState(NOTHING)
  const [orders, setOrders] = useState<Order[]>()
  const [busy, setBusy] = useState<Rider['busy']>(null)
  const [failed, setFailed] = useState<{ about: string; text: string } | null>(null)
  const round = useRef(0)
  const mine = useRef<string[]>([])
  const watched = useRef<string | null>(null)
  const key = ['rider', id]

  const readOrders = async (signal?: AbortSignal) => {
    const list = await call<OrderList>('GET', '/api/orders?status=READY,PICKED_UP&limit=100', { token, ...(signal ? { signal } : {}) })
    const open = inOrder(list.orders as Order[])
    mine.current = open.map((o) => o.id)
    setOrders(open)
  }

  const polled = usePoll(key, async (signal) => {
    const { offers } = await call<{ offers: Offer[] }>('GET', `/api/riders/${id}/offers`, { token, signal })
    // When the offer on the screen is gone, the reason may be that it is an order now.
    const gone = watched.current !== null && !offers.some((o) => o.offer_id === watched.current)
    if (gone || round.current++ % ORDERS === 0) await readOrders(signal)
    setScreen((s) => next(s, offers, mine.current, serverNow()))
    watched.current = offers[0]?.offer_id ?? null
    return null // nobody reads it; what came is in the state
  }, { every: EVERY, hidden: true })

  const act = (what: NonNullable<Rider['busy']>, about: string, action: () => Promise<void>) => {
    if (busy) return
    setBusy(what)
    setFailed(null)
    // A poll that has already left the server knows nothing of this.
    void client.cancelQueries({ queryKey: key }).then(action).catch((e: unknown) => {
      setFailed({ about, text: e instanceof ApiError && e.status !== 0 && e.status < 500 ? e.message : NO_ANSWER })
    }).finally(() => {
      setBusy(null)
      void client.invalidateQueries({ queryKey: key })
    })
  }

  const answer = (what: 'accept' | 'decline') => {
    const { offer } = screen
    if (!offer) return
    act(what, offer.offer_id, async () => {
      try {
        await call('POST', `/api/riders/${id}/offers/${offer.offer_id}/${what}`, { token })
      } catch (e) {
        if (!(e instanceof ApiError) || (e.status !== 409 && e.status !== 404)) throw e
        // Too late to decline is nothing to talk about.
        const reason = e.code === 'OFFER_EXPIRED' || timeIsUp(offer, serverNow()) ? 'missed' : 'takenBack'
        watched.current = null
        setScreen((s) => close(s, what === 'accept' ? reason : null))
        return
      }
      if (what === 'accept') await readOrders()
      watched.current = null
      setScreen((s) => close(s, null))
    })
  }

  // Only next to the button that failed: "Press again" must not stand under another one.
  const first = orders?.[0]
  const shown = screen.offer?.offer_id ?? (first && first.id + (carried(first) ? 'DELIVERED' : 'PICKED_UP'))
  const problem = failed && failed.about === shown ? failed.text : null

  return {
    orders, screen, busy, problem, polled,
    accept: () => answer('accept'),
    decline: () => answer('decline'),
    step: (order, to) => act('step', order.id + to, async () => {
      try {
        await call('POST', `/api/orders/${order.id}/status`, { token, body: { status: to } })
      } catch (e) {
        if (!(e instanceof ApiError) || e.status !== 409) throw e // 409: it has moved on already
      }
      await readOrders()
    }),
    // Without an answer of the server, an offer that ran out is still on the screen.
    gotIt: () => setScreen((s) => (s.offer && timeIsUp(s.offer, serverNow()) ? close(s, null) : read(s))),
  }
}
