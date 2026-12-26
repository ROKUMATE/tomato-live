import { type ReactNode, useEffect, useState } from 'react'
import { call } from '../api/client'
import { isLinked, isPlayed } from '../api/session'
import type { Offer, Order } from '../api/types'
import { distance, readable } from '../lib/geo'
import { clock } from '../lib/minutes'
import { useNow } from '../lib/useNow'
import { usePoll } from '../lib/usePoll'
import { StopsMap } from '../map/StopsMap'
import type { Seen } from '../map/trail'
import { Button } from '../ui/Button'
import { Guard, type Me, useSignedOut } from '../ui/Guard'
import { useTitle } from '../ui/Page'
import { Door, Numbered, RingMark } from '../ui/shapes'
import { ANSWER_TIME, secondsLeft, timeIsUp } from './offer'
import { carried, tripOf, type TripView } from './trip'
import { type Position, usePosition } from './usePosition'
import { type Rider, useRider } from './useRider'

/** Silent for this long means offline, for the server too. */
const OFFLINE = 60_000

export function RiderPage() {
  return (
    <Guard path="/rider" roles={['rider']} who="riders">
      {(me) => <Signed key={me.id} me={me} />}
    </Guard>
  )
}

function Signed({ me }: { me: Me }) {
  const played = isPlayed()
  const position = usePosition(me, played)
  if (position.sharing === 'ask') return <Explain share={position.share} />
  if (position.sharing === 'denied') {
    return (
      <Words
        header="Not online"
        title="This phone shares no position"
        text="Allow location for this page in the browser’s settings. Without it nobody can offer you an order."
        action={<Button size={112} onClick={position.share}>Try again</Button>}
      />
    )
  }
  return <Working me={me} played={played} position={position} />
}

function Explain({ share }: { share: () => void }) {
  return (
    <Words
      header="Not online"
      title="Share your position"
      warning={isLinked() ? 'This page was opened with a link. Your position will go to the account of whoever made it. Go online only if you trust them.' : undefined}
      text="Orders go to the nearest rider, so Tomato has to know where you are: every 5 seconds, while this page is open. Customers see it only while you bring their order. Your browser asks you next."
      action={<Button size={120} onClick={share}>Go online</Button>}
    />
  )
}

function Working({ me, played, position }: { me: Me; played: boolean; position: Position }) {
  const rider = useRider(me)
  const now = useNow()
  const waited = useWaited(OFFLINE)
  const { screen, orders, polled } = rider
  const first = orders?.[0]
  // A list has no ETA.
  const live = usePoll(['rider-first', first?.id], (signal) => call<Order>('GET', `/api/orders/${first?.id ?? ''}`, { token: me.token, signal }), {
    every: 5000, enabled: first !== undefined && carried(first),
  })
  if (useSignedOut('/rider', polled.error)) return null

  const silent = position.sent === null ? waited : now - position.sent > OFFLINE
  const cut = polled.error !== null
  const header = cut
    ? polled.at > 0 ? `No connection. Last answer at ${clock(polled.at)}` : 'No connection'
    : position.storeDown
      ? 'Positions don’t arrive. The fault is on our side'
      : silent
        ? 'No position for 60 seconds'
        : position.sent === null ? 'Connecting' : `Online, position sent ${Math.max(0, Math.round((now - position.sent) / 1000))} s ago`

  // Between two answers of the server, its clock decides.
  const { offer } = screen
  const late = offer !== null && timeIsUp(offer, now) && rider.busy !== 'accept'
  if (offer && !late) return <OfferScreen offer={offer} rider={rider} now={now} trail={position.trail} />
  if (late || screen.ended === 'missed') {
    return (
      <Words
        header={header}
        title="Too late for that one"
        text="The 30 seconds were over, so the order went on to other riders. You are still online and get the next offer."
        action={<Button size={96} onClick={rider.gotIt}>OK</Button>}
      />
    )
  }
  if (screen.ended === 'takenBack') {
    return (
      <Words
        header={header}
        title="Offer taken back"
        text="The order was cancelled. You don’t need to go there. You are still online."
        action={<Button size={96} onClick={rider.gotIt}>OK</Button>}
      />
    )
  }
  const shown = orders && first && live.data?.id === first.id ? [{ ...first, eta_at: live.data.eta_at }, ...orders.slice(1)] : (orders ?? [])
  const trip = tripOf(shown, position.trail.at(-1) ?? null)
  // Without the location store the rest still works, and somebody waits for this order.
  if (trip) return <TripScreen trip={trip} rider={rider} header={header} trail={position.trail} old={silent} />
  if (position.storeDown) {
    return (
      <Words
        header="Not online"
        title="Positions don’t arrive"
        text="The fault is on our side. We try again every 5 seconds. Orders that you carry stay yours."
      />
    )
  }
  if (!orders && cut) {
    return (
      <Words
        header={header}
        title="No answer from the server"
        text="We try again every second. Orders that you carry stay yours."
        action={<Button size={112} onClick={() => void polled.again()}>Try now</Button>}
      />
    )
  }
  if (silent) {
    return (
      <Words
        header={header}
        title="You are offline"
        text={
          played
            ? 'The demo sends this rider’s position. Go back to the tab with the demo, and this rider is online again.'
            : 'You get no offers until this phone sends its position again. Orders that you carry stay yours.'
        }
        action={!played && <Button size={120} onClick={position.share}>Go online</Button>}
      />
    )
  }
  if (!orders || position.sent === null) return <Loading />
  return <Words header={header} title="No offers now" text="Keep this page open. A new offer fills the screen and stays for 30 seconds." />
}

