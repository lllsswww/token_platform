<template>
  <section class="card home-hero">
    <p class="eyebrow">控制面</p>
    <h1>总览</h1>
    <p v-if="menuCount" class="lead">你好，{{ session.user?.name }}。当前范围：{{ scope }}。点下面的模块进入；之后可点侧栏「总览」随时回来。</p>
    <p v-else class="lead">当前账号没有可显示的菜单。请联系管理员勾选能力码后重新登录。</p>
    <ol class="pipe-chips" aria-label="网关处理顺序">
      <li>鉴权</li>
      <li>限流</li>
      <li>配额</li>
      <li>校验</li>
      <li>审核</li>
      <li>转发</li>
    </ol>
  </section>

  <section v-for="g in groups" :key="g.name">
    <h2 class="section-label">{{ g.name }}</h2>
    <div class="home-grid" :data-cols="colCount(g.items.length)">
      <router-link v-for="item in g.items" :key="item.path" class="home-tile" :to="item.path">
        <strong>{{ item.name }}</strong>
        <span>{{ item.blurb }}</span>
      </router-link>
    </div>
  </section>
</template>

<script setup>
import { computed } from 'vue'
import { session, hasAny, scopeLabel } from '../auth'
import { registry } from '../ui-registry'

const allowed = computed(() => registry.filter((p) => p.menu && hasAny(p.caps)))
const menuCount = computed(() => allowed.value.length)
const scope = computed(() => scopeLabel())
const groups = computed(() => {
  const out = []
  for (const item of allowed.value) {
    const name = item.group || '其它'
    let g = out.find((x) => x.name === name)
    if (!g) {
      g = { name, items: [] }
      out.push(g)
    }
    g.items.push(item)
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
