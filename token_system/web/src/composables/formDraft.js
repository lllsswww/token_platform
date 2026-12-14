import { computed, inject, ref } from 'vue'
import * as vueRouter from 'vue-router'
import { session } from '../auth'
import { useToast } from './useToast'

// Passwords and upstream keys stay in the open form so a close can still ask,
// but they are never written into the persisted draft.
export const SECRET_KEYS = ['password', 'credential', 'extraKey', 'client_secret', 'apiKey']

const PREFIX = 'token-ops.form-draft.v1'

let bodyLocks = 0

export function lockBody(on) {
  if (typeof document === 'undefined') return
  bodyLocks += on ? 1 : -1
  if (bodyLocks < 0) bodyLocks = 0
  document.body.classList.toggle('form-modal-open', bodyLocks > 0)
}

export function canonicalize(value) {
  if (Array.isArray(value)) return value.map(canonicalize)
  if (value && typeof value === 'object') {
    const out = {}
    for (const key of Object.keys(value).sort()) {
      const item = value[key]
      if (typeof item === 'function') continue
      out[key] = item === undefined ? '' : canonicalize(item)
    }
    return out
  }
  if (typeof value === 'number' && !Number.isFinite(value)) return null
  return value
}

export function formSnapshot(value) {
  return JSON.stringify(canonicalize(value))
}

export function stripSecrets(value) {
  if (Array.isArray(value)) return value.map(stripSecrets)
  if (value && typeof value === 'object') {
    const out = {}
    for (const key of Object.keys(value)) {
      if (SECRET_KEYS.includes(key)) continue
      out[key] = stripSecrets(value[key])
    }
    return out
  }
  return value
}

export function draftStorageKey(scope, userId) {
  return `${PREFIX}:${userId || 0}:${scope}`
}

export function splitDraftSlot(slot) {
  const text = String(slot || '')
  const i = text.indexOf(':')
  if (i < 0) return { kind: text, id: '' }
  return { kind: text.slice(0, i), id: text.slice(i + 1) }
}

export function readDraftMap(storage, scope, userId) {
  try {
    const raw = storage.getItem(draftStorageKey(scope, userId))
    if (!raw) return {}
    const parsed = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {}
    const out = {}
    for (const [slot, entry] of Object.entries(parsed)) {
      if (!entry || typeof entry !== 'object' || Array.isArray(entry)) continue
      out[slot] = {
        slot,
        title: String(entry.title || '未命名草稿'),
        hint: String(entry.hint || ''),
        savedAt: String(entry.savedAt || ''),
        payload: entry.payload && typeof entry.payload === 'object' ? entry.payload : {},
      }
    }
    return out
  } catch {
    return {}
  }
}

export function writeDraftMap(storage, scope, userId, map) {
  const key = draftStorageKey(scope, userId)
  if (!map || !Object.keys(map).length) {
    storage.removeItem(key)
    return
  }
  storage.setItem(key, JSON.stringify(map))
}

export function draftAge(iso, now = Date.now()) {
  const t = Date.parse(iso)
  if (Number.isNaN(t)) return ''
  const min = Math.floor(Math.max(0, now - t) / 60000)
  if (min < 1) return '刚刚'
  if (min < 60) return `${min} 分钟前`
  const hr = Math.round(min / 60)
  if (hr < 24) return `${hr} 小时前`
  return `${Math.round(hr / 24)} 天前`
}

// One revision per scope and storage, so a dock on the page and a modal in a
// child editor notice the same save.
const revisionBuckets = new Map()

function draftRevision(scope, storage) {
  let bucket = revisionBuckets.get(scope)
  if (!bucket) {
    bucket = new WeakMap()
    revisionBuckets.set(scope, bucket)
  }
  let rev = bucket.get(storage)
  if (!rev) {
    rev = ref(0)
    bucket.set(storage, rev)
  }
  return rev
}

export function useFormDrafts(scope, storage = localStorage) {
  const revision = draftRevision(scope, storage)
  const userId = computed(() => session.user?.id || 0)
  const drafts = computed(() => {
    revision.value
    const map = readDraftMap(storage, scope, userId.value)
    return Object.values(map).sort((a, b) => String(b.savedAt).localeCompare(String(a.savedAt)))
  })

  function save(slot, { title, hint, payload }) {
    try {
      const map = readDraftMap(storage, scope, userId.value)
      map[slot] = {
        slot,
        title: title || '未命名草稿',
        hint: hint || '',
        savedAt: new Date().toISOString(),
        payload: canonicalize(stripSecrets(payload)),
      }
      writeDraftMap(storage, scope, userId.value, map)
      revision.value += 1
      return true
    } catch {
      return false
    }
  }

  function drop(slot) {
    try {
      const map = readDraftMap(storage, scope, userId.value)
      delete map[slot]
      writeDraftMap(storage, scope, userId.value, map)
      revision.value += 1
      return true
    } catch {
      return false
    }
  }

  function get(slot) {
    revision.value
    return readDraftMap(storage, scope, userId.value)[slot] || null
  }

  return { drafts, save, drop, get }
}