/** True once this has been on the screen for so long. */
function useWaited(ms: number): boolean {
  const [waited, setWaited] = useState(false)
  useEffect(() => {
    const timer = setTimeout(() => setWaited(true), ms)
    return () => clearTimeout(timer)
  }, [ms])
  return waited
}

/** Phone width, also on a desktop, with the button in reach of a thumb. */
function Phone({ busy = false, children, action }: { busy?: boolean; children: ReactNode; action?: ReactNode }) {
  return (
    <main aria-busy={busy} className="mx-auto flex min-h-dvh max-w-[390px] flex-col tab:border-x-2 tab:border-ink">
      {children}
      {action && <div className="sticky bottom-0 mt-auto bg-land px-4 pt-3 pb-5">{action}</div>}
    </main>
  )
}

function Header({ text }: { text: string }) {
  return (
    <header className="flex min-h-15 items-center px-4 pt-4">
      <p className="text-18 leading-6 font-bold">{text}</p>
    </header>
  )
}

function Words({ header, title, warning, text, action }: { header: string; title: string; warning?: string | undefined; text: string; action?: ReactNode }) {
  useTitle(`${title} · Tomato`)
  return (
    <Phone action={action}>
      <Header text={header} />
      <section aria-label="Status" aria-live="polite" className="px-4 pt-[22px] pb-3">
        <h1 className="text-64 font-bold tracking-[-0.02em] text-balance">{title}</h1>
        {warning && <p className="mt-4 text-18 font-bold text-pretty">{warning}</p>}
        <p className="mt-4 text-18 font-medium text-pretty">{text}</p>
      </section>
    </Phone>
  )
}

function Loading() {
  useTitle('Rider · Tomato')
  return (
    <Phone busy>
      <Header text="Connecting" />
      <section aria-label="Status" className="px-4 pt-[22px] pb-3">
        <h1 className="text-64 font-bold tracking-[-0.02em] text-balance">One moment</h1>
        <p className="mt-4 text-18 font-medium text-pretty">Looking for your orders and offers.</p>
      </section>
      <div className="px-4 py-2.5">
        <div className="h-[230px] bg-park" />
        <div className="mt-[18px] h-[26px] w-[260px] bg-park" />
        <div className="mt-3 h-[26px] w-[310px] max-w-full bg-park" />
      </div>
    </Phone>
  )
}

const OFFER_MAP = { padding: { top: 48, bottom: 66, left: 64, right: 70 }, margins: { side: 8, top: 8, bottom: 24 } }
const TRIP_MAP = { padding: { top: 88, bottom: 86, left: 60, right: 70 }, margins: { side: 8, top: 60, bottom: 24 } }

