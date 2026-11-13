import { reactive } from 'vue'
import { createIdleTimer, idleTimeoutMinutes } from '../idle'

// State read by IdleDialog.vue.
export const idleState = reactive({ warning: false, remainingSec: 0 })

const ACTIVITY_EVENTS = ['mousemove', 'mousedown', 'keydown', 'touchstart', 'wheel', 'pointerdown']

let timer = null
let detach = null

function reset() {
  idleState.warning = false
  idleState.remainingSec = 0
}

// startIdleWatch begins watching the current user. With minutes <= 0 (the
// default build) it does nothing at all: no timer, no listener.
// onTimeout runs once when the idle time is used up.
export function startIdleWatch({ minutes = idleTimeoutMinutes(), router, onTimeout } = {}) {
  stopIdleWatch()
  if (!(minutes > 0)) return false

  timer = createIdleTimer({
    timeoutMs: minutes * 60000,
    onWarn: (ms) => {
      idleState.warning = true
      idleState.remainingSec = Math.ceil(ms / 1000)
    },
    onTick: (ms) => {
      idleState.remainingSec = Math.ceil(ms / 1000)
    },
    onResume: reset,
    onTimeout: () => {
      reset()
      onTimeout?.()
    },
  })

  const onActivity = () => timer?.activity()
  const onVisible = () => {
    if (typeof document === 'undefined' || !document.hidden) timer?.poke()
  }
  for (const name of ACTIVITY_EVENTS) window.addEventListener(name, onActivity, { passive: true, capture: true })
  document.addEventListener('visibilitychange', onVisible)
  // a route change is an action; polling never changes the route
  const removeHook = router?.afterEach(() => timer?.activity())

  detach = () => {
    for (const name of ACTIVITY_EVENTS) window.removeEventListener(name, onActivity, { capture: true })
    document.removeEventListener('visibilitychange', onVisible)
    removeHook?.()
  }
  timer.start()
  return true
}

export function stopIdleWatch() {
  timer?.stop()
  timer = null
  detach?.()
  detach = null
  reset()
}

// "Keep using" in the countdown dialog.
export function keepIdleSessionAlive() {
  timer?.keepAlive()
}
