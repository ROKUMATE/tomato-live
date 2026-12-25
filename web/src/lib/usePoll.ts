import { useQuery } from '@tanstack/react-query'
import type { ApiError } from '../api/client'
import { onServer } from './clock'

export interface Polled<T> {
  /** The last good answer, also while the server doesn't answer. */
  data: T | undefined
  /** Why the last try failed. Null after a good answer. */
  error: ApiError | null
  /** When data came, by the server's clock. 0 before that. */
  at: number
  again: () => Promise<unknown>
}

interface Options {
  every: number
  /** Go on in a tab that nobody looks at. */
  hidden?: boolean
  enabled?: boolean
}

/** Asks again and again. The time runs from answer to answer, so a slow server is never
 *  asked twice at once. */
export function usePoll<T>(key: readonly unknown[], ask: (signal: AbortSignal) => Promise<T>, { every, hidden = false, enabled = true }: Options): Polled<T> {
  const query = useQuery<T, ApiError>({
    queryKey: key,
    queryFn: ({ signal }) => ask(signal),
    refetchInterval: every,
    refetchIntervalInBackground: hidden,
    refetchOnWindowFocus: true,
    staleTime: every,
    retry: false,
    networkMode: 'always',
    enabled,
  })
  return { data: query.data, error: query.error, at: query.dataUpdatedAt && onServer(query.dataUpdatedAt), again: query.refetch }
}
