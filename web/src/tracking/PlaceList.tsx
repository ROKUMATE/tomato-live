import type { Order } from '../api/types'
import { distance, readable } from '../lib/geo'
import { Disc, Door, Ring } from '../ui/shapes'
import type { View } from './view'

interface Props {
  order: Order
  rider: View['rider']
  seen: string | null
}

/** The map in words, for when there is none: door, rider, restaurant, and how far apart. */
export function PlaceList({ order, rider, seen }: Props) {
  const { lat, lng } = order.rider ?? {}
  const at = lat != null && lng != null ? { lat, lng } : null
  const shown = order.rider !== null && order.status !== 'DELIVERED' && rider
  const all = distance(order.pickup, order.dropoff)
  return (
    <section aria-label="Where things are" className="px-4 pt-[18px] pb-1.5">
      <p className="mb-3 text-16 font-medium">The map can’t load right now. Everything else is up to date.</p>
      <div className="grid grid-cols-[44px_minmax(0,1fr)] items-center gap-x-3">
        <Door delivered={order.status === 'DELIVERED'} />
        <p className="text-19 leading-6 font-bold">Your door</p>
        {shown ? (
          <>
            <Way dashed />
            <p className="text-16 font-medium">{at ? `${readable(distance(at, order.dropoff))} to go, in a straight line` : ''}</p>
            <Disc kind={rider.mark} />
            <div>
              <p className="text-19 leading-6 font-bold">{rider.title}</p>
              {seen && <p className="text-16 leading-5 font-medium">{seen}</p>}
            </div>
            <Way dashed={order.status !== 'PICKED_UP'} />
            <p className="text-16 font-medium">{at ? `${readable(distance(at, order.pickup))} from the restaurant` : ''}</p>
          </>
        ) : (
          <>
            <Way dashed />
            <p className="text-16 font-medium">{readable(all)} in a straight line</p>
          </>
        )}
        <Ring />
        <p className="text-19 leading-6 font-bold [overflow-wrap:anywhere]">{order.restaurant_name}</p>
      </div>
    </section>
  )
}

function Way({ dashed }: { dashed: boolean }) {
  return <div className={`ml-[19px] h-7 w-1.5 ${dashed ? 'border-l-[3px] border-dashed border-ink' : 'bg-ink'}`} />
}
