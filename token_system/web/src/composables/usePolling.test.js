import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { createPoller, failWhen, MAX_BACKOFF_MS, usePolling } from './usePolling'

function setHidden(value) {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => value })
  document.dispatchEvent(new Event('visibilitychange'))
}

beforeEach(() => {
  vi.useFakeTimers()
  setHidden(false)
})
afterEach(() => {
  vi.useRealTimers()
  setHidden(false)
})

describe('createPoller', () => {
  it('calls fn once per interval and stops on stop()', async () => {
    const fn = vi.fn().mockResolvedValue()
    const p = createPoller(fn, { interval: 1000 })
    p.start()
    expect(fn).not.toHaveBeenCalled() // the page does its own first load
    await vi.advanceTimersByTimeAsync(3000)
    expect(fn).toHaveBeenCalledTimes(3)
    p.stop()
    await vi.advanceTimersByTimeAsync(5000)
    expect(fn).toHaveBeenCalledTimes(3)
  })

  it('immediate runs fn at start', async () => {
    const fn = vi.fn().mockResolvedValue()
    const p = createPoller(fn, { interval: 1000, immediate: true })
    p.start()
    await vi.advanceTimersByTimeAsync(0)
    expect(fn).toHaveBeenCalledTimes(1)
    p.stop()
  })

  it('makes no request while the tab is hidden and refreshes at once when it returns', async () => {
    const fn = vi.fn().mockResolvedValue()
    const p = createPoller(fn, { interval: 1000 })
    p.start()
    await vi.advanceTimersByTimeAsync(1000)
    expect(fn).toHaveBeenCalledTimes(1)

    setHidden(true)
    await vi.advanceTimersByTimeAsync(10 * 60 * 1000)
    expect(fn).toHaveBeenCalledTimes(1) // ten silent minutes

    setHidden(false)
    await vi.advanceTimersByTimeAsync(0)
    expect(fn).toHaveBeenCalledTimes(2) // catch-up straight away
    await vi.advanceTimersByTimeAsync(1000)
    expect(fn).toHaveBeenCalledTimes(3) // and the rhythm continues
    p.stop()
  })

  it('does not pause when whenVisible is false', async () => {
    const fn = vi.fn().mockResolvedValue()
    const p = createPoller(fn, { interval: 1000, whenVisible: false })
    p.start()
    setHidden(true)
    await vi.advanceTimersByTimeAsync(3000)
    expect(fn).toHaveBeenCalledTimes(3)
    p.stop()
  })

  it('backs off exponentially to 60 s and recovers after a success', async () => {
    let fail = true
    const fn = vi.fn(async () => {
      if (fail) throw new Error('down')
    })
    const p = createPoller(fn, { interval: 5000 })
    p.start()
    const delays = []
    for (let i = 0; i < 6; i++) {
      await vi.advanceTimersByTimeAsync(p.nextDelay)
      delays.push(p.nextDelay)
    }
    // 5s base: after 1..6 failures the wait is 10, 20, 40, 60, 60, 60
    expect(delays).toEqual([10000, 20000, 40000, MAX_BACKOFF_MS, MAX_BACKOFF_MS, MAX_BACKOFF_MS])
    expect(MAX_BACKOFF_MS).toBe(60000)
    expect(p.failures).toBe(6)

    fail = false
    await vi.advanceTimersByTimeAsync(MAX_BACKOFF_MS)
    expect(p.failures).toBe(0)
    expect(p.nextDelay).toBe(5000)
    p.stop()
  })

  it('does not back off when backoff is false', async () => {
    const fn = vi.fn().mockRejectedValue(new Error('down'))
    const p = createPoller(fn, { interval: 1000, backoff: false })
    p.start()
    await vi.advanceTimersByTimeAsync(3000)
    expect(fn).toHaveBeenCalledTimes(3)
    expect(p.nextDelay).toBe(1000)
    p.stop()
  })

  it('a request cancelled by a route change is not a failure', async () => {
    const fn = vi.fn().mockRejectedValue(Object.assign(new Error('cancelled'), { aborted: true }))
    const p = createPoller(fn, { interval: 1000 })
    p.start()
    await vi.advanceTimersByTimeAsync(1000)
    expect(p.failures).toBe(0)
    p.stop()
  })

  it('never overlaps two calls of a slow fn', async () => {
    let running = 0
    let peak = 0
    const fn = vi.fn(async () => {
      running++
      peak = Math.max(peak, running)
      await new Promise((r) => setTimeout(r, 2500))
      running--
    })
    const p = createPoller(fn, { interval: 1000 })
    p.start()
    await vi.advanceTimersByTimeAsync(12000)
    expect(peak).toBe(1)
    p.stop()
  })

  it('trigger() runs now and restarts the wait; stop() removes the listener', async () => {
    const fn = vi.fn().mockResolvedValue()
    const p = createPoller(fn, { interval: 1000 })
    p.start()
    p.trigger()
    await vi.advanceTimersByTimeAsync(0)
    expect(fn).toHaveBeenCalledTimes(1)
    p.stop()
    setHidden(true)
    setHidden(false)
    await vi.advanceTimersByTimeAsync(5000)
    expect(fn).toHaveBeenCalledTimes(1)
  })
})

describe('failWhen', () => {
  it('turns a page-level error state into a failure the poller can see', async () => {
    const error = { value: '' }
    const refresh = vi.fn(async () => { error.value = 'boom' })
    const p = createPoller(failWhen(refresh, () => !!error.value), { interval: 1000 })
    p.start()
    await vi.advanceTimersByTimeAsync(1000)
    expect(p.failures).toBe(1)
    error.value = ''
    refresh.mockImplementation(async () => { error.value = '' })
    await vi.advanceTimersByTimeAsync(p.nextDelay)
    expect(p.failures).toBe(0)
    p.stop()
  })
})

describe('usePolling in a component', () => {
  it('starts on mount and stops on unmount', async () => {
    const fn = vi.fn().mockResolvedValue()
    const Page = defineComponent({
      setup() {
        usePolling(fn, { interval: 1000 })
        return () => h('div')
      },
    })
    const wrapper = mount(Page)
    await vi.advanceTimersByTimeAsync(2000)
    expect(fn).toHaveBeenCalledTimes(2)
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(5000)
    expect(fn).toHaveBeenCalledTimes(2)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('autoStart: false waits for start()', async () => {
    const fn = vi.fn().mockResolvedValue()
    let poll
    const Page = defineComponent({
      setup() {
        poll = usePolling(fn, { interval: 1000, autoStart: false })
        return () => h('div')
      },
    })
    const wrapper = mount(Page)
    await vi.advanceTimersByTimeAsync(3000)
    expect(fn).not.toHaveBeenCalled()
    poll.start()
    await vi.advanceTimersByTimeAsync(1000)
    expect(fn).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })
})