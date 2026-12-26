import { ApiError, call } from '../api/client'
import { openOrders } from '../api/lists'
import { follow as followStream, type Following } from '../api/stream'
import type { Offer, Order, OrderList, TrackEvent } from '../api/types'
import { serverNow } from '../lib/clock'
import { every } from '../lib/ticker'
import { remember, type Seen } from '../map/trail'
import type { Delays, OpsRiders, Surge } from '../ops/view'
import { close, next, NOTHING, type OnScreen, read as readNews, ROUNDING, timeIsUp } from '../rider/offer'
import { tell } from '../rider/played'
import { apply, finished } from '../tracking/view'
import { placeOf, posted, RIDE, save, type Session } from './session'
import { type Action, newest, type Role, type Stage, stageOf, turnOf, type Turn } from './stage'

// Makes the calls that the four apps would make, moves the riders, and presses the
// buttons when "Play it for me" is on. The page only shows its state.

const PING = 5000
const BOARD = 3000
const OFFERS = 1000
const OPS = 5000
/** Nobody has pressed anything for this long, so probably nobody is there. */
export const IDLE = 15 * 60_000
/** Nothing but failures for this long is no accident. */
const CUT = 4000
/** How long somebody would take before pressing. For the rides, after they arrive. */
export const PAUSE: Record<Action, number> = { pay: 5000, ready: 10_000, accept: 3000, pickUp: 4000, deliver: 4000 }

export interface State {
  /** The customer's order, from the stream. */
  order: Order | null
  /** The restaurant's, from its list. */
  board: Order | null
  offer: { offer: Offer; rider: number } | null
  lost: Session['lost']
  /** Whose order it is, as an index of the riders. */
  chosen: number | null
  /** The way of the rider as the customer has seen it. */
  trail: Seen[]
  /** When the riders last sent a position, on the server's clock. */
  sent: number | null
  /** When the riders' last answer came. */
  heard: number | null
  ops: { waiting: Order[]; riders: OpsRiders | null; delays: Delays | null; surge: Surge | null } | null
  /** The last call of each column that changed something, or without one the last call. */
  calls: Record<Role, string | null>
  busy: Action | null
  playing: boolean
  cut: boolean
  asleep: boolean
  /** The server no longer knows these accounts. */
  over: boolean
}

const EMPTY: State = {
  order: null, board: null, offer: null, lost: null, chosen: null, trail: [], sent: null, heard: null, ops: null,
  calls: { customer: null, restaurant: null, rider: null, ops: null }, busy: null, playing: false, cut: false, asleep: false, over: false,
}

type Job = 'pings' | 'board' | 'offers' | 'ops'
const EVERY: Record<Job, number> = { pings: PING, board: BOARD, offers: OFFERS, ops: OPS }

export class Demo {
  readonly session: Session
  private state: State
  private readonly listeners = new Set<() => void>()
  private readonly last: Record<Job, number> = { pings: 0, board: 0, offers: 0, ops: 0 }
  private readonly under = new Set<Job>()
  private screen: OnScreen = NOTHING
  private stream: Following | null = null
  private readonly early: TrackEvent[] = []
  private stopTicks: (() => void) | null = null
  /** The first failure since the last answer. */
  private failing: number | null = null
  private stage: Stage | null = null
  /** When this turn began, and when the player was switched on. */
  private begun = 0
  private wound = 0

  constructor(session: Session) {
    this.session = session
    this.state = { ...EMPTY, playing: session.playing, lost: session.lost, calls: { ...EMPTY.calls, ...session.posted } }
  }

  readonly subscribe = (f: () => void): (() => void) => {
    this.listeners.add(f)
    return () => this.listeners.delete(f)
  }
  readonly get = (): State => this.state

  get turn(): Turn | null {
    const { order, board, offer, chosen } = this.state
    const now = newest(order, board)
    return now && turnOf(now, offer !== null && !timeIsUp(offer.offer, serverNow()), chosen !== null)
  }

  run(): void {
    if (this.stopTicks) return
    this.stopTicks = every(1000, () => this.tick(Date.now()))
    this.follow()
    this.tick(Date.now())
  }

  stop(): void {
    this.stopTicks?.()
    this.stopTicks = null
    this.stream?.stop()
    this.stream = null
  }

  /** The visitor presses the button whose turn it is, and is in charge again. */
  press(): void {
    this.setPlaying(false)
    void this.act()
  }

