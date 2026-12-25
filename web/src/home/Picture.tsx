import type { ReactNode } from 'react'
import { type DiscKind, Disc } from '../ui/shapes'
import small from './map-390@2x.webp'
import large from './map-1440.webp'
import large2x from './map-1440@2x.webp'

// A picture of the idea, not a live map: none of these riders is real, so none is red.
// DESIGN.md draws it at 390 and 1440 px. In between:
//   up to 479 px   the small picture grows with the page, plates keep their size
//   480 to 1023    a part of the large one, in its drawn size
//   from 1024      the large one fills the window, next to the text

interface Spot {
  x: number
  y: number
}

interface Drawing {
  width: number
  height: number
  /** How large the riders are. */
  scale: number
  riders: Spot[]
  chosen: Spot
  restaurant: Spot & { r: number; line: number }
  way: number
  plates: { chosen: Spot; restaurant: Spot }
}

const SMALL: Drawing = {
  width: 390, height: 330, scale: 0.9,
  riders: [{ x: 77.4, y: 222.3 }, { x: 297.9, y: 144.9 }, { x: 239.1, y: 287.7 }],
  chosen: { x: 126.4, y: 96.6 },
  restaurant: { x: 190.1, y: 168, r: 12.6, line: 7.2 },
  way: 4.5,
  plates: { chosen: { x: 153.2, y: 82.6 }, restaurant: { x: 60.5, y: 154 } },
}

const LARGE: Drawing = {
  width: 1440, height: 900, scale: 1.25,
  riders: [{ x: 779.7, y: 563.8 }, { x: 1163.5, y: 429 }, { x: 1061.2, y: 677.6 }, { x: 1078.2, y: 143.7 }, { x: 771.2, y: 765.1 }, { x: 1300, y: 581.3 }],
  chosen: { x: 865, y: 345 },
  restaurant: { x: 975.9, y: 469.3, r: 17.5, line: 10 },
  way: 6.25,
  plates: { chosen: { x: 899.5, y: 331 }, restaurant: { x: 1010.4, y: 455.3 } },
}

// The picture and the pins lie in two boxes of the same size, with the fades between them.
const FRAME =
  'aspect-[390/330] w-full tab:absolute tab:top-[calc(50%-450px)] tab:left-[calc(50%-900px)] tab:aspect-[1440/900] tab:w-[1440px] ' +
  'desk:top-0 desk:left-[calc((100vw-max(1440px,100vw,160dvh))*0.35)] desk:w-[max(1440px,100vw,160dvh)]'

export function Picture() {
  return (
    <section aria-label="Map" className="relative overflow-hidden bg-land tab:max-h-[860px] tab:min-h-[400px] tab:grow desk:fixed desk:inset-0 desk:-z-10 desk:max-h-none">
      <div className={`relative ${FRAME}`}>
        <picture>
          <source media="(min-width: 480px)" srcSet={`${large}, ${large2x} 2x`} />
          <img src={small} alt="" width={390} height={330} className="absolute inset-0 size-full" />
        </picture>
      </div>
      <div aria-hidden="true" className="absolute inset-x-0 top-0 h-16 fade-top desk:hidden" />
      <div aria-hidden="true" className="absolute inset-x-0 bottom-0 h-13 fade-bottom desk:hidden" />
      <div aria-hidden="true" className="absolute inset-y-0 left-0 w-[840px] fade-left-home not-desk:hidden" />
      <div className={`absolute top-0 ${FRAME}`}>
        <Pins drawing={SMALL} className="tab:hidden" />
        <Pins drawing={LARGE} className="not-tab:hidden" />
      </div>
      <a
        href="https://www.openstreetmap.org/copyright"
        target="_blank"
        rel="noreferrer"
        className="absolute right-0 bottom-0 bg-land px-2 pt-0.5 pb-px text-12 font-medium text-ink-soft focus-visible:-outline-offset-3"
      >
        OpenFreeMap © OpenMapTiles, data from OpenStreetMap
      </a>
      <p className="sr-only">An example: food is ready at a restaurant and the nearest free rider gets the offer.</p>
    </section>
  )
}

function Pins({ drawing: d, className }: { drawing: Drawing; className: string }) {
  const rider = (at: Spot, kind: DiscKind) => (
    <g key={`${at.x}`} transform={`translate(${at.x} ${at.y}) scale(${d.scale}) translate(-22 -22)`}>
      <Disc kind={kind} />
    </g>
  )
  return (
    <div aria-hidden="true" className={`absolute inset-0 ${className}`}>
      <svg viewBox={`0 0 ${d.width} ${d.height}`} className="absolute inset-0 size-full overflow-visible">
        <path
          d={`M${d.chosen.x} ${d.chosen.y}L${d.restaurant.x} ${d.restaurant.y}`}
          strokeWidth={d.way}
          strokeDasharray="2 9"
          strokeLinecap="round"
          className="stroke-ink"
        />
        {d.riders.map((r) => rider(r, 'old'))}
        {rider(d.chosen, 'chosen')}
        <circle cx={d.restaurant.x} cy={d.restaurant.y} r={d.restaurant.r} strokeWidth={d.restaurant.line} className="fill-white stroke-ink" />
      </svg>
      <Plate drawing={d} at={d.plates.restaurant} className="bg-white text-ink">
        Food ready
      </Plate>
      <Plate drawing={d} at={d.plates.chosen} className="bg-ink text-white">
        Nearest free rider
      </Plate>
    </div>
  )
}

function Plate({ drawing, at, className, children }: { drawing: Drawing; at: Spot; className: string; children: ReactNode }) {
  return (
    <div
      style={{ left: `${(at.x / drawing.width) * 100}%`, top: `${(at.y / drawing.height) * 100}%` }}
      className={`absolute px-[9px] pt-1 pb-[3px] text-17 leading-[21px] font-bold whitespace-nowrap ${className}`}
    >
      {children}
    </div>
  )
}
