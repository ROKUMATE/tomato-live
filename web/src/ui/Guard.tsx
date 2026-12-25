import { useQueryClient } from '@tanstack/react-query'
import { type ReactNode, useEffect, useMemo } from 'react'
import type { ApiError } from '../api/client'
import { type Role, signOut, token as savedToken, whoIs } from '../api/session'
import { go, loginPath, type OwnPath } from '../lib/router'
import { Button } from './Button'
import { Column, Message, useTitle } from './Page'

export interface Me {
  id: string
  token: string
}

const WHO: Record<Role, string> = { customer: 'a customer', restaurant: 'a restaurant', rider: 'a rider', admin: 'an admin', viewer: 'a viewer of ops' }
const OWN: Record<Role, OwnPath | null> = { customer: null, restaurant: '/restaurant', rider: '/rider', admin: '/ops', viewer: '/ops' }

interface Props {
  path: OwnPath
  roles: Role[]
  /** "riders", "restaurants": who the page is for. */
  who: string
  children: (me: Me) => ReactNode
}

/** Lets one role in. Nobody signed in goes to the login page, and another role is told
 *  whose page this is. */
export function Guard({ path, roles, who, children }: Props) {
  const token = savedToken()
  const me = useMemo(() => (token ? whoIs(token) : null), [token])
  useEffect(() => {
    if (!me) go(loginPath(path), { replace: true })
  }, [me, path])
  if (!token || !me) return null
  if (!roles.includes(me.role)) return <WrongRole role={me.role} path={path} who={who} />
  return children({ id: me.id, token })
}

function WrongRole({ role, path, who }: { role: Role; path: OwnPath; who: string }) {
  useTitle('Not your page · Tomato')
  const own = OWN[role]
  return (
    <Column>
      <Message title={`This page is for ${who}`} text={`You are signed in as ${WHO[role]}.`}>
        {own && <Button onClick={() => go(own)}>To your own page</Button>}
        <Button kind={own ? 'ink-line' : 'ink'} onClick={() => signInAgain(path)}>
          Sign in with another account
        </Button>
      </Message>
    </Column>
  )
}

function signInAgain(path: string, replace = false): void {
  signOut()
  go(loginPath(path), { replace })
}

/** Leaves for the login page when the server no longer takes the token. */
export function useSignedOut(path: string, ...errors: (ApiError | null)[]): boolean {
  const client = useQueryClient()
  const out = errors.some((e) => e?.status === 401)
  useEffect(() => {
    if (!out) return
    // The answers stay in memory, and this error with them: it would end the next session too.
    client.clear()
    signInAgain(path, true)
  }, [out, path, client])
  return out
}
