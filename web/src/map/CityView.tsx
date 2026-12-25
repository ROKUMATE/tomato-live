import { type ReactNode, useEffect, useEffectEvent, useRef, useState } from 'react'
import type { Point } from '../api/types'
import { CityMark, type CityMarkKind } from '../ui/shapes'
import type { City, CityMap } from './city'
import type { Tiles } from './ground'
import { Attribution } from './StopsMap'

interface Props {
  city: City
  words: string
  className: string
  /** With the key and the buttons, for a map that can be moved. */
  full?: boolean
  frame?: Point[]
  children?: ReactNode
}

const KEY = { x: 0, y: 0, w: 318, h: 134 }

/** The map of ops. In the demo it is small and stays where it is. */
export function CityView({ city, words, className, full = false, frame, children }: Props) {
  const host = useRef<HTMLElement>(null)
  const canvas = useRef<HTMLDivElement>(null)
  const sheet = useRef<HTMLCanvasElement>(null)
  const engine = useRef<CityMap | null>(null)
  const [tiles, setTiles] = useState<Tiles | null>(null)

  const start = useEffectEvent((module: typeof import('./city')) => {
    if (!host.current || !canvas.current || !sheet.current) return
    engine.current = new module.CityMap(host.current, canvas.current, sheet.current, { movable: full, covered: full ? [KEY] : [], ...(frame ? { frame } : {}) }, city, setTiles)
  })
  useEffect(() => {
    let gone = false
    let timer: ReturnType<typeof setTimeout> | undefined
    // Once the text is painted: a frame, and then the first task after it.
    const frame = requestAnimationFrame(() => {
      timer = setTimeout(() => {
        import('./city').then((module) => {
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
  useEffect(() => engine.current?.show(city), [city])

  return (
    <section ref={host} aria-label="Map" className={`relative overflow-hidden bg-land ${className}`}>
      {tiles === 'none' ? (
        <p className={`text-16 font-medium ${full ? 'px-4 pt-40' : 'py-3'}`}>The map can’t load right now. Everything else is up to date.</p>
      ) : (
        <>
          <div ref={canvas} className="size-full!" />
          <canvas ref={sheet} aria-hidden="true" className="pointer-events-none absolute inset-0 size-full" />
        </>
      )}
      {full && <Key />}
      {full && tiles !== 'none' && (
        <div className="absolute top-3 right-3 not-tab:top-[146px] flex flex-col gap-2">
          <MapButton name="Zoom in" path="M-7 0H7M0 -7V7" onClick={() => engine.current?.zoom(1)} />
          <MapButton name="Zoom out" path="M-7 0H7" onClick={() => engine.current?.zoom(-1)} />
          <MapButton name="Show everybody" path="M-8 -3V-8H-3M3 -8H8V-3M8 3V8H3M-3 8H-8V3" onClick={() => engine.current?.all()} />
        </div>
      )}
      {!full && <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 bottom-0 h-13 fade-bottom" />}
      {tiles !== 'none' && <Attribution />}
      <p className="sr-only">{words}</p>
      {children}
    </section>
  )
}

function MapButton({ name, path, onClick }: { name: string; path: string; onClick: () => void }) {
  return (
    <button type="button" aria-label={name} onClick={onClick} className="size-11 cursor-pointer rounded-full bg-ink hover:bg-ink-hover active:bg-ink-hover">
      <svg width="44" height="44" viewBox="-22 -22 44 44" aria-hidden="true" className="fill-none stroke-white" strokeWidth="2.6" strokeLinecap="round" strokeLinejoin="round">
        <path d={path} />
      </svg>
    </button>
  )
}

const MARKS: [CityMarkKind, string][] = [
  ['free', 'Rider, free'], ['waits', 'Waits, in minutes'], ['some', 'Rider, 1 order'], ['kitchen', 'In the kitchen'],
  ['full', 'Rider, full'], ['surge', 'Surge area'], ['offline', 'Rider, offline'],
]

function Key() {
  return (
    <ul aria-label="Key" className="over-map absolute top-0 left-0 grid w-[318px] grid-cols-[1fr_1.25fr] gap-x-2.5 gap-y-1 bg-land pt-2.5 pr-3.5 pb-2 pl-4 text-15 font-medium">
      {MARKS.map(([kind, name]) => (
        <li key={kind} className="flex items-center gap-1.5 whitespace-nowrap">
          <CityMark kind={kind} />
          {name}
        </li>
      ))}
    </ul>
  )
}
