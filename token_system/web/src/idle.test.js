import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createIdleTimer, idleTimeoutMinutes } from './idle'
import { idleState, keepIdleSessionAlive, startIdleWatch, stopIdleWatch } from './composables/useIdleSession'

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-11-12T08:00:00Z'))
})

afterEach(() => {
  stopIdleWatch()
  vi.useRealTimers()
  vi.restoreAllMocks()
})

const SEC = 1000
const MIN = 60 * SEC

describe('idleTimeoutMinutes', () => {
  it('is 0 (off) unless the value is a positive number', () => {
    expect(idleTimeoutMinutes(undefined)).toBe(0)
    expect(idleTimeoutMinutes('')).toBe(0)
    expect(idleTimeoutMinutes('0')).toBe(0)
    expect(idleTimeoutMinutes('abc')).toBe(0)
    expect(idleTimeoutMinutes('-5')).toBe(0)
    expect(idleTimeoutMinutes('0.5')).toBe(0)
  })

  it('reads whole minutes', () => {
    expect(idleTimeoutMinutes('1')).toBe(1)
    expect(idleTimeoutMinutes('30')).toBe(30)
    expect(idleTimeoutMinutes(15)).toBe(15)
    expect(idleTimeoutMinutes('2.9')).toBe(2)
  })

  it('the default build (no VITE_IDLE_TIMEOUT_MIN) means off', () => {
    expect(idleTimeoutMinutes()).toBe(0)
  })
})

describe('createIdleTimer', () => {
  function make(timeoutMs = 5 * MIN) {
    const log = []
    const timer = createIdleTimer({
      timeoutMs,
      onWarn: (ms) => log.push(['warn', ms]),
      onTick: (ms) => log.push(['tick', ms]),
      onResume: () => log.push(['resume']),
      onTimeout: () => log.push(['timeout']),
    })
    return { timer, log }
  }

  it('warns for the last 60 seconds, then times out', () => {
    const { timer, log } = make(5 * MIN)
    timer.start()
    vi.advanceTimersByTime(4 * MIN - 1)
    expect(log).toEqual([])
    vi.advanceTimersByTime(1)
    expect(log[0]).toEqual(['warn', 60 * SEC])
    expect(timer.warning).toBe(true)
    vi.advanceTimersByTime(60 * SEC)
    expect(log.at(-1)).toEqual(['timeout'])
    expect(log.filter((e) => e[0] === 'timeout')).toHaveLength(1)
    expect(timer.running).toBe(false)
  })

  it('counts down once a second', () => {
    const { timer, log } = make(5 * MIN)
    timer.start()
    vi.advanceTimersByTime(4 * MIN)
    vi.advanceTimersByTime(3 * SEC)
    const remaining = log.filter((e) => e[0] === 'tick').map((e) => e[1] / SEC)
    expect(remaining.slice(0, 4)).toEqual([60, 59, 58, 57])
  })

  it('activity before the warning pushes the deadline back', () => {
    const { timer, log } = make(5 * MIN)
    timer.start()
    vi.advanceTimersByTime(3 * MIN)
    timer.activity()
    vi.advanceTimersByTime(3 * MIN) // 6 minutes since start, 3 since the action
    expect(log).toEqual([])
    vi.advanceTimersByTime(1 * MIN) // 4 minutes idle: warning
    expect(timer.warning).toBe(true)
  })

  it('activity during the countdown does not cancel it (only keepAlive does)', () => {
    const { timer, log } = make(5 * MIN)
    timer.start()
    vi.advanceTimersByTime(4 * MIN + 10 * SEC)
    expect(timer.warning).toBe(true)
    timer.activity() // the mouse moving towards the button
    vi.advanceTimersByTime(60 * SEC)
    expect(log.at(-1)).toEqual(['timeout'])
  })

  it('keepAlive closes the countdown and restarts the full period', () => {
    const { timer, log } = make(5 * MIN)
    timer.start()
    vi.advanceTimersByTime(4 * MIN + 30 * SEC)
    timer.keepAlive()
    expect(timer.warning).toBe(false)
    expect(log.at(-1)).toEqual(['resume'])
    vi.advanceTimersByTime(4 * MIN - 1)
    expect(log.filter((e) => e[0] === 'timeout')).toHaveLength(0)
    expect(timer.warning).toBe(false)
    vi.advanceTimersByTime(1 + 60 * SEC)
    expect(log.at(-1)).toEqual(['timeout'])
  })

  it('a 1 minute timeout still has an idle stretch before the countdown (activity can reset it)', () => {
    const { timer, log } = make(1 * MIN)
    timer.start()
    vi.advanceTimersByTime(20 * SEC)
    timer.activity()
    vi.advanceTimersByTime(20 * SEC)
    expect(log).toEqual([]) // 20 s idle: no countdown yet
    vi.advanceTimersByTime(10 * SEC)
    expect(log[0][0]).toBe('warn') // 30 s idle: 30 s countdown
    expect(log[0][1]).toBe(30 * SEC)
    vi.advanceTimersByTime(30 * SEC)
    expect(log.at(-1)).toEqual(['timeout'])
  })

  it('poke() after a long pause (laptop sleep) times out at once', () => {
    const { timer, log } = make(5 * MIN)
    timer.start()
    vi.setSystemTime(Date.now() + 20 * MIN) // timers did not fire while asleep
    timer.poke()
    expect(log.at(-1)).toEqual(['timeout'])
  })

  it('stop() cancels everything', () => {
    const { timer, log } = make(5 * MIN)
    timer.start()
    timer.stop()
    vi.advanceTimersByTime(30 * MIN)
    expect(log).toEqual([])
  })
})

