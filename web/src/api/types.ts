import type { components, operations } from './schema'

type Schemas = components['schemas']

/** An order as GET /api/orders/{id} returns it. In a list, the live part is missing. */
export type Order = Schemas['Order'] & Schemas['Live']
export type TrackEvent = Schemas['TrackEvent']
export type Status = Order['status']
export type LiveRider = NonNullable<Order['rider']>
export type SupportAnswer = Schemas['SupportAnswer']
export type DelayReason = Schemas['DelayReason']
export type Offer = Schemas['Offer']
export type Point = Schemas['Point']
export type Session = Schemas['Session']
export type ApiErrorBody = Schemas['Error']
export type OrderList = operations['listOrders']['responses']['200']['content']['application/json']
export type Actors = operations['createActors']['responses']['201']['content']['application/json']
