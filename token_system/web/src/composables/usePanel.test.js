import { describe, expect, it } from 'vitest'
import { usePanel } from './usePanel'

function deferred() {
  let resolve
  let reject
  const promise = new Promise((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

describe('usePanel', () => {
  it('goes idle → loading → ok and keeps the data', async () => {
    const d = deferred()
    const p = usePanel(() => d.promise)
    expect(p.status).toBe('idle')
    expect(p.loaded).toBe(false)
    const run = p.load()
    expect(p.status).toBe('loading')
    d.resolve({ n: 1 })
    await run
    expect(p.status).toBe('ok')
    expect(p.loaded).toBe(true)
    expect(p.data).toEqual({ n: 1 })
    expect(p.error).toBe('')
  })

  it('reports a failure with its message and can be retried', async () => {
    let fail = true
    const p = usePanel(async () => {
      if (fail) throw new Error('boom')
      return 'fine'
    })
    await p.load()
    expect(p.status).toBe('error')
    expect(p.error).toBe('boom')
    expect(p.loaded).toBe(false)
    fail = false
    await p.load()
    expect(p.status).toBe('ok')
    expect(p.data).toBe('fine')
    expect(p.error).toBe('')
  })

  it('uses a default message when the error has none', async () => {
    const p = usePanel(async () => { throw new Error('') })
    await p.load()
    expect(p.error).toBe('加载失败')
  })

  it('keeps the old data on screen when a refresh fails', async () => {
    let n = 0
    const p = usePanel(async () => {
      n += 1
      if (n === 2) throw new Error('later')
      return n
    })
    await p.load()
    await p.load({ silent: true })
    expect(p.status).toBe('error')
    expect(p.loaded).toBe(true)
    expect(p.data).toBe(1)
  })

  it('a silent refresh of a loaded panel does not flip to loading', async () => {
    const d = deferred()
    let first = true
    const p = usePanel(() => {
      if (first) { first = false; return Promise.resolve('a') }
      return d.promise
    })
    await p.load()
    const run = p.load({ silent: true })
    expect(p.status).toBe('ok')
    d.resolve('b')
    await run
    expect(p.data).toBe('b')
  })

  it('a silent load of an unloaded panel still shows loading', () => {
    const p = usePanel(() => new Promise(() => {}))
    p.load({ silent: true })
    expect(p.status).toBe('loading')
  })

  it('drops the answer of a load that a newer load replaced', async () => {
    const slow = deferred()
    const fast = deferred()
    const queue = [slow, fast]
    const p = usePanel(() => queue.shift().promise)
    const first = p.load()
    const second = p.load()
    fast.resolve('new')
    await second
    slow.resolve('old')
    await first
    expect(p.data).toBe('new')
  })

  it('drops a late failure of a replaced load as well', async () => {
    const slow = deferred()
    const fast = deferred()
    const queue = [slow, fast]
    const p = usePanel(() => queue.shift().promise)
    const first = p.load()
    const second = p.load()
    fast.resolve('ok')
    await second
    slow.reject(new Error('stale failure'))
    await first
    expect(p.status).toBe('ok')
    expect(p.error).toBe('')
  })

  it('ignores a request the router cancelled', async () => {
    const p = usePanel(async () => {
      const e = new Error('cancelled')
      e.aborted = true
      throw e
    })
    await p.load()
    expect(p.status).toBe('idle')
    expect(p.error).toBe('')
  })

  it('a cancelled refresh leaves a loaded panel as it was', async () => {
    let n = 0
    const p = usePanel(async () => {
      n += 1
      if (n === 2) { const e = new Error('x'); e.aborted = true; throw e }
      return 'kept'
    })
    await p.load()
    await p.load({ silent: true })
    expect(p.status).toBe('ok')
    expect(p.data).toBe('kept')
  })

  it('does nothing while disabled, and checks the switch at load time', async () => {
    let on = false
    let calls = 0
    const p = usePanel(async () => { calls += 1; return 1 }, { enabled: () => on })
    await p.load()
    expect(calls).toBe(0)
    expect(p.status).toBe('idle')
    on = true
    await p.load()
    expect(calls).toBe(1)
    expect(p.loaded).toBe(true)
  })

  it('reset forgets the content and drops the answer still on its way', async () => {
    const d = deferred()
    const p = usePanel(() => d.promise, { initial: [] })
    const run = p.load()
    p.reset()
    expect(p.status).toBe('idle')
    expect(p.loaded).toBe(false)
    d.resolve('late')
    await run
    expect(p.loaded).toBe(false)
    expect(p.data).toEqual([])
  })
})