export function useDraftSession(scope, storage) {
  const book = useFormDrafts(scope, storage)
  const baseline = ref('')
  const resumed = ref(false)

  function arm(payload, fromDraft = false) {
    baseline.value = formSnapshot(payload)
    resumed.value = !!fromDraft
  }

  function dirty(payload) {
    return formSnapshot(payload) !== baseline.value
  }

  function keep(slot, meta) {
    const ok = book.save(slot, meta)
    if (ok) resumed.value = true
    return ok
  }

  function abandon(slot) {
    if (resumed.value) book.drop(slot)
    resumed.value = false
  }

  function settle(slot) {
    book.drop(slot)
    resumed.value = false
  }

  return { book, resumed, arm, dirty, keep, abandon, settle }
}

export function useLeaveGuard() {
  const pending = ref(null)

  function requestLeave(dirty, requestClose, action) {
    if (!dirty) {
      action()
      return
    }
    pending.value = action
    if (typeof requestClose === 'function') requestClose()
    else pending.value = null
  }

  function finish() {
    const action = pending.value
    pending.value = null
    if (action) action()
  }

  function stay() {
    pending.value = null
  }

  return { requestLeave, finish, stay }
}

// One draft book and one close guard for a page. Each form calls track().
// Template bindings that must unwrap (drafts, resumed, dirty, the modal ref)
// have to be copied to top-level consts; a ref nested in this object does not
// unwrap in the template.
export function useDraftPage(scope, storage) {
  const sessionDraft = useDraftSession(scope, storage)
  const leave = useLeaveGuard()
  const toast = useToast()
  const tracks = []

  function isDirtyTrack(track) {
    return track.isOpen() && track.dirty.value
  }

  const anyOpen = computed(() => tracks.some((track) => track.isOpen()))

  function requestLeave(action) {
    const hit = tracks.find(isDirtyTrack)
    if (!hit) {
      action()
      return
    }
    leave.requestLeave(true, () => hit.modal.value?.requestClose(), action)
  }

  function closeQuiet(track) {
    if (track.setOpen) track.setOpen(false)
    else if (track.open) track.open.value = false
  }

  function resume(entry) {
    requestLeave(() => {
      const { kind } = splitDraftSlot(entry?.slot)
      const hit = tracks.find((track) => track.kind === kind)
      if (!hit) return
      for (const track of tracks) {
        if (track !== hit && track.isOpen()) closeQuiet(track)
      }
      hit.apply(entry.payload || {})
    })
  }

  function drop(entry) {
    sessionDraft.book.drop(entry?.slot)
  }

  // A test mock that does not export the router symbols throws on access.
  // Pages mounted outside a route simply skip the leave guard.
  let router = null
  let matched = null
  try {
    if (vueRouter.routerKey) router = inject(vueRouter.routerKey, null)
    if (vueRouter.matchedRouteKey) matched = inject(vueRouter.matchedRouteKey, null)
  } catch {
    router = null
    matched = null
  }
  if (router && matched?.value && typeof vueRouter.onBeforeRouteLeave === 'function') {
    vueRouter.onBeforeRouteLeave((to) => {
      if (!tracks.some(isDirtyTrack)) return true
      requestLeave(() => router.push(to.fullPath))
      return false
    })
  }

  function track(spec) {
    const modal = ref(null)
    const dirty = computed(() => {
      const open = spec.isOpen ? spec.isOpen() : !!spec.open?.value
      return open && sessionDraft.dirty(spec.payload())
    })
    const secret = computed(() => (typeof spec.secret === 'function' ? !!spec.secret() : !!spec.secret))

    function isOpen() {
      return spec.isOpen ? !!spec.isOpen() : !!spec.open?.value
    }

    function setClosed() {
      if (spec.setOpen) spec.setOpen(false)
      else if (spec.open) spec.open.value = false
    }

    function present(fromDraft) {
      if (spec.setOpen) spec.setOpen(true)
      else if (spec.open) spec.open.value = true
      sessionDraft.arm(spec.payload(), fromDraft)
    }

    function openFresh(fill) {
      requestLeave(() => {
        if (typeof fill === 'function') fill()
        present(false)
      })
    }

    function apply(payload) {
      spec.apply(payload || {})
      present(true)
    }

    function onClose(reason) {
      if (reason === 'discard') sessionDraft.abandon(spec.slot())
      setClosed()
      spec.afterClose?.()
      leave.finish()
    }

    function onDraft() {
      const ok = sessionDraft.keep(spec.slot(), {
        title: spec.title(),
        hint: spec.hint?.() || '',
        payload: spec.payload(),
      })
      if (!ok) {
        toast.error('草稿没有保存下来，请稍后再试')
        leave.stay()
        return
      }
      setClosed()
      spec.afterClose?.()
      leave.finish()
    }

    function settle() {
      sessionDraft.settle(spec.slot())
    }

    function askClose() {
      modal.value?.requestClose()
    }

    const rec = {
      kind: spec.kind,
      modal,
      open: spec.open,
      dirty,
      secret,
      setOpen: spec.setOpen,
      isOpen,
      present,
      openFresh,
      apply,
      onClose,
      onDraft,
      settle,
      askClose,
      stay: leave.stay,
    }
    tracks.push(rec)
    return rec
  }

  return {
    drafts: sessionDraft.book.drafts,
    resumed: sessionDraft.resumed,
    anyOpen,
    requestLeave,
    resume,
    drop,
    stay: leave.stay,
    track,
  }
}
