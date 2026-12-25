import { learnTime } from '../lib/clock'
import { type ApiError, errorOf } from './client'
import { EventParser } from './sse'

// EventSource can't send a header, so the token would have to be in the address, where
// logs and histories keep it. This is the same thing on top of fetch.

/** The server sends something every 15 s, if only a comment. */
export const SILENCE = 35_000
const FIRST_WAIT = 1000
const LONGEST_WAIT = 30_000
/** After these, asking again changes nothing. */
const FINAL = [400, 401, 403, 404]

/** How long to wait before try n (from 0) after a failure. Half of it is chance, so that
 *  everybody who lost the server doesn't come back in the same moment. */
export function backoff(n: number, random = Math.random): number {
  const most = Math.min(LONGEST_WAIT, FIRST_WAIT * 2 ** n)
  return most / 2 + (most / 2) * random()
}

export interface FollowOptions<T> {
  path: string
  token: string
  /** Returns true for the last event: then the stream is over, not broken. */
  onEvent: (data: T) => boolean
  /** The connection works, or it is gone. Called on changes only. */
  onChange: (up: boolean) => void
  /** The server will never let us in. */
  onRefused: (error: ApiError) => void
}

export interface Following {
  stop: () => void
  /** Try now instead of waiting. Does nothing while the connection works. */
  retry: () => void
}

/** Follows a stream until the last event or stop, through every interruption. */
export function follow<T>({ path, token, onEvent, onChange, onRefused }: FollowOptions<T>): Following {
  let done = false
  let up: boolean | null = null
  let failures = 0
  let attempt: AbortController | null = null
  let timer: ReturnType<typeof setTimeout> | undefined

  const change = (now: boolean) => {
    if (up !== now && !done) onChange(now)
    up = now
  }

  const stop = () => {
    done = true
    clearTimeout(timer)
    attempt?.abort()
    removeEventListener('online', retry)
    document.removeEventListener('visibilitychange', shown)
  }

  const later = (atLeast: number) => {
    if (done) return
    change(false)
    timer = setTimeout(() => void connect(), Math.max(atLeast, backoff(failures++)))
  }

  /** One connection, until it ends. Returns how long the server wants us to stay away. */
  const read = async (abort: AbortController): Promise<number> => {
    let watchdog: ReturnType<typeof setTimeout> | undefined
    const alive = () => {
      clearTimeout(watchdog)
      watchdog = setTimeout(() => abort.abort(), SILENCE)
    }
    try {
      alive()
      const res = await fetch(path, {
        cache: 'no-store',
        headers: { Accept: 'text/event-stream', Authorization: `Bearer ${token}` },
        signal: abort.signal,
      })
      learnTime(res.headers)
      if (!res.ok || !res.body) {
        const error = await errorOf(res)
        if (FINAL.includes(res.status)) {
          stop()
          onRefused(error)
        }
        return error.retryAfterMs ?? 0
      }
      const parser = new EventParser()
      const reader = res.body.getReader()
      for (;;) {
        const { done: ended, value } = await reader.read()
        if (ended) return 0
        alive()
        for (const { data } of parser.feed(value)) {
          failures = 0
          change(true)
          if (onEvent(JSON.parse(data) as T)) {
            stop()
            return 0
          }
          // onEvent may have called stop.
          if (abort.signal.aborted) return 0
        }
      }
    } catch {
      return 0 // the network, or our own abort
    } finally {
      clearTimeout(watchdog)
      abort.abort()
    }
  }

  const connect = async () => {
    clearTimeout(timer)
    timer = undefined
    const abort = new AbortController()
    attempt = abort
    const wait = await read(abort)
    if (attempt !== abort) return // retry has started another one
    attempt = null
    later(wait)
  }

  function retry() {
    if (done || up === true) return
    attempt?.abort()
    failures = 0
    void connect()
  }
  // A phone that wakes up should not sit out the rest of a long wait.
  function shown() {
    if (document.visibilityState === 'visible') retry()
  }

  addEventListener('online', retry)
  document.addEventListener('visibilitychange', shown)
  void connect()
  return { stop, retry }
}