  play(on: boolean): void {
    this.wound = Date.now()
    this.setPlaying(on)
  }

  /** After a break, or when the server didn't answer. */
  wake(): void {
    this.session.active = Date.now()
    this.hurry('pings', 'board', 'offers', 'ops')
    this.set({ asleep: false })
    if (this.stream) this.stream.retry()
    else if (this.stopTicks) this.follow()
    this.tick(Date.now())
  }

  tick(now: number): void {
    const { state, session } = this
    if (state.asleep || state.over) return
    if (now - session.active > IDLE) {
      this.stream?.stop()
      this.stream = null
      this.set({ asleep: true })
      return
    }
    const order = newest(state.order, state.board)
    this.job('pings', now, () => this.ping())
    this.job('board', now, () => this.readBoard())
    this.job('ops', now, () => this.readOps())
    if (order?.status === 'READY' && order.rider_id === null) this.job('offers', now, () => this.readOffers())
    if (state.playing && this.dueAt() <= now) void this.act()
  }

  // What the page shows.

  private set(change: Partial<State>): void {
    this.state = { ...this.state, ...change }
    for (const f of this.listeners) f()
  }

  /** Not after stop: then the demo may be forgotten already. */
  private keep(): void {
    if (this.stopTicks) save(this.session)
  }

  private setPlaying(on: boolean): void {
    this.session.active = Date.now()
    this.session.playing = on
    this.keep()
    this.set({ playing: on })
  }

  /** Asking and positions come every few seconds, so they never cover a call that changed something. */
  private say(role: Role, line: string, changing = false): void {
    const { session } = this
    if (changing) {
      session.posted[role] = line
      this.keep()
    } else if (session.posted[role]) return
    this.set({ calls: { ...this.state.calls, [role]: line } })
  }

  /** One of the two orders is new. */
  private changed(change: Partial<State>): void {
    this.set(change)
    const { state, session } = this
    const order = newest(state.order, state.board)
    if (!order) return
    const index = session.riders.findIndex((r) => r.id === order.rider_id)
    const chosen = index < 0 ? null : index
    if (chosen !== state.chosen) this.set({ chosen })
    const stage = stageOf(order)
    if (stage === this.stage) return
    const first = this.stage === null // a reload is no news
    this.stage = stage
    const now = Date.now()
    this.begun = now
    if (!first) session.active = now
    this.setOff(stage, chosen, now)
    if (stage > 2) {
      this.screen = NOTHING
      session.lost = null
      this.set({ offer: null, lost: null })
    }
    this.keep()
    this.hurry('board', 'ops', 'offers', 'pings')
  }

  /** The rider rides from wherever they are, also when somebody was faster than them. */
  private setOff(stage: Stage, chosen: number | null, now: number): void {
    const { session } = this
    const goal = stage === 3 ? 'pickup' : stage === 4 ? 'dropoff' : null
    if (session.ride && session.ride.goal === goal && session.ride.rider === chosen) return
    if (session.ride) {
      const rider = session.riders[session.ride.rider]
      if (rider) rider.at = placeOf(session, session.ride.rider, now)
      session.ride = null
    }
    const rider = chosen === null ? undefined : session.riders[chosen]
    if (goal && rider && chosen !== null) session.ride = { rider: chosen, goal, from: rider.at, since: now }
  }

  // The calls.

  private hurry(...jobs: Job[]): void {
    for (const job of jobs) this.last[job] = 0
  }

  private job(name: Job, now: number, work: () => Promise<void>): void {
    if (this.under.has(name) || now - this.last[name] < EVERY[name]) return
    this.last[name] = now
    this.under.add(name)
    // Whatever failed is counted in ask, and the next round tries again.
    work().catch(() => undefined).finally(() => this.under.delete(name))
  }

  private async ask<T>(role: Role, method: 'GET' | 'POST', path: string, token: string, body?: unknown): Promise<T> {
    const changing = method === 'POST' && !path.endsWith('/location')
    const said = (end: string) => this.say(role, changing ? posted(path, end, body) : `${method} ${shorten(path)} · ${end}`, changing)
    try {
      const answer = await call<T>(method, path, { token, body, onStatus: (status) => said(String(status)) })
      this.answered(true)
      return answer
    } catch (e) {
      const status = e instanceof ApiError ? e.status : 0
      if (status === 0) said('no answer')
      // 503 is the location store. The rest of the server works without it.
      this.answered((status > 0 && status < 500) || status === 503)
      if (status === 401 || status === 404) await this.check(status)
      throw e
    }
  }

