import { describe, expect, it } from 'vitest'
import { CONSOLE_GROUPS, buildGroups, createNavState, groupNameOf } from './nav-groups'

function memory() {
  const data = {}
  return {
    getItem: (k) => (k in data ? data[k] : null),
    setItem: (k, v) => { data[k] = String(v) },
    removeItem: (k) => { delete data[k] },
    data,
  }
}

describe('buildGroups', () => {
  const item = (path, group, portalGroup) => ({ path, group, portalGroup })

  it('orders known groups by the fixed list, whatever order the pages come in', () => {
    const groups = buildGroups([
      item('/a', '权限'), item('/b', '接入与路由'), item('/c', '权限'), item('/d', '计量与计费'),
    ])
    expect(groups.map((g) => g.name)).toEqual(['接入与路由', '计量与计费', '权限'])
    expect(groups[2].items.map((i) => i.path)).toEqual(['/a', '/c'])
  })

  it('puts unknown groups after the known ones and the fallback last', () => {
    const groups = buildGroups([item('/x'), item('/y', '新分组'), item('/z', '权限')])
    expect(groups.map((g) => g.name)).toEqual(['权限', '新分组', '其它'])
  })

  it('strict mode drops groups the portal does not list', () => {
    const items = [item('/a', 'x', '费用'), item('/b', 'x', '不存在'), item('/c', 'x')]
    expect(buildGroups(items, { portal: true, strict: true }).map((g) => g.name)).toEqual(['费用'])
    expect(buildGroups(items, { portal: true }).map((g) => g.name)).toEqual(['费用', '不存在', '其它'])
  })

  it('reads the portal group for the portal and the console group otherwise', () => {
    expect(groupNameOf({ group: '权限', portalGroup: '费用' }, false)).toBe('权限')
    expect(groupNameOf({ group: '权限', portalGroup: '费用' }, true)).toBe('费用')
    expect(groupNameOf({}, false)).toBe('其它')
    expect(groupNameOf(undefined, true)).toBe('其它')
  })

  it('knows eight console groups', () => {
    expect(CONSOLE_GROUPS).toHaveLength(8)
    expect(new Set(CONSOLE_GROUPS).size).toBe(8)
  })
})

describe('createNavState', () => {
  it('reveal opens a group without remembering it', () => {
    const s = memory()
    const nav = createNavState(s)
    nav.setOwner('ann')
    nav.reveal('权限')
    expect(nav.isOpen('权限')).toBe(true)
    expect(s.data['nav-open-groups:ann']).toBeUndefined()
    // a fresh state for the same account does not open it
    const again = createNavState(s)
    again.setOwner('ann')
    expect(again.isOpen('权限')).toBe(false)
  })

  it('a manual toggle is remembered for that account and restored', () => {
    const s = memory()
    const nav = createNavState(s)
    nav.setOwner('ann')
    nav.toggle('权限')
    nav.toggle('观测与审计')
    nav.toggle('观测与审计') // closed again, and remembered as closed
    expect(nav.isOpen('权限')).toBe(true)
    expect(nav.isOpen('观测与审计')).toBe(false)

    const later = createNavState(s)
    later.setOwner('ann')
    expect(later.isOpen('权限')).toBe(true)
    expect(later.isOpen('观测与审计')).toBe(false)
  })

  it('another account does not inherit the choices, and switching back restores them', () => {
    const s = memory()
    const nav = createNavState(s)
    nav.setOwner('ann')
    nav.toggle('权限')
    nav.setOwner('bob')
    expect(nav.isOpen('权限')).toBe(false)
    nav.toggle('接入与路由')
    nav.setOwner('ann')
    expect(nav.isOpen('权限')).toBe(true)
    expect(nav.isOpen('接入与路由')).toBe(false)
  })

  it('reset (sign out) forgets the stored choices as well', () => {
    const s = memory()
    const nav = createNavState(s)
    nav.setOwner('ann')
    nav.toggle('权限')
    nav.reset()
    expect(nav.isOpen('权限')).toBe(false)
    expect(s.data['nav-open-groups:ann']).toBeUndefined()
    nav.setOwner('ann')
    expect(nav.isOpen('权限')).toBe(false)
  })

  it('survives garbage in storage and a storage that throws', () => {
    const s = memory()
    s.setItem('nav-open-groups:ann', '{not json')
    const nav = createNavState(s)
    nav.setOwner('ann')
    expect(nav.isOpen('权限')).toBe(false)
    s.setItem('nav-open-groups:bob', JSON.stringify({ 权限: 'yes', 观测与审计: true }))
    nav.setOwner('bob')
    expect(nav.isOpen('权限')).toBe(false)
    expect(nav.isOpen('观测与审计')).toBe(true)

    const broken = { getItem() { throw new Error('x') }, setItem() { throw new Error('x') }, removeItem() { throw new Error('x') } }
    const safe = createNavState(broken)
    safe.setOwner('ann')
    safe.toggle('权限')
    expect(safe.isOpen('权限')).toBe(true)
    safe.reset()
  })

  it('works with no storage at all and with nobody signed in', () => {
    const nav = createNavState(null)
    nav.toggle('权限')
    expect(nav.isOpen('权限')).toBe(true)
    nav.setOwner('')
    nav.reveal('')
    expect(nav.isOpen('权限')).toBe(true)
  })
})
