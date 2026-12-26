import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { type ApiError, call } from '../api/client'
import { type AllOrders, openOrders } from '../api/lists'
import type { Order } from '../api/types'
import { ago, clock } from '../lib/minutes'
import { codeOf, dishes, minutesSince } from '../lib/order'
import { useMedia } from '../lib/useMedia'
import { useNow } from '../lib/useNow'
import { usePoll } from '../lib/usePoll'
import { Button } from '../ui/Button'
import { Guard, type Me, useSignedOut } from '../ui/Guard'
import { useTitle } from '../ui/Page'
import { RedBanner } from '../ui/Red'
import { type ColumnName, columns, lineOf, longestWait, planOf } from './board'
import { nameOf } from './name'

const EVERY = 5000

export function BoardPage() {
  return (
    <Guard path="/restaurant" roles={['restaurant']} who="restaurants">
      {(me) => <Board key={me.id} me={me} />}
    </Guard>
  )
}

const EMPTY: Record<ColumnName, string> = {
  New: 'No new orders', Preparing: 'Nothing to cook', Ready: 'Nothing waits for a rider', 'Picked up': 'Nothing on the road',
}
const ON_A_WALL: ColumnName[] = ['New', 'Preparing', 'Ready', 'Picked up']
/** One below the other, so what somebody has to do comes first. */
const ON_A_PHONE: ColumnName[] = ['Preparing', 'Ready', 'New', 'Picked up']

function Board({ me: { id, token } }: { me: Me }) {
  const { data, error, at, again } = usePoll<AllOrders>(['board', id], (signal) => openOrders(token, signal), { every: EVERY })
  const orders = data?.orders
  const seen = orders?.[0]?.restaurant_name
  const name = usePoll<string | null>(['restaurant-name', id], (signal) => nameOf(id, token, signal), { every: 60_000, enabled: data !== undefined && !seen })
  const now = useNow()
  const wide = useMedia('(min-width: 480px)')
  const title = seen ?? name.data ?? 'Your restaurant'
  useTitle(`${orders ? `${orders.length} open · ` : ''}${title} · Tomato`)
  if (useSignedOut('/restaurant', error)) return null

  const cut = error !== null
  const lists = columns(orders ?? [])
  const longest = longestWait(orders ?? [], now)
  const plan = planOf(lists.Preparing)
  const HINT: Record<ColumnName, string> = {
    New: lists.New.some((o) => o.payment_status === 'PAID') ? 'Paid orders wait for your yes' : 'Moves on by itself once it is paid',
    Preparing: plan === null ? 'Longest first, against the time you planned' : `Longest first, against the ${plan} minutes you planned`,
    Ready: 'Longest wait first',
    'Picked up': 'Gone from here once delivered',
  }
  const updated = !data ? 'Loading your orders' : cut ? `Last update ${clock(at)}` : `Updated ${ago(new Date(at).toISOString(), now)}`

  return (
    <main aria-busy={!data && !cut} className="min-h-dvh pb-8">
      <header className="flex flex-wrap items-baseline justify-between gap-x-6 px-4 pt-3.5 pb-3 tab:px-6">
        <h1 className="text-24 font-extrabold [overflow-wrap:anywhere]">{title}</h1>
        <p className="text-16 font-medium">{cut && !data ? 'No answer from the server' : updated}</p>
      </header>
      {cut && (
        <RedBanner
          title={data ? `Not up to date since ${clock(at)}` : 'Your orders didn’t load'}
          text={`The server doesn’t answer. ${data ? 'New orders may be missing here. ' : ''}We try again every 5 seconds.`}
          button="Try now"
          onPress={() => void again()}
          className="px-4 py-3.5 tab:px-6"
        />
      )}
      {longest && !cut && <Longest key={longest.id} order={longest} now={now} token={token} />}
      <div className="grid gap-x-6 gap-y-7 px-4 pt-[18px] tab:grid-cols-2 tab:px-6 desk:grid-cols-[minmax(0,190fr)_minmax(0,262fr)_minmax(0,262fr)_minmax(0,190fr)]">
        {(wide ? ON_A_WALL : ON_A_PHONE).map((column) => (
          <section key={column} aria-label={column}>
            <h2 className="text-26 leading-8 font-bold">
              {column} {data && <span className="font-medium">{lists[column].length}</span>}
            </h2>
            <p className="mb-2.5 text-15 font-medium text-ink-soft tab:min-h-10">{HINT[column]}</p>
            <ul>
              {!data && !cut && [0, 1].map((i) => <Blocks key={i} />)}
              {data && lists[column].length === 0 && <li className="border-t-2 border-ink py-3 text-16 font-medium">{EMPTY[column]}</li>}
              {lists[column].map((order) => (
                <Card key={order.id} order={order} now={now} longest={longest} token={token} upToDate={!cut} />
              ))}
            </ul>
          </section>
        ))}
      </div>
      {data && !data.complete && <p className="px-4 pt-6 text-16 font-medium tab:px-6">Only the newest {data.orders.length} orders are here.</p>}
    </main>
  )
}

