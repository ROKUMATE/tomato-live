import { useMutation } from '@tanstack/react-query'
import { type KeyboardEvent, type ReactNode, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import type { ApiError } from '../api/client'
import type { Order } from '../api/types'
import { clock } from '../lib/minutes'
import { codeOf } from '../lib/order'
import { go } from '../lib/router'
import { useDesk } from '../lib/useMedia'
import { useNow } from '../lib/useNow'
import { reasonOf, REPO } from '../home/words'
import { Button } from '../ui/Button'
import { Column, Message, useTitle } from '../ui/Page'
import { RedBanner } from '../ui/Red'
import { CustomerColumn, OpsColumn, RestaurantColumn, RiderColumn } from './Columns'
import { Demo, type State } from './engine'
import { create, forget, read, type Session } from './session'
import { FOCUS, follow, newest, reachedOf, type Role, ROLES, type Stage, stageOf, STAGES, summaryOf, type Tab } from './stage'

const NAME: Record<Role, string> = { customer: 'Customer', restaurant: 'Restaurant', rider: 'Rider', ops: 'Ops' }
export const LINK = 'inline-flex min-h-11 items-center font-bold underline decoration-2 underline-offset-[5px] cursor-pointer whitespace-nowrap'

/** One at a time, also when React mounts the page twice. */
let starting: Promise<Session> | null = null
let accounts: (() => void) | undefined
const begin = () => (starting ??= create(() => accounts?.()).finally(() => (starting = null)))

export function DemoPage() {
  const [demo, setDemo] = useState(() => {
    const saved = read()
    return saved && new Demo(saved)
  })
  const [signedIn, setSignedIn] = useState(false)
  const start = useMutation<Session, ApiError>({ networkMode: 'always', mutationFn: begin, onSuccess: (session) => setDemo(new Demo(session)) })
  const { mutate, isIdle } = start
  useEffect(() => {
    accounts = () => setSignedIn(true)
    if (!demo && isIdle) mutate()
  }, [demo, isIdle, mutate])

  const again = () => {
    demo?.stop()
    forget()
    setDemo(null)
    setSignedIn(false)
    mutate()
  }
  if (demo) return <Running key={demo.session.order} demo={demo} again={again} />
  if (start.error) return <NotStarted error={start.error} again={again} />
  return <Starting signedIn={signedIn} />
}

function end(demo?: Demo): void {
  demo?.stop()
  forget()
  go('/')
}

function NotStarted({ error, again }: { error: ApiError; again: () => void }) {
  useTitle('Demo · Tomato')
  const off = error.status === 404
  return (
    <Column>
      <Message
        title={off ? 'The demo is switched off' : 'The demo didn’t start'}
        text={off ? 'This server gives out no test accounts. The API docs and the code are open.' : `Reason: ${reasonOf(error)}`}
      >
        {!off && <Button onClick={again}>Try again</Button>}
        <Links />
      </Message>
    </Column>
  )
}

function Links() {
  return (
    <>
      <a href="/docs" className={`${LINK} text-17`}>API docs</a>
      <a href={REPO} className={`${LINK} text-17`}>GitHub repo</a>
    </>
  )
}

const HEAD = 'grid min-h-24 grid-cols-[auto_1fr_auto] items-center gap-x-6 gap-y-1 border-b-2 border-ink px-4 py-2 desk:px-6'

function Title({ text }: { text: string }) {
  return (
    <div className="desk:w-[194px]">
      <h1 className="text-24 leading-7 font-extrabold">One order, live</h1>
      <p className="text-16 leading-5 font-medium tabular-nums">{text}</p>
    </div>
  )
}

function Starting({ signedIn }: { signedIn: boolean }) {
  useTitle('Starting the demo · Tomato')
  const desk = useDesk()
  const text: Record<Role, string> = {
    customer: signedIn ? 'Signed in' : 'Signing in', restaurant: signedIn ? 'Signed in' : 'Signing in',
    rider: signedIn ? 'Sending the first position' : 'Signing in', ops: 'Waiting for the first positions',
  }
  return (
    <main aria-busy className="flex min-h-dvh flex-col">
      <header className={HEAD}>
        <Title text="Starting" />
        <p role="status" className="text-20 font-bold not-desk:order-1 not-desk:col-span-3">Creating accounts near Indiranagar</p>
        <button type="button" className={`${LINK} justify-self-end text-17`} onClick={() => end()}>End demo</button>
      </header>
      <div className="grid flex-1 desk:grid-cols-4 desk:divide-x-2 desk:divide-ink">
        {ROLES.filter((_, i) => desk || i === 0).map((role) => (
          <section key={role} aria-label={NAME[role]} className="px-4 pt-6 desk:px-6">
            <h2 className="text-22 leading-7 font-bold">{NAME[role]}</h2>
            <p className="mt-2.5 text-17 font-medium">{text[role]}</p>
            <div className="mt-4 h-[118px] w-[220px] max-w-full bg-park" />
            <div className="mt-3.5 h-[22px] w-[260px] max-w-full bg-park" />
            <div className="mt-[18px] h-[250px] bg-park" />
          </section>
        ))}
      </div>
    </main>
  )
}

function Running({ demo, again }: { demo: Demo; again: () => void }) {
  const state = useSyncExternalStore(demo.subscribe, demo.get)
  useEffect(() => {
    demo.run()
    return () => demo.stop()
  }, [demo])
  const order = newest(state.order, state.board)
  if (state.over) return <Over again={again} />
  if (!order) return state.cut ? <NoAnswer demo={demo} /> : <Starting signedIn />
  return <Live demo={demo} state={state} order={order} again={again} />
}

/** After a reload, before the order is here. */
function NoAnswer({ demo }: { demo: Demo }) {
  useTitle('Demo · Tomato')
  return (
    <Column>
      <Message title="No answer from the server" text="Nothing is lost. The order goes on from here when it answers.">
        <Button onClick={() => demo.wake()}>Try again</Button>
        <button type="button" className={`${LINK} text-17`} onClick={() => end(demo)}>End demo</button>
      </Message>
    </Column>
  )
}

function Over({ again }: { again: () => void }) {
  useTitle('Demo · Tomato')
  return (
    <Column>
      <Message title="This demo is over" text="The server no longer knows its accounts. A new one takes a second.">
        <Button onClick={again}>Start again</Button>
        <Links />
      </Message>
    </Column>
  )
}

function Live({ demo, state, order, again }: { demo: Demo; state: State; order: Order; again: () => void }) {
  const now = useNow()
  const desk = useDesk()
  const stage = stageOf(order)
  const cancelled = order.status === 'CANCELLED'
  const turn = state.cut || state.asleep ? null : demo.turn
  const done = order.status === 'DELIVERED'
  useTitle(`${turn ? `${NAME[turn.role]}: your turn` : cancelled ? 'Cancelled' : STAGES[stage]} · Tomato demo`)

  const focus = FOCUS[stage]
  const [tab, setTab] = useState<Tab>({ open: focus, followed: focus, chosen: 0 })
  const followed = follow(tab, focus, now)
  if (followed !== tab) setTab(followed)
  const choose = (open: Role) => setTab((t) => ({ ...t, open, chosen: now }))

  // The button that was pressed is gone, and the next one is in another column.
  const pressed = useRef(false)
  const press = () => {
    pressed.current = true
    demo.press()
  }
  const props = { demo, state, order, now, turn, press, pressed }
  const column: Record<Role, ReactNode> = {
    customer: <CustomerColumn {...props} />, restaurant: <RestaurantColumn {...props} />, rider: <RiderColumn {...props} />, ops: <OpsColumn {...props} />,
  }
  const tag = (role: Role) => turn?.role === role && <span className="bg-tomato px-2.5 pt-1 pb-0.5 text-16 leading-5 font-bold text-white">Your turn</span>

  return (
    <main className="flex min-h-dvh flex-col">
      <header className="grid min-h-24 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-2 border-b-2 border-ink px-4 py-2 not-wide:pb-3 desk:gap-x-6 desk:px-6 wide:grid-cols-[auto_minmax(0,1fr)_auto_auto]">
        <Title text={clockWithSeconds(now)} />
        <div className={`not-wide:order-1 ${state.cut || state.asleep || done || cancelled ? 'not-wide:col-span-2' : ''}`}>
          {state.cut || state.asleep ? (
            <RedBanner
              title={state.cut ? 'No answer from the server' : 'The demo is taking a break'}
              text={state.cut ? 'Nothing is lost. The order goes on from here when it answers.' : 'Nobody has pressed anything for 15 minutes, so the riders are offline.'}
              button={state.cut ? 'Try again' : 'Go on'}
              onPress={() => demo.wake()}
              titleClass="text-22 leading-7"
              className="px-[18px] py-2.5"
            />
          ) : <Stages stage={reachedOf(order)} cancelled={cancelled} />}
        </div>
        {!done && !cancelled && !state.cut && !state.asleep && (
          <Button kind="ink-line" className="whitespace-nowrap not-wide:order-2" onClick={() => demo.play(!state.playing)}>
            {state.playing ? 'Take over' : 'Play it for me'}
          </Button>
        )}
        <button type="button" className={`${LINK} justify-self-end text-17 wide:-ml-2`} onClick={() => end(demo)}>End demo</button>
      </header>
      <p role="status" className="sr-only">
        {`${cancelled ? 'Cancelled' : STAGES[stage]}. ${turn ? `Your turn: ${NAME[turn.role]}` : ''}`}
      </p>
      {(done || cancelled) && <Summary order={order} again={again} />}
      {!desk && <Tabs open={tab.open} turn={turn?.role ?? null} choose={choose} />}
      {desk ? (
        <div className="grid flex-1 grid-cols-4 divide-x-2 divide-ink">
          {ROLES.map((role) => (
            <section key={role} aria-label={NAME[role]} className="flex min-w-0 flex-col px-4 pt-3.5 pb-2.5 desk:first:pl-6">
              <div className="flex min-h-7 items-center justify-between gap-2">
                <h2 className="text-22 leading-7 font-bold">{NAME[role]}</h2>
                {tag(role)}
              </div>
              {column[role]}
            </section>
          ))}
        </div>
      ) : (
        <section
          key={tab.open}
          role="tabpanel"
          id="demo-panel"
          aria-labelledby={`tab-${tab.open}`}
          className="mx-auto flex w-full max-w-[480px] min-w-0 flex-1 flex-col px-4 pt-2.5 pb-2.5"
        >
          <div className="flex min-h-7 items-center">{tag(tab.open)}</div>
          {column[tab.open]}
        </section>
      )}
    </main>
  )
}

function clockWithSeconds(now: number): string {
  const [time = '', half = ''] = clock(now).split(' ')
  return `${time}:${String(new Date(now).getSeconds()).padStart(2, '0')} ${half}`
}

function Stages({ stage, cancelled }: { stage: Stage; cancelled: boolean }) {
  return (
    <>
      <ol aria-label="Progress" className="grid grid-cols-6 not-desk:gap-1 desk:grid-cols-[0.9fr_1fr_0.9fr_1.28fr_1fr_1fr] wide:min-h-[60px]">
        {STAGES.map((name, i) => {
          const state = i < stage ? 'done' : i === stage && !cancelled ? 'now' : 'later'
          return (
            <li
              key={name}
              {...(state === 'now' ? { 'aria-current': 'step' as const } : {})}
              className={`flex items-center gap-2 border-b-6 px-[5px] pt-1.5 pb-1 text-17 leading-5 not-desk:p-0 ${state === 'now' ? 'border-ink' : state === 'done' ? 'border-transparent not-desk:border-ink' : 'border-transparent not-desk:border-off'} ${state === 'later' ? 'font-medium' : 'font-bold'}`}
            >
              <StageMark state={state} />
              <span className="not-desk:sr-only">{name}</span>
            </li>
          )
        })}
      </ol>
      <p aria-hidden="true" className="pt-1.5 text-17 leading-5 font-bold desk:hidden">
        {cancelled ? 'Cancelled' : `${stage + 1} of 6: ${STAGES[stage]}`}
      </p>
    </>
  )
}

function StageMark({ state }: { state: 'done' | 'now' | 'later' }) {
  return (
    <svg width="20" height="20" viewBox="-10 -10 20 20" aria-hidden="true" className="flex-none not-desk:hidden">
      <circle r={state === 'later' ? 8.5 : 10} strokeWidth={state === 'later' ? 3 : 0} className={state === 'later' ? 'fill-none stroke-ink' : 'fill-ink'} />
      {state === 'done' && <path d="M-4.500 0.500l3 3L4.500 -3.500" className="fill-none stroke-white" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" />}
    </svg>
  )
}

function Tabs({ open, turn, choose }: { open: Role; turn: Role | null; choose: (role: Role) => void }) {
  const list = useRef<HTMLDivElement>(null)
  const onKey = (e: KeyboardEvent) => {
    const step = { ArrowRight: 1, ArrowLeft: -1, Home: -ROLES.indexOf(open), End: ROLES.length - 1 - ROLES.indexOf(open) }[e.key]
    const role = step === undefined ? undefined : ROLES[(ROLES.indexOf(open) + step + ROLES.length) % ROLES.length]
    if (!role) return
    e.preventDefault()
    choose(role)
    list.current?.querySelector<HTMLElement>(`#tab-${role}`)?.focus()
  }
  return (
    <div ref={list} role="tablist" aria-label="Who is looking" onKeyDown={onKey} className="sticky top-0 z-1 flex justify-between border-b-2 border-ink bg-land px-2">
      {ROLES.map((role) => (
        <button
          key={role}
          type="button"
          role="tab"
          id={`tab-${role}`}
          aria-selected={role === open}
          {...(role === open ? { 'aria-controls': 'demo-panel' } : {})}
          tabIndex={role === open ? 0 : -1}
          onClick={() => choose(role)}
          className={`flex min-h-12 cursor-pointer items-center gap-1.5 border-b-6 px-2 pt-1.5 text-17 focus-visible:-outline-offset-3 ${role === open ? 'border-ink font-bold' : 'border-transparent font-medium'}`}
        >
          {turn === role && <span className="size-2.5 flex-none bg-tomato"><span className="sr-only">Your turn: </span></span>}
          {NAME[role]}
        </button>
      ))}
    </div>
  )
}

function Summary({ order, again }: { order: Order; again: () => void }) {
  const summary = summaryOf(order)
  return (
    <section aria-label="Summary" className="flex flex-wrap items-center gap-x-8 gap-y-3 border-b-2 border-ink px-4 py-3.5 desk:px-6">
      <div className="min-w-0 flex-1 basis-80">
        <h2 className="text-26 leading-8 font-bold">{summary ? `Delivered in ${summary.total}` : `Order ${codeOf(order.id)} was cancelled`}</h2>
        {summary ? (
          <dl className="mt-0.5 flex flex-wrap gap-x-5 text-16 font-medium">
            {summary.parts.map(({ name, length }) => (
              <div key={name} className="flex gap-1.5">
                <dt>{name}</dt>
                <dd className="font-bold tabular-nums">{length}</dd>
              </div>
            ))}
          </dl>
        ) : <p className="text-16 font-medium">Somebody cancelled it in another tab.</p>}
      </div>
      <div className="flex flex-wrap items-center gap-x-6 gap-y-1">
        <Button onClick={again}>Start again</Button>
        <Links />
      </div>
    </section>
  )
}
