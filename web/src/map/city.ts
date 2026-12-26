import { LngLatBounds } from 'maplibre-gl'
import type { Point } from '../api/types'
import { distance } from '../lib/geo'
import { around, areas, CELL, widthAt } from './cells'
import { Ground, type Tiles } from './ground'
import { EDGE, merge, MORE, type Square } from './merge'
import { type Box, placePlates, places, type Pin, type Spot } from './place'
import { JUMP, partOf } from './ride'

// The map of ops. Hundreds of riders move at once, so they are not elements but pictures
// on one canvas over the ground, and nothing here goes through React.

export type Load = 'free' | 'some' | 'full' | 'offline'

export interface CityRider extends Point {
  id: string
  load: Load
}

export interface CityWait {
  id: string
  at: Point
  minutes: number
}

export interface SurgeCell extends Point {
  demand: number
  supply: number
  ratio: number
}

export interface City {
  riders: CityRider[]
  waiting: CityWait[]
  /** Where food is being cooked. */
  kitchens: Point[]
  surging: SurgeCell[]
}

export interface CityLook {
  /** People can move and zoom it. */
  movable: boolean
  /** Always these places. Without them, wherever the riders and orders are. */
  frame?: Point[]
  /** The part under the key. */
  covered: Box[]
}

const CAMERA = 600
/** Around what there is to see. */
const PADDING = { top: 70, bottom: 60, left: 50, right: 50 }
const SMALL_PADDING = { top: 24, bottom: 50, left: 24, right: 24 }
const NOWHERE: Point = { lat: 12.9716, lng: 77.5946 }
/** Whoever is further away than this from the middle doesn't zoom the map out. */
const CITY = 25_000

/** A place in Web Mercator, where the whole world is 1 wide. */
interface World {
  x: number
  y: number
}

interface Moving {
  from: World
  to: World
  at: Point
  start: number
  load: Load
}

const world = ({ lat, lng }: Point): World => ({
  x: (lng + 180) / 360,
  y: 0.5 - Math.log(Math.tan(Math.PI / 4 + (lat * Math.PI) / 360)) / (2 * Math.PI),
})

/** The points of one city, when some are somewhere else. */
export function oneCity(points: Point[]): Point[] {
  const middle = (of: (p: Point) => number) => points.map(of).sort((a, b) => a - b)[Math.floor(points.length / 2)] ?? 0
  const centre = { lat: middle((p) => p.lat), lng: middle((p) => p.lng) }
  return points.filter((p) => distance(p, centre) < CITY)
}

export class CityMap {
  private readonly ground: Ground
  private readonly map: Ground['map']
  private readonly look: CityLook
  private readonly host: HTMLElement
  private readonly sheet: HTMLCanvasElement
  private readonly pen: CanvasRenderingContext2D
  private readonly still = matchMedia('(prefers-reduced-motion: reduce)')
  private readonly color: { ink: string; white: string; tomato: string }
  private sprites = new Map<Load | 'kitchen', HTMLCanvasElement>()
  private readonly riders = new Map<string, Moving>()
  private city: City = { riders: [], waiting: [], kitchens: [], surging: [] }
  private areas: SurgeCell[][] = []
  /** Which squares are one, by the wait that they show. The zoom decides it. */
  private squares: (Square & { place: Point })[] = []
  private size = { w: 0, h: 0 }
  private scale = 0
  private tick = 0
  /** What the camera was put around: only orders, while nobody knew where the riders are. */
  private fitted: 'nothing' | 'orders' | 'riders' = 'nothing'
  /** Somebody has moved the map, so it stays where it is. */
  private moved = false

