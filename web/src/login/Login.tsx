import { type SubmitEvent, useState } from 'react'
import { ApiError, call } from '../api/client'
import { signIn } from '../api/session'
import type { OrderList, Session } from '../api/types'
import { go, returnPath } from '../lib/router'
import { Button } from '../ui/Button'
import { Column, useTitle } from '../ui/Page'

/** For registered accounts. The demo needs none: its pages open with a token. */
export function Login() {
  useTitle('Sign in · Tomato')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)

  const submit = async (e: SubmitEvent<HTMLFormElement>) => {
    e.preventDefault()
    const form = new FormData(e.currentTarget)
    setBusy(true)
    setProblem(null)
    try {
      const body = { email: form.get('email'), password: form.get('password') }
      const session = await call<Session>('POST', '/api/auth/login', { body })
      signIn(session.token)
      const to = returnPath(location.search) ?? (await firstPage(session))
      if (to) {
        go(to, { replace: true })
        return
      }
      setProblem('You are signed in, but there is no order yet.')
    } catch (error) {
      setProblem(problemOf(error))
    }
    setBusy(false)
  }

  return (
    <Column>
      <section aria-label="Sign in" className="px-4 pt-[22px] pb-3">
        <h1 className="text-52 font-bold tracking-[-0.02em]">Sign in</h1>
        <form onSubmit={(e) => void submit(e)} className="mt-4 max-w-[358px]">
          <Field label="Email" name="email" type="email" autoComplete="username" />
          <Field label="Password" name="password" type="password" autoComplete="current-password" />
          {problem && (
            <p role="alert" className="mt-4 text-18 font-medium">
              {problem}
            </p>
          )}
          <Button type="submit" disabled={busy} className="mt-5">
            {busy ? 'Signing in' : 'Sign in'}
          </Button>
        </form>
      </section>
    </Column>
  )
}

function Field({ label, ...input }: { label: string; name: string; type: string; autoComplete: string }) {
  return (
    <label className="mt-3 block text-17 font-bold">
      {label}
      <input required {...input} className="block h-12 w-full border-2 border-ink bg-white px-3 text-17 font-medium text-ink" />
    </label>
  )
}

async function firstPage({ user, token }: Session): Promise<string | null> {
  switch (user.role) {
    case 'rider':
      return '/rider'
    case 'restaurant':
      return '/restaurant'
    case 'admin':
      return '/ops'
    default: {
      const { orders } = await call<OrderList>('GET', '/api/orders?limit=1', { token })
      return orders[0] ? `/orders/${orders[0].id}` : null
    }
  }
}

function problemOf(error: unknown): string {
  if (!(error instanceof ApiError)) return 'Something went wrong. Try again.'
  if (error.status === 401 || error.status === 400) return 'Email or password is wrong.'
  if (error.status === 429) return 'Too many tries. Wait a minute.'
  return error.status === 0 ? 'The server doesn’t answer. Try again.' : 'We can’t sign you in right now. Try again.'
}
