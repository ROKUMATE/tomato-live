import { type ReactNode, useEffect, useEffectEvent, useMemo, useRef, useState } from 'react'
import { Disc, Door, DoorFrame, Numbered, RestaurantFrame, Ring } from '../ui/shapes'
import type { Padding } from './camera'
import type { Tiles } from './ground'
import type { Margins } from './place'
import type { Stop, Stops } from './stops'
import type { Seen } from './trail'

const PIN = 'absolute top-0 left-0 will-change-transform invisible'

interface Props {
  stops: Stop[]
  /** The rider, or null while nobody knows where they are. */
  rider: { plate: string; mark: 'live' | 'old'; trail: Seen[] } | null
  padding: Padding
  margins: Margins
  apart?: boolean
  /** Fades into the ground at the top too, under a big number. */
  fade?: boolean
  /** The height, and what else its place needs. */
  className: string
  /** What the map says, for whoever can't see it. */
  words: string
}

const NOBODY: Seen[] = []

/** A small map of one trip. Everything on it is in the text next to it too, so without
 *  WebGL it leaves nothing but a sentence. */
export function StopsMap({ stops, rider, padding, margins, apart = false, fade = false, className, words }: Props) {
  const host = useRef<HTMLElement>(null)
  const canvas = useRef<HTMLDivElement>(null)
  const engine = useRef<Stops | null>(null)
  const [tiles, setTiles] = useState<Tiles | null>(null)
  const key = JSON.stringify(stops) // they come new with every answer, with the same content
  const trail = rider?.trail ?? NOBODY
  // eslint-disable-next-line react-hooks/exhaustive-deps -- key stands for stops
  const trip = useMemo(() => ({ stops, trail }), [key, trail])

  const start = useEffectEvent((module: typeof import('./stops')) => {
    if (host.current && canvas.current) engine.current = new module.Stops(host.current, canvas.current, { padding, margins, apart }, trip, setTiles)
  })
  useEffect(() => {
    let gone = false
    let timer: ReturnType<typeof setTimeout> | undefined
    // Once the text is painted: a frame, and then the first task after it.
    const frame = requestAnimationFrame(() => {
      timer = setTimeout(() => {
        import('./stops').then((module) => {
          if (!gone) start(module)
        }).catch(() => {
          if (!gone) setTiles('none') // no WebGL, or the file didn't load
        })
      })
    })
    return () => {
      gone = true
      cancelAnimationFrame(frame)
      clearTimeout(timer)
      engine.current?.destroy()
      engine.current = null
    }
  }, [])
  useEffect(() => engine.current?.show(trip), [trip])

  if (tiles === 'none') return <p className="px-4 py-2 text-16 font-medium">The map can’t load right now. Everything else is up to date.</p>
  return (
    <section ref={host} aria-label="Map" className={`group relative overflow-hidden bg-land ${className}`}>
      <div ref={canvas} className="size-full!" />
      {fade && <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 top-0 h-16 fade-top" />}
      <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 bottom-0 h-13 fade-bottom" />
      <div aria-hidden="true" className="absolute inset-0 not-group-data-ready:hidden">
        <svg className="absolute inset-0 size-full overflow-visible">
          <path data-trail className="fill-none stroke-ink stroke-6" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
        {stops.map((s) => (
          <div key={s.id} data-stop={s.id} className={`group/stop ${PIN}`}>
            <Centred>
              <div className="group-data-near/stop:hidden">
                <Shape stop={s} />
              </div>
              <div className="not-group-data-near/stop:hidden">{s.shape === 'ring' ? <RestaurantFrame /> : <DoorFrame />}</div>
            </Centred>
          </div>
        ))}
        {rider && (
          <div data-stop="you" className={PIN}>
            <Centred>
              <Disc kind={rider.mark} />
            </Centred>
          </div>
        )}
        <div data-arrow className={PIN}>
          <svg width="28" height="28" viewBox="-14 -14 28 28" className="absolute -top-3.5 -left-3.5">
            <path d="M0 -12 L12 10 H-12 Z" className="fill-ink" />
          </svg>
        </div>
        {stops.map((s) => (
          <Plate key={s.id} id={s.id}>
            {s.plate}
          </Plate>
        ))}
        {rider && (
          <Plate id="you" person>
            {rider.plate}
          </Plate>
        )}
      </div>
      <Attribution />
      <p className="sr-only">{words}</p>
    </section>
  )
}

export function Attribution() {
  return (
    <a
      href="https://www.openstreetmap.org/copyright"
      target="_blank"
      rel="noreferrer"
      className="over-map absolute right-0 bottom-0 bg-land px-2 pt-0.5 pb-px text-12 font-medium text-ink-soft focus-visible:-outline-offset-3"
    >
      OpenFreeMap © OpenMapTiles, data from OpenStreetMap
    </a>
  )
}

function Shape({ stop }: { stop: Stop }) {
  switch (stop.shape) {
    case 'ring':
      return <Ring />
    case 'number':
      return <Numbered n={stop.n ?? 1} />
    default:
      return <Door delivered={stop.shape === 'delivered'} />
  }
}

function Centred({ children }: { children: ReactNode }) {
  return <div className="absolute -top-[22px] -left-[22px] size-11">{children}</div>
}

function Plate({ id, person = false, children }: { id: string; person?: boolean; children: ReactNode }) {
  return (
    <div
      data-plate={id}
      className={`${PIN} max-w-[260px] truncate px-[9px] pt-1 pb-[3px] text-17 leading-[21px] font-bold whitespace-nowrap ${person ? 'bg-ink text-white' : 'bg-white text-ink'}`}
    >
      {children}
    </div>
  )
}
