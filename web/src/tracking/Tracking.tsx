import { useMutation } from '@tanstack/react-query'
import { type ReactNode, useEffect, useState } from 'react'
import { type ApiError, call } from '../api/client'
import { signOut, token as savedToken } from '../api/session'
import type { Order } from '../api/types'
import { ago, clock } from '../lib/minutes'
import { rupees } from '../lib/money'
import { go, loginPath } from '../lib/router'
import { useNow } from '../lib/useNow'
import type { Tiles } from '../map/ground'
import { OrderMap } from '../map/OrderMap'
import type { Seen } from '../map/trail'
import { Button } from '../ui/Button'
import { Column, Message, useTitle } from '../ui/Page'
import { Alert, Disc, Ring } from '../ui/shapes'
import { PlaceList } from './PlaceList'
import { Items, Steps } from './Steps'
import { Support, useSupport } from './Support'
import { useOrder } from './useOrder'
import { describe, seenLine, type View } from './view'

export function Tracking({ id }: { id: string }) {
  const token = savedToken()
  useEffect(() => {
    if (!token) go(loginPath(`/orders/${id}`), { replace: true })
  }, [token, id])
  return token && <Signed key={id} id={id} token={token} />
}

function Signed({ id, token }: { id: string; token: string }) {
  const followed = useOrder(id, token)
  const { order, error } = followed
  useTitle(order ? titleOf(order) : 'Your order · Tomato')

  const signedOut = error?.status === 401
  useEffect(() => {
    if (!signedOut) return
    signOut()
    go(loginPath(`/orders/${id}`), { replace: true })
  }, [signedOut, id])

  if (signedOut) return null
  if (error) return <Failed id={id} error={error} retry={followed.reload} />
  if (!order) return <Loading />
  return <Shown {...followed} order={order} token={token} />
}

function titleOf(order: Order): string {
  const { minutes, words } = describe(order)
  return `${minutes === null ? (words ?? 'Your order') : `${minutes} min`} · Tomato`
}

function Failed({ id, error, retry }: { id: string; error: ApiError; retry: () => void }) {
  if (error.status === 403 || error.status === 404 || error.status === 400) {
    return (
      <Column>
        <Message title="We can’t find this order" text="The link may be wrong, or the order belongs to another account.">
          <Button
            onClick={() => {
              signOut()
              go(loginPath(`/orders/${id}`))
            }}
          >
            Sign in with another account
          </Button>
        </Message>
      </Column>
    )
  }
  return (
    <Column>
      <Message
        title="This page didn’t load"
        text={error.status === 0 ? 'The server doesn’t answer. Your order is not affected.' : 'The fault is on our side. Your order is not affected.'}
      >
        <Button onClick={retry}>Try again</Button>
      </Message>
      {error.requestId && (
        <p className="mx-4 mt-[18px] text-15 leading-[21px] font-medium">
          If it keeps failing, quote this number:
          <br />
          <b className="[overflow-wrap:anywhere]">{error.requestId}</b>
        </p>
      )}
    </Column>
  )
}

function Loading() {
  return (
    <Column>
      <section aria-busy="true" aria-label="Status" className="px-4 pt-[22px]">
        <h1 className="text-25 font-bold">Loading your order</h1>
        <div className="mt-6 h-[150px] w-[230px] bg-park" />
        <div className="mt-5 h-6 w-[260px] bg-park" />
        <div className="mt-2.5 h-[18px] w-full max-w-80 bg-park" />
      </section>
      <div aria-hidden="true" className="relative mt-[26px] h-[360px] bg-park desk:fixed desk:inset-0 desk:-z-10 desk:mt-0 desk:h-auto">
        <div className="absolute inset-x-0 top-0 h-16 fade-top desk:hidden" />
        <div className="absolute inset-y-0 left-0 w-[640px] fade-left not-desk:hidden" />
      </div>
    </Column>
  )
}

interface ShownProps {
  order: Order
  token: string
  connected: boolean
  updated: number
  trail: Seen[]
  reconnect: () => void
}

