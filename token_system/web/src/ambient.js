// The ambient background (orbs, mesh, sheen) follows the pointer through CSS
// variables. Batch 4C: it costs nothing while nothing moves.
//
//   - no requestAnimationFrame loop exists until the pointer moves;
//   - a frame schedules the next one only while the light is still catching up
//     with the pointer; once it has arrived the loop stops by itself;
//   - a hidden tab cancels the pending frame and pauses the CSS animations
//     (class `is-paused`); coming back does not restart anything until the
//     pointer moves again.
//
// createAmbient is framework-free so it can be tested with a fake frame clock.

const EASE = 0.28
const EPSILON = 0.0008
const HOME = { x: 0.5, y: 0.38 }

export function createAmbient({ el, win = window, doc = document, raf, caf } = {}) {
  const requestFrame = raf || ((fn) => win.requestAnimationFrame(fn))
  const cancelFrame = caf || ((id) => win.cancelAnimationFrame(id))
  const p = { tx: HOME.x, ty: HOME.y, x: HOME.x, y: HOME.y, lastX: HOME.x, lastY: HOME.y }
  let frame = 0
  let running = false
  let framesRun = 0

  function apply() {
    if (!el) return
    const px = (p.x - 0.5) * 2
    const py = (p.y - 0.5) * 2
    const vx = (p.x - p.lastX) * 28
    const vy = (p.y - p.lastY) * 28
    const speed = Math.min(1, Math.hypot(vx, vy) * 1.4)
    el.style.setProperty('--mx', `${(p.x * 100).toFixed(3)}%`)
    el.style.setProperty('--my', `${(p.y * 100).toFixed(3)}%`)
    el.style.setProperty('--px', px.toFixed(4))
    el.style.setProperty('--py', py.toFixed(4))
    el.style.setProperty('--speed', speed.toFixed(4))
  }

  function schedule() {
    if (frame || !running || doc.hidden) return
    frame = requestFrame(tick)
  }

  function tick() {
    frame = 0
    framesRun += 1
    p.x += (p.tx - p.x) * EASE
    p.y += (p.ty - p.y) * EASE
    const arrived = Math.abs(p.tx - p.x) <= EPSILON && Math.abs(p.ty - p.y) <= EPSILON
    if (arrived) {
      // the last frame: land exactly on the pointer, at rest (speed 0)
      p.x = p.tx
      p.y = p.ty
      p.lastX = p.x
      p.lastY = p.y
    }
    apply()
    p.lastX = p.x
    p.lastY = p.y
    if (!arrived) schedule()
  }

  function onPointerMove(ev) {
    if (ev.pointerType === 'touch') return
    p.tx = ev.clientX / Math.max(1, win.innerWidth)
    p.ty = ev.clientY / Math.max(1, win.innerHeight)
    el?.classList.add('is-live')
    schedule()
  }

  function onLeave() {
    p.tx = HOME.x
    p.ty = HOME.y
    el?.classList.remove('is-live')
    schedule()
  }

  function onVisibility() {
    if (doc.hidden) {
      if (frame) {
        cancelFrame(frame)
        frame = 0
      }
      el?.classList.add('is-paused')
      return
    }
    el?.classList.remove('is-paused')
    // the light may still be on its way somewhere
    if (p.x !== p.tx || p.y !== p.ty) schedule()
  }

  return {
    start() {
      if (running) return
      running = true
      win.addEventListener('pointermove', onPointerMove, { passive: true })
      doc.documentElement.addEventListener('mouseleave', onLeave)
      doc.addEventListener('visibilitychange', onVisibility)
      if (doc.hidden) el?.classList.add('is-paused')
      apply()
    },
    stop() {
      if (!running) return
      running = false
      win.removeEventListener('pointermove', onPointerMove)
      doc.documentElement.removeEventListener('mouseleave', onLeave)
      doc.removeEventListener('visibilitychange', onVisibility)
      if (frame) {
        cancelFrame(frame)
        frame = 0
      }
      el?.classList.remove('is-live', 'is-paused')
    },
    // true while a frame is pending
    get busy() {
      return frame !== 0
    },
    // number of frames drawn so far (tests)
    get frames() {
      return framesRun
    },
  }
}
