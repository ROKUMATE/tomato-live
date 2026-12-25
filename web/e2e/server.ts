import { type APIRequestContext, expect } from '@playwright/test'
import type { Actors, Offer, Order, Point, Status } from '../src/api/types'

// A small restaurant, one rider and one customer on the real server, played by the test.

export class Trip {
  private readonly api: APIRequestContext
  readonly order: Order
  readonly customer: string
  private readonly restaurant: string
  private readonly rider: { id: string; token: string }

  private constructor(api: APIRequestContext, order: Order, actors: Actors) {
    this.api = api
    this.order = order
    this.customer = actors.customers[0]!.token
    this.restaurant = actors.restaurants[0]!.token
    this.rider = actors.riders[0]!
  }

  static async start(api: APIRequestContext): Promise<Trip> {
    const near = { lat: 12.9719, lng: 77.6412 }
    const actors = await post<Actors>(api, '/api/eval/actors', null, { riders: 1, restaurants: 1, customers: 1, near })
    const order = await post<Order>(api, '/api/orders', actors.customers[0]!.token, {
      restaurant_id: actors.restaurants[0]!.id, items: [{ menu_item_id: 'm1', quantity: 2 }], dropoff: { lat: 12.9852, lng: 77.6585 },
    })
    return new Trip(api, order, actors)
  }

  get url(): string {
    return `/orders/${this.order.id}#t=${this.customer}`
  }

  pay = () => post(this.api, '/api/payments/mock/pay', this.customer, { order_id: this.order.id })
  ready = () => this.move('READY', this.restaurant)
  pickUp = () => this.move('PICKED_UP', this.rider.token)
  deliver = () => this.move('DELIVERED', this.rider.token)

  ping = (at: Point) => post(this.api, `/api/riders/${this.rider.id}/location`, this.rider.token, at)

  async accept(): Promise<void> {
    let offer: Offer | undefined
    await expect(async () => {
      const res = await this.api.get(`/api/riders/${this.rider.id}/offers`, { headers: bearer(this.rider.token) })
      offer = ((await res.json()) as { offers: Offer[] }).offers[0]
      expect(offer).toBeDefined()
    }).toPass({ timeout: 20_000 })
    await post(this.api, `/api/riders/${this.rider.id}/offers/${offer!.offer_id}/accept`, this.rider.token)
  }

  /** Everything up to PICKED_UP. */
  async underway(): Promise<void> {
    await this.pay()
    await this.ready()
    await this.ping(this.order.pickup)
    await this.accept()
    await this.pickUp()
  }

  private move = (status: Status, token: string) => post(this.api, `/api/orders/${this.order.id}/status`, token, { status })
}

const bearer = (token: string) => ({ Authorization: `Bearer ${token}` })

export async function post<T>(api: APIRequestContext, path: string, token: string | null, data?: unknown): Promise<T> {
  const res = await api.post(path, { headers: { ...(token ? bearer(token) : {}), 'Idempotency-Key': crypto.randomUUID() }, data })
  expect(res.ok(), `${path}: ${res.status()} ${await res.text()}`).toBe(true)
  return (await res.json()) as T
}
