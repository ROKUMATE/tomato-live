import { useSyncExternalStore } from 'react'

export type Page =
  | { name: 'home' | 'login' | 'demo' | 'rider' | 'restaurant' | 'ops' | 'nothing' }
  | { name: 'order'; id: string }

/** The pages that belong to one role. */
export type OwnPath = '/rider' | '/restaurant' | '/ops'

/** The same paths as pagePaths in internal/httpapi/pages.go. */
export function pageOf(path: string): Page {
  switch (path) {
    case '/':
      return { name: 'home' }
    case '/login':
      return { name: 'login' }
    case '/demo':
      return { name: 'demo' }
    case '/rider':
      return { name: 'rider' }
    case '/restaurant':
      return { name: 'restaurant' }
    case '/ops':
      return { name: 'ops' }
    default: {
      const id = /^\/orders\/([^/]+)$/.exec(path)?.[1]
      return id ? { name: 'order', id: decode(id) } : { name: 'nothing' }
    }
  }
}

function decode(s: string): string {
  try {
    return decodeURIComponent(s)
  } catch {
    return s
  }
}

const MOVED = 'tomato:moved'

/** Shows another of our pages without loading the document again. */
export function go(to: string, { replace = false } = {}): void {
  if (replace) history.replaceState(null, '', to)
  else history.pushState(null, '', to)
  scrollTo(0, 0)
  dispatchEvent(new Event(MOVED))
}

function subscribe(changed: () => void): () => void {
  addEventListener('popstate', changed)
  addEventListener(MOVED, changed)
  return () => {
    removeEventListener('popstate', changed)
    removeEventListener(MOVED, changed)
  }
}

export const usePath = (): string => useSyncExternalStore(subscribe, () => location.pathname)

/** Where to go after signing in. Only ever one of our own pages: the address of the
 *  login page can come from anybody. */
export function returnPath(search: string): string | null {
  const next = new URLSearchParams(search).get('next')
  if (next === null) return null
  let url: URL
  try {
    url = new URL(next, location.origin)
  } catch {
    return null
  }
  const page = pageOf(url.pathname).name
  if (url.origin !== location.origin || page === 'nothing' || page === 'login') return null
  return url.pathname
}

export const loginPath = (next: string): string => `/login?${new URLSearchParams({ next }).toString()}`
