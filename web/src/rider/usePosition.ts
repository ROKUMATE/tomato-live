import { useCallback, useEffect, useRef, useState } from 'react'
import { ApiError, call } from '../api/client'
import type { Point } from '../api/types'
import { serverNow } from '../lib/clock'
import { every } from '../lib/ticker'
import { remember, type Seen } from '../map/trail'
import type { Me } from '../ui/Guard'
import { hear } from './played'

// Where this rider is, and telling the server every 5 s. The browser is only asked for
// it after a tap on a page that says why. In a page that the demo has opened it is never
// asked: the demo sends the positions, and this only listens.

const PING = 5000
/** Said yes in this tab, so a reload doesn't explain it all again. */
const SHARED = 'tomato.sharing'

/** ask: nobody has tapped yet. denied: the browser gives no position. */
export type Sharing = 'ask' | 'on' | 'denied'

export interface Position {
  sharing: Sharing
  trail: Seen[]
  /** When the server took the last position, by its own clock. Null before the first. */
  sent: number | null
  /** The location store is down. */
  storeDown: boolean
  share: () => void
}

export function usePosition(me: Me, played: boolean): Position {
  const [sharing, setSharing] = useState<Sharing>(() => (played || saidYes() ? 'on' : 'ask'))
  const [trail, setTrail] = useState<Seen[]>([])
  const [sent, setSent] = useState<number | null>(null)
  const [storeDown, setStoreDown] = useState(false)
  const [tries, setTries] = useState(0)
  const here = useRef<Point | null>(null)
  const { id, token } = me

  useEffect(() => {
    if (!played) return
    return hear(id, (seen) => {
      setSent(seen.t)
      setTrail((old) => remember(old, seen))
    })
  }, [id, played])

  const send = useCallback(async () => {
    const at = here.current
    if (!at) return
    try {
      await call('POST', `/api/riders/${id}/location`, { token, body: at })
      const t = serverNow()
      setSent(t)
      setStoreDown(false)
      setTrail((old) => remember(old, { ...at, t }))
    } catch (e) {
      setStoreDown(e instanceof ApiError && e.code === 'LOCATION_STORE_UNAVAILABLE')
    }
  }, [id, token])

  const on = !played && sharing === 'on'
  useEffect(() => {
    if (!on) return
    if (!('geolocation' in navigator)) {
      const timer = setTimeout(() => setSharing('denied'))
      return () => clearTimeout(timer)
    }
    const watch = navigator.geolocation.watchPosition(
      ({ coords }) => {
        const first = !here.current
        here.current = { lat: coords.latitude, lng: coords.longitude }
        if (first) void send()
      },
      (e) => {
        // Without any position so far there is nothing to wait for. Later, a tunnel is no
        // reason to give up. But an old position must not keep the rider online.
        if (e.code === e.PERMISSION_DENIED || !here.current) {
          sayYes(false)
          setSharing('denied')
        }
        here.current = null
      },
      { enableHighAccuracy: true, maximumAge: PING, timeout: 20_000 },
    )
    const stop = every(PING, () => void send())
    return () => {
      stop()
      navigator.geolocation.clearWatch(watch)
      here.current = null
    }
  }, [on, send, tries])

  const share = useCallback(() => {
    sayYes(true)
    setSharing('on')
    setTries((n) => n + 1) // asks the browser anew
  }, [])
  return { sharing, trail, sent, storeDown, share }
}

function saidYes(): boolean {
  try {
    return sessionStorage.getItem(SHARED) !== null
  } catch {
    return false
  }
}

function sayYes(yes: boolean): void {
  try {
    if (yes) sessionStorage.setItem(SHARED, '1')
    else sessionStorage.removeItem(SHARED)
  } catch {
    // Then it is explained again after a reload.
  }
}
