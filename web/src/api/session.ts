// The token of whoever uses this tab. sessionStorage, so it is gone with the tab and
// two tabs can be two people.
const KEY = 'tomato.token'
let kept: string | null = null // when the browser blocks storage

export function token(): string | null {
  try {
    return sessionStorage.getItem(KEY) ?? kept
  } catch {
    return kept
  }
}

export function signIn(value: string): void {
  kept = value
  setPlayed(false)
  setLinked(false)
  try {
    sessionStorage.setItem(KEY, value)
  } catch {
    // It lasts until the page is reloaded.
  }
}

export function signOut(): void {
  kept = null
  setPlayed(false)
  setLinked(false)
  try {
    sessionStorage.removeItem(KEY)
  } catch {
    // There was nothing to remove.
  }
}

export type Role = 'customer' | 'restaurant' | 'rider' | 'admin' | 'viewer'

/** Who a token belongs to. Only to choose what to show: the server checks every call. */
export function whoIs(value: string): { id: string; role: Role } | null {
  try {
    const claims = JSON.parse(atob((value.split('.')[1] ?? '').replaceAll('-', '+').replaceAll('_', '/'))) as { sub?: unknown; role?: unknown }
    return typeof claims.sub === 'string' && typeof claims.role === 'string' ? { id: claims.sub, role: claims.role as Role } : null
  } catch {
    return null
  }
}

// A rider's page that the demo has opened. The demo sends the positions, so that page
// must never ask for the browser's.
const PLAYED = 'tomato.played'

export function isPlayed(): boolean {
  try {
    return sessionStorage.getItem(PLAYED) !== null
  } catch {
    return false
  }
}

function setPlayed(yes: boolean): void {
  try {
    if (yes) sessionStorage.setItem(PLAYED, '1')
    else sessionStorage.removeItem(PLAYED)
  } catch {
    // Then it asks before it uses a position, as for everybody.
  }
}

// Signed in by somebody's link, not by a password and not by the demo. Whoever made the
// link has that account too, so the rider's page says so before it asks for a position.
const LINKED = 'tomato.linked'
let linked = false // when the browser blocks storage

export function isLinked(): boolean {
  try {
    return linked || sessionStorage.getItem(LINKED) !== null
  } catch {
    return linked
  }
}

function setLinked(yes: boolean): void {
  linked = yes
  try {
    if (yes) sessionStorage.setItem(LINKED, '1')
    else sessionStorage.removeItem(LINKED)
  } catch {
    // It is known until the page is reloaded, and so is the token.
  }
}

/** Which rider said yes to sharing their position in this tab: see usePosition. */
export const SHARING = 'tomato.sharing'

/** The address of a page for somebody. The fragment stays in the browser. */
export const pageFor = (path: string, value: string, played = false): string => `${path}#t=${value}${played ? '&by=demo' : ''}`

/**
 * Takes the token out of /orders/{id}#t=… and out of the address, before anything can
 * copy it. A fragment never leaves the browser, so no log has it either.
 */
export function takeTokenFromAddress(): boolean {
  const fragment = new URLSearchParams(location.hash.slice(1))
  const value = fragment.get('t')
  if (value === null) return false
  history.replaceState(history.state, '', location.pathname + location.search)
  if (value === '') return false
  signIn(value)
  setPlayed(fragment.get('by') === 'demo')
  // When the browser blocks storage, a page of the demo asks for a position as well.
  const link = !isPlayed()
  setLinked(link)
  if (link) {
    try {
      sessionStorage.removeItem(SHARING) // that yes was not given to whoever made this link
    } catch {
      // Then nothing remembers it.
    }
  }
  return true
}