  /** Throws when the browser has no WebGL. */
  constructor(host: HTMLElement, canvas: HTMLElement, sheet: HTMLCanvasElement, look: CityLook, city: City, onTiles: (tiles: Tiles) => void) {
    const pen = sheet.getContext('2d')
    if (!pen) throw new Error('no canvas')
    this.host = host
    this.sheet = sheet
    this.pen = pen
    this.look = look
    const css = getComputedStyle(document.documentElement)
    const color = (name: string) => css.getPropertyValue(`--color-${name}`).trim()
    this.color = { ink: color('ink'), white: color('white'), tomato: color('tomato') }
    this.ground = new Ground(canvas, {
      center: [NOWHERE.lng, NOWHERE.lat], zoom: 11, minZoom: 3, maxZoom: 16.5,
      interactive: look.movable, dragRotate: false, pitchWithRotate: false, touchPitch: false,
      // On a phone the page scrolls with one finger, and the map moves with two.
      cooperativeGestures: matchMedia('(pointer: coarse)').matches,
    }, onTiles)
    this.map = this.ground.map
    this.map.touchZoomRotate.disableRotation()
    this.map.keyboard.disableRotation()
    this.resize()
    this.map.on('move', () => this.draw())
    this.map.on('movestart', (e) => {
      if (e.originalEvent) this.moved = true
    })
    this.map.on('zoom', () => this.group())
    this.map.on('moveend', () => this.block())
    this.map.on('load', () => this.block())
    this.map.on('resize', () => this.resize())
    void document.fonts.load('700 17px "Anek Latin"').then(() => this.draw(), () => undefined)
    this.show(city)
    host.dataset['ready'] = ''
  }

  destroy(): void {
    cancelAnimationFrame(this.tick)
    this.ground.destroy()
  }

  show(city: City): void {
    const now = performance.now()
    this.city = city
    this.areas = areas(city.surging)
    const gone = new Set(this.riders.keys())
    for (const { id, lat, lng, load } of city.riders) {
      gone.delete(id)
      const at = { lat, lng }
      const to = world(at)
      const old = this.riders.get(id)
      if (!old || this.still.matches || distance(old.at, at) > JUMP) this.riders.set(id, { from: to, to, at, start: 0, load })
      else if (old.to.x !== to.x || old.to.y !== to.y) this.riders.set(id, { from: placeOf(old, now), to, at, start: now, load })
      else old.load = load
    }
    for (const id of gone) this.riders.delete(id)
    this.host.dataset['riders'] = String(this.riders.size)
    this.group()
    const riders = city.riders.length > 0
    if ((this.fitted === 'nothing' || (this.fitted === 'orders' && riders && !this.moved)) && this.fit(false)) this.fitted = riders ? 'riders' : 'orders'
    this.draw()
    cancelAnimationFrame(this.tick)
    this.tick = requestAnimationFrame(this.step)
  }

  zoom(by: number): void {
    this.moved = true
    this.map.zoomTo(this.map.getZoom() + by, { duration: this.still.matches ? 0 : CAMERA })
  }

  /** Shows everybody. */
  all(): void {
    this.fit(true)
  }

  /** False when there is nobody. */
  private fit(animate: boolean): boolean {
    const { frame } = this.look
    const points = frame ?? oneCity([...this.city.riders, ...this.city.waiting.map((w) => w.at), ...this.city.kitchens])
    if (points.length === 0) return false
    const bounds = new LngLatBounds()
    for (const { lng, lat } of points) bounds.extend([lng, lat])
    const camera = this.map.cameraForBounds(bounds, { padding: frame ? SMALL_PADDING : PADDING, maxZoom: 14 })
    if (!camera) return false
    if (animate && !this.still.matches) this.map.easeTo({ ...camera, duration: CAMERA })
    else this.map.jumpTo(camera)
    return true
  }

  private readonly step = (now: number): void => {
    this.draw(now)
    if ([...this.riders.values()].some((r) => partOf(r.start, now) < 1 && r.from !== r.to)) this.tick = requestAnimationFrame(this.step)
  }

  private resize(): void {
    const { clientWidth: w, clientHeight: h } = this.host
    this.size = { w, h }
    this.scale = Math.min(2, devicePixelRatio || 1)
    this.sheet.width = Math.round(w * this.scale)
    this.sheet.height = Math.round(h * this.scale)
    this.sprites = new Map()
    this.draw()
    this.block()
  }

  private group(): void {
    const at = new Map(this.city.waiting.map((w) => [w.id, w.at]))
    // One minute and more is red. The rest are white and never swallow anybody.
    const red = this.city.waiting.filter((w) => w.minutes > 0).map((w) => ({ id: w.id, minutes: w.minutes, at: this.map.project(w.at) }))
    this.squares = merge(red).map((s) => ({ ...s, place: at.get(s.id) ?? NOWHERE }))
    this.host.dataset['squares'] = this.squares.map((s) => (s.more > 0 ? `${s.minutes}+${s.more}` : String(s.minutes))).join(' ')
  }

