import { beforeEach, describe, expect, it, vi } from 'vitest'
import { isLinked, isPlayed, pageFor, signIn, signOut, takeTokenFromAddress, token, whoIs } from '../api/session'
import { pageOf, returnPath } from './router'

beforeEach(() => signOut())

describe('a token in the fragment', () => {
  it('moves to the session and leaves the address', () => {
    history.replaceState(null, '', '/orders/abc?x=1#t=aaa.bbb.ccc')
    expect(takeTokenFromAddress()).toBe(true)
    expect(token()).toBe('aaa.bbb.ccc')
    expect(location.href).toBe(`${location.origin}/orders/abc?x=1`)
  })
  it('leaves other fragments alone', () => {
    history.replaceState(null, '', '/#top')
    expect(takeTokenFromAddress()).toBe(false)
    expect(location.hash).toBe('#top')
    expect(token()).toBeNull()
  })
})

describe('a page that the demo opens', () => {
  it('knows that the demo moves the rider, and nothing stays in the address', () => {
    history.replaceState(null, '', pageFor('/rider', 'aaa.bbb.ccc', true))
    expect(takeTokenFromAddress()).toBe(true)
    expect(isPlayed()).toBe(true)
    expect(token()).toBe('aaa.bbb.ccc')
    expect(location.href).toBe(`${location.origin}/rider`)
  })
  it('is forgotten with the next token, and when signing out', () => {
    history.replaceState(null, '', pageFor('/rider', 'a.b.c', true))
    takeTokenFromAddress()
    history.replaceState(null, '', pageFor('/rider', 'd.e.f'))
    takeTokenFromAddress()
    expect(isPlayed()).toBe(false)
    history.replaceState(null, '', pageFor('/rider', 'a.b.c', true))
    takeTokenFromAddress()
    signOut()
    expect(isPlayed()).toBe(false)
    history.replaceState(null, '', pageFor('/rider', 'a.b.c', true))
    takeTokenFromAddress()
    signIn('d.e.f') // on the login page, without signing out
    expect(isPlayed()).toBe(false)
  })
})

describe('a link that is not the demo\'s', () => {
  const openLink = (address: string) => {
    history.replaceState(null, '', address)
    takeTokenFromAddress()
  }
  it('is remembered until somebody signs in or out', () => {
    expect(isLinked()).toBe(false)
    openLink('/rider#t=a.b.c')
    expect(isLinked()).toBe(true)
    expect(takeTokenFromAddress()).toBe(false) // a reload: the address has no token any more
    expect(isLinked()).toBe(true)
    signIn('d.e.f')
    expect(isLinked()).toBe(false)
    openLink('/rider#t=a.b.c')
    signOut()
    expect(isLinked()).toBe(false)
  })
  it('is not confused with the demo\'s', () => {
    openLink(pageFor('/rider', 'a.b.c', true))
    expect(isLinked()).toBe(false)
    openLink('/rider#t=a.b.c&by=somebody')
    expect([isLinked(), isPlayed()]).toEqual([true, false])
    openLink(pageFor('/rider', 'a.b.c', true))
    expect([isLinked(), isPlayed()]).toEqual([false, true])
  })
  it('is what the demo\'s counts as when the browser blocks storage', () => {
    const blocked = () => { throw new DOMException('blocked', 'SecurityError') }
    const spies = (['getItem', 'setItem', 'removeItem'] as const).map((name) => vi.spyOn(Storage.prototype, name).mockImplementation(blocked))
    try {
      openLink(pageFor('/rider', 'a.b.c', true))
      expect([isLinked(), isPlayed()]).toEqual([true, false])
    } finally {
      spies.forEach((spy) => { spy.mockRestore() })
    }
  })
})

it('reads who a token belongs to', () => {
  const make = (claims: object) => `x.${btoa(JSON.stringify(claims)).replaceAll('+', '-').replaceAll('/', '_').replaceAll('=', '')}.y`
  expect(whoIs(make({ sub: 'abc', role: 'rider' }))).toEqual({ id: 'abc', role: 'rider' })
  for (const bad of ['', 'a.b.c', make({ sub: 1 }), 'x.!!.y']) expect(whoIs(bad)).toBeNull()
})

describe('after signing in', () => {
  it.each(['/orders/abc', '/demo', '/'])('goes back to %s', (path) => {
    expect(returnPath(`?next=${encodeURIComponent(path)}`)).toBe(path)
  })
  it.each(['https://evil.example', '//evil.example/orders/1', '/\\evil.example', 'javascript:alert(1)', '/login', '/api/orders', '/docs', '', 'http://[' ])(
    'never goes to %s', (next) => {
      const to = returnPath(`?next=${encodeURIComponent(next)}`)
      expect(to === null || pageOf(to).name === 'home').toBe(true)
    })
})

it('knows the pages', () => {
  expect(pageOf('/orders/abc')).toEqual({ name: 'order', id: 'abc' })
  expect(pageOf('/orders/a/b').name).toBe('nothing')
  expect(pageOf('/orders/%E0%A4%A').name).toBe('order')
})
