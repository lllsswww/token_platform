import { ref } from 'vue'
import { normalizeMotionPref, readMotionPref, writeMotionPref } from '../motion-pref'

// One shared value for the whole app: the sidebar setting and App.vue read the
// same ref.
const pref = ref(readMotionPref())

export function setMotionPref(next) {
  pref.value = writeMotionPref(normalizeMotionPref(next))
}

export function useMotion() {
  return { pref, set: setMotionPref }
}

// tests
export function reloadMotionPref() {
  pref.value = readMotionPref()
}
