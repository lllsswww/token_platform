import { describe, expect, it, vi } from 'vitest'
import { createAmbient } from './ambient'
import { MOTION_KEY, ambientWanted, normalizeMotionPref, readMotionPref, writeMotionPref } from './motion-pref'

// A frame clock we drive by hand, so "no frame is pending" can be asserted.
function fakeClock() {
  let next = 1
  const queue = new Map()
  return {
    raf: (fn) => {
      const id = next++
      queue.set(id, fn)
      return id
    },
    caf: (id) => queue.delete(id),
    get pending() {
      return queue.size
    },
    step() {
      const jobs = [...queue.values()]
      queue.clear()
      jobs.forEach((fn) => fn())
    },
    // run until nothing is pending (bounded, so a runaway loop fails the test)
    drain(limit = 200) {
      let n = 0
      while (queue.size && n < limit) {
        this.step()
        n += 1
      }
      return n
    },
  }
}

function setup() {
  const clock = fakeClock()
  const el = document.createElement('div')
  const ambient = createAmbient({ el, raf: clock.raf, caf: clock.caf })
  return { clock, el, ambient }
}

function move(x, y) {
  const ev = new Event('pointermove')
  ev.clientX = x
  ev.clientY = y
  ev.pointerType = 'mouse'
  window.dispatchEvent(ev)
}

function setHidden(hidden) {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden })
  document.dispatchEvent(new Event('visibilitychange'))
}

describe('ambient controller', () => {
  it('runs no frame loop at all until the pointer moves', () => {
    const { clock, ambient } = setup()
    ambient.start()
    expect(clock.pending).toBe(0)
    expect(ambient.frames).toBe(0)
    ambient.stop()
  })

  it('animates toward the pointer and then stops by itself', () => {
    const { clock, el, ambient } = setup()
    ambient.start()
    move(800, 300)
    expect(clock.pending).toBe(1)
    expect(el.classList.contains('is-live')).toBe(true)
    const frames = clock.drain()
    expect(frames).toBeGreaterThan(1)
    expect(frames).toBeLessThan(80)
    expect(clock.pending).toBe(0)
    expect(ambient.busy).toBe(false)
    // it arrived exactly where the pointer is
    const px = parseFloat(el.style.getPropertyValue('--px'))
    expect(px).toBeCloseTo((800 / window.innerWidth - 0.5) * 2, 3)
    expect(parseFloat(el.style.getPropertyValue('--speed'))).toBe(0)
    ambient.stop()
  })

  it('stays idle for as long as the pointer is still', () => {
    const { clock, ambient } = setup()
    ambient.start()
    move(100, 100)
    clock.drain()
    const drawn = ambient.frames
    // nothing is scheduled any more, however long we wait
    for (let i = 0; i < 50; i++) clock.step()
    expect(ambient.frames).toBe(drawn)
    expect(clock.pending).toBe(0)
    ambient.stop()
  })

  it('does not stack frames when the pointer moves several times', () => {
    const { clock, ambient } = setup()
    ambient.start()
    move(10, 10)
    move(20, 20)
    move(30, 30)
    expect(clock.pending).toBe(1)
    ambient.stop()
  })

  it('a hidden tab cancels the pending frame, pauses the CSS animation and ignores the pointer', () => {
    const { clock, el, ambient } = setup()
    ambient.start()
    move(500, 200)
    expect(clock.pending).toBe(1)
    setHidden(true)
    expect(clock.pending).toBe(0)
    expect(el.classList.contains('is-paused')).toBe(true)
    move(600, 250)
    expect(clock.pending).toBe(0)
    setHidden(false)
    expect(el.classList.contains('is-paused')).toBe(false)
    // the light had not arrived: it picks up again, then stops
    expect(clock.pending).toBe(1)
    clock.drain()
    expect(clock.pending).toBe(0)
    ambient.stop()
  })

  it('returns home when the pointer leaves the window, then stops', () => {
    const { clock, el, ambient } = setup()
    ambient.start()
    move(900, 600)
    clock.drain()
    document.documentElement.dispatchEvent(new Event('mouseleave'))
    expect(el.classList.contains('is-live')).toBe(false)
    expect(clock.pending).toBe(1)
    clock.drain()
    expect(parseFloat(el.style.getPropertyValue('--mx'))).toBeCloseTo(50, 1)
    expect(clock.pending).toBe(0)
    ambient.stop()
  })

  it('ignores touch pointers', () => {
    const { clock, ambient } = setup()
    ambient.start()
    const ev = new Event('pointermove')
    ev.clientX = 10
    ev.clientY = 10
    ev.pointerType = 'touch'
    window.dispatchEvent(ev)
    expect(clock.pending).toBe(0)
    ambient.stop()
  })

  it('stop() removes every listener and cancels the frame', () => {
    const { clock, el, ambient } = setup()
    const add = vi.spyOn(window, 'addEventListener')
    ambient.start()
    move(300, 300)
    expect(clock.pending).toBe(1)
    ambient.stop()
    expect(clock.pending).toBe(0)
    expect(el.classList.contains('is-live')).toBe(false)
    move(400, 400)
    expect(clock.pending).toBe(0)
    add.mockRestore()
  })

  it('start() twice does not double the listeners', () => {
    const { clock, ambient } = setup()
    ambient.start()
    ambient.start()
    move(300, 300)
    expect(clock.pending).toBe(1)
    ambient.stop()
    move(310, 310)
    expect(clock.pending).toBe(0)
  })
})

describe('motion preference', () => {
  function memory() {
    const data = {}
    return {
      getItem: (k) => (k in data ? data[k] : null),
      setItem: (k, v) => { data[k] = String(v) },
      removeItem: (k) => { delete data[k] },
      data,
    }
  }

  it('the console is quiet by default; login pages and the portal home are not', () => {
    expect(ambientWanted({ pref: 'auto' })).toBe(false)
    expect(ambientWanted({ pref: 'auto', authPage: true })).toBe(true)
    expect(ambientWanted({ pref: 'auto', portalHome: true })).toBe(true)
    // a missing preference is the default one
    expect(ambientWanted({})).toBe(false)
  })

  it('"on" shows it everywhere, "off" nowhere', () => {
    expect(ambientWanted({ pref: 'on' })).toBe(true)
    expect(ambientWanted({ pref: 'off', authPage: true })).toBe(false)
    expect(ambientWanted({ pref: 'off', portalHome: true })).toBe(false)
  })

  it('the operating system "reduce motion" setting beats every choice', () => {
    expect(ambientWanted({ pref: 'on', reduced: true })).toBe(false)
    expect(ambientWanted({ pref: 'auto', authPage: true, reduced: true })).toBe(false)
  })

  it('stores only a real choice and falls back to the default for junk', () => {
    const s = memory()
    expect(readMotionPref(s)).toBe('auto')
    writeMotionPref('on', s)
    expect(s.data[MOTION_KEY]).toBe('on')
    expect(readMotionPref(s)).toBe('on')
    writeMotionPref('auto', s)
    expect(MOTION_KEY in s.data).toBe(false)
    s.setItem(MOTION_KEY, 'blink')
    expect(readMotionPref(s)).toBe('auto')
    expect(normalizeMotionPref(undefined)).toBe('auto')
    expect(writeMotionPref('nonsense', s)).toBe('auto')
  })

  it('survives a storage that throws', () => {
    const broken = { getItem() { throw new Error('denied') }, setItem() { throw new Error('denied') }, removeItem() { throw new Error('denied') } }
    expect(readMotionPref(broken)).toBe('auto')
    expect(writeMotionPref('off', broken)).toBe('off')
  })
})
