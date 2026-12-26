import type { Seen } from '../map/trail'

// The demo tells a rider's page in another tab where the rider is. Only this browser
// hears it, and there is no token in it.

const NAME = 'tomato.rider'

interface Heard extends Seen {
  id: string
}

let channel: BroadcastChannel | null = null

export function tell(id: string, seen: Seen): void {
  if (typeof BroadcastChannel === 'undefined') return
  channel ??= new BroadcastChannel(NAME)
  channel.postMessage({ id, ...seen } satisfies Heard)
}

export function hear(id: string, f: (seen: Seen) => void): () => void {
  if (typeof BroadcastChannel === 'undefined') return () => undefined
  const mine = new BroadcastChannel(NAME)
  mine.onmessage = (e: MessageEvent<Heard>) => {
    const { id: who, lat, lng, t } = e.data
    if (who === id) f({ lat, lng, t })
  }
  return () => mine.close()
}
