import { type ReactNode, type RefObject, useMemo, useRef, useState } from 'react'
import { pageFor } from '../api/session'
import type { Order } from '../api/types'
import { distance, readable } from '../lib/geo'
import { codeOf } from '../lib/order'
import type { City } from '../map/city'
import { CityView } from '../map/CityView'
import { StopsMap } from '../map/StopsMap'
import { cityOf, waitingOf } from '../ops/view'
import { ANSWER_TIME, secondsLeft, timeIsUp } from '../rider/offer'
import { Items, Steps } from '../tracking/Steps'
import { Button } from '../ui/Button'
import { Door, RingMark } from '../ui/shapes'
import type { Demo, State } from './engine'
import type { Role, Turn } from './stage'
import { buttonOf, customerWords, opsWords, restaurantWords, riderWords, stateForOps, whatHappened, type Words } from './view'

interface Props {
  demo: Demo
  state: State
  order: Order
  now: number
  turn: Turn | null
  press: () => void
  /** The visitor has pressed the button before this one. */
  pressed: RefObject<boolean>
}

export function CustomerColumn(props: Props) {
  const { order, state, demo } = props
  const { id, restaurant_name: restaurant, pickup, dropoff, status } = order
  const rides = order.rider && status !== 'DELIVERED' && status !== 'CANCELLED'
  return (
    <>
      <Big words={customerWords(order)} />
      <StopsMap
        className="mt-3 h-[250px] flex-none"
        stops={[
          { id: 'pickup', at: pickup, shape: 'ring', plate: restaurant },
          { id: 'drop', at: dropoff, shape: status === 'DELIVERED' ? 'delivered' : 'door', plate: 'Your door' },
        ]}
        rider={rides && state.trail.length > 0 ? { plate: order.rider_name ?? 'Rider', mark: order.rider?.stale ? 'old' : 'live', trail: state.trail } : null}
        padding={{ top: 40, bottom: 62, left: 60, right: 60 }}
        margins={{ side: 4, top: 4, bottom: 24 }}
        words="The rider, the restaurant and your door."
      />
      <Foot {...props} role="customer" href={pageFor(`/orders/${id}`, demo.session.customer)} />
    </>
  )
}

export function RestaurantColumn(props: Props) {
  const { order, state, demo, now } = props
  const board = state.board ?? order
  return (
    <>
      <Big words={restaurantWords(state.board && order.status === board.status ? { ...order, ...board } : order, now)} />
      <h3 className="mt-3 mb-1 text-24 font-bold">Order {codeOf(order.id)}</h3>
      <Items order={order} />
      <div className="@container mt-3">
        <Steps order={order} />
      </div>
      <Foot {...props} role="restaurant" href={pageFor('/restaurant', demo.session.restaurant)} />
    </>
  )
}

export function RiderColumn(props: Props) {
  const { order, state, demo, now } = props
  const { session } = demo
  const open = state.offer && !timeIsUp(state.offer.offer, now) && !state.cut ? state.offer.offer : null
  const rider = session.riders[state.chosen ?? state.offer?.rider ?? 0]
  const carries = state.chosen !== null && order.status !== 'DELIVERED' && !state.cut
  return (
    <>
      {open ? (
        <>
          <section aria-label="New offer" className="relative -mx-4 mt-0.5 h-[188px] flex-none bg-tomato px-4 pt-3.5 text-white">
            <div role="timer" aria-label={`${secondsLeft(open, now)} seconds left`} className="flex items-end gap-1.5">
              <span className="-ml-0.5 text-160 font-bold tracking-[-0.04em] not-wide:desk:text-128">{secondsLeft(open, now)}</span>
              <span className="text-26 leading-8 font-bold">seconds</span>
            </div>
            <p className="mt-1.5 text-20 leading-[25px] font-bold">New offer</p>
            <div aria-hidden="true" className="absolute inset-x-0 bottom-0 h-3 bg-tomato-dark">
              <div className="h-full bg-white" style={{ width: `${(secondsLeft(open, now) / ANSWER_TIME) * 100}%` }} />
            </div>
          </section>
          <ol className="mt-3.5 flex flex-col gap-3">
            <Line mark={<RingMark size={36} />} title={`${readable(open.distance_m, 10)} to the restaurant`} text={open.restaurant_name} />
            <Line mark={<Door size={36} />} title={`${readable(distance(open.pickup, open.dropoff))} on to the customer`} text="In a straight line" />
          </ol>
          {state.lost && <p className="mt-4 text-16 font-medium">{whatHappened(state.lost)}, so the next nearest rider is asked now.</p>}
        </>
      ) : (
        <Big words={riderWords(order, state, session, now)} />
      )}
      {carries && (
        <ul className="mt-3.5 text-18 leading-[26px] font-medium">
          {order.items.map((item, i) => (
            <li key={i}>{item.quantity} {item.name}</li>
          ))}
        </ul>
      )}
      <Foot {...props} role="rider" href={rider ? pageFor('/rider', rider.token, true) : null} />
    </>
  )
}

