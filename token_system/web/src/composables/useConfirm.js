import { reactive } from 'vue'

// Three levels of confirmation:
//   normal  one click
//   caution shows what will be affected (impact lines)
//   danger  the user must type `expect` (an object name or number) to continue;
//           without `expect` it degrades to caution rather than to a bare click
//
// Always call it through the returned name `ask`, never `confirm`, so that
// searching for the browser's native confirm dialog stays meaningful.
export const confirmState = reactive({
  open: false,
  level: 'normal',
  title: '',
  message: '',
  impact: [],
  expect: '',
  confirmText: '确定',
  cancelText: '取消',
})

let pending = null

export function normalizeConfirm(opts = {}) {
  const o = typeof opts === 'string' ? { message: opts } : opts
  let level = ['normal', 'caution', 'danger'].includes(o.level) ? o.level : 'normal'
  const expect = String(o.expect ?? '').trim()
  if (level === 'danger' && !expect) level = 'caution'
  if (level === 'normal' && Array.isArray(o.impact) && o.impact.length) level = 'caution'
  return {
    level,
    title: o.title || (level === 'danger' ? '危险操作' : '请确认'),
    message: o.message || '',
    impact: Array.isArray(o.impact) ? o.impact.filter(Boolean).map(String) : [],
    expect: level === 'danger' ? expect : '',
    confirmText: o.confirmText || (level === 'danger' ? '确认执行' : '确定'),
    cancelText: o.cancelText || '取消',
  }
}

// typedMatches is the gate for the danger level.
export function typedMatches(expect, typed) {
  return String(expect ?? '').trim() !== '' && String(typed ?? '').trim() === String(expect).trim()
}

export function ask(opts) {
  if (pending) pending(false)
  Object.assign(confirmState, normalizeConfirm(opts), { open: true })
  return new Promise((resolve) => {
    pending = resolve
  })
}

export function settleConfirm(ok) {
  confirmState.open = false
  const done = pending
  pending = null
  if (done) done(!!ok)
}

// ---- askText: the replacement for the browser's native text prompt ----------------
// Resolves to the trimmed text, or `null` when the user cancels. Callers MUST
// stop on null; never continue with a fallback value (a cancelled "reject
// reason" prompt must not still send the rejection).
export const textState = reactive({
  open: false,
  title: '',
  message: '',
  label: '',
  value: '',
  required: true,
  minLength: 0,
  maxLength: 200,
  multiline: false,
  confirmText: '确定',
  cancelText: '取消',
})

let pendingText = null

export function normalizeText(opts = {}) {
  const o = typeof opts === 'string' ? { label: opts } : opts
  const maxLength = Number.isFinite(o.maxLength) && o.maxLength > 0 ? Math.floor(o.maxLength) : 200
  const minLength = Number.isFinite(o.minLength) && o.minLength > 0 ? Math.floor(o.minLength) : 0
  const required = o.required !== false
  return {
    title: o.title || '请输入',
    message: o.message || '',
    label: o.label || '',
    value: String(o.initial ?? '').slice(0, maxLength),
    required,
    minLength: Math.min(minLength, maxLength),
    maxLength,
    multiline: !!o.multiline,
    confirmText: o.confirmText || '确定',
    cancelText: o.cancelText || '取消',
  }
}

// textValid is the gate for the confirm button. Length counts characters of the
// trimmed text (code points, so a Chinese reason of 4 characters is 4).
export function textValid(state, typed) {
  const n = Array.from(String(typed ?? '').trim()).length
  if (n === 0) return !state.required && state.minLength === 0
  if (n < state.minLength) return false
  return n <= state.maxLength
}

export function askText(opts) {
  if (pendingText) pendingText(null)
  Object.assign(textState, normalizeText(opts), { open: true })
  return new Promise((resolve) => {
    pendingText = resolve
  })
}

// settleText(true, typed) submits (ignored while invalid); settleText(false) cancels.
export function settleText(ok, typed) {
  if (ok && !textValid(textState, typed)) return false
  textState.open = false
  const done = pendingText
  pendingText = null
  if (done) done(ok ? String(typed ?? '').trim() : null)
  return true
}

export function useConfirm() {
  return { ask, askText }
}
