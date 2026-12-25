import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, it } from 'vitest'

const files = readdirSync('src', { recursive: true, encoding: 'utf8' }).filter((f) => /\.(ts|tsx|css)$/.test(f) && !f.includes('.test.') && !f.endsWith('.d.ts'))

it('has colour values in theme.css only', () => {
  expect(files.length).toBeGreaterThan(10)
  const raw = /#[0-9a-f]{3,8}\b|\b(rgb|hsl|oklch|lab)a?\(|\[(#|color:)/gi
  const found = files.filter((f) => f !== 'theme.css').flatMap((f) => (readFileSync(join('src', f), 'utf8').match(raw) ?? []).map((m) => `${f}: ${m}`))
  expect(found).toEqual([])
})

it('has the colours of DESIGN.md', () => {
  const table = readFileSync('DESIGN.md', 'utf8').matchAll(/^\| `([a-z-]+)` \| `(#[0-9a-f]{6})` \|/gm)
  const theme = readFileSync('src/theme.css', 'utf8')
  const tokens = [...table]
  expect(tokens).toHaveLength(12)
  for (const [, name, value] of tokens) expect(theme).toContain(`--color-${name}: ${value};`)
})
