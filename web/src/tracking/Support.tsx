import { useMutation } from '@tanstack/react-query'
import { ApiError, call } from '../api/client'
import type { Order, SupportAnswer } from '../api/types'
import { serverNow } from '../lib/clock'
import { clock } from '../lib/minutes'
import { Button } from '../ui/Button'
import { TimeRuler } from './TimeRuler'
import { ruler } from './ruler'

interface Asked {
  answer: SupportAnswer
  /** The answer is about this moment. The number above goes on. */
  at: number
  order: Order
}

export function useSupport(order: Order, token: string) {
  return useMutation<Asked, ApiError>({
    networkMode: 'always',
    mutationFn: async () => {
      const answer = await call<SupportAnswer>('POST', '/api/support/ask', { token, body: { question: 'Why is it late?', order_id: order.id } })
      return { answer, at: serverNow(), order }
    },
  })
}

const HINDI = /[\u0900-\u097f]/

export function Support({ support }: { support: ReturnType<typeof useSupport> }) {
  const { data, error, isPending } = support
  return (
    <section aria-label="Why it is late" aria-busy={isPending} className="bg-white px-4 pt-3.5 pb-[30px]">
      <div aria-live="polite">
        {isPending ? (
          <>
            <p className="mb-1 text-15 font-medium text-ink-soft">Looking it up</p>
            <div className="mt-2 h-[18px] w-11/12 bg-park" />
            <div className="mt-[7px] h-[18px] w-full bg-park" />
            <div className="mt-[7px] h-[18px] w-2/3 bg-park" />
          </>
        ) : error ? (
          <Failure error={error} retry={() => support.mutate()} />
        ) : data ? (
          <>
            <p className="mb-1 text-15 font-medium text-ink-soft">Asked at {clock(data.at)}</p>
            <p
              className={`text-18 font-medium ${HINDI.test(data.answer.answer) ? 'leading-7' : ''}`}
              {...(HINDI.test(data.answer.answer) ? { lang: 'hi' } : {})}
            >
              {data.answer.answer}
            </p>
          </>
        ) : null}
      </div>
      {!isPending && !error && data && <AnswerRuler asked={data} />}
    </section>
  )
}

function AnswerRuler({ asked: { answer, at, order } }: { asked: Asked }) {
  const reason = answer.facts.delay_reason
  const minutes = answer.facts.delay_reasons.find((r) => r.reason === reason)?.minutes ?? null
  const drawn = ruler({ order, reason, minutes, now: at })
  return drawn && <TimeRuler ruler={drawn} />
}

function Failure({ error, retry }: { error: ApiError; retry: () => void }) {
  if (error.code === 'RATE_LIMITED') {
    const wait = error.retryAfterMs ?? 60_000
    return (
      <>
        <p className="text-18 font-bold">That was a lot of questions</p>
        <p className="text-16 font-medium">You can ask again at {clock(serverNow() + wait + 59_000)}.</p>
      </>
    )
  }
  return (
    <>
      <p className="mb-3 text-18 font-medium">We can’t look it up right now.</p>
      <Button onClick={retry}>Try again</Button>
    </>
  )
}
