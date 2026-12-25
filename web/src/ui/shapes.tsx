import type { ReactNode } from 'react'

// The marks of the map and the lists. Their middle is 0,0 and their paths are those of
// the canvas. Words always stand next to them, so all are hidden from screen readers.

function Mark({ size, className = '', children }: { size: number; className?: string; children: ReactNode }) {
  return (
    <svg width={size} height={size} viewBox="-22 -22 44 44" aria-hidden="true" className={`block flex-none overflow-visible ${className}`}>
      {children}
    </svg>
  )
}

function Bike() {
  return (
    <g transform="translate(-12.5 -13)" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
      <path d="M4 12.5h6.2l1.8 4.5h2l2.6-8.5h-2.8M8.6 17H12M16.7 9.2l1.2 5.2" />
      <circle cx="6" cy="17" r="2.4" />
      <circle cx="18" cy="17" r="2.4" />
    </g>
  )
}

export type DiscKind = 'live' | 'old' | 'chosen'

const DISC: Record<DiscKind, string> = {
  live: 'fill-tomato stroke-white text-white',
  old: 'fill-white stroke-ink text-ink',
  chosen: 'fill-ink stroke-white text-white',
}

/** A rider: red while the server hears from them. */
export function Disc({ kind, size = 44, className = '' }: { kind: DiscKind; size?: number; className?: string }) {
  return (
    <Mark size={size} className={`${DISC[kind]} ${className}`}>
      <circle r="19" strokeWidth="3" {...(kind === 'old' ? { strokeDasharray: '6 4' } : {})} />
      <Bike />
    </Mark>
  )
}

export function Ring({ size = 44, className = '' }: { size?: number; className?: string }) {
  return (
    <Mark size={size} className={`fill-white stroke-ink ${className}`}>
      <circle r="12" strokeWidth="6" />
    </Mark>
  )
}

/** The ring next to a line of text, where it needs more weight. */
export function RingMark({ size = 40 }: { size?: number }) {
  return (
    <Mark size={size} className="fill-white stroke-ink">
      <circle r="14" strokeWidth="7" />
    </Mark>
  )
}

/** A stop of a trip with more than one. */
export function Numbered({ n, size = 44 }: { n: number; size?: number }) {
  return (
    <Mark size={size}>
      <rect x="-20" y="-20" width="40" height="40" className="fill-ink" />
      <text y="9" textAnchor="middle" className="fill-white font-bold" fontSize="26">
        {n}
      </text>
    </Mark>
  )
}

export function Door({ size = 44, delivered = false, className = '' }: { size?: number; delivered?: boolean; className?: string }) {
  return (
    <Mark size={size} className={className}>
      <rect x="-20" y="-20" width="40" height="40" className="fill-ink" />
      <g className="fill-none stroke-white" strokeLinecap="round" strokeLinejoin="round">
        {delivered ? (
          <path transform="translate(-12 -12) scale(1.5)" d="M3 8.5l3.4 3.4L13 4.8" strokeWidth="2.6" />
        ) : (
          <path transform="scale(1.1)" d="M-9 0L0-8.5 9 0M-6.5-1.5V8h13v-9.5" strokeWidth="2.4" />
        )}
      </g>
    </Mark>
  )
}

/** Around the rider's disc while they are there. */
export function RestaurantFrame() {
  return (
    <Mark size={44} className="fill-white stroke-ink">
      <circle r="25" strokeWidth="6" />
    </Mark>
  )
}

export function DoorFrame() {
  return (
    <Mark size={44} className="fill-white stroke-ink">
      <rect x="-28" y="-28" width="56" height="56" strokeWidth="6" />
    </Mark>
  )
}

export function Check() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true" className="flex-none">
      <path d="M3 8.5l3.4 3.4L13 4.8" className="fill-none stroke-ink" strokeWidth="2.6" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  )
}

export function Circle() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true" className="flex-none">
      <circle cx="8" cy="8" r="5.5" className="fill-none stroke-ink" strokeWidth="2" />
    </svg>
  )
}

export function Alert() {
  return (
    <svg width="28" height="28" viewBox="0 0 28 28" aria-hidden="true" className="flex-none">
      <circle cx="14" cy="14" r="13" className="fill-tomato" />
      <path d="M14 7v8.500M14 19.500v1" className="stroke-white" strokeWidth="3" strokeLinecap="round" />
    </svg>
  )
}

export type CityMarkKind = 'free' | 'some' | 'full' | 'offline' | 'kitchen' | 'waits' | 'surge'

/** The shapes of the ops map, for its key. map/city.ts draws the same ones. */
export function CityMark({ kind }: { kind: CityMarkKind }) {
  return (
    <svg width="26" height="26" viewBox="-13 -13 26 26" aria-hidden="true" className="flex-none">
      {kind === 'free' && <circle r="6" className="fill-white stroke-ink" strokeWidth="2.5" />}
      {kind === 'some' && (
        <>
          <circle r="6" className="fill-white stroke-ink" strokeWidth="2.5" />
          <path d="M0 -6A6 6 0 0 0 0 6Z" className="fill-ink" />
        </>
      )}
      {kind === 'full' && <circle r="7.2" className="fill-ink" />}
      {kind === 'offline' && <path d="M-5 -5L5 5M5 -5L-5 5" className="stroke-ink" strokeWidth="3" strokeLinecap="round" />}
      {kind === 'kitchen' && <rect x="-4.5" y="-4.5" width="9" height="9" className="fill-white stroke-ink" strokeWidth="2" />}
      {kind === 'waits' && (
        <g transform="scale(0.8)">
          <rect x="-13" y="-13" width="26" height="26" className="fill-tomato stroke-white" strokeWidth="2" />
          <text y="6" textAnchor="middle" fontSize="17" className="fill-white font-bold">9</text>
        </g>
      )}
      {kind === 'surge' && (
        <>
          <path d="M-10 -2L-4 -8M-10 6L4 -8M-6 8L10 -8M2 8L10 0" className="stroke-ink" strokeWidth="1.5" />
          <rect x="-10" y="-8" width="20" height="16" className="fill-none stroke-ink" strokeWidth="2" />
        </>
      )}
    </svg>
  )
}
