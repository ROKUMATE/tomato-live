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
  try {
    sessionStorage.setItem(KEY, value)
  } catch {
    // It lasts until the page is reloaded.
  }
}

export function signOut(): void {
  kept = null
  try {
    sessionStorage.removeItem(KEY)
  } catch {
    // There was nothing to remove.
  }
}

/**
 * Takes the token out of /orders/{id}#t=… and out of the address, before anything can
 * copy it. A fragment never leaves the browser, so no log has it either.
 */
export function takeTokenFromAddress(): boolean {
  const value = new URLSearchParams(location.hash.slice(1)).get('t')
  if (value === null) return false
  history.replaceState(history.state, '', location.pathname + location.search)
  if (value === '') return false
  signIn(value)
  return true
}
