import { reactive } from 'vue'

// Three levels of confirmation:
//   normal  one click
//   caution shows what will be affected (impact lines)
//   danger  the user must type `expect` (an object name or number) to continue;
//           without `expect` it degrades to caution rather than to a bare click
//
// Always call it through the returned name `ask`, never `confirm`, so that
// searching for the browser's confirm() stays meaningful.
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

export function useConfirm() {
  return { ask }
}
