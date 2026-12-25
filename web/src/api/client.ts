import { learnTime } from '../lib/clock'
import type { ApiErrorBody } from './types'

/** Every way in which a request can fail. status is 0 when there was no answer. */
export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly requestId: string | null
  /** How long the server wants us to wait. */
  readonly retryAfterMs: number | null

  constructor(status: number, code: string, message: string, requestId: string | null = null, retryAfterMs: number | null = null) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.requestId = requestId
    this.retryAfterMs = retryAfterMs
  }
}

/** Turns an answer that is not 2xx into an error. */
export async function errorOf(res: Response): Promise<ApiError> {
  const seconds = Number(res.headers.get('Retry-After') ?? NaN)
  const wait = Number.isFinite(seconds) ? seconds * 1000 : null
  let e: Partial<ApiErrorBody['error']> = {}
  try {
    e = ((await res.json()) as Partial<ApiErrorBody>).error ?? {}
  } catch {
    // Not from our server, but from a proxy in front of it.
  }
  return new ApiError(res.status, e.code ?? 'NO_CODE', e.message ?? res.statusText, e.request_id ?? res.headers.get('X-Request-ID'), wait)
}

export interface CallOptions {
  token?: string | null
  body?: unknown
  headers?: Record<string, string>
  signal?: AbortSignal
  /** Told the status of the answer, good or bad. */
  onStatus?: (status: number) => void
}

const TIMEOUT = 15_000

export async function call<T>(method: 'GET' | 'POST', path: string, { token, body, headers, signal, onStatus }: CallOptions = {}): Promise<T> {
  const timeout = AbortSignal.timeout(TIMEOUT)
  let res: Response
  try {
    res = await fetch(path, {
      method,
      cache: 'no-store',
      headers: {
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
        ...(body === undefined ? {} : { 'Content-Type': 'application/json' }),
        ...headers,
      },
      ...(body === undefined ? {} : { body: JSON.stringify(body) }),
      signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
    })
  } catch (cause) {
    if (signal?.aborted) throw cause
    throw new ApiError(0, 'NO_ANSWER', 'The server does not answer')
  }
  learnTime(res.headers)
  onStatus?.(res.status)
  if (!res.ok) throw await errorOf(res)
  return (await res.json()) as T
}
