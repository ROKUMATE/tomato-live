import { Map as MapLibre, type MapOptions, setWorkerUrl } from 'maplibre-gl'
import 'maplibre-gl/dist/maplibre-gl.css'
import workerUrl from 'maplibre-gl/dist/maplibre-gl-worker.mjs?worker&url'
import type { Box, Pin } from './place'
import { places } from './place'
import { BLOCK_SIZES, blockImage, blockImages, mapStyle, TILES } from './style'

// What every map stands on: MapLibre in our colours, and what happens without tiles.

setWorkerUrl(workerUrl)

/** Without tiles for this long, the page says so. */
const TILES_WAIT = 5000
/** How often to ask for the tiles again after that. */
const TILES_RETRY = 15_000

/** none: this browser can't draw maps. late: no tiles yet. */
export type Tiles = 'here' | 'late' | 'none'

export class Ground {
  readonly map: MapLibre
  private readonly onTiles: (tiles: Tiles) => void
  private hasTiles = false
  private timer: ReturnType<typeof setTimeout> | undefined

  /** Throws when the browser has no WebGL. */
  constructor(container: HTMLElement, options: Omit<MapOptions, 'container' | 'style'>, onTiles: (tiles: Tiles) => void) {
    this.onTiles = onTiles
    this.map = new MapLibre({ container, style: mapStyle(), interactive: false, attributionControl: false, fadeDuration: 0, ...options })
    for (const size of blockImages) {
      this.map.addImage(blockImage(size), { width: size, height: size, data: new Uint8Array(size * size * 4) })
    }
    // A tile that failed also counts as "loaded" for MapLibre, so look for a real one.
    this.map.on('sourcedata', (e) => {
      if (e.sourceId === 'tiles' && (e.tile as { state?: string } | undefined)?.state === 'loaded') this.tilesCame()
    })
    this.map.on('error', () => undefined) // the timer below decides
    this.timer = setTimeout(this.tilesLate, TILES_WAIT)
  }

  destroy(): void {
    clearTimeout(this.timer)
    this.map.remove()
  }

  /** Tells the names on the map where our own things are. */
  block(boxes: Box[]): void {
    const source = this.map.getSource('blocks')
    if (!source) return
    const features = boxes.flatMap(tiled).map(({ x, y, size }) => {
      const { lng, lat } = this.map.unproject([x, y])
      return { type: 'Feature' as const, properties: { image: blockImage(size) }, geometry: { type: 'Point' as const, coordinates: [lng, lat] } }
    })
    ;(source as unknown as { setData: (d: unknown) => void }).setData({ type: 'FeatureCollection', features })
  }

  private tilesCame(): void {
    clearTimeout(this.timer)
    if (this.hasTiles) return
    this.hasTiles = true
    this.onTiles('here')
  }

  private readonly tilesLate = (): void => {
    this.onTiles('late')
    // MapLibre doesn't ask again for a source that failed.
    const source = this.map.getSource('tiles')
    if (source) (source as unknown as { setUrl: (url: string) => void }).setUrl(TILES)
    this.timer = setTimeout(this.tilesLate, TILES_RETRY)
  }
}

/** What a pin and its plate cover. */
export function covered(pin: Pin | null, choice: number | null): Box[] {
  if (!pin) return []
  const plate = choice === null ? undefined : places(pin)[choice]
  return [{ x: pin.at.x - pin.half, y: pin.at.y - pin.half, w: 2 * pin.half, h: 2 * pin.half }, ...(plate ? [plate] : [])]
}

export function show(el: HTMLElement, visible: boolean): void {
  el.style.visibility = visible ? 'visible' : 'hidden'
}

/** Covers a box with squares, and returns their middles. */
function tiled({ x, y, w, h }: Box): { x: number; y: number; size: number }[] {
  const size = BLOCK_SIZES.find((s) => s <= Math.min(w, h)) ?? 16
  const steps = (from: number, length: number) => {
    const n = Math.max(1, Math.ceil(length / size))
    return Array.from({ length: n }, (_, i) => (n === 1 ? from + length / 2 : from + size / 2 + (i * (length - size)) / (n - 1)))
  }
  return steps(x, w).flatMap((cx) => steps(y, h).map((cy) => ({ x: cx, y: cy, size })))
}
