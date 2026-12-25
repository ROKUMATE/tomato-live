import type { Point } from '../api/types'
import type { Box } from './place'

// The grid of internal/surge/grid.go: rows of 0.009 degrees, each cut into cells about as
// wide as they are high. The API gives the middle of a cell.

export const CELL = 0.009

/** How wide a cell is, in degrees. */
export function widthAt(lat: number): number {
  const row = Math.floor(lat / CELL)
  return 360 / Math.max(3, Math.trunc((360 * Math.cos(((row + 0.5) * CELL * Math.PI) / 180)) / CELL))
}

export function holds(cell: Point, p: Point): boolean {
  return Math.abs(p.lat - cell.lat) <= CELL / 2 && Math.abs(p.lng - cell.lng) <= widthAt(cell.lat) / 2
}

/** Cells that touch along an edge are one area. */
export function areas<T extends Point>(cells: T[]): T[][] {
  const left = new Set(cells)
  const out: T[][] = []
  for (const first of cells) {
    if (!left.delete(first)) continue
    const area = [first]
    for (const cell of area) {
      for (const other of left) {
        if (!touch(cell, other)) continue
        left.delete(other)
        area.push(other)
      }
    }
    out.push(area)
  }
  return out
}

function touch(a: Point, b: Point): boolean {
  const rows = Math.round((a.lat - b.lat) / CELL)
  const wide = (widthAt(a.lat) + widthAt(b.lat)) / 2
  const apart = Math.abs(a.lng - b.lng)
  if (rows === 0) return apart < wide * 1.5
  return Math.abs(rows) === 1 && apart < wide * 0.99
}

export const around = (boxes: Box[]): Box => {
  const x = Math.min(...boxes.map((b) => b.x))
  const y = Math.min(...boxes.map((b) => b.y))
  return { x, y, w: Math.max(...boxes.map((b) => b.x + b.w)) - x, h: Math.max(...boxes.map((b) => b.y + b.h)) - y }
}
