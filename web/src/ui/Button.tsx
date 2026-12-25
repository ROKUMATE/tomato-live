import type { ButtonHTMLAttributes, ReactNode } from 'react'

// Only buttons are round, so what is round can be pressed. DESIGN.md, "Parts".

const KIND = {
  ink: 'bg-ink text-white hover:bg-ink-hover active:bg-ink-hover',
  tomato: 'bg-tomato text-white hover:bg-ink-hover active:bg-ink-hover',
}

const SIZE = {
  44: 'min-h-11 px-[18px] text-16 leading-[1.1]',
  48: 'min-h-12 px-5 text-17 leading-[1.1]',
  56: 'min-h-14 px-[23px] text-20 leading-[1.1]',
  // The home page's: 72 px high on phones and 84 on desktops.
  84: 'min-h-18 w-full max-w-[420px] px-[30px] text-26 desk:min-h-21 desk:w-auto desk:px-[35px] desk:text-30',
}

interface Props extends ButtonHTMLAttributes<HTMLButtonElement> {
  kind?: keyof typeof KIND
  size?: keyof typeof SIZE
  children: ReactNode
}

export function Button({ kind = 'ink', size = 48, disabled, className = '', ...rest }: Props) {
  const look = disabled ? 'bg-off text-ink cursor-default' : `${KIND[kind]} cursor-pointer`
  return (
    <button type="button" disabled={disabled} className={`rounded-full font-bold transition-colors duration-100 ${SIZE[size]} ${look} ${className}`} {...rest} />
  )
}