  private draw(now = performance.now()): void {
    const { pen, scale, size } = this
    if (size.w === 0) return
    pen.setTransform(scale, 0, 0, scale, 0, 0)
    pen.clearRect(0, 0, size.w, size.h)
    // The same as map.project, which would build a matrix for each of 500 riders.
    const wide = 512 * 2 ** this.map.getZoom()
    const { lng, lat } = this.map.getCenter()
    const middle = world({ lng, lat })
    const spot = (p: World): Spot => ({ x: (p.x - middle.x) * wide + size.w / 2, y: (p.y - middle.y) * wide + size.h / 2 })

    const surge = this.areas.map((cells) => ({ cells, boxes: cells.map((c) => cellBox(c, spot)) }))
    this.drawSurge(surge.map((s) => s.boxes))
    for (const kitchen of this.city.kitchens) this.stamp('kitchen', spot(world(kitchen)))
    for (const rider of this.riders.values()) this.stamp(rider.load, spot(placeOf(rider, now)))
    for (const { minutes, at } of this.city.waiting) if (minutes === 0) this.drawNumber(spot(world(at)), '0', false, 0)
    const squares = this.squares.map((s) => ({ ...s, at: spot(world(s.place)) }))
    for (const s of squares) this.drawNumber(s.at, String(Math.min(999, s.minutes)), true, s.more)
    this.drawPlates(surge, squares.map((s) => ({ x: s.at.x - EDGE, y: s.at.y - EDGE, w: 2 * EDGE + (s.more > 0 ? MORE : 0), h: 2 * EDGE })))
  }

  private drawSurge(surge: Box[][]): void {
    const { pen } = this
    if (surge.length === 0) return
    const path = new Path2D()
    for (const { x, y, w, h } of surge.flat()) path.rect(x - 0.3, y - 0.3, w + 0.6, h + 0.6)
    // The line around all of them, without those between two cells: draw every line, and
    // take the insides away again.
    pen.strokeStyle = pen.fillStyle = this.color.ink
    pen.lineWidth = 5
    pen.stroke(path)
    pen.globalCompositeOperation = 'destination-out'
    pen.fill(path)
    pen.globalCompositeOperation = 'source-over'
    pen.save()
    pen.clip(path)
    pen.globalAlpha = 0.28
    pen.lineWidth = 2
    pen.beginPath()
    for (const boxes of surge) {
      const { x, y, w, h } = around(boxes)
      for (let d = 0; d < w + h; d += 14) {
        pen.moveTo(x + d, y)
        pen.lineTo(x + d - h, y + h)
      }
    }
    pen.stroke()
    pen.restore()
  }

  /** What a number is about, next to its area. Left out where there is no room. */
  private drawPlates(surge: { cells: SurgeCell[]; boxes: Box[] }[], squares: Box[]): void {
    const { pen, size } = this
    const plates = surge.map(({ cells, boxes }) => {
      const worst = cells.reduce((a, b) => (b.ratio > a.ratio ? b : a))
      const lines = [`Surge ${worst.ratio.toFixed(1)}`, `${worst.demand} waiting, ${worst.supply} free ${worst.supply === 1 ? 'slot' : 'slots'}`] as const
      pen.font = SMALL
      const w = Math.ceil(pen.measureText(lines[1]).width) + 18
      const { x, y, w: aw, h: ah } = around(boxes)
      const pin: Pin = { at: { x: x + aw / 2, y: y + ah / 2 }, half: 0, reach: aw / 2 + 8, plate: { w, h: 46 } }
      return { pin, lines }
    })
    const found = placePlates(plates.map((p) => p.pin), size, { side: 8, top: 8, bottom: 24 }, [...squares, ...this.look.covered])
    plates.forEach(({ pin, lines }, i) => {
      const choice = found[i] ?? null
      const box = choice === null ? undefined : places(pin)[choice]
      if (!box) return
      pen.fillStyle = this.color.white
      pen.fillRect(box.x, box.y, box.w, box.h)
      pen.fillStyle = this.color.ink
      pen.textAlign = 'left'
      pen.font = BIG
      pen.fillText(lines[0], box.x + 9, box.y + 20)
      pen.font = SMALL
      pen.fillText(lines[1], box.x + 9, box.y + 38)
    })
  }

