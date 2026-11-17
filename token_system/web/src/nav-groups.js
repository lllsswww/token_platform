// Menu grouping and the open/closed state of the console sidebar (batch 4C).
import { reactive } from 'vue'

// Console groups, in sidebar order. Every group holds at least two pages for an
// account that can see them (nav-groups.test.js checks it against the registry
// with all capabilities), so a group is never just a folder around one link.
export const CONSOLE_GROUPS = [
  '接入与路由',
  '租户与账户',
  '商品与定价',
  '资源与库存',
  '计量与计费',
  '风控与准入',
  '观测与审计',
  '权限',
]

// The customer portal keeps its own grouping (`portalGroup` in the registry).
export const PORTAL_GROUPS = ['探索', '体验中心', '账户管理', '选购', '费用', '资源', '通知']

const FALLBACK = '其它'

export function groupNameOf(item, portal) {
  return (portal ? item?.portalGroup : item?.group) || FALLBACK
}

// buildGroups folds menu items into ordered groups: the known groups first in
// their fixed order, anything else after them in order of appearance, the
// fallback group last. strict=true drops groups that are not in the fixed list
// (the portal sidebar shows only its seven).
export function buildGroups(items, { portal = false, strict = false } = {}) {
  const order = portal ? PORTAL_GROUPS : CONSOLE_GROUPS
  const byName = new Map()
  for (const item of items || []) {
    const name = groupNameOf(item, portal)
    if (strict && !order.includes(name)) continue
    let g = byName.get(name)
    if (!g) {
      g = { name, items: [] }
      byName.set(name, g)
    }
    g.items.push(item)
  }
  const rank = (name) => {
    const i = order.indexOf(name)
    if (i >= 0) return i
    return name === FALLBACK ? order.length + 1000 : order.length
  }
  // Array.prototype.sort is stable: unknown groups keep their order of appearance
  return [...byName.values()].sort((a, b) => rank(a.name) - rank(b.name))
}

// ---- open / closed state ---------------------------------------------------------

function defaultStorage() {
  try {
    return window.sessionStorage
  } catch {
    return null
  }
}

const KEY_PREFIX = 'nav-open-groups:'

// createNavState keeps which sidebar groups are open.
//
//  - reveal(name): the page you are on opens its own group. Not remembered.
//  - toggle(name): the user opened or closed a group. Remembered, per account,
//    for as long as the browser tab lives (sessionStorage), and restored when
//    the same account signs in again in this tab.
//  - setOwner(user): another account (or nobody) is signed in: forget what the
//    previous one had open and load the new one's choices.
//  - reset(): signing out. Forgets everything, including the stored choices.
//
// Signing out stays the only way a session ends on refresh (D1); this stores
// nothing but group names.
export function createNavState(storage = defaultStorage()) {
  const open = reactive({})
  let owner = ''
  let manual = {}

  const key = () => KEY_PREFIX + owner

  function save() {
    if (!owner || !storage) return
    try {
      storage.setItem(key(), JSON.stringify(manual))
    } catch {
      /* private mode */
    }
  }

  function clearMemory() {
    for (const name of Object.keys(open)) delete open[name]
    manual = {}
  }

  return {
    open,
    isOpen: (name) => !!open[name],
    reveal(name) {
      if (name) open[name] = true
    },
    toggle(name) {
      open[name] = !open[name]
      manual[name] = open[name]
      save()
    },
    setOwner(user) {
      const next = String(user || '')
      if (next === owner) return
      clearMemory()
      owner = next
      if (!owner || !storage) return
      try {
        const saved = JSON.parse(storage.getItem(key()) || '{}')
        if (saved && typeof saved === 'object') {
          for (const [name, value] of Object.entries(saved)) {
            if (typeof value === 'boolean') {
              manual[name] = value
              open[name] = value
            }
          }
        }
      } catch {
        /* unreadable: start empty */
      }
    },
    reset() {
      const stored = owner
      clearMemory()
      try {
        if (stored) storage?.removeItem(KEY_PREFIX + stored)
      } catch {
        /* ignore */
      }
      owner = ''
    },
  }
}
