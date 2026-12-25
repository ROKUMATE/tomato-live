import { useSyncExternalStore } from 'react'

/** Whether a media query is true now. */
export function useMedia(query: string): boolean {
  return useSyncExternalStore(
    (changed) => {
      const list = matchMedia(query)
      list.addEventListener('change', changed)
      return () => list.removeEventListener('change', changed)
    },
    () => matchMedia(query).matches,
  )
}

/** The desk breakpoint of theme.css. */
export const useDesk = (): boolean => useMedia('(min-width: 1024px)')
