import type { ButtonHTMLAttributes, ReactNode, Ref } from 'react'

// Only buttons are round, so what is round can be pressed. DESIGN.md, "Parts".

const KIND = {
  ink: 'bg-ink text-white hover:bg-ink-hover active:bg-ink-hover',
  tomato: 'bg-tomato text-white hover:bg-ink-hover active:bg-ink-hover',
  // On red.
  white: 'bg-white text-ink hover:bg-ink-hover hover:text-white active:bg-ink-hover active:text-white focus-visible:outline-white',
  'white-line': 'border-2 border-white text-white hover:bg-ink-hover active:bg-ink-hover focus-visible:outline-white',
  // The second choice.
  'ink-line': 'border-2 border-ink text-ink hover:bg-ink-hover hover:text-white active:bg-ink-hover active:text-white',
}

const SIZE = {
  44: 'rounded-full min-h-11 px-[18px] text-16 leading-[1.1]',
  48: 'rounded-full min-h-12 px-5 text-17 leading-[1.1]',
  56: 'rounded-full min-h-14 px-[23px] text-20 leading-[1.1]',
  // The demo's.
  72: 'rounded-full min-h-18 w-full px-[30px] text-26',
  // The rider's. The text gets the room of a long one: "B6D2 picked up".
  96: 'rounded-[28px] min-h-24 w-full px-4 text-34 leading-[1.1]',
  112: 'rounded-[28px] min-h-28 w-full px-4 text-42',
  // With the order's code in front.
  113: 'rounded-[28px] min-h-28 w-full px-4 text-36',
  120: 'rounded-[28px] min-h-30 w-full px-4 text-42',
  148: 'rounded-[28px] min-h-37 w-full px-4 text-52 leading-[1.1]',
  // The home page's: 72 px high on phones and 84 on desktops.
  84: 'rounded-full min-h-18 w-full max-w-[420px] px-[30px] text-26 desk:min-h-21 desk:w-auto desk:px-[35px] desk:text-30',
}

interface Props extends ButtonHTMLAttributes<HTMLButtonElement> {
  kind?: keyof typeof KIND
  size?: keyof typeof SIZE
  children: ReactNode
  ref?: Ref<HTMLButtonElement>
}

export function Button({ kind = 'ink', size = 48, disabled, className = '', ...rest }: Props) {
  const look = disabled ? 'bg-off text-ink cursor-default' : `${KIND[kind]} cursor-pointer`
  return (
    <button type="button" disabled={disabled} className={`font-bold transition-colors duration-100 ${SIZE[size]} ${look} ${className}`} {...rest} />
  )
}
