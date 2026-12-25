import { type ReactNode, useEffect } from 'react'

/** The column that every page of words has: phone width on phones, and the text column of
 *  the 1440 px layout on desktops. */
export function Column({ children, label }: { children: ReactNode; label?: string }) {
  return (
    <main aria-label={label} className="relative isolate min-h-dvh pb-7 desk:ml-8 desk:w-[430px] desk:pt-4">
      <header className="px-4 pt-4 text-22 font-extrabold">Tomato</header>
      {children}
    </main>
  )
}

interface MessageProps {
  title: string
  size?: 52 | 60 | 64 | 76
  /** Bold, under the title. */
  lead?: string | null
  text?: ReactNode
  children?: ReactNode
}

const TITLE = { 52: 'text-52', 60: 'text-60', 64: 'text-64', 76: 'text-76' }

/** Words where the big number would be. */
export function Message({ title, size = 52, lead, text, children }: MessageProps) {
  return (
    <section aria-label="Status" className="px-4 pt-[22px] pb-3">
      <h1 className={`font-bold tracking-[-0.02em] text-balance ${TITLE[size]}`}>{title}</h1>
      {lead && <p className="mt-3.5 text-25 font-bold">{lead}</p>}
      {text && <p className={`text-18 font-medium text-pretty ${lead ? 'mt-0.5' : 'mt-4'}`}>{text}</p>}
      {children && <div className="mt-4 flex flex-wrap items-center gap-2.5">{children}</div>}
    </section>
  )
}

export function useTitle(title: string): void {
  useEffect(() => {
    document.title = title
  }, [title])
}
