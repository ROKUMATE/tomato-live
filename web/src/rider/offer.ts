import type { Offer } from '../api/types'

// What happens to the offer on the screen. The server decides everything: this only
// follows its lists. now is always the server's time.

export const ANSWER_TIME = 30

/** An offer that is gone this shortly before its end ran out: our idea of the server's
 *  time is up to a second off, and the last list is up to a second old. */
export const ROUNDING = 1500

export interface OnScreen {
  offer: Offer | null
  /** Why the last one went away, until the rider has read it. */
  ended: 'missed' | 'takenBack' | null
  /** Offers that are over for this page, whatever an older list still says. */
  over: readonly string[]
}

export const NOTHING: OnScreen = { offer: null, ended: null, over: [] }

export const secondsLeft = (offer: Pick<Offer, 'expires_at'>, now: number): number =>
  Math.min(ANSWER_TIME, Math.max(0, Math.ceil((Date.parse(offer.expires_at) - now) / 1000)))

export const timeIsUp = (offer: Pick<Offer, 'expires_at'>, now: number): boolean => Date.parse(offer.expires_at) <= now

/** The rider has answered, or was told why they can't. */
export const close = (s: OnScreen, ended: OnScreen['ended']): OnScreen =>
  s.offer ? { offer: null, ended, over: [...s.over.slice(-20), s.offer.offer_id] } : s

export const read = (s: OnScreen): OnScreen => ({ ...s, ended: null })

/** A new list of the server's. mine are the orders that this rider has. */
export function next(s: OnScreen, offers: Offer[], mine: readonly string[], now: number): OnScreen {
  const open = offers.filter((o) => !s.over.includes(o.offer_id) && !timeIsUp(o, now))
  const { offer } = s
  if (offer) {
    const same = open.find((o) => o.offer_id === offer.offer_id)
    if (same) return same.expires_at === offer.expires_at ? s : { ...s, offer: same }
    // Accepted in another tab.
    if (mine.includes(offer.order_id)) return next(close(s, null), offers, mine, now)
    const missed = Date.parse(offer.expires_at) - now <= ROUNDING
    return next(close(s, missed ? 'missed' : 'takenBack'), offers, mine, now)
  }
  // A new offer is more important than the news about the last one.
  return open[0] ? { ...s, offer: open[0], ended: null } : s
}