  private drawNumber({ x, y }: Spot, text: string, red: boolean, more: number): void {
    const { pen, size } = this
    if (x < -60 || y < -EDGE || x > size.w + EDGE || y > size.h + EDGE) return
    const w = 2 * EDGE + (more > 0 ? MORE : 0)
    pen.fillStyle = (red ? this.color.white : this.color.ink)
    pen.fillRect(x - EDGE, y - EDGE, w, 2 * EDGE)
    pen.fillStyle = (red ? this.color.tomato : this.color.white)
    pen.fillRect(x - EDGE + 2, y - EDGE + 2, w - 4, 2 * EDGE - 4)
    pen.fillStyle = (red ? this.color.white : this.color.ink)
    pen.textAlign = 'center'
    pen.font = text.length > 2 ? SMALL : BIG
    pen.fillText(text, x, y + 6)
    if (more > 0) {
      pen.fillRect(x + EDGE, y - EDGE, 1.5, 2 * EDGE)
      pen.font = SMALL
      pen.fillText(`+${more}`, x + EDGE + MORE / 2, y + 5)
    }
  }

  private stamp(kind: Load | 'kitchen', { x, y }: Spot): void {
    if (x < -10 || y < -10 || x > this.size.w + 10 || y > this.size.h + 10) return
    let sprite = this.sprites.get(kind)
    if (!sprite) this.sprites.set(kind, (sprite = this.sprite(kind)))
    this.pen.drawImage(sprite, x - 10, y - 10, 20, 20)
  }

  /** One picture for each shape. The shapes are those of ui/shapes.tsx, "CityMark". */
  private sprite(kind: Load | 'kitchen'): HTMLCanvasElement {
    const out = document.createElement('canvas')
    out.width = out.height = 20 * this.scale
    const pen = out.getContext('2d')
    if (!pen) return out
    pen.scale(this.scale, this.scale)
    pen.translate(10, 10)
    const { ink, white } = this.color
    pen.strokeStyle = ink
    const circle = (r: number, from = 0, to = 2 * Math.PI) => {
      pen.beginPath()
      pen.arc(0, 0, r, from, to)
    }
    if (kind === 'kitchen') {
      pen.lineWidth = 2
      pen.fillStyle = white
      pen.fillRect(-4.5, -4.5, 9, 9)
      pen.strokeRect(-4.5, -4.5, 9, 9)
    } else if (kind === 'offline') {
      pen.lineWidth = 3
      pen.lineCap = 'round'
      pen.beginPath()
      pen.moveTo(-5, -5)
      pen.lineTo(5, 5)
      pen.moveTo(5, -5)
      pen.lineTo(-5, 5)
      pen.stroke()
    } else if (kind === 'full') {
      circle(7.2)
      pen.fillStyle = ink
      pen.fill()
    } else {
      circle(6)
      pen.fillStyle = white
      pen.fill()
      if (kind === 'some') {
        circle(6, Math.PI / 2, Math.PI * 1.5)
        pen.fillStyle = ink
        pen.fill()
      }
      circle(6)
      pen.lineWidth = 2.5
      pen.stroke()
    }
    return out
  }

  private block(): void {
    const { w, h } = this.size
    // The buttons and the line about where the map is from.
    const buttons = this.look.movable ? [{ x: w - 56, y: 12, w: 44, h: 148 }] : []
    this.ground.block([...this.look.covered, ...buttons, { x: 0, y: h - 24, w, h: 24 }])
  }
}

const BIG = '700 17px "Anek Latin", sans-serif'
const SMALL = '500 14px "Anek Latin", sans-serif'

function placeOf(rider: Moving, now: number): World {
  if (rider.from === rider.to) return rider.to
  const part = partOf(rider.start, now)
  return { x: rider.from.x + (rider.to.x - rider.from.x) * part, y: rider.from.y + (rider.to.y - rider.from.y) * part }
}

function cellBox(cell: Point, spot: (p: World) => Spot): Box {
  const [north, south] = [cell.lat + CELL / 2, cell.lat - CELL / 2]
  const half = widthAt(cell.lat) / 2
  const a = spot(world({ lat: north, lng: cell.lng - half }))
  const b = spot(world({ lat: south, lng: cell.lng + half }))
  return { x: a.x, y: a.y, w: b.x - a.x, h: b.y - a.y }
}
