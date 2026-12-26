import { LngLatBounds } from 'maplibre-gl'
import type { Point } from '../api/types'
import { MAX_ZOOM, MIN_ZOOM, NEAR_EDGE, type Padding } from './camera'
import { covered, Ground, show, type Tiles } from './ground'
import { arrowAt, AT_DOOR, AT_RESTAURANT, type Box, far, type Margins, type Pin, placePlates, places, type Size, type Spot } from './place'
import { Ride } from './ride'
import type { Seen } from './trail'

// The small maps of the rider and the demo: any stops, one rider, and nobody can move
// them. Pins and plates are elements that React has made, found by data-stop and
// data-plate, and this moves them.

const CAMERA = 600
const ARROW = 22
/** Pins that lie on each other are pushed apart by this much at most. */
const APART = 20
const RIDER = 'you'

export interface Stop {
  id: string
  at: Point
  shape: 'ring' | 'door' | 'delivered' | 'number'
  /** For the shape number. */
  n?: number
  plate: string
}

export interface Trip {
  stops: Stop[]
  /** Where the rider was seen, oldest first. */
  trail: Seen[]
}

export interface Look {
  padding: Padding
  margins: Margins
  /** Shows a rider and a pickup side by side even when they are too close for that. */
  apart: boolean
}

const HALF: Record<Stop['shape'], number> = { ring: 15, door: 20, delivered: 20, number: 20 }
const REACH: Record<Stop['shape'], number> = { ring: 21, door: 27, delivered: 27, number: 27 }

export class Stops {
  private readonly ground: Ground
  private readonly map: Ground['map']
  private readonly host: HTMLElement
  private readonly look: Look
  private readonly still = matchMedia('(prefers-reduced-motion: reduce)')
  private readonly sizes: ResizeObserver
  private trip: Trip
  private ride: Ride
  private size: Size = { w: 0, h: 0 }
  private plates = new Map<string, Size>()
  private chosen = new Map<string, number | null>()
  /** The stop where the rider is. */
  private near: string | null = null
  private outside = false
  private tick = 0

  /** Throws when the browser has no WebGL. */
  constructor(host: HTMLElement, canvas: HTMLElement, look: Look, trip: Trip, onTiles: (tiles: Tiles) => void) {
    this.host = host
    this.look = look
    this.trip = trip
    this.ride = new Ride(trip.trail)
    const first = trip.stops[0]?.at ?? trip.trail.at(-1) ?? { lat: 0, lng: 0 }
    this.ground = new Ground(canvas, { minZoom: MIN_ZOOM, maxZoom: MAX_ZOOM, center: [first.lng, first.lat], zoom: 13 }, onTiles)
    this.map = this.ground.map
    host.dataset['ready'] = '' // from here on the plates have a size
    this.measure()
    this.fit(false)
    this.settle()
    this.map.on('move', () => this.draw())
    this.map.on('moveend', () => this.settle())
    this.map.on('load', () => this.block())
    this.map.on('resize', () => {
      this.measure()
      this.fit(false)
      this.settle()
    })
    this.sizes = new ResizeObserver(() => {
      this.measure()
      if (!this.ride.moving) this.settle()
    })
    this.watch()
  }

  destroy(): void {
    cancelAnimationFrame(this.tick)
    this.sizes.disconnect()
    this.ground.destroy()
  }

  /** React has already made the elements of the new stops. */
  show(trip: Trip): void {
    const before = this.trip
    this.trip = trip
    this.watch()
    this.measure()
    const moved = before.stops.length !== trip.stops.length ||
      trip.stops.some(({ id, at }, i) => before.stops[i]?.id !== id || before.stops[i].at.lat !== at.lat || before.stops[i].at.lng !== at.lng)
    const last = before.trail.at(-1)?.t ?? -Infinity
    const fresh = trip.trail.filter((p) => p.t > last)
    const next = fresh.pop()
    const first = !this.ride.at
    if (next) this.ride.moveTo(next, fresh, this.still.matches)
    else if (trip.trail.length === 0) this.ride.forget()
    if (moved || (next && (first || this.leaves(next)))) this.fit(!first)
    this.settle(next && this.map.project(next))
    if (this.ride.moving) {
      cancelAnimationFrame(this.tick)
      this.tick = requestAnimationFrame(this.step)
    }
  }

