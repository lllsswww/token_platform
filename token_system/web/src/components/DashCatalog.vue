<template>
  <details class="dash-catalog">
    <summary>全部功能</summary>
    <p class="muted tiny">按当前账号的能力码列出。侧栏和顶栏是同一份清单。</p>
    <section v-for="g in groups" :key="g.name">
      <h2 class="section-label">{{ g.name }}</h2>
      <div class="home-grid" :data-cols="colCount(g.items.length)">
        <router-link v-for="item in g.items" :key="item.path" class="home-tile" :to="item.path">
          <strong>{{ item.name }}</strong>
          <span>{{ item.blurb }}</span>
        </router-link>
      </div>
    </section>
  </details>
</template>

<script setup>
import { computed } from 'vue'
import { session, hasAny } from '../auth'
import { registry, menuVisible } from '../ui-registry'

const props = defineProps({
  portal: { type: Boolean, default: false },
})

const groups = computed(() => {
  const allowed = registry.filter((p) => p.menu && hasAny(p.caps) && menuVisible(p, session.data_scope?.type))
  const out = []
  for (const item of allowed) {
    const name = props.portal ? (item.portalGroup || '其它') : (item.group || '其它')
    let g = out.find((x) => x.name === name)
    if (!g) {
      g = { name, items: [] }
      out.push(g)
    }
    g.items.push(item)
  }
  if (props.portal) {
    const order = ['探索', '体验中心', '账户管理', '选购', '费用', '资源', '通知']
    out.sort((a, b) => order.indexOf(a.name) - order.indexOf(b.name))
  }
  return out
})

function colCount(n) {
  if (n <= 1) return 1
  if (n === 2) return 2
  if (n === 4) return 4
  return 3
}
</script>
