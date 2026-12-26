import type { ReactNode } from 'react'
import { Button } from './Button'

interface Props {
  title: string
  text: string
  button: string
  onPress: () => void
  className?: string
  titleClass?: string
}

/** The red banner of the board, ops and the demo: something needs attention now. */
export function RedBanner({ title, text, button, onPress, className = '', titleClass = 'text-30 leading-9' }: Props): ReactNode {
  return (
    <section role="alert" className={`flex flex-wrap items-center gap-x-6 gap-y-3 bg-tomato text-white ${className}`}>
      <div className="min-w-0 flex-1 basis-64">
        <p className={`font-bold ${titleClass}`}>{title}</p>
        <p className="text-18 font-medium text-pretty">{text}</p>
      </div>
      <Button kind="white" onClick={onPress}>
        {button}
      </Button>
    </section>
  )
}
