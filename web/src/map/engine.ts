import { LngLatBounds } from 'maplibre-gl'
import type { Point } from '../api/types'
import { DESKTOP, frame, MAX_ZOOM, MIN_ZOOM, nudge, padding } from './camera'
import { covered, Ground, show, type Tiles } from './ground'
import { arrowAt, AT_DOOR, AT_RESTAURANT, type Box, far, type Pin, placePlates, places, type Size, type Spot } from './place'
import { Ride } from './ride'
import type { Seen } from './trail'

// The moving part of the tracking map. MapLibre draws the ground. Pins, plates and the
// trail are elements that React has made, and this moves them: a glide of 60 pictures a
// second must not go through React.

const CAMERA = 600
/** From the frame to the middle of the arrow. */
const ARROW = 22
export interface Parts {
  door: HTMLElement
  restaurant: HTMLElement
  rider: HTMLElement
  arrow: HTMLElement
  doorPlate: HTMLElement
  restaurantPlate: HTMLElement
  riderPlate: HTMLElement
  trail: SVGPathElement
}

export interface Scene {
  door: Point
  restaurant: Point
  /** Where the rider was seen, oldest first. Empty while there is none to show. */
  trail: Seen[]
}

export class Engine {
  private readonly ground: Ground
  private readonly map: Ground['map']
  private readonly host: HTMLElement
  private readonly parts: Parts
  private readonly still = matchMedia('(prefers-reduced-motion: reduce)')
  private readonly sizes: ResizeObserver
  private scene: Scene
  private size: Size = { w: 0, h: 0 }
  private plates: { door: Size; rider: Size; restaurant: Size } = { door: this.size, rider: this.size, restaurant: this.size }
  private readonly ride: Ride
  private tick = 0
  private chosen: { door: number | null; rider: number | null; restaurant: number | null } = { door: null, rider: null, restaurant: null }
  private near: 'door' | 'restaurant' | null = null
  private outside = false

  /** Throws when the browser has no WebGL. */
  constructor(host: HTMLElement, canvas: HTMLElement, parts: Parts, scene: Scene, onTiles: (tiles: Tiles) => void) {
    this.host = host
    this.parts = parts
    this.scene = scene
    const { lng, lat } = scene.restaurant
    this.ground = new Ground(canvas, { minZoom: MIN_ZOOM, maxZoom: MAX_ZOOM, center: [lng, lat], zoom: 13 }, onTiles)
    this.map = this.ground.map
    this.ride = new Ride(scene.trail)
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
    // A name that arrives late, or "seen 10 s ago", changes how wide a plate is.
    this.sizes = new ResizeObserver(() => {
      this.measure()
      if (this.ride.moving) this.draw()
      else this.settle()
    })
    for (const plate of [parts.doorPlate, parts.riderPlate, parts.restaurantPlate]) this.sizes.observe(plate)
  }

  destroy(): void {
    cancelAnimationFrame(this.tick)
    this.sizes.disconnect()
    this.ground.destroy()
  }

  show(scene: Scene): void {
    const before = this.scene
    this.scene = scene
    if (!same(before.door, scene.door) || !same(before.restaurant, scene.restaurant)) this.fit(true)
    const last = before.trail.at(-1)?.t ?? -Infinity
    const fresh = scene.trail.filter((p) => p.t > last)
    const next = fresh.pop()
    if (next) {
      this.moveTo(next, fresh)
    } else if (scene.trail.length === 0 && this.ride.at) {
      this.ride.forget()
      this.settle()
    }
  }

  /** Shows the map again after it was hidden. */
  resize(): void {
    this.map.resize()
  }