  private readonly step = (now: number): void => {
    if (!this.ride.moving) return
    if (this.ride.advance(now)) {
      this.settle()
      return
    }
    this.draw()
    this.tick = requestAnimationFrame(this.step)
  }

  private watch(): void {
    this.sizes.disconnect()
    for (const plate of this.host.querySelectorAll('[data-plate]')) this.sizes.observe(plate)
  }

  private measure(): void {
    this.size = { w: this.host.clientWidth, h: this.host.clientHeight }
    this.plates.clear()
    for (const el of this.host.querySelectorAll<HTMLElement>('[data-plate]')) {
      this.plates.set(el.dataset['plate'] ?? '', { w: el.offsetWidth, h: el.offsetHeight })
    }
  }

  private get frame(): Box {
    const { side, top, bottom } = this.look.margins
    return { x: side, y: top, w: this.size.w - 2 * side, h: this.size.h - top - bottom }
  }

  private leaves(next: Point): boolean {
    const { x, y } = this.map.project(next)
    const f = this.frame
    return x < f.x + NEAR_EDGE || y < f.y + NEAR_EDGE || x > f.x + f.w - NEAR_EDGE || y > f.y + f.h - NEAR_EDGE
  }

  private fit(animate: boolean): void {
    if (this.size.w === 0) return // hidden
    const rider = this.trip.trail.at(-1)
    const bounds = new LngLatBounds()
    for (const { lng, lat } of [...this.trip.stops.map((s) => s.at), ...(rider ? [rider] : [])]) bounds.extend([lng, lat])
    if (bounds.isEmpty()) return
    const camera = this.map.cameraForBounds(bounds, { padding: this.look.padding, maxZoom: MAX_ZOOM })
    if (!camera) return
    if (animate && !this.still.matches) this.map.easeTo({ ...camera, duration: CAMERA, easing: (t) => 1 - (1 - t) ** 3 })
    else this.map.jumpTo(camera)
  }

  private atStop(disc: Spot | null): string | null {
    if (!disc) return null
    const there = this.trip.stops.find((s) => far(disc, this.map.project(s.at)) < (s.shape === 'ring' ? AT_RESTAURANT : AT_DOOR))
    return there?.id ?? null
  }

  /** Every pin by its id, in the order of their rights: doors, the rider, restaurants. */
  private pins(disc: Spot | null): Map<string, Pin> {
    const none = { w: 0, h: 0 }
    const stop = (s: Stop): [string, Pin] => {
      const near = this.near === s.id
      return [s.id, {
        at: this.map.project(s.at), plate: this.plates.get(s.id) ?? none,
        half: near ? (s.shape === 'ring' ? 28 : 31) : HALF[s.shape], reach: near ? 36 : REACH[s.shape],
      }]
    }
    const out = new Map(this.trip.stops.filter((s) => s.shape !== 'ring').map(stop))
    const rings = this.trip.stops.filter((s) => s.shape === 'ring').map(stop)
    if (disc) {
      const host = this.near === null ? undefined : (out.get(this.near) ?? rings.find(([id]) => id === this.near)?.[1])
      out.set(RIDER, { at: host?.at ?? disc, half: host?.half ?? 20.5, reach: host ? 36 : 28, plate: this.plates.get(RIDER) ?? none })
    }
    for (const [id, pin] of rings) out.set(id, pin)
    return this.look.apart ? this.pushed(out) : out
  }

