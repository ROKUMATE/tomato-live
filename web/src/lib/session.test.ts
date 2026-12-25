import { beforeEach, describe, expect, it } from 'vitest'
import { signOut, takeTokenFromAddress, token } from '../api/session'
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
