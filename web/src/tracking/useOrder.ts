import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { ApiError, call } from '../api/client'
import { follow, type Following } from '../api/stream'
import type { Order, TrackEvent } from '../api/types'
import { serverNow } from '../lib/clock'
import { remember, type Seen } from '../map/trail'
import { apply, finished } from './view'

/** The stream may be gone this long before we say so: most breaks are shorter. */
const PATIENCE = 10_000

export interface Followed {
  order: Order | undefined
  error: ApiError | null
  /** False while nothing new arrives. */
  connected: boolean
  /** When we last heard something, on the server's clock. */
  updated: number
  /** Where the rider was seen since this page is open. */
  trail: Seen[]
  reload: () => void
  reconnect: () => void
}

/** Reads the order once, and then follows it until it is delivered or cancelled. */
export function useOrder(id: string, token: string): Followed {
  const client = useQueryClient()
  const path = `/api/orders/${encodeURIComponent(id)}`
  const [refused, setRefused] = useState<ApiError | null>(null)
  const [streaming, setStreaming] = useState(true)
  const [heard, setHeard] = useState(0)
  const [trail, setTrail] = useState<Seen[]>([])
  const online = useOnline()
  const following = useRef<Following | null>(null)

  const query = useQuery<Order, ApiError>({
    queryKey: ['order', id],
    queryFn: ({ signal }) => call<Order>('GET', path, { token, signal }),
    retry: (count, error) => count < 2 && (error.status === 0 || error.status >= 500),
    retryDelay: 1000,
    staleTime: Infinity,
    networkMode: 'always',
  })
  const order = query.data
  const active = order !== undefined && !finished(order)

  useEffect(() => {
    if (!active) return
    const key = ['order', id]
    let patience: ReturnType<typeof setTimeout> | undefined
    // Two things that no event says: how it was paid, and what it goes together with.
    const readRest = () => {
      call<Order>('GET', path, { token }).then(
        ({ payment_status, batched_with }) => client.setQueryData<Order>(key, (old) => old && { ...old, payment_status, batched_with }),
        () => undefined, // the next event asks again
      )
    }
    const f = follow<TrackEvent>({
      path: `${path}/track`,
      token,
      onEvent: (event) => {
        client.setQueryData<Order>(key, (old) => old && apply(old, event))
        setHeard(serverNow())
        const { lat, lng, updated_at } = event.rider ?? {}
        if (lat != null && lng != null && updated_at) setTrail((old) => remember(old, { lat, lng, t: Date.parse(updated_at) }))
        // A payment that the restaurant still has to accept comes as nothing but a new ETA.
        if ((event.type !== 'location' && event.type !== 'eta') || event.status === 'PLACED') readRest()
        return finished(event)
      },
      onChange: (up) => {
        clearTimeout(patience)
        if (up) setStreaming(true)
        else patience = setTimeout(() => setStreaming(false), PATIENCE)
      },
      onRefused: setRefused,
    })
    following.current = f
    return () => {
      clearTimeout(patience)
      f.stop()
      following.current = null
    }
  }, [active, client, id, path, token])

  return {
    order,
    error: refused ?? (order ? null : query.error),
    connected: !active || (streaming && online),
    trail,
    updated: heard || query.dataUpdatedAt,
    reload: () => {
      setRefused(null)
      void query.refetch()
    },
    reconnect: () => following.current?.retry(),
  }
}

function useOnline(): boolean {
  const [online, setOnline] = useState(() => navigator.onLine)
  useEffect(() => {
    const read = () => setOnline(navigator.onLine)
    addEventListener('online', read)
    addEventListener('offline', read)
    return () => {
      removeEventListener('online', read)
      removeEventListener('offline', read)
    }
  }, [])
  return online
}
