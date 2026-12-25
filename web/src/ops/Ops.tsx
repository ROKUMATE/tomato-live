import { type ReactNode, useMemo } from 'react'
import { type AllOrders, openOrders } from '../api/lists'
import { call } from '../api/client'
import { ago, clock } from '../lib/minutes'
import { codeOf } from '../lib/order'
import { useDesk } from '../lib/useMedia'
import { useNow } from '../lib/useNow'
import { usePoll } from '../lib/usePoll'
import { CityView } from '../map/CityView'
import { Guard, type Me, useSignedOut } from '../ui/Guard'
import { useTitle } from '../ui/Page'
import { RedBanner } from '../ui/Red'
import {
  type Cell, cityOf, type Counts, countsOf, type Delays, lateOf, leftoverLine, type OpsRiders, reasonsOf, type Surge, type WaitingOrder, waitingOf,
} from './view'

const NO_RIDERS: OpsRiders['riders'] = []
const NO_CELLS: Cell[] = []
const NO_ORDERS: AllOrders['orders'] = []

export function OpsPage() {
  return (
    <Guard path="/ops" roles={['admin', 'viewer']} who="ops">
      {(me) => <Ops key={me.id} me={me} />}
    </Guard>
  )
}

/** The four answers that ops live on. */
export function useOps({ id, token }: Me) {
  const orders = usePoll<AllOrders>(['ops-orders', id], (signal) => openOrders(token, signal, { recent: true }), { every: 5000 })
  const riders = usePoll<OpsRiders>(['ops-riders', id], (signal) => call('GET', '/api/ops/riders', { token, signal }), { every: 5000 })
  const delays = usePoll<Delays>(['ops-delays', id], (signal) => call('GET', '/api/ops/delays?recent=true&limit=1', { token, signal }), { every: 10_000 })
  const surge = usePoll<Surge>(['ops-surge', id], (signal) => call('GET', '/api/ops/surge', { token, signal }), { every: 2000 })
  return { orders, riders, delays, surge }
}

function Ops({ me }: { me: Me }) {
  const { orders, riders, delays, surge } = useOps(me)
  const now = useNow()
  const desk = useDesk()
  const minute = Math.floor(now / 5000) * 5000 // the map needs no new squares every second
  // A position that nobody can read any more is no position.
  const known = riders.error ? null : (riders.data ?? null)
  const list = orders.data?.orders ?? NO_ORDERS
  const cells = surge.data?.cells ?? NO_CELLS
  const waiting = useMemo(() => waitingOf(list, cells, minute), [list, cells, minute])
  const city = useMemo(() => cityOf(list, waiting, known?.riders ?? NO_RIDERS, cells), [list, waiting, known, cells])
  const counts = countsOf(orders.data, waiting, known, delays.data)
  useTitle(`${waiting.length > 0 ? `${waiting.length} waiting · ` : ''}Tomato ops`)
  if (useSignedOut('/ops', orders.error, riders.error)) return null

  const loading = !orders.data && !orders.error
  const cut = orders.error !== null
  const tryNow = () => void Promise.all([orders.again(), riders.again(), delays.again(), surge.again()])
  const left = orders.data ? leftoverLine(orders.data.leftovers) : null

  const banner = cut ? (
    <RedBanner
      title={orders.data ? `Not up to date since ${clock(orders.at)}` : 'The city didn’t load'}
      text="The server doesn’t answer. We try again every 5 seconds."
      button="Try now"
      onPress={tryNow}
      titleClass="text-26 leading-8"
      className="px-5 py-3.5"
    />
  ) : riders.error ? (
    <RedBanner
      title="Rider positions are not available"
      text={`The location store doesn’t answer. Orders and delays ${desk ? 'on the right' : 'below'} are up to date.`}
      button="Try now"
      onPress={tryNow}
      titleClass="text-26 leading-8"
      className="px-5 py-3.5"
    />
  ) : null

  const map = (
    <CityView
      full
      city={city}
      words={known ? `City map with ${known.riders.length} riders and the open orders.` : 'City map with the open orders.'}
      className="h-[520px] border-ink not-desk:mt-7 not-desk:border-t-2 desk:sticky desk:top-0 desk:h-[calc(100dvh-64px)] desk:min-w-0 desk:flex-1 desk:border-r-2"
    >
      {desk && banner && <div className="over-map absolute inset-x-0 bottom-15">{banner}</div>}
    </CityView>
  )
  return (
    <main aria-busy={loading} className="min-h-dvh">
      <Header counts={counts} loading={loading} />
      {!desk && banner}
      <div className="desk:flex">
        {desk && map}
        <div className="flex flex-col gap-5 px-4 pt-3.5 pb-8 desk:w-[clamp(400px,38.8vw,558px)] desk:flex-none desk:pr-5 desk:pl-[22px]">
          <Waiting waiting={waiting} loading={!orders.data} left={left} />
          <Reasons delays={delays.data} loading={loading} />
          <Surging surge={surge.data} loading={loading} now={now} />
        </div>
        {!desk && map}
      </div>
    </main>
  )
}

