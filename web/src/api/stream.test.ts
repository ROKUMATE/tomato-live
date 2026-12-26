import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ApiError } from './client'
import { EventParser } from './sse'
import { backoff, follow, SILENCE } from './stream'

const bytes = (s: string) => new TextEncoder().encode(s)

describe('the parser', () => {
  const text = ': ping\n\nevent: status\ndata: {"a":"नमस्ते"}\n\nevent: eta\r\ndata: 1\r\ndata: 2\r\n\r\ndata:x\rid: 7\r\rretry: 5\n\n'
  const want = [
    { event: 'status', data: '{"a":"नमस्ते"}' },
    { event: 'eta', data: '1\n2' },
    { event: 'message', data: 'x' },
  ]
  it('gives the same events for every way to split them', () => {
    const all = bytes(text)
    for (let size = 1; size <= all.length; size++) {
      const parser = new EventParser()
      const got = []
      for (let i = 0; i < all.length; i += size) got.push(...parser.feed(all.subarray(i, i + size)))
      expect(got, `pieces of ${size}`).toEqual(want)
    }
  })
  it('keeps an unfinished event to itself', () => {
    expect(new EventParser().feed(bytes('event: status\ndata: 1\n'))).toEqual([])
  })
})

it('waits longer each time, with chance, up to 30 s', () => {
  expect([0, 1, 2, 5, 40].map((n) => backoff(n, () => 1))).toEqual([1000, 2000, 4000, 30_000, 30_000])
  expect(backoff(3, () => 0)).toBe(4000)
})

/** A server that a test plays by hand. */
class Line {
  readonly calls: { path: string; init: RequestInit; send: (s: string) => void; end: () => void }[] = []
  answer: (() => Response) | null = null

  readonly fetch = (path: string, init: RequestInit): Promise<Response> => {
    let out!: ReadableStreamDefaultController<Uint8Array>
    const body = new ReadableStream<Uint8Array>({ start: (c) => void (out = c) })
    init.signal?.addEventListener('abort', () => {
      try {
        out.error(new DOMException('aborted', 'AbortError'))
      } catch {
        // It had ended.
      }
    })
    this.calls.push({ path, init, send: (s) => out.enqueue(bytes(s)), end: () => out.close() })
    return Promise.resolve(this.answer ? this.answer() : new Response(body, { headers: { 'Content-Type': 'text/event-stream' } }))
  }
  get last() {
    return this.calls.at(-1)!
  }
}

describe('following', () => {
  let line: Line
  let got: number[]
  let changes: boolean[]
  let refused: string[]
  const start = () =>
    follow<number>({
      path: '/api/orders/x/track', token: 'secret',
      onEvent: (n) => (got.push(n), n === 99),
      onChange: (up) => changes.push(up),
      onRefused: (e: ApiError) => refused.push(e.code),
    })
  const settle = () => vi.advanceTimersByTimeAsync(0)

  beforeEach(() => {
    vi.useFakeTimers()
    vi.spyOn(Math, 'random').mockReturnValue(1)
    line = new Line()
    ;[got, changes, refused] = [[], [], []]
    vi.stubGlobal('fetch', line.fetch)
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('sends the token in a header, never in the address', async () => {
    const f = start()
    await settle()
    expect(line.last.path).not.toContain('secret')
    expect(line.last.init.headers).toMatchObject({ Authorization: 'Bearer secret' })
    f.stop()
  })

  it('comes back after the connection ends, later each time, and starts over after an event', async () => {
    const f = start()
    line.last.send('data: 1\n\n')
    await settle()
    expect([got, changes]).toEqual([[1], [true]])
    line.last.end()
    await settle()
    expect(changes).toEqual([true, false])
    await vi.advanceTimersByTimeAsync(999)
    expect(line.calls).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(line.calls).toHaveLength(2)
    line.last.end()
    await vi.advanceTimersByTimeAsync(1999)
    expect(line.calls).toHaveLength(2)
    await vi.advanceTimersByTimeAsync(1)
    expect(line.calls).toHaveLength(3)
    line.last.send('data: 2\n\n')
    await settle()
    expect(changes).toEqual([true, false, true])
    line.last.end()
    await vi.advanceTimersByTimeAsync(1000)
    expect(line.calls).toHaveLength(4)
    f.stop()
  })

  it('gives up on a line that is silent for 35 s, but a heartbeat is enough', async () => {
    const f = start()
    line.last.send('data: 1\n\n')
    await vi.advanceTimersByTimeAsync(SILENCE - 1000)
    line.last.send(': ping\n\n')
    await vi.advanceTimersByTimeAsync(SILENCE - 1000)
    expect(changes).toEqual([true])
    await vi.advanceTimersByTimeAsync(1000)
    expect(changes).toEqual([true, false])
    await vi.advanceTimersByTimeAsync(1000)
    expect(line.calls).toHaveLength(2)
    f.stop()
  })

  it.each([[429, 'RATE_LIMITED'], [503, 'TOO_MANY_STREAMS_OPEN']])('waits as long as the server asks: %i', async (status, code) => {
    line.answer = () => new Response(JSON.stringify({ error: { code } }), { status, headers: { 'Retry-After': '20' } })
    const f = start()
    await vi.advanceTimersByTimeAsync(19_000)
    expect(line.calls).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(1000)
    expect(line.calls).toHaveLength(2)
    f.stop()
  })

  it.each([401, 403, 404])('does not ask again after a %i', async (status) => {
    line.answer = () => new Response('{"error":{"code":"NO"}}', { status })
    start()
    await vi.advanceTimersByTimeAsync(120_000)
    expect(line.calls).toHaveLength(1)
    expect(refused).toEqual(['NO'])
  })

  it('is over after the last event', async () => {
    start()
    line.last.send('data: 99\n\n')
    await vi.advanceTimersByTimeAsync(120_000)
    expect(line.calls).toHaveLength(1)
    expect(changes).toEqual([true])
  })

  it('tries at once when it is told to, or when the network is back', async () => {
    const f = start()
    line.last.end()
    await settle()
    f.retry()
    expect(line.calls).toHaveLength(2)
    line.last.end()
    await settle()
    dispatchEvent(new Event('online'))
    expect(line.calls).toHaveLength(3)
    line.last.send('data: 1\n\n')
    await settle()
    f.retry() // it works, so there is nothing to do
    expect(line.calls).toHaveLength(3)
    f.stop()
    await vi.advanceTimersByTimeAsync(120_000)
    expect(line.calls).toHaveLength(3)
  })
})