function Shown({ order, token, connected, updated, trail, reconnect }: ShownProps) {
  const now = useNow()
  const [tiles, setTiles] = useState<Tiles | null>(null)
  const [open, setOpen] = useState(false)
  const support = useSupport(order, token)
  const view = describe(order, connected)
  const moving = order.status === 'READY' || order.status === 'PICKED_UP'
  const seen = moving ? seenLine(order, now, connected, ago) : null
  const list = view.map && (tiles === 'late' || tiles === 'none')

  const why = open ? 'Hide the reason' : view.why
  const toggle = () => {
    if (!open) support.mutate()
    setOpen(!open)
  }

  return (
    <Column>
      {!connected && <NoConnection updated={updated} retry={reconnect} />}
      <Arrival view={view} order={order} token={token}>
        {why && (
          <Button onClick={toggle} aria-expanded={open} disabled={!connected && !open}>
            {why}
          </Button>
        )}
      </Arrival>
      {open && <Support support={support} />}
      <Announcer text={view.announcement} minutes={view.minutes} />
      {view.map && (
        <OrderMap
          order={order}
          mark={moving && order.rider ? (view.rider?.mark ?? null) : null}
          seen={seen}
          trail={trail}
          visible={!list}
          onTiles={setTiles}
        />
      )}
      {list && <PlaceList order={order} rider={view.rider} seen={seen} />}
      {view.rider && !(list && view.rider.plain) && (
        <Part title={view.rider.title} mark={<Disc kind={view.rider.mark} size={28} />}>
          <p className="text-16 font-medium text-pretty">{view.rider.text}</p>
        </Part>
      )}
      {list ? (
        <section aria-label="Your order" className="px-4 pt-3.5">
          <Steps order={order} />
          <div className="mt-3">
            <Items order={order} />
          </div>
        </section>
      ) : (
        <Part title={order.restaurant_name} mark={<Ring size={28} />} far>
          <div className="mt-2 mb-3">
            <Steps order={order} />
          </div>
          <Items order={order} />
        </Part>
      )}
    </Column>
  )
}

function Arrival({ view, order, token, children }: { view: View; order: Order; token: string; children: ReactNode }) {
  if (view.minutes === null) {
    return (
      <Message title={view.words ?? ''} size={view.wordSize} lead={view.eta} text={view.detail}>
        {view.canPay ? <Pay order={order} token={token} /> : children}
      </Message>
    )
  }
  // Three digits are smaller, but nothing below them moves.
  const size = view.minutes > 99 ? 'text-170' : ''
  return (
    <section aria-label="Arrival" className="px-4 py-2">
      <h1
        aria-label={`${view.minutes} ${view.minutes === 1 ? 'minute' : 'minutes'}`}
        className="h-[0.7337em] text-248 font-bold whitespace-nowrap desk:text-300"
      >
        <span className={`-ml-1 tracking-[-0.04em] ${size}`}>{view.minutes}</span>
        <span className="ml-2.5 text-44">min</span>
      </h1>
      {view.eta && <p className="mt-2.5 text-25 font-bold">{view.eta}</p>}
      {view.detail && <p className="text-18 font-medium">{view.detail}</p>}
      {children && <div className="mt-3 flex gap-2.5">{children}</div>}
    </section>
  )
}

function Pay({ order, token }: { order: Order; token: string }) {
  const pay = useMutation<unknown, ApiError>({
    networkMode: 'always',
    mutationFn: () => call('POST', '/api/payments/mock/pay', { token, body: { order_id: order.id } }),
  })
  // The server has no mock payments. Whoever takes the money tells it by webhook.
  if (pay.error?.status === 404) return <p role="status" className="text-16 font-medium">This server takes no payments on this page.</p>
  const busy = pay.isPending || pay.isSuccess // until the event says that it arrived
  return (
    <>
      <Button size={56} disabled={busy} onClick={() => pay.mutate()}>
        {busy ? 'Paying' : `Pay ${rupees(order.total)}`}
      </Button>
      {pay.error && <p role="alert" className="text-16 font-medium">That didn’t work. Nothing was paid, try again.</p>}
    </>
  )
}

function NoConnection({ updated, retry }: { updated: number; retry: () => void }) {
  return (
    <section role="status" className="mt-3.5 flex items-center gap-3 bg-white px-4 py-3">
      <Alert />
      <div className="min-w-0 flex-1">
        <p className="text-17 leading-[22px] font-bold">No connection</p>
        <p className="text-15 font-medium">Last update {clock(updated)}</p>
      </div>
      <Button size={44} onClick={retry}>
        Try now
      </Button>
    </section>
  )
}

function Part({ title, mark, far = false, children }: { title: string; mark: ReactNode; far?: boolean; children: ReactNode }) {
  return (
    <section aria-label={title} className={`px-4 ${far ? 'pt-[18px]' : 'pt-4'}`}>
      <div className="flex gap-2.5">
        {mark}
        <h2 className="min-w-0 text-19 font-bold [overflow-wrap:anywhere]">{title}</h2>
      </div>
      {children}
    </section>
  )
}

/** Reads out a new status, and the time when it moved by 2 minutes or more. Not every
 *  ping: that would never stop. */
function Announcer({ text, minutes }: { text: string; minutes: number | null }) {
  const [said, setSaid] = useState({ text, minutes, line: '' })
  const jumped = minutes !== null && said.minutes !== null && Math.abs(minutes - said.minutes) >= 2
  if (text !== said.text) setSaid({ text, minutes, line: text })
  else if (jumped) setSaid({ text, minutes, line: `${minutes} minutes to your door` })
  return (
    <p aria-live="polite" className="sr-only">
      {said.line}
    </p>
  )
}
