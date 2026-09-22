<template>
  <div class="app-root" :class="{ 'is-auth': isPublic }">
    <div ref="ambientEl" class="ambient" aria-hidden="true">
      <div class="layer layer-a"><span class="orb orb-a"></span></div>
      <div class="layer layer-b"><span class="orb orb-b"></span></div>
      <div class="layer layer-c"><span class="orb orb-c"></span></div>
      <div class="layer layer-spot"><span class="orb orb-spot"></span></div>
      <div class="layer layer-mesh"><span class="mesh"></span></div>
      <span class="sheen"></span>
    </div>
  <div v-if="isPublic" class="auth-shell">
    <router-view />
  </div>
  <div v-else class="shell">
    <a class="skip-link" href="#main">跳到内容</a>
    <aside class="sidebar">
      <router-link to="/home" class="brand-block" title="回到总览">
        <div class="brand-mark" aria-hidden="true">T</div>
        <div>
          <div class="brand">Token 运营</div>
          <div class="brand-sub">控制面 · 观测</div>
        </div>
      </router-link>
      <nav class="nav" aria-label="主导航">
        <div class="nav-home-group">
          <router-link to="/home">总览</router-link>
        </div>
        <div
          v-for="g in menuGroups"
          :key="g.name"
          class="nav-group"
          :class="{ open: isGroupOpen(g.name) }"
        >
          <button
            class="nav-group-toggle"
            type="button"
            :aria-expanded="isGroupOpen(g.name)"
            :aria-controls="'nav-' + g.name"
            @click="toggleGroup(g.name)"
          >
            <span>{{ g.name }}</span>
            <span class="nav-chevron" aria-hidden="true"></span>
          </button>
          <div :id="'nav-' + g.name" class="nav-group-panel" :inert="!isGroupOpen(g.name)">
            <div class="nav-group-items">
              <router-link v-for="item in g.items" :key="item.path" :to="item.path">{{ item.name }}</router-link>
            </div>
          </div>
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
    </aside>
    <main id="main" class="workspace">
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
    </main>
  </div>
  </div>
</template>

<script setup>
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from './api'
import { session, hasAny, clearSession, scopeLabel } from './auth'
import { registry, pageByPath } from './ui-registry'

const NAV_OPEN_KEY = 'nav-open-groups'
const route = useRoute()
const router = useRouter()
const openGroups = reactive({})
const ambientEl = ref(null)

const pointer = {
  tx: 0.5,
  ty: 0.38,
  x: 0.5,
  y: 0.38,
  lastX: 0.5,
  lastY: 0.38,
  raf: 0,
}

function prefersReducedMotion() {
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

function setAmbientVars() {
  const el = ambientEl.value
  if (!el) return
  const px = (pointer.x - 0.5) * 2
  const py = (pointer.y - 0.5) * 2
  const vx = (pointer.x - pointer.lastX) * 28
  const vy = (pointer.y - pointer.lastY) * 28
  const speed = Math.min(1, Math.hypot(vx, vy) * 1.4)
  el.style.setProperty('--mx', `${(pointer.x * 100).toFixed(3)}%`)
  el.style.setProperty('--my', `${(pointer.y * 100).toFixed(3)}%`)
  el.style.setProperty('--px', px.toFixed(4))
  el.style.setProperty('--py', py.toFixed(4))
  el.style.setProperty('--speed', speed.toFixed(4))
}

function tickAmbient() {
  pointer.x += (pointer.tx - pointer.x) * 0.28
  pointer.y += (pointer.ty - pointer.y) * 0.28
  setAmbientVars()
  pointer.lastX = pointer.x
  pointer.lastY = pointer.y
  pointer.raf = requestAnimationFrame(tickAmbient)
}

function onPointerMove(ev) {
  if (ev.pointerType === 'touch') return
  pointer.tx = ev.clientX / Math.max(1, window.innerWidth)
  pointer.ty = ev.clientY / Math.max(1, window.innerHeight)
  ambientEl.value?.classList.add('is-live')
}

function onPointerLeave() {
  pointer.tx = 0.5
  pointer.ty = 0.38
  ambientEl.value?.classList.remove('is-live')
}

onMounted(() => {
  if (prefersReducedMotion()) return
  window.addEventListener('pointermove', onPointerMove, { passive: true })
  document.documentElement.addEventListener('mouseleave', onPointerLeave)
  pointer.raf = requestAnimationFrame(tickAmbient)
})

onUnmounted(() => {
  window.removeEventListener('pointermove', onPointerMove)
  document.documentElement.removeEventListener('mouseleave', onPointerLeave)
  if (pointer.raf) cancelAnimationFrame(pointer.raf)
})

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

function resetOpenGroups() {
  for (const name of Object.keys(openGroups)) {
    delete openGroups[name]
  }
  try {
    sessionStorage.removeItem(NAV_OPEN_KEY)
  } catch {
    /* ignore */
  }
}

resetOpenGroups()

function isGroupOpen(name) {
  return !!openGroups[name]
}

function toggleGroup(name) {
  openGroups[name] = !openGroups[name]
}

watch(
  () => route.path,
  (path, prev) => {
    if (isPublic.value) return
    if (!prev || prev === '/login') return
    const group = currentPage.value?.group
    if (group) openGroups[group] = true
  },
)

watch(isPublic, (pub) => {
  if (pub) resetOpenGroups()
})

watch(
  () => session.user?.name || '',
  (cur, prev) => {
    if (cur === prev) return
    resetOpenGroups()
  },
)

async function onLogout() {
  let dest = '/login'
  try {
    const data = await api.logout()
    if (data?.idp_logout_url) dest = data.idp_logout_url
  } catch {
    /* still leave */
  }
  resetOpenGroups()
  clearSession()
  session.loaded = true
  if (/^https?:\/\//.test(dest)) {
    window.location.href = dest
    return
  }
  router.replace(dest)
}
</script>