function OfferScreen({ offer, rider, now, trail }: { offer: Offer; rider: Rider; now: number; trail: Seen[] }) {
  const seconds = secondsLeft(offer, now)
  const { busy } = rider
  useTitle(`${seconds} s for a new offer · Tomato`)
  // They get a new offer without looking at the phone.
  useEffect(() => {
    if ('vibrate' in navigator) navigator.vibrate(200)
  }, [offer.offer_id])
  const far = readable(distance(offer.pickup, offer.dropoff))
  const at = trail.at(-1)
  return (
    <Phone
      action={
        <>
          {rider.problem && <p role="alert" className="pb-2 text-16 font-bold">{rider.problem}</p>}
          <Button size={148} disabled={busy !== null} onClick={rider.accept}>
            {busy === 'accept' ? 'Accepting' : 'Accept'}
          </Button>
        </>
      }
    >
      <section aria-label="New offer" className="relative flex-none bg-tomato px-4 pt-4 pb-[42px] text-white">
        <div className="flex items-center justify-between">
          <div role="alert">
            <h1 className="text-26 leading-8 font-bold">New offer</h1>
          </div>
          <Button kind="white-line" disabled={busy !== null} onClick={rider.decline}>
            {busy === 'decline' ? 'Declining' : 'Decline'}
          </Button>
        </div>
        <Countdown seconds={seconds} />
        <div aria-hidden="true" className="absolute inset-x-0 bottom-0 h-3.5 bg-tomato-dark">
          <div className="h-full bg-white" style={{ width: `${(seconds / ANSWER_TIME) * 100}%` }} />
        </div>
      </section>
      <StopsMap
        className="h-[230px] flex-none"
        stops={[
          { id: 'pickup', at: offer.pickup, shape: 'ring', plate: 'Pickup' },
          { id: 'drop', at: offer.dropoff, shape: 'door', plate: 'Drop' },
        ]}
        rider={at ? { plate: 'You', mark: 'live', trail: [at] } : null}
        {...OFFER_MAP}
        apart
        words="Your position, the pickup and the drop."
      />
      <ol className="flex flex-col gap-3 px-4 pt-3.5">
        <Line mark={<RingMark />} title={`${readable(offer.distance_m, 10)} to the restaurant`} text={offer.restaurant_name} />
        <Line
          mark={<Door size={40} />}
          title={`${far} on to the customer`}
          text={offer.batched_with ? 'In a straight line. Goes together with the order you have' : 'In a straight line, from the restaurant'}
        />
      </ol>
    </Phone>
  )
}

function Countdown({ seconds }: { seconds: number }) {
  return (
    <div role="timer" aria-label={`${seconds} seconds left`} className="mt-1 flex items-baseline gap-2.5">
      <span className="-ml-1 w-[1.07em] flex-none text-200 font-bold tracking-[-0.04em]">{seconds}</span>
      <span className="text-26 leading-8 font-bold">seconds</span>
    </div>
  )
}

function Line({ mark, title, text }: { mark: ReactNode; title: string; text: string }) {
  return (
    <li className="grid grid-cols-[40px_minmax(0,1fr)] items-center gap-x-3">
      {mark}
      <div>
        <p className="text-21 leading-[26px] font-bold">{title}</p>
        <p className="text-16 leading-[21px] font-medium [overflow-wrap:anywhere]">{text}</p>
      </div>
    </li>
  )
}

function TripScreen({ trip, rider, header, trail, old }: { trip: TripView; rider: Rider; header: string; trail: Seen[]; old: boolean }) {
  useTitle(`${trip.title} · Tomato`)
  const [first] = trip.legs
  const { busy, problem } = rider
  return (
    <Phone
      action={
        <>
          {problem && <p role="alert" className="pb-2 text-16 font-bold">{problem}</p>}
          <Button size={trip.legs.length > 1 ? 113 : 112} disabled={busy !== null} onClick={() => first && rider.step(first.order, trip.to)}>
            {busy === 'step' ? 'One moment' : trip.button}
          </Button>
        </>
      }
    >
      <Header text={header} />
      <section aria-label="Next stop" className="px-4 pt-3 pb-1">
        <h1 className="text-48 font-bold tracking-[-0.02em]">{trip.title}</h1>
        <p className="mt-1 text-18 font-medium [overflow-wrap:anywhere]">{trip.detail}</p>
      </section>
      <StopsMap
        // The camera and the marks belong to one trip.
        key={trip.stops.map((s) => s.id + s.shape).join()}
        className="h-[330px] flex-none"
        stops={trip.stops}
        rider={trail.length > 0 ? { plate: 'You', mark: old ? 'old' : 'live', trail } : null}
        {...TRIP_MAP}
        fade
        words="Your position and the next stops."
      />
      {trip.legs.length === 1 && first ? (
        <section aria-label="Order" className="px-4 pt-3.5">
          <h2 className="text-18 leading-6 font-bold">{first.title}</h2>
          <ul className="mt-3.5 text-18 leading-[26px] font-medium">
            {first.order.items.map((item, i) => (
              <li key={i}>{item.quantity} {item.name}</li>
            ))}
          </ul>
        </section>
      ) : (
        <ol aria-label="Stops" className="flex flex-col gap-3 px-4 pt-3.5">
          {trip.legs.map(({ order, title, text }, i) => (
            <Line key={order.id} mark={<Numbered n={i + 1} size={40} />} title={title} text={text} />
          ))}
        </ol>
      )}
    </Phone>
  )
}
