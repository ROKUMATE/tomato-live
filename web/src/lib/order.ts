import type { Order } from '../api/types'

/** What people call an order: the first 4 characters of its id. */
export const codeOf = (id: string): string => id.slice(0, 4).toUpperCase()

/** "1 Mutton donne biryani, 2 Egg masala" */
export const dishes = (order: Pick<Order, 'items'>): string => order.items.map((i) => `${i.quantity} ${i.name}`).join(', ')

export function countDishes(order: Pick<Order, 'items'>): string {
  const n = order.items.reduce((sum, i) => sum + i.quantity, 0)
  return `${n} ${n === 1 ? 'dish' : 'dishes'}`
}

/** Whole minutes since a moment, never less than 0. */
export const minutesSince = (at: string, now: number): number => Math.max(0, Math.floor((now - Date.parse(at)) / 60_000))
