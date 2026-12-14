import { before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import type { ConsoleRail as ConsoleRailComponent } from '../src/components/ConsoleRail.tsx'
import { createTestServer } from './helpers/vite.ts'

const webRoot = fileURLToPath(new URL('..', import.meta.url))
const index = readFileSync(new URL('../index.html', import.meta.url), 'utf8')
const auth = readFileSync(new URL('../../cmd/zrcin/auth_pages.go', import.meta.url), 'utf8')

let ConsoleRail: typeof ConsoleRailComponent

before(async () => {
  const server = await createTestServer({ root: webRoot })
  try {
    ConsoleRail = (await server.ssrLoadModule('/src/components/ConsoleRail.tsx')).ConsoleRail
  } finally {
    await server.close()
  }
})

test('the rail and compact header expose the shared wordmark at their intended widths', () => {
  // The compact header and desktop rail render separately. Both need an
  // accessible name, even though the artwork is now a CSS mask.
  const html = renderToStaticMarkup(React.createElement(ConsoleRail, {
    title: '项目', active: 'overview', children: null, footer: null,
  }))
  assert.equal((html.match(/role="img" aria-label="4zrcin"/g) ?? []).length, 2)
  assert.match(html, /class="zrcin-wordmark[^"]*" role="img" aria-label="4zrcin" style="width:104px"/)
  assert.match(html, /class="zrcin-wordmark[^"]*" role="img" aria-label="4zrcin" style="width:84px"/)

  // The login and console previously had separate drawings that could drift.
  const css = readFileSync(new URL('../src/app.css', import.meta.url), 'utf8')
  const svg = readFileSync(new URL('../public/zrcin-wordmark.svg', import.meta.url), 'utf8')
  assert.match(css, /mask: url\('\/zrcin-wordmark\.svg'\)/)
  // 字标跟主题系列走：--ink-1 只随明暗变化，换系列时字标不动。
  assert.match(css, /\.zrcin-wordmark \{[\s\S]{0,160}background-color: var\(--primary\)/)
  assert.match(svg, /viewBox="0 0 443 265"/)
  assert.match(css, /aspect-ratio: 443 \/ 265/)
})

test('the Go login paints the shared wordmark with its own accent and keeps the name', () => {
  assert.match(auth, /<span class="wordmark" role="img" aria-label="4zrcin"><\/span>/)
  assert.match(auth, /\.head \.wordmark\{display:block;width:50px;height:30px;background-color:var\(--primary\)/)
  assert.match(auth, /mask:url\('\/static\/zrcin-wordmark\.svg'\)/)
  // 登录页的默认强调色是橙，字标与按钮、切角同色。
  assert.match(auth, /--primary:#ffc46b;--primary-solid:#ffc46b/)
})

test('the console and login link to the same tab icon', () => {
  // Both entry points need an explicit icon link or the browser uses its default.
  assert.match(index, /<link rel="icon" type="image\/svg\+xml" href="\/zrcin-favicon\.svg"/)
  assert.match(auth, /<link rel="icon" type="image\/svg\+xml" href="\/static\/zrcin-favicon\.svg"/)
  const embeddedIndex = readFileSync(new URL('../../internal/web/static/index.html', import.meta.url), 'utf8')
  assert.match(embeddedIndex, /<link rel="icon" type="image\/svg\+xml" href="\/static\/zrcin-favicon\.svg"/)

  // Go embeds a copy of the artwork. Updating only the source leaves the old tab icon in the release.
  const icon = readFileSync(new URL('../public/zrcin-favicon.svg', import.meta.url), 'utf8')
  const embeddedIcon = readFileSync(new URL('../../internal/web/static/zrcin-favicon.svg', import.meta.url), 'utf8')
  assert.match(icon, /viewBox="0 0 200 200"/)
  assert.equal(embeddedIcon, icon)
})
