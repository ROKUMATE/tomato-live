import type { Order } from '../api/types'
import { bareClock } from '../lib/minutes'
import { rupees } from '../lib/money'
import { Check, Circle } from '../ui/shapes'

export function Steps({ order }: { order: Order }) {
  const steps = [
    { name: 'Placed', at: order.placed_at },
    { name: 'Accepted', at: order.accepted_at },
    { name: 'Ready', at: order.ready_at },
    { name: 'Picked up', at: order.picked_up_at },
  ]
  const newest = steps.findLastIndex((s) => s.at !== null)
  return (
    <ol aria-label="Progress" className="grid grid-cols-4 gap-1.5 @max-[290px]:grid-cols-2 text-15 font-medium">
      {steps.map(({ name, at }, i) => (
        <li key={name} {...(i === newest ? { 'aria-current': 'step' as const } : {})} className={i === newest ? 'font-bold' : ''}>
          <span className={`flex items-center gap-1 whitespace-nowrap ${at ? 'font-bold' : ''}`}>
            {at ? <Check /> : <Circle />}
            {at ? bareClock(at) : order.status === 'CANCELLED' ? 'never' : 'not yet'}
          </span>
          {name}
        </li>
      ))}
    </ol>
  )
}

export function Items({ order }: { order: Order }) {
  return (
    <table aria-label="Your order" className="w-full text-17 tabular-nums">
      <tbody>
        {order.items.map((item, i) => (
          <tr key={i} className="align-top">
            <td className="w-[22px] p-0">{item.quantity}</td>
            <td className="p-0 [overflow-wrap:anywhere]">{item.name}</td>
            <td className="p-0 pl-2 text-right whitespace-nowrap">{rupees(item.price, item.quantity)}</td>
          </tr>
        ))}
        <tr className="leading-8 font-bold">
          <th scope="row" colSpan={2} className="p-0 text-left">
            Total
          </th>
          <td className="p-0 text-right whitespace-nowrap">{rupees(order.total)}</td>
        </tr>
      </tbody>
    </table>
  )
}
