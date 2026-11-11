// @vitest-environment node
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

// Polling goes through usePolling (visibility pause, back-off). The only
// setInterval calls left are timers that are not polling: the SMS resend
// countdown on the login page and the "waiting for the model" clocks in the two
// studio pages. A new setInterval anywhere else fails this test.
const ALLOWED = new Set([
  'pages/Login.vue',
  'pages/StudioBench.vue',
  'pages/StudioImage.vue',
  'composables/usePolling.test.js',
  'no-interval.test.js',
])

function walk(dir) {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name)
    return statSync(p).isDirectory() ? walk(p) : [p]
  })
}

describe('polling', () => {
  it('has no stray setInterval in web/src', () => {
    const root = fileURLToPath(new URL('.', import.meta.url))
    const offenders = walk(root)
      .filter((p) => /\.(vue|js)$/.test(p))
      .map((p) => relative(root, p).replace(/\\/g, '/'))
      .filter((rel) => !ALLOWED.has(rel))
      .filter((rel) => /\bsetInterval\s*\(/.test(readFileSync(join(root, rel), 'utf8')))
    expect(offenders).toEqual([])
  })
})