function Header({ counts, loading }: { counts: Counts; loading: boolean }) {
  const shown: [number | string | null, string][] = [
    [counts.online, 'riders online'], [counts.free, 'free'], [counts.open, 'open orders'], [counts.waiting, counts.waiting === 1 ? 'waits for a rider' : 'wait for a rider'], [counts.late, 'late in 24 hours'],
  ]
  return (
    <header className="flex min-h-16 flex-wrap items-center gap-x-6 gap-y-1 border-b-2 border-ink py-2 pr-5 pl-4 desk:h-16 desk:flex-nowrap desk:justify-between desk:py-0">
      <h1 className="text-22 leading-7 font-extrabold not-desk:w-full">Tomato ops</h1>
      {loading ? (
        <p className="text-16 leading-5 font-medium">Loading the city</p>
      ) : (
        shown.map(([n, name]) => (
          <p key={name} className="flex items-baseline gap-[7px] whitespace-nowrap">
            <b className="text-30 leading-[34px] font-bold">{n ?? '?'}</b>
            <span className="text-16 leading-5 font-medium">{name}</span>
          </p>
        ))
      )}
    </header>
  )
}

function Part({ title, note, children }: { title: string; note: string; children: ReactNode }) {
  return (
    <section aria-label={title}>
      <div className="mb-1 flex items-baseline justify-between gap-4">
        <h2 className="text-21 leading-7 font-bold whitespace-nowrap">{title}</h2>
        <p className="text-right text-14 leading-5 font-medium text-ink-soft">{note}</p>
      </div>
      {children}
    </section>
  )
}

const Nothing = ({ children }: { children: ReactNode }) => <p className="border-t border-hairline py-2 text-16 font-medium">{children}</p>

const BLOCKS = ['w-[92%]', 'w-[78%]', 'w-[86%]', 'w-[70%]', 'w-[88%]', 'w-[64%]', 'w-[80%]']
const Blocks = ({ n }: { n: number }) => BLOCKS.slice(0, n).map((w) => <div key={w} className={`mt-2.5 h-[22px] bg-park ${w}`} />)

/** More than this would push the rest off the screen. */
const ROWS = 10

