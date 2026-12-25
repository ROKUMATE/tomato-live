import { type ReactNode, type RefObject, useEffect, useEffectEvent, useMemo, useRef } from 'react'
import type { Order } from '../api/types'
import type { RiderMark } from '../tracking/view'
import { Disc, Door, DoorFrame, RestaurantFrame, Ring } from '../ui/shapes'
import type { Engine, Scene, Tiles } from './engine'
import type { Seen } from './trail'
import { whereabouts } from './words'

interface Props {
  order: Order
  /** Null once nobody may see where the rider is. */
  mark: RiderMark | null
  seen: string | null
  trail: Seen[]
  /** False while the list stands in for the map. */
  visible: boolean
  onTiles: (tiles: Tiles) => void
}

const PIN = 'absolute top-0 left-0 will-change-transform invisible'

/** The map of one order. On phones it is a strip in the page, on desktops it lies behind
 *  everything. MapLibre comes in a file of its own, after the text is on the screen. */
export function OrderMap({ order, mark, seen, trail, visible, onTiles }: Props) {
  const host = useRef<HTMLElement>(null)
  const canvas = useRef<HTMLDivElement>(null)
  const [door, restaurant, rider, arrow, doorPlate, restaurantPlate, riderPlate] = [
    useRef<HTMLDivElement>(null), useRef<HTMLDivElement>(null), useRef<HTMLDivElement>(null), useRef<HTMLDivElement>(null),
    useRef<HTMLDivElement>(null), useRef<HTMLDivElement>(null), useRef<HTMLDivElement>(null),
  ]
  const line = useRef<SVGPathElement>(null)
  const engine = useRef<Engine | null>(null)

  const { pickup, dropoff } = order
  const shown = mark !== null
  const scene = useMemo<Scene>(
    () => ({
      door: dropoff,
      restaurant: pickup,
      trail: shown ? trail : [],
    }),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- the points come new with every event, with the same numbers
    [dropoff.lat, dropoff.lng, pickup.lat, pickup.lng, shown, trail],
  )

  const start = useEffectEvent((module: typeof import('./engine')) => {
    if (!host.current || !canvas.current || !door.current || !restaurant.current || !rider.current || !arrow.current ||
      !doorPlate.current || !restaurantPlate.current || !riderPlate.current || !line.current) return
    engine.current = new module.Engine(host.current, canvas.current, {
      door: door.current, restaurant: restaurant.current, rider: rider.current, arrow: arrow.current,
      doorPlate: doorPlate.current, restaurantPlate: restaurantPlate.current, riderPlate: riderPlate.current, trail: line.current,
    }, scene, onTiles)
  })
  const failed = useEffectEvent(() => onTiles('none'))

  useEffect(() => {
    let gone = false
    const load = () => {
      import('./engine').then((module) => {
        if (!gone) start(module)
      }).catch(() => {
        if (!gone) failed() // no WebGL, or the file didn't load
      })
    }
    // Once the text is painted: a frame, and then the first task after it.
    let timer: ReturnType<typeof setTimeout> | undefined
    const frame = requestAnimationFrame(() => (timer = setTimeout(load)))
    return () => {
      gone = true
      cancelAnimationFrame(frame)
      clearTimeout(timer)
      engine.current?.destroy()
      engine.current = null
    }
  }, [])

  useEffect(() => engine.current?.show(scene), [scene])
  useEffect(() => {
    if (visible) engine.current?.resize()
  }, [visible])

  return (
    <section
      ref={host}
      aria-label="Map"
      className={`group overflow-hidden bg-land desk:fixed desk:inset-0 desk:-z-10 desk:h-auto ${visible ? 'relative h-[400px]' : 'hidden'}`}
    >
      <div ref={canvas} className="size-full!" />
      <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 top-0 h-16 fade-top desk:hidden" />
      <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 bottom-0 h-13 fade-bottom desk:hidden" />
      <div aria-hidden="true" className="pointer-events-none absolute inset-y-0 left-0 w-[640px] fade-left not-desk:hidden" />
      <div aria-hidden="true" className="absolute inset-0 not-group-data-ready:hidden">
        <svg className="absolute inset-0 size-full overflow-visible">
          <path ref={line} className="fill-none stroke-ink stroke-6 desk:stroke-7" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
        <Placed of={restaurant}>
          <div className="group-data-[near=restaurant]:hidden desk:scale-110"><Ring /></div>
          <div className="not-group-data-[near=restaurant]:hidden"><RestaurantFrame /></div>
        </Placed>
        <Placed of={door}>
          <div className="group-data-[near=door]:hidden desk:scale-110"><Door delivered={order.status === 'DELIVERED'} /></div>
          <div className="not-group-data-[near=door]:hidden"><DoorFrame /></div>
        </Placed>
        <Placed of={rider} name="rider">
          <div className="not-group-data-near:desk:scale-110"><Disc kind={mark ?? 'old'} /></div>
        </Placed>
        <div ref={arrow} data-arrow className={PIN}>
          <svg width="28" height="28" viewBox="-14 -14 28 28" className="absolute -top-3.5 -left-3.5">
            <path d="M0 -12 L12 10 H-12 Z" className="fill-ink" />
          </svg>
        </div>
        <Plate of={doorPlate}>Your door</Plate>
        <Plate of={restaurantPlate}>{order.restaurant_name}</Plate>
        <Plate of={riderPlate} person>
          {order.rider_name ?? 'Your rider'}
          {seen && <span className="block text-14 font-medium">{seen}</span>}
        </Plate>
      </div>
      <a
        href="https://www.openstreetmap.org/copyright"
        target="_blank"
        rel="noreferrer"
        className="absolute right-0 bottom-0 bg-land px-2 pt-0.5 pb-px text-12 font-medium text-ink-soft focus-visible:-outline-offset-3"
      >
        OpenFreeMap © OpenMapTiles, data from OpenStreetMap
      </a>
      <p className="sr-only">{whereabouts(order, mark !== null)}</p>
    </section>
  )
}

function Placed({ of, name, children }: { of: RefObject<HTMLDivElement | null>; name?: string; children: ReactNode }) {
  return (
    <div ref={of} className={PIN}>
      <div data-pin={name} className="absolute -top-[22px] -left-[22px] size-11">{children}</div>
    </div>
  )
}

function Plate({ of, person = false, children }: { of: RefObject<HTMLDivElement | null>; person?: boolean; children: ReactNode }) {
  return (
    <div
      ref={of}
      className={`${PIN} max-w-[260px] truncate px-[9px] pt-1 pb-[3px] text-17 leading-[21px] font-bold whitespace-nowrap ${person ? 'bg-ink text-white' : 'bg-white text-ink'}`}
    >
      {children}
    </div>
  )
}