/** Sends a new status and reads the board again. The button stays off until then. */
function useMove(order: Order, token: string) {
  const client = useQueryClient()
  return useMutation<unknown, ApiError, Order['status']>({
    networkMode: 'always',
    mutationFn: async (status) => {
      try {
        await call('POST', `/api/orders/${order.id}/status`, { token, body: { status } })
      } catch (e) {
        if ((e as ApiError).status !== 409) throw e // 409: it is further already
      }
      await client.invalidateQueries({ queryKey: ['board'] })
    },
  })
}

function Longest({ order, now, token }: { order: Order; now: number; token: string }) {
  const [asking, setAsking] = useState(false)
  const move = useMove(order, token)
  const minutes = minutesSince(order.ready_at ?? order.placed_at, now)
  const code = codeOf(order.id)
  return (
    <section aria-label="Waiting longest for a rider" className="flex flex-wrap items-center gap-x-7 gap-y-3 bg-tomato px-4 py-3 text-white tab:px-6">
      <p className="flex items-baseline gap-2.5">
        <span className="text-128 font-bold tracking-[-0.04em]">{minutes}</span>
        <span className="text-34 font-bold">min</span>
      </p>
      <div className="min-w-0 flex-1 basis-64">
        <h2 className="text-34 leading-[1.18] font-bold text-balance">{asking ? `Cancel order ${code}?` : `Order ${code} waits for a rider`}</h2>
        <p className="text-18 font-medium text-pretty">
          {asking
            ? 'The customer sees it at once, and it can’t be undone.'
            : `Ready since ${clock(order.ready_at ?? order.placed_at)}. ${dishes(order)}. We keep asking riders.`}
        </p>
        {move.error && <p role="alert" className="text-18 font-bold">The server didn’t take it. Press again.</p>}
      </div>
      {asking ? (
        <div className="flex flex-wrap gap-2.5">
          <Button kind="white" disabled={move.isPending} onClick={() => move.mutate('CANCELLED')}>
            {move.isPending ? 'Cancelling' : 'Yes, cancel it'}
          </Button>
          <Button kind="white-line" autoFocus disabled={move.isPending} onClick={() => setAsking(false)}>
            Keep it
          </Button>
        </div>
      ) : (
        <Button kind="white-line" onClick={() => setAsking(true)}>
          Cancel order
        </Button>
      )}
    </section>
  )
}

function Card({ order, now, longest, token, upToDate }: { order: Order; now: number; longest: Order | null; token: string; upToDate: boolean }) {
  const move = useMove(order, token)
  const line = lineOf(order, now, longest, upToDate)
  const step = order.status === 'ACCEPTED'
    ? { to: 'READY' as const, name: 'Food is ready' }
    : order.status === 'PLACED' && order.payment_status !== 'PENDING' ? { to: 'ACCEPTED' as const, name: 'Accept' } : null
  return (
    <li className="border-t-2 border-ink pt-3 pb-3.5">
      <h3 className="text-26 leading-[30px] font-bold">{codeOf(order.id)}</h3>
      <ul className="mt-0.5 mb-1.5 text-16 leading-[21px] font-medium [overflow-wrap:anywhere]">
        {order.items.map((item, i) => (
          <li key={i}>{item.quantity} {item.name}</li>
        ))}
      </ul>
      <p className={`text-16 leading-[21px] ${line.bold ? 'font-bold' : 'font-medium'}`}>{line.text}</p>
      {line.bar && (
        <div aria-hidden="true" className="mt-1.5 flex h-3.5 border-2 border-ink bg-white">
          <div className="bg-ink" style={{ width: `${line.bar.done * 100}%` }} />
          {line.bar.over > 0 && <div className="flex-1 hatched" />}
        </div>
      )}
      {step && (
        <div className="mt-2.5">
          <Button aria-label={`${step.name}, order ${codeOf(order.id)}`} disabled={move.isPending || !upToDate} onClick={() => move.mutate(step.to)}>
            {move.isPending ? 'One moment' : step.name}
          </Button>
          {move.error && <p role="alert" className="mt-1.5 text-16 font-bold">The server didn’t take it. Press again.</p>}
        </div>
      )}
    </li>
  )
}

function Blocks() {
  return (
    <li className="border-t-2 border-ink py-3.5">
      <div className="h-[26px] w-[90px] bg-park" />
      <div className="mt-2.5 h-[18px] w-[170px] bg-park" />
      <div className="mt-2 h-[18px] w-[130px] bg-park" />
    </li>
  )
}