  private moveTo(next: Seen, passed: Seen[]): void {
    this.ride.moveTo(next, passed, this.still.matches)
    this.follow(next)
    this.settle(this.map.project(next))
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

  /** Asks the layout. A glide must not do that 60 times a second. */
  private measure(): void {
    const { host, parts } = this
    const box = (el: HTMLElement) => ({ w: el.offsetWidth, h: el.offsetHeight })
    this.size = { w: host.clientWidth, h: host.clientHeight }
    this.plates = { door: box(parts.doorPlate), rider: box(parts.riderPlate), restaurant: box(parts.restaurantPlate) }
  }

  // By the window and not by the map: the layouts change with it too.
  private get desktop(): boolean {
    return innerWidth >= DESKTOP
  }

  /** The camera that shows everybody. A rider who is too far away for zoom 11 gets an
   *  arrow, and the camera stays with the other two. */
  private fit(animate: boolean): void {
    if (this.size.w === 0) return // hidden
    const { door, restaurant, trail } = this.scene
    const rider = trail.at(-1)
    const camera = (points: Point[], maxZoom = MAX_ZOOM) => {
      const bounds = new LngLatBounds()
      for (const p of points) bounds.extend([p.lng, p.lat])
      return this.map.cameraForBounds(bounds, { padding: padding(this.size, this.desktop), maxZoom })
    }
    const all = camera(rider ? [door, restaurant, rider] : [door, restaurant])
    const best = all && (all.zoom ?? 0) >= MIN_ZOOM ? all : camera([door, restaurant], MIN_ZOOM)
    if (!best) return
    if (animate && !this.still.matches) this.map.easeTo({ ...best, duration: CAMERA, easing: (t) => 1 - (1 - t) ** 3 })
    else this.map.jumpTo(best)
  }

  /** Moves the camera only when the rider would leave the picture, and just enough. */
  private follow(next: Point): void {
    const { door, restaurant } = this.scene
    const by = nudge(this.map.project(next), [this.map.project(door), this.map.project(restaurant)], frame(this.size, this.desktop))
    if (by === null) this.fit(true)
    else if (by.x !== 0 || by.y !== 0) this.map.panBy([by.x, by.y], { duration: this.still.matches ? 0 : CAMERA })
  }

  /** The pins as they are drawn. disc is where the rider's is, or will be. */
  private pins(disc: Spot | null): { door: Pin; rider: Pin | null; restaurant: Pin } {
    const { door, restaurant } = this.scene
    const { plates } = this
    const big = this.desktop ? 1.1 : 1
    const atDoor = this.near === 'door'
    const atRestaurant = this.near === 'restaurant'
    const doorPin: Pin = { at: this.map.project(door), half: atDoor ? 31 : 20 * big, reach: atDoor ? 36 : 27, plate: plates.door }
    const ring: Pin = {
      at: this.map.project(restaurant), half: atRestaurant ? 28 : 15 * big, reach: atRestaurant ? 36 : 21, plate: plates.restaurant,
    }
    if (!disc) return { door: doorPin, rider: null, restaurant: ring }
    const inFrame = atDoor ? doorPin : atRestaurant ? ring : null
    const rider: Pin = {
      at: inFrame?.at ?? disc, half: inFrame ? inFrame.half : 20.5 * big, reach: inFrame ? 36 : 28, plate: plates.rider,
    }
    return { door: doorPin, rider, restaurant: ring }
  }

  /** 8 px inside the edge, like everything else, so that all of the arrow shows. */
  private arrowTo(disc: Spot) {
    const { x, y, w, h } = frame(this.size, this.desktop)
    return arrowAt(disc, { x: x + ARROW, y: y + ARROW, w: w - 2 * ARROW, h: h - 2 * ARROW })
  }

  private meeting(disc: Spot | null): 'door' | 'restaurant' | null {
    if (!disc) return null
    if (far(disc, this.map.project(this.scene.door)) < AT_DOOR) return 'door'
    if (far(disc, this.map.project(this.scene.restaurant)) < AT_RESTAURANT) return 'restaurant'
    return null
  }

  /** Chooses the places of the plates. For where the disc is going, not for where it is:
   *  a plate never changes sides in the middle of a glide. */
  private settle(target?: Spot): void {
    const disc = target ?? (this.ride.at && this.map.project(this.ride.at))
    this.near = this.meeting(disc)
    const f = frame(this.size, this.desktop)
    const spot = disc && this.near === null && (disc.x < f.x || disc.x > f.x + f.w || disc.y < f.y || disc.y > f.y + f.h) ? this.arrowTo(disc) : null
    this.outside = spot !== null && this.map.getZoom() <= MIN_ZOOM + 0.01
    const pins = this.pins(this.outside ? (spot?.at ?? null) : disc)
    const order = [pins.door, pins.rider, pins.restaurant].filter((p): p is Pin => p !== null)
    const margins = this.desktop ? { side: 8, top: 8, bottom: 24 } : undefined
    const text: Box[] = this.desktop ? [{ x: 0, y: 0, w: 520, h: this.size.h }] : []
    const found = placePlates(order, this.size, margins, text)
    this.chosen = pins.rider
      ? { door: found[0] ?? null, rider: found[1] ?? null, restaurant: found[2] ?? null }
      : { door: found[0] ?? null, rider: null, restaurant: found[1] ?? null }
    this.draw()
    if (!this.ride.moving) this.block()
  }

  private draw(): void {
    const { parts } = this
    const disc = this.ride.at && this.map.project(this.ride.at)
    // The disc can leave the ring before the glide is over.
    if (this.near && this.meeting(disc) !== this.near) this.near = null
    const edge = this.outside && disc ? this.arrowTo(disc) : null
    const pins = this.pins(edge?.at ?? disc)
    const move = (el: HTMLElement | SVGElement, { x, y }: Spot, turn = '') => {
      el.style.transform = `translate(${x.toFixed(1)}px, ${y.toFixed(1)}px)${turn}`
    }
    show(parts.door, true)
    show(parts.restaurant, true)
    move(parts.door, pins.door.at)
    move(parts.restaurant, pins.restaurant.at)
    if (pins.rider) move(parts.rider, pins.rider.at)
    if (edge) move(parts.arrow, edge.at, ` rotate(${edge.angle.toFixed(1)}deg)`)
    show(parts.rider, disc !== null && !edge)
    show(parts.arrow, edge !== null)
    this.host.dataset['near'] = this.near ?? ''

    const plate = (el: HTMLElement, pin: Pin | null, choice: number | null) => {
      const box = pin && choice !== null ? places(pin)[choice] : undefined
      show(el, box !== undefined)
      if (box) move(el, box)
    }
    plate(parts.doorPlate, pins.door, this.chosen.door)
    plate(parts.riderPlate, pins.rider, this.chosen.rider)
    plate(parts.restaurantPlate, pins.restaurant, this.chosen.restaurant)
    parts.trail.setAttribute('d', this.ride.path((p) => this.map.project(p)))
  }

  /** Tells the names on the map where our own things are. */
  private block(): void {
    if (this.size.w === 0) return
    const { w, h } = this.size
    const pins = this.pins(this.ride.at && this.map.project(this.ride.at))
    const boxes: Box[] = this.desktop ? [{ x: 0, y: 0, w: 640, h }] : [{ x: 0, y: 0, w, h: 64 }, { x: 0, y: h - 52, w, h: 52 }]
    boxes.push({ x: 0, y: 0, w: 8, h }, { x: w - 8, y: 0, w: 8, h }, { x: 0, y: 0, w, h: 8 }, { x: 0, y: h - 24, w, h: 24 })
    const { door, rider, restaurant } = this.chosen
    boxes.push(...covered(pins.door, door), ...covered(pins.rider, rider), ...covered(pins.restaurant, restaurant))
    this.ground.block(boxes)
  }
}

const same = (a: Point, b: Point): boolean => a.lat === b.lat && a.lng === b.lng