  /** Pushes the rider and the stop that covers them away from each other. */
  private pushed(pins: Map<string, Pin>): Map<string, Pin> {
    const rider = pins.get(RIDER)
    if (!rider) return pins
    for (const [id, pin] of pins) {
      if (id === RIDER) continue
      const apart = far(rider.at, pin.at)
      const missing = Math.min(2 * APART, rider.half + pin.half - apart)
      if (missing <= 0) continue
      const [x, y] = apart < 0.5 ? [0, 1] : [(rider.at.x - pin.at.x) / apart, (rider.at.y - pin.at.y) / apart]
      const by = missing / 2
      rider.at = { x: rider.at.x + x * by, y: rider.at.y + y * by }
      pin.at = { x: pin.at.x - x * by, y: pin.at.y - y * by }
      break
    }
    return pins
  }

  private arrowTo(disc: Spot) {
    const { x, y, w, h } = this.frame
    return arrowAt(disc, { x: x + ARROW, y: y + ARROW, w: w - 2 * ARROW, h: h - 2 * ARROW })
  }

  private settle(target?: Spot): void {
    const disc = target ?? (this.ride.at && this.map.project(this.ride.at))
    this.near = this.look.apart ? null : this.atStop(disc)
    const f = this.frame
    const out = disc !== null && this.near === null && (disc.x < f.x || disc.x > f.x + f.w || disc.y < f.y || disc.y > f.y + f.h)
    this.outside = out && this.map.getZoom() <= MIN_ZOOM + 0.01
    const pins = this.pins(this.outside && disc ? this.arrowTo(disc).at : disc)
    const found = placePlates([...pins.values()], this.size, this.look.margins)
    this.chosen = new Map([...pins.keys()].map((id, i) => [id, found[i] ?? null]))
    this.draw()
    if (!this.ride.moving) this.block()
  }

  private draw(): void {
    const disc = this.ride.at && this.map.project(this.ride.at)
    // The disc can leave the stop before the glide is over.
    if (this.near && this.atStop(disc) !== this.near) this.near = null
    const edge = this.outside && disc ? this.arrowTo(disc) : null
    const pins = this.pins(edge?.at ?? disc)
    const move = (el: HTMLElement | SVGElement, { x, y }: Spot, turn = '') => {
      el.style.transform = `translate(${x.toFixed(1)}px, ${y.toFixed(1)}px)${turn}`
    }
    for (const el of this.host.querySelectorAll<HTMLElement>('[data-stop]')) {
      const id = el.dataset['stop'] ?? ''
      const pin = pins.get(id)
      show(el, pin !== undefined && !(id === RIDER && edge))
      if (pin) move(el, pin.at)
      el.toggleAttribute('data-near', id === this.near)
    }
    for (const el of this.host.querySelectorAll<HTMLElement>('[data-plate]')) {
      const id = el.dataset['plate'] ?? ''
      const pin = pins.get(id)
      const choice = this.chosen.get(id) ?? null
      const box = pin && choice !== null ? places(pin)[choice] : undefined
      show(el, box !== undefined)
      if (box) move(el, box)
    }
    const arrow = this.host.querySelector<HTMLElement>('[data-arrow]')
    if (arrow) {
      show(arrow, edge !== null)
      if (edge) move(arrow, edge.at, ` rotate(${edge.angle.toFixed(1)}deg)`)
    }
    this.host.querySelector('[data-trail]')?.setAttribute('d', this.ride.path((p) => this.map.project(p)))
  }

  private block(): void {
    if (this.size.w === 0) return
    const { w, h } = this.size
    const { top, bottom } = this.look.margins
    const boxes: Box[] = [{ x: 0, y: 0, w, h: top }, { x: 0, y: h - bottom - 28, w, h: bottom + 28 }, { x: 0, y: 0, w: 8, h }, { x: w - 8, y: 0, w: 8, h }]
    for (const [id, pin] of this.pins(this.ride.at && this.map.project(this.ride.at))) boxes.push(...covered(pin, this.chosen.get(id) ?? null))
    this.ground.block(boxes)
  }
}
