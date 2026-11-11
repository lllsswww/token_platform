import { reactive } from 'vue'
import { api, setApiHooks } from '../api'
import { describeError } from '../error-codes'

// State behind <ReauthDialog />. api.js calls askPassword() when the server
// answers REAUTH_REQUIRED and askReason() for REASON_REQUIRED; the request is
// replayed when they resolve truthy.
export const reauthState = reactive({
  open: false,
  mode: 'password', // 'password' | 'reason'
  hint: '',
  error: '',
  busy: false,
})

let pending = null // { resolve, promise }

function open(mode, hint) {
  if (pending) return pending.promise // several requests failed at once: one dialog
  Object.assign(reauthState, { open: true, mode, hint: hint || '', error: '', busy: false })
  let resolve
  const promise = new Promise((r) => {
    resolve = r
  })
  pending = { resolve, promise }
  return promise
}

function close(value) {
  reauthState.open = false
  reauthState.busy = false
  const p = pending
  pending = null
  if (p) p.resolve(value)
}

export function askPassword() {
  return open('password', '')
}

export function askReason(hint) {
  return open('reason', hint)
}

// submitReauth checks the password with the server. A wrong password keeps the
// dialog open with the reason shown; success resolves the waiting request.
export async function submitReauth(password) {
  if (!pending || reauthState.mode !== 'password' || reauthState.busy) return
  if (!password) {
    reauthState.error = '请输入密码'
    return
  }
  reauthState.busy = true
  reauthState.error = ''
  try {
    await api.reauth(password)
    close(true)
  } catch (e) {
    reauthState.busy = false
    reauthState.error = describeError(e, '验证失败').message
  }
}

export function submitReason(text) {
  if (!pending || reauthState.mode !== 'reason') return
  const reason = String(text ?? '').trim()
  if ([...reason].length < 4) {
    reauthState.error = '请至少填写 4 个字'
    return
  }
  close(reason)
}

export function cancelReauth() {
  close(pending && reauthState.mode === 'reason' ? '' : false)
}

export function installReauthHooks() {
  setApiHooks({ reauth: askPassword, reason: askReason })
}