const NOTHING_KNOWN = { waiting: [], riders: null, delays: null, surge: null }

export function OpsColumn(props: Props) {
  const { order, state, demo, now } = props
  const { pickup, dropoff } = demo.session
  const { waiting, riders, surge } = state.ops ?? NOTHING_KNOWN
  const minute = Math.floor(now / 5000) * 5000
  const city = useMemo<City>(() => {
    const cells = surge?.cells ?? []
    const orders = [order, ...waiting]
    return cityOf(orders, waitingOf(orders, cells, minute), riders?.riders ?? [], cells)
  }, [order, waiting, riders, surge, minute])
  // Where everything happens. The riders move, so it is where they were at first.
  const [frame] = useState(() => [pickup, dropoff, ...demo.session.riders.map((r) => r.at)])
  return (
    <>
      <Big words={opsWords(order, state)} />
      <CityView city={city} frame={frame} className="mt-3 h-[250px] flex-none" words="Riders near the restaurant." />
      <dl className="mt-2 text-16 font-medium">
        <Row name={`Order ${codeOf(order.id)}`} value={stateForOps(order)} />
        <Row name="Riders online" value={riders ? String(riders.riders.filter((r) => r.online).length) : '?'} />
      </dl>
      <Foot {...props} role="ops" href={pageFor('/ops', demo.session.viewer)} />
    </>
  )
}

function Row({ name, value }: { name: string; value: string }) {
  return (
    <div className="flex justify-between gap-3 border-t border-hairline py-[7px]">
      <dt className="whitespace-nowrap">{name}</dt>
      <dd className="text-right font-bold">{value}</dd>
    </div>
  )
}

function Big({ words: { number, unit, word, lead, second } }: { words: Words }) {
  return (
    <div className="pt-4">
      <p className="flex items-end desk:min-h-[118px] gap-1.5">
        {number === null ? (
          <span className="text-48 font-bold tracking-[-0.02em]">{word}</span>
        ) : (
          <>
            <span className="-ml-0.5 text-160 font-bold tracking-[-0.04em] not-wide:desk:text-128">{number}</span>
            {unit && <span className="text-30 leading-[26px] font-bold">{unit}</span>}
          </>
        )}
      </p>
      <p className="mt-1.5 min-h-[25px] text-20 leading-[25px] font-bold [overflow-wrap:anywhere]">{lead}</p>
      <p className="min-h-[21px] text-16 leading-[21px] font-medium">{second}</p>
    </div>
  )
}

function Line({ mark, title, text }: { mark: ReactNode; title: string; text: string }) {
  return (
    <li className="grid grid-cols-[36px_minmax(0,1fr)] items-center gap-x-2.5">
      {mark}
      <div>
        <p className="text-18 leading-6 font-bold">{title}</p>
        <p className="text-16 leading-5 font-medium [overflow-wrap:anywhere]">{text}</p>
      </div>
    </li>
  )
}

/** The button of whoever's turn it is, their real page, and the last call. */
function Foot({ role, turn, order, state, press, pressed, href }: Props & { role: Role; href: string | null }) {
  const own = turn?.role === role ? turn : null
  const button = useRef<HTMLButtonElement | null>(null)
  return (
    <div className="mt-auto pt-3">
      {own && (
        <div className="not-desk:sticky not-desk:bottom-0 not-desk:bg-land not-desk:py-2">
          <Button
            key={own.action}
            ref={(node) => {
              // Somebody who uses the keyboard goes on from here, and not from the top.
              if (node && node !== button.current && pressed.current && document.activeElement === document.body) node.focus({ preventScroll: true })
              button.current = node
            }}
            size={72}
            disabled={state.busy !== null}
            onClick={press}
          >
            {state.busy ? 'One moment' : buttonOf(own, order)}
          </Button>
        </div>
      )}
      <p>
        {href && (
          <a href={href} target="_blank" rel="noopener" className="inline-flex min-h-11 items-center text-16 font-bold underline decoration-2 underline-offset-[5px]">
            Open full screen
          </a>
        )}
      </p>
      {/* An address with two ids takes three lines. The button above must not move when it comes. */}
      <p className="min-h-15 text-15 leading-5 font-medium [overflow-wrap:anywhere] text-ink-soft">{state.calls[role]}</p>
    </div>
  )
}
