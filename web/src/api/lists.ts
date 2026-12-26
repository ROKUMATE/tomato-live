import { call } from './client'
import type { Order, OrderList } from './types'

export interface AllOrders {
  orders: Order[]
  /** Open orders that ?recent=true left out. */
  leftovers: number
  /** False when there were more pages than we read. */
  complete: boolean
}

const PAGES = 10

interface Which {
  /** Without leftovers. */
  recent?: boolean
  status?: string
  onStatus?: (status: number) => void
}

/** Every open order of whoever asks, page by page. */
export async function openOrders(token: string, signal: AbortSignal, { recent = false, status = 'PLACED,ACCEPTED,READY,PICKED_UP', onStatus }: Which = {}): Promise<AllOrders> {
  const out: AllOrders = { orders: [], leftovers: 0, complete: true }
  let cursor: string | null = null
  for (let page = 0; page < PAGES; page++) {
    const query = new URLSearchParams({ status, limit: '100' })
    if (recent) query.set('recent', 'true')
    if (cursor) query.set('cursor', cursor)
    const list: OrderList = await call<OrderList>('GET', `/api/orders?${query.toString()}`, { token, signal, ...(onStatus && { onStatus }) })
    out.orders.push(...(list.orders as Order[]))
    out.leftovers = list.leftovers ?? 0
    cursor = list.next_cursor
    if (!cursor) return out
  }
  return { ...out, complete: false }
}
