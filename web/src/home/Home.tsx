import { useMutation } from '@tanstack/react-query'
import { ApiError } from '../api/client'
import { signIn } from '../api/session'
import { start } from '../demo/script'
import { go } from '../lib/router'
import { Button } from '../ui/Button'
import { useTitle } from '../ui/Page'
import { Picture } from './Picture'

const REPO = 'https://github.com/ROKUMATE/tomato-live'
const LINK = 'inline-flex min-h-11 min-w-11 items-center underline decoration-2 underline-offset-[5px]'

export function Home() {
  useTitle('Tomato Live')
  const demo = useMutation({
    networkMode: 'always',
    mutationFn: start,
    onSuccess: ({ order, customer }) => {
      signIn(customer)
      go(`/orders/${order}`)
    },
  })
  const off = demo.error instanceof ApiError && demo.error.status === 404
  const failed = demo.error !== null && !off
  return (
    <main className="relative isolate flex min-h-dvh flex-col">
      <div className="px-4 pt-4 desk:w-[672px] desk:pt-11 desk:pr-0 desk:pb-11 desk:pl-18">
        <header className="text-22 font-extrabold desk:text-28">Tomato Live</header>
        <h1 className="mt-[26px] text-63 font-bold tracking-[-0.03em] whitespace-nowrap desk:mt-30 desk:text-116">
          Food ready.
          <br />
          Rider found.
        </h1>
        <p className="mt-[18px] max-w-[540px] text-20 font-medium text-pretty desk:mt-[30px] desk:text-27">
          Tomato Live gives every ready order to the nearest free rider, and shows the customer where that rider is.
        </p>
        <Button
          size={84}
          kind={failed ? 'ink' : 'tomato'}
          disabled={demo.isPending || demo.isSuccess || off}
          onClick={() => demo.mutate()}
          className="mt-[22px] desk:mt-9"
        >
          {demo.isPending || demo.isSuccess ? 'Starting the demo' : failed ? 'Try again' : 'Start live demo'}
        </Button>
        <p role="status" className="mt-3.5 max-w-[480px] text-16 font-medium text-pretty desk:text-18">
          {demo.isPending || demo.isSuccess
            ? 'Creating a customer, a restaurant and riders near Indiranagar.'
            : off
              ? 'The demo is switched off on this server. The API docs and the code are open.'
              : failed
                ? `The demo didn’t start: ${reasonOf(demo.error)}`
                : 'It signs in as a customer, a restaurant, a rider and ops, and follows one order. Two minutes, no account.'}
        </p>
        <nav aria-label="Links" className="mt-3.5 flex flex-wrap gap-x-7 gap-y-2 text-18 leading-7 font-bold desk:mt-[26px] desk:text-20 desk:leading-7">
          <a href="/docs" className={LINK}>
            API docs
          </a>
          <a href={REPO} className={LINK}>
            GitHub repo
          </a>
        </nav>
      </div>
      <Picture />
    </main>
  )
}

function reasonOf(error: unknown): string {
  if (!(error instanceof ApiError)) return 'something went wrong. Try again.'
  if (error.code === 'LOCATION_STORE_UNAVAILABLE') return 'rider locations are not available right now. Wait a few seconds.'
  if (error.code === 'RATE_LIMITED') return 'too many demos at once. Wait a minute.'
  return error.status === 0 ? 'the server doesn’t answer. Wait a few seconds.' : 'the fault is on our side. Wait a few seconds.'
}
