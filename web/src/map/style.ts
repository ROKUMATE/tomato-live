import type { DataDrivenPropertyValueSpecification, FilterSpecification, StyleSpecification } from 'maplibre-gl'

// The map of DESIGN.md: which layers, in which colours. The colours come from
// theme.css, so there is one place for them.

export const TILES = 'https://tiles.openfreemap.org/planet'

/** Icons that nobody sees, in these sizes. Names don't go where one of them is. */
export const BLOCK_SIZES = [128, 64, 32, 16] as const
const ROAD_BLOCK = 10

export const blockImage = (size: number): string => `block-${size}`
export const blockImages: number[] = [...BLOCK_SIZES, ROAD_BLOCK]

const BIG: FilterSpecification = ['all', ['in', ['get', 'class'], ['literal', ['motorway', 'trunk', 'primary']]], ['!=', ['get', 'ramp'], 1]]

const width = (...stops: number[]): DataDrivenPropertyValueSpecification<number> =>
  ['interpolate', ['exponential', 1.5], ['zoom'], ...stops] as unknown as DataDrivenPropertyValueSpecification<number>

export function mapStyle(): StyleSpecification {
  const css = getComputedStyle(document.documentElement)
  const color = (name: string) => css.getPropertyValue(`--color-${name}`).trim()
  const round = { 'line-cap': 'round', 'line-join': 'round' } as const
  return {
    version: 8,
    // No glyphs and no sprite: MapLibre draws the names with our own font.
    sources: {
      tiles: { type: 'vector', url: TILES },
      blocks: { type: 'geojson', data: { type: 'FeatureCollection', features: [] } },
    },
    layers: [
      { id: 'land', type: 'background', paint: { 'background-color': color('land') } },
      { id: 'park', type: 'fill', source: 'tiles', 'source-layer': 'park', minzoom: 10, paint: { 'fill-color': color('park') } },
      {
        id: 'green', type: 'fill', source: 'tiles', 'source-layer': 'landcover', minzoom: 10,
        filter: ['in', ['get', 'class'], ['literal', ['wood', 'grass']]],
        paint: { 'fill-color': color('park') },
      },
      { id: 'water', type: 'fill', source: 'tiles', 'source-layer': 'water', paint: { 'fill-color': color('water') } },
      {
        id: 'road-small', type: 'line', source: 'tiles', 'source-layer': 'transportation', minzoom: 11,
        filter: ['in', ['get', 'class'], ['literal', ['secondary', 'tertiary']]],
        layout: round,
        paint: { 'line-color': color('road-small'), 'line-width': width(11, 1.5, 13, 4, 16, 14) },
      },
      {
        id: 'road-big', type: 'line', source: 'tiles', 'source-layer': 'transportation', minzoom: 8,
        filter: BIG,
        layout: round,
        paint: { 'line-color': color('white'), 'line-width': width(9, 1.2, 11, 3, 13, 7, 16, 20) },
      },
      {
        id: 'place', type: 'symbol', source: 'tiles', 'source-layer': 'place', minzoom: 11,
        filter: ['in', ['get', 'class'], ['literal', ['suburb', 'quarter', 'neighbourhood', 'town']]],
        layout: {
          'text-field': ['coalesce', ['get', 'name:en'], ['get', 'name:latin'], ['get', 'name']],
          // MapLibre takes the weight from the first name, and the letters from the second.
          'text-font': ['Anek Latin Medium', 'Anek Latin'],
          'text-size': 15,
          'text-max-width': 7,
          'text-padding': 14,
          'text-variable-anchor': ['center', 'left', 'right', 'top', 'bottom'],
          'text-radial-offset': 1.2,
          'symbol-sort-key': ['get', 'rank'],
        },
        paint: { 'text-color': color('ink-soft'), 'text-halo-color': color('land'), 'text-halo-width': 2.5 },
      },
      // Above the names, so MapLibre places these first and the names find them there.
      {
        id: 'road-blocks', type: 'symbol', source: 'tiles', 'source-layer': 'transportation', minzoom: 11,
        filter: BIG,
        layout: { 'symbol-placement': 'line', 'symbol-spacing': 12, 'icon-image': blockImage(ROAD_BLOCK), 'icon-allow-overlap': true, 'icon-padding': 0 },
      },
      {
        id: 'blocks', type: 'symbol', source: 'blocks',
        layout: { 'icon-image': ['get', 'image'], 'icon-allow-overlap': true, 'icon-padding': 0 },
      },
    ],
  }
}
