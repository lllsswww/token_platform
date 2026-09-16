<template>
  <section class="card empty-board" style="text-align:left; padding: 28px 28px 20px;">
    <h1>工作台</h1>
    <p v-if="menuCount" class="lead">你好，{{ session.user?.name }}。当前范围：{{ scope }}。自建 GPU 走渠道转发；时长进同一套用量事件，推理进程里没有账户代码。</p>
    <p v-else class="lead">当前账号没有可显示的菜单。请联系管理员勾选能力码后重新登录。</p>
  </section>

  <section v-for="g in groups" :key="g.name">
    <h2 class="section-label">{{ g.name }}</h2>
    <div class="home-grid">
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
</script>
