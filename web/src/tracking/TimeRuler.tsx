import { HEIGHT, type Ruler as Drawn } from './ruler'

/** Stands upright, 240 px high. "Now" is on the left, everything else on the right. */
export function TimeRuler({ ruler: { ticks, labels, now, filled, over, cuts, description } }: { ruler: Drawn }) {
  return (
    <div role="img" aria-label={description} className="relative mt-6 h-60 max-w-[358px]">
      <svg width="24" height={HEIGHT} viewBox={`0 0 24 ${HEIGHT}`} aria-hidden="true" className="absolute top-0 left-[62px] block overflow-visible">
        <defs>
          <pattern id="over" width="8" height="8" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
            <rect width="8" height="8" className="fill-white" />
            <rect width="4" height="8" className="fill-ink" />
          </pattern>
        </defs>
        <rect x="6" y="1" width="12" height={HEIGHT - 2} strokeWidth="2" className="fill-white stroke-ink" />
        <rect x="5" y="0" width="14" height={filled} className="fill-ink" />
        {over && <rect x="0" y={over.from} width="24" height={over.to - over.from} fill="url(#over)" strokeWidth="2" className="stroke-ink" />}
        {ticks.map((y) => (
          <path key={y} d={`M0 ${y} H30`} strokeWidth="3" className="stroke-ink" />
        ))}
        {cuts.map((y) => (
          <g key={y}>
            <path d={`M-4 ${y + 5} l16 -6 l16 6 v-8 l-16 -6 l-16 6 z`} className="fill-white" />
            <path d={`M-4 ${y + 5} l16 -6 l16 6 M-4 ${y - 3} l16 -6 l16 6`} strokeWidth="2" className="fill-none stroke-ink" />
          </g>
        ))}
        {now !== null && <path d={`M-14 ${now - 7} L0 ${now} L-14 ${now + 7} Z`} className="fill-ink" />}
      </svg>
      {now !== null && (
        <div style={{ top: now - 10 }} className="absolute left-0 w-11 text-right text-15 leading-[21px] font-bold">
          Now
        </div>
      )}
      {labels.map((l) => (
        <div
          key={l.text}
          style={{ top: l.y - 10 }}
          className={`absolute left-[100px] text-15 leading-[21px] whitespace-nowrap ${l.kind === 'over' ? 'font-bold' : 'font-medium'} ${l.kind === 'part' ? 'text-ink-soft' : ''}`}
        >
          {l.time && <b>{l.time} </b>}
          {l.text}
        </div>
      ))}
    </div>
  )
}