  private answered(yes: boolean): void {
    this.failing = yes ? null : (this.failing ?? Date.now())
    const cut = this.failing !== null && Date.now() - this.failing >= CUT
    if (cut !== this.state.cut) this.set({ cut })
  }

  /** An offer can be gone. When the order is, the server has a new database or key. */
  private async check(status: number): Promise<void> {
    let gone = status === 401
    if (!gone) {
      await call('GET', `/api/orders/${this.session.order}`, { token: this.session.customer }).catch((e: unknown) => {
        gone = e instanceof ApiError && (e.status === 404 || e.status === 401)
      })
    }
    if (gone) this.set({ over: true })
  }

  private follow(): void {
    const { order, customer } = this.session
    this.stream?.stop()
    void this.ask<Order>('customer', 'GET', `/api/orders/${order}`, customer).then((read) => {
      if (!this.state.order) this.changed({ order: read })
      this.early.splice(0).forEach((event) => this.hear(event))
    }, () => {
      // Asleep, nothing else asks, so nobody would find out that the server is gone.
      if (this.state.asleep && !this.state.order) this.set({ cut: true })
    })
    this.stream = followStream<TrackEvent>({
      path: `/api/orders/${order}/track`,
      token: customer,
      onEvent: (event) => {
        this.hear(event)
        return finished(event)
      },
      onChange: () => undefined,
      onRefused: () => undefined, // the other calls find out why
    })
  }

  private hear(event: TrackEvent): void {
    const { state } = this
    const old = state.order ?? state.board
    this.say('customer', `GET …/track · ${event.type}${event.type === 'status' ? ` ${event.status}` : ''}`)
    if (!old) {
      this.early.push(event) // the stream was faster than the order
      return
    }
    const { lat, lng, updated_at } = event.rider ?? {}
    const trail = lat != null && lng != null && updated_at ? remember(state.trail, { lat, lng, t: Date.parse(updated_at) }) : state.trail
    this.changed({ order: apply(old, event), trail })
  }

  private async ping(): Promise<void> {
    const { session } = this
    const now = Date.now()
    const t = serverNow()
    await Promise.all(session.riders.map(async (rider, i) => {
      const at = placeOf(session, i, now)
      await this.ask('rider', 'POST', `/api/riders/${rider.id}/location`, rider.token, at)
      tell(rider.id, { ...at, t })
    }))
    this.set({ sent: t, heard: t })
  }

  private async readBoard(): Promise<void> {
    const { session, state } = this
    const before = state.board
    const { orders } = await this.ask<OrderList>('restaurant', 'GET', '/api/orders', session.restaurant)
    const board = orders.find((o) => o.id === session.order) as Order | undefined
    if (!board) return
    // No event says how it was paid, and whose rider it is only comes with a position.
    const { order } = this.state
    this.changed({
      board,
      ...(order && { order: { ...order, payment_status: board.payment_status, rider_id: order.rider_id ?? board.rider_id } }),
    })
    const waits = (o: Order | null) => o?.status === 'PLACED' && o.payment_status !== 'PENDING'
    // AUTO_ACCEPT_ON_PAYMENT is off here, and it is no step of the demo.
    if (waits(before) && waits(board)) {
      await this.ask('restaurant', 'POST', `/api/orders/${session.order}/status`, session.restaurant, { status: 'ACCEPTED' })
      this.hurry('board')
    }
  }

  /** The server chooses the rider, so ask for the offers of all of them. */
  private async readOffers(): Promise<void> {
    const { session } = this
    const lists = await Promise.all(session.riders.map((r) => this.ask<{ offers: Offer[] }>('rider', 'GET', `/api/riders/${r.id}/offers`, r.token)))
    const offers = lists.flatMap((list) => list.offers).filter((o) => o.order_id === session.order)
    // It may be gone because somebody has accepted it in another tab.
    if (this.screen.offer && !offers.some((o) => o.offer_id === this.screen.offer?.offer_id)) await this.readBoard()
    if (this.state.busy === 'accept' || this.stage !== 2) return
    const before = this.screen.offer
    this.screen = next(this.screen, offers, [], serverNow())
    const { offer } = this.screen
    if (before && before.offer_id !== offer?.offer_id) this.lose(before)
    if (offer && offer.offer_id !== before?.offer_id) this.begun = Date.now()
    this.set({ heard: serverNow(), offer: offer && { offer, rider: lists.findIndex((l) => l.offers.some((o) => o.offer_id === offer.offer_id)) } })
  }

