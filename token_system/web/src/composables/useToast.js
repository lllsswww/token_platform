import { reactive } from 'vue'
import { describeError } from '../error-codes'

// One shared list; <Toast /> renders it. Errors stay until closed (they may
// carry a request id someone wants to copy), the rest fade out.
export const toasts = reactive([])

let seq = 0
const LIFETIME = { success: 3500, info: 4500, error: 0 }

export function dismissToast(id) {
  const i = toasts.findIndex((t) => t.id === id)
  if (i >= 0) toasts.splice(i, 1)
}

export function clearToasts() {
  toasts.splice(0, toasts.length)
}

function push(kind, message, extra = {}) {
  const id = ++seq
  toasts.push({ id, kind, message, hint: '', requestId: '', ...extra })
  const ms = extra.timeout ?? LIFETIME[kind] ?? 0
  if (ms > 0 && typeof setTimeout === 'function') setTimeout(() => dismissToast(id), ms)
  return id
}

export function useToast() {
  return {
    success: (message, opts) => push('success', message, opts),
    info: (message, opts) => push('info', message, opts),
    // error() takes a message or whatever api.js threw. A request the user
    // cancelled (step-up dialog dismissed) is not an error worth a toast.
    error(errOrMessage, fallback) {
      if (typeof errOrMessage === 'string') return push('error', errOrMessage)
      const d = describeError(errOrMessage, fallback)
      if (d.cancelled) return 0
      return push('error', d.message, { hint: d.hint, requestId: d.requestId, code: d.code })
    },
    dismiss: dismissToast,
  }
}

export async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    return false
  }
}