function Waiting({ waiting, loading, left }: { waiting: WaitingOrder[]; loading: boolean; left: string | null }) {
  return (
    <Part title="Waiting for a rider" note={waiting.length > 0 ? 'Longest first' : ''}>
      {loading ? <Blocks n={7} /> : waiting.length === 0 ? <Nothing>No order waits for a rider.</Nothing> : (
        <table className="w-full table-fixed border-collapse text-16 font-medium tabular-nums">
          <colgroup>
            <col className="w-[66px]" />
            <col />
            <col className="w-[82px]" />
            <col className="w-[74px]" />
          </colgroup>
          <thead className="sr-only">
            <tr><th>Order</th><th>Restaurant</th><th>Surge</th><th>Waiting</th></tr>
          </thead>
          <tbody>
            {waiting.slice(0, ROWS).map((o) => (
              <tr key={o.id} className="border-t border-hairline">
                <td className="py-1.5 font-bold">{codeOf(o.id)}</td>
                <td className="py-1.5 pr-2 [overflow-wrap:anywhere] desk:truncate">{o.restaurant}</td>
                <td className="py-1.5 whitespace-nowrap">{o.surge && 'in surge'}</td>
                <td className="py-1 text-right">
                  <span className={`inline-block px-2 py-px font-bold whitespace-nowrap ${o.minutes > 0 ? 'bg-tomato text-white' : 'bg-white'}`}>{o.minutes} min</span>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {waiting.length > ROWS && <p className="border-t border-hairline pt-1.5 text-16 font-medium">and {waiting.length - ROWS} more</p>}
      {left && <p className="pt-1.5 text-14 leading-5 font-medium text-ink-soft">{left}</p>}
    </Part>
  )
}

function Reasons({ delays, loading }: { delays: Delays | undefined; loading: boolean }) {
  const late = delays ? lateOf(delays) : 0
  return (
    <Part title="Late orders by reason" note={loading ? '' : `Last 24 hours${late > 0 ? `, ${late.toLocaleString('en-IN')} ${late === 1 ? 'order' : 'orders'}` : ''}`}>
      {loading || !delays ? <Blocks n={6} /> : late === 0 ? <Nothing>Nothing was late.</Nothing> : (
        <ul className="text-16 font-medium">
          {reasonsOf(delays.counts).map(({ name, count, part }) => (
            <li key={name} className="grid min-h-[29px] grid-cols-[170px_minmax(28px,auto)_minmax(0,1fr)] items-center">
              <span>{name}</span>
              <b className="pr-1.5">{count}</b>
              <span aria-hidden="true" className="h-3.5 bg-ink" style={{ width: `${part * 100}%` }} />
            </li>
          ))}
        </ul>
      )}
    </Part>
  )
}

const CELLS = 6

function Surging({ surge, loading, now }: { surge: Surge | undefined; loading: boolean; now: number }) {
  const cells = surge?.cells.filter((c) => c.surging) ?? []
  const measured = surge?.measured_at ? `measured ${ago(surge.measured_at, now)}` : 'not measured now'
  const note = loading || !surge ? '' : cells.length > 0 ? `${cells.length} of about 1 km each, ${measured}` : measured.charAt(0).toUpperCase() + measured.slice(1)
  return (
    <Part title="Surging cells" note={note}>
      {loading || !surge ? <Blocks n={4} /> : !surge.enabled ? <Nothing>Surge is switched off on this server.</Nothing> : cells.length === 0 ? <Nothing>Riders are not scarce anywhere.</Nothing> : (
        <table className="w-full border-collapse text-16 font-medium tabular-nums">
          <thead className="sr-only">
            <tr><th>Ratio</th><th>Waiting</th><th>Free slots</th><th>Place</th></tr>
          </thead>
          <tbody>
            {cells.slice(0, CELLS).map((c) => (
              <tr key={`${c.lat} ${c.lng}`} className="border-t border-hairline">
                <td className="py-[5px] font-bold">{c.ratio.toFixed(1)}</td>
                <td>{c.demand} waiting</td>
                <td>{c.supply} free {c.supply === 1 ? 'slot' : 'slots'}</td>
                <td className="text-right whitespace-nowrap">{c.lat.toFixed(3)}, {c.lng.toFixed(3)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {cells.length > CELLS && <p className="border-t border-hairline pt-1.5 text-16 font-medium">and {cells.length - CELLS} more</p>}
    </Part>
  )
}
