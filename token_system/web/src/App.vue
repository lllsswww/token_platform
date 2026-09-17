<template>
  <div v-if="isPublic" class="auth-shell">
    <router-view />
  </div>
  <div v-else class="shell">
    <header class="topbar">
      <router-link to="/home" class="brand-block" title="回到总览">
        <div class="brand-mark" aria-hidden="true">T</div>
        <div>
          <div class="brand">Token 运营</div>
          <div class="brand-sub">控制面 · 商品开通</div>
        </div>
      </router-link>
      <nav class="nav">
        <div class="nav-group nav-home-group">
          <router-link to="/home">总览</router-link>
        </div>
        <div v-for="g in menuGroups" :key="g.name" class="nav-group">
          <span class="nav-group-label">{{ g.name }}</span>
          <router-link v-for="item in g.items" :key="item.path" :to="item.path">{{ item.name }}</router-link>
        </div>
      </nav>
      <div class="userchip">
        <span class="avatar">{{ initial }}</span>
        <span class="userchip-meta">
          <strong>{{ session.user?.name }}</strong>
          <span class="muted">{{ scopeText }}</span>
        </span>
        <button class="btn secondary btn-sm" type="button" @click="onLogout">退出</button>
      </div>
    </header>
    <div v-if="currentPage && currentPage.path !== '/home' && currentPage.path !== '/forbidden'" class="page-head">
      <nav class="crumb" aria-label="面包屑">
        <router-link to="/home">总览</router-link>
        <span class="crumb-sep" aria-hidden="true">/</span>
        <span>{{ currentPage.name }}</span>
      </nav>
      <h1>{{ currentPage.name }}</h1>
      <p v-if="currentPage.blurb" class="lead">{{ currentPage.blurb }}</p>
    </div>
    <router-view />
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from './api'
import { session, hasAny, clearSession, scopeLabel } from './auth'
import { registry, pageByPath } from './ui-registry'

const route = useRoute()
const router = useRouter()

const isPublic = computed(() => !!route.meta.public)
const menuItems = computed(() => registry.filter((p) => p.menu && hasAny(p.caps)))
const menuGroups = computed(() => {
  const groups = []
  for (const item of menuItems.value) {
    const name = item.group || '其它'
    let g = groups.find((x) => x.name === name)
    if (!g) {
      g = { name, items: [] }
      groups.push(g)
    }
    g.items.push(item)
  }
  return groups
})
const currentPage = computed(() => pageByPath(route.path))
const initial = computed(() => (session.user?.name || '?').slice(0, 1).toUpperCase())
const scopeText = computed(() => scopeLabel())

async function onLogout() {
  try {
    await api.logout()
  } catch {
    /* still leave */
  }
  clearSession()
  session.loaded = true
  router.replace('/login')
}
</script>
