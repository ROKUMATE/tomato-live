import { call } from '../api/client'

interface Restaurants {
  restaurants: { id: string; name: string }[]
  next_cursor: string | null
}

const PAGES = 5

/** The restaurant's own name, for a board without orders. There is no route for one
 *  restaurant, only the list with the newest first. Null when it isn't near the top. */
export async function nameOf(id: string, token: string, signal: AbortSignal): Promise<string | null> {
  let cursor: string | null = null
  for (let page = 0; page < PAGES; page++) {
    const path: string = `/api/restaurants?limit=100${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ''}`
    const list: Restaurants = await call<Restaurants>('GET', path, { token, signal })
    const own = list.restaurants.find((r) => r.id === id)
    if (own) return own.name
    cursor = list.next_cursor
    if (!cursor) return null
  }
  return null
}