describe('useIdleSession (the wiring)', () => {
  const fire = (name, target = window) => target.dispatchEvent(new Event(name, { bubbles: true }))

  it('off (minutes 0): no timer and no listener at all', () => {
    const add = vi.spyOn(window, 'addEventListener')
    const onTimeout = vi.fn()
    expect(startIdleWatch({ minutes: 0, onTimeout })).toBe(false)
    expect(add).not.toHaveBeenCalled()
    expect(vi.getTimerCount()).toBe(0)
    vi.advanceTimersByTime(24 * 60 * MIN)
    expect(onTimeout).not.toHaveBeenCalled()
    expect(idleState.warning).toBe(false)
  })

  it('1 minute: no action in the window ends in the countdown, then onTimeout', () => {
    const onTimeout = vi.fn()
    startIdleWatch({ minutes: 1, onTimeout })
    vi.advanceTimersByTime(29 * SEC)
    expect(idleState.warning).toBe(false)
    vi.advanceTimersByTime(1 * SEC)
    expect(idleState.warning).toBe(true)
    expect(idleState.remainingSec).toBe(30)
    vi.advanceTimersByTime(10 * SEC)
    expect(idleState.remainingSec).toBe(20)
    vi.advanceTimersByTime(20 * SEC)
    expect(onTimeout).toHaveBeenCalledTimes(1)
    expect(idleState.warning).toBe(false)
  })

  it.each(['mousemove', 'mousedown', 'keydown', 'touchstart', 'wheel', 'pointerdown'])('%s resets the timer', (name) => {
    const onTimeout = vi.fn()
    startIdleWatch({ minutes: 1, onTimeout })
    vi.advanceTimersByTime(25 * SEC)
    fire(name)
    vi.advanceTimersByTime(25 * SEC)
    expect(idleState.warning).toBe(false) // would have been counting down without the action
    vi.advanceTimersByTime(40 * SEC)
    expect(onTimeout).toHaveBeenCalledTimes(1)
  })

  it('a route change counts as an action', () => {
    let hook = null
    const router = { afterEach: (fn) => { hook = fn; return () => { hook = null } } }
    startIdleWatch({ minutes: 1, router, onTimeout: vi.fn() })
    vi.advanceTimersByTime(25 * SEC)
    hook()
    vi.advanceTimersByTime(25 * SEC)
    expect(idleState.warning).toBe(false)
    stopIdleWatch()
    expect(hook).toBeNull()
  })

  it('background polling does not reset the timer (it fires no DOM event)', () => {
    const onTimeout = vi.fn()
    const poll = vi.fn()
    startIdleWatch({ minutes: 1, onTimeout })
    let polling = true
    const loop = () => {
      if (!polling) return
      poll()
      setTimeout(loop, 5 * SEC)
    }
    setTimeout(loop, 5 * SEC) // a page refreshing itself, like usePolling does
    vi.advanceTimersByTime(60 * SEC)
    polling = false
    expect(poll.mock.calls.length).toBeGreaterThanOrEqual(10)
    expect(onTimeout).toHaveBeenCalledTimes(1)
  })

  it('"keep using" resets and closes the countdown; ignoring it logs out', () => {
    const onTimeout = vi.fn()
    startIdleWatch({ minutes: 1, onTimeout })
    vi.advanceTimersByTime(40 * SEC)
    expect(idleState.warning).toBe(true)
    keepIdleSessionAlive()
    expect(idleState.warning).toBe(false)
    vi.advanceTimersByTime(29 * SEC)
    expect(idleState.warning).toBe(false)
    expect(onTimeout).not.toHaveBeenCalled()
    vi.advanceTimersByTime(31 * SEC)
    expect(onTimeout).toHaveBeenCalledTimes(1)
  })

  it('stop removes the listeners and the timer', () => {
    const remove = vi.spyOn(window, 'removeEventListener')
    const onTimeout = vi.fn()
    startIdleWatch({ minutes: 1, onTimeout })
    stopIdleWatch()
    expect(remove).toHaveBeenCalled()
    expect(vi.getTimerCount()).toBe(0)
    vi.advanceTimersByTime(10 * MIN)
    expect(onTimeout).not.toHaveBeenCalled()
  })
})