  private lose(offer: Offer): void {
    const how = Date.parse(offer.expires_at) - serverNow() <= ROUNDING ? 'missed' : 'takenBack'
    this.screen = readNews(this.screen)
    this.session.lost = { how, at: how === 'missed' ? Date.parse(offer.expires_at) : serverNow() }
    this.keep()
    this.set({ lost: this.session.lost })
  }

  private async readOps(): Promise<void> {
    const { viewer: token } = this.session
    const [orders, riders, delays, surge] = await Promise.allSettled([
      openOrders(token, AbortSignal.timeout(15_000), {
        recent: true, status: 'READY',
        onStatus: (status) => this.say('ops', `GET /api/orders · ${status}`),
      }),
      this.ask<OpsRiders>('ops', 'GET', '/api/ops/riders', token),
      this.ask<Delays>('ops', 'GET', '/api/ops/delays?recent=true&limit=1', token),
      this.ask<Surge>('ops', 'GET', '/api/ops/surge', token),
    ])
    const old = this.state.ops
    const { board } = this.state
    // This demo's own order first, and as its own column says it.
    const others = orders.status === 'fulfilled' ? orders.value.orders.filter((o) => o.id !== this.session.order) : (old?.waiting.filter((o) => o.id !== board?.id) ?? [])
    this.set({
      ops: {
        waiting: others.filter((o) => o.rider_id === null),
        // 503 is the location store: then nobody knows. Without any answer, the last one stays.
        riders: riders.status === 'fulfilled' ? riders.value : riders.reason instanceof ApiError && riders.reason.status === 503 ? null : (old?.riders ?? null),
        delays: delays.status === 'fulfilled' ? delays.value : (old?.delays ?? null),
        surge: surge.status === 'fulfilled' ? surge.value : (old?.surge ?? null),
      },
    })
  }

  // The buttons.

  private dueAt(): number {
    const { turn, session } = this
    if (!turn) return Infinity
    const from = session.ride && turn.role === 'rider' && turn.action !== 'accept' ? session.ride.since + RIDE[session.ride.goal] : this.begun
    return Math.max(from + PAUSE[turn.action], this.wound + 1000)
  }

  private async act(): Promise<void> {
    const { turn, session, state } = this
    if (!turn || state.busy) return
    this.set({ busy: turn.action })
    const rider = session.riders[state.chosen ?? state.offer?.rider ?? 0]
    const status = (role: Role, token: string, to: Order['status']) => this.ask(role, 'POST', `/api/orders/${session.order}/status`, token, { status: to })
    try {
      switch (turn.action) {
        case 'pay':
          await this.ask('customer', 'POST', '/api/payments/mock/pay', session.customer, { order_id: session.order })
          break
        case 'ready':
          await status('restaurant', session.restaurant, 'READY')
          break
        case 'accept':
          if (rider && state.offer) {
            await this.ask('rider', 'POST', `/api/riders/${rider.id}/offers/${state.offer.offer.offer_id}/accept`, rider.token)
            this.screen = close(this.screen, null)
          }
          break
        case 'pickUp':
          if (rider) await status('rider', rider.token, 'PICKED_UP')
          break
        case 'deliver':
          if (rider) await status('rider', rider.token, 'DELIVERED')
      }
    } catch (e) {
      const code = e instanceof ApiError ? e.status : 0
      if (turn.action === 'accept' && (code === 409 || code === 404) && state.offer) {
        // Too late. The next round looks for the offer that comes after it.
        this.lose(state.offer.offer)
        this.screen = close(this.screen, null)
        this.set({ offer: null })
      } else if (code === 0 || code >= 500) {
        this.failing = 0
        this.set({ cut: true })
      }
      // 409: another tab was faster.
    }
    await this.readBoard().catch(() => undefined)
    this.set({ busy: null })
  }
}

/** "…/offers": the part of an address that says what it does. */
export function shorten(path: string): string {
  const plain = (path.split('?')[0] ?? path).replace(/[0-9a-f]{8}-[0-9a-f-]{27}/g, '{id}')
  return /\{id\}\/.+/.test(plain) ? `…/${plain.split('/').at(-1) ?? ''}` : plain
}
